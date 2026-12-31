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
	"sync"

	"github.com/united-pooh/anicamp/server/internal/account"
	"github.com/united-pooh/anicamp/server/internal/assistant"
	"github.com/united-pooh/anicamp/server/internal/backup"
	"github.com/united-pooh/anicamp/server/internal/catalog"
	"github.com/united-pooh/anicamp/server/internal/config"
	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/library"
	"github.com/united-pooh/anicamp/server/internal/llm"
	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/mcpserver"
	"github.com/united-pooh/anicamp/server/internal/media"
	"github.com/united-pooh/anicamp/server/internal/meta/bgm"
	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/ops"
	"github.com/united-pooh/anicamp/server/internal/people"
	"github.com/united-pooh/anicamp/server/internal/source"
	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/tasks"
	"github.com/united-pooh/anicamp/server/internal/trace"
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
	People  *people.Service
	Logs    *logx.Store
	Ops     *ops.Service
	Backups *backup.Service
	Archive *library.Watcher
	MCP     *mcpserver.Server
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
	people  *people.Service
	logs    *logx.Store
	ops     *ops.Service
	backups *backup.Service
	archive *library.Watcher
	mux     *http.ServeMux

	assistant *assistant.Service

	homeMu sync.Mutex
	homes  map[int64]*homeData // 用户编号 → 上次算好的首页
}

func New(d Deps) *Server {
	s := &Server{
		cfg: d.Config, st: d.Store, reg: d.Reg, tasks: d.Tasks, hub: d.Hub, status: d.Status,
		syncer: d.Syncer, sources: d.Sources, tracker: d.Tracker, bgm: d.Bgm, media: d.Media, account: d.Account, people: d.People, logs: d.Logs, ops: d.Ops, backups: d.Backups, archive: d.Archive,
		mux: http.NewServeMux(), homes: map[int64]*homeData{},
	}
	s.assistant = assistant.New(assistant.Deps{Stream: llm.New(d.Hub).Stream, Connect: d.MCP.Connect, Config: s.assistantConfig})
	s.routes()
	s.mux.Handle("/mcp", d.MCP.Handler())
	s.ReloadDownloaders()
	s.ReloadProxy()
	return s
}

func (s *Server) Handler() http.Handler { return compress(s.mux) }

func (s *Server) routes() {
	m := s.mux

	m.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})

	// A1 / A2
	m.HandleFunc("GET /api/v1/auth/me", s.handleMe)
	s.opPublic("POST /api/v1/auth/setup", "创建管理员", s.handleSetup)
	s.opPublic("POST /api/v1/auth/login", "登录", s.handleLogin)
	s.opPublic("POST /api/v1/auth/logout", "退出登录", s.handleLogout)
	s.op("POST /api/v1/setup/next", "首次设置", s.handleSetupNext)

	// A4 / A5 / D28 / G
	m.Handle("GET /api/v1/settings", s.auth(http.HandlerFunc(s.handleGetSettings)))
	s.op("PUT /api/v1/settings", "保存设置", s.handlePutSettings)
	s.op("POST /api/v1/archive/confirm", "确认归档目录", s.handleConfirmArchive)
	m.Handle("GET /api/v1/transcode", s.auth(http.HandlerFunc(s.handleGetTranscode)))
	s.op("PUT /api/v1/transcode", "保存转码设置", s.handlePutTranscode)
	s.op("DELETE /api/v1/transcode/cache", "清空转码缓存", s.handleClearTranscodeCache)
	s.op("POST /api/v1/downloaders/test", "测试下载器", s.handleTestDownloader)
	s.op("POST /api/v1/proxy/test", "测试代理", s.handleTestProxy)
	m.Handle("GET /api/v1/diagnostics", s.auth(http.HandlerFunc(s.handleDiagnostics)))
	s.op("POST /api/v1/catalog/sync", "同步放送表", s.handleCatalogSync)
	s.op("POST /api/v1/library/verify", "检查文件", s.handleVerifyLibrary)
	m.Handle("GET /api/v1/library/extra", s.auth(http.HandlerFunc(s.handleGuessExtra)))
	s.op("POST /api/v1/library/adopt", "加入媒体库", s.handleAdopt)
	m.Handle("GET /api/v1/trash", s.auth(http.HandlerFunc(s.handleListTrash)))
	s.op("POST /api/v1/trash/restore", "从回收站恢复", s.handleRestoreTrash)
	s.op("DELETE /api/v1/trash", "清空回收站", s.handleEmptyTrash)
	s.op("POST /api/v1/backup", "备份", s.handleBackup)
	m.Handle("GET /api/v1/backups", s.auth(admin(s.handleListBackups)))
	m.Handle("GET /api/v1/backups/{name}", s.auth(admin(s.handleDownloadBackup)))
	s.op("POST /api/v1/account/bgm/sync", "从 bgm 拉取收藏", s.handleAccountSync)

	// F1 首页：我的追番 + 放送日历（§8.3 / §8.4）
	m.Handle("GET /api/v1/home", s.auth(http.HandlerFunc(s.handleHome)))
	m.Handle("GET /api/v1/home/art", s.auth(http.HandlerFunc(s.handleHomeArt)))
	m.Handle("POST /api/v1/home/seen", s.auth(http.HandlerFunc(s.handleHomeSeen)))
	s.op("POST /api/v1/tracker/refresh", "检测更新", s.handleTrackerRefresh)
	m.Handle("GET /api/v1/pending", s.auth(http.HandlerFunc(s.handlePending)))

	// B 作品 / 系列
	m.Handle("GET /api/v1/works", s.auth(http.HandlerFunc(s.handleListWorks)))
	m.Handle("GET /api/v1/works/{id}", s.auth(http.HandlerFunc(s.handleWorkDetail)))
	s.op("PUT /api/v1/works/{id}/collection", "设置收藏状态", s.handleSetCollection)
	s.op("PUT /api/v1/works/{id}/favorite", "设为最爱", s.handleSetFavorite)
	s.op("PUT /api/v1/works/{id}/prefs", "修改作品设置", s.handleWorkPrefs)
	m.Handle("GET /api/v1/works/{id}/sources", s.auth(http.HandlerFunc(s.handleWorkSources)))
	m.Handle("GET /api/v1/works/{id}/history", s.auth(http.HandlerFunc(s.handleWorkHistory)))
	m.Handle("GET /api/v1/works/{id}/credits", s.auth(http.HandlerFunc(s.handleCredits)))
	s.op("PUT /api/v1/works/{id}/sources/mikan", "更换蜜柑番剧", s.handleSetMikan)
	s.op("POST /api/v1/works/{id}/sources/rss", "添加 RSS", s.handleAddRSS)
	s.op("DELETE /api/v1/works/{id}/sources/rss/{rid}", "删除 RSS", s.handleDeleteRSS)
	s.op("POST /api/v1/works/{id}/refresh", "刷新下载源", s.handleRefreshWork)
	s.op("POST /api/v1/works/{id}/download-missing", "补下缺的集", s.handleDownloadMissing)
	s.op("POST /api/v1/works/{id}/merge", "合并作品", s.handleMergeWork)
	s.op("DELETE /api/v1/works/{id}/merged/{bgmId}", "拆开合并的作品", s.handleUnmerge)
	s.op("DELETE /api/v1/works/{id}", "移出媒体库", s.handleRemoveWork)
	s.op("POST /api/v1/works/{id}/restore", "重新加入媒体库", s.handleRestoreWork)
	m.Handle("GET /api/v1/mikan/search", s.auth(http.HandlerFunc(s.handleMikanSearch)))
	s.op("POST /api/v1/mikan/import", "从蜜柑导入作品", s.handleMikanImport)
	m.Handle("GET /api/v1/series", s.auth(http.HandlerFunc(s.handleListSeries)))
	m.Handle("GET /api/v1/series/{id}", s.auth(http.HandlerFunc(s.handleSeriesDetail)))
	s.op("PUT /api/v1/series/{id}", "编辑系列", s.handleEditSeries)
	s.op("POST /api/v1/series/{id}/merge", "合并系列", s.handleMergeSeries)
	s.op("DELETE /api/v1/series/{id}/works/{workId}", "移出系列", s.handleRemoveFromSeries)
	s.op("POST /api/v1/series", "新建系列", s.handleCreateSeries)

	// B1 人物：声优与制作人员；bgm 上的库外作品
	m.Handle("GET /api/v1/people", s.auth(http.HandlerFunc(s.handleSearchPeople)))
	m.Handle("GET /api/v1/people/{id}", s.auth(http.HandlerFunc(s.handlePerson)))
	m.Handle("GET /api/v1/people/{id}/image", s.auth(http.HandlerFunc(s.handlePersonImage)))
	m.Handle("GET /api/v1/people/import", s.auth(http.HandlerFunc(s.handlePeopleState)))
	s.op("POST /api/v1/people/import", "导入人物数据", s.handlePeopleImport)
	s.op("DELETE /api/v1/people/import", "取消导入人物数据", s.handlePeopleCancel)
	m.Handle("GET /api/v1/subjects", s.auth(http.HandlerFunc(s.handleSearchSubjects)))
	m.Handle("GET /api/v1/subjects/{id}", s.auth(http.HandlerFunc(s.handleSubject)))
	s.op("POST /api/v1/subjects/{id}/import", "从 bgm 导入作品", s.handleSubjectImport)

	m.Handle("GET /api/v1/episodes/{id}", s.auth(http.HandlerFunc(s.handleEpisodeDetail)))
	// 获取元数据（补齐 / 覆盖）与自定义图片
	s.op("POST /api/v1/works/{id}/metadata", "获取作品元数据", s.metadataHandler(false))
	s.op("POST /api/v1/episodes/{id}/metadata", "获取剧集元数据", s.metadataHandler(true))
	s.op("PUT /api/v1/episodes/{id}/image", "更换剧照", s.handlePutEpisodeImage)
	s.op("DELETE /api/v1/episodes/{id}/image", "恢复剧照", s.handleDeleteEpisodeImage)
	m.Handle("GET /api/v1/works/{id}/image", s.auth(http.HandlerFunc(s.handleGetWorkImage)))
	s.op("PUT /api/v1/works/{id}/image", "更换作品图片", s.handlePutWorkImage)
	s.op("DELETE /api/v1/works/{id}/image", "恢复作品图片", s.handleDeleteWorkImage)
	m.Handle("GET /api/v1/episodes/{id}/cover", s.auth(http.HandlerFunc(s.handleEpisodeCover)))
	m.Handle("GET /api/v1/img", s.auth(http.HandlerFunc(s.handleImage)))

	// D
	// 运行日志：所有登录用户可看；日志在写入前已脱敏（密码 / token 不会出现）
	m.Handle("GET /api/v1/logs", s.auth(http.HandlerFunc(s.handleLogs)))
	m.Handle("GET /api/v1/logs/stream", s.auth(http.HandlerFunc(s.handleLogStream)))
	m.Handle("GET /api/v1/logs/export", s.auth(http.HandlerFunc(s.handleLogExport)))
	m.Handle("GET /api/v1/tasks", s.auth(http.HandlerFunc(s.handleListTasks)))
	s.op("POST /api/v1/tasks", "下载", s.handleCreateTask)
	s.op("POST /api/v1/tasks/batch", "批量下载", s.handleCreateTasks)
	s.op("POST /api/v1/tasks/ops", "批量操作下载任务", s.handleBulkTasks)
	s.op("POST /api/v1/tasks/{id}/pause", "暂停下载", s.handleTaskOp("pause"))
	s.op("POST /api/v1/tasks/{id}/resume", "继续下载", s.handleTaskOp("resume"))
	s.op("POST /api/v1/tasks/{id}/retry", "重试下载", s.handleTaskOp("retry"))
	s.op("DELETE /api/v1/tasks/{id}", "删除下载任务", s.handleDeleteTask)

	// C / E
	m.Handle("GET /api/v1/files/{id}", s.auth(http.HandlerFunc(s.handleFileInfo)))
	s.op("PUT /api/v1/files/{id}", "改绑剧集", s.handleRemapFile)
	s.op("DELETE /api/v1/files/{id}", "删除文件版本", s.handleDeleteFile)
	m.Handle("GET /api/v1/files/{id}/stream", s.auth(http.HandlerFunc(s.handleStream)))
	m.Handle("GET /api/v1/files/{id}/probe", s.auth(http.HandlerFunc(s.handleProbe)))
	m.Handle("GET /api/v1/files/{id}/previews/{n}", s.auth(http.HandlerFunc(s.handlePreview)))
	m.Handle("GET /api/v1/files/{id}/hls-status", s.auth(http.HandlerFunc(s.handleHLSStatus)))
	m.Handle("GET /api/v1/files/{id}/hls/{name}", s.auth(http.HandlerFunc(s.handleHLS)))
	m.Handle("GET /api/v1/files/{id}/subtitles/{track}", s.auth(http.HandlerFunc(s.handleSubtitle)))
	m.Handle("GET /api/v1/files/{id}/subtitles/{track}/pgs", s.auth(http.HandlerFunc(s.handlePGS)))
	m.Handle("GET /api/v1/files/{id}/subtitles/{track}/ass", s.auth(http.HandlerFunc(s.handleASS)))
	m.Handle("GET /api/v1/files/{id}/fonts/{n}", s.auth(http.HandlerFunc(s.handleAttachedFont)))
	m.Handle("GET /api/v1/fonts/{fid}", s.auth(http.HandlerFunc(s.handleFont)))
	m.Handle("GET /api/v1/fonts", s.auth(http.HandlerFunc(s.handleFontState)))
	m.Handle("GET /api/v1/files/{id}/skips", s.auth(http.HandlerFunc(s.handleGetSkips)))
	s.op("POST /api/v1/files/{id}/played", "开始播放", s.handlePlayed)
	s.op("POST /api/v1/files/{id}/skips", "标记片头片尾", s.handleSetSkip)
	s.op("DELETE /api/v1/files/{id}/skips/{kind}", "删除片头片尾标记", s.handleDeleteSkip)
	m.Handle("POST /api/v1/progress", s.auth(http.HandlerFunc(s.handleProgress)))
	s.op("POST /api/v1/progress/mark", "标记为已看", s.handleMarkProgress)
	s.op("POST /api/v1/progress/reset", "清除观看进度", s.handleResetProgress)
	m.Handle("GET /api/v1/continue", s.auth(http.HandlerFunc(s.handleContinue)))
	s.op("POST /api/v1/library/reset", "清空下载与进度", s.handleLibraryReset)

	// MCP：访问令牌、AI 的修改记录和撤销
	m.Handle("GET /api/v1/mcp/tokens", s.auth(admin(s.handleListMCPTokens)))
	s.op("POST /api/v1/mcp/tokens", "新建访问令牌", admin(s.handleNewMCPToken))
	s.op("DELETE /api/v1/mcp/tokens/{id}", "停用访问令牌", admin(s.handleDeleteMCPToken))
	m.Handle("GET /api/v1/mcp/calls", s.auth(admin(s.handleListMCPCalls)))
	s.op("POST /api/v1/mcp/calls/{id}/undo", "撤销修改", admin(s.undoHandler(s.ops.UndoCall)))
	s.op("POST /api/v1/mcp/changes/{id}/undo", "撤销修改", admin(s.undoHandler(s.ops.Undo)))

	// 助手：模型设置和对话
	m.Handle("GET /api/v1/assistant/config", s.auth(admin(s.handleGetAssistant)))
	s.op("PUT /api/v1/assistant/config", "保存模型设置", admin(s.handlePutAssistant))
	s.op("POST /api/v1/assistant/test", "测试模型", admin(s.handleTestAssistant))
	m.Handle("GET /api/v1/assistant/stream", s.auth(admin(s.handleAssistantStream)))
	s.op("POST /api/v1/assistant/messages", "向助手提问", admin(s.handleAssistantSend))
	s.op("POST /api/v1/assistant/stop", "停止回答", admin(s.handleAssistantStop))
	s.op("POST /api/v1/assistant/new", "开始新对话", admin(s.handleAssistantNew))
	s.op("POST /api/v1/assistant/confirm", "确认助手的改动", admin(s.handleAssistantConfirm))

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
		ctx := store.WithSource(context.WithValue(r.Context(), userKey, u),
			&store.Source{UserID: u.ID, Who: u.Username, Via: store.ViaWeb, Op: store.NewOp()})
		next.ServeHTTP(w, r.WithContext(ctx))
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
	_, span := trace.Start(context.Background(), "编码并发送 JSON")
	defer span.Finish()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	if ow, ok := w.(*opWriter); ok {
		ow.err = msg
	}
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
	// assets 里的文件名带内容指纹，内容变了名字就变，可以一直缓存；网页本身每次都要问一下有没有更新。
	hashed := strings.HasPrefix(filepath.ToSlash(clean), "assets/")
	if info, err := os.Stat(full); err == nil && !info.IsDir() {
		if hashed {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		http.ServeFile(w, r, full)
		return
	}
	if hashed {
		http.NotFound(w, r)
		return
	}
	index := filepath.Join(s.cfg.WebDir, "index.html")
	if _, err := os.Stat(index); err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "AniCamp 服务端已运行。前端尚未构建：在 web/ 下执行 npm run build。\n")
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, index)
}
