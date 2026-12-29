package api

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/store"
)

// 「查过，没有片头片尾」只是内部标记，不能当成一段区间给页面。
func TestEpisodeHidesEmptySkipMarks(t *testing.T) {
	e := newEnv(t)
	work, err := e.st.UpsertWork(&store.Work{BgmSubjectID: 1, TitleCN: "番"})
	if err != nil {
		t.Fatal(err)
	}
	ep, err := e.st.UpsertEpisode(&store.Episode{WorkID: work, BgmEpID: 1, Type: store.EpMain, Sort: 1, EpNo: 1})
	if err != nil {
		t.Fatal(err)
	}
	file, err := e.st.InsertFile(&store.File{WorkID: work, EpisodeID: ep, Role: store.RoleMain, RelPath: "e.mkv"})
	if err != nil {
		t.Fatal(err)
	}
	for _, sg := range []store.SkipSegment{
		{FileID: file, Kind: "op", Source: store.SkipNone},
		{FileID: file, Kind: "ed", StartSec: 1300, EndSec: 1390, Source: store.SkipManual},
	} {
		if err := e.st.UpsertSkip(sg); err != nil {
			t.Fatal(err)
		}
	}
	resp, raw := e.do(t, "GET", fmt.Sprintf("/api/v1/episodes/%d", ep), nil, "")
	if resp.StatusCode != 200 {
		t.Fatalf("剧集 = %d %s", resp.StatusCode, raw)
	}
	var got struct {
		Files []struct {
			Skips []store.SkipSegment `json:"skips"`
		} `json:"files"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Files) != 1 || len(got.Files[0].Skips) != 1 || got.Files[0].Skips[0].Kind != "ed" {
		t.Errorf("片头片尾 = %+v，应只有手动标的片尾", got.Files)
	}
}
