// Package trace 记录一次操作里每个步骤的起止时间，用来找慢在哪。
//
// 默认关闭，几乎没有开销；设 ANICAMP_TRACE=<文件> 后每个步骤写一行 JSON，
// 用 cmd/tracereport 聚合关键路径、画泳道图。
package trace

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Span 是一个步骤。时间是 Unix 微秒。
type Span struct {
	Trace  string         `json:"trace"`
	ID     string         `json:"id"`
	Parent string         `json:"parent,omitempty"`
	Name   string         `json:"name"`
	Start  int64          `json:"start"`
	End    int64          `json:"end"`
	Attrs  map[string]any `json:"attrs,omitempty"`

	gid  uint64
	prev *Span
}

type ctxKey struct{}

var (
	enabled atomic.Bool

	outMu sync.Mutex
	out   *bufio.Writer

	// 数据库方法不带 context，靠「这个 goroutine 正在做哪一步」把查询挂到对的父步骤下。只在开启时用。
	curMu   sync.Mutex
	current = map[uint64]*Span{}
)

// Open 开始往文件里记；返回的函数把缓冲写完。
func Open(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("打不开 trace 文件：%w", err)
	}
	outMu.Lock()
	out = bufio.NewWriterSize(f, 1<<20)
	outMu.Unlock()
	enabled.Store(true)
	stop := make(chan struct{})
	flush := func() {
		outMu.Lock()
		defer outMu.Unlock()
		_ = out.Flush()
	}
	go func() {
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				flush()
			}
		}
	}()
	return func() {
		enabled.Store(false)
		close(stop)
		flush()
		_ = f.Close()
	}, nil
}

func Enabled() bool { return enabled.Load() }

// Start 开始一个步骤；父步骤取自 ctx，没有就取当前 goroutine 正在做的那一步。kv 是成对的附加信息。
func Start(ctx context.Context, name string, kv ...any) (context.Context, *Span) {
	if !enabled.Load() {
		return ctx, nil
	}
	parent, _ := ctx.Value(ctxKey{}).(*Span)
	if parent == nil {
		parent = running()
	}
	s := &Span{ID: newID(8), Name: name, Start: time.Now().UnixMicro()}
	if parent != nil {
		s.Trace, s.Parent = parent.Trace, parent.ID
	} else {
		s.Trace = newID(16)
	}
	s.Set(kv...)
	s.bind()
	return context.WithValue(ctx, ctxKey{}, s), s
}

// Set 补附加信息；未开启时 s 为 nil，什么都不做。
func (s *Span) Set(kv ...any) {
	if s == nil || len(kv) == 0 {
		return
	}
	if s.Attrs == nil {
		s.Attrs = map[string]any{}
	}
	for i := 0; i+1 < len(kv); i += 2 {
		s.Attrs[fmt.Sprint(kv[i])] = kv[i+1]
	}
}

// Finish 结束这个步骤，要和 Start 在同一个 goroutine 里调用。
func (s *Span) Finish() {
	if s == nil {
		return
	}
	s.End = time.Now().UnixMicro()
	curMu.Lock()
	if current[s.gid] == s {
		if s.prev != nil {
			current[s.gid] = s.prev
		} else {
			delete(current, s.gid)
		}
	}
	curMu.Unlock()
	raw, err := json.Marshal(s)
	if err != nil {
		return
	}
	outMu.Lock()
	defer outMu.Unlock()
	_, _ = out.Write(append(raw, '\n'))
}

func (s *Span) bind() {
	s.gid = goid()
	curMu.Lock()
	defer curMu.Unlock()
	s.prev = current[s.gid]
	current[s.gid] = s
}

func running() *Span {
	id := goid()
	curMu.Lock()
	defer curMu.Unlock()
	return current[id]
}

func goid() uint64 {
	var buf [40]byte
	b := bytes.TrimPrefix(buf[:runtime.Stack(buf[:], false)], []byte("goroutine "))
	b, _, _ = bytes.Cut(b, []byte(" "))
	n, _ := strconv.ParseUint(string(b), 10, 64)
	return n
}

func newID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Handler 给每个接口请求记一个步骤。请求带 W3C traceparent 时接在调用方的 trace 后面。
func Handler(mux http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := r.URL.Path; !enabled.Load() || strings.HasSuffix(p, "/logs/stream") || strings.HasSuffix(p, "/assistant/stream") {
			mux.ServeHTTP(w, r)
			return
		}
		ctx := r.Context()
		if p := strings.Split(r.Header.Get("traceparent"), "-"); len(p) == 4 {
			ctx = context.WithValue(ctx, ctxKey{}, &Span{Trace: p[1], ID: p[2]})
		}
		ctx, s := Start(ctx, r.Method, "url", r.URL.RequestURI())
		defer s.Finish()
		r = r.WithContext(ctx)
		mux.ServeHTTP(w, r)
		if r.Pattern != "" { // 路由匹配后才知道
			s.Name = r.Pattern
		}
		if s.Name == "/" {
			s.Name = "GET 静态文件"
		}
	})
}
