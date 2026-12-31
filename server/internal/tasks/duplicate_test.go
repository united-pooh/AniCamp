package tasks

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// slowAdapter 模拟 qBittorrent：受理要花时间，任务过一会儿才在列表里出现。
type slowAdapter struct {
	downloader.Adapter
	adds    atomic.Int32
	removes atomic.Int32
	visible atomic.Bool
	addErr  error

	resumeErr error
}

func (a *slowAdapter) Name() string { return "slow" }

func (a *slowAdapter) Add(ctx context.Context, req downloader.AddRequest) (string, error) {
	a.adds.Add(1)
	time.Sleep(20 * time.Millisecond)
	return req.Infohash, a.addErr
}

func (a *slowAdapter) Remove(ctx context.Context, id string, deleteFiles bool) error {
	a.removes.Add(1)
	return nil
}

func (a *slowAdapter) Resume(context.Context, string) error { return a.resumeErr }

func (a *slowAdapter) Get(ctx context.Context, id string) (*downloader.Task, error) {
	if !a.visible.Load() {
		return nil, downloader.ErrNotFound
	}
	return &downloader.Task{ExternalID: id, Status: downloader.StatusDownloading, Progress: 0.5}, nil
}

func newSlowService(t *testing.T) (*Service, *slowAdapter, *store.Store, CreateRequest) {
	t.Helper()
	st := newStore(t)
	root := t.TempDir()
	workID, _ := st.UpsertWork(&store.Work{BgmSubjectID: 9, TitleCN: "画完这个再去死"})
	ep, _ := st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: 1, Type: store.EpMain, Sort: 1, EpNo: 1})
	rel, _, _ := st.UpsertRelease(&store.Release{EpisodeID: ep, Subgroup: "ANi", Magnet: "magnet:?xt=urn:btih:aaaa", Infohash: "aaaa"})
	adapter := &slowAdapter{}
	setRoot(t, st, root)
	svc := New(st, downloader.NewRegistry(adapter))
	return svc, adapter, st, CreateRequest{WorkID: workID, EpisodeID: ep, ReleaseID: rel, Downloader: "slow"}
}

// 连点「下发所选」时同一个版本会同时下发好几次：只能留下一个任务，下载器也只收到一次。
func TestCreateSameReleaseConcurrentlyMakesOneTask(t *testing.T) {
	svc, adapter, st, req := newSlowService(t)
	ids := make([]int64, 8)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() {
			task, err := svc.Create(context.Background(), req)
			if err != nil {
				t.Error(err)
				return
			}
			ids[i] = task.ID
		})
	}
	wg.Wait()
	if err := svc.SubmitPending(context.Background()); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListTasks("")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || adapter.adds.Load() != 1 {
		t.Fatalf("同一版本下发 8 次：任务 %d 条、下载器收到 %d 次，都应是 1", len(list), adapter.adds.Load())
	}
	for _, id := range ids {
		if id != list[0].ID {
			t.Fatalf("重复下发应返回已有任务 %d，得到 %v", list[0].ID, ids)
		}
	}
}

// 进行中（含暂停）的不重复建；失败的接着用原来那条，列表里不会越点越多；下载完的可以再下一次。
func TestCreateSameReleaseAgainAfterItEnded(t *testing.T) {
	for _, c := range []struct {
		status downloader.Status
		want   int
	}{
		{downloader.StatusWaiting, 1},
		{downloader.StatusDownloading, 1},
		{downloader.StatusPaused, 1},
		{downloader.StatusCompleted, 2},
		{downloader.StatusFailed, 1},
	} {
		t.Run(string(c.status), func(t *testing.T) {
			svc, _, st, req := newSlowService(t)
			first, err := svc.Create(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			first.Status = string(c.status)
			if err := st.UpdateTaskState(first); err != nil {
				t.Fatal(err)
			}
			if _, err := svc.Create(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			if list, _ := st.ListTasks(""); len(list) != c.want {
				t.Fatalf("任务数 = %d，want %d", len(list), c.want)
			}
		})
	}
}

// 失败后再次下发：原任务回到等待，重新交给下载器。
func TestCreateReusesFailedTask(t *testing.T) {
	svc, adapter, st, req := newSlowService(t)
	adapter.addErr = errors.New("连不上 qBittorrent")
	first, err := svc.Create(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	_ = svc.SubmitPending(context.Background())
	if got, _ := st.GetTask(first.ID); got.Status != string(downloader.StatusFailed) || got.Error != "连不上 qBittorrent" {
		t.Fatalf("交给下载器失败时任务应标成失败并写明原因：%+v", got)
	}
	adapter.addErr = nil
	again, err := svc.Create(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != first.ID || again.Status != string(downloader.StatusWaiting) || again.Error != "" {
		t.Fatalf("应复用任务 %d 并回到等待：%+v", first.ID, again)
	}
	_ = svc.SubmitPending(context.Background())
	if got, _ := st.GetTask(first.ID); got.ExternalID != "aaaa" || adapter.adds.Load() != 2 {
		t.Fatalf("应重新交给下载器：%+v，共 %d 次", got, adapter.adds.Load())
	}
}

// 下发只建任务，不等下载器：下载器再慢、连不上，窗口都能马上关。
func TestCreateDoesNotWaitForDownloader(t *testing.T) {
	svc, adapter, st, req := newSlowService(t)
	adapter.addErr = errors.New("连不上 qBittorrent")
	task, err := svc.Create(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if adapter.adds.Load() != 0 || task.Status != string(downloader.StatusWaiting) {
		t.Fatalf("创建时不该碰下载器：调用 %d 次，状态 %s", adapter.adds.Load(), task.Status)
	}
	// 还没交出去的任务不能拿去问下载器：qBittorrent 收到空编号会返回全部种子
	adapter.visible.Store(true)
	_ = svc.Tick(context.Background())
	if got, _ := st.GetTask(task.ID); got.Status != string(downloader.StatusWaiting) || got.Progress != 0 {
		t.Fatalf("没提交的任务被当成别的种子更新了：%+v", got)
	}
}

// 后台循环真的会把任务交出去；重启后，上次没来得及交的也会接着交。
func TestStartSubmitsPendingTasks(t *testing.T) {
	svc, adapter, _, req := newSlowService(t)
	if _, err := svc.Create(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	restarted := New(svc.st, svc.reg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	restarted.Start(ctx)
	deadline := time.Now().Add(3 * time.Second)
	for adapter.adds.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("3 秒内没有交给下载器")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// 排队时暂停就先不交，继续后再交；排队时删除就不交，也不去动下载器里的东西。
func TestPauseResumeRemoveBeforeSubmit(t *testing.T) {
	ctx := context.Background()
	svc, adapter, st, req := newSlowService(t)
	task, err := svc.Create(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Pause(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	_ = svc.SubmitPending(ctx)
	if adapter.adds.Load() != 0 {
		t.Fatal("暂停的任务不该交给下载器")
	}
	if err := svc.Resume(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.Remove(ctx, task.ID, false); err != nil {
		t.Fatal(err)
	}
	_ = svc.SubmitPending(ctx)
	if list, _ := st.ListTasks(""); len(list) != 0 || adapter.adds.Load() != 0 || adapter.removes.Load() != 0 {
		t.Fatalf("删除后：任务 %d、提交 %d 次、删除下载器任务 %d 次，都应是 0", len(list), adapter.adds.Load(), adapter.removes.Load())
	}
}

// 下载器里已经没有这个任务时，重试要重新提交；光发「继续」没有用。
func TestRetryResubmitsWhenDownloaderLostTask(t *testing.T) {
	ctx := context.Background()
	svc, adapter, st, req := newSlowService(t)
	task, _ := svc.Create(ctx, req)
	_ = svc.SubmitPending(ctx)
	svc.now = func() time.Time { return time.Now().Add(listGrace + time.Second) }
	_ = svc.Tick(ctx)
	if err := svc.Retry(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	_ = svc.SubmitPending(ctx)
	if got, _ := st.GetTask(task.ID); got.Status != string(downloader.StatusWaiting) || adapter.adds.Load() != 2 {
		t.Fatalf("重试后应重新提交：%+v，共 %d 次", got, adapter.adds.Load())
	}
}

// aria2 里出错的任务还查得到，但接不下去：「重试」和「继续」都要重新提交。
func TestRetryAndResumeResubmitWhenDownloaderCannotResume(t *testing.T) {
	for name, op := range map[string]func(*Service, context.Context, int64) error{"重试": (*Service).Retry, "继续": (*Service).Resume} {
		ctx := context.Background()
		svc, adapter, _, req := newSlowService(t)
		task, _ := svc.Create(ctx, req)
		_ = svc.SubmitPending(ctx)
		adapter.visible.Store(true)
		adapter.resumeErr = downloader.ErrNotFound
		if err := op(svc, ctx, task.ID); err != nil {
			t.Fatalf("%s：%v", name, err)
		}
		_ = svc.SubmitPending(ctx)
		if n := adapter.adds.Load(); n != 2 {
			t.Errorf("%s后应重新提交，共提交 %d 次", name, n)
		}
	}
}

// 种子链接由 qBittorrent 异步下载，刚下发时列表里还查不到，不能立刻判成失败（失败的任务不再轮询，也就不会入库）。
func TestTickWaitsForDownloaderToListNewTask(t *testing.T) {
	svc, adapter, st, req := newSlowService(t)
	task, err := svc.Create(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	_ = svc.SubmitPending(context.Background())
	if err := svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetTask(task.ID); got.Status == string(downloader.StatusFailed) {
		t.Fatalf("刚下发就被判失败：%s", got.Error)
	}
	adapter.visible.Store(true)
	if err := svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetTask(task.ID); got.Status != string(downloader.StatusDownloading) || got.Progress != 0.5 {
		t.Fatalf("任务出现后应继续更新进度：%+v", got)
	}
}

// 过了等待时间还查不到，才是真的没有了。
func TestTickFailsTaskMissingFromDownloader(t *testing.T) {
	svc, _, st, req := newSlowService(t)
	task, err := svc.Create(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	_ = svc.SubmitPending(context.Background())
	svc.now = func() time.Time { return time.Now().Add(listGrace + time.Second) }
	if err := svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetTask(task.ID); got.Status != string(downloader.StatusFailed) {
		t.Fatalf("status = %s, want failed", got.Status)
	}
}
