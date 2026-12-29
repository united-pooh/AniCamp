package downloader

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Fake 是演示用的假下载器：它真的往归档目录里写文件，
// 于是「下发 → 进度 → 完成 → 入库 → 播放」整条链路可以被真实走通，
// 而不依赖本机跑着 qBittorrent / aria2。
type Fake struct {
	mu       sync.Mutex
	tasks    map[string]*fakeTask
	seq      int
	sample   []byte
	duration time.Duration
	tick     time.Duration
}

type fakeTask struct {
	id       string
	req      AddRequest
	status   Status
	elapsed  time.Duration
	total    int64
	done     int64
	speed    int64
	err      string
	created  bool
	finished bool
}

func NewFake(sample []byte, duration time.Duration) *Fake {
	if duration <= 0 {
		duration = 12 * time.Second
	}
	f := &Fake{
		tasks:    map[string]*fakeTask{},
		sample:   sample,
		duration: duration,
		tick:     300 * time.Millisecond,
	}
	return f
}

func (f *Fake) Name() string { return "fake" }

func (f *Fake) Test(ctx context.Context) error { return nil }

func (f *Fake) Add(ctx context.Context, req AddRequest) (string, error) {
	if strings.TrimSpace(req.SavePath) == "" {
		return "", fmt.Errorf("fake: 缺少归档路径")
	}
	f.mu.Lock()
	f.seq++
	id := fmt.Sprintf("fake-%d", f.seq)
	total := int64(0)
	for _, rel := range req.Files {
		total += f.sizeFor(rel)
	}
	if total == 0 {
		total = int64(len(f.sample)) * 4
	}
	f.tasks[id] = &fakeTask{
		id: id, req: req, status: StatusDownloading, total: total,
	}
	f.mu.Unlock()

	go f.run(id)
	return id, nil
}

func (f *Fake) sizeFor(rel string) int64 {
	if isVideoPath(rel) {
		return int64(len(f.sample))
	}
	return 4096
}

func (f *Fake) run(id string) {
	ticker := time.NewTicker(f.tick)
	defer ticker.Stop()
	for range ticker.C {
		f.mu.Lock()
		t, ok := f.tasks[id]
		if !ok {
			f.mu.Unlock()
			return
		}
		switch t.status {
		case StatusPaused, StatusFailed, StatusCompleted:
			if t.status == StatusCompleted || t.status == StatusFailed {
				f.mu.Unlock()
				return
			}
			f.mu.Unlock()
			continue
		}
		t.elapsed += f.tick
		ratio := float64(t.elapsed) / float64(f.duration)
		if ratio > 1 {
			ratio = 1
		}
		// 磁链里带 anicamp-fail 时模拟失败（D2 失败路径）。
		if strings.Contains(t.req.Magnet, "anicamp-fail") && ratio > 0.4 {
			t.status = StatusFailed
			t.err = "模拟失败：种子无可用 peer"
			t.speed = 0
			f.mu.Unlock()
			return
		}
		newDone := int64(float64(t.total) * ratio)
		delta := newDone - t.done
		t.done = newDone
		t.speed = int64(float64(delta)/f.tick.Seconds()) * int64(0.85+rand.Float64()*0.3)
		if ratio >= 1 {
			f.mu.Unlock()
			f.materialize(id)
			return
		}
		f.mu.Unlock()
	}
}

// materialize 把任务落盘：视频文件写示例视频，其它写占位文件。
// 文件名保持种子里的原样（铁律：不改名）。
func (f *Fake) materialize(id string) {
	f.mu.Lock()
	t, ok := f.tasks[id]
	if !ok {
		f.mu.Unlock()
		return
	}
	req := t.req
	f.mu.Unlock()

	if err := os.MkdirAll(req.SavePath, 0o755); err != nil {
		f.fail(id, err)
		return
	}
	files := req.Files
	if len(files) == 0 {
		files = []string{req.Name + ".mp4"}
	}
	for _, rel := range files {
		clean := filepath.Clean(filepath.FromSlash(rel))
		if strings.HasPrefix(clean, "..") {
			continue
		}
		full := filepath.Join(req.SavePath, clean)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			f.fail(id, err)
			return
		}
		var payload []byte
		if isVideoPath(rel) {
			payload = f.sample
		} else {
			payload = []byte("AniCamp 演示占位文件（真实下载器会写入真实内容）\n")
		}
		if err := os.WriteFile(full, payload, 0o644); err != nil {
			f.fail(id, err)
			return
		}
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if t, ok := f.tasks[id]; ok {
		t.status = StatusCompleted
		t.done = t.total
		t.speed = 0
		t.created = true
		t.finished = true
	}
}

func (f *Fake) fail(id string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t, ok := f.tasks[id]; ok {
		t.status = StatusFailed
		t.err = err.Error()
		t.speed = 0
	}
}

func (f *Fake) Get(ctx context.Context, id string) (*Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.tasks[id]
	if !ok {
		return nil, ErrNotFound
	}
	progress := 0.0
	if t.total > 0 {
		progress = float64(t.done) / float64(t.total)
	}
	return &Task{
		ExternalID: id, Name: t.req.Name, Status: t.status, Progress: progress,
		SpeedBps: t.speed, DownloadedBytes: t.done, TotalBytes: t.total, Error: t.err,
	}, nil
}

func (f *Fake) Pause(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.tasks[id]
	if !ok {
		return ErrNotFound
	}
	if t.status == StatusDownloading || t.status == StatusWaiting {
		t.status = StatusPaused
		t.speed = 0
	}
	return nil
}

func (f *Fake) Resume(ctx context.Context, id string) error {
	f.mu.Lock()
	t, ok := f.tasks[id]
	if !ok {
		f.mu.Unlock()
		return ErrNotFound
	}
	switch t.status {
	case StatusPaused:
		t.status = StatusDownloading
		go f.run(id)
	case StatusFailed:
		// 重试：清掉错误，从头再来（假下载器不做断点续传）。
		t.status = StatusDownloading
		t.err = ""
		t.elapsed = 0
		t.done = 0
		t.req.Magnet = strings.ReplaceAll(t.req.Magnet, "anicamp-fail", "")
		go f.run(id)
	}
	f.mu.Unlock()
	return nil
}

func (f *Fake) Remove(ctx context.Context, id string, deleteFiles bool) error {
	f.mu.Lock()
	t, ok := f.tasks[id]
	if !ok {
		f.mu.Unlock()
		return ErrNotFound
	}
	delete(f.tasks, id)
	savePath, files := t.req.SavePath, t.req.Files
	f.mu.Unlock()

	if deleteFiles && savePath != "" {
		for _, rel := range files {
			clean := filepath.Clean(filepath.FromSlash(rel))
			if strings.HasPrefix(clean, "..") {
				continue
			}
			_ = os.Remove(filepath.Join(savePath, clean))
		}
	}
	return nil
}

// Files 返回落盘后的相对路径清单；任务未完成时返回种子清单（预解析结果）。
func (f *Fake) Files(ctx context.Context, id string) ([]string, error) {
	f.mu.Lock()
	t, ok := f.tasks[id]
	if !ok {
		f.mu.Unlock()
		return nil, ErrNotFound
	}
	savePath, files, finished := t.req.SavePath, t.req.Files, t.finished
	f.mu.Unlock()

	if !finished {
		return files, nil
	}
	var out []string
	err := filepath.Walk(savePath, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || info.Name() == "manifest.json" { // 旧版本留在作品目录里的索引
			return nil
		}
		rel, err := filepath.Rel(savePath, p)
		if err != nil {
			return err
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func isVideoPath(rel string) bool {
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".mkv", ".mp4", ".avi", ".wmv", ".m4v", ".ts", ".flv", ".webm", ".mov":
		return true
	}
	return false
}
