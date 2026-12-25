package people

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/meta/bgm"
	"github.com/united-pooh/anicamp/server/internal/netx"
)

// 每次现取：包变量会在日志初始化之前就定下来
func log() *slog.Logger { return logx.L("people") }

// State 是导入的进度和结果，设置页照着显示。
type State struct {
	Running    bool   `json:"running"`
	Stage      string `json:"stage"`
	Done       int64  `json:"done"` // 字节
	Total      int64  `json:"total"`
	Error      string `json:"error"`
	ImportedAt string `json:"importedAt"`
	People     int    `json:"people"`
	Works      int    `json:"works"`
}

type Service struct {
	path string
	bgm  *bgm.Client
	hub  *netx.Hub

	dumpIndex string
	dumpWait  time.Duration

	mu sync.RWMutex // 导入完换库文件时独占
	db *DB

	stateMu sync.Mutex
	state   State
	cancel  context.CancelFunc

	ctx    context.Context
	stop   context.CancelFunc
	jobs   sync.WaitGroup
	taskMu sync.Mutex
	tasks  map[string]*task
	failed map[string]failure
	slots  chan struct{}

	// OnImported 在导入成功后调用：库里的作品可以去补头像了
	OnImported func()
}

func New(path string, bc *bgm.Client, hub *netx.Hub) (*Service, error) {
	s := &Service{path: path, bgm: bc, hub: hub, dumpIndex: dumpIndexURL, dumpWait: 2 * time.Second,
		tasks: map[string]*task{}, failed: map[string]failure{},
		slots: make(chan struct{}, maxRequests), OnImported: func() {}}
	s.ctx, s.stop = context.WithCancel(context.Background())
	removeDB(s.nextPath()) // 上次导入到一半就关掉了
	db, err := Open(path)
	if err != nil {
		return nil, err
	}
	s.db = db
	return s, s.loadCounts()
}

func (s *Service) Close() error {
	s.taskMu.Lock()
	s.stop()
	s.taskMu.Unlock()
	s.jobs.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db.Close()
}

func (s *Service) nextPath() string { return filepath.Join(filepath.Dir(s.path), "people.next.db") }

func removeDB(path string) {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		_ = os.Remove(path + suffix)
	}
}

func (s *Service) loadCounts() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	at := s.db.meta("imported_at")
	var people, works int
	err := s.db.sql.QueryRow(`SELECT (SELECT COUNT(*) FROM persons), (SELECT COUNT(*) FROM subjects)`).Scan(&people, &works)
	s.setState(func(st *State) { st.ImportedAt, st.People, st.Works = at, people, works })
	return err
}

// ---- 导入数据包 ----

func (s *Service) State() State {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	return s.state
}

func (s *Service) setState(fn func(*State)) {
	s.stateMu.Lock()
	fn(&s.state)
	s.stateMu.Unlock()
}

func (s *Service) imported() bool { return s.State().ImportedAt != "" }

var ErrImporting = errors.New("正在导入")

func (s *Service) StartImport() error {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if s.state.Running {
		return ErrImporting
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.cancel = cancel
	s.state.Running, s.state.Stage, s.state.Error = true, "查询最新数据包", ""
	s.state.Done, s.state.Total = 0, 0
	s.jobs.Add(1)
	go func() {
		defer s.jobs.Done()
		defer cancel()
		start := time.Now()
		err := s.runImport(ctx)
		if err == nil {
			err = s.loadCounts()
		}
		msg := ""
		switch {
		case err == nil:
			st := s.State()
			s.OnImported()
			log().Info("人物数据导入完成", "people", st.People, "works", st.Works, "took", time.Since(start).Round(time.Second))
		case ctx.Err() != nil:
			log().Info("人物数据导入已取消")
		default:
			msg = err.Error()
			log().Warn("人物数据导入失败", "err", err)
		}
		s.setState(func(st *State) { st.Running, st.Stage, st.Error = false, "", msg })
	}()
	return nil
}

func (s *Service) CancelImport() {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
}

func (s *Service) runImport(ctx context.Context) error {
	next := s.nextPath()
	removeDB(next)
	defer removeDB(next)

	info, err := latestDump(ctx, s.hub, s.dumpIndex)
	if err != nil {
		return err
	}
	counting := false
	zr, remote, err := openRemoteZip(ctx, s.hub, info.URL, info.Size, s.dumpWait, func(n int) {
		if counting {
			s.setState(func(st *State) { st.Done = min(st.Done+int64(n), st.Total) })
		}
	})
	if err != nil {
		return err
	}
	defer remote.drop()
	files, total, err := dumpEntries(zr)
	if err != nil {
		return err
	}
	counting = true
	s.setState(func(st *State) { st.Total = total })
	if err := importDump(ctx, files, next, info, func(name string) {
		s.setState(func(st *State) { st.Stage = name })
	}); err != nil {
		return err
	}
	if err := keepImages(next, s.path); err != nil {
		return err
	}
	return s.swap(next)
}

func (s *Service) swap(next string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.db.Close(); err != nil {
		return err
	}
	renamed := os.Rename(next, s.path)
	if renamed == nil {
		_ = os.Remove(s.path + "-wal")
		_ = os.Remove(s.path + "-shm")
	}
	db, err := Open(s.path)
	if err != nil {
		return errors.Join(renamed, err)
	}
	s.db = db
	return renamed
}
