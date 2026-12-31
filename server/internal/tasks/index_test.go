package tasks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/library"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// doneAdapter 是已经下完的下载器：文件清单由测试指定，删没删过也记下来。
type doneAdapter struct {
	files   []string
	filesFn func() ([]string, error)
}

func (a *doneAdapter) Name() string { return "done" }
func (a *doneAdapter) Add(context.Context, downloader.AddRequest) (string, error) {
	return "x1", nil
}
func (a *doneAdapter) Pause(context.Context, string) error        { return nil }
func (a *doneAdapter) Resume(context.Context, string) error       { return nil }
func (a *doneAdapter) Remove(context.Context, string, bool) error { return nil }
func (a *doneAdapter) Test(context.Context) error                 { return nil }
func (a *doneAdapter) Get(context.Context, string) (*downloader.Task, error) {
	return &downloader.Task{Status: downloader.StatusCompleted, Progress: 1}, nil
}
func (a *doneAdapter) Files(context.Context, string) ([]string, error) {
	if a.filesFn != nil {
		return a.filesFn()
	}
	return a.files, nil
}

// newDone 准备一个已经交给下载器、下载器说下完了的任务；files 会真的写到磁盘上。
func newDone(t *testing.T, files ...string) (*Service, *doneAdapter, *store.Store, *store.Task) {
	t.Helper()
	st := newStore(t)
	setRoot(t, st, t.TempDir())
	workID, _ := st.UpsertWork(&store.Work{BgmSubjectID: 9, TitleCN: "某番"})
	ep, _ := st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: 1, Type: store.EpMain, Sort: 1, EpNo: 1})
	rel, _, _ := st.UpsertRelease(&store.Release{EpisodeID: ep, Subgroup: "某组", Magnet: "magnet:?xt=urn:btih:aaaa", Infohash: "aaaa"})
	adapter := &doneAdapter{files: files}
	svc := New(st, downloader.NewRegistry(adapter))
	ctx := context.Background()
	task, err := svc.Create(ctx, CreateRequest{WorkID: workID, EpisodeID: ep, ReleaseID: rel, Downloader: "done"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		full := filepath.Join(task.SavePath, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("视频"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.SubmitPending(ctx); err != nil {
		t.Fatal(err)
	}
	if task, err = st.GetTask(task.ID); err != nil {
		t.Fatal(err)
	}
	return svc, adapter, st, task
}

func status(t *testing.T, st *store.Store, id int64) *store.Task {
	t.Helper()
	task, err := st.GetTask(id)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func TestIndexStoresPathFromArchiveRoot(t *testing.T) {
	svc, _, st, task := newDone(t, "合集/[某组] 某番 - 01.mkv")
	if err := svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	files, _ := st.ListFiles()
	if len(files) != 1 || files[0].Path != "某番/合集/[某组] 某番 - 01.mkv" || files[0].Subgroup != "某组" {
		t.Fatalf("入库的文件 = %+v", files)
	}
	if got := status(t, st, task.ID).Status; got != store.TaskCompleted {
		t.Fatalf("状态 = %q", got)
	}
	if entries, _ := os.ReadDir(task.SavePath); len(entries) != 1 {
		t.Fatalf("作品目录里不该多出别的文件：%v", entries)
	}
}

// 下载器说下完了，AniCamp 这边却一个文件都看不到（多半是两边的目录对不上）：要报出来，不能登记一个放不了的视频。
func TestIndexFailsWhenNothingOnDisk(t *testing.T) {
	svc, adapter, st, task := newDone(t)
	adapter.files = []string{"[某组] 某番 - 01.mkv"}
	_ = svc.Tick(context.Background())
	got := status(t, st, task.ID)
	if n, _ := st.CountFiles(); n != 0 || got.Status != store.TaskFailed || !strings.Contains(got.Error, task.SavePath) {
		t.Fatalf("登记了 %d 个文件，任务 = %q %q", n, got.Status, got.Error)
	}
	// 目录修好以后点重试，不用重新下载
	if err := os.MkdirAll(task.SavePath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(task.SavePath, adapter.files[0]), []byte("视频"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := svc.Retry(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}
	_ = svc.Tick(context.Background())
	if n, _ := st.CountFiles(); n != 1 || status(t, st, task.ID).Status != store.TaskCompleted {
		t.Fatalf("重试后登记了 %d 个文件", n)
	}
}

// 清空下载：任务早就没了的视频也要一起删。
func TestClearAlsoRemovesFilesWithoutTask(t *testing.T) {
	svc, _, st, task := newDone(t, "[某组] 某番 - 01.mkv")
	ctx := context.Background()
	_ = svc.Tick(ctx)
	if err := st.DeleteTask(task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if n, _ := st.CountFiles(); n != 0 {
		t.Fatalf("还剩 %d 个文件", n)
	}
	if _, err := os.Stat(filepath.Join(task.SavePath, "[某组] 某番 - 01.mkv")); !os.IsNotExist(err) {
		t.Fatal("磁盘上的视频没删掉")
	}
}

// 磁盘上删不掉时，媒体库里的记录要留着，不然视频就成了没人认的文件。
func TestDeleteKeepsRecordWhenDiskRefuses(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受目录权限限制")
	}
	svc, _, st, task := newDone(t, "[某组] 某番 - 01.mkv")
	ctx := context.Background()
	_ = svc.Tick(ctx)
	if err := os.Chmod(task.SavePath, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(task.SavePath, 0o755) })
	if err := svc.Remove(ctx, task.ID, true); err == nil {
		t.Fatal("删不掉应当报错")
	}
	if n, _ := st.CountFiles(); n != 1 {
		t.Fatalf("记录剩 %d 条，want 1", n)
	}
}

// 入库入到一半断电：状态不能已经是「完成」，重启后要接着把剩下的入完，也不重复登记。
func TestIndexResumesAfterCrash(t *testing.T) {
	svc, adapter, st, task := newDone(t, "[某组] 某番 - 01.mkv", "[某组] 某番 - 01.ass")
	ctx, crash := context.WithCancel(context.Background())
	adapter.filesFn = func() ([]string, error) {
		if got := status(t, st, task.ID).Status; got == store.TaskCompleted {
			t.Error("还没入库就写成了完成")
		}
		crash()
		return nil, ctx.Err()
	}
	_ = svc.Tick(ctx)
	if got := status(t, st, task.ID); got.Status == store.TaskCompleted || got.Status == store.TaskFailed {
		t.Fatalf("退出时打断的入库被写成了 %q", got.Status)
	}
	// 上次已经登记了第一个
	if _, err := st.InsertFile(&store.File{WorkID: task.WorkID, EpisodeID: task.EpisodeID, ReleaseID: task.ReleaseID,
		Role: store.RoleMain, Path: "某番/[某组] 某番 - 01.mkv", TaskID: task.ID}); err != nil {
		t.Fatal(err)
	}
	adapter.filesFn = nil
	restarted := New(st, svc.reg)
	for range 3 {
		_ = restarted.Tick(context.Background())
	}
	if n, _ := st.CountFiles(); n != 2 || status(t, st, task.ID).Status != store.TaskCompleted {
		t.Fatalf("登记了 %d 个文件，状态 %q", n, status(t, st, task.ID).Status)
	}
}

// unplug 模拟归档盘没挂上：挂载点还在，里面是空的。返回的函数把盘挂回来。
func unplug(t *testing.T, st *store.Store) (plug func()) {
	t.Helper()
	root, err := library.Check(st)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(root, root+"-盘"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Remove(root); err != nil { // 不是空的就删不掉：说明往挂载点里写了东西
			t.Fatal(err)
		}
		if err := os.Rename(root+"-盘", root); err != nil {
			t.Fatal(err)
		}
	}
}

// 归档盘没挂上：下完的先不入库、不算失败，挂回来自动入库。
func TestIndexWaitsForArchiveRoot(t *testing.T) {
	svc, _, st, task := newDone(t, "[某组] 某番 - 01.mkv")
	ctx := context.Background()
	plug := unplug(t, st)
	_ = svc.Tick(ctx)
	if got := status(t, st, task.ID); got.Status != store.TaskDownloading || got.Error == "" {
		t.Fatalf("盘没挂上时任务 = %q %q", got.Status, got.Error)
	}
	plug()
	_ = svc.Tick(ctx)
	if got := status(t, st, task.ID); got.Status != store.TaskCompleted || got.Error != "" {
		t.Fatalf("挂回来以后任务 = %q %q", got.Status, got.Error)
	}
}

// 归档盘没挂上：新下载留着不交给下载器，免得下到系统盘里；挂回来自动接着交。
func TestSubmitWaitsForArchiveRoot(t *testing.T) {
	svc, adapter, st, req := newSlowService(t)
	ctx := context.Background()
	plug := unplug(t, st)
	task, err := svc.Create(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SubmitPending(ctx); err != nil {
		t.Fatal(err)
	}
	if got := status(t, st, task.ID); adapter.adds.Load() != 0 || got.Status != store.TaskWaiting || got.Error == "" {
		t.Fatalf("交了 %d 次，任务 = %q %q", adapter.adds.Load(), got.Status, got.Error)
	}
	plug()
	if err := svc.SubmitPending(ctx); err != nil {
		t.Fatal(err)
	}
	if got := status(t, st, task.ID); adapter.adds.Load() != 1 || got.Error != "" {
		t.Fatalf("交了 %d 次，任务报错 = %q", adapter.adds.Load(), got.Error)
	}
}

// 归档盘没挂上时删视频：什么都不能动，不然记录没了、视频还在盘上。
func TestDeleteRefusedWhileOffline(t *testing.T) {
	svc, _, st, task := newDone(t, "[某组] 某番 - 01.mkv")
	ctx := context.Background()
	_ = svc.Tick(ctx)
	files, _ := st.ListFiles()
	unplug(t, st)
	if err := svc.Remove(ctx, task.ID, true); !errors.Is(err, library.ErrOffline) {
		t.Errorf("删任务和视频：%v", err)
	}
	if err := svc.DeleteFile(context.Background(), &files[0]); !errors.Is(err, library.ErrOffline) {
		t.Errorf("删视频：%v", err)
	}
	// 排在前面的任务没有视频，也不能先被删掉
	empty, err := st.InsertTask(&store.Task{WorkID: task.WorkID, EpisodeID: task.EpisodeID, ReleaseID: task.ReleaseID, Downloader: "fake", Status: store.TaskFailed})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Clear(ctx); !errors.Is(err, library.ErrOffline) {
		t.Errorf("清空：%v", err)
	}
	if _, err := st.GetTask(empty); err != nil {
		t.Errorf("清空被拒绝了，却已经删掉一个任务：%v", err)
	}
	if n, _ := st.CountFiles(); n != 1 {
		t.Errorf("记录剩 %d 条，want 1", n)
	}
	_ = status(t, st, task.ID)
	if err := svc.Remove(ctx, task.ID, false); err != nil {
		t.Errorf("只删任务不碰盘，应当可以：%v", err)
	}
}

// 合集里按绝对集数、带版本号写的文件，要落到对的那一集，不能凑成「第 0 集」或截成第 115 集。
func TestCollectionLandsOnRightEpisodes(t *testing.T) {
	svc, adapter, st, task := newDone(t)
	if err := os.MkdirAll(task.SavePath, 0o755); err != nil {
		t.Fatal(err)
	}
	names := map[string]float64{
		"[组] 某番 - 1153 [1080p].mkv": 1153, "[组] 某番 EP1155 [1080p].mkv": 1155, "[组] 某番 [03v2][1080p].mkv": 3,
	}
	for name, no := range names {
		if _, err := st.UpsertEpisode(&store.Episode{WorkID: task.WorkID, BgmEpID: 1000 + int64(no), Type: store.EpMain, Sort: no, EpNo: no}); err != nil {
			t.Fatal(err)
		}
		adapter.files = append(adapter.files, name)
		if err := os.WriteFile(filepath.Join(task.SavePath, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	before, _ := st.ListEpisodes(task.WorkID)
	if _, err := st.DB().Exec(`UPDATE tasks SET is_collection = 1 WHERE id = ?`, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	files, _ := st.ListFilesByWork(task.WorkID)
	for _, f := range files {
		ep, err := st.GetEpisode(f.EpisodeID)
		if err != nil || ep.EpNo != names[filepath.Base(f.Path)] {
			t.Errorf("%s 落到了 %+v", f.Path, ep)
		}
	}
	after, _ := st.ListEpisodes(task.WorkID)
	if len(files) != len(names) || len(after) != len(before) {
		t.Errorf("入库 %d 个，多出 %d 集", len(files), len(after)-len(before))
	}
}
