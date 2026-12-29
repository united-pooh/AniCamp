// Package logx 是 AniCamp 的日志：一条日志同时进三个地方——
// 终端（charmbracelet/log 上色）、滚动的日志文件（可导出）、内存环形缓冲（网页实时查看）。
// 进入任何输出之前先脱敏，密码、token、密钥一律不落盘。
package logx

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	charmlog "charm.land/log/v2"
	"github.com/charmbracelet/colorprofile"
	"gopkg.in/natefinch/lumberjack.v2"
)

const fileName = "anicamp.log"

// OpMod 是操作日志的模块名：网页和 MCP 做的每个改动都记在它下面，日志页的「只看操作」按它筛选。
const OpMod = "action"

type Attr struct {
	K string `json:"k"`
	V string `json:"v"`
}

type Entry struct {
	Seq   int64     `json:"seq"`
	Time  time.Time `json:"time"`
	Level string    `json:"level"`
	Mod   string    `json:"mod"`
	Msg   string    `json:"msg"`
	Attrs []Attr    `json:"attrs"`
}

type Query struct {
	MinLevel slog.Level
	Mod      string // 只要这个模块的；空 = 全部
	Text     string // 在模块、消息和字段里找（不区分大小写）
	Since    int64  // 只要 Seq 大于它的
	Limit    int    // 只留最新的这么多条；0 不限
}

type Options struct {
	Dir        string    // 日志文件目录
	Console    io.Writer // 终端输出；nil 不输出
	Level      slog.Level
	ForceColor bool // 管道 / docker logs 里也强制上色
	Capacity   int  // 内存缓冲条数，默认 2000
	MaxSizeMB  int  // 单个日志文件上限，默认 10
	MaxBackups int  // 保留的旧文件个数，默认 5
	MaxAgeDays int  // 旧文件保留天数，默认 30
}

type Store struct {
	opts Options
	file *lumberjack.Logger

	mu   sync.Mutex
	ring []Entry
	head int // 最旧一条的位置
	n    int
	seq  int64
	subs map[chan Entry]struct{}

	handler slog.Handler
}

func New(o Options) (*Store, error) {
	if o.Capacity <= 0 {
		o.Capacity = 2000
	}
	if o.MaxSizeMB <= 0 {
		o.MaxSizeMB = 10
	}
	if o.MaxBackups <= 0 {
		o.MaxBackups = 5
	}
	if o.MaxAgeDays <= 0 {
		o.MaxAgeDays = 30
	}
	if err := os.MkdirAll(o.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("创建日志目录失败：%w", err)
	}
	s := &Store{opts: o, ring: make([]Entry, o.Capacity), subs: map[chan Entry]struct{}{}}
	s.file = &lumberjack.Logger{
		Filename: filepath.Join(o.Dir, fileName), MaxSize: o.MaxSizeMB, MaxBackups: o.MaxBackups, MaxAge: o.MaxAgeDays,
	}

	hs := []slog.Handler{
		slog.NewTextHandler(s.file, &slog.HandlerOptions{Level: o.Level}),
		&ringHandler{s: s, level: o.Level},
	}
	if o.Console != nil {
		c := charmlog.NewWithOptions(o.Console, charmlog.Options{
			Level: charmlog.Level(o.Level), ReportTimestamp: true, TimeFormat: "01-02 15:04:05",
		})
		if o.ForceColor {
			c.SetColorProfile(colorprofile.TrueColor)
		}
		hs = append(hs, c)
	}
	s.handler = redactHandler{fanout(hs)}
	return s, nil
}

// Handler 给 slog.SetDefault 用。
func (s *Store) Handler() slog.Handler { return s.handler }

func (s *Store) Close() error { return s.file.Close() }

// L 取一个带模块名的日志器：logx.L("tracker").Info("…")。
func L(mod string) *slog.Logger { return slog.Default().With("mod", mod) }

type fanout []slog.Handler

func (f fanout) Enabled(ctx context.Context, l slog.Level) bool {
	for _, h := range f {
		if h.Enabled(ctx, l) {
			return true
		}
	}
	return false
}

func (f fanout) Handle(ctx context.Context, r slog.Record) error {
	for _, h := range f {
		if h.Enabled(ctx, r.Level) {
			_ = h.Handle(ctx, r.Clone())
		}
	}
	return nil
}

func (f fanout) WithAttrs(a []slog.Attr) slog.Handler {
	out := make(fanout, len(f))
	for i, h := range f {
		out[i] = h.WithAttrs(a)
	}
	return out
}

func (f fanout) WithGroup(name string) slog.Handler {
	out := make(fanout, len(f))
	for i, h := range f {
		out[i] = h.WithGroup(name)
	}
	return out
}

// ringHandler 把日志写进内存环形缓冲并推给订阅者。
type ringHandler struct {
	s     *Store
	level slog.Level
	attrs []Attr
	group string
}

func (h *ringHandler) Enabled(_ context.Context, l slog.Level) bool { return l >= h.level }

func flatten(prefix string, a slog.Attr, out *[]Attr) {
	v := a.Value.Resolve()
	key := a.Key
	if prefix != "" {
		key = prefix + "." + key
	}
	if v.Kind() == slog.KindGroup {
		for _, g := range v.Group() {
			flatten(key, g, out)
		}
		return
	}
	*out = append(*out, Attr{K: key, V: v.String()})
}

func (h *ringHandler) Handle(_ context.Context, r slog.Record) error {
	e := Entry{Time: r.Time, Level: levelName(r.Level), Msg: r.Message, Attrs: append([]Attr(nil), h.attrs...)}
	r.Attrs(func(a slog.Attr) bool {
		flatten(h.group, a, &e.Attrs)
		return true
	})
	// mod 单独成列，不再混在字段里
	kept := e.Attrs[:0]
	for _, a := range e.Attrs {
		if a.K == "mod" {
			e.Mod = a.V
			continue
		}
		kept = append(kept, a)
	}
	e.Attrs = kept
	h.s.push(e)
	return nil
}

func (h *ringHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *h
	c.attrs = append([]Attr(nil), h.attrs...)
	for _, a := range attrs {
		flatten(h.group, a, &c.attrs)
	}
	return &c
}

func (h *ringHandler) WithGroup(name string) slog.Handler {
	c := *h
	if c.group != "" {
		name = c.group + "." + name
	}
	c.group = name
	return &c
}

func levelName(l slog.Level) string {
	switch {
	case l >= slog.LevelError:
		return "ERROR"
	case l >= slog.LevelWarn:
		return "WARN"
	case l >= slog.LevelInfo:
		return "INFO"
	}
	return "DEBUG"
}

// ParseLevel 把 DEBUG / INFO / WARN / ERROR 转成 slog 级别，认不出来按 DEBUG（即全部）。
func ParseLevel(name string) slog.Level { return levelOf(strings.ToUpper(strings.TrimSpace(name))) }

func levelOf(name string) slog.Level {
	switch name {
	case "ERROR":
		return slog.LevelError
	case "WARN":
		return slog.LevelWarn
	case "INFO":
		return slog.LevelInfo
	}
	return slog.LevelDebug
}

func (s *Store) push(e Entry) {
	s.mu.Lock()
	s.seq++
	e.Seq = s.seq
	if s.n < len(s.ring) {
		s.ring[(s.head+s.n)%len(s.ring)] = e
		s.n++
	} else {
		s.ring[s.head] = e
		s.head = (s.head + 1) % len(s.ring)
	}
	for ch := range s.subs {
		select {
		case ch <- e:
		default: // 订阅者太慢就丢，不拖累写日志的人
		}
	}
	s.mu.Unlock()
}

func (e Entry) matches(q Query) bool {
	if levelOf(e.Level) < q.MinLevel || e.Seq <= q.Since || q.Mod != "" && e.Mod != q.Mod {
		return false
	}
	if q.Text == "" {
		return true
	}
	needle := strings.ToLower(q.Text)
	if strings.Contains(strings.ToLower(e.Mod+" "+e.Msg), needle) {
		return true
	}
	for _, a := range e.Attrs {
		if strings.Contains(strings.ToLower(a.K+"="+a.V), needle) {
			return true
		}
	}
	return false
}

// Entries 按时间从旧到新返回缓冲里符合条件的日志。
func (s *Store) Entries(q Query) []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Entry, 0, s.n)
	for i := 0; i < s.n; i++ {
		if e := s.ring[(s.head+i)%len(s.ring)]; e.matches(q) {
			out = append(out, e)
		}
	}
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[len(out)-q.Limit:]
	}
	return out
}

// Subscribe 订阅之后新产生的日志；用完要调 cancel。
func (s *Store) Subscribe() (<-chan Entry, func()) {
	ch := make(chan Entry, 256)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	}
}

// Matches 让订阅方用同一套规则过滤实时推送的日志。
func (e Entry) Matches(q Query) bool { return e.matches(q) }

// Export 把保留下来的所有日志文件，按时间从旧到新写到 w。
func (s *Store) Export(w io.Writer) error {
	files, err := filepath.Glob(filepath.Join(s.opts.Dir, "anicamp-*.log"))
	if err != nil {
		return err
	}
	sort.Strings(files) // 旧文件名里带时间戳，字典序就是时间序
	files = append(files, filepath.Join(s.opts.Dir, fileName))
	for _, p := range files {
		f, err := os.Open(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		_, err = io.Copy(w, f)
		f.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
