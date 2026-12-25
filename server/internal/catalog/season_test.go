package catalog

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/meta/anilist"
	"github.com/united-pooh/anicamp/server/internal/meta/bgm"
	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/store"
)

func newSeasonSyncer(t *testing.T, h http.HandlerFunc) (*Syncer, *store.Store) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	hub, status := netx.NewHub(), netx.NewStatusBoard()
	c := bgm.New(hub, status, func() string { return "" })
	c.BaseURL = srv.URL
	bd := NewBangumiData(hub, status, t.TempDir())
	bd.URL = srv.URL + "/bd.json"
	return NewSyncer(st, c, bd, anilist.New(hub, status)), st
}

// 还在放送表里、只是这次没取到的番，不能当成已完结。
func TestFailedWorkStaysAiring(t *testing.T) {
	s, st := newSeasonSyncer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/calendar" {
			_, _ = w.Write([]byte(`[{"weekday":{"id":1},"items":[{"id":500}]}]`))
			return
		}
		http.Error(w, "坏了", http.StatusInternalServerError)
	})
	still, _ := st.UpsertWork(&store.Work{BgmSubjectID: 500, TitleCN: "没取到", Status: "RELEASING"})
	gone, _ := st.UpsertWork(&store.Work{BgmSubjectID: 501, TitleCN: "下档了", Status: "RELEASING"})
	_, _ = s.SyncSeason(t.Context())
	for id, want := range map[int64]string{still: "RELEASING", gone: "FINISHED"} {
		if w, _ := st.GetWork(id); w.Status != want {
			t.Errorf("%s 的状态是 %s，want %s", w.TitleCN, w.Status, want)
		}
	}
}

func TestProxyChangeDuringSyncRunsAgain(t *testing.T) {
	var calls atomic.Int32
	entered, release := make(chan struct{}, 4), make(chan struct{})
	s, _ := newSeasonSyncer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/calendar" {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		entered <- struct{}{}
		<-release
		http.Error(w, "连不上", http.StatusInternalServerError)
	})
	if !s.Trigger(context.Background()) {
		t.Fatal("应该开始同步")
	}
	<-entered
	s.ProxyChanged(context.Background())
	s.ProxyChanged(context.Background())
	close(release)
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) && (calls.Load() < 2 || s.State().Running) {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if n := calls.Load(); n != 2 {
		t.Fatalf("读了 %d 次放送表，want 2", n)
	}
}

func TestNoSyncBeforeFirstUser(t *testing.T) {
	var calls atomic.Int32
	s, _ := newSeasonSyncer(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.NotFound(w, r)
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Start(ctx)
	time.Sleep(200 * time.Millisecond)
	if calls.Load() != 0 {
		t.Fatal("还没有用户就开始同步了")
	}
}
