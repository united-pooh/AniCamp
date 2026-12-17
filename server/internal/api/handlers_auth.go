package api

import (
	"context"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/meta/seed"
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

	// 首次设置后预置几集演示下载，让首页/详情页的卡片状态一开始就能看到。
	demoSeeded := false
	if files, _ := s.st.CountFiles(); files == 0 {
		demoSeeded = true
		go func(uid int64) {
			if err := seed.DemoDownloads(context.Background(), s.st, s.tasks, uid); err != nil {
				log.Printf("演示数据预置失败：%v", err)
			}
		}(u.ID)
	}

	writeJSON(w, http.StatusOK, map[string]any{"user": u, "demoSeeded": demoSeeded})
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
	ArchiveRoot string             `json:"archiveRoot"`
	Downloaders downloaderSettings `json:"downloaders"`
	BgmToken    string             `json:"bgmToken"`
}

func (s *Server) loadSettings() settingsPayload {
	var p settingsPayload
	p.ArchiveRoot, _ = s.st.GetSetting("archiveRoot")
	p.BgmToken, _ = s.st.GetSetting("bgmToken")
	_ = s.st.GetJSON("downloaders", &p.Downloaders)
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

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	p := s.loadSettings()
	files, _ := s.st.CountFiles()
	writeJSON(w, http.StatusOK, map[string]any{
		"archiveRoot": p.ArchiveRoot,
		"downloaders": p.Downloaders,
		"available":   s.reg.Names(),
		"bgmToken":    p.BgmToken,
		"hasData":     files > 0,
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
	if err := s.st.SetSetting("archiveRoot", p.ArchiveRoot); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.st.SetJSON("downloaders", p.Downloaders); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.st.SetSetting("bgmToken", strings.TrimSpace(p.BgmToken)); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.ReloadDownloaders()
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
	adapter, err := s.reg.Get(req.Name)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := adapter.Test(r.Context()); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
