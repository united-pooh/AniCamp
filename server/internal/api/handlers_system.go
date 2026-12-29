package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/united-pooh/anicamp/server/internal/backup"
	"github.com/united-pooh/anicamp/server/internal/library"
	"github.com/united-pooh/anicamp/server/internal/netx"
)

// ---- D28 测试代理 ----

type probeResult struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Required bool   `json:"required"` // 连不上就没有放送表或下载源
	OK       bool   `json:"ok"`
	Status   int    `json:"status"`
	Ms       int64  `json:"ms"`
	Error    string `json:"error"`
}

// handleTestProxy 用（尚未保存的）代理设置把每个数据源都试一遍：显示是否连通和耗时。
func (s *Server) handleTestProxy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Proxy        *netx.Proxy `json:"proxy"`
		RequiredOnly bool        `json:"requiredOnly"` // 首次设置只测必需的
	}
	_ = readJSON(r, &req)
	p := s.hub.Proxy()
	if req.Proxy != nil {
		p = *req.Proxy
	}
	hub := netx.NewHub()
	if err := hub.SetProxy(p); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	set := s.loadSettings()
	domain := set.MikanDomain
	tmdb := "https://api.themoviedb.org/3/configuration"
	if set.TmdbKey != "" {
		tmdb += "?api_key=" + set.TmdbKey
	}
	type target struct {
		name, method, url, body string
		required                bool
	}
	targets := []target{
		{"bgm.tv", http.MethodGet, "https://api.bgm.tv/calendar", "", true},
		{"蜜柑计划", http.MethodGet, "https://" + domain + "/", "", true},
	}
	var ids []int64
	if !req.RequiredOnly {
		targets = append(targets,
			target{"bangumi-data", http.MethodGet, "https://cdn.jsdelivr.net/npm/bangumi-data@0/package.json", "", false},
			target{"AniList", http.MethodPost, "https://graphql.anilist.co", `{"query":"{ Media(id: 1) { id } }"}`, false},
			target{"TMDB", http.MethodGet, tmdb, "", false},
			target{"AniSkip", http.MethodGet, "https://api.aniskip.com/v2/skip-times/21/1?types=op&episodeLength=0", "", false},
		)
		ids, _ = s.st.DoingWorkIDs()
	}
	feeds := map[string]bool{}
	for _, id := range ids {
		rss, _ := s.st.ListWorkRSS(id)
		for _, f := range rss {
			host := f.URL
			if feeds[host] {
				continue
			}
			feeds[host] = true
			targets = append(targets, target{"RSS · " + f.URL, http.MethodGet, f.URL, "", false})
		}
	}

	out := make([]probeResult, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func(i int, name, method, url, body string, required bool) {
			defer wg.Done()
			res := probeResult{Name: name, URL: redactKey(url), Required: required}
			ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
			defer cancel()
			var rd io.Reader
			if body != "" {
				rd = bytes.NewReader([]byte(body))
			}
			req, err := http.NewRequestWithContext(ctx, method, url, rd)
			if err != nil {
				res.Error = err.Error()
				out[i] = res
				return
			}
			req.Header.Set("User-Agent", "AniCamp/0.3 (self-hosted anime hub)")
			if body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			start := time.Now()
			resp, err := hub.Do(req)
			res.Ms = time.Since(start).Milliseconds()
			if err != nil {
				res.Error = err.Error()
				out[i] = res
				return
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			res.Status = resp.StatusCode
			// 拿到了源站的应答就算连通；401（没填 TMDB key）也说明网络是通的。
			res.OK = resp.StatusCode < 500
			if !res.OK {
				res.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
			}
			out[i] = res
		}(i, t.name, t.method, t.url, t.body, t.required)
	}
	wg.Wait()
	bad := []string{}
	for _, o := range out {
		if !o.OK {
			bad = append(bad, o.Name)
		}
	}
	note(r, "viaProxy", p.Enabled(), "ok", len(out)-len(bad), "failed", firstNonEmpty(strings.Join(bad, "、"), "无"))
	writeJSON(w, http.StatusOK, map[string]any{"viaProxy": p.Enabled(), "results": out})
}

var reKey = regexp.MustCompile(`api_key=[^&]+`)

func redactKey(u string) string { return reKey.ReplaceAllString(u, "api_key=***") }

// ---- G4 诊断 ----

func (s *Server) handleDiagnostics(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"sources":     s.status.All(),
		"tools":       s.media.Tools(),
		"tracker":     s.tracker.State(),
		"catalog":     s.syncer.State(),
		"account":     s.account.State(),
		"downloaders": s.reg.Names(),
		"viaProxy":    s.hub.Proxy().Enabled(),
	})
}

func (s *Server) handleCatalogSync(w http.ResponseWriter, r *http.Request) {
	started := s.syncer.Trigger(context.Background())
	if !started {
		note(r, "result", "已经在同步了")
	}
	writeJSON(w, http.StatusOK, map[string]any{"started": started, "catalog": s.syncer.State()})
}

// ---- C7 检查丢失的文件 ----

func (s *Server) handleVerifyLibrary(w http.ResponseWriter, r *http.Request) {
	res, err := s.ops.VerifyFiles()
	if errors.Is(err, library.ErrOffline) {
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	note(r, "checked", res.Checked, "missing", len(res.Missing))
	writeJSON(w, http.StatusOK, res)
}

// ---- G3 备份 ----

func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	b, err := s.backups.Create(backup.Manual)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	note(r, "name", b.Name)
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) handleListBackups(w http.ResponseWriter, r *http.Request) {
	list, err := s.backups.List()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"backups": list, "dir": s.backups.Dir(), "error": s.backups.LastError(), "copy": s.backups.LastCopy()})
}

func (s *Server) handleDownloadBackup(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	full, err := s.backups.Path(name)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := os.Stat(full); err != nil {
		writeErr(w, http.StatusNotFound, "备份不存在")
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeFile(w, r, full)
}

// ---- A5 bgm 账号同步 ----

func (s *Server) handleAccountSync(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	res, err := s.account.Pull(ctx, u.ID)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	note(r, "bgmUser", res.Username, "remote", res.Remote, "adopted", res.Adopted, "imported", res.Imported, "kept", res.Kept)
	writeJSON(w, http.StatusOK, res)
}
