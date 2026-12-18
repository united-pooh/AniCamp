package source

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
