package tasks

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// flakyAdapter 按任务给出结果，记下被问了几次。
type flakyAdapter struct {
	downloader.Adapter
	asked int
	down  error            // 整个下载器都问不到
	bad   map[string]error // 只有这个任务出错
}

func (a *flakyAdapter) Name() string { return "slow" }

func (a *flakyAdapter) Get(_ context.Context, id string) (*downloader.Task, error) {
	a.asked++
	if a.down != nil {
		return nil, a.down
	}
	if err := a.bad[id]; err != nil {
		return nil, err
	}
	return &downloader.Task{ExternalID: id, Status: downloader.StatusDownloading, Progress: 0.5, SpeedBps: 100}, nil
}

var refused = &url.Error{Op: "Post", URL: "http://qb:8080/api/v2/auth/login", Err: &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}}

// newFlaky 建几个正在下载的任务，时间由 pass 往前拨。
func newFlaky(t *testing.T, ids ...string) (svc *Service, a *flakyAdapter, get func(i int) *store.Task, pass func(time.Duration)) {
	t.Helper()
	st := newStore(t)
	setRoot(t, st, t.TempDir())
	work, _ := st.UpsertWork(&store.Work{BgmSubjectID: 9, TitleCN: "某番"})
	a = &flakyAdapter{bad: map[string]error{}}
	svc = New(st, downloader.NewRegistry(&slowAdapter{}))
	var tasks []int64
	for i, id := range ids {
		ep, _ := st.UpsertEpisode(&store.Episode{WorkID: work, BgmEpID: int64(i + 1), Type: store.EpMain, Sort: float64(i + 1), EpNo: float64(i + 1)})
		rel, _, _ := st.UpsertRelease(&store.Release{EpisodeID: ep, Subgroup: "ANi", Magnet: "magnet:?xt=urn:btih:" + id, Infohash: id})
		task, err := svc.Create(t.Context(), CreateRequest{WorkID: work, EpisodeID: ep, ReleaseID: rel, Downloader: "slow"})
		if err != nil {
			t.Fatal(err)
		}
		tasks = append(tasks, task.ID)
	}
	if err := svc.SubmitPending(t.Context()); err != nil {
		t.Fatal(err)
	}
	svc.reg.Set(a)
	at := time.Now()
	svc.now = func() time.Time { return at }
	tick(t, svc)
	a.asked = 0
	return svc, a, func(i int) *store.Task { return status(t, st, tasks[i]) }, func(d time.Duration) { at = at.Add(d) }
}

func tick(t *testing.T, svc *Service) {
	t.Helper()
	if err := svc.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// 下载器重启、断网时只是问不到，不是任务没了：保持原状，连上后自己接着走。
func TestTickKeepsTasksWhileDownloaderIsDown(t *testing.T) {
	svc, a, get, pass := newFlaky(t, "aaaa", "bbbb")
	a.down = refused
	for range 5 {
		tick(t, svc)
	}
	for i := range 2 {
		got := get(i)
		if got.Status != store.TaskDownloading || got.Progress != 0.5 || got.SpeedBps != 0 {
			t.Fatalf("连不上时应保持原状、速度归零：%+v", got)
		}
		if got.Error != "连不上下载器：连接被拒绝" {
			t.Fatalf("原因 = %q", got.Error)
		}
	}
	if a.asked != 1 {
		t.Errorf("连不上时不该一直问、也不该每个任务都等一遍，问了 %d 次", a.asked)
	}

	a.down = nil
	pass(askAgain)
	tick(t, svc)
	for i := range 2 {
		if got := get(i); got.Status != store.TaskDownloading || got.Error != "" || got.SpeedBps != 100 {
			t.Errorf("连上后应接着更新：%+v", got)
		}
	}
}

// 刚重启的下载器可能还没把任务列全，等一阵子还查不到才算没有了。
func TestTickWaitsForTasksAfterDownloaderComesBack(t *testing.T) {
	svc, a, get, pass := newFlaky(t, "aaaa")
	a.down = refused
	tick(t, svc)
	a.down = downloader.ErrNotFound
	pass(askAgain)
	tick(t, svc)
	if got := get(0); got.Status != store.TaskDownloading {
		t.Fatalf("刚连上还没列出来，不能算没有了：%+v", got)
	}
	pass(listGrace)
	tick(t, svc)
	if got := get(0); got.Status != store.TaskFailed {
		t.Fatalf("等过了还查不到，应是失败：%+v", got)
	}
}

// qBittorrent 连着登录失败 5 次会把 IP 封一小时：密码不对就别一直试，改了设置再马上试。
func TestTickDoesNotHammerRejectedLogin(t *testing.T) {
	svc, a, get, pass := newFlaky(t, "aaaa", "bbbb")
	a.down = fmt.Errorf("%w：HTTP 200 Fails.", downloader.ErrLogin)
	for range 60 {
		tick(t, svc)
		pass(10 * time.Second)
	}
	if a.asked != 1 {
		t.Errorf("十分钟里登录了 %d 次", a.asked)
	}
	if got := get(1); got.Status != store.TaskDownloading || !strings.Contains(got.Error, "登录") {
		t.Errorf("应保持原状并写明登录不了：%+v", got)
	}
	fixed := &flakyAdapter{}
	svc.reg.Set(fixed) // 保存设置会换一个新的
	tick(t, svc)
	if got := get(0); fixed.asked != 2 || got.Error != "" {
		t.Errorf("改了设置应马上再试：问了 %d 次，%+v", fixed.asked, got)
	}
}

// 只有一个任务问不出来时，别的照常更新。
func TestTickOneBadTaskDoesNotBlockOthers(t *testing.T) {
	svc, a, get, _ := newFlaky(t, "aaaa", "bbbb")
	a.bad["aaaa"] = errors.New("aria2 tellStatus: HTTP 500")
	for range 3 {
		tick(t, svc)
	}
	if a.asked != 6 || get(0).Status != store.TaskDownloading || !strings.Contains(get(0).Error, "HTTP 500") || get(1).Error != "" || get(1).SpeedBps != 100 {
		t.Errorf("问了 %d 次，%+v，%+v", a.asked, get(0), get(1))
	}
}

// 正在退出时请求会被掐断，不能记成出错。
func TestTickLeavesTasksAloneOnShutdown(t *testing.T) {
	svc, a, get, _ := newFlaky(t, "aaaa")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	a.down = &url.Error{Op: "Get", URL: "http://qb", Err: context.Canceled}
	_ = svc.Tick(ctx)
	if got := get(0); got.Status != store.TaskDownloading || got.Error != "" {
		t.Errorf("%+v", got)
	}
}

// 下完了正要取文件清单时断线：等连上再入库。
func TestIndexWaitsForDownloader(t *testing.T) {
	svc, adapter, st, task := newDone(t, "[某组] 某番 - 01.mkv")
	adapter.filesFn = func() ([]string, error) { return nil, refused }
	tick(t, svc)
	if got := status(t, st, task.ID); got.Status != store.TaskDownloading || got.Error != "连不上下载器：连接被拒绝" {
		t.Fatalf("应等着入库：%+v", got)
	}
	adapter.filesFn = nil
	tick(t, svc)
	if got := status(t, st, task.ID); got.Status != store.TaskCompleted || got.Error != "" {
		t.Fatalf("连上后应入库：%+v", got)
	}
}
