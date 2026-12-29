package tracker

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/store"
)

func TestComputeBoardGroups(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, err := st.CreateUser("u", "secret1", true)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	jst := time.FixedZone("JST", 9*3600)
	day := func(d int) string { return now.In(jst).AddDate(0, 0, d).Format("2006-01-02") }

	workID, err := st.UpsertWork(&store.Work{BgmSubjectID: 1, TitleCN: "测试番", Status: "RELEASING", Weekday: 4})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSubgroupPref(workID, "喵萌"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetCollectionStatus(u.ID, workID, store.ColDoing); err != nil {
		t.Fatal(err)
	}
	// E1 看完 / E2 看到一半 / E3 已下载未看 / E4 偏好组已发布 / E5 只有别的组发布 / E6 还没播
	ep := map[int]int64{}
	for i := 1; i <= 6; i++ {
		air := day(-7 * (6 - i))
		if i == 6 {
			air = day(3)
		}
		id, err := st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: int64(100 + i), Type: store.EpMain, Sort: float64(i), EpNo: float64(i), AirDate: air})
		if err != nil {
			t.Fatal(err)
		}
		ep[i] = id
	}
	// E5 用精确放送时刻：一小时前播出
	if err := st.SetEpisodeAirAt(ep[5], now.Add(-time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	rel := func(i int, group string) int64 {
		id, _, err := st.UpsertRelease(&store.Release{EpisodeID: ep[i], Subgroup: group, Resolution: "1080p", Infohash: group + string(rune('a'+i))})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	taskFile := func(i int, relID int64) int64 {
		tid, err := st.InsertTask(&store.Task{WorkID: workID, EpisodeID: ep[i], ReleaseID: relID, Downloader: "fake", Status: store.TaskCompleted})
		if err != nil {
			t.Fatal(err)
		}
		fid, err := st.InsertFile(&store.File{WorkID: workID, EpisodeID: ep[i], ReleaseID: relID, Role: store.RoleMain, RelPath: "e.mkv", TaskID: tid})
		if err != nil {
			t.Fatal(err)
		}
		return fid
	}
	for i := 1; i <= 3; i++ {
		taskFile(i, rel(i, "喵萌"))
	}
	rel(4, "喵萌")
	rel(4, "桜都")
	rel(5, "桜都")
	rel(5, "ANi")
	if err := st.UpsertProgress(&store.Progress{UserID: u.ID, WorkID: workID, EpisodeID: ep[1], PositionSec: 1400, DurationSec: 1420, Finished: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertProgress(&store.Progress{UserID: u.ID, WorkID: workID, EpisodeID: ep[2], PositionSec: 600, DurationSec: 1420}); err != nil {
		t.Fatal(err)
	}

	b, err := Compute(st, u.ID, now, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	check := func(name string, cards []Card, wantEps ...int) {
		t.Helper()
		if len(wantEps) == 0 {
			if len(cards) != 0 {
				t.Errorf("%s: want empty, got %+v", name, cards)
			}
			return
		}
		if len(cards) != 1 || cards[0].Count != len(wantEps) {
			t.Fatalf("%s: got %+v", name, cards)
		}
		for k, i := range wantEps {
			if cards[0].EpisodeIDs[k] != ep[i] {
				t.Errorf("%s: episode %d missing (%v)", name, i, cards[0].EpisodeIDs)
			}
		}
		if !cards[0].IsNew {
			t.Errorf("%s: first view should be new", name)
		}
	}
	if len(b.Doing) != 1 || b.Doing[0].ID != workID {
		t.Errorf("在看 = %+v", b.Doing)
	}
	check("继续观看", b.Continue, 2)
	check("待看", b.Ready, 3)
	check("有更新", b.Updates, 4)
	check("等字幕", b.Waiting, 5)
	if b.Waiting[0].OtherGroups != 2 {
		t.Errorf("等字幕 otherGroups = %d, want 2", b.Waiting[0].OtherGroups)
	}

	// 看过首页之后再算：没有变化的组不再是「新」
	b2, err := Compute(st, u.ID, now.Add(time.Minute), now.Add(30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if b2.Updates[0].IsNew || b2.Waiting[0].IsNew {
		t.Errorf("seen cards should not be new: %+v %+v", b2.Updates[0], b2.Waiting[0])
	}

	// 偏好组发布了 E5 → 从等字幕移到有更新，并且是「新」
	rel(5, "喵萌")
	b3, err := Compute(st, u.ID, now.Add(2*time.Minute), now.Add(30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(b3.Waiting) != 0 || len(b3.Updates) != 1 || b3.Updates[0].Count != 2 || !b3.Updates[0].IsNew {
		t.Errorf("after release: updates=%+v waiting=%+v", b3.Updates, b3.Waiting)
	}

	// 搁置的番不进任何一组
	if err := st.SetCollectionStatus(u.ID, workID, store.ColOnHold); err != nil {
		t.Fatal(err)
	}
	b4, err := Compute(st, u.ID, now.Add(3*time.Minute), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(b4.Continue)+len(b4.Ready)+len(b4.Updates)+len(b4.Waiting) != 0 {
		t.Errorf("on_hold work should be hidden: %+v", b4)
	}
}

// 「待看」从看过的最后一集往后接；后面没有能看的，才回到前面跳过的那集。
func TestReadyContinuesAfterTheLastSeenEpisode(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, err := st.CreateUser("u", "secret1", true)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name string
		seen int // 看过的那一集，其余都下好了没看
		want float64
	}{{"跳过了第一集", 2, 3}, {"最后一集看过了", 4, 1}, {"都没看", 0, 1}} {
		workID, err := st.UpsertWork(&store.Work{BgmSubjectID: int64(10 + c.seen), TitleCN: c.name, Status: "FINISHED"})
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SetCollectionStatus(u.ID, workID, store.ColDoing); err != nil {
			t.Fatal(err)
		}
		files := map[float64]int64{}
		for i := 1; i <= 4; i++ {
			ep, err := st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: workID*100 + int64(i), Type: store.EpMain, Sort: float64(i), EpNo: float64(i), AirDate: "2026-12-01"})
			if err != nil {
				t.Fatal(err)
			}
			if i == c.seen {
				if err := st.UpsertProgress(&store.Progress{UserID: u.ID, WorkID: workID, EpisodeID: ep, Finished: true}); err != nil {
					t.Fatal(err)
				}
				continue
			}
			if files[float64(i)], err = st.InsertFile(&store.File{WorkID: workID, EpisodeID: ep, Role: store.RoleMain, RelPath: "e.mkv"}); err != nil {
				t.Fatal(err)
			}
		}
		b, err := Compute(st, u.ID, now, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		var got Card
		for _, card := range b.Ready {
			if card.WorkID == workID {
				got = card
			}
		}
		if got.FirstEpNo != c.want || got.PlayFileID != files[c.want] {
			t.Errorf("%s：从第 %v 集（文件 %d）开始，应为第 %v 集（文件 %d）", c.name, got.FirstEpNo, got.PlayFileID, c.want, files[c.want])
		}
	}
}
