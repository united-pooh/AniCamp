package catalog

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/meta/bgm"
	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/store"
)

func newRefreshSyncer(t *testing.T) (*Syncer, *store.Store, int64, []int64) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v0/subjects/500":
			_, _ = w.Write([]byte(`{"id":500,"name":"Original Name","name_cn":"bgm 中文名","summary":"bgm 的简介","date":"2026-01-11",
				"images":{"large":"https://lain.bgm.tv/new-cover.jpg"},"total_episodes":2,"platform":"TV"}`))
		case r.URL.Path == "/v0/episodes":
			_, _ = w.Write([]byte(`{"total":2,"limit":200,"offset":0,"data":[
				{"id":9001,"type":0,"ep":1,"sort":1,"name":"日文一","name_cn":"bgm 第一集","desc":"bgm 简介一","airdate":"2026-01-11","duration_seconds":1440},
				{"id":9002,"type":0,"ep":2,"sort":2,"name":"日文二","name_cn":"bgm 第二集","desc":"bgm 简介二","airdate":"2026-01-18","duration_seconds":1440}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c := bgm.New(netx.NewHub(), netx.NewStatusBoard(), func() string { return "" })
	c.BaseURL = srv.URL
	s := NewSyncer(st, c, &BangumiData{}, nil)

	wid, _ := st.UpsertWork(&store.Work{BgmSubjectID: 500, TitleCN: "旧标题", CoverURL: "https://lain.bgm.tv/old-cover.jpg", Summary: ""})
	e1, _ := st.UpsertEpisode(&store.Episode{WorkID: wid, BgmEpID: 9001, Type: store.EpMain, Sort: 1, EpNo: 1, Title: "我改过的第一集", AirDate: "2026-01-11"})
	e2, _ := st.UpsertEpisode(&store.Episode{WorkID: wid, BgmEpID: 9002, Type: store.EpMain, Sort: 2, EpNo: 2})
	return s, st, wid, []int64{e1, e2}
}

func TestRefreshMetadataMissingOnlyFills(t *testing.T) {
	s, st, wid, eps := newRefreshSyncer(t)
	w, _ := st.GetWork(wid)
	res, err := s.RefreshMetadata(t.Context(), w, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	w, _ = st.GetWork(wid)
	if w.CoverURL != "https://lain.bgm.tv/old-cover.jpg" || w.TitleAuto != "旧标题" {
		t.Errorf("补齐不该动已有的封面和标题：%q %q", w.CoverURL, w.TitleAuto)
	}
	if w.Summary != "bgm 的简介" || w.TitleOrig != "Original Name" {
		t.Errorf("空字段没补上：%+v", w)
	}
	e1, _ := st.GetEpisode(eps[0])
	e2, _ := st.GetEpisode(eps[1])
	if e1.Title != "我改过的第一集" || e1.Summary != "bgm 简介一" {
		t.Errorf("第 1 集：已有标题要保留、空简介要补：%+v", e1)
	}
	if e2.Title != "bgm 第二集" || e2.DurationSec != 1440 {
		t.Errorf("第 2 集：%+v", e2)
	}
	if res.Episodes != 2 {
		t.Errorf("处理集数 = %d", res.Episodes)
	}
}

func TestRefreshMetadataReplaceOverwrites(t *testing.T) {
	s, st, wid, eps := newRefreshSyncer(t)
	w, _ := st.GetWork(wid)
	if _, err := s.RefreshMetadata(t.Context(), w, true, 0); err != nil {
		t.Fatal(err)
	}
	w, _ = st.GetWork(wid)
	if w.CoverURL != "https://lain.bgm.tv/new-cover.jpg" || w.TitleAuto != "bgm 中文名" {
		t.Errorf("覆盖应换成 bgm 的：%q %q", w.CoverURL, w.TitleAuto)
	}
	if e1, _ := st.GetEpisode(eps[0]); e1.Title != "bgm 第一集" {
		t.Errorf("覆盖应换掉我改过的标题：%q", e1.Title)
	}
}

func TestRefreshMetadataSingleEpisode(t *testing.T) {
	s, st, wid, eps := newRefreshSyncer(t)
	w, _ := st.GetWork(wid)
	res, err := s.RefreshMetadata(t.Context(), w, true, eps[1])
	if err != nil {
		t.Fatal(err)
	}
	if res.Episodes != 1 {
		t.Errorf("只该处理 1 集：%d", res.Episodes)
	}
	if e1, _ := st.GetEpisode(eps[0]); e1.Title != "我改过的第一集" {
		t.Errorf("没点到的第 1 集不该变：%q", e1.Title)
	}
	if e2, _ := st.GetEpisode(eps[1]); e2.Title != "bgm 第二集" {
		t.Errorf("第 2 集 = %q", e2.Title)
	}
	if w2, _ := st.GetWork(wid); w2.CoverURL != "https://lain.bgm.tv/old-cover.jpg" {
		t.Errorf("单集刷新不该动作品信息：%q", w2.CoverURL)
	}
}
