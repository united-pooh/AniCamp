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

	"github.com/united-pooh/anicamp/server/internal/account"
	"github.com/united-pooh/anicamp/server/internal/catalog"
	"github.com/united-pooh/anicamp/server/internal/config"
	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/media"
	"github.com/united-pooh/anicamp/server/internal/meta/bgm"
	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/source"
	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/tasks"
	"github.com/united-pooh/anicamp/server/internal/tracker"
)

const sessionCookie = "anicamp_session"

type ctxKey string

const userKey ctxKey = "user"

// Deps 是 HTTP 层依赖的各个服务。
type Deps struct {
	Config  config.Config
	Store   *store.Store
	Reg     *downloader.Registry
	Tasks   *tasks.Service
	Hub     *netx.Hub
	Status  *netx.StatusBoard
	Syncer  *catalog.Syncer
	Sources *source.Service
	Tracker *tracker.Tracker
	Bgm     *bgm.Client
	Media   *media.Service
	Account *account.Sync
	Logs    *logx.Store
}

type Server struct {
	cfg     config.Config
	st      *store.Store
	reg     *downloader.Registry
	tasks   *tasks.Service
	hub     *netx.Hub
	status  *netx.StatusBoard
	syncer  *catalog.Syncer
	sources *source.Service
	tracker *tracker.Tracker
	bgm     *bgm.Client
	media   *media.Service
	account *account.Sync
	logs    *logx.Store
	mux     *http.ServeMux
}

func New(d Deps) *Server {
	s := &Server{
		cfg: d.Config, st: d.Store, reg: d.Reg, tasks: d.Tasks, hub: d.Hub, status: d.Status,
		syncer: d.Syncer, sources: d.Sources, tracker: d.Tracker, bgm: d.Bgm, media: d.Media, account: d.Account, logs: d.Logs,
		mux: http.NewServeMux(),
	}
	s.routes()
	s.ReloadDownloaders()
	s.ReloadProxy()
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

	// A4 / A5 / D28 / G
	m.Handle("GET /api/v1/settings", s.auth(http.HandlerFunc(s.handleGetSettings)))
	m.Handle("PUT /api/v1/settings", s.auth(http.HandlerFunc(s.handlePutSettings)))
	m.Handle("GET /api/v1/transcode", s.auth(http.HandlerFunc(s.handleGetTranscode)))
	m.Handle("PUT /api/v1/transcode", s.auth(http.HandlerFunc(s.handlePutTranscode)))
	m.Handle("DELETE /api/v1/transcode/cache", s.auth(http.HandlerFunc(s.handleClearTranscodeCache)))
	m.Handle("POST /api/v1/downloaders/test", s.auth(http.HandlerFunc(s.handleTestDownloader)))
	m.Handle("POST /api/v1/proxy/test", s.auth(http.HandlerFunc(s.handleTestProxy)))
	m.Handle("GET /api/v1/diagnostics", s.auth(http.HandlerFunc(s.handleDiagnostics)))
	m.Handle("POST /api/v1/catalog/sync", s.auth(http.HandlerFunc(s.handleCatalogSync)))
	m.Handle("POST /api/v1/library/verify", s.auth(http.HandlerFunc(s.handleVerifyLibrary)))
	m.Handle("POST /api/v1/backup", s.auth(http.HandlerFunc(s.handleBackup)))
	m.Handle("GET /api/v1/backups", s.auth(http.HandlerFunc(s.handleListBackups)))
	m.Handle("GET /api/v1/backups/{name}", s.auth(http.HandlerFunc(s.handleDownloadBackup)))
	m.Handle("POST /api/v1/account/bgm/sync", s.auth(http.HandlerFunc(s.handleAccountSync)))

	// F1 首页：我的追番 + 放送日历（§8.3 / §8.4）
	m.Handle("GET /api/v1/home", s.auth(http.HandlerFunc(s.handleHome)))
	m.Handle("POST /api/v1/home/seen", s.auth(http.HandlerFunc(s.handleHomeSeen)))
	m.Handle("POST /api/v1/tracker/refresh", s.auth(http.HandlerFunc(s.handleTrackerRefresh)))
	m.Handle("GET /api/v1/pending", s.auth(http.HandlerFunc(s.handlePending)))

	// B 作品 / 系列
	m.Handle("GET /api/v1/works", s.auth(http.HandlerFunc(s.handleListWorks)))
	m.Handle("GET /api/v1/works/{id}", s.auth(http.HandlerFunc(s.handleWorkDetail)))
	m.Handle("PUT /api/v1/works/{id}/collection", s.auth(http.HandlerFunc(s.handleSetCollection)))
	m.Handle("PUT /api/v1/works/{id}/favorite", s.auth(http.HandlerFunc(s.handleSetFavorite)))
	m.Handle("PUT /api/v1/works/{id}/prefs", s.auth(http.HandlerFunc(s.handleWorkPrefs)))
	m.Handle("GET /api/v1/works/{id}/sources", s.auth(http.HandlerFunc(s.handleWorkSources)))
	m.Handle("GET /api/v1/works/{id}/credits", s.auth(http.HandlerFunc(s.handleCredits)))
	m.Handle("PUT /api/v1/works/{id}/sources/mikan", s.auth(http.HandlerFunc(s.handleSetMikan)))
	m.Handle("POST /api/v1/works/{id}/sources/rss", s.auth(http.HandlerFunc(s.handleAddRSS)))
	m.Handle("DELETE /api/v1/works/{id}/sources/rss/{rid}", s.auth(http.HandlerFunc(s.handleDeleteRSS)))
	m.Handle("POST /api/v1/works/{id}/refresh", s.auth(http.HandlerFunc(s.handleRefreshWork)))
	m.Handle("POST /api/v1/works/{id}/download-missing", s.auth(http.HandlerFunc(s.handleDownloadMissing)))
	m.Handle("POST /api/v1/works/{id}/merge", s.auth(http.HandlerFunc(s.handleMergeWork)))
	m.Handle("DELETE /api/v1/works/{id}", s.auth(http.HandlerFunc(s.handleDeleteWork)))
	m.Handle("GET /api/v1/mikan/search", s.auth(http.HandlerFunc(s.handleMikanSearch)))
	m.Handle("POST /api/v1/mikan/import", s.auth(http.HandlerFunc(s.handleMikanImport)))
	m.Handle("GET /api/v1/series", s.auth(http.HandlerFunc(s.handleListSeries)))
	m.Handle("GET /api/v1/series/{id}", s.auth(http.HandlerFunc(s.handleSeriesDetail)))
	m.Handle("PUT /api/v1/series/{id}", s.auth(http.HandlerFunc(s.handleEditSeries)))
	m.Handle("POST /api/v1/series/{id}/merge", s.auth(http.HandlerFunc(s.handleMergeSeries)))
	m.Handle("DELETE /api/v1/series/{id}/works/{workId}", s.auth(http.HandlerFunc(s.handleRemoveFromSeries)))
	m.Handle("POST /api/v1/series", s.auth(http.HandlerFunc(s.handleCreateSeries)))
	m.Handle("GET /api/v1/episodes/{id}", s.auth(http.HandlerFunc(s.handleEpisodeDetail)))
	// 获取元数据（补齐 / 覆盖）与自定义图片
	m.Handle("POST /api/v1/works/{id}/metadata", s.auth(s.metadataHandler(false)))
	m.Handle("POST /api/v1/episodes/{id}/metadata", s.auth(s.metadataHandler(true)))
	m.Handle("PUT /api/v1/episodes/{id}/image", s.auth(http.HandlerFunc(s.handlePutEpisodeImage)))
	m.Handle("DELETE /api/v1/episodes/{id}/image", s.auth(http.HandlerFunc(s.handleDeleteEpisodeImage)))
	m.Handle("GET /api/v1/works/{id}/image", s.auth(http.HandlerFunc(s.handleGetWorkImage)))
	m.Handle("PUT /api/v1/works/{id}/image", s.auth(http.HandlerFunc(s.handlePutWorkImage)))
	m.Handle("DELETE /api/v1/works/{id}/image", s.auth(http.HandlerFunc(s.handleDeleteWorkImage)))
	m.Handle("GET /api/v1/episodes/{id}/cover", s.auth(http.HandlerFunc(s.handleEpisodeCover)))
	m.Handle("GET /api/v1/img", s.auth(http.HandlerFunc(s.handleImage)))

	// D
	// 运行日志：所有登录用户可看；日志在写入前已脱敏（密码 / token 不会出现）
	m.Handle("GET /api/v1/logs", s.auth(http.HandlerFunc(s.handleLogs)))
	m.Handle("GET /api/v1/logs/stream", s.auth(http.HandlerFunc(s.handleLogStream)))
	m.Handle("GET /api/v1/logs/export", s.auth(http.HandlerFunc(s.handleLogExport)))
	m.Handle("GET /api/v1/tasks", s.auth(http.HandlerFunc(s.handleListTasks)))
	m.Handle("POST /api/v1/tasks", s.auth(http.HandlerFunc(s.handleCreateTask)))
	m.Handle("POST /api/v1/tasks/batch", s.auth(http.HandlerFunc(s.handleCreateTasks)))
	m.Handle("POST /api/v1/tasks/{id}/pause", s.auth(http.HandlerFunc(s.handleTaskOp("pause"))))
	m.Handle("POST /api/v1/tasks/{id}/resume", s.auth(http.HandlerFunc(s.handleTaskOp("resume"))))
	m.Handle("POST /api/v1/tasks/{id}/retry", s.auth(http.HandlerFunc(s.handleTaskOp("retry"))))
	m.Handle("DELETE /api/v1/tasks/{id}", s.auth(http.HandlerFunc(s.handleDeleteTask)))

	// C / E
	m.Handle("GET /api/v1/files/{id}", s.auth(http.HandlerFunc(s.handleFileInfo)))
	m.Handle("PUT /api/v1/files/{id}", s.auth(http.HandlerFunc(s.handleRemapFile)))
	m.Handle("DELETE /api/v1/files/{id}", s.auth(http.HandlerFunc(s.handleDeleteFile)))
	m.Handle("GET /api/v1/files/{id}/stream", s.auth(http.HandlerFunc(s.handleStream)))
	m.Handle("GET /api/v1/files/{id}/probe", s.auth(http.HandlerFunc(s.handleProbe)))
	m.Handle("GET /api/v1/files/{id}/hls-status", s.auth(http.HandlerFunc(s.handleHLSStatus)))
	m.Handle("GET /api/v1/files/{id}/hls/{name}", s.auth(http.HandlerFunc(s.handleHLS)))
	m.Handle("GET /api/v1/files/{id}/subtitles/{track}", s.auth(http.HandlerFunc(s.handleSubtitle)))
	m.Handle("GET /api/v1/files/{id}/skips", s.auth(http.HandlerFunc(s.handleGetSkips)))
	m.Handle("POST /api/v1/files/{id}/skips", s.auth(http.HandlerFunc(s.handleSetSkip)))
	m.Handle("DELETE /api/v1/files/{id}/skips/{kind}", s.auth(http.HandlerFunc(s.handleDeleteSkip)))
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
