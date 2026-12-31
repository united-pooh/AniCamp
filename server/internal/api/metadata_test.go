package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/account"
	"github.com/united-pooh/anicamp/server/internal/backup"
	"github.com/united-pooh/anicamp/server/internal/catalog"
	"github.com/united-pooh/anicamp/server/internal/config"
	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/library"
	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/mcpserver"
	"github.com/united-pooh/anicamp/server/internal/media"
	"github.com/united-pooh/anicamp/server/internal/meta/bgm"
	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/ops"
	"github.com/united-pooh/anicamp/server/internal/people"
	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/tasks"
	"github.com/united-pooh/anicamp/server/internal/tracker"
)

var testPNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")

type env struct {
	srv    *httptest.Server
	st     *store.Store
	logs   *logx.Store
	client *http.Client
	media  *media.Service
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	bgmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0/subjects/500":
			_, _ = w.Write([]byte(`{"id":500,"name":"Original","name_cn":"bgm 中文名","summary":"bgm 简介","date":"2026-01-11","total_episodes":1}`))
		case "/v0/episodes":
			_, _ = w.Write([]byte(`{"total":1,"limit":200,"offset":0,"data":[{"id":9001,"type":0,"ep":1,"sort":1,"name":"日文","name_cn":"bgm 第一集","desc":"简介","airdate":"2026-01-11","duration_seconds":1440}]}`))
		case "/v0/subjects/500/persons":
			_, _ = w.Write([]byte(`[
				{"id":2,"name":"吉田","relation":"脚本","images":{"grid":"https://lain.bgm.tv/g/2.jpg","medium":"https://lain.bgm.tv/m/2.jpg"}},
				{"id":3,"name":"某人","relation":"原画","images":{}},
				{"id":2,"name":"吉田","relation":"系列构成","images":{"grid":"https://lain.bgm.tv/g/2.jpg","medium":"https://lain.bgm.tv/m/2.jpg"}},
				{"id":1,"name":"斎藤","relation":"导演","type":1,"images":{}},
				{"id":4,"name":"工作室","relation":"动画制作","type":2,"images":{"medium":"https://lain.bgm.tv/m/4.jpg"}}]`))
		case "/v0/subjects/500/characters":
			_, _ = w.Write([]byte(`[
				{"id":11,"name":"配角甲","relation":"配角","images":{},"actors":[]},
				{"id":10,"name":"主角甲","relation":"主角","images":{"grid":"https://lain.bgm.tv/g/10.jpg","medium":"https://lain.bgm.tv/m/10.jpg"},"actors":[{"id":20,"name":"青山","type":1}]}]`))
		case "/v0/persons/20":
			_, _ = w.Write([]byte(`{"id":20,"name":"青山","type":1,"stat":{"collects":7},"images":{},"infobox":[{"key":"简体中文名","value":"青山吉能"}]}`))
		case "/v0/persons/20/characters":
			_, _ = w.Write([]byte(`[
				{"id":30,"name":"库外主角","staff":"主角","subject_id":501,"subject_type":2,"subject_name":"库外的番","images":{}},
				{"id":10,"name":"主角甲","staff":"配角","subject_id":500,"subject_type":2,"subject_name":"原名","images":{}}]`))
		case "/v0/persons/20/subjects":
			_, _ = w.Write([]byte(`[{"id":501,"type":2,"name":"库外的番","staff":"脚本","image":"https://lain.bgm.tv/pic/cover/l/501.jpg"}]`))
		case "/v0/search/subjects":
			_, _ = w.Write([]byte(`{"total":2,"data":[
				{"id":501,"name":"Original","name_cn":"库外的番","date":"2024-04-01","platform":"TV","eps":12,"summary":"简介","images":{"large":"https://lain.bgm.tv/pic/cover/l/501.jpg"},"rating":{"score":7.5}},
				{"id":500,"name":"原名","name_cn":"库里的番"}]}`))
		case "/v0/subjects/501":
			_, _ = w.Write([]byte(`{"id":501,"type":2,"name":"Original","name_cn":"库外的番","summary":"简介<br>第二行","date":"2024-04-01","platform":"TV","total_episodes":12,
				"images":{"large":"https://lain.bgm.tv/pic/cover/l/501.jpg"},"rating":{"score":7.5}}`))
		case "/bd.json":
			_, _ = w.Write([]byte(`{"items":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(bgmSrv.Close)

	hub, status := netx.NewHub(), netx.NewStatusBoard()
	bc := bgm.New(hub, status, func() string { return "" })
	bc.BaseURL = bgmSrv.URL
	bd := catalog.NewBangumiData(hub, status, filepath.Join(dir, "cache"))
	bd.URL = bgmSrv.URL + "/bd.json"
	ms := media.New(st, hub, status, filepath.Join(dir, "cache"), func() string { return "" })
	ms.CustomDir = filepath.Join(dir, "custom")
	ms.Fonts.System = nil // 不去翻本机的字体

	logs, err := logx.New(logx.Options{Dir: filepath.Join(dir, "logs")})
	if err != nil {
		t.Fatal(err)
	}
	old := slog.Default()
	slog.SetDefault(slog.New(logs.Handler()))
	t.Cleanup(func() { slog.SetDefault(old); logs.Close() })

	ppl, err := people.New(filepath.Join(dir, "people.db"), bc, hub)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ppl.Close() })

	reg := downloader.NewRegistry(downloader.NewFake([]byte("x"), time.Hour))
	syncer := catalog.NewSyncer(st, bc, bd, nil)
	if err := st.SetSetting("archiveRoot", dir); err != nil {
		t.Fatal(err)
	}
	if _, err := library.Check(st); err != nil { // 和真实情况一样：首次设置完就放好标记
		t.Fatal(err)
	}
	svc := tasks.New(st, reg)
	cfg := config.Config{DataDir: dir, SessionTTL: time.Hour}
	bk := backup.New(st.DB(), cfg.BackupDir(), cfg.CustomDir())
	op := ops.New(ops.Deps{Store: st, Syncer: syncer, Media: ms, Tasks: svc, Backups: bk})
	s := New(Deps{
		Config: cfg, Store: st, Reg: reg, Tasks: svc, Hub: hub, Status: status,
		Syncer: syncer, Bgm: bc, Media: ms, People: ppl, Logs: logs, Ops: op, Backups: bk, Archive: library.NewWatcher(st),
		MCP:     mcpserver.New(mcpserver.Deps{Store: st, Ops: op}),
		Account: account.New(st, bc, nil, func() string { return "" }),
		Tracker: tracker.New(st, nil, svc, func() string { return "" }),
	})
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	if _, err := st.CreateUser("u", "secret1", true); err != nil {
		t.Fatal(err)
	}
	jar := &cookieJar{}
	c := &http.Client{Jar: jar}
	resp, err := c.Post(srv.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"username":"u","password":"secret1"}`))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("登录失败：%v %v", err, resp)
	}
	return &env{srv: srv, st: st, logs: logs, client: c, media: ms}
}

type cookieJar struct{ cookies []*http.Cookie }

func (j *cookieJar) SetCookies(_ *url.URL, c []*http.Cookie) { j.cookies = append(j.cookies, c...) }
func (j *cookieJar) Cookies(_ *url.URL) []*http.Cookie       { return j.cookies }

func (e *env) do(t *testing.T, method, path string, body io.Reader, ctype string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, body)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	last := e.lastEvent(t)
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	for _, ev := range e.eventsAfter(t, last) { // 所有接口测试都顺便查这一条
		if ev.Via == "" || ev.What == "" || ev.Op == 0 || ev.Via != store.ViaAuto && ev.Who == "" {
			t.Errorf("%s %s 改了东西，却没记下是谁、在做什么：%+v", method, path, ev)
		}
	}
	return resp, raw
}

func upload(t *testing.T, data []byte) (io.Reader, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "x.png")
	_, _ = fw.Write(data)
	_ = mw.Close()
	return &buf, mw.FormDataContentType()
}

func TestEpisodeCoverURLChangesWhenStillChanges(t *testing.T) {
	a := episodeCoverURL(store.Episode{ID: 7, StillURL: "https://t/a.jpg"})
	b := episodeCoverURL(store.Episode{ID: 7, StillURL: "https://t/b.jpg"})
	c := episodeCoverURL(store.Episode{ID: 7, StillURL: "https://t/a.jpg", StillCustom: 123})
	if a == b || a == c || !strings.HasPrefix(a, "/api/v1/episodes/7/cover?v=") {
		t.Errorf("换了剧照，地址必须变，浏览器才不会用缓存里的旧图：%s %s %s", a, b, c)
	}
	if a != episodeCoverURL(store.Episode{ID: 7, StillURL: "https://t/a.jpg"}) {
		t.Error("没变的剧照地址要稳定")
	}
}

func TestCustomImageEndpoints(t *testing.T) {
	e := newEnv(t)
	wid, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 500, TitleCN: "作品", CoverURL: "https://lain.bgm.tv/c.jpg"})
	eid, _ := e.st.UpsertEpisode(&store.Episode{WorkID: wid, BgmEpID: 9001, Type: store.EpMain, Sort: 1, EpNo: 1})

	// 剧集：上传 → 封面接口返回上传的图
	body, ct := upload(t, testPNG)
	resp, raw := e.do(t, "PUT", "/api/v1/episodes/"+itoa(eid)+"/image", body, ct)
	if resp.StatusCode != 200 {
		t.Fatalf("上传剧照 = %d %s", resp.StatusCode, raw)
	}
	var up struct{ CoverURL string }
	_ = json.Unmarshal(raw, &up)
	resp, raw = e.do(t, "GET", up.CoverURL, nil, "")
	if resp.StatusCode != 200 || !bytes.Equal(raw, testPNG) {
		t.Fatalf("封面应是上传的图：%d %q", resp.StatusCode, raw)
	}
	// 详情里的封面地址也带上了
	_, raw = e.do(t, "GET", "/api/v1/episodes/"+itoa(eid), nil, "")
	if !strings.Contains(string(raw), up.CoverURL) {
		t.Errorf("剧集详情应返回新的封面地址 %s：%s", up.CoverURL, raw)
	}

	// 不是图片：拒绝
	body, ct = upload(t, []byte("<html>hello</html>"))
	if resp, _ := e.do(t, "PUT", "/api/v1/episodes/"+itoa(eid)+"/image", body, ct); resp.StatusCode != 400 {
		t.Errorf("非图片应 400，实际 %d", resp.StatusCode)
	}
	// 恢复默认
	if resp, _ := e.do(t, "DELETE", "/api/v1/episodes/"+itoa(eid)+"/image", nil, ""); resp.StatusCode != 200 {
		t.Fatalf("恢复默认 = %d", resp.StatusCode)
	}
	if ep, _ := e.st.GetEpisode(eid); ep.StillCustom != 0 {
		t.Error("恢复后应清掉自定义标记")
	}
	if resp, _ := e.do(t, "GET", "/api/v1/episodes/"+itoa(eid)+"/cover", nil, ""); resp.StatusCode != 404 {
		t.Errorf("恢复后没剧照也没文件，封面应 404（前端用作品图兜底）：%d", resp.StatusCode)
	}

	// 作品海报：上传后对外地址换成自定义图，库里 bgm 原地址不变
	body, ct = upload(t, testPNG)
	if resp, raw := e.do(t, "PUT", "/api/v1/works/"+itoa(wid)+"/image?kind=poster", body, ct); resp.StatusCode != 200 {
		t.Fatalf("上传海报 = %d %s", resp.StatusCode, raw)
	}
	// 用剧集详情里的作品看对外地址（作品详情接口会顺带去拉蜜柑发布，测试里不走它）
	_, raw = e.do(t, "GET", "/api/v1/episodes/"+itoa(eid), nil, "")
	var detail struct {
		Work struct{ CoverURL, BannerURL string }
	}
	_ = json.Unmarshal(raw, &detail)
	if !strings.HasPrefix(detail.Work.CoverURL, "/api/v1/works/"+itoa(wid)+"/image?kind=poster&v=") {
		t.Fatalf("海报地址 = %q", detail.Work.CoverURL)
	}
	if detail.Work.BannerURL != "" {
		t.Errorf("没传背景图，背景图地址不该变：%q", detail.Work.BannerURL)
	}
	if resp, raw := e.do(t, "GET", detail.Work.CoverURL, nil, ""); resp.StatusCode != 200 || !bytes.Equal(raw, testPNG) {
		t.Errorf("海报图 = %d", resp.StatusCode)
	}
	if w, _ := e.st.GetWork(wid); w.CoverURL != "https://lain.bgm.tv/c.jpg" {
		t.Errorf("库里 bgm 原地址不该被改：%q", w.CoverURL)
	}
	e.do(t, "DELETE", "/api/v1/works/"+itoa(wid)+"/image?kind=poster", nil, "")
	_, raw = e.do(t, "GET", "/api/v1/episodes/"+itoa(eid), nil, "")
	_ = json.Unmarshal(raw, &detail)
	if detail.Work.CoverURL != "https://lain.bgm.tv/c.jpg" {
		t.Errorf("恢复默认后应回到 bgm 的海报：%q", detail.Work.CoverURL)
	}
	if resp, _ := e.do(t, "PUT", "/api/v1/works/"+itoa(wid)+"/image?kind=avatar", nil, ""); resp.StatusCode != 400 {
		t.Errorf("未知 kind 应 400：%d", resp.StatusCode)
	}
}

func TestMetadataEndpoint(t *testing.T) {
	e := newEnv(t)
	wid, _ := e.st.UpsertWork(&store.Work{BgmSubjectID: 500, TitleCN: "作品"})
	eid, _ := e.st.UpsertEpisode(&store.Episode{WorkID: wid, BgmEpID: 9001, Type: store.EpMain, Sort: 1, EpNo: 1, Title: "我的标题"})

	for _, mode := range []string{"", "everything"} {
		if resp, _ := e.do(t, "POST", "/api/v1/works/"+itoa(wid)+"/metadata", strings.NewReader(`{"mode":"`+mode+`"}`), "application/json"); resp.StatusCode != 400 {
			t.Errorf("mode=%q 应 400：%d", mode, resp.StatusCode)
		}
	}
	resp, raw := e.do(t, "POST", "/api/v1/works/"+itoa(wid)+"/metadata", strings.NewReader(`{"mode":"missing"}`), "application/json")
	if resp.StatusCode != 200 {
		t.Fatalf("补齐 = %d %s", resp.StatusCode, raw)
	}
	var got ops.MetadataResult
	_ = json.Unmarshal(raw, &got)
	if !got.Work || got.Episodes != 1 || got.StillsError == "" {
		t.Errorf("补齐结果 = %+v（没填 TMDB key 时剧照这步应带说明，其余照常）", got)
	}
	if ep, _ := e.st.GetEpisode(eid); ep.Title != "我的标题" || ep.Summary != "简介" {
		t.Errorf("补齐：已有标题不动、空简介补上：%+v", ep)
	}

	resp, raw = e.do(t, "POST", "/api/v1/episodes/"+itoa(eid)+"/metadata", strings.NewReader(`{"mode":"replace"}`), "application/json")
	if resp.StatusCode != 200 {
		t.Fatalf("单集覆盖 = %d %s", resp.StatusCode, raw)
	}
	if ep, _ := e.st.GetEpisode(eid); ep.Title != "bgm 第一集" {
		t.Errorf("覆盖：标题应换成 bgm 的：%q", ep.Title)
	}
	if resp, _ := e.do(t, "POST", "/api/v1/episodes/99999/metadata", strings.NewReader(`{"mode":"missing"}`), "application/json"); resp.StatusCode != 404 {
		t.Errorf("不存在的剧集应 404：%d", resp.StatusCode)
	}
	// 未登录
	anon, _ := http.Post(e.srv.URL+"/api/v1/works/"+itoa(wid)+"/metadata", "application/json", strings.NewReader(`{"mode":"missing"}`))
	if anon.StatusCode != 401 {
		t.Errorf("未登录应 401：%d", anon.StatusCode)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// 横排卡片一人一张：同一个人担任几个职位时并成一张，头像用够大的那档。
func TestCreditsMergeRolesAndCarryImages(t *testing.T) {
	e := newEnv(t)
	wid, err := e.st.UpsertWork(&store.Work{BgmSubjectID: 500, TitleCN: "作品"})
	if err != nil {
		t.Fatal(err)
	}
	_, raw := e.do(t, "GET", "/api/v1/works/"+itoa(wid)+"/credits", nil, "")
	var got struct {
		Staff []struct {
			ID          int64
			Name, Image string
			Jobs        []string
			Company     bool
		}
		Cast []struct {
			Name, Role, Image string
			Voices            []struct {
				ID   int64
				Name string
			}
		}
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("%v：%s", err, raw)
	}
	if len(got.Staff) != 3 || got.Staff[0].Name != "斎藤" || strings.Join(got.Staff[1].Jobs, "、") != "系列构成、脚本" {
		t.Fatalf("制作人员应按职位排序并合并同一个人：%s", raw)
	}
	if got.Staff[1].ID != 2 || got.Staff[1].Image != "https://lain.bgm.tv/m/2.jpg" {
		t.Fatalf("制作人员应带编号和头像：%s", raw)
	}
	if got.Staff[0].Company || !got.Staff[2].Company {
		t.Fatalf("公司要标出来，标志不能按头像裁：%s", raw)
	}
	if len(got.Cast) != 2 || got.Cast[0].Name != "主角甲" || got.Cast[0].Role != "主角" || got.Cast[0].Image != "https://lain.bgm.tv/m/10.jpg" {
		t.Fatalf("主角应排在前面并带 400 宽的图：%s", raw)
	}
	if v := got.Cast[0].Voices; len(v) != 1 || v[0].ID != 20 {
		t.Fatalf("声优应带编号，才能点进人物页：%s", raw)
	}
}

func TestEpisodeCoverFollowsWhereYouStopped(t *testing.T) {
	ep := store.Episode{ID: 7, StillURL: "https://t/a.jpg"}
	files := []store.File{{ID: 3}}
	still := episodeCoverURL(ep)
	at := func(pos float64, done bool) *store.Progress {
		return &store.Progress{FileID: 3, PositionSec: pos, DurationSec: 1440, Finished: done}
	}
	a, b := episodeCover(ep, files, at(73, false)), episodeCover(ep, files, at(80.5, false))
	if a != "/api/v1/episodes/7/cover?file=3&t=73.000" || a == b {
		t.Errorf("看到一半应该用退出时的画面，位置变了地址也要变：%q %q", a, b)
	}
	custom := ep
	custom.StillCustom = 9
	for name, got := range map[string]string{
		"没看过":     episodeCover(ep, files, nil),
		"刚点开":     episodeCover(ep, files, at(0.4, false)),
		"看完了":     episodeCover(ep, files, at(1430, true)),
		"那个版本已删掉": episodeCover(ep, []store.File{{ID: 4}}, at(73, false)),
	} {
		if got != still {
			t.Errorf("%s：应该用剧照，得到 %q", name, got)
		}
	}
	if got := episodeCover(custom, files, at(73, false)); got != episodeCoverURL(custom) {
		t.Errorf("用户自己传的剧照不该被换掉：%q", got)
	}
	if got := episodeCover(store.Episode{ID: 8}, nil, nil); got != "" {
		t.Errorf("没有图也没有文件：%q", got)
	}
}
