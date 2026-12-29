package library

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/store"
)

type fixture struct {
	st   *store.Store
	root string
	work int64
	ep   int64
}

func setup(t *testing.T) *fixture {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := &fixture{st: st, root: filepath.Join(t.TempDir(), "番剧")}
	if err := os.MkdirAll(f.root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting("archiveRoot", f.root); err != nil {
		t.Fatal(err)
	}
	f.work, _ = st.UpsertWork(&store.Work{BgmSubjectID: 1, TitleCN: "甲"})
	f.ep, _ = st.UpsertEpisode(&store.Episode{WorkID: f.work, BgmEpID: 1, Type: store.EpMain, Sort: 1, EpNo: 1})
	return f
}

func (f *fixture) video(t *testing.T, path string, onDisk bool) int64 {
	t.Helper()
	if onDisk {
		full := filepath.Join(f.root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("视频"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	id, err := f.st.InsertFile(&store.File{WorkID: f.work, EpisodeID: f.ep, Role: store.RoleMain, Path: path})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *fixture) check(t *testing.T, online bool) {
	t.Helper()
	_, err := Check(f.st)
	if online && err != nil {
		t.Fatalf("目录在，却报 %v", err)
	}
	if !online && !errors.Is(err, ErrOffline) {
		t.Fatalf("目录不在，却得到 %v", err)
	}
}

// 盘没挂上时，挂载点常常还在，只是个空目录。
func TestUnmountedRootIsOffline(t *testing.T) {
	f := setup(t)
	f.check(t, true) // 第一次用：放标记
	aside := f.root + "-盘"
	if err := os.Rename(f.root, aside); err != nil {
		t.Fatal(err)
	}
	f.check(t, false)
	if err := os.MkdirAll(f.root, 0o755); err != nil {
		t.Fatal(err)
	}
	f.check(t, false)
	if entries, _ := os.ReadDir(f.root); len(entries) != 0 {
		t.Fatalf("盘没挂上时往挂载点里写了东西：%v", entries)
	}
	if err := os.Remove(f.root); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(aside, f.root); err != nil {
		t.Fatal(err)
	}
	f.check(t, true)
}

// 从旧版升级上来：还没有标记，要看到登记过的视频才认，不然可能正好没挂上。
func TestUpgradeAdoptsRootOnlyWithEvidence(t *testing.T) {
	f := setup(t)
	f.video(t, "甲/01.mkv", false)
	f.check(t, false)
	if _, err := os.Stat(filepath.Join(f.root, metaDir)); err == nil {
		t.Fatal("还没认定就写了标记")
	}
	f.video(t, "甲/02.mkv", true)
	f.check(t, true)
}

// 标记被删了，但登记过的视频还在：就是这个目录，把标记补回去。
func TestMarkerIsRestoredWhenVideosAreThere(t *testing.T) {
	f := setup(t)
	f.video(t, "甲/01.mkv", true)
	f.check(t, true)
	if err := os.RemoveAll(filepath.Join(f.root, metaDir)); err != nil {
		t.Fatal(err)
	}
	f.check(t, true)
	if err := os.RemoveAll(filepath.Join(f.root, "甲")); err != nil {
		t.Fatal(err)
	}
	f.check(t, true) // 标记补回来了，视频没了也认得
}

// 启动时几处同时第一次用，不能各写各的编号，不然以后都对不上。
func TestFirstUseFromSeveralPlaces(t *testing.T) {
	f := setup(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := Check(f.st); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	f.check(t, true)
}

func TestOtherLibrarysRootIsOffline(t *testing.T) {
	f, other := setup(t), setup(t)
	f.check(t, true)
	other.check(t, true)
	if err := f.st.SetSetting("archiveRoot", other.root); err != nil {
		t.Fatal(err)
	}
	f.check(t, false)
}

// 整个目录搬走以后只改一项设置，视频就都找得到；改回去也一样。
func TestMoveKeepsEveryPath(t *testing.T) {
	f := setup(t)
	id := f.video(t, "甲/01.mkv", true)
	rel, _, _ := f.st.UpsertRelease(&store.Release{EpisodeID: f.ep, Infohash: "a"})
	tid, _ := f.st.InsertTask(&store.Task{WorkID: f.work, EpisodeID: f.ep, ReleaseID: rel, Downloader: "fake",
		SavePath: filepath.Join(f.root, "甲"), Status: store.TaskFailed})
	f.check(t, true)
	from, to := f.root, filepath.Join(t.TempDir(), "新盘", "番剧")
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
	if missing, err := Move(f.st, to+"/"); err != nil || missing != 0 {
		t.Fatalf("换目录：少了 %d 个 %v", missing, err)
	}
	f.check(t, true)
	if _, full, err := f.st.LocateFile(id); err != nil || full != filepath.Join(to, "甲", "01.mkv") {
		t.Fatalf("视频 = %q %v", full, err)
	}
	if task, _ := f.st.GetTask(tid); task.SavePath != filepath.Join(to, "甲") {
		t.Fatalf("重试会下到旧目录 %q", task.SavePath)
	}

	missing, err := Move(f.st, from) // 还没搬回来
	if err != nil || missing != 1 {
		t.Fatalf("换到空目录：少了 %d 个 %v，want 1", missing, err)
	}
	if missing, err = Move(f.st, to); err != nil || missing != 0 {
		t.Fatalf("换回来：少了 %d 个 %v", missing, err)
	}
	f.check(t, true)
}

// 以前登记在目录外面的视频，换到包含它的目录后就归进来。
func TestMoveAdoptsFilesOutsideOldRoot(t *testing.T) {
	f := setup(t)
	outer := filepath.Dir(f.root)
	full := filepath.Join(outer, "外面", "01.mkv")
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("视频"), 0o644); err != nil {
		t.Fatal(err)
	}
	in := f.video(t, "甲/01.mkv", true)
	out, _ := f.st.InsertFile(&store.File{WorkID: f.work, EpisodeID: f.ep, Role: store.RoleMain, Path: full})
	if _, err := Move(f.st, outer); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.st.GetFile(out); got.Path != "外面/01.mkv" {
		t.Errorf("外面的视频 = %q", got.Path)
	}
	if got, _ := f.st.GetFile(in); got.Path != "甲/01.mkv" {
		t.Errorf("原来的视频 = %q", got.Path)
	}
}

// 下载器还在往旧目录里写，这时候换目录，下完的视频会找不到。
func TestMoveRefusedWhileDownloading(t *testing.T) {
	f := setup(t)
	rel, _, _ := f.st.UpsertRelease(&store.Release{EpisodeID: f.ep, Infohash: "a"})
	task := &store.Task{WorkID: f.work, EpisodeID: f.ep, ReleaseID: rel, Downloader: "fake", ExternalID: "x",
		SavePath: filepath.Join(f.root, "甲"), Status: store.TaskPaused}
	if _, err := f.st.InsertTask(task); err != nil {
		t.Fatal(err)
	}
	if _, err := Move(f.st, t.TempDir()); err == nil || !strings.Contains(err.Error(), "1 个") {
		t.Fatalf("err = %v", err)
	}
	if root, _ := f.st.ArchiveRoot(); root != f.root {
		t.Fatalf("没换成，设置却变成了 %q", root)
	}
}

// 盘上的视频被用户清空过：自己认不出来，用户确认一次就接着用；下载没完成也能确认。
func TestMoveToSameRootConfirmsIt(t *testing.T) {
	f := setup(t)
	f.video(t, "甲/01.mkv", false)
	rel, _, _ := f.st.UpsertRelease(&store.Release{EpisodeID: f.ep, Infohash: "a"})
	if _, err := f.st.InsertTask(&store.Task{WorkID: f.work, EpisodeID: f.ep, ReleaseID: rel, Downloader: "fake", ExternalID: "x", Status: store.TaskDownloading}); err != nil {
		t.Fatal(err)
	}
	f.check(t, false)
	if missing, err := Move(f.st, f.root); err != nil || missing != 1 {
		t.Fatalf("确认目录：少了 %d 个 %v", missing, err)
	}
	f.check(t, true)
}

func TestMoveNeedsWritableDir(t *testing.T) {
	f := setup(t)
	file := filepath.Join(t.TempDir(), "这是文件")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "  ", file, filepath.Join(file, "里面")} {
		if _, err := Move(f.st, bad); err == nil {
			t.Errorf("%q 不能用，却换成了", bad)
		}
	}
	if root, _ := f.st.ArchiveRoot(); root != f.root {
		t.Fatalf("设置变成了 %q", root)
	}
}

func TestArchiveDirMustBeWritable(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "archive")
	if err := EnsureWritable(dir); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("试写的文件没删掉：%v", left)
	}
	if os.Getuid() == 0 {
		t.Skip("root 不受权限限制")
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := EnsureWritable(dir); err == nil {
		t.Fatal("没有写入权限时应该报错")
	}
}
