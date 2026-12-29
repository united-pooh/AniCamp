package api

import (
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"sync"
)

// 比这更小的响应压了也省不下一个网络包
const minCompress = 1400

var gzipPool = sync.Pool{New: func() any {
	z, _ := gzip.NewWriterLevel(io.Discard, 5)
	return z
}}

// compress 用 gzip 传文字类内容（接口的 JSON、网页脚本和样式）和 wasm；视频、图片、日志流原样放行。
func compress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") || r.Header.Get("Range") != "" {
			next.ServeHTTP(w, r)
			return
		}
		cw := &compressWriter{ResponseWriter: w}
		defer cw.close()
		next.ServeHTTP(cw, r)
	})
}

type compressWriter struct {
	http.ResponseWriter
	code    int
	decided bool // 已经定下压不压
	z       *gzip.Writer
}

func (w *compressWriter) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
}

func (w *compressWriter) Write(b []byte) (int, error) {
	w.decide(len(b))
	if w.z != nil {
		return w.z.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

// ReadFrom 让不压缩的大文件（视频）继续走系统的零拷贝发送。
func (w *compressWriter) ReadFrom(r io.Reader) (int64, error) {
	w.decide(minCompress)
	if w.z != nil {
		return io.Copy(w.z, r)
	}
	return io.Copy(w.ResponseWriter, r)
}

// decide 在真正开始发内容时定下压不压，first 是第一块内容的长度。
func (w *compressWriter) decide(first int) {
	if w.decided {
		return
	}
	w.decided = true
	if w.code == 0 {
		w.code = http.StatusOK
	}
	h := w.Header()
	if text(h.Get("Content-Type")) && h.Get("Content-Encoding") == "" {
		h.Add("Vary", "Accept-Encoding")
		if w.code == http.StatusOK && first >= minCompress {
			h.Set("Content-Encoding", "gzip")
			h.Del("Content-Length")
			h.Del("Accept-Ranges")
			w.z = gzipPool.Get().(*gzip.Writer)
			w.z.Reset(w.ResponseWriter)
		}
	}
	w.ResponseWriter.WriteHeader(w.code)
}

func text(contentType string) bool {
	t, _, _ := strings.Cut(contentType, ";")
	switch t {
	case "application/json", "text/javascript", "application/javascript", "text/css", "text/html", "text/vtt",
		"image/svg+xml", "application/vnd.apple.mpegurl", "application/wasm":
		return true
	}
	return false
}

func (w *compressWriter) Flush() {
	w.decide(0)
	if w.z != nil {
		_ = w.z.Flush()
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *compressWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *compressWriter) close() {
	if !w.decided && w.code != 0 { // 只有状态码、没有内容
		w.decided = true
		w.ResponseWriter.WriteHeader(w.code)
	}
	if w.z != nil {
		_ = w.z.Close()
		gzipPool.Put(w.z)
		w.z = nil
	}
}
