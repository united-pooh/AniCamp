// Package backup 备份数据库和用户自己传的图片：一份备份是一个 zip，解开就是能直接用的数据目录内容。
package backup

import (
	"archive/zip"
	"compress/flate"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/united-pooh/anicamp/server/internal/logx"
)

// Kind 是备份的来由，写在文件名里；手动备份没有后缀，也从不自动删。
type Kind string

const (
	Manual  Kind = ""
	Auto    Kind = "auto"
	Upgrade Kind = "upgrade"
	Reset   Kind = "reset" // 清空下载与进度之前
)

const (
	keepAuto    = 7
	keepUpgrade = 3
	keepReset   = 3
	autoEvery   = 24 * time.Hour
	checkEvery  = time.Hour
	dbName      = "anicamp.db" // 和数据目录里的文件名一致，恢复时直接替换
	customName  = "custom"
	stampLayout = "20060102-150405"
)

// 旧版本的备份是单独的 .db 文件，照样列出、能下载。
var reName = regexp.MustCompile(`^anicamp-\d{8}-\d{6}(?:-(auto|upgrade|reset))?\.(?:zip|db)$`)

type Backup struct {
	Name    string    `json:"name"`
	Kind    Kind      `json:"kind"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
}

type Service struct {
	db        *sql.DB
	dir       string
	customDir string
	now       func() time.Time

	// Offsite 给出番剧盘上放备份的目录；盘不在时返回错误。nil = 不往番剧盘存。
	Offsite func() (string, error)

	mu       sync.Mutex // 同一时间只做一份
	stateMu  sync.Mutex // 下面几项给页面看
	lastErr  string
	lastCopy *Copy
}

func New(db *sql.DB, dir, customDir string) *Service {
	return &Service{db: db, dir: dir, customDir: customDir, now: time.Now}
}

func (s *Service) Dir() string { return s.dir }

// LastError 是最近一次自动备份失败的原因，成功后清空。
func (s *Service) LastError() string {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	return s.lastErr
}

// Start 每天自动备份一份。
func (s *Service) Start(ctx context.Context) {
	go func() {
		next := time.NewTimer(time.Minute) // 让启动时的同步先跑
		defer next.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-next.C:
			}
			if did, err := s.RunDue(); err != nil {
				logx.L("backup").Warn("自动备份失败", "err", err)
			} else if did {
				logx.L("backup").Info("已自动备份")
			}
			next.Reset(checkEvery)
		}
	}()
}

// RunDue 离上一份自动备份满一天就再做一份；番剧盘上的那份各算各的，盘不在就等它回来。
func (s *Service) RunDue() (did bool, err error) {
	defer func() {
		s.stateMu.Lock()
		defer s.stateMu.Unlock()
		if s.lastErr = ""; err != nil {
			s.lastErr = err.Error()
		}
	}()
	list, err := s.List()
	if err != nil {
		return false, err
	}
	if !slices.ContainsFunc(list, func(b Backup) bool { return b.Kind == Auto && s.now().Sub(b.ModTime) < autoEvery }) {
		if _, err := s.Create(Auto); err != nil {
			return false, err
		}
		did = true
	}
	copied, err := s.copyOffsite()
	if err != nil {
		return did, fmt.Errorf("存到番剧盘时出错：%w", err)
	}
	return did || copied, nil
}

// Create 立刻备份一份，写完整、验过能打开才算数；失败时已有的备份不动。
func (s *Service) Create(kind Kind) (*Backup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.now()
	name := "anicamp-" + at.Format(stampLayout)
	if kind != Manual {
		name += "-" + string(kind)
	}
	name += ".zip"
	size, err := s.write(filepath.Join(s.dir, name), at, nil)
	if err != nil {
		return nil, fmt.Errorf("备份失败：%w", err)
	}
	s.prune(Auto, keepAuto)
	s.prune(Upgrade, keepUpgrade)
	s.prune(Reset, keepReset)
	return &Backup{Name: name, Kind: kind, Size: size, ModTime: at}, nil
}

// List 返回已有的备份，新的在前。
func (s *Service) List() ([]Backup, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	out := []Backup{}
	for _, e := range entries {
		m := reName.FindStringSubmatch(e.Name())
		if m == nil || e.IsDir() {
			continue
		}
		if info, err := e.Info(); err == nil {
			out = append(out, Backup{e.Name(), Kind(m[1]), info.Size(), info.ModTime()})
		}
	}
	slices.SortFunc(out, func(a, b Backup) int { return strings.Compare(b.Name, a.Name) })
	return out, nil
}

// Path 返回某份备份的完整路径；名字不像备份就拒绝。
func (s *Service) Path(name string) (string, error) {
	if !reName.MatchString(name) {
		return "", errors.New("备份名无效")
	}
	return filepath.Join(s.dir, name), nil
}

func (s *Service) prune(kind Kind, keep int) {
	list, err := s.List()
	if err != nil {
		return
	}
	for _, b := range list {
		if b.Kind != kind {
			continue
		}
		if keep--; keep < 0 {
			if err := os.Remove(filepath.Join(s.dir, b.Name)); err != nil {
				logx.L("backup").Warn("删除旧备份失败", "name", b.Name, "err", err)
			}
		}
	}
}

// write 做一份备份放到 dst。edit 不为 nil 时，打包前先用它改一遍存下来的库。
func (s *Service) write(dst string, at time.Time, edit func(snap string) error) (int64, error) {
	// 临时文件都放在本机：没去掉密钥的库不能在番剧盘上出现，哪怕只是一会儿
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return 0, err
	}
	stale, _ := filepath.Glob(filepath.Join(s.dir, ".tmp-*")) // 上次备份到一半断电留下的
	for _, p := range stale {
		_ = os.RemoveAll(p)
	}
	tmp, err := os.MkdirTemp(s.dir, ".tmp-*")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)

	snap := filepath.Join(tmp, dbName)
	if err := snapshot(s.db, snap); err != nil {
		return 0, err
	}
	if edit != nil {
		if err := edit(snap); err != nil {
			return 0, err
		}
	}
	packed := filepath.Join(tmp, "backup.zip")
	if err := pack(packed, snap, s.customDir); err != nil {
		return 0, err
	}
	if err := os.Chtimes(packed, at, at); err != nil {
		return 0, err
	}
	info, err := os.Stat(packed)
	if err != nil {
		return 0, err
	}
	if filepath.Dir(dst) == s.dir {
		return info.Size(), os.Rename(packed, dst)
	}
	return info.Size(), moveAcross(packed, dst)
}

// snapshot 把正在用的库完整地存一份到 dst，并确认这一份没有坏。
func snapshot(db *sql.DB, dst string) error {
	if _, err := db.Exec(`VACUUM INTO ?`, dst); err != nil {
		return err
	}
	copied, err := sql.Open("sqlite", dst)
	if err != nil {
		return err
	}
	defer copied.Close()
	return verify(copied)
}

func verify(db *sql.DB) error {
	var result string
	if err := db.QueryRow(`PRAGMA quick_check`).Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return fmt.Errorf("数据库检查没通过：%s", result)
	}
	return nil
}

func pack(dst, snap, customDir string) error {
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	zw.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestSpeed) })
	if err := add(zw, snap, dbName, zip.Deflate); err != nil {
		return err
	}
	images, err := os.ReadDir(customDir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, e := range images {
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		err := add(zw, filepath.Join(customDir, e.Name()), customName+"/"+e.Name(), zip.Store)
		if err != nil && !os.IsNotExist(err) { // 备份途中被用户换掉的图，下次再备
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return f.Close()
}

func add(zw *zip.Writer, src, name string, method uint16) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: method, Modified: info.ModTime()})
	if err != nil {
		return err
	}
	_, err = io.Copy(w, in)
	return err
}
