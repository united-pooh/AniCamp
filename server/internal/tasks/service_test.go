package tasks

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/archive"
	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/store"
)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func setRoot(t *testing.T, st *store.Store, root string) {
	t.Helper()
	if err := st.SetSetting("archiveRoot", root); err != nil {
		t.Fatal(err)
	}
}

// 字幕组按跨季绝对集数命名（第三季第 1 集写成 [49]）时，单集任务要绑到用户下发的那一集，不能新建「第 49 话」。
func TestResolveEpisodeSingleTaskUsesTaskEpisode(t *testing.T) {
	st := newStore(t)
	workID, _ := st.UpsertWork(&store.Work{BgmSubjectID: 9, TitleCN: "药屋少女的呢喃 第三季"})
	ep1, _ := st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: 1, Type: store.EpMain, Sort: 49, EpNo: 1, Title: "蝗虫", AirDate: "2026-10-02"})
	eps, _ := st.ListEpisodes(workID)
	svc := New(st, nil)
	work, _ := st.GetWork(workID)
	c := archive.Classify("[绿茶字幕组] 药屋少女的呢喃 第三季 [49][WebRip][1080p][简繁日内封].mkv")
	got, err := svc.resolveEpisode(context.Background(), work, eps, &store.Task{EpisodeID: ep1}, c)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != ep1 {
		t.Fatalf("bound to %d, want task episode %d", got.ID, ep1)
	}
	after, _ := st.ListEpisodes(workID)
	if len(after) != 1 {
		t.Fatalf("created extra episodes: %+v", after)
	}
	if after[0].EpNo != 1 || after[0].Title != "蝗虫" || after[0].AirDate != "2026-10-02" {
		t.Fatalf("bgm episode was overwritten: %+v", after[0])
	}
}

// 登记兜底章节时不能覆盖 bgm 的章节（哪怕排序号撞上）。
func TestFallbackEpisodeNeverOverwritesBgm(t *testing.T) {
	st := newStore(t)
	workID, _ := st.UpsertWork(&store.Work{BgmSubjectID: 9, TitleCN: "某番"})
	_, _ = st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: 1, Type: store.EpMain, Sort: 13, EpNo: 1, Title: "第一话标题"})
	_, _ = st.UpsertEpisode(&store.Episode{WorkID: workID, Type: store.EpMain, Sort: 13, EpNo: 13, Title: "第 13 话"})
	eps, _ := st.ListEpisodes(workID)
	for _, e := range eps {
		if e.BgmEpID == 1 && (e.EpNo != 1 || e.Title != "第一话标题") {
			t.Fatalf("bgm episode overwritten: %+v", e)
		}
	}
}

// 合集里的绝对集数按 bgm 的排序号（sort）对上。
func TestResolveEpisodeCollectionMatchesAbsoluteSort(t *testing.T) {
	st := newStore(t)
	workID, _ := st.UpsertWork(&store.Work{BgmSubjectID: 9, TitleCN: "某番 第二季"})
	_, _ = st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: 1, Type: store.EpMain, Sort: 13, EpNo: 1})
	ep2, _ := st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: 2, Type: store.EpMain, Sort: 14, EpNo: 2})
	eps, _ := st.ListEpisodes(workID)
	svc := New(st, nil)
	work, _ := st.GetWork(workID)
	c := archive.Classify("[Group] Some Anime - 14 [1080p].mkv")
	got, err := svc.resolveEpisode(context.Background(), work, eps, &store.Task{IsCollection: true}, c)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != ep2 {
		t.Fatalf("bound to %d, want %d (sort 14)", got.ID, ep2)
	}
}

// 一个番一个目录：第二次下载沿用第一次的目录，即使中途改了显示名。
func TestCreateReusesWorkDirectory(t *testing.T) {
	st := newStore(t)
	root := t.TempDir()
	workID, _ := st.UpsertWork(&store.Work{BgmSubjectID: 9, TitleCN: "药屋少女的呢喃 第三季"})
	ep1, _ := st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: 1, Type: store.EpMain, Sort: 1, EpNo: 1})
	ep2, _ := st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: 2, Type: store.EpMain, Sort: 2, EpNo: 2})
	r1, _, _ := st.UpsertRelease(&store.Release{EpisodeID: ep1, Subgroup: "A", Magnet: "magnet:?xt=urn:btih:aaaa", Infohash: "aaaa"})
	r2, _, _ := st.UpsertRelease(&store.Release{EpisodeID: ep2, Subgroup: "A", Magnet: "magnet:?xt=urn:btih:bbbb", Infohash: "bbbb"})
	reg := downloader.NewRegistry(downloader.NewFake([]byte("x"), time.Hour))
	setRoot(t, st, root)
	svc := New(st, reg)
	t1, err := svc.Create(context.Background(), CreateRequest{WorkID: workID, EpisodeID: ep1, ReleaseID: r1, Downloader: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "药屋少女的呢喃 第三季"); t1.SavePath != want {
		t.Fatalf("first save path = %s, want %s", t1.SavePath, want)
	}
	title := "药屋"
	if err := st.UpdateWorkPrefs(workID, store.WorkPrefs{TitleOverride: &title}); err != nil {
		t.Fatal(err)
	}
	t2, err := svc.Create(context.Background(), CreateRequest{WorkID: workID, EpisodeID: ep2, ReleaseID: r2, Downloader: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	if t2.SavePath != t1.SavePath {
		t.Fatalf("second save path = %s, want %s", t2.SavePath, t1.SavePath)
	}
}

// 用整季合集下发：服务端自己认出是合集（不靠前端传 collection），合集范围内的集都算「下载中」，
// 「补下缺的集」和自动下载就不会再逐集重下。
func TestCreateFromSeasonPack(t *testing.T) {
	st := newStore(t)
	root := t.TempDir()
	workID, _ := st.UpsertWork(&store.Work{BgmSubjectID: 9, TitleCN: "相反的你和我"})
	ep1, _ := st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: 1, Type: store.EpMain, Sort: 1, EpNo: 1})
	ep2, _ := st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: 2, Type: store.EpMain, Sort: 2, EpNo: 2})
	ep3, _ := st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: 3, Type: store.EpMain, Sort: 3, EpNo: 3})
	pack, _, _ := st.UpsertRelease(&store.Release{EpisodeID: ep1, Subgroup: "SweetSub", Resolution: "1080p",
		Magnet: "magnet:?xt=urn:btih:cccc", Infohash: "cccc", Pack: true, EpFrom: 1, EpTo: 2})
	reg := downloader.NewRegistry(downloader.NewFake([]byte("x"), time.Hour))
	setRoot(t, st, root)
	svc := New(st, reg)
	task, err := svc.Create(context.Background(), CreateRequest{WorkID: workID, EpisodeID: ep1, ReleaseID: pack, Downloader: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	if !task.IsCollection {
		t.Fatalf("合集任务没标成合集：%+v", task)
	}
	active, err := st.ActiveTasksByEpisode(workID)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{ep1, ep2} {
		if active[id].ID != task.ID {
			t.Errorf("第 %d 集在合集范围内，应算下载中：%+v", id, active)
		}
	}
	if _, busy := active[ep3]; busy {
		t.Errorf("第 3 集不在合集范围内，不该算下载中")
	}

	// 起始集对不上（12 集的作品里出现「13-25」）时合集挂在第 1 集上，但第 1 集不该因此算下载中
	other, _, _ := st.UpsertRelease(&store.Release{EpisodeID: ep1, Subgroup: "7³ACG", Magnet: "magnet:?xt=urn:btih:dddd",
		Infohash: "dddd", Pack: true, EpFrom: 13, EpTo: 25})
	task.Status = store.TaskCompleted
	if err := st.UpdateTaskState(task); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(context.Background(), CreateRequest{WorkID: workID, EpisodeID: ep1, ReleaseID: other, Downloader: "fake"}); err != nil {
		t.Fatal(err)
	}
	active, _ = st.ActiveTasksByEpisode(workID)
	if len(active) != 0 {
		t.Errorf("13–25 话的合集不该让 1–3 话算下载中：%+v", active)
	}
}

type namedFake struct {
	*downloader.Fake
	name string
}

func (n namedFake) Name() string { return n.name }

// 请求没指定下载器时（应用里的下载按钮都不带），用设置里选中的下载器，而不是演示下载器。
func TestCreateUsesDefaultDownloader(t *testing.T) {
	st := newStore(t)
	root := t.TempDir()
	workID, _ := st.UpsertWork(&store.Work{BgmSubjectID: 9, TitleCN: "默认下载器"})
	ep, _ := st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: 1, Type: store.EpMain, Sort: 1, EpNo: 1})
	rel, _, _ := st.UpsertRelease(&store.Release{EpisodeID: ep, Subgroup: "A", Magnet: "magnet:?xt=urn:btih:dddd", Infohash: "dddd"})
	reg := downloader.NewRegistry(downloader.NewFake([]byte("x"), time.Hour))
	reg.Set(namedFake{downloader.NewFake([]byte("x"), time.Hour), "qbittorrent"})
	setRoot(t, st, root)
	svc := New(st, reg)
	svc.DefaultDownloader = func() string { return "qbittorrent" }
	tk, err := svc.Create(context.Background(), CreateRequest{WorkID: workID, EpisodeID: ep, ReleaseID: rel})
	if err != nil {
		t.Fatal(err)
	}
	if tk.Downloader != "qbittorrent" {
		t.Fatalf("downloader = %s，应为设置里选中的 qbittorrent", tk.Downloader)
	}
}
