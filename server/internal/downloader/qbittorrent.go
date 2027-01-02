// qBittorrent WebUI API v2 适配器。
//
// ⚠️ 本机没有 qBittorrent 实例（2026-12-17 实测），本文件按官方 WebUI API v2 契约编写，
// 尚未联调验证。首次接入请用设置页的「测试连接」确认。
package downloader

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/united-pooh/anicamp/server/internal/netx"
)

type QBit struct {
	BaseURL  string
	Username string
	Password string

	mu       sync.Mutex
	client   *http.Client
	loggedIn bool
}

func NewQBit(baseURL, username, password string) *QBit {
	jar, _ := cookiejar.New(nil)
	return &QBit{
		BaseURL:  strings.TrimRight(baseURL, "/"),
		Username: username,
		Password: password,
		client:   withJar(netx.Direct(30*time.Second), jar),
	}
}

func (q *QBit) Name() string { return "qbittorrent" }

func (q *QBit) login(ctx context.Context) error {
	form := url.Values{"username": {q.Username}, "password": {q.Password}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, q.BaseURL+"/api/v2/auth/login", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", q.BaseURL) // WebUI 要求同源 Referer
	resp, err := q.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	reply := strings.TrimSpace(string(body))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || strings.Contains(reply, "Fails") {
		return fmt.Errorf("%w：HTTP %d %s", ErrLogin, resp.StatusCode, reply)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("qBittorrent 登录接口：HTTP %d %s", resp.StatusCode, reply)
	}
	q.loggedIn = true
	return nil
}

func (q *QBit) ensureLogin(ctx context.Context) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.loggedIn {
		return nil
	}
	return q.login(ctx)
}

func (q *QBit) do(ctx context.Context, method, path string, body io.Reader, contentType string) ([]byte, error) {
	if err := q.ensureLogin(ctx); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, q.BaseURL+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Referer", q.BaseURL)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := q.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusForbidden {
		// 会话过期，重新登录一次再试。
		q.mu.Lock()
		q.loggedIn = false
		q.mu.Unlock()
		if err := q.ensureLogin(ctx); err != nil {
			return nil, err
		}
		return q.doOnce(ctx, method, path, body, contentType)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("qBittorrent %s %s: HTTP %d %s", method, path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return raw, nil
}

func (q *QBit) doOnce(ctx context.Context, method, path string, body io.Reader, contentType string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, q.BaseURL+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Referer", q.BaseURL)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := q.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("qBittorrent %s %s: HTTP %d", method, path, resp.StatusCode)
	}
	return raw, nil
}

func (q *QBit) Test(ctx context.Context) error {
	raw, err := q.do(ctx, http.MethodGet, "/api/v2/app/version", nil, "")
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(raw)) == "" {
		return fmt.Errorf("qBittorrent 未返回版本号")
	}
	return nil
}

var btihRe = regexp.MustCompile(`urn:btih:([a-fA-F0-9]{40}|[a-zA-Z2-7]{32})`)

func magnetHash(magnet string) string {
	m := btihRe.FindStringSubmatch(magnet)
	if m == nil {
		return ""
	}
	return strings.ToLower(m[1])
}

func (q *QBit) Add(ctx context.Context, req AddRequest) (string, error) {
	var buf strings.Builder
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("savepath", req.SavePath)
	if req.Category != "" {
		_ = w.WriteField("category", req.Category)
	}
	// D28：种子链接交给下载器自己下（走 qB 自己的代理设置）；没有种子链接才用磁链。
	uri := req.TorrentURL
	if uri == "" {
		uri = req.Magnet
	}
	if uri == "" {
		return "", fmt.Errorf("qBittorrent：缺少种子链接或磁链")
	}
	_ = w.WriteField("urls", uri)
	if err := w.Close(); err != nil {
		return "", err
	}
	if _, err := q.do(ctx, http.MethodPost, "/api/v2/torrents/add", strings.NewReader(buf.String()), w.FormDataContentType()); err != nil {
		return "", err
	}

	// 已知 infohash（蜜柑 / 磁链）直接用；否则按分类 + 名字回查。
	if req.Infohash != "" {
		return strings.ToLower(req.Infohash), nil
	}
	if h := magnetHash(req.Magnet); h != "" {
		return h, nil
	}
	// 种子链接由 qB 异步下载，任务要过一会儿才出现在列表里：按保存目录回查，最多等 15 秒。
	deadline := time.Now().Add(15 * time.Second)
	for {
		info, err := q.torrentsInfo(ctx, "")
		if err != nil {
			return "", err
		}
		for i := len(info) - 1; i >= 0; i-- {
			if info[i].Name == req.Name || strings.TrimRight(info[i].SavePath, "/") == strings.TrimRight(req.SavePath, "/") {
				return info[i].Hash, nil
			}
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("qBittorrent 已受理但未能定位任务：%s", req.Name)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

type qbTorrent struct {
	Hash        string  `json:"hash"`
	Name        string  `json:"name"`
	State       string  `json:"state"`
	Progress    float64 `json:"progress"`
	DlSpeed     int64   `json:"dlspeed"`
	Downloaded  int64   `json:"downloaded"`
	Size        int64   `json:"size"`
	SavePath    string  `json:"save_path"`
	Error       string  `json:"error"`
	TotalSize   int64   `json:"total_size"`
	ContentPath string  `json:"content_path"`
}

func (q *QBit) torrentsInfo(ctx context.Context, hash string) ([]qbTorrent, error) {
	path := "/api/v2/torrents/info"
	if hash != "" {
		path += "?hashes=" + url.QueryEscape(hash)
	}
	raw, err := q.do(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return nil, err
	}
	var out []qbTorrent
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func mapQBitState(state string) Status {
	switch {
	case strings.Contains(state, "error"), strings.Contains(state, "missingFiles"):
		return StatusFailed
	case strings.HasSuffix(state, "UP"), state == "uploading":
		return StatusCompleted
	case strings.HasPrefix(state, "paused"), strings.HasPrefix(state, "stopped"):
		return StatusPaused
	case strings.Contains(state, "DL"), state == "downloading", state == "allocating", state == "moving":
		return StatusDownloading
	case state == "checkingResumeData", state == "checkingDL", state == "checkingUP":
		return StatusWaiting
	default:
		return StatusWaiting
	}
}

func (q *QBit) Get(ctx context.Context, id string) (*Task, error) {
	info, err := q.torrentsInfo(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(info) == 0 {
		return nil, ErrNotFound
	}
	t := info[0]
	total := t.Size
	if total == 0 {
		total = t.TotalSize
	}
	return &Task{
		ExternalID: t.Hash, Name: t.Name, Status: mapQBitState(t.State),
		Progress: t.Progress, SpeedBps: t.DlSpeed, DownloadedBytes: t.Downloaded,
		TotalBytes: total, Error: t.Error,
	}, nil
}

func (q *QBit) post(ctx context.Context, path string, form url.Values) error {
	_, err := q.do(ctx, http.MethodPost, path, strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	return err
}

func (q *QBit) Pause(ctx context.Context, id string) error {
	form := url.Values{"hashes": {id}}
	if err := q.post(ctx, "/api/v2/torrents/pause", form); err != nil {
		// qB 5.x 把 pause/resume 改名为 stop/start。
		return q.post(ctx, "/api/v2/torrents/stop", form)
	}
	return nil
}

func (q *QBit) Resume(ctx context.Context, id string) error {
	form := url.Values{"hashes": {id}}
	if err := q.post(ctx, "/api/v2/torrents/resume", form); err != nil {
		return q.post(ctx, "/api/v2/torrents/start", form)
	}
	return nil
}

func (q *QBit) Remove(ctx context.Context, id string, deleteFiles bool) error {
	form := url.Values{"hashes": {id}, "deleteFiles": {fmt.Sprintf("%t", deleteFiles)}}
	return q.post(ctx, "/api/v2/torrents/delete", form)
}

func (q *QBit) Files(ctx context.Context, id string) ([]string, error) {
	raw, err := q.do(ctx, http.MethodGet, "/api/v2/torrents/files?hash="+url.QueryEscape(id), nil, "")
	if err != nil {
		return nil, err
	}
	var items []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, filepath.ToSlash(it.Name))
	}
	return out, nil
}

func withJar(c *http.Client, jar http.CookieJar) *http.Client {
	c.Jar = jar
	return c
}
