package catalog

import (
	"context"
	"fmt"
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

// 刚开播就搜来加入的番不一定在 bgm 的放送表里：章节表里还有没播的集，就是还在播。
func TestStillAiringOutsideCalendar(t *testing.T) {
	day := func(n int) string { return time.Now().AddDate(0, 0, n).Format("2006-01-02") }
	s, st := newSeasonSyncer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/calendar":
			_, _ = w.Write([]byte(`[{"weekday":{"id":1},"items":[]}]`))
		case "/v0/subjects/500":
			fmt.Fprintf(w, `{"id":500,"name":"刚开播","date":"%s"}`, day(-2))
		case "/v0/subjects/501":
			fmt.Fprintf(w, `{"id":501,"name":"播完了","date":"%s"}`, day(-90))
		case "/v0/episodes":
			last := day(-6)
			if r.URL.Query().Get("subject_id") == "500" {
				last = day(10)
			}
			fmt.Fprintf(w, `{"total":3,"data":[{"id":%[1]s1,"type":0,"ep":1,"sort":1,"airdate":"%[2]s"},{"id":%[1]s2,"type":0,"ep":2,"sort":2,"airdate":"%[3]s"},{"id":%[1]s3,"type":1,"sort":1,"airdate":"%[4]s"}]}`,
				r.URL.Query().Get("subject_id"), day(-90), last, day(30))
		default:
			http.NotFound(w, r)
		}
	})
	airing, err := s.importSubject(t.Context(), 500, importOpts{episodes: true})
	if err != nil {
		t.Fatal(err)
	}
	over, err := s.importSubject(t.Context(), 501, importOpts{episodes: true})
	if err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		t.Helper()
		for id, want := range map[int64]string{airing: "RELEASING", over: "FINISHED"} {
			if w, _ := st.GetWork(id); w.Status != want {
				t.Errorf("%s，%s 的状态是 %s，应为 %s", when, w.TitleCN, w.Status, want)
			}
		}
	}
	check("刚加入")
	_, _ = s.SyncSeason(t.Context())
	check("同步放送表后")
	_ = st.EndAiring(airing, "9999-12-31") // 以前标错的
	_, _ = s.SyncSeason(t.Context())
	check("再同步一次")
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

// 只同步了一部分就重启，之后换代理仍要重新同步；同步好了再重启就不用。
func TestProxyChangeAfterRestartRetriesFailedSync(t *testing.T) {
	var calls atomic.Int32
	var healthy atomic.Bool
	s, st := newSeasonSyncer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/calendar":
			calls.Add(1)
			_, _ = w.Write([]byte(`[{"weekday":{"id":1},"items":[{"id":500}]}]`))
		case !healthy.Load():
			http.Error(w, "坏了", http.StatusInternalServerError)
		case r.URL.Path == "/bd.json":
			_, _ = w.Write([]byte(`{"items":[]}`))
		case r.URL.Path == "/v0/subjects/500":
			_, _ = w.Write([]byte(`{"id":500,"name":"作品","date":"2026-01-11","platform":"TV"}`))
		case r.URL.Path == "/v0/episodes":
			_, _ = w.Write([]byte(`{"total":0,"limit":200,"offset":0,"data":[]}`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	})
	restart := func() *Syncer { return NewSyncer(st, s.bgm, s.bd, s.al) }
	if _, err := s.SyncSeason(t.Context()); err == nil {
		t.Fatal("这一轮应该有失败")
	}
	if at, _ := st.GetSetting("catalogSyncedAt"); at == "" {
		t.Fatal("前提不成立：只同步了一部分时也会记下时间")
	}

	healthy.Store(true)
	again := restart()
	if again.State().LastErr == "" {
		t.Fatal("重启后失败原因丢了")
	}
	again.ProxyChanged(context.Background())
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) && (calls.Load() < 2 || again.State().Running) {
		time.Sleep(20 * time.Millisecond)
	}
	if n := calls.Load(); n != 2 || again.State().LastErr != "" {
		t.Fatalf("读了 %d 次放送表，want 2；LastErr = %q", n, again.State().LastErr)
	}

	restart().ProxyChanged(context.Background())
	time.Sleep(200 * time.Millisecond)
	if n := calls.Load(); n != 2 {
		t.Fatalf("已经同步好了还在重新同步，读了 %d 次", n)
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

// 放送表每天同步，没变的不能来回改：改动记录里会全是它，真出问题时就看不见了。
func TestSyncTwiceRecordsNothingNew(t *testing.T) {
	day := func(n int) string { return time.Now().AddDate(0, 0, n).Format("2006-01-02") }
	rel := func(id int, relation string) string {
		return fmt.Sprintf(`[{"id":%d,"type":2,"name":"第 %d 部","relation":"%s"}]`, id, id, relation)
	}
	s, st := newSeasonSyncer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/calendar": // 501 是续集，自己也在放送表里；502 在播，但放送表里没有
			_, _ = w.Write([]byte(`[{"weekday":{"id":1},"items":[{"id":500}]},{"weekday":{"id":2},"items":[{"id":501}]}]`))
		case "/bd.json":
			_, _ = w.Write([]byte(`{"items":[]}`))
		case "/v0/subjects/500", "/v0/subjects/501", "/v0/subjects/502":
			id := r.URL.Path[len("/v0/subjects/"):]
			fmt.Fprintf(w, `{"id":%s,"name":"第 %s 部","date":"%s"}`, id, id, day(-20))
		case "/v0/subjects/500/subjects":
			_, _ = w.Write([]byte(rel(501, "续集")))
		case "/v0/subjects/501/subjects":
			_, _ = w.Write([]byte(rel(502, "续集")))
		case "/v0/subjects/502/subjects":
			_, _ = w.Write([]byte(rel(501, "前传")))
		case "/v0/episodes":
			id := r.URL.Query().Get("subject_id")
			fmt.Fprintf(w, `{"total":2,"data":[{"id":%[1]s1,"type":0,"ep":1,"sort":1,"airdate":"%[2]s"},{"id":%[1]s2,"type":0,"ep":2,"sort":2,"airdate":"%[3]s"}]}`, id, day(-20), day(10))
		default:
			http.NotFound(w, r)
		}
	})
	if _, err := s.importSubject(t.Context(), 502, importOpts{episodes: true}); err != nil {
		t.Fatal(err)
	}
	last := int64(0)
	for i := range 4 {
		_, _ = s.SyncSeason(t.Context())
		list, _, err := st.ListEvents(store.EventFilter{Limit: 1000})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range list {
			if i > 0 && e.ID > last {
				t.Errorf("第 %d 遍又记了：%s %s %v → %v", i+1, e.Work, e.Kind, e.Before, e.After)
			}
		}
		last = list[0].ID
	}
	works, _ := st.ListWorks(store.WorkFilter{Airing: true})
	if len(works) != 3 {
		t.Errorf("放送中 %d 部，应为 3 部", len(works))
	}
}
