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
	file, err := e.st.InsertFile(&store.File{WorkID: work, EpisodeID: ep, Role: store.RoleMain, Path: "e.mkv"})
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

// 特别篇、PV 的文件也要出现在剧集页上，字幕另列。
func TestEpisodeListsSpecialFiles(t *testing.T) {
	e := newEnv(t)
	work, err := e.st.UpsertWork(&store.Work{BgmSubjectID: 1, TitleCN: "番"})
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range []struct {
		typ  int
		role string
	}{{store.EpSP, store.RoleSP}, {store.EpPV, store.RoleExtra}} {
		ep, err := e.st.UpsertEpisode(&store.Episode{WorkID: work, BgmEpID: int64(i + 1), Type: c.typ, Sort: 1, EpNo: 1})
		if err != nil {
			t.Fatal(err)
		}
		for role, ext := range map[string]string{c.role: "mkv", store.RoleSub: "ass"} {
			if _, err := e.st.InsertFile(&store.File{WorkID: work, EpisodeID: ep, Role: role, Path: fmt.Sprintf("%d.%s", i, ext)}); err != nil {
				t.Fatal(err)
			}
		}
		_, raw := e.do(t, "GET", fmt.Sprintf("/api/v1/episodes/%d", ep), nil, "")
		var got struct {
			Files     []store.File `json:"files"`
			Subtitles []store.File `json:"subtitles"`
		}
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Files) != 1 || got.Files[0].Role != c.role || len(got.Subtitles) != 1 {
			t.Errorf("%s：视频 %+v，字幕 %+v", c.role, got.Files, got.Subtitles)
		}
	}
}
