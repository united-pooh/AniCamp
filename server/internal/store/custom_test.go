package store

import (
	"path/filepath"
	"testing"
)

func openTemp(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// 自定义的剧照 / 海报 / 背景图是用户的数据：之后同步元数据不能把标记冲掉。
func TestCustomImageMarksSurviveSync(t *testing.T) {
	st := openTemp(t)
	wid, _ := st.UpsertWork(&Work{BgmSubjectID: 1, TitleCN: "作品", CoverURL: "https://x/a.jpg"})
	eid, _ := st.UpsertEpisode(&Episode{WorkID: wid, BgmEpID: 1, Type: EpMain, Sort: 1, EpNo: 1, Title: "一"})

	if err := st.SetEpisodeStillCustom(eid, 111); err != nil {
		t.Fatal(err)
	}
	if err := st.SetWorkImageCustom(wid, "poster", 222); err != nil {
		t.Fatal(err)
	}
	if err := st.SetWorkImageCustom(wid, "banner", 333); err != nil {
		t.Fatal(err)
	}
	if err := st.SetWorkImageCustom(wid, "bogus", 1); err == nil {
		t.Error("未知的图片种类应当报错")
	}

	// 模拟一次元数据同步
	_, _ = st.UpsertEpisode(&Episode{WorkID: wid, BgmEpID: 1, Type: EpMain, Sort: 1, EpNo: 1, Title: "新标题", StillURL: "https://t/s.jpg"})
	_, _ = st.UpsertWork(&Work{BgmSubjectID: 1, TitleCN: "作品", CoverURL: "https://x/b.jpg"})

	e, _ := st.GetEpisode(eid)
	if e.StillCustom != 111 || e.Title != "新标题" {
		t.Fatalf("剧集 = %+v", e)
	}
	w, _ := st.GetWork(wid)
	if w.CoverCustom != 222 || w.BannerCustom != 333 || w.CoverURL != "https://x/b.jpg" {
		t.Fatalf("作品 = custom %d/%d cover %q", w.CoverCustom, w.BannerCustom, w.CoverURL)
	}

	_ = st.SetEpisodeStillCustom(eid, 0)
	_ = st.SetWorkImageCustom(wid, "poster", 0)
	if e, _ = st.GetEpisode(eid); e.StillCustom != 0 {
		t.Error("清除后应为 0")
	}
	if w, _ = st.GetWork(wid); w.CoverCustom != 0 || w.BannerCustom != 333 {
		t.Errorf("只清海报，背景图不动：%d/%d", w.CoverCustom, w.BannerCustom)
	}
}

// 「补齐缺少的元数据」：已有的内容一个字都不动，空的才填。
func TestFillEpisodeOnlyFillsEmpty(t *testing.T) {
	st := openTemp(t)
	wid, _ := st.UpsertWork(&Work{BgmSubjectID: 1, TitleCN: "作品"})
	eid, _ := st.UpsertEpisode(&Episode{WorkID: wid, BgmEpID: 7, Type: EpMain, Sort: 1, EpNo: 1, Title: "我改过的标题", AirDate: "2026-01-01"})

	id, err := st.FillEpisode(&Episode{WorkID: wid, BgmEpID: 7, Type: EpMain, Sort: 1, EpNo: 1,
		Title: "bgm 的标题", TitleOrig: "原題", Summary: "简介", DurationSec: 1440, AirDate: "2026-02-02"})
	if err != nil || id != eid {
		t.Fatalf("id = %d err = %v", id, err)
	}
	e, _ := st.GetEpisode(eid)
	if e.Title != "我改过的标题" || e.AirDate != "2026-01-01" {
		t.Errorf("已有内容被覆盖：%+v", e)
	}
	if e.TitleOrig != "原題" || e.Summary != "简介" || e.DurationSec != 1440 {
		t.Errorf("空字段没补上：%+v", e)
	}

	// 库里还没有的集：新增
	nid, err := st.FillEpisode(&Episode{WorkID: wid, BgmEpID: 8, Type: EpMain, Sort: 2, EpNo: 2, Title: "第二集"})
	if err != nil || nid == eid {
		t.Fatalf("应新增一集：%d %v", nid, err)
	}
}

func TestFillWorkOnlyFillsEmpty(t *testing.T) {
	st := openTemp(t)
	wid, _ := st.UpsertWork(&Work{BgmSubjectID: 1, TitleCN: "作品", CoverURL: "https://x/mine.jpg", Summary: ""})
	err := st.FillWork(wid, &Work{TitleOrig: "原題", CoverURL: "https://x/bgm.jpg", Summary: "简介", Studio: "工作室", Year: 2026, TmdbID: "tv/1"})
	if err != nil {
		t.Fatal(err)
	}
	w, _ := st.GetWork(wid)
	if w.CoverURL != "https://x/mine.jpg" {
		t.Errorf("已有封面被覆盖：%q", w.CoverURL)
	}
	if w.TitleOrig != "原題" || w.Summary != "简介" || w.Studio != "工作室" || w.Year != 2026 || w.TmdbID != "tv/1" {
		t.Errorf("空字段没补上：%+v", w)
	}
}

// 分两季放的番，bgm 是两部、AniList 只有一部：后一部也要能入库，再同步一次也不出错。
func TestSharedAnilistID(t *testing.T) {
	st := openTemp(t)
	first, err := st.UpsertWork(&Work{BgmSubjectID: 1, AnilistID: 9, TitleCN: "上半"})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		second, err := st.UpsertWork(&Work{BgmSubjectID: 2, AnilistID: 9, TitleCN: "下半"})
		if err != nil || second == first {
			t.Fatalf("下半 = %d（上半 %d）%v", second, first, err)
		}
	}
	if w, _ := st.GetWork(first); w.AnilistID != 9 {
		t.Fatalf("编号该留给先来的：%d", w.AnilistID)
	}
}
