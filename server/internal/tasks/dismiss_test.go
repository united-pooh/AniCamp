package tasks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/library"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// submitted 建一个已经交给下载器、处于指定状态的任务；files 是已入库的文件数。
func submitted(t *testing.T, svc *Service, req CreateRequest, status downloader.Status, files int) (*store.Task, []int64) {
	t.Helper()
	ctx := context.Background()
	task, err := svc.Create(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SubmitPending(ctx); err != nil {
		t.Fatal(err)
	}
	if task, err = svc.st.GetTask(task.ID); err != nil {
		t.Fatal(err)
	}
	task.Status = string(status)
	if err := svc.st.UpdateTaskState(task); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for i := range files {
		id, err := svc.st.InsertFile(&store.File{WorkID: task.WorkID, EpisodeID: task.EpisodeID, ReleaseID: task.ReleaseID,
			Role: store.RoleMain, Path: string(rune('a'+i)) + ".mkv", TaskID: task.ID})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return task, ids
}

func visibleIDs(t *testing.T, st *store.Store) []int64 {
	t.Helper()
	list, err := st.ListVisibleTasks("")
	if err != nil {
		t.Fatal(err)
	}
	ids := []int64{}
	for _, task := range list {
		ids = append(ids, task.ID)
	}
	return ids
}

// 从列表移除下好的任务：列表里没有了，但视频还在，下载器也继续做种。
func TestDismissKeepsFilesPlayable(t *testing.T) {
	svc, adapter, st, req := newSlowService(t)
	task, files := submitted(t, svc, req, downloader.StatusCompleted, 1)
	if err := svc.Dismiss(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}
	if ids := visibleIDs(t, st); len(ids) != 0 {
		t.Fatalf("移除后列表里还有 %v", ids)
	}
	if _, _, err := st.LocateFile(files[0]); err != nil {
		t.Fatal(err)
	}
	if adapter.removes.Load() != 0 {
		t.Fatal("下好的任务只是移出列表，不该动下载器")
	}
	if all, _ := st.ListTasks(""); len(all) != 1 {
		t.Fatalf("清空媒体库、删除作品要能看到移除过的任务，得到 %d 条", len(all))
	}
}

// 没有入库文件的任务没什么可留的：从下载器和数据库里都删掉。
func TestDismissWithoutFilesDeletesTask(t *testing.T) {
	svc, adapter, st, req := newSlowService(t)
	task, _ := submitted(t, svc, req, downloader.StatusDownloading, 0)
	if err := svc.Dismiss(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}
	if all, _ := st.ListTasks(""); len(all) != 0 || adapter.removes.Load() != 1 {
		t.Fatalf("任务还剩 %d 条、通知下载器 %d 次，want 0、1", len(all), adapter.removes.Load())
	}
}

// 还在下载的任务移出列表就要停下来，不能在看不见的地方接着下，也不能再算「下载中」。
func TestDismissStopsActiveTaskWithFiles(t *testing.T) {
	svc, adapter, st, req := newSlowService(t)
	task, _ := submitted(t, svc, req, downloader.StatusDownloading, 1)
	if err := svc.Dismiss(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}
	active, _ := st.ActiveTasks()
	if len(active) != 0 || adapter.removes.Load() != 1 {
		t.Fatalf("进行中 %d 条、通知下载器 %d 次，want 0、1", len(active), adapter.removes.Load())
	}
}

// 移除过的失败任务，同一版本再次下发会接着用原来那条：必须重新出现在列表里。
func TestRedownloadShowsDismissedTaskAgain(t *testing.T) {
	svc, _, st, req := newSlowService(t)
	task, _ := submitted(t, svc, req, downloader.StatusFailed, 1)
	if err := svc.Dismiss(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}
	again, err := svc.Create(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if ids := visibleIDs(t, st); len(ids) != 1 || ids[0] != again.ID {
		t.Fatalf("列表 = %v，want [%d]", ids, again.ID)
	}
}

// 删除作品会对每个任务调用「删任务、不删文件」：种子要从下载器里去掉，不能像移出列表那样留着。
func TestRemoveStillDropsTorrentWhenFilesExist(t *testing.T) {
	svc, adapter, st, req := newSlowService(t)
	task, _ := submitted(t, svc, req, downloader.StatusCompleted, 1)
	if err := svc.Remove(context.Background(), task.ID, false); err != nil {
		t.Fatal(err)
	}
	if all, _ := st.ListTasks(""); len(all) != 0 || adapter.removes.Load() != 1 {
		t.Fatalf("任务还剩 %d 条、通知下载器 %d 次，want 0、1", len(all), adapter.removes.Load())
	}
}

// 移出媒体库：没下完的停掉并清理，下好的视频默认留在盘上、记录也在；说了要删才删。
func TestRemoveWork(t *testing.T) {
	ctx := context.Background()
	svc, _, st, task := newDone(t, "[某组] 某番 - 01.mkv")
	if err := svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	video := filepath.Join(task.SavePath, "[某组] 某番 - 01.mkv")
	if err := svc.RemoveWork(ctx, task.WorkID, false); err != nil {
		t.Fatal(err)
	}
	left, _ := st.ListTasks("")
	files, _ := st.ListFilesByWork(task.WorkID)
	if w, _ := st.GetWork(task.WorkID); !w.Removed || len(left) != 0 || len(files) != 1 {
		t.Fatalf("移出 = %v，任务 %d，文件 %d", w.Removed, len(left), len(files))
	}
	if _, err := os.Stat(video); err != nil {
		t.Fatalf("视频应当还在：%v", err)
	}

	plug := unplug(t, st)
	_ = st.RestoreWork(task.WorkID)
	if err := svc.RemoveWork(ctx, task.WorkID, true); !errors.Is(err, library.ErrOffline) {
		t.Fatalf("盘不在时：%v", err)
	}
	if w, _ := st.GetWork(task.WorkID); w.Removed {
		t.Fatal("视频没删成，作品不该先移出去")
	}
	plug()
	if err := svc.RemoveWork(ctx, task.WorkID, true); err != nil {
		t.Fatal(err)
	}
	if files, _ = st.ListFilesByWork(task.WorkID); len(files) != 0 {
		t.Fatalf("还剩 %d 个文件", len(files))
	}
	if _, err := os.Stat(video); !os.IsNotExist(err) {
		t.Fatalf("视频还在原处：%v", err)
	}
	if trash, _ := st.ListTrash(); len(trash) != 1 {
		t.Fatalf("回收站里有 %d 个，应为 1", len(trash))
	}
}

func TestRemoveWorkStopsDownloads(t *testing.T) {
	svc, adapter, st, req := newSlowService(t)
	task, _ := submitted(t, svc, req, downloader.StatusDownloading, 0)
	if err := svc.RemoveWork(context.Background(), task.WorkID, false); err != nil {
		t.Fatal(err)
	}
	if all, _ := st.ListTasks(""); len(all) != 0 || adapter.removes.Load() != 1 {
		t.Fatalf("任务还剩 %d 条、通知下载器 %d 次，want 0、1", len(all), adapter.removes.Load())
	}
}
