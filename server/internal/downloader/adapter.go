// Package downloader 是统一下载器适配层（D1）。
//
// 上层只认 Adapter 接口，不关心底下是 qBittorrent、aria2 还是演示用的假下载器。
package downloader

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
)

type Status string

const (
	StatusWaiting     Status = "waiting"
	StatusDownloading Status = "downloading"
	StatusPaused      Status = "paused"
	StatusCompleted   Status = "completed"
	StatusFailed      Status = "failed"
)

var ErrNotFound = errors.New("downloader: task not found")

// AddRequest 是一次下发请求。归档路径在这里就定死（§6 归档前置）。
type AddRequest struct {
	Name       string   `json:"name"`
	SavePath   string   `json:"savePath"`
	Magnet     string   `json:"magnet"`
	TorrentURL string   `json:"torrentUrl"`
	Infohash   string   `json:"infohash"`
	Category   string   `json:"category"`
	Files      []string `json:"files"` // 预解析的种子文件清单（相对路径），合集分流用
}

type Task struct {
	ExternalID      string  `json:"externalId"`
	Name            string  `json:"name"`
	Status          Status  `json:"status"`
	Progress        float64 `json:"progress"`
	SpeedBps        int64   `json:"speedBps"`
	DownloadedBytes int64   `json:"downloadedBytes"`
	TotalBytes      int64   `json:"totalBytes"`
	Error           string  `json:"error"`
}

type Adapter interface {
	Name() string
	Test(ctx context.Context) error
	Add(ctx context.Context, req AddRequest) (string, error)
	Get(ctx context.Context, externalID string) (*Task, error)
	Pause(ctx context.Context, externalID string) error
	Resume(ctx context.Context, externalID string) error
	Remove(ctx context.Context, externalID string, deleteFiles bool) error
	// Files 返回任务落盘后的文件相对路径清单（相对 SavePath）。
	Files(ctx context.Context, externalID string) ([]string, error)
}

type Registry struct {
	mu       sync.RWMutex
	adapters map[string]Adapter
}

func NewRegistry(adapters ...Adapter) *Registry {
	r := &Registry{adapters: map[string]Adapter{}}
	for _, a := range adapters {
		r.adapters[a.Name()] = a
	}
	return r
}

func (r *Registry) Get(name string) (Adapter, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.adapters[name]
	if !ok {
		return nil, fmt.Errorf("未配置的下载器：%s", name)
	}
	return a, nil
}

func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.adapters))
	for n := range r.adapters {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Set 注册或替换一个下载器（设置页改连接后调用）。
func (r *Registry) Set(a Adapter) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.adapters[a.Name()] = a
}

// Remove 摘掉一个下载器。
func (r *Registry) Remove(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.adapters, name)
}
