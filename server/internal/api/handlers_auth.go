package api

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// ---- A1 首次设置 / A2 会话 ----

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	n, err := s.st.CountUsers()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if n == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"setupRequired": true})
		return
	}
	u, err := s.currentUser(r)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"setupRequired": false, "user": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"setupRequired": false, "user": u})
}

type setupReq struct {
	Username    string `json:"username"`
	Password    string `json:"password"`
	ArchiveRoot string `json:"archiveRoot"`
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	n, err := s.st.CountUsers()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if n > 0 {
		writeErr(w, http.StatusConflict, "已完成首次设置")
		return
	}
	var req setupReq
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	req.ArchiveRoot = strings.TrimSpace(req.ArchiveRoot)
	note(r, "user", req.Username, "archiveRoot", req.ArchiveRoot)
	if req.Username == "" || len(req.Password) < 6 {
		writeErr(w, http.StatusBadRequest, "用户名不能为空，密码至少 6 位")
		return
	}
	if req.ArchiveRoot == "" {
		writeErr(w, http.StatusBadRequest, "请填写归档根目录")
		return
	}
	if err := os.MkdirAll(req.ArchiveRoot, 0o755); err != nil {
		writeErr(w, http.StatusBadRequest, "归档根目录不可用："+err.Error())
		return
	}

	u, err := s.st.CreateUser(req.Username, req.Password, true)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "创建管理员失败："+err.Error())
		return
	}
	if err := s.st.SetSetting("archiveRoot", req.ArchiveRoot); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.setSession(w, u.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	// 首次设置后立刻同步一次当季放送表（之前可能因为还没用户而跳过）。
	s.syncer.Trigger(context.Background())
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
}

type loginReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginReq
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	note(r, "user", strings.TrimSpace(req.Username), "from", r.RemoteAddr)
	u, hash, err := s.st.UserByName(strings.TrimSpace(req.Username))
	if err != nil || !store.VerifyPassword(hash, req.Password) {
		writeErr(w, http.StatusUnauthorized, "用户名或密码不正确")
		return
	}
	if err := s.setSession(w, u.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if u, err := s.currentUser(r); err == nil {
		note(r, "user", u.Username)
	}
	s.clearSession(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- A4 设置 ----

type qbitSettings struct {
	URL      string `json:"url"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type aria2Settings struct {
	URL    string `json:"url"`
	Secret string `json:"secret"`
}

type downloaderSettings struct {
	Active string        `json:"active"`
	QBit   qbitSettings  `json:"qbittorrent"`
	Aria2  aria2Settings `json:"aria2"`
}

type settingsPayload struct {
	ArchiveRoot    string             `json:"archiveRoot"`
	Downloaders    downloaderSettings `json:"downloaders"`
	BgmToken       string             `json:"bgmToken"`
	TmdbKey        string             `json:"tmdbKey"`
	Proxy          netx.Proxy         `json:"proxy"`
	MikanDomain    string             `json:"mikanDomain"`
	PollMinutes    int                `json:"pollMinutes"`
	GlobalExcludes []string           `json:"globalExcludes"`
	AutoSkip       bool               `json:"autoSkip"`
}

func (s *Server) loadSettings() settingsPayload {
	var p settingsPayload
	p.ArchiveRoot, _ = s.st.GetSetting("archiveRoot")
	p.BgmToken, _ = s.st.GetSetting("bgmToken")
	p.TmdbKey, _ = s.st.GetSetting("tmdbKey")
	p.MikanDomain, _ = s.st.GetSetting("mikanDomain")
	if p.MikanDomain == "" {
		p.MikanDomain = "mikanani.me"
	}
	poll, _ := s.st.GetSetting("pollMinutes")
	p.PollMinutes, _ = strconv.Atoi(poll)
	if p.PollMinutes <= 0 {
		p.PollMinutes = 30
	}
	auto, _ := s.st.GetSetting("autoSkip")
	p.AutoSkip = auto == "true"
	_ = s.st.GetJSON("downloaders", &p.Downloaders)
	_ = s.st.GetJSON("proxy", &p.Proxy)
	_ = s.st.GetJSON("globalExcludes", &p.GlobalExcludes)
	if p.GlobalExcludes == nil {
		p.GlobalExcludes = []string{}
	}
	if p.Downloaders.Active == "" {
		p.Downloaders.Active = "fake"
	}
	return p
}

// ReloadDownloaders 按设置重建下载器适配器（启动时与改设置后调用）。
func (s *Server) ReloadDownloaders() {
	p := s.loadSettings()
	if p.Downloaders.QBit.URL != "" {
		s.reg.Set(downloader.NewQBit(p.Downloaders.QBit.URL, p.Downloaders.QBit.Username, p.Downloaders.QBit.Password))
	} else {
		s.reg.Remove("qbittorrent")
	}
	if p.Downloaders.Aria2.URL != "" {
		s.reg.Set(downloader.NewAria2(p.Downloaders.Aria2.URL, p.Downloaders.Aria2.Secret))
	} else {
		s.reg.Remove("aria2")
	}
}

// ReloadProxy 把设置里的代理装到数据源客户端上（D28）。
func (s *Server) ReloadProxy() {
	var p netx.Proxy
	_ = s.st.GetJSON("proxy", &p)
	_ = s.hub.SetProxy(p)
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	p := s.loadSettings()
	files, _ := s.st.CountFiles()
	writeJSON(w, http.StatusOK, map[string]any{
		"archiveRoot":    p.ArchiveRoot,
		"downloaders":    p.Downloaders,
		"available":      s.reg.Names(),
		"bgmToken":       p.BgmToken,
		"tmdbKey":        p.TmdbKey,
		"proxy":          p.Proxy,
		"mikanDomain":    p.MikanDomain,
		"pollMinutes":    p.PollMinutes,
		"globalExcludes": p.GlobalExcludes,
		"autoSkip":       p.AutoSkip,
		"hasData":        files > 0,
	})
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var p settingsPayload
	if err := readJSON(r, &p); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	p.ArchiveRoot = strings.TrimSpace(p.ArchiveRoot)
	if p.ArchiveRoot != "" {
		if err := os.MkdirAll(p.ArchiveRoot, 0o755); err != nil {
			writeErr(w, http.StatusBadRequest, "归档根目录不可用："+err.Error())
			return
		}
	}
	p.Proxy.URL = strings.TrimSpace(p.Proxy.URL)
	if _, err := p.Proxy.Parse(); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if p.PollMinutes != 0 && p.PollMinutes < 5 {
		writeErr(w, http.StatusBadRequest, "轮询间隔最少 5 分钟")
		return
	}
	domain := strings.TrimSpace(p.MikanDomain)
	domain = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(domain, "https://"), "http://"), "/")
	if strings.ContainsAny(domain, " /") {
		writeErr(w, http.StatusBadRequest, "蜜柑镜像域名只填域名，例如 mikanani.me")
		return
	}
	excludes := []string{}
	for _, e := range p.GlobalExcludes {
		if e = strings.TrimSpace(e); e != "" {
			excludes = append(excludes, e)
		}
	}

	before := s.loadSettings()
	sets := []struct{ k, v string }{
		{"archiveRoot", p.ArchiveRoot},
		{"bgmToken", strings.TrimSpace(p.BgmToken)},
		{"tmdbKey", strings.TrimSpace(p.TmdbKey)},
		{"mikanDomain", domain},
		{"pollMinutes", strconv.Itoa(p.PollMinutes)},
		{"autoSkip", strconv.FormatBool(p.AutoSkip)},
	}
	for _, kv := range sets {
		if err := s.st.SetSetting(kv.k, kv.v); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	for k, v := range map[string]any{"downloaders": p.Downloaders, "proxy": p.Proxy, "globalExcludes": excludes} {
		if err := s.st.SetJSON(k, v); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	s.ReloadDownloaders()
	s.ReloadProxy()
	note(r, "changed", settingsChanges(before, s.loadSettings()))
	s.handleGetSettings(w, r)
}

func (s *Server) handleTestDownloader(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	note(r, "downloader", req.Name)
	adapter, err := s.reg.Get(req.Name)
	if err != nil {
		note(r, "result", err)
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := adapter.Test(r.Context()); err != nil {
		note(r, "result", err)
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	note(r, "result", "连接正常")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
