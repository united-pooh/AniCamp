package media

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
