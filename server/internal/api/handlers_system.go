package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/store"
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

// ---- C7 一致性校验：索引 ↔ 文件存在性，重写 manifest ----

func (s *Server) handleVerifyLibrary(w http.ResponseWriter, r *http.Request) {
	works, err := s.st.ListWorks(store.WorkFilter{})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	type missing struct {
		FileID      int64  `json:"fileId"`
		WorkID      int64  `json:"workId"`
		WorkTitle   string `json:"workTitle"`
		LogicalName string `json:"logicalName"`
		Path        string `json:"path"`
	}
	miss := []missing{}
	checked, manifests := 0, 0
	for _, wk := range works {
		files, _ := s.st.ListFilesByWork(wk.ID)
		if len(files) == 0 {
			continue
		}
		dirs := map[string]bool{}
		for _, f := range files {
			_, dir, err := s.st.FilePath(f.ID)
			if err != nil {
				continue
			}
			checked++
			full := filepath.Join(dir, filepath.FromSlash(f.RelPath))
			if _, err := os.Stat(full); err != nil {
				miss = append(miss, missing{f.ID, wk.ID, wk.TitleCN, f.LogicalName, full})
			}
			if dir != "" {
				dirs[dir] = true
			}
		}
		for dir := range dirs {
			wcopy := wk
			if err := s.tasks.WriteManifest(&wcopy, dir); err == nil {
				manifests++
			}
		}
	}
	note(r, "checked", checked, "missing", len(miss))
	writeJSON(w, http.StatusOK, map[string]any{"checked": checked, "missing": miss, "manifests": manifests})
}

// ---- G3 备份：DB 快照 + 各作品目录里的 manifest 即完整 ----

func (s *Server) backupDir() string { return filepath.Join(s.cfg.DataDir, "backups") }

func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	if err := os.MkdirAll(s.backupDir(), 0o755); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	name := "anicamp-" + time.Now().Format("20060102-150405") + ".db"
	full := filepath.Join(s.backupDir(), name)
	if _, err := s.st.DB().Exec(`VACUUM INTO ?`, full); err != nil {
		writeErr(w, http.StatusInternalServerError, "备份失败："+err.Error())
		return
	}
	note(r, "name", name)
	info, _ := os.Stat(full)
	size := int64(0)
	if info != nil {
		size = info.Size()
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": name, "size": size})
}

func (s *Server) handleListBackups(w http.ResponseWriter, r *http.Request) {
	entries, _ := os.ReadDir(s.backupDir())
	type item struct {
		Name    string `json:"name"`
		Size    int64  `json:"size"`
		ModTime string `json:"modTime"`
	}
	out := []item{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, item{e.Name(), info.Size(), info.ModTime().UTC().Format(time.RFC3339)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	writeJSON(w, http.StatusOK, map[string]any{"backups": out, "dir": s.backupDir()})
}

var reBackupName = regexp.MustCompile(`^anicamp-\d{8}-\d{6}\.db$`)

func (s *Server) handleDownloadBackup(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !reBackupName.MatchString(name) {
		writeErr(w, http.StatusBadRequest, "备份名无效")
		return
	}
	full := filepath.Join(s.backupDir(), name)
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
