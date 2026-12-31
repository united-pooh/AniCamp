// aria2 JSON-RPC 适配器。
//
// ⚠️ 本机没有 aria2 实例（2026-12-17 实测），本文件按 aria2 JSON-RPC 契约编写，尚未联调验证。
// 首次接入请用设置页的「测试连接」确认。
package downloader

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/united-pooh/anicamp/server/internal/netx"
)

type Aria2 struct {
	RPCURL string // 例如 http://127.0.0.1:6800/jsonrpc
	Secret string
	client *http.Client
}

func NewAria2(rpcURL, secret string) *Aria2 {
	return &Aria2{
		RPCURL: strings.TrimRight(rpcURL, "/"),
		Secret: secret,
		client: netx.Direct(30 * time.Second),
	}
}

func (a *Aria2) Name() string { return "aria2" }

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      string `json:"id"`
	Method  string `json:"method"`
	Params  []any  `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

func (a *Aria2) call(ctx context.Context, method string, params []any, out any) error {
	full := make([]any, 0, len(params)+1)
	if a.Secret != "" {
		full = append(full, "token:"+a.Secret)
	}
	full = append(full, params...)

	body, err := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: "anicamp", Method: method, Params: full})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.RPCURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	// aria2 报错时回的是 HTTP 400，原因在正文里，所以先看正文
	var r rpcResponse
	err = json.Unmarshal(raw, &r)
	switch {
	case r.Error != nil && isLostGID(r.Error.Message):
		return ErrNotFound
	case r.Error != nil:
		return fmt.Errorf("aria2 %s: %s (code %d)", method, r.Error.Message, r.Error.Code)
	case resp.StatusCode >= 400:
		return fmt.Errorf("aria2 %s: HTTP %d %s", method, resp.StatusCode, strings.TrimSpace(string(raw)))
	case err != nil:
		return err
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(r.Result, out)
}

// isLostGID 认出「没有这个任务」。aria2 所有报错的 code 都是 1，只能看文字。
func isLostGID(message string) bool {
	return strings.HasPrefix(message, "GID ") && strings.HasSuffix(message, " is not found") ||
		strings.HasPrefix(message, "No such download for GID")
}

func (a *Aria2) Test(ctx context.Context) error {
	var v struct {
		Version string `json:"version"`
	}
	if err := a.call(ctx, "aria2.getVersion", nil, &v); err != nil {
		return err
	}
	if v.Version == "" {
		return fmt.Errorf("aria2 未返回版本号")
	}
	return nil
}

func (a *Aria2) Add(ctx context.Context, req AddRequest) (string, error) {
	// D28：种子链接交给下载器自己下（走下载器自己的代理设置）；没有种子链接才用磁链。
	uri := req.TorrentURL
	if uri == "" {
		uri = req.Magnet
	}
	if uri == "" {
		return "", fmt.Errorf("aria2: 缺少磁链或种子地址")
	}
	// 重新提交时视频可能已经在盘上：先核对再接着下，不然 aria2 会报「文件已存在」
	opts := map[string]any{"dir": req.SavePath, "check-integrity": "true"}
	var gid string
	if err := a.call(ctx, "aria2.addUri", []any{[]string{uri}, opts}, &gid); err != nil {
		return "", err
	}
	return gid, nil
}

type ariaStatus struct {
	GID             string   `json:"gid"`
	Status          string   `json:"status"`
	Seeder          string   `json:"seeder"`
	CompletedLength string   `json:"completedLength"`
	TotalLength     string   `json:"totalLength"`
	DownloadSpeed   string   `json:"downloadSpeed"`
	ErrorMessage    string   `json:"errorMessage"`
	Dir             string   `json:"dir"`
	FollowedBy      []string `json:"followedBy"`
	Files           []struct {
		Path   string `json:"path"`
		Length string `json:"length"`
	} `json:"files"`
}

func mapAriaStatus(st *ariaStatus) Status {
	switch st.Status {
	case "active":
		// 种子下完后转去做种，aria2 照样报 active，只有 seeder 变成 true；做种可能永远不停
		if st.Seeder == "true" {
			return StatusCompleted
		}
		return StatusDownloading
	case "waiting":
		return StatusWaiting
	case "paused":
		return StatusPaused
	case "complete":
		return StatusCompleted
	case "error", "removed":
		return StatusFailed
	default:
		return StatusWaiting
	}
}

func parseInt(s string) int64 {
	var n int64
	_, _ = fmt.Sscanf(s, "%d", &n)
	return n
}

// status 取任务状态；种子链接 / 磁链任务下完元数据后 aria2 会另起一个 gid（followedBy），跟过去。
func (a *Aria2) status(ctx context.Context, id string) (*ariaStatus, error) {
	for i := 0; i < 3; i++ {
		var st ariaStatus
		if err := a.call(ctx, "aria2.tellStatus", []any{id}, &st); err != nil {
			return nil, err
		}
		if len(st.FollowedBy) == 0 {
			return &st, nil
		}
		id = st.FollowedBy[0]
	}
	return nil, fmt.Errorf("aria2：任务 %s 跳转过多", id)
}

func (a *Aria2) Get(ctx context.Context, id string) (*Task, error) {
	stp, err := a.status(ctx, id)
	if err != nil {
		return nil, err
	}
	st := *stp
	total := parseInt(st.TotalLength)
	done := parseInt(st.CompletedLength)
	progress := 0.0
	if total > 0 {
		progress = float64(done) / float64(total)
	}
	name := ""
	if len(st.Files) > 0 {
		name = filepath.Base(st.Files[0].Path)
	}
	return &Task{
		ExternalID: st.GID, Name: name, Status: mapAriaStatus(stp),
		Progress: progress, SpeedBps: parseInt(st.DownloadSpeed),
		DownloadedBytes: done, TotalBytes: total, Error: st.ErrorMessage,
	}, nil
}

// 暂停 / 恢复 / 删除都要作用在「当前真正在跑的」任务上：种子链接或磁链任务拿到元数据后，
// aria2 会另起一个 gid（followedBy），原来那个已经结束了。
func (a *Aria2) Pause(ctx context.Context, id string) error {
	st, err := a.status(ctx, id)
	if err != nil {
		return err
	}
	return a.call(ctx, "aria2.pause", []any{st.GID}, nil)
}

// Resume 只有暂停的任务才需要继续；出错或被移除的，aria2 只留着一条记录，接不下去，当作没有这个任务。
func (a *Aria2) Resume(ctx context.Context, id string) error {
	st, err := a.status(ctx, id)
	if err != nil {
		return err
	}
	switch st.Status {
	case "paused":
		return a.call(ctx, "aria2.unpause", []any{st.GID}, nil)
	case "error", "removed":
		return ErrNotFound
	}
	return nil
}

// Remove 停掉任务并清掉 aria2 里的记录。已落盘的文件由上层按索引决定删不删（C8），这里不动磁盘。
func (a *Aria2) Remove(ctx context.Context, id string, deleteFiles bool) error {
	st, err := a.status(ctx, id)
	if err != nil {
		return err
	}
	switch st.Status {
	case "active", "waiting", "paused":
		method := "aria2.remove"
		if deleteFiles {
			method = "aria2.forceRemove"
		}
		if err := a.call(ctx, method, []any{st.GID}, nil); err != nil {
			return err
		}
	}
	// 已完成 / 出错 / 已停止的任务只剩结果记录；停止刚发出时记录可能还在收尾，清不掉不算失败
	_ = a.call(ctx, "aria2.removeDownloadResult", []any{st.GID}, nil)
	if st.GID != id {
		_ = a.call(ctx, "aria2.removeDownloadResult", []any{id}, nil)
	}
	return nil
}

func (a *Aria2) Files(ctx context.Context, id string) ([]string, error) {
	stp, err := a.status(ctx, id)
	if err != nil {
		return nil, err
	}
	st := *stp
	out := make([]string, 0, len(st.Files))
	for _, f := range st.Files {
		rel := f.Path
		if st.Dir != "" && strings.HasPrefix(rel, st.Dir) {
			rel = strings.TrimPrefix(strings.TrimPrefix(rel, st.Dir), "/")
		}
		out = append(out, filepath.ToSlash(rel))
	}
	return out, nil
}
