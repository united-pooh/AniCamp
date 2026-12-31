package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/united-pooh/anicamp/server/internal/account"
	"github.com/united-pooh/anicamp/server/internal/backup"
	"github.com/united-pooh/anicamp/server/internal/catalog"
	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/media"
	"github.com/united-pooh/anicamp/server/internal/meta"
	"github.com/united-pooh/anicamp/server/internal/meta/bgm"
	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/ops"
	"github.com/united-pooh/anicamp/server/internal/people"
	"github.com/united-pooh/anicamp/server/internal/source"
	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/tasks"
	"github.com/united-pooh/anicamp/server/internal/tracker"
)

type env struct {
	st       *store.Store
	logs     *logx.Store
	url      string
	srv      *Server
	status   *netx.StatusBoard
	user     *store.User
	wid, eid int64
	archive  string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	logs, err := logx.New(logx.Options{Dir: filepath.Join(dir, "logs"), Console: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	old := slog.Default()
	slog.SetDefault(slog.New(logs.Handler()))
	t.Cleanup(func() { slog.SetDefault(old); logs.Close() })

	bgmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0/subjects/500":
			_, _ = w.Write([]byte(`{"id":500,"name":"Original","name_cn":"某番","summary":"bgm 简介","date":"2026-01-11","total_episodes":1}`))
		case "/v0/episodes":
			_, _ = w.Write([]byte(`{"total":1,"limit":200,"offset":0,"data":[{"id":9001,"type":0,"ep":1,"sort":1,"name":"原題","name_cn":"bgm 标题","airdate":"2026-01-11"}]}`))
		case "/bd.json":
			_, _ = w.Write([]byte(`{"items":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(bgmSrv.Close)

	e := &env{st: st, logs: logs, status: netx.NewStatusBoard(), archive: filepath.Join(dir, "番剧")}
	hub := netx.NewHub()
	bc := bgm.New(hub, e.status, func() string { return "" })
	bc.BaseURL = bgmSrv.URL
	bd := catalog.NewBangumiData(hub, e.status, filepath.Join(dir, "cache"))
	bd.URL = bgmSrv.URL + "/bd.json"
	syncer := catalog.NewSyncer(st, bc, bd, nil)
	ms := media.New(st, hub, e.status, filepath.Join(dir, "cache"), func() string { return "" })
	reg := downloader.NewRegistry(downloader.NewFake([]byte("x"), time.Hour))
	if err := st.SetSetting("archiveRoot", e.archive); err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(st, reg)
	src := source.NewService(st, hub, e.status, func() string { return "127.0.0.1:1" }, func() []string { return nil })
	ppl, err := people.New(filepath.Join(dir, "people.db"), bc, hub)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ppl.Close() })

	srv := New(Deps{
		Store:  st,
		Ops:    ops.New(ops.Deps{Store: st, Syncer: syncer, Sources: src, Media: ms, Tasks: svc, Backups: backup.New(st.DB(), filepath.Join(dir, "backups"), "")}),
		People: ppl, Status: e.status, Reg: reg, Syncer: syncer,
		Tracker: tracker.New(st, src, svc, func() string { return "fake" }),
		Account: account.New(st, bc, nil, func() string { return "" }),
		DataDir: dir,
		SearchBgm: func(_ context.Context, q string, _ int) ([]meta.Subject, error) {
			if q == "坏" {
				return nil, errors.New(`Post "https://api/v0/search?token=bgm-secret": 超时`)
			}
			return []meta.Subject{
				{ID: 500, Name: "Original", NameCN: "某番"},
				{ID: 718694, Name: "スピリットサークル", NameCN: "魂环", Date: "2026-12-27", TotalEpisodes: 18, Summary: "转世<br>token=bgm-secret"},
			}, nil
		},
		MikanReleases: func(_ context.Context, q string) ([]string, error) {
			if q == "没有" {
				return []string{}, nil
			}
			return slices.Repeat([]string{"[组] " + q + " [01][passkey=pk-secret]"}, 12), nil
		},
		SearchMikan: func(_ context.Context, q string) ([]source.Candidate, error) {
			if q == "坏" {
				return nil, errors.New(`Get "https://mikan.example/Home/Search?token=mikan-secret": 超时`)
			}
			if q == "魂环" || q == "没有" {
				return nil, nil
			}
			return []source.Candidate{{MikanID: 12, Title: q + " 第二季"}}, nil
		},
	})
	e.srv = srv
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(hs.Close)
	e.url = hs.URL

	if e.user, err = st.CreateUser("pooh", "login-password", true); err != nil {
		t.Fatal(err)
	}
	if e.wid, err = st.UpsertWork(&store.Work{BgmSubjectID: 500, TitleCN: "某番", TitleOrig: "Original"}); err != nil {
		t.Fatal(err)
	}
	if e.eid, err = st.UpsertEpisode(&store.Episode{WorkID: e.wid, BgmEpID: 9001, Type: store.EpMain, Sort: 1, EpNo: 1, TitleOrig: "原題"}); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) token(t *testing.T, write bool) string {
	t.Helper()
	plain, _, err := e.st.CreateMCPToken(e.user.ID, "paw", write)
	if err != nil {
		t.Fatal(err)
	}
	return plain
}

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

func (e *env) connect(t *testing.T, token string) *mcp.ClientSession {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: e.url, HTTPClient: &http.Client{Transport: bearer(token)}, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func invoke(t *testing.T, cs *mcp.ClientSession, name string, args any) (text string, failed bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return err.Error(), true
	}
	return resultText(res), res.IsError
}

func ok(t *testing.T, cs *mcp.ClientSession, name string, args any) map[string]any {
	t.Helper()
	text, failed := invoke(t, cs, name, args)
	if failed {
		t.Fatalf("%s 失败：%s", name, text)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%s 返回的不是 JSON：%s", name, text)
	}
	return out
}

func toolNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, tl := range res.Tools {
		out = append(out, tl.Name)
	}
	return out
}

type m = map[string]any

func (e *env) logText() string {
	var b strings.Builder
	for _, l := range e.logs.Entries(logx.Query{}) {
		b.WriteString(l.Level + " " + l.Mod + " " + l.Msg)
		for _, a := range l.Attrs {
			b.WriteString(" " + a.K + "=" + a.V)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func TestAccess(t *testing.T) {
	e := newEnv(t)
	good := e.token(t, true)
	revoked, tk, _ := e.st.CreateMCPToken(e.user.ID, "旧的", true)
	_ = e.st.DeleteMCPToken(tk.ID)
	guest, err := e.st.CreateUser("guest", "guest-password", false)
	if err != nil {
		t.Fatal(err)
	}
	notAdmin, _, _ := e.st.CreateMCPToken(guest.ID, "访客", true)
	session, _ := e.st.CreateSession(e.user.ID, time.Hour)

	for name, set := range map[string]func(r *http.Request){
		"没带令牌":         func(r *http.Request) {},
		"网页 Cookie":    func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "anicamp_session", Value: session}) },
		"把会话当令牌":       func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+session) },
		"停用的令牌":        func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+revoked) },
		"不是管理员":        func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+notAdmin) },
		"令牌放在 Basic 里": func(r *http.Request) { r.Header.Set("Authorization", "Basic "+good) },
	} {
		r, _ := http.NewRequest("POST", e.url, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		set(r)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s：状态码 %d，应为 401", name, res.StatusCode)
		}
	}
	if got := strings.Count(e.logText(), "WARN mcp 连接被拒绝"); got != 6 {
		t.Errorf("被拒绝的连接应各记一条，得到 %d 条：\n%s", got, e.logText())
	}
	if n := len(toolNames(t, e.connect(t, good))); n != 17 {
		t.Errorf("工具数 = %d", n)
	}
}

func TestReadOnlyToken(t *testing.T) {
	e := newEnv(t)
	cs := e.connect(t, e.token(t, false))
	want := []string{"get_status", "get_work", "list_changes", "list_gaps", "list_history", "list_tasks", "list_watching", "search_bgm", "search_library", "search_mikan"}
	got := toolNames(t, cs)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("只读令牌看到的工具 = %v", got)
	}
	if _, failed := invoke(t, cs, "update_metadata", m{"reason": "x", "items": []m{{"kind": "episode", "id": e.eid, "title": "出发"}}}); !failed {
		t.Error("只读令牌改成功了")
	}
	if ep, _ := e.st.GetEpisode(e.eid); ep.Title != "" {
		t.Error("标题被改了")
	}
	if !strings.Contains(e.logText(), "WARN action 修改标题和简介失败") {
		t.Errorf("越权的调用没有进日志：\n%s", e.logText())
	}
}

func TestUpdateIsLoggedRecordedAndUndone(t *testing.T) {
	e := newEnv(t)
	cs := e.connect(t, e.token(t, true))
	args := m{"reason": "补中文标题", "items": []m{{"kind": "episode", "id": e.eid, "title": "出发"}}}

	args["preview"] = true
	if out := ok(t, cs, "update_metadata", args); len(out["changes"].([]any)) != 1 || out["record"] != nil {
		t.Fatalf("预览 = %v", out)
	}
	if ep, _ := e.st.GetEpisode(e.eid); ep.Title != "" {
		t.Fatal("预览写了库")
	}
	if strings.Contains(e.logText(), " action ") {
		t.Error("预览没有改东西，不该出现在「只看操作」里")
	}

	delete(args, "preview")
	out := ok(t, cs, "update_metadata", args)
	if ep, _ := e.st.GetEpisode(e.eid); ep.Title != "出发" {
		t.Fatalf("标题 = %q，返回 %v", ep.Title, out)
	}
	log := e.logText()
	for _, want := range []string{"INFO action 修改剧集标题", "object=某番 · 第 1 集", "changed=标题 空 → 出发", "via=paw", "user=pooh", "record=#1", "reason=补中文标题"} {
		if !strings.Contains(log, want) {
			t.Errorf("日志里没有「%s」：\n%s", want, log)
		}
	}
	list := ok(t, cs, "list_changes", m{})
	first := list["records"].([]any)[0].(m)
	if first["by"] != "paw" || first["reason"] != "补中文标题" || len(first["changes"].([]any)) != 1 {
		t.Fatalf("修改记录 = %v", first)
	}

	ok(t, cs, "undo_changes", m{"record": out["record"], "reason": "改错了"})
	if ep, _ := e.st.GetEpisode(e.eid); ep.Title != "" {
		t.Fatalf("撤销后标题 = %q", ep.Title)
	}
	if !strings.Contains(e.logText(), "INFO action 撤销修改") {
		t.Errorf("撤销没有进日志：\n%s", e.logText())
	}
}

func TestFailuresAreLogged(t *testing.T) {
	e := newEnv(t)
	cs := e.connect(t, e.token(t, true))
	for _, c := range []struct {
		tool string
		args m
		want string
	}{
		{"update_metadata", m{"reason": "x", "items": []m{{"kind": "episode", "id": 999, "title": "出发"}}}, "WARN action 修改标题和简介失败"},
		{"update_metadata", m{"items": []m{{"kind": "episode", "id": e.eid, "title": "出发"}}}, "WARN action 修改标题和简介失败"},
		{"update_metadata", m{"reason": "  ", "items": []m{{"kind": "episode", "id": e.eid, "title": "出发"}}}, "reason"},
		{"get_work", m{"id": 999}, "WARN mcp 查询 get_work 失败"},
		{"list_gaps", m{"kind": "什么"}, "WARN mcp 查询 list_gaps 失败"},
		{"drop_table", m{}, "WARN mcp 没有这个工具"},
	} {
		if text, failed := invoke(t, cs, c.tool, c.args); !failed {
			t.Errorf("%s %v 应当失败：%s", c.tool, c.args, text)
		}
		if !strings.Contains(e.logText(), c.want) {
			t.Errorf("%s %v：日志里没有「%s」：\n%s", c.tool, c.args, c.want, e.logText())
		}
	}
	if ep, _ := e.st.GetEpisode(e.eid); ep.Title != "" {
		t.Error("失败的调用改了标题")
	}
}

func TestQueries(t *testing.T) {
	e := newEnv(t)
	cs := e.connect(t, e.token(t, false))
	if out := ok(t, cs, "search_library", m{"q": "某番"}); len(out["works"].([]any)) != 1 {
		t.Errorf("搜索 = %v", out)
	}
	w := ok(t, cs, "get_work", m{"id": e.wid})
	if eps := w["episodes"].([]any); len(eps) != 1 || eps[0].(m)["titleOrig"] != "原題" || eps[0].(m)["name"] != "第 1 集" {
		t.Errorf("作品 = %v", w)
	}
	gaps := ok(t, cs, "list_gaps", m{"kind": "episode_title"})
	if gaps["total"] != 1.0 || gaps["items"].([]any)[0].(m)["episodeId"] != float64(e.eid) {
		t.Errorf("缺标题 = %v", gaps)
	}
	if gaps = ok(t, cs, "list_gaps", m{"kind": "mikan_pending"}); gaps["total"] != 0.0 {
		t.Errorf("蜜柑待确认 = %v", gaps)
	}
	if out := ok(t, cs, "search_mikan", m{"q": "某番"}); out["results"].([]any)[0].(m)["mikanId"] != 12.0 {
		t.Errorf("蜜柑 = %v", out)
	}
	if out := ok(t, cs, "get_status", m{}); out["downloader"].(m)["state"] != "正常" || out["bgmAccount"] != "没设置" {
		t.Errorf("状态 = %v", out)
	}
	if !strings.Contains(e.logText(), "INFO mcp 查询 list_gaps") || !strings.Contains(e.logText(), "count=1") {
		t.Errorf("查询没有进日志：\n%s", e.logText())
	}
}

// 上千集的番一次给不完：默认只给一段，写明一共多少集，能按集数取后面的。
func TestGetLongWork(t *testing.T) {
	e := newEnv(t)
	for n := 2; n <= maxEpisodes+30; n++ {
		if _, err := e.st.UpsertEpisode(&store.Episode{WorkID: e.wid, BgmEpID: int64(9000 + n), Type: store.EpMain, Sort: float64(n), EpNo: float64(n)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.st.UpsertEpisode(&store.Episode{WorkID: e.wid, BgmEpID: 8000, Type: store.EpSP, Sort: 1, EpNo: 1}); err != nil {
		t.Fatal(err)
	}
	cs := e.connect(t, e.token(t, false))
	names := func(args m) (out []string, total any) {
		args["id"] = e.wid
		w := ok(t, cs, "get_work", args)
		for _, ep := range w["episodes"].([]any) {
			out = append(out, ep.(m)["name"].(string))
		}
		return out, w["episodesTotal"]
	}
	if got, total := names(m{}); len(got) != maxEpisodes || total != float64(maxEpisodes+31) {
		t.Errorf("默认给了 %d 集，写着一共 %v 集", len(got), total)
	}
	if got, _ := names(m{"epFrom": maxEpisodes + 29}); !slices.Equal(got, []string{fmt.Sprintf("第 %d 集", maxEpisodes+29), fmt.Sprintf("第 %d 集", maxEpisodes+30)}) {
		t.Errorf("最后两集 = %v", got)
	}
	if got, _ := names(m{"epFrom": 1, "epTo": 2}); !slices.Equal(got, []string{"第 1 集", "第 2 集"}) {
		t.Errorf("前两集 = %v", got)
	}
}

// 在追的番：能接着看的排前面，写明看哪一集；没在追的不列。
func TestListWatching(t *testing.T) {
	e := newEnv(t)
	cs := e.connect(t, e.token(t, false))
	if out := ok(t, cs, "list_watching", m{}); len(out["works"].([]any)) != 0 {
		t.Fatalf("没有在追的番，却列出 %v", out)
	}
	next := store.Work{BgmSubjectID: 501, TitleCN: "追到一半"}
	wid, err := e.st.UpsertWork(&next)
	if err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= 3; n++ {
		ep, err := e.st.UpsertEpisode(&store.Episode{WorkID: wid, BgmEpID: int64(9100 + n), Type: store.EpMain, Sort: float64(n), EpNo: float64(n)})
		if err != nil {
			t.Fatal(err)
		}
		if n == 3 {
			continue
		}
		file, err := e.st.InsertFile(&store.File{WorkID: wid, EpisodeID: ep, Role: store.RoleMain, LogicalName: fmt.Sprint(n), Path: fmt.Sprintf("x/%d.mkv", n)})
		if err != nil {
			t.Fatal(err)
		}
		if n == 1 {
			if err := e.st.UpsertProgress(&store.Progress{UserID: e.user.ID, WorkID: wid, EpisodeID: ep, FileID: file, Finished: true}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, id := range []int64{e.wid, wid} {
		if err := e.st.SetCollectionStatus(e.user.ID, id, store.ColDoing); err != nil {
			t.Fatal(err)
		}
	}
	works := ok(t, cs, "list_watching", m{})["works"].([]any)
	if len(works) != 2 {
		t.Fatalf("在追的番 = %v", works)
	}
	first, second := works[0].(m), works[1].(m)
	if first["id"] != float64(wid) || first["nextEp"] != 2.0 || first["ready"] != 1.0 || first["seen"] != 1.0 || first["total"] != 3.0 {
		t.Errorf("能接着看的 = %v", first)
	}
	if _, has := second["nextEp"]; second["id"] != float64(e.wid) || has {
		t.Errorf("没下载的 = %v", second)
	}
}

// 库里到处放上假的凭证，逐个调用全部工具：返回内容、日志、修改记录里一个都不能出现。
func TestSearchOutsideLibrary(t *testing.T) {
	e := newEnv(t)
	cs := e.connect(t, e.token(t, false))
	rows := ok(t, cs, "search_bgm", m{"q": "魂环"})["results"].([]any)
	if in, out := rows[0].(m), rows[1].(m); len(rows) != 2 || in["workId"] != float64(e.wid) || out["workId"] != nil || out["bgmId"] != 718694.0 || out["title"] != "魂环" {
		t.Errorf("库里有的要给编号，没有的只给 bgm 编号：%v", rows)
	}
	if out := ok(t, cs, "search_mikan", m{"q": "某番"}); out["releases"] != nil {
		t.Errorf("有番剧页时不用再搜发布：%v", out)
	}
	if out := ok(t, cs, "search_mikan", m{"q": "魂环"}); len(out["results"].([]any)) != 0 || out["releases"] != 12.0 || len(out["releaseTitles"].([]any)) != 10 {
		t.Errorf("没有番剧页时要说搜到了多少发布：%v", out)
	}
	if out := ok(t, cs, "search_mikan", m{"q": "没有"}); out["releases"] != 0.0 {
		t.Errorf("都没有时发布数是 0：%v", out)
	}
}

func TestNoToolLeaksSecrets(t *testing.T) {
	e := newEnv(t)
	rw := e.token(t, true)
	session, _ := e.st.CreateSession(e.user.ID, time.Hour)
	secrets := []string{"login-password", "bgm-secret", "tmdb-secret", "qbit-secret", "aria-secret", "proxy-secret",
		"pk-secret", "path-secret", "mikan-secret", rw, session, "magnet:?xt", e.archive}

	_ = e.st.SetSetting("bgmToken", "bgm-secret")
	_ = e.st.SetSetting("tmdbKey", "tmdb-secret")
	_ = e.st.SetSetting("archiveRoot", e.archive)
	_ = e.st.SetJSON("downloaders", m{"active": "fake", "qbittorrent": m{"url": "http://admin:qbit-secret@q", "username": "admin", "password": "qbit-secret"}, "aria2": m{"secret": "aria-secret"}})
	_ = e.st.SetJSON("proxy", m{"url": "http://u:proxy-secret@p:1"})
	feed := "https://127.0.0.1:1/rss/path-secret?passkey=pk-secret"
	if _, err := e.st.AddWorkRSS(e.wid, feed, false); err != nil {
		t.Fatal(err)
	}
	rid, _, err := e.st.UpsertRelease(&store.Release{EpisodeID: e.eid, Subgroup: "组", Title: "种子", Infohash: "h",
		Magnet: "magnet:?xt=urn:btih:h&tr=https://pt.example/pk-secret", TorrentURL: feed})
	if err != nil {
		t.Fatal(err)
	}
	failure := `Get "` + feed + `": 打不开 ` + e.archive + `/某番/01.mkv，magnet:?xt=urn:btih:h`
	if _, err := e.st.InsertTask(&store.Task{WorkID: e.wid, EpisodeID: e.eid, ReleaseID: rid, Downloader: "fake",
		SavePath: e.archive, Status: store.TaskFailed, Error: failure}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetWorkSource(e.wid, 0, "pending", []store.SourceCandidate{{MikanID: 11, Title: "某番"}}, failure); err != nil {
		t.Fatal(err)
	}
	e.status.Report("TMDB", true, errors.New(`Get "https://api/3?api_key=tmdb-secret"`))

	cs := e.connect(t, rw)
	args := map[string][]m{
		"search_library":  {{"q": "某"}},
		"get_work":        {{"id": e.wid, "episodeSummaries": true}},
		"list_gaps":       {{"kind": "episode_title"}, {"kind": "work_summary"}, {"kind": "episode_summary"}, {"kind": "mikan_pending"}, {"kind": "tmdb"}},
		"search_bgm":      {{"q": "魂环"}, {"q": "坏"}},
		"search_mikan":    {{"q": "某番"}, {"q": "魂环"}, {"q": "坏"}},
		"list_tasks":      {{}},
		"get_status":      {{}},
		"list_watching":   {{}},
		"update_metadata": {{"reason": "用的 passkey=pk-secret", "items": []m{{"kind": "episode", "id": e.eid, "title": "token=pk-secret"}}}, {"reason": "password=qbit-secret", "items": []m{{"kind": "episode", "id": e.eid, "title": "出发"}}}},
		"set_mikan":       {{"workId": e.wid, "mikanId": 11, "reason": "x"}},
		"assign_series":   {{"workIds": []int64{e.wid}, "newSeries": "系列", "reason": "x"}},
		"undo_changes":    {{"record": 1, "reason": "x"}},
		"fill_metadata":   {{"workId": e.wid, "reason": "x"}},
		"verify_files":    {{"reason": "x"}},
		"backup":          {{"reason": "x"}},
		"list_changes":    {{}},
		"list_history":    {{"limit": 200}, {"workId": e.wid}},
	}
	var all strings.Builder
	names := toolNames(t, cs)
	slices.SortFunc(names, func(a, b string) int { // 修改记录最后查，前面的都在里面
		last := strings.NewReplacer("list_changes", "~", "list_history", "~~")
		return strings.Compare(last.Replace(a), last.Replace(b))
	})
	for _, n := range names {
		if len(args[n]) == 0 {
			t.Errorf("工具 %s 没有加进泄漏检查", n)
		}
		for _, a := range args[n] {
			text, _ := invoke(t, cs, n, a)
			if text == "" {
				t.Errorf("%s 什么都没返回", n)
			}
			all.WriteString(n + ": " + text + "\n")
		}
	}
	var rows strings.Builder
	q, err := e.st.DB().Query(`SELECT prompt || reason || args || result || error FROM mcp_calls UNION ALL SELECT object || before || after || restore || applied FROM mcp_changes`)
	if err != nil {
		t.Fatal(err)
	}
	for q.Next() {
		var s string
		_ = q.Scan(&s)
		rows.WriteString(s + "\n")
	}
	q.Close()
	for where, text := range map[string]string{"返回内容": all.String(), "日志": e.logText(), "修改记录": rows.String()} {
		if len(text) < 100 {
			t.Errorf("%s太短，没有真正检查到：%q", where, text)
		}
		for _, s := range secrets {
			if i := strings.Index(text, s); i >= 0 && !(where == "修改记录" && s == e.archive) { // 归档目录不是凭证，记录里可以有
				t.Errorf("%s里出现了 %q：…%s…", where, s, text[max(0, i-80):min(len(text), i+60)])
			}
		}
	}
}

// 每个修改和维护工具都要写原因；没有删除、合并、改设置之类的工具。
func TestToolList(t *testing.T) {
	e := newEnv(t)
	res, err := e.connect(t, e.token(t, true)).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range res.Tools {
		schema, _ := json.Marshal(tl.InputSchema)
		var s struct {
			Required []string `json:"required"`
		}
		_ = json.Unmarshal(schema, &s)
		if needs := slices.Contains(s.Required, "reason"); needs == tl.Annotations.ReadOnlyHint {
			t.Errorf("%s：只读 = %v，必填 = %v", tl.Name, tl.Annotations.ReadOnlyHint, s.Required)
		}
		if tl.Description == "" || tl.Annotations.Title == "" {
			t.Errorf("%s 没有说明", tl.Name)
		}
		for _, bad := range []string{"delete", "merge", "setting", "password", "token", "sql"} {
			if strings.Contains(strings.ToLower(tl.Name+string(schema)), bad) {
				t.Errorf("%s 里出现了 %s", tl.Name, bad)
			}
		}
	}
}

// 助手走内存连接：不用令牌也能改，记录里要有来源、模型和原话；长文字不截短，用户确认时要看全。
func TestAssistantConnection(t *testing.T) {
	e := newEnv(t)
	cs, err := e.srv.Connect(t.Context(), ops.Actor{UserID: e.user.ID, Username: "pooh", Source: "助手", Model: "m1", Prompt: "把标题补上 token=abc123"})
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	long := strings.Repeat("长", 300)
	out := ok(t, cs, "update_metadata", map[string]any{"reason": "补简介", "items": []any{map[string]any{"kind": "episode", "id": e.eid, "summary": long}}})
	if after := out["changes"].([]any)[0].(map[string]any)["after"]; after != long {
		t.Errorf("改动被截短了：%v", after)
	}
	calls, _, err := e.st.ListCalls(0, 1)
	if err != nil || len(calls) != 1 {
		t.Fatal(calls, err)
	}
	if c := calls[0]; c.Source != "助手" || c.Model != "m1" || c.Username != "pooh" || c.Prompt != "把标题补上 token=***" {
		t.Errorf("记录 = %+v", c)
	}
}

// 助手靠 preview 参数判断哪些工具要先列给用户看。新加的修改工具忘了带 preview，这里会报错。
func TestEveryEditToolHasPreview(t *testing.T) {
	e := newEnv(t)
	res, err := e.connect(t, e.token(t, true)).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		schema, _ := json.Marshal(tool.InputSchema)
		if has := strings.Contains(string(schema), `"preview"`); has != (e.srv.tools[tool.Name].kind == edit) {
			t.Errorf("%s：有没有 preview = %v", tool.Name, has)
		}
	}
}
