package source

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// 后台已经在拉时再点「立即拉取」：要拿到那一次的结果，而不是一个空结果（「拉到 0 条」的假提示）。
func TestConcurrentRefreshSharesResult(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel>
<item><title>[组] 某番 - 01 [1080p]</title><enclosure url="magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"/></item>
</channel></rss>`))
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	workID, _ := st.UpsertWork(&store.Work{BgmSubjectID: 1, TitleCN: "某番"})
	_ = st.SetWorkSource(workID, 0, "ok", nil, "")
	_, _ = st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: 1, Type: store.EpMain, Sort: 1, EpNo: 1})
	_, _ = st.AddWorkRSS(workID, srv.URL+"/feed", false)

	svc := NewService(st, netx.NewHub(), netx.NewStatusBoard(), func() string { return "" }, func() []string { return nil })
	var wg sync.WaitGroup
	results := make([]*RefreshResult, 2)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r, err := svc.Refresh(context.Background(), workID)
			if err != nil {
				t.Error(err)
			}
			results[i] = r
		}(i)
		time.Sleep(50 * time.Millisecond) // 保证第二个在第一个跑的时候进来
	}
	close(release)
	wg.Wait()
	for i, r := range results {
		if r == nil || r.Items != 1 || r.Matched != 1 {
			t.Errorf("调用 %d 的结果 = %+v，应拿到那一次拉取的 1 条", i, r)
		}
	}
}

// 整季合集：拉取时存下来（标出集数范围），但不混进单集的字幕组列表，也不算「新发布」（不触发自动下载）。
func TestRefreshKeepsSeasonPacksApart(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel>
<item><title>[组] 某番 - 01 [1080p]</title><enclosure url="magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"/></item>
<item><title>[SweetSub][某番][01-12 精校合集][WebRip][1080P]</title><enclosure url="magnet:?xt=urn:btih:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"/></item>
<item><title>[7³ACG] 某番 S01 | 13-25 [简繁字幕] BDrip 1080p</title><enclosure url="magnet:?xt=urn:btih:cccccccccccccccccccccccccccccccccccccccc"/></item>
<item><title>[组] 某番 全集 [1080p]</title><enclosure url="magnet:?xt=urn:btih:dddddddddddddddddddddddddddddddddddddddd"/></item>
</channel></rss>`))
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	workID, _ := st.UpsertWork(&store.Work{BgmSubjectID: 1, TitleCN: "某番"})
	_ = st.SetWorkSource(workID, 0, "ok", nil, "")
	ep1, _ := st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: 1, Type: store.EpMain, Sort: 1, EpNo: 1})
	_, _ = st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: 2, Type: store.EpMain, Sort: 2, EpNo: 2})
	_, _ = st.AddWorkRSS(workID, srv.URL+"/feed", false)

	svc := NewService(st, netx.NewHub(), netx.NewStatusBoard(), func() string { return "" }, func() []string { return nil })
	res, err := svc.Refresh(context.Background(), workID)
	if err != nil {
		t.Fatal(err)
	}
	// 13-25 是按绝对集数写的下一季（这部只有 2 集），跟对不上集数的单集一样不收
	if res.Collections != 2 || res.Matched != 1 || res.Unmatched != 1 || len(res.New) != 1 {
		t.Fatalf("结果 = %+v，应是 1 条单集（算新发布）+ 2 个合集（不算）+ 1 个对不上的合集", res)
	}
	byEp, packs, err := st.ListReleasesForWork(workID)
	if n := len(byEp[ep1]); n != 1 {
		t.Fatalf("第 1 集的字幕组列表有 %d 条，合集不该混进来", n)
	}
	if err != nil || len(packs) != 2 {
		t.Fatalf("合集 = %+v %v", packs, err)
	}
	ranges := map[string]bool{}
	for _, p := range packs {
		if !p.Pack || p.EpisodeID != ep1 {
			t.Errorf("合集 %q 应挂在第 1 集上并标成合集：%+v", p.Title, p)
		}
		ranges[fmt.Sprintf("%v-%v", p.EpFrom, p.EpTo)] = true
	}
	if !ranges["1-12"] || !ranges["0-0"] {
		t.Errorf("集数范围 = %v", ranges)
	}
}

// 以前把番名里的数字当成集数、挂错地方的发布，再拉一次就撤掉；已经下载过的留着，任务记录要用。
func TestRefreshDropsMisreadReleases(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel>
<item><title>[甲] Some Anime 2 [WebRip][2160p]</title><enclosure url="magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"/></item>
<item><title>[乙] Some Anime 2 [WebRip][1080p]</title><enclosure url="magnet:?xt=urn:btih:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"/></item>
<item><title>[丙] Some Anime 2 - 02 [1080p]</title><enclosure url="magnet:?xt=urn:btih:cccccccccccccccccccccccccccccccccccccccc"/></item>
</channel></rss>`))
	}))
	defer srv.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	workID, _ := st.UpsertWork(&store.Work{BgmSubjectID: 1, TitleCN: "某番 第二季", TitleRomaji: "Some Anime 2"})
	_ = st.SetWorkSource(workID, 0, "ok", nil, "")
	ep2, _ := st.UpsertEpisode(&store.Episode{WorkID: workID, BgmEpID: 2, Type: store.EpMain, Sort: 2, EpNo: 2})
	_, _ = st.AddWorkRSS(workID, srv.URL+"/feed", false)
	for group, hash := range map[string]string{"甲": strings.Repeat("a", 40), "乙": strings.Repeat("b", 40)} {
		id, _, err := st.UpsertRelease(&store.Release{EpisodeID: ep2, Subgroup: group, Infohash: hash})
		if err != nil {
			t.Fatal(err)
		}
		if group == "乙" {
			if _, err := st.InsertTask(&store.Task{WorkID: workID, EpisodeID: ep2, ReleaseID: id, Downloader: "x", Status: store.TaskCompleted}); err != nil {
				t.Fatal(err)
			}
		}
	}

	svc := NewService(st, netx.NewHub(), netx.NewStatusBoard(), func() string { return "" }, func() []string { return nil })
	if _, err := svc.Refresh(context.Background(), workID); err != nil {
		t.Fatal(err)
	}
	byEp, _, err := st.ListReleasesForWork(workID)
	if err != nil {
		t.Fatal(err)
	}
	groups := map[string]bool{}
	for _, r := range byEp[ep2] {
		groups[r.Subgroup] = true
	}
	if len(groups) != 2 || !groups["乙"] || !groups["丙"] {
		t.Errorf("第 2 集的字幕组 = %v，应只剩下载过的「乙」和真正第 2 集的「丙」", groups)
	}
}
