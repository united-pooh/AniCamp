// Package api 是 HTTP 层：/api/v1 下的 JSON 接口 + 前端静态资源托管。
package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/united-pooh/anicamp/server/internal/config"
	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/tasks"
)

const sessionCookie = "anicamp_session"

type ctxKey string

const userKey ctxKey = "user"

type Server struct {
	cfg   config.Config
	st    *store.Store
	reg   *downloader.Registry
	tasks *tasks.Service
	mux   *http.ServeMux
}

func New(cfg config.Config, st *store.Store, reg *downloader.Registry, svc *tasks.Service) *Server {
	s := &Server{cfg: cfg, st: st, reg: reg, tasks: svc, mux: http.NewServeMux()}
	s.routes()
	s.ReloadDownloaders()
	return s
}

func (s *Server) Handler() http.Handler { return s.mux }

func (s *Server) routes() {
	m := s.mux

	m.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})

	// A1 / A2
	m.HandleFunc("GET /api/v1/auth/me", s.handleMe)
	m.HandleFunc("POST /api/v1/auth/setup", s.handleSetup)
	m.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	m.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)

	// A4
	m.Handle("GET /api/v1/settings", s.auth(http.HandlerFunc(s.handleGetSettings)))
	m.Handle("PUT /api/v1/settings", s.auth(http.HandlerFunc(s.handlePutSettings)))
	m.Handle("POST /api/v1/downloaders/test", s.auth(http.HandlerFunc(s.handleTestDownloader)))

	// B / F
	m.Handle("GET /api/v1/home", s.auth(http.HandlerFunc(s.handleHome)))
	m.Handle("GET /api/v1/works", s.auth(http.HandlerFunc(s.handleListWorks)))
	m.Handle("GET /api/v1/works/{id}", s.auth(http.HandlerFunc(s.handleWorkDetail)))
	m.Handle("POST /api/v1/works/{id}/follow", s.auth(http.HandlerFunc(s.handleFollow)))
	m.Handle("GET /api/v1/series", s.auth(http.HandlerFunc(s.handleListSeries)))
	m.Handle("GET /api/v1/series/{id}", s.auth(http.HandlerFunc(s.handleSeriesDetail)))

	// D
	m.Handle("GET /api/v1/tasks", s.auth(http.HandlerFunc(s.handleListTasks)))
	m.Handle("POST /api/v1/tasks", s.auth(http.HandlerFunc(s.handleCreateTask)))
	m.Handle("POST /api/v1/tasks/{id}/pause", s.auth(http.HandlerFunc(s.handleTaskOp("pause"))))
	m.Handle("POST /api/v1/tasks/{id}/resume", s.auth(http.HandlerFunc(s.handleTaskOp("resume"))))
	m.Handle("POST /api/v1/tasks/{id}/retry", s.auth(http.HandlerFunc(s.handleTaskOp("retry"))))
	m.Handle("DELETE /api/v1/tasks/{id}", s.auth(http.HandlerFunc(s.handleDeleteTask)))

	// C / E
	m.Handle("GET /api/v1/files/{id}", s.auth(http.HandlerFunc(s.handleFileInfo)))
	m.Handle("GET /api/v1/files/{id}/stream", s.auth(http.HandlerFunc(s.handleStream)))
	m.Handle("POST /api/v1/progress", s.auth(http.HandlerFunc(s.handleProgress)))
	m.Handle("POST /api/v1/progress/mark", s.auth(http.HandlerFunc(s.handleMarkProgress)))
	m.Handle("POST /api/v1/progress/reset", s.auth(http.HandlerFunc(s.handleResetProgress)))
	m.Handle("GET /api/v1/continue", s.auth(http.HandlerFunc(s.handleContinue)))
	m.Handle("POST /api/v1/library/reset", s.auth(http.HandlerFunc(s.handleLibraryReset)))

	m.HandleFunc("/", s.handleStatic)
}

// ---- 中间件与工具 ----

func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, err := s.currentUser(r)
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "未登录或会话已过期")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey, u)))
	})
}

func (s *Server) currentUser(r *http.Request) (*store.User, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return nil, store.ErrNotFound
	}
	return s.st.SessionUser(c.Value)
}

func userFrom(ctx context.Context) *store.User {
	u, _ := ctx.Value(userKey).(*store.User)
	return u
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func readJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	return json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(dst)
}

func (s *Server) setSession(w http.ResponseWriter, userID int64) error {
	token, err := s.st.CreateSession(userID, s.cfg.SessionTTL)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(s.cfg.SessionTTL.Seconds()),
	})
	return nil
}

func (s *Server) clearSession(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		_ = s.st.DeleteSession(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
}

// handleStatic 托管前端构建产物；未知路径回落到 index.html（SPA 路由）。
func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		http.NotFound(w, r)
		return
	}
	clean := filepath.Clean(strings.TrimPrefix(r.URL.Path, "/"))
	if clean == "." || clean == "/" {
		clean = "index.html"
	}
	full := filepath.Join(s.cfg.WebDir, clean)
	if info, err := os.Stat(full); err == nil && !info.IsDir() {
		http.ServeFile(w, r, full)
		return
	}
	index := filepath.Join(s.cfg.WebDir, "index.html")
	if _, err := os.Stat(index); err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "AniCamp 服务端已运行。前端尚未构建：在 web/ 下执行 npm run build。\n")
		return
	}
	http.ServeFile(w, r, index)
}
