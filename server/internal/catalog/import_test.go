package catalog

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

	"github.com/united-pooh/anicamp/server/internal/meta/bgm"
	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// 导入一部：条目、章节、关联同时取；章节和前传 / 续集都要写对，合计在途的请求不超过上限。
func TestImportSubjectFetchesTogether(t *testing.T) {
	var mu sync.Mutex
	running, most := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		running++
		most = max(most, running)
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		running--
		mu.Unlock()
		id := strings.Split(strings.TrimPrefix(r.URL.Path, "/v0/subjects/"), "/")[0]
		switch {
		case r.URL.Path == "/v0/episodes":
			_, _ = w.Write([]byte(`{"total":1,"limit":200,"offset":0,"data":[{"id":9001,"type":0,"ep":1,"sort":1,"name":"一","airdate":"2026-01-11"}]}`))
		case strings.HasSuffix(r.URL.Path, "/subjects") && id == "500":
			var rels []string
			for i := 501; i <= 510; i++ {
				rels = append(rels, fmt.Sprintf(`{"id":%d,"type":2,"name":"续作%d","relation":"续集"}`, i, i))
			}
			rels = append(rels, `{"id":600,"type":2,"name":"坏的","relation":"前传"}`, `{"id":700,"type":1,"name":"漫画","relation":"前传"}`)
			_, _ = w.Write([]byte("[" + strings.Join(rels, ",") + "]"))
		case strings.HasSuffix(r.URL.Path, "/subjects"):
			_, _ = w.Write([]byte(`[]`))
		case id == "600":
			http.Error(w, "坏了", http.StatusInternalServerError)
		default:
			fmt.Fprintf(w, `{"id":%s,"name":"作品%s","date":"2026-01-11","platform":"TV"}`, id, id)
		}
	}))
	defer srv.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	c := bgm.New(netx.NewHub(), netx.NewStatusBoard(), func() string { return "" })
	c.BaseURL = srv.URL
	s := NewSyncer(st, c, &BangumiData{}, nil)

	id, err := s.importSubject(context.Background(), 500, importOpts{episodes: true, relations: 2})
	if err != nil {
		t.Fatal(err)
	}
	if eps, _ := st.ListEpisodes(id); len(eps) != 1 || eps[0].BgmEpID != 9001 {
		t.Errorf("章节 = %+v", eps)
	}
	rels, err := st.ListRelations()
	if err != nil {
		t.Fatal(err)
	}
	if len(rels) != 20 { // 10 部续集，正反各一条；导入失败的和漫画不算
		t.Errorf("关联 %d 条，应为 20", len(rels))
	}
	if most < 3 || most > bgmParallel {
		t.Errorf("同时在途 %d 个请求，应在 3–%d 之间", most, bgmParallel)
	}

	if _, err := s.importSubject(context.Background(), 600, importOpts{episodes: true}); err == nil {
		t.Error("条目取不到应报错")
	}
	if _, err := st.WorkByBgm(600); err == nil {
		t.Error("条目取不到时不该留下作品")
	}
}
