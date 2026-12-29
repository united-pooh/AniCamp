package store

import (
	"slices"
	"testing"
	"time"
)

func ids(works []Work) (out []int64) {
	for _, w := range works {
		out = append(out, w.ID)
	}
	return out
}

// 移出媒体库只是不再出现：进度、收藏、视频记录都还在，加回来就和以前一样。
func TestRemoveWorkKeepsEverything(t *testing.T) {
	st := openTemp(t)
	u, _ := st.CreateUser("u", "secret1", true)
	keep, _ := st.UpsertWork(&Work{BgmSubjectID: 1, TitleCN: "留着的", Status: "RELEASING"})
	gone, _ := st.UpsertWork(&Work{BgmSubjectID: 2, TitleCN: "移出的", Status: "RELEASING", MikanID: 22})
	series, _ := st.CreateSeries("系列")
	for _, id := range []int64{keep, gone} {
		_ = st.AssignSeries(id, series, 1)
	}
	ep, _ := st.UpsertEpisode(&Episode{WorkID: gone, BgmEpID: 21, Type: EpMain, Sort: 1, EpNo: 1})
	_, _ = st.InsertFile(&File{WorkID: gone, EpisodeID: ep, Role: RoleMain, Path: "a.mkv"})
	_ = st.UpsertProgress(&Progress{UserID: u.ID, WorkID: gone, EpisodeID: ep, PositionSec: 100, DurationSec: 1400})
	_ = st.SetCollectionStatus(u.ID, gone, ColDoing)

	seen := func() map[string]bool {
		t.Helper()
		all, _ := st.ListWorks(WorkFilter{})
		airing, _ := st.ListWorks(WorkFilter{Airing: true})
		doing, _ := st.ListWorks(WorkFilter{UserID: u.ID, Collection: ColDoing})
		inSeries, _ := st.WorksInSeries(series)
		watching, _ := st.ContinueWatching(u.ID, 0)
		_, gaps, err := st.ListGaps(GapWorkSummary, 0, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		n, _ := st.CountWorks()
		polled, _ := st.DoingWorkIDs()
		unsure, _ := st.PendingSourceWorks()
		return map[string]bool{
			"媒体库": slices.Contains(ids(all), gone), "放送表": slices.Contains(ids(airing), gone),
			"在看": slices.Contains(ids(doing), gone), "系列": slices.Contains(ids(inSeries), gone),
			"继续看": len(watching) == 1, "缺简介": gaps == 2, "计数": n == 2,
			"更新检测": slices.Contains(polled, gone), "待确认下载源": slices.Contains(ids(unsure), gone),
		}
	}
	check := func(when string, want bool) {
		t.Helper()
		for where, got := range seen() {
			if got != want {
				t.Errorf("%s：%s里出现 = %v，应为 %v", when, where, got, want)
			}
		}
	}
	check("移出前", true)
	if err := st.RemoveWork(gone); err != nil {
		t.Fatal(err)
	}
	check("移出后", false)

	// 同步又取到它：资料照样更新，但不会自己回来
	if id, err := st.UpsertWork(&Work{BgmSubjectID: 2, TitleCN: "移出的", Status: "RELEASING"}); err != nil || id != gone {
		t.Fatalf("%d %v", id, err)
	}
	check("同步以后", false)
	if w, err := st.WorkByBgm(2); err != nil || !w.Removed {
		t.Fatalf("按编号应当找得到、并且标着已移出：%+v %v", w, err)
	}

	if err := st.RestoreWork(gone); err != nil {
		t.Fatal(err)
	}
	check("加回来", true)
	if p, _ := st.ProgressForWork(u.ID, gone); len(p) != 1 || p[0].PositionSec != 100 {
		t.Fatalf("进度没了：%+v", p)
	}
	if lights, _ := st.Lights(u.ID, []Work{{ID: gone}}, time.Now()); lights[gone].PlayFile == 0 {
		t.Fatal("视频放不了")
	}
}

// 合并掉的番再被同步或导入时，认得它已经并到哪部，不再变出一部空的。
func TestMergedWorkDoesNotComeBack(t *testing.T) {
	st := openTemp(t)
	a, _ := st.UpsertWork(&Work{BgmSubjectID: 1, TitleCN: "甲"})
	b, _ := st.UpsertWork(&Work{BgmSubjectID: 2, TitleCN: "乙"})
	c, _ := st.UpsertWork(&Work{BgmSubjectID: 3, TitleCN: "丙"})
	if err := st.MergeWorks(a, b); err != nil {
		t.Fatal(err)
	}
	if err := st.MergeWorks(b, c); err != nil { // 再并一次，甲也跟着走
		t.Fatal(err)
	}
	for _, bgm := range []int64{1, 2, 3} {
		if w, err := st.WorkByBgm(bgm); err != nil || w.ID != c {
			t.Errorf("bgm %d 应当找到丙：%+v %v", bgm, w, err)
		}
		id, err := st.UpsertWork(&Work{BgmSubjectID: bgm, TitleCN: "同步来的"})
		if err != nil || id != c {
			t.Errorf("bgm %d 写到了 %d %v", bgm, id, err)
		}
		if bgm < 3 {
			if w, _ := st.GetWork(c); w.TitleCN != "丙" {
				t.Fatalf("合并掉的番的资料盖住了丙：%s", w.TitleCN)
			}
		}
	}
	merged, err := st.MergedInto(c)
	if err != nil || len(merged) != 2 || merged[0].Title != "甲" || merged[1].Title != "乙" {
		t.Fatalf("并进来的 = %+v %v", merged, err)
	}

	if err := st.Unmerge(c, 1); err != nil { // 并错了：放开以后能重新加
		t.Fatal(err)
	}
	if _, err := st.WorkByBgm(1); err != ErrNotFound {
		t.Fatalf("放开以后应当找不到：%v", err)
	}
	if err := st.Unmerge(c, 99); err != ErrNotFound {
		t.Fatalf("没并过的：%v", err)
	}
}

// 媒体库默认只列自己的番；同步放送表、补系列带进来的不算。
func TestListOnlyMine(t *testing.T) {
	st := openTemp(t)
	me, _ := st.CreateUser("me", "secret1", true)
	other, _ := st.CreateUser("other", "secret1", false)
	want := []int64{}
	add := func(name string, mine bool, how func(work, ep int64)) {
		t.Helper()
		bgm := int64(len(name))*1000 + int64(len(want))
		w, err := st.UpsertWork(&Work{BgmSubjectID: bgm, TitleCN: name})
		if err != nil {
			t.Fatal(err)
		}
		ep, _ := st.UpsertEpisode(&Episode{WorkID: w, BgmEpID: bgm, Type: EpMain, Sort: 1, EpNo: 1})
		how(w, ep)
		if mine {
			want = append(want, w)
		}
	}
	add("只是在放送", false, func(int64, int64) {})
	add("标过想看的", true, func(w, _ int64) { _ = st.SetCollectionStatus(me.ID, w, ColWish) })
	add("加了最爱", true, func(w, _ int64) { _ = st.SetFavorite(me.ID, w, true) })
	add("状态清掉了", false, func(w, _ int64) {
		_ = st.SetCollectionStatus(me.ID, w, ColWish)
		_ = st.SetCollectionStatus(me.ID, w, "")
	})
	add("自己加的，还没标", true, func(w, _ int64) { _ = st.AddWork(w) })
	add("有视频", true, func(w, ep int64) { _, _ = st.InsertFile(&File{WorkID: w, EpisodeID: ep, Path: "a.mkv"}) })
	add("看过，视频删了的", true, func(w, ep int64) {
		_ = st.UpsertProgress(&Progress{UserID: me.ID, WorkID: w, EpisodeID: ep, PositionSec: 1, DurationSec: 2})
	})
	add("正在下载的那一部", true, func(w, ep int64) {
		rel, _, _ := st.UpsertRelease(&Release{EpisodeID: ep, Infohash: "h"})
		_, _ = st.InsertTask(&Task{WorkID: w, EpisodeID: ep, ReleaseID: rel, Downloader: "fake", Status: TaskDownloading})
	})
	add("别人标的，跟我没有关系", false, func(w, _ int64) { _ = st.SetCollectionStatus(other.ID, w, ColWish) })

	works, err := st.ListWorks(WorkFilter{UserID: me.ID, Mine: true})
	if err != nil {
		t.Fatal(err)
	}
	got := ids(works)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("自己的 = %v，应为 %v", got, want)
	}
}
