package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/fonts"
	"github.com/united-pooh/anicamp/server/internal/library"
	"github.com/united-pooh/anicamp/server/internal/media"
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
	writeJSON(w, http.StatusOK, map[string]any{"setupRequired": false, "user": u, "setupStep": s.setupStep(u)})
}

// 首次设置走到哪一步，存在设置表里；空 = 已经做完（升级上来的旧数据没有这一项）。
const (
	setupStepKey    = "setupStep"
	setupProxy      = "proxy"
	setupDownloader = "downloader"
)

func (s *Server) setupStep(u *store.User) string {
	if !u.IsAdmin {
		return ""
	}
	step, _ := s.st.GetSetting(setupStepKey)
	return step
}

// handleSetupNext 做完或跳过当前这一步。报上来的步骤和当前进度对不上时不推进，连点或开两个页面都不会跳步。
func (s *Server) handleSetupNext(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Step    string `json:"step"`
		Skipped bool   `json:"skipped"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	cur := s.setupStep(userFrom(r.Context()))
	if cur == "" || req.Step != cur {
		note(r, "step", req.Step, "result", "进度没变")
		writeJSON(w, http.StatusOK, map[string]any{"setupStep": cur})
		return
	}
	name, next := "网络代理", setupDownloader
	if cur == setupDownloader {
		name, next = "下载器", ""
	}
	result := "已保存"
	if req.Skipped {
		result = "跳过"
	}
	note(r, "step", name, "result", result)
	if err := s.st.SetSetting(setupStepKey, next); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if cur == setupProxy {
		s.syncer.Trigger(context.Background())
	}
	writeJSON(w, http.StatusOK, map[string]any{"setupStep": next})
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
	if err := library.EnsureWritable(req.ArchiveRoot); err != nil {
		writeErr(w, http.StatusBadRequest, "归档根目录不可用："+err.Error())
		return
	}

	u, err := s.st.CreateFirstAdmin(req.Username, req.Password, map[string]string{
		"archiveRoot": req.ArchiveRoot,
		setupStepKey:  setupProxy,
	})
	if errors.Is(err, store.ErrHasUsers) {
		writeErr(w, http.StatusConflict, "已完成首次设置")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "创建管理员失败："+err.Error())
		return
	}
	s.archive.Refresh() // 趁目录在，把标记放好
	if err := s.setSession(w, u.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "setupStep": setupProxy})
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
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "setupStep": s.setupStep(u)})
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
	FontDir        string             `json:"fontDir"`      // 特效字幕的字体目录
	FallbackFont   string             `json:"fallbackFont"` // 备用：目录或一个字体文件
	FFmpegDir      string             `json:"ffmpegDir"`    // ffmpeg 所在的目录，空 = 自动查找
	MediaDirs      []string           `json:"mediaDirs"`    // 归档目录以外的视频目录，只读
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
	p.FontDir, _ = s.st.GetSetting("fontDir")
	p.FallbackFont, _ = s.st.GetSetting("fallbackFont")
	p.FFmpegDir, _ = s.st.GetSetting(media.FFmpegDirKey)
	_ = s.st.GetJSON("downloaders", &p.Downloaders)
	_ = s.st.GetJSON("proxy", &p.Proxy)
	_ = s.st.GetJSON("globalExcludes", &p.GlobalExcludes)
	if p.GlobalExcludes == nil {
		p.GlobalExcludes = []string{}
	}
	if p.MediaDirs, _ = s.st.MediaDirs(); p.MediaDirs == nil {
		p.MediaDirs = []string{}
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
	writeJSON(w, http.StatusOK, s.settingsJSON())
}

func (s *Server) settingsJSON() map[string]any {
	p := s.loadSettings()
	files, _ := s.st.CountFiles()
	return map[string]any{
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
		"fontDir":        p.FontDir,
		"fallbackFont":   p.FallbackFont,
		"ffmpegDir":      p.FFmpegDir,
		"mediaDirs":      p.MediaDirs,
		"hasData":        files > 0,
		"archiveError":   s.archive.Err(),
	}
}

// handleConfirmArchive 归档目录被判成「没挂上」，但用户确认就是它。
func (s *Server) handleConfirmArchive(w http.ResponseWriter, r *http.Request) {
	root, err := s.st.ArchiveRoot()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	note(r, "archiveRoot", root)
	if _, err := library.Move(s.st.For(r.Context()), root); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.archive.Refresh()
	writeJSON(w, http.StatusOK, s.settingsJSON())
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var p settingsPayload
	if err := readJSON(r, &p); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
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
	p.FontDir, p.FallbackFont = cleanPath(p.FontDir), cleanPath(p.FallbackFont)
	// 没改就不查：放字体的盘没挂上时，别的设置照样能存
	if p.FontDir != before.FontDir {
		if err := fonts.CheckPath(p.FontDir, false); err != nil {
			writeErr(w, http.StatusBadRequest, "字体路径："+err.Error())
			return
		}
	}
	if p.FallbackFont != before.FallbackFont {
		if err := fonts.CheckPath(p.FallbackFont, true); err != nil {
			writeErr(w, http.StatusBadRequest, "备用字体路径："+err.Error())
			return
		}
	}
	if p.FFmpegDir = cleanPath(p.FFmpegDir); p.FFmpegDir != before.FFmpegDir {
		if u := userFrom(r.Context()); u == nil || !u.IsAdmin {
			writeErr(w, http.StatusForbidden, "只有管理员能改 FFmpeg 路径")
			return
		}
		if media.FFmpegEnvDir() != "" {
			writeErr(w, http.StatusBadRequest, "FFmpeg 路径由环境变量 ANICAMP_FFMPEG_DIR 指定，不能在这里改")
			return
		}
		var err error
		if p.FFmpegDir, err = media.CheckFFmpegDir(r.Context(), p.FFmpegDir); err != nil {
			writeErr(w, http.StatusBadRequest, "FFmpeg 路径："+err.Error())
			return
		}
	}
	root := strings.TrimSpace(p.ArchiveRoot)
	if p.MediaDirs == nil { // 升级前就开着的页面不会带上这一项
		p.MediaDirs = before.MediaDirs
	}
	mediaDirs, err := library.CheckMediaDirs(root, p.MediaDirs, before.MediaDirs)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "其他视频目录："+err.Error())
		return
	}
	missing := 0
	if root != before.ArchiveRoot {
		var err error
		if missing, err = library.Move(s.st.For(r.Context()), root); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		s.archive.Refresh()
	}
	sets := []struct{ k, v string }{
		{"bgmToken", strings.TrimSpace(p.BgmToken)},
		{"tmdbKey", strings.TrimSpace(p.TmdbKey)},
		{"mikanDomain", domain},
		{"pollMinutes", strconv.Itoa(p.PollMinutes)},
		{"autoSkip", strconv.FormatBool(p.AutoSkip)},
		{"fontDir", p.FontDir},
		{"fallbackFont", p.FallbackFont},
		{media.FFmpegDirKey, p.FFmpegDir},
	}
	for _, kv := range sets {
		if err := s.st.SetSetting(kv.k, kv.v); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	for k, v := range map[string]any{"downloaders": p.Downloaders, "proxy": p.Proxy, "globalExcludes": excludes, "mediaDirs": mediaDirs} {
		if err := s.st.SetJSON(k, v); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	s.ReloadDownloaders()
	s.ReloadProxy()
	after := s.loadSettings()
	if before.Proxy != after.Proxy {
		s.syncer.ProxyChanged(context.Background())
	}
	if before.FontDir != after.FontDir || before.FallbackFont != after.FallbackFont {
		s.media.Fonts.Refresh()
	}
	if before.FFmpegDir != after.FFmpegDir {
		s.media.ReloadTools()
		go s.media.WarmHardware()
	}
	note(r, "changed", settingsChanges(before, after))
	out := s.settingsJSON()
	if missing > 0 {
		note(r, "missing", missing)
		out["missingFiles"] = missing
	}
	writeJSON(w, http.StatusOK, out)
}

func cleanPath(p string) string {
	if p = strings.TrimSpace(p); p == "" {
		return ""
	}
	return filepath.Clean(p)
}

func checkDownloaderURL(raw string) error {
	if u, err := url.Parse(raw); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("地址要带协议，例如 http://127.0.0.1:8080")
	}
	return nil
}

// handleTestDownloader 试连下载器。
func (s *Server) handleTestDownloader(w http.ResponseWriter, r *http.Request) {
	// 带上连接信息就测这一份（可能还没保存），不带就测已经保存的
	var req struct {
		Name  string         `json:"name"`
		QBit  *qbitSettings  `json:"qbittorrent"`
		Aria2 *aria2Settings `json:"aria2"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	note(r, "downloader", req.Name)
	var adapter downloader.Adapter
	var err error
	switch {
	case req.Name == "qbittorrent" && req.QBit != nil:
		if err = checkDownloaderURL(req.QBit.URL); err == nil {
			adapter = downloader.NewQBit(req.QBit.URL, req.QBit.Username, req.QBit.Password)
		}
	case req.Name == "aria2" && req.Aria2 != nil:
		if err = checkDownloaderURL(req.Aria2.URL); err == nil {
			adapter = downloader.NewAria2(req.Aria2.URL, req.Aria2.Secret)
		}
	default:
		adapter, err = s.reg.Get(req.Name)
	}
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
