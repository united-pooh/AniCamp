package api

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/config"
)

func TestCompress(t *testing.T) {
	long := strings.Repeat("葬送的芙莉莲 ", 500)
	dir := t.TempDir()
	video := filepath.Join(dir, "a.mp4")
	if err := os.WriteFile(video, []byte(long), 0o644); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"t": long})
	})
	mux.HandleFunc("/short", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, 1) })
	mux.HandleFunc("/bad", func(w http.ResponseWriter, r *http.Request) { writeErr(w, http.StatusBadRequest, long) })
	mux.HandleFunc("/empty", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("/video", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, video) })
	mux.HandleFunc("/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: "+long+"\n\n")
		w.(http.Flusher).Flush()
	})
	srv := httptest.NewServer(compress(mux))
	defer srv.Close()

	for _, x := range []struct {
		path, accept, rng string
		code              int
		gzip              bool
	}{
		{"/json", "gzip", "", 200, true},
		{"/json", "", "", 200, false},
		{"/short", "gzip", "", 200, false},
		{"/bad", "gzip", "", 400, false},
		{"/empty", "gzip", "", 204, false},
		{"/video", "gzip", "", 200, false},
		{"/video", "gzip", "bytes=0-9", 206, false},
		{"/events", "gzip", "", 200, false},
	} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+x.path, nil)
		req.Header.Set("Accept-Encoding", x.accept)
		if x.rng != "" {
			req.Header.Set("Range", x.rng)
		}
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		var body io.Reader = resp.Body
		zipped := resp.Header.Get("Content-Encoding") == "gzip"
		if zipped {
			if body, err = gzip.NewReader(resp.Body); err != nil {
				t.Fatal(err)
			}
		}
		raw, err := io.ReadAll(body)
		resp.Body.Close()
		if err != nil {
			t.Errorf("%s：%v", x.path, err)
		}
		if resp.StatusCode != x.code || zipped != x.gzip {
			t.Errorf("%s（Accept-Encoding %q）状态 %d 压缩 %v，应为 %d %v", x.path, x.accept, resp.StatusCode, zipped, x.code, x.gzip)
		}
		if x.path == "/json" && !strings.Contains(string(raw), long) {
			t.Errorf("%s 解出来的内容不对", x.path)
		}
	}
}

func TestStaticCaching(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"index.html": "<html>", "assets/index-abc.js": "1"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{cfg: config.Config{WebDir: dir}}
	for _, x := range []struct {
		path  string
		code  int
		cache string
	}{
		{"/", 200, "no-cache"},
		{"/works/3", 200, "no-cache"},
		{"/assets/index-abc.js", 200, "public, max-age=31536000, immutable"},
		// 更新后旧页面还会来要旧文件：给 404，不能拿首页的 HTML 顶替
		{"/assets/PlayPage-old.js", 404, ""},
	} {
		w := httptest.NewRecorder()
		s.handleStatic(w, httptest.NewRequest(http.MethodGet, x.path, nil))
		if w.Code != x.code || w.Header().Get("Cache-Control") != x.cache {
			t.Errorf("%s → %d %q，应为 %d %q", x.path, w.Code, w.Header().Get("Cache-Control"), x.code, x.cache)
		}
	}
}
