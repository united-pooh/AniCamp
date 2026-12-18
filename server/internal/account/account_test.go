package account

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/catalog"
	"github.com/united-pooh/anicamp/server/internal/meta/anilist"
	"github.com/united-pooh/anicamp/server/internal/meta/bgm"
	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/store"
)

type call struct {
	Method, Path, Auth, Body string
}

// 模拟 bgm v0：/v0/me、用户收藏、条目 / 章节 / 关联、写收藏、写章节。
func fakeBgm(t *testing.T) (*httptest.Server, func() []call) {
	var mu sync.Mutex
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, call{r.Method, r.URL.Path, r.Header.Get("Authorization"), string(body)})
		mu.Unlock()
		switch {
		case r.URL.Path == "/v0/me":
			_, _ = w.Write([]byte(`{"id":1,"username":"camper","nickname":"营地"}`))
		case r.URL.Path == "/v0/users/camper/collections":
			_, _ = w.Write([]byte(`{"total":4,"data":[
				{"subject_id":100,"type":3},
				{"subject_id":200,"type":3},
				{"subject_id":300,"type":2},
				{"subject_id":400,"type":3}]}`))
		case r.URL.Path == "/v0/subjects/200":
			_, _ = w.Write([]byte(`{"id":200,"type":2,"name":"テスト","name_cn":"测试番","date":"2020-01-01","total_episodes":1}`))
		case r.URL.Path == "/v0/episodes":
			_, _ = w.Write([]byte(`{"total":1,"limit":200,"offset":0,"data":[{"id":2001,"type":0,"name":"一","name_cn":"第一集","sort":1,"ep":1,"airdate":"2020-01-01"}]}`))
		case r.URL.Path == "/v0/subjects/200/subjects":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodPost || r.Method == http.MethodPatch:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	return srv, func() []call {
		mu.Lock()
		defer mu.Unlock()
		return append([]call(nil), calls...)
	}
}

func TestPullAndPushAgainstBgm(t *testing.T) {
	srv, calls := fakeBgm(t)
	defer srv.Close()
	bd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer bd.Close()

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, _ := st.CreateUser("u", "secret1", true)
	w100, _ := st.UpsertWork(&store.Work{BgmSubjectID: 100, TitleCN: "本地没有状态"})
	w400, _ := st.UpsertWork(&store.Work{BgmSubjectID: 400, TitleCN: "本地有状态"})
	_ = st.SetCollectionStatus(u.ID, w400, store.ColWish)

	hub, status := netx.NewHub(), netx.NewStatusBoard()
	token := func() string { return "tok" }
	client := bgm.New(hub, status, token)
	client.BaseURL = srv.URL
	bdata := catalog.NewBangumiData(hub, status, dir)
	bdata.URL = bd.URL
	syncer := catalog.NewSyncer(st, client, bdata, anilist.New(hub, status))
	acct := New(st, client, syncer, token)

	res, err := acct.Pull(context.Background(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Username != "camper" || res.Remote != 4 || res.Adopted != 1 || res.Imported != 1 || res.Kept != 1 {
		t.Fatalf("pull result = %+v", res)
	}
	if c, _ := st.Collection(u.ID, w100); c.Status != store.ColDoing {
		t.Errorf("w100 should adopt doing, got %q", c.Status)
	}
	if c, _ := st.Collection(u.ID, w400); c.Status != store.ColWish {
		t.Errorf("local status must win, got %q", c.Status)
	}
	imported, err := st.WorkByBgm(200)
	if err != nil {
		t.Fatalf("bgm 上在看的作品没导入：%v", err)
	}
	if c, _ := st.Collection(u.ID, imported.ID); c.Status != store.ColDoing || imported.TitleCN != "测试番" {
		t.Errorf("imported = %+v / %+v", imported, c)
	}
	if _, err := st.WorkByBgm(300); err == nil {
		t.Error("bgm 上「看过」而本地没有的作品不该导入")
	}

	// 推送：本地改状态、标看过 → bgm
	work, _ := st.GetWork(w100)
	acct.PushCollection(work, store.ColCollect)
	ep := &store.Episode{BgmEpID: 1234}
	acct.PushEpisode(work, ep, true)
	deadline := time.Now().Add(5 * time.Second)
	var post, patch *call
	for time.Now().Before(deadline) && (post == nil || patch == nil) {
		for _, c := range calls() {
			c := c
			if c.Method == http.MethodPost && c.Path == "/v0/users/-/collections/100" {
				post = &c
			}
			if c.Method == http.MethodPatch && c.Path == "/v0/users/-/collections/100/episodes" {
				patch = &c
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if post == nil || patch == nil {
		t.Fatalf("push calls missing: %+v", calls())
	}
	var pb map[string]any
	_ = json.Unmarshal([]byte(post.Body), &pb)
	if pb["type"] != float64(2) || post.Auth != "Bearer tok" {
		t.Errorf("collection push = %+v", post)
	}
	if !strings.Contains(patch.Body, `"episode_id":[1234]`) || !strings.Contains(patch.Body, `"type":2`) {
		t.Errorf("episode push = %+v", patch)
	}
}
