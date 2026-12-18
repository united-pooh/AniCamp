// Package tracker 负责更新检测（D27）：后台轮询「在看」的番、偏好字幕组发布后自动下载，
// 以及首页「我的追番」四组的计算（§8.3）。
package tracker

import (
	"context"
	"log"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/united-pooh/anicamp/server/internal/source"
	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/tasks"
)

type Tracker struct {
	st         *store.Store
	src        *source.Service
	tasks      *tasks.Service
	downloader func() string

	trigger chan struct{}

	mu    sync.Mutex
	state State
}

type State struct {
	Running     bool      `json:"running"`
	LastAt      time.Time `json:"lastAt"`
	NextAt      time.Time `json:"nextAt"`
	LastErr     string    `json:"lastErr"`
	NewReleases int       `json:"newReleases"`
	AutoTasks   int       `json:"autoTasks"`
}

func New(st *store.Store, src *source.Service, svc *tasks.Service, downloader func() string) *Tracker {
	return &Tracker{st: st, src: src, tasks: svc, downloader: downloader, trigger: make(chan struct{}, 1)}
}

func (t *Tracker) State() State {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.state
}

// Interval 读设置里的轮询间隔（分钟，默认 30，最少 5）。
func (t *Tracker) Interval() time.Duration {
	v, _ := t.st.GetSetting("pollMinutes")
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n <= 0 {
		n = 30
	}
	if n < 5 {
		n = 5
	}
	return time.Duration(n) * time.Minute
}

// Start 启动后台轮询；启动后 1 分钟先跑一轮，之后按设置间隔。
func (t *Tracker) Start(ctx context.Context) {
	go func() {
		wait := time.Minute
		for {
			t.mu.Lock()
			t.state.NextAt = time.Now().Add(wait)
			t.mu.Unlock()
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			case <-t.trigger:
				timer.Stop()
			}
			t.RunOnce(ctx)
			wait = t.Interval()
		}
	}()
}

// Refresh 请求立即检测一次（首页「立即刷新」）。已经排队时不重复。
func (t *Tracker) Refresh() bool {
	select {
	case t.trigger <- struct{}{}:
		return true
	default:
		return false
	}
}

// RunOnce 检测一轮：放送中的在看番每轮都查；已完结的在看番一天查一次。
func (t *Tracker) RunOnce(ctx context.Context) {
	t.mu.Lock()
	if t.state.Running {
		t.mu.Unlock()
		return
	}
	t.state.Running = true
	t.mu.Unlock()

	newCount, autoCount := 0, 0
	var errs []string
	defer func() {
		t.mu.Lock()
		t.state.Running = false
		t.state.LastAt = time.Now()
		t.state.NewReleases = newCount
		t.state.AutoTasks = autoCount
		t.state.LastErr = strings.Join(errs, "；")
		t.mu.Unlock()
	}()

	ids, err := t.st.DoingWorkIDs()
	if err != nil {
		errs = append(errs, err.Error())
		return
	}
	var mu sync.Mutex
	sem := make(chan struct{}, 2)
	var wg sync.WaitGroup
	for _, id := range ids {
		w, err := t.st.GetWork(id)
		if err != nil {
			continue
		}
		last, _ := time.Parse(time.RFC3339, w.ReleasesAt)
		if w.Status != "RELEASING" && !last.IsZero() && time.Since(last) < 24*time.Hour {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(w *store.Work) {
			defer wg.Done()
			defer func() { <-sem }()
			res, err := t.src.Refresh(ctx, w.ID)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, w.TitleCN+"："+err.Error())
				return
			}
			newCount += len(res.New)
			if w.AutoDownload {
				autoCount += t.autoDownload(ctx, w, res.New)
			}
		}(w)
	}
	wg.Wait()
	if newCount > 0 || autoCount > 0 {
		log.Printf("更新检测：新发布 %d 条，自动下载 %d 集", newCount, autoCount)
	}
}

// autoDownload 偏好字幕组一发布就下载（D27）。只看这一轮新出现的发布，不会把旧集全拉下来。
func (t *Tracker) autoDownload(ctx context.Context, w *store.Work, fresh []store.Release) int {
	if w.SubgroupPref == "" || len(fresh) == 0 {
		return 0
	}
	files, _ := t.st.ListFilesByWork(w.ID)
	hasFile := map[int64]bool{}
	for _, f := range files {
		if f.Role == store.RoleMain {
			hasFile[f.EpisodeID] = true
		}
	}
	active, _ := t.st.ActiveTasksByEpisode(w.ID)
	byEp := map[int64][]store.Release{}
	for _, r := range fresh {
		if r.Subgroup == w.SubgroupPref {
			byEp[r.EpisodeID] = append(byEp[r.EpisodeID], r)
		}
	}
	n := 0
	for epID, rels := range byEp {
		if hasFile[epID] {
			continue
		}
		if _, busy := active[epID]; busy {
			continue
		}
		best := PickRelease(rels)
		if _, err := t.tasks.Create(ctx, tasks.CreateRequest{
			WorkID: w.ID, EpisodeID: epID, ReleaseID: best.ID, Downloader: t.downloader(),
		}); err != nil {
			log.Printf("自动下载 %s 失败：%v", w.TitleCN, err)
			continue
		}
		n++
	}
	return n
}

// PickRelease 在同一字幕组的几个版本里挑一个：1080p 优先、简体优先、新的优先。
func PickRelease(rels []store.Release) store.Release {
	sorted := append([]store.Release(nil), rels...)
	score := func(r store.Release) int {
		s := 0
		switch r.Resolution {
		case "1080p":
			s += 30
		case "2160p":
			s += 20
		case "720p":
			s += 10
		}
		if strings.Contains(r.Lang, "zh-Hans") {
			s += 5
		}
		return s
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		si, sj := score(sorted[i]), score(sorted[j])
		if si != sj {
			return si > sj
		}
		return sorted[i].PublishedAt > sorted[j].PublishedAt
	})
	return sorted[0]
}
