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
	"github.com/united-pooh/anicamp/server/internal/catalog"
	"github.com/united-pooh/anicamp/server/internal/config"
	"github.com/united-pooh/anicamp/server/internal/downloader"
	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/media"
	"github.com/united-pooh/anicamp/server/internal/meta/bgm"
	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/tasks"
)

var testPNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")

type env struct {
	srv    *httptest.Server
	st     *store.Store
	logs   *logx.Store
	client *http.Client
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

	logs, err := logx.New(logx.Options{Dir: filepath.Join(dir, "logs")})
	if err != nil {
		t.Fatal(err)
	}
	old := slog.Default()
	slog.SetDefault(slog.New(logs.Handler()))
	t.Cleanup(func() { slog.SetDefault(old); logs.Close() })

	reg := downloader.NewRegistry(downloader.NewFake([]byte("x"), time.Hour))
	s := New(Deps{
		Config: config.Config{DataDir: dir, SessionTTL: time.Hour}, Store: st,
		Reg: reg, Tasks: tasks.New(st, reg, func() (string, error) { return dir, nil }), Hub: hub, Status: status,
		Syncer: catalog.NewSyncer(st, bc, bd, nil), Media: ms, Logs: logs,
		Account: account.New(st, bc, nil, func() string { return "" }),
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
	return &env{srv: srv, st: st, logs: logs, client: c}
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
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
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
	var got metadataResp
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
