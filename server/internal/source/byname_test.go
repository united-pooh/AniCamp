package source

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/archive"
	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/store"
)

func TestTitleNames(t *testing.T) {
	names := []string{"魂环", "スピリットサークル", "86"}
	for title, want := range map[string]bool{
		"【喵萌奶茶屋】★01月新番★[魂环 / Spirit Circle][07][1080p][繁日双语]":        true,
		"[SweetSub][魂环][Spirit Circle][01][WebRip][1080P][AVC 8bit]": true,
		"[天月搬运组] 魂环 / Spirit Circle - 01~07 (CR 1920x1080 AVC AAC)":  true,
		"[ANi] 魂环 - 07 [1080P][Baha][WEB-DL]":                        true,
		"[某组] 魂环 第二季 / Spirit Circle S2 - 01 [1080p]":                false,
		"[某组][魂环][S02][01][1080p]":                                   false,
		"[某组] 魂环 / Spirit Circle [第二季][01]":                          false,
		"[某组] 银魂环游记 [01][1080p]":                                     false,
		"[某组][航海王][86][1080p]":                                       false,
	} {
		if got := archive.NamesWork(title, names); got != want {
			t.Errorf("%s：%v，应为 %v", title, got, want)
		}
	}
	if !archive.NamesWork("[某组][某番 第二季][S02][01]", []string{"某番 第二季"}) {
		t.Error("本来就是第二季的，写了 S02 也要收")
	}
}

// 魂环刚开播时，蜜柑没有它的番剧页，按名字却搜得到 17 条发布。
func TestRefreshByNameUntilMikanHasThePage(t *testing.T) {
	feed, err := os.ReadFile("testdata/mikan-search-rss.xml")
	if err != nil {
		t.Fatal(err)
	}
	var page, rss string
	down := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case down:
			http.Error(w, "挂了", http.StatusBadGateway)
		case r.URL.Path == "/RSS/Search" && r.URL.Query().Get("searchstr") == "魂环":
			_, _ = w.Write([]byte(rss))
		case r.URL.Path == "/RSS/Search":
			_, _ = w.Write([]byte(`<rss version="2.0"><channel></channel></rss>`))
		case r.URL.Path == "/Home/Search":
			_, _ = w.Write([]byte(page))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, err := st.CreateUser("pooh", "login-password", true)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := st.UpsertWork(&store.Work{BgmSubjectID: 718694, TitleCN: "魂环", TitleOrig: "スピリットサークル", AirDate: "2026-12-27"})
	for n := 1; n <= 18; n++ {
		if _, err := st.UpsertEpisode(&store.Episode{WorkID: id, BgmEpID: int64(n), Type: store.EpMain, Sort: float64(n), EpNo: float64(n)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetCollectionStatus(u.ID, id, "doing"); err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, netx.NewHub(), netx.NewStatusBoard(), func() string { return strings.TrimPrefix(srv.URL, "http://") }, func() []string { return nil })
	svc.mikan.scheme = "http"
	refresh := func() (*RefreshResult, *store.Work, int) {
		t.Helper()
		res, _ := svc.Refresh(context.Background(), id)
		w, err := st.GetWork(id)
		if err != nil {
			t.Fatal(err)
		}
		pending, err := st.PendingSourceWorks()
		if err != nil {
			t.Fatal(err)
		}
		return res, w, len(pending)
	}

	rss = `<rss version="2.0"><channel></channel></rss>`
	if _, w, pending := refresh(); w.SourceState != "pending" || w.SourceError == "" || pending != 1 {
		t.Errorf("哪里都没有时应进待确认：%q %q，待确认 %d", w.SourceState, w.SourceError, pending)
	}

	const old = `<item><title>[旧组][魂环][01][DVDRip]</title><pubDate>Sun, 12 Apr 2009 10:00:00 +0800</pubDate><enclosure url="magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"/></item>`
	rss = strings.Replace(string(feed), "</channel>", old+"</channel>", 1) // 同名老番的种子不能算进来
	res, w, pending := refresh()
	if res.Items != 17 || res.Matched != 16 || res.Collections != 1 || res.Unmatched != 0 {
		t.Errorf("应收下 16 条单集和 1 个合集：共 %d 条，单集 %d，合集 %d，认不出 %d", res.Items, res.Matched, res.Collections, res.Unmatched)
	}
	if w.SourceState != store.SourceByName || w.SourceError != "" || pending != 0 {
		t.Errorf("搜到了就不算查不到更新：%q %q，待确认 %d", w.SourceState, w.SourceError, pending)
	}
	if res, w, _ := refresh(); len(res.New) != 0 || w.SourceState != store.SourceByName {
		t.Errorf("再拉一次不该有新的：%d 条，状态 %q", len(res.New), w.SourceState)
	}

	down = true
	if _, w, pending := refresh(); w.SourceState != store.SourceByName || w.SourceError == "" || pending != 0 {
		t.Errorf("蜜柑一时连不上，不该回到待确认：%q %q", w.SourceState, w.SourceError)
	}

	down = false
	page = `<a href="/Home/Bangumi/4100" target="_blank"><span data-src="/images/x.jpg"></span><div class="an-text" title="魂环">魂环</div></a>`
	if _, w, _ := refresh(); w.SourceState != "ok" || w.MikanID != 4100 {
		t.Errorf("蜜柑建了番剧页就该换过去：%q %d", w.SourceState, w.MikanID)
	}
}
