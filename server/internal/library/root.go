// Package library 管归档根目录：在不在、是不是原来那个、怎么换到别处。
//
// 目录里放一个标记文件。盘没挂上时挂载点往往还是个空目录，光看目录在不在会把整个库当成丢了，
// 还会把新下载写进系统盘；有标记才能分清「盘没挂上」和「文件真的没了」。
package library

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/united-pooh/anicamp/server/internal/archive"
	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// ErrOffline 表示归档目录现在用不了：没挂上、被移走，或者挂错了盘。
var ErrOffline = errors.New("归档目录没挂上")

const (
	metaDir    = ".anicamp"
	markerName = "library.json"
	idKey      = "archiveId" // 设置表里记着的标记编号
	watchEvery = 30 * time.Second
)

type marker struct {
	ID string `json:"id"`
}

// MetaDir 是归档目录里 AniCamp 自己用的目录。
func MetaDir(root string) string { return filepath.Join(root, metaDir) }

var adopting sync.Mutex // 两处同时第一次用时，只能有一个去写标记

// BackupDir 是归档目录里放备份的地方；归档目录不在时返回 ErrOffline。
func BackupDir(st *store.Store) (string, error) {
	root, err := Check(st)
	if err != nil {
		return "", err
	}
	return filepath.Join(MetaDir(root), "backups"), nil
}

// Check 确认归档目录在、并且就是原来那个，返回它的路径；不在时返回 ErrOffline。
// 往里写、从里面删、把文件算成丢失之前都要先过这一关。
func Check(st *store.Store) (string, error) {
	root, marked, _, err := look(st)
	if err != nil || marked {
		return root, err
	}
	adopting.Lock()
	defer adopting.Unlock()
	root, marked, id, err := look(st)
	if err != nil || marked {
		return root, err
	}
	return root, adopt(st, root, id)
}

// look 看一眼归档目录。marked 为 false 表示目录可以用，但标记还没对上，该写成 id（空串 = 新起一个）。
func look(st *store.Store) (root string, marked bool, id string, err error) {
	if root, err = st.ArchiveRoot(); err != nil {
		return "", false, "", err
	}
	want, err := st.GetSetting(idKey)
	if err != nil {
		return "", false, "", err
	}
	got, err := readMarker(root)
	if err != nil {
		return "", false, "", fmt.Errorf("%w：%s（%w）", ErrOffline, root, err)
	}
	if got != "" {
		if want != "" && got != want {
			return "", false, "", fmt.Errorf("%w：%s 是另一个媒体库的目录", ErrOffline, root)
		}
		return root, got == want, got, nil
	}
	// 没有标记：全新的库可以直接用；用过的或有视频的，要看到登记过的视频才认
	files, err := st.ListFiles()
	if err != nil {
		return "", false, "", err
	}
	files = own(root, files) // 其他视频目录在，不说明归档目录也在
	if (want == "" && len(files) == 0) || countMissing(root, files) < len(files) {
		return root, false, want, nil
	}
	return "", false, "", fmt.Errorf("%w：%s", ErrOffline, root)
}

// adopt 认下这个目录：目录里和设置里记同一个编号。id 留空就新起一个。
func adopt(st *store.Store, root, id string) error {
	if id == "" {
		raw := make([]byte, 8)
		if _, err := rand.Read(raw); err != nil {
			return err
		}
		id = hex.EncodeToString(raw)
	}
	if err := writeMarker(root, id); err != nil {
		return fmt.Errorf("归档目录写不进去：%w", err)
	}
	return st.SetSetting(idKey, id)
}

func readMarker(root string) (string, error) {
	info, err := os.Stat(root)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("不是目录")
	}
	raw, err := os.ReadFile(filepath.Join(MetaDir(root), markerName))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var m marker
	_ = json.Unmarshal(raw, &m) // 坏了就当没有标记
	return m.ID, nil
}

func writeMarker(root, id string) error {
	if err := os.MkdirAll(MetaDir(root), 0o755); err != nil {
		return err
	}
	raw, err := json.Marshal(marker{id})
	if err != nil {
		return err
	}
	dst := filepath.Join(MetaDir(root), markerName)
	if err := os.WriteFile(dst+".tmp", raw, 0o644); err != nil {
		return err
	}
	return os.Rename(dst+".tmp", dst)
}

func countMissing(root string, files []store.File) (n int) {
	for _, f := range files {
		if _, err := os.Stat(archive.Abs(root, f.Path)); err != nil {
			n++
		}
	}
	return n
}

// Move 换归档根目录，返回新目录里找不到的视频数。文件要用户自己搬，这里只改记录；换错了再换回来就行。
// to 就是现在的目录时，等于用户确认「目录没错，接着用」：盘上的视频被清空过，Check 自己认不出来。
func Move(st *store.Store, to string) (missing int, err error) {
	if to = strings.TrimSpace(to); to == "" {
		return 0, errors.New("归档根目录不能留空")
	}
	to = filepath.Clean(to)
	from, err := st.GetSetting("archiveRoot")
	if err != nil {
		return 0, err
	}
	busy, err := st.CountSubmittedTasks()
	if err != nil {
		return 0, err
	}
	if busy > 0 && to != from {
		return 0, fmt.Errorf("还有 %d 个下载没完成，下完或者删掉再换归档根目录", busy)
	}
	if err := EnsureWritable(to); err != nil {
		return 0, fmt.Errorf("归档根目录不可用：%w", err)
	}
	id, err := readMarker(to)
	if err != nil {
		return 0, fmt.Errorf("归档根目录不可用：%w", err)
	}
	if err := st.Batch(func(st *store.Store) error {
		if err := st.RebaseArchive(from, to); err != nil {
			return err
		}
		return adopt(st, to, id)
	}); err != nil {
		return 0, err
	}
	files, err := st.ListFiles()
	if err != nil {
		return 0, err
	}
	return countMissing(to, own(to, files)), nil
}

// EnsureWritable 建好目录并试写一个文件：目录存在但没有写入权限时，等到入库才失败就晚了。
func EnsureWritable(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".anicamp-*")
	if err != nil {
		return err
	}
	f.Close()
	return os.Remove(f.Name())
}

// Watcher 在后台盯着归档目录，页面读它的结果：NAS 卡住时不至于连首页都打不开。
type Watcher struct {
	st     *store.Store
	mu     sync.Mutex
	err    string
	filled bool // 旧文件的校验值补过了
	purged time.Time
}

func NewWatcher(st *store.Store) *Watcher { return &Watcher{st: st} }

func (w *Watcher) Start(ctx context.Context) {
	go func() {
		tick := time.NewTicker(watchEvery)
		defer tick.Stop()
		for {
			w.Refresh()
			w.backfill()
			w.purge(ctx)
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
}

// backfill 每次启动补一遍旧文件的校验值，之后文件被移动也认得回来。
func (w *Watcher) backfill() {
	if w.filled {
		return
	}
	n, err := Backfill(w.st)
	w.filled = err == nil
	if n > 0 {
		logx.L("library").Info("补上了文件的校验值", "files", n)
	}
}

// 改动记录留多久。隔了一季才发现哪一集不对，也还查得到。
const keepEvents = 180 * 24 * time.Hour

// purge 每小时清一次回收站和改动记录里到期的。
func (w *Watcher) purge(ctx context.Context) {
	if time.Since(w.purged) < time.Hour {
		return
	}
	if _, err := w.st.PruneEvents(time.Now().Add(-keepEvents)); err != nil {
		logx.L("library").Warn("清理改动记录出错", "err", err)
	}
	n, freed, err := purge(w.st.For(store.Background(ctx, "清理回收站")))
	if errors.Is(err, ErrOffline) || errors.Is(err, store.ErrNoArchiveRoot) {
		return
	}
	w.purged = time.Now()
	if n > 0 {
		logx.L("library").Info("清掉了回收站里到期的文件", "files", n, "freed", freed)
	}
	if err != nil {
		logx.L("library").Warn("清理回收站出错", "err", err)
	}
}

// Refresh 现在就看一次。
func (w *Watcher) Refresh() {
	if w == nil {
		return
	}
	msg := ""
	if _, err := Check(w.st); err != nil && !errors.Is(err, store.ErrNoArchiveRoot) { // 还没做完首次设置的不算
		msg = err.Error()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if msg != "" && w.err == "" {
		logx.L("library").Warn("归档目录用不了", "err", msg)
	} else if msg == "" && w.err != "" {
		logx.L("library").Info("归档目录恢复了")
	}
	w.err = msg
}

// Err 是归档目录现在的问题，正常时为空串。
func (w *Watcher) Err() string {
	if w == nil {
		return ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}
