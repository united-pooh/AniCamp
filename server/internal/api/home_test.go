package api

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/store"
)

// 首页一次给齐：每部番各集的状态、全部在看的番（追平的也在）、点播放会放哪一集。
func TestHomeListsWhatToWatchNext(t *testing.T) {
	e := newEnv(t)
	u, _, err := e.st.UserByName("u")
	if err != nil {
		t.Fatal(err)
	}
	add := func(bgm int64, title string) (int64, []int64) {
		id, err := e.st.UpsertWork(&store.Work{BgmSubjectID: bgm, TitleCN: title, Status: "RELEASING"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.st.SetCollectionStatus(u.ID, id, store.ColDoing); err != nil {
			t.Fatal(err)
		}
		var eps []int64
		for i := 1; i <= 2; i++ {
			ep, err := e.st.UpsertEpisode(&store.Episode{WorkID: id, BgmEpID: bgm*10 + int64(i), Type: store.EpMain, Sort: float64(i), EpNo: float64(i), Title: fmt.Sprintf("标题 %d", i), AirDate: "2020-01-01"})
			if err != nil {
				t.Fatal(err)
			}
			eps = append(eps, ep)
		}
		return id, eps
	}
	watching, eps := add(1, "看到一半")
	caughtUp, done := add(2, "追平了")
	rel, _, _ := e.st.UpsertRelease(&store.Release{EpisodeID: eps[1], Subgroup: "甲", Infohash: "h"})
	file, err := e.st.InsertFile(&store.File{WorkID: watching, EpisodeID: eps[1], ReleaseID: rel, Role: store.RoleMain, RelPath: "e.mkv"})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []store.Progress{
		{WorkID: watching, EpisodeID: eps[0], DurationSec: 1400, PositionSec: 1400, Finished: true},
		{WorkID: watching, EpisodeID: eps[1], FileID: file, DurationSec: 1400, PositionSec: 600},
		{WorkID: caughtUp, EpisodeID: done[0], DurationSec: 1400, PositionSec: 1400, Finished: true},
		{WorkID: caughtUp, EpisodeID: done[1], DurationSec: 1400, PositionSec: 1400, Finished: true},
	} {
		p.UserID = u.ID
		if err := e.st.UpsertProgress(&p); err != nil {
			t.Fatal(err)
		}
	}

	resp, raw := e.do(t, "GET", "/api/v1/home", nil, "")
	if resp.StatusCode != 200 {
		t.Fatalf("首页 = %d %s", resp.StatusCode, raw)
	}
	var home struct {
		Doing []struct {
			ID     int64
			Lights store.Lights
		}
		Board struct {
			Continue []struct {
				WorkID  int64
				Episode *struct {
					ID       int64
					EpNo     float64
					Title    string
					CoverURL string
				}
			}
		}
	}
	if err := json.Unmarshal(raw, &home); err != nil {
		t.Fatal(err)
	}
	cells := map[int64]string{}
	for _, w := range home.Doing {
		cells[w.ID] = w.Lights.Cells
	}
	if len(home.Doing) != 2 || cells[watching] != "sp" || cells[caughtUp] != "ss" {
		t.Errorf("在看 = %v", cells)
	}
	if len(home.Board.Continue) != 1 || home.Board.Continue[0].Episode == nil {
		t.Fatalf("继续观看 = %+v", home.Board.Continue)
	}
	next := home.Board.Continue[0].Episode
	want := fmt.Sprintf("/api/v1/episodes/%d/cover?file=%d&t=600.000", eps[1], file)
	if next.ID != eps[1] || next.EpNo != 2 || next.Title != "标题 2" || next.CoverURL != want {
		t.Errorf("下一集 = %+v，封面应为 %s", next, want)
	}
}
