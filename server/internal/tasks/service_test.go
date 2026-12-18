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

// 字幕组按跨季绝对集数命名（第三季第 1 集写成 [49]）时，单集任务要绑到用户下发的那一集，不能新建「第 49 话」。
func TestResolveEpisodeSingleTaskUsesTaskEpisode(t *testing.T) {
	st := newStore(t)
	workID, _ := st.UpsertWork(&store.Work{BgmSubjectID: 9, TitleCN: "药屋少女的呢喃 第三季"})
	ep1, _ := st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: 1, Type: store.EpMain, Sort: 49, EpNo: 1, Title: "蝗虫", AirDate: "2026-10-02"})
	eps, _ := st.ListEpisodes(workID)
	svc := New(st, nil, nil)
	work, _ := st.GetWork(workID)
	c := archive.Classify("[绿茶字幕组] 药屋少女的呢喃 第三季 [49][WebRip][1080p][简繁日内封].mkv")
	got, err := svc.resolveEpisode(work, eps, &store.Task{EpisodeID: ep1}, c, c.EpisodeNo)
	if err != nil {
		t.Fatal(err)
	}
	if got != ep1 {
		t.Fatalf("bound to %d, want task episode %d", got, ep1)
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
	svc := New(st, nil, nil)
	work, _ := st.GetWork(workID)
	c := archive.Classify("[Group] Some Anime - 14 [1080p].mkv")
	got, err := svc.resolveEpisode(work, eps, &store.Task{IsCollection: true}, c, c.EpisodeNo)
	if err != nil {
		t.Fatal(err)
	}
	if got != ep2 {
		t.Fatalf("bound to %d, want %d (sort 14)", got, ep2)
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
	svc := New(st, reg, func() (string, error) { return root, nil })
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
