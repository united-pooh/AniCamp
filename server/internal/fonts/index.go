package fonts

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"

	"github.com/united-pooh/anicamp/server/internal/logx"
)

const (
	scanReaders = 4                // 同时读几个字体文件；机械盘和 NAS 上再多也不会更快
	firstWait   = 5 * time.Second  // 还没扫过、或刚改过路径时，播放最多等这么久
	rescanWait  = time.Second      // 缺字体时重新扫描最多等这么久，没扫完的在后台接着扫。字幕缺一两个字体很常见，不能每次都卡住
	rescanEvery = 30 * time.Second // 刚扫过就不再扫：有的字体就是没有
)

// Font 是一个字体文件。MKV 里附带的和字幕自带的没有 Path。
type Font struct {
	ID      string `json:"id"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod"`
	Faces   []Face `json:"faces"` // 空 = 读不了，记下来免得每次重读
}

// Places 是设置里填的两个路径。Backup 可以是目录，也可以是一个字体文件。
type Places struct{ Main, Backup string }

// Status 是一个路径现在的情况（设置页显示）。
type Status struct {
	Path  string `json:"path"`
	Fonts int    `json:"fonts"`
	Error string `json:"error"`
}

// 查找顺序：字体路径 → 备用字体路径 → 系统字体
const (
	fromMain = iota
	fromBackup
	fromSystem
	sources
)

// source 是一处字体的扫描结果。
type source struct {
	roots  []string
	single bool // 填的是一个字体文件
	fonts  []Font
	err    string
}

// Index 记着各个路径下有哪些字体。字体包常有上万个文件，读过的存在 cache 里，下次只看大小和修改时间。
type Index struct {
	file   string
	places func() Places

	// System 是系统字体目录，测试时换掉。
	System []string

	runs    singleflight.Group
	reading atomic.Int64 // 正在进行的这次扫描读到第几个

	mu      sync.Mutex
	loaded  bool
	known   map[string]Font // 路径 → 读过的结果
	found   [sources]source
	scanned time.Time // 上次扫完的时刻
}

func New(cacheFile string, places func() Places) *Index {
	return &Index{file: cacheFile, places: places, System: systemDirs(), known: map[string]Font{}}
}

func systemDirs() []string {
	switch runtime.GOOS {
	case "windows":
		return []string{filepath.Join(os.Getenv("WINDIR"), "Fonts"), filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "Windows", "Fonts")}
	case "darwin":
		return []string{"/System/Library/Fonts", "/Library/Fonts"}
	}
	return []string{"/usr/share/fonts", "/usr/local/share/fonts"}
}

// CheckPath 看设置里填的路径能不能用；空的不用查。
func CheckPath(path string, fileOK bool) error {
	if path == "" {
		return nil
	}
	if !filepath.IsAbs(path) {
		return errors.New("要填完整路径")
	}
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return errors.New("服务器上没有这个路径")
	case err != nil:
		return errors.New("打不开")
	case info.IsDir():
		if _, err := os.ReadDir(path); err != nil {
			return errors.New("打不开这个目录")
		}
	case !fileOK:
		return errors.New("要填目录")
	case !isFontName(path) || len(readFont(path, info).Faces) == 0:
		return errors.New("不是能用的字体文件（支持 ttf、otf、ttc、otc）")
	}
	return nil
}

// Rescan 重新扫描各个路径；已经在扫时等那一次的结果。ctx 到时间就不等了，扫描照样在后台做完。
func (x *Index) Rescan(ctx context.Context) {
	done := x.runs.DoChan("", func() (any, error) {
		x.scan()
		return nil, nil
	})
	select {
	case <-ctx.Done():
	case <-done:
	}
}

// Refresh 在后台重新扫描，不等。改过设置以后，正在进行的那一次扫的还是旧路径，所以扫完要再看一眼。
func (x *Index) Refresh() {
	go func() {
		for {
			x.Rescan(context.Background())
			if x.current() {
				return
			}
		}
	}()
}

// current 说明清单和设置里的路径对得上；还没扫过、刚改过路径时对不上。
func (x *Index) current() bool {
	want := x.wanted(x.places())
	x.mu.Lock()
	defer x.mu.Unlock()
	for i := range want {
		if !slices.Equal(want[i], x.found[i].roots) {
			return false
		}
	}
	return true
}

func (x *Index) wanted(p Places) (roots [sources][]string) {
	if p.Main != "" {
		roots[fromMain] = []string{p.Main}
	}
	if p.Backup != "" {
		roots[fromBackup] = []string{p.Backup}
	}
	roots[fromSystem] = x.System
	return
}

func (x *Index) scan() {
	start := time.Now()
	x.mu.Lock()
	if !x.loaded {
		x.loaded = true
		x.load()
	}
	known := x.known
	x.mu.Unlock()

	x.reading.Store(0)
	next, changed := map[string]Font{}, false
	for i, roots := range x.wanted(x.places()) {
		s := source{roots: roots}
		for _, root := range roots {
			list, err := x.walk(root, known)
			if err != nil {
				if i != fromSystem { // 系统目录不一定都有
					s.err = "打不开这个路径"
				}
				// 盘没挂上时先留着读过的结果，挂回来不用重读
				for path, f := range known {
					if inside(root, path) {
						next[path] = f
					}
				}
				continue
			}
			info, err := os.Stat(root)
			s.single = err == nil && !info.IsDir()
			for _, f := range list {
				if old, ok := known[f.Path]; !ok || old.ID != f.ID {
					changed = true
				}
				next[f.Path] = f
				if len(f.Faces) > 0 {
					s.fonts = append(s.fonts, f)
				}
			}
		}
		x.mu.Lock()
		x.found[i] = s
		x.mu.Unlock()
	}
	x.mu.Lock()
	x.known, x.scanned = next, time.Now()
	x.mu.Unlock()
	if changed || len(next) != len(known) {
		x.save(next)
		logx.L("fonts").Info("字体扫描完成", "files", len(next), "ms", time.Since(start).Milliseconds())
	}
}

func inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// walk 列出一个目录（含子目录）里的字体，按路径排序；root 也可以就是一个字体文件。
func (x *Index) walk(root string, known map[string]Font) ([]Font, error) {
	real, err := filepath.EvalSymlinks(root) // WalkDir 不进符号链接
	if err != nil {
		return nil, err
	}
	var (
		list []Font
		g    errgroup.Group
		mu   sync.Mutex
	)
	g.SetLimit(scanReaders)
	err = filepath.WalkDir(real, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == real {
				return err
			}
			return nil // 个别子目录进不去，跳过
		}
		if d.IsDir() || !isFontName(path) {
			return nil
		}
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			return nil
		}
		if rel, err := filepath.Rel(real, path); err == nil {
			path = filepath.Join(root, rel)
		}
		g.Go(func() error {
			f, ok := known[path]
			if !ok || f.ID != fontID(path, info) {
				f = readFont(path, info)
			}
			x.reading.Add(1)
			mu.Lock()
			list = append(list, f)
			mu.Unlock()
			return nil
		})
		return nil
	})
	_ = g.Wait()
	slices.SortFunc(list, func(a, b Font) int { return strings.Compare(a.Path, b.Path) })
	return list, err
}

func isFontName(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ttf", ".otf", ".ttc", ".otc":
		return true
	}
	return false
}

func fontID(path string, info fs.FileInfo) string {
	sum := sha1.Sum(fmt.Appendf(nil, "%s|%d|%d", path, info.Size(), info.ModTime().UnixNano()))
	return hex.EncodeToString(sum[:10])
}

func readFont(path string, info fs.FileInfo) Font {
	f := Font{ID: fontID(path, info), Path: path, Size: info.Size(), ModTime: info.ModTime().UnixNano()}
	if file, err := os.Open(path); err == nil {
		defer file.Close()
		f.Faces, _ = Parse(file, info.Size())
	}
	return f
}

func (x *Index) load() {
	raw, err := os.ReadFile(x.file)
	if err != nil {
		return
	}
	var list []Font
	if json.Unmarshal(raw, &list) != nil {
		return
	}
	for _, f := range list {
		x.known[f.Path] = f
	}
}

func (x *Index) save(known map[string]Font) {
	list := make([]Font, 0, len(known))
	for _, f := range known {
		list = append(list, f)
	}
	raw, err := json.Marshal(list)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(x.file), 0o755)
	}
	if err == nil {
		if err = os.WriteFile(x.file+".tmp", raw, 0o644); err == nil {
			err = os.Rename(x.file+".tmp", x.file)
		}
	}
	if err != nil {
		logx.L("fonts").Warn("字体索引没存下来", "err", err)
	}
}

// State 报告两个设置路径各有多少字体。scanning 大于 0 表示正在扫，数值是已经看过的文件数加一。
func (x *Index) State() (main, backup Status, scanning int64) {
	p := x.places()
	want := x.wanted(p)
	x.mu.Lock()
	defer x.mu.Unlock()
	status := func(i int, path string) Status {
		if !slices.Equal(want[i], x.found[i].roots) { // 刚改过，还没扫到
			return Status{Path: path}
		}
		return Status{path, len(x.found[i].fonts), x.found[i].err}
	}
	main, backup = status(fromMain, p.Main), status(fromBackup, p.Backup)
	if !slices.Equal(want[fromMain], x.found[fromMain].roots) || !slices.Equal(want[fromBackup], x.found[fromBackup].roots) || x.scanned.IsZero() {
		scanning = x.reading.Load() + 1
	}
	return
}

// Path 按编号取字体文件的位置。只有扫描到的字体才有编号，拿不到别的文件。
func (x *Index) Path(id string) (string, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, s := range x.found {
		for _, f := range s.fonts {
			if f.ID == id {
				return f.Path, true
			}
		}
	}
	return "", false
}

// Match 是给一份字幕找字体的结果。
type Match struct {
	Fonts      []Font   // 按名字找到的
	Missing    []string // 没找到的名字
	Substitute *Font    // 代替缺的字体、补缺的字；一个中文字体都没有时为 nil
	Name       string   // Substitute 的家族名
}

// Find 按名字找字体。own 是字幕和视频自己带的，最先看。有找不到的就重新扫描一次再找：可能刚放进去。
func (x *Index) Find(ctx context.Context, names []string, own []Font) Match {
	if !x.current() {
		ctx, cancel := context.WithTimeout(ctx, firstWait)
		defer cancel()
		for ctx.Err() == nil && !x.current() { // 正在进行的那一次扫的可能还是旧路径
			x.Rescan(ctx)
		}
		return x.find(names, own)
	}
	m := x.find(names, own)
	x.mu.Lock()
	stale := time.Since(x.scanned) > rescanEvery
	x.mu.Unlock()
	if stale && len(m.Missing) > 0 {
		ctx, cancel := context.WithTimeout(ctx, rescanWait)
		defer cancel()
		x.Rescan(ctx)
		m = x.find(names, own)
	}
	return m
}

// usable 是和设置对得上的那几处。换了路径还没扫到的不能用：扫完后旧字体的地址就失效了。
func (x *Index) usable() [sources]source {
	want := x.wanted(x.places())
	x.mu.Lock()
	defer x.mu.Unlock()
	found := x.found
	for i := range found {
		if !slices.Equal(want[i], found[i].roots) {
			found[i] = source{}
		}
	}
	return found
}

func (x *Index) find(names []string, own []Font) Match {
	found := x.usable()
	m := Match{Missing: []string{}}
	groups := [][]Font{own}
	for _, s := range found {
		groups = append(groups, s.fonts)
	}
	sent := map[string]bool{}
	for _, name := range names {
		var hit []Font
		for _, g := range groups {
			if hit = withName(g, name); len(hit) > 0 {
				break
			}
		}
		if len(hit) == 0 {
			m.Missing = append(m.Missing, name)
		}
		for _, f := range hit {
			if f.ID != "" && !sent[f.ID] { // 没有编号的是字幕自带的，不用另外发
				sent[f.ID] = true
				m.Fonts = append(m.Fonts, f)
			}
		}
	}
	m.Substitute, m.Name = substitute(found)
	return m
}

// withName 挑出名字对得上的字体文件：同一家族的常规、粗体、斜体都要，重复的只留一份。
func withName(list []Font, name string) (out []Font) {
	seen := map[string]bool{}
	for _, f := range list {
		fresh := false
		for _, face := range f.Faces {
			if !face.named(name) {
				continue
			}
			if key := fmt.Sprint(face.Weight, face.Italic); !seen[key] {
				seen[key], fresh = true, true
			}
		}
		if fresh {
			out = append(out, f)
		}
	}
	return out
}

func (f Face) named(name string) bool {
	return slices.ContainsFunc(f.Names, func(n string) bool { return equalName(n, name) })
}

// equalName 和 libass 一样，只有英文字母不分大小写。
func equalName(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	lower := func(c byte) byte {
		if c >= 'A' && c <= 'Z' {
			return c + 32
		}
		return c
	}
	for i := range len(a) {
		if lower(a[i]) != lower(b[i]) {
			return false
		}
	}
	return true
}

// 系统字体里优先用这几个
var commonChinese = []string{"Noto Sans CJK SC", "Noto Sans SC", "Source Han Sans SC", "Source Han Sans CN", "Microsoft YaHei", "PingFang SC", "WenQuanYi Micro Hei"}

// substitute 挑代替用的字体：备用字体 → 系统字体 → 字体路径。
func substitute(found [sources]source) (*Font, string) {
	if s := found[fromBackup]; s.single && len(s.fonts) > 0 {
		return &s.fonts[0], s.fonts[0].Faces[0].Names[0]
	}
	for _, i := range []int{fromBackup, fromSystem, fromMain} {
		list := found[i].fonts
		if i != fromBackup {
			for _, name := range commonChinese {
				if f, face := regular(list, func(f Face) bool { return f.named(name) }); f != nil {
					return f, face
				}
			}
		}
		if f, face := regular(list, func(f Face) bool { return f.Chinese }); f != nil {
			return f, face
		}
	}
	return nil, ""
}

// regular 在符合条件的字体里挑最接近常规粗细、不斜的，返回文件和家族名。
func regular(list []Font, ok func(Face) bool) (best *Font, name string) {
	least := 1 << 30
	for i := range list {
		for _, f := range list[i].Faces {
			off := max(f.Weight-400, 400-f.Weight)
			if f.Italic {
				off += 1000
			}
			if off < least && ok(f) {
				best, name, least = &list[i], f.Names[0], off
			}
		}
	}
	return best, name
}
