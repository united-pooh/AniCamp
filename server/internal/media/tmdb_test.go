package media

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// D22 端到端（模拟 TMDB）：拉季信息写单集剧照与背景图 → 封面接口下载剧照并缓存到数据目录。
func TestTMDBStillsToCachedCover(t *testing.T) {
	jpeg := []byte("\xff\xd8\xff\xe0fake-jpeg")
	var gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/3/tv/105248":
			gotKey = r.URL.Query().Get("api_key")
			_, _ = w.Write([]byte(`{"backdrop_path":"/bd.jpg"}`))
		case r.URL.Path == "/3/tv/105248/season/2":
			_, _ = w.Write([]byte(`{"episodes":[{"episode_number":1,"still_path":"/s1.jpg"},{"episode_number":2,"still_path":""}]}`))
		case strings.HasPrefix(r.URL.Path, "/t/p/w780/s1.jpg"):
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(jpeg)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	workID, _ := st.UpsertWork(&store.Work{BgmSubjectID: 1, TitleCN: "赛博朋克：边缘行者 2", TmdbID: "tv/105248/season/2"})
	ep1, _ := st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: 1, Type: store.EpMain, Sort: 1, EpNo: 1})
	ep2, _ := st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: 2, Type: store.EpMain, Sort: 2, EpNo: 2})

	m := New(st, netx.NewHub(), netx.NewStatusBoard(), filepath.Join(dir, "cache"), func() string { return "k" })
	m.tmdbAPI, m.tmdbImg = srv.URL+"/3", srv.URL+"/t/p"
	w, _ := st.GetWork(workID)
	if err := m.fetchStills(context.Background(), w, "k"); err != nil {
		t.Fatal(err)
	}
	if gotKey != "k" {
		t.Errorf("api_key = %q", gotKey)
	}
	w, _ = st.GetWork(workID)
	if w.BannerURL != srv.URL+"/t/p/w1280/bd.jpg" {
		t.Errorf("banner = %q", w.BannerURL)
	}
	e1, _ := st.GetEpisode(ep1)
	if e1.StillURL != srv.URL+"/t/p/w780/s1.jpg" {
		t.Fatalf("still = %q", e1.StillURL)
	}
	if e2, _ := st.GetEpisode(ep2); e2.StillURL != "" {
		t.Errorf("episode without still got %q", e2.StillURL)
	}

	p, err := m.EpisodeCover(context.Background(), e1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p, filepath.Join(dir, "cache", "covers")) {
		t.Errorf("cover cached outside the data dir: %s", p)
	}
	if raw, _ := os.ReadFile(p); string(raw) != string(jpeg) {
		t.Errorf("cached cover = %q", raw)
	}
	// 没剧照、也没文件：交给前端用作品图兜底
	e2, _ := st.GetEpisode(ep2)
	if _, err := m.EpisodeCover(context.Background(), e2); err != ErrNoCover {
		t.Errorf("episode 2 cover err = %v, want ErrNoCover", err)
	}
}

// TMDB 常把整部剧的各季连续编号放进同一个「第 1 季」；bangumi-data 用 season/1/episode/13
// 表示「这一季从那一集起」。第二季不能拿第一季的剧照，已经写错的也要纠正。
func TestStillsFollowEpisodeOffsetAndDateGuard(t *testing.T) {
	var eps strings.Builder
	eps.WriteString(`{"episodes":[`)
	for n := 1; n <= 25; n++ {
		if n > 1 {
			eps.WriteString(",")
		}
		date := "2026-01-11"
		if n > 12 {
			date = "2026-07-05"
		}
		eps.WriteString(`{"episode_number":` + itoa(n) + `,"air_date":"` + date + `","still_path":"/e` + itoa(n) + `.jpg"}`)
	}
	eps.WriteString(`]}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/3/tv/9":
			_, _ = w.Write([]byte(`{"backdrop_path":"/bd.jpg"}`))
		case "/3/tv/9/season/1":
			_, _ = w.Write([]byte(eps.String()))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := New(st, netx.NewHub(), netx.NewStatusBoard(), filepath.Join(dir, "cache"), func() string { return "k" })
	m.tmdbAPI, m.tmdbImg = srv.URL+"/3", srv.URL+"/t/p"
	still := func(n int) string { return srv.URL + "/t/p/w780/e" + itoa(n) + ".jpg" }

	mk := func(bgm int64, title, tmdb, date string, count int, wrong string) (int64, []int64) {
		wid, _ := st.UpsertWork(&store.Work{BgmSubjectID: bgm, TitleCN: title, TmdbID: tmdb})
		var ids []int64
		for k := 1; k <= count; k++ {
			id, _ := st.UpsertEpisode(&store.Episode{WorkID: wid, BgmEpID: bgm*100 + int64(k), Type: store.EpMain,
				Sort: float64(k), EpNo: float64(k), AirDate: date})
			if wrong != "" {
				_ = st.SetEpisodeStill(id, wrong)
			}
			ids = append(ids, id)
		}
		return wid, ids
	}
	run := func(wid int64) {
		w, _ := st.GetWork(wid)
		if err := m.fetchStills(context.Background(), w, "k"); err != nil {
			t.Fatal(err)
		}
	}
	got := func(id int64) string { e, _ := st.GetEpisode(id); return e.StillURL }

	s1, s1eps := mk(1, "第一季", "tv/9", "2026-01-11", 12, "")
	s2, s2eps := mk(2, "第二季", "tv/9/season/1/episode/13", "2026-07-05", 13, still(1)) // 带着旧 bug 写进去的错剧照
	// 同一部 TMDB 剧、但没写起始集的后续作品（映射缺失）：日期对不上，宁可不要也不能错
	s3, s3eps := mk(3, "第三季", "tv/9", "2027-04-04", 3, still(2))

	run(s1)
	run(s2)
	run(s3)

	if got(s1eps[0]) != still(1) || got(s1eps[11]) != still(12) {
		t.Errorf("第一季应按集号 1:1：ep1=%q ep12=%q", got(s1eps[0]), got(s1eps[11]))
	}
	if got(s2eps[0]) != still(13) || got(s2eps[12]) != still(25) {
		t.Errorf("第二季应从 TMDB 第 13 集起：ep1=%q ep13=%q（旧的错剧照没被纠正）", got(s2eps[0]), got(s2eps[12]))
	}
	for i, id := range s3eps {
		if got(id) != "" {
			t.Errorf("第三季第 %d 集日期对不上，不该有剧照，实际 %q", i+1, got(id))
		}
	}
}

func TestParseTmdbIDStartEpisode(t *testing.T) {
	cases := []struct {
		in     string
		kind   string
		id     int64
		season int
		start  int
	}{
		{"tv/278043", "tv", 278043, 1, 1},
		{"tv/278043/season/1/episode/13", "tv", 278043, 1, 13},
		{"tv/220542/season/1/episode/49", "tv", 220542, 1, 49},
		{"tv/105248/season/2", "tv", 105248, 2, 1},
		{"movie/1145612", "movie", 1145612, 1, 1},
	}
	for _, c := range cases {
		kind, id, season, start := parseTmdbID(c.in)
		if kind != c.kind || id != c.id || season != c.season || start != c.start {
			t.Errorf("parseTmdbID(%q) = %s %d S%d E%d，应为 %s %d S%d E%d", c.in, kind, id, season, start, c.kind, c.id, c.season, c.start)
		}
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// 封面缓存按剧照网址区分：网址变了（比如纠正了错剧照）就不能再读到旧图。
func TestCoverCacheFollowsStillURL(t *testing.T) {
	imgs := map[string]string{"/a.jpg": "AAA", "/b.jpg": "BBB"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if body, ok := imgs[strings.TrimPrefix(r.URL.Path, "/t/p/w780")]; ok {
			_, _ = w.Write([]byte(body))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	dir := t.TempDir()
	st, _ := store.Open(filepath.Join(dir, "t.db"))
	defer st.Close()
	wid, _ := st.UpsertWork(&store.Work{BgmSubjectID: 1, TitleCN: "x"})
	eid, _ := st.UpsertEpisode(&store.Episode{WorkID: wid, BgmEpID: 1, Type: store.EpMain, Sort: 1, EpNo: 1})
	m := New(st, netx.NewHub(), netx.NewStatusBoard(), filepath.Join(dir, "cache"), func() string { return "k" })

	_ = st.SetEpisodeStill(eid, srv.URL+"/t/p/w780/a.jpg")
	e, _ := st.GetEpisode(eid)
	p, err := m.EpisodeCover(context.Background(), e)
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(p); string(raw) != "AAA" {
		t.Fatalf("第一次 = %q", raw)
	}
	_ = st.SetEpisodeStill(eid, srv.URL+"/t/p/w780/b.jpg")
	e, _ = st.GetEpisode(eid)
	p, err = m.EpisodeCover(context.Background(), e)
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(p); string(raw) != "BBB" {
		t.Fatalf("剧照网址变了，应读到新图，实际 %q", raw)
	}
}
