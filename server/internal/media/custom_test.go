package media

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/store"
)

var (
	pngBytes  = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")
	jpegBytes = []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00\xff\xd9")
)

func newCustomSvc(t *testing.T) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	m := New(nil, nil, nil, filepath.Join(dir, "cache"), func() string { return "" })
	m.CustomDir = filepath.Join(dir, "custom")
	return m, dir
}

func TestSaveCustomImageValidatesAndReplaces(t *testing.T) {
	m, _ := newCustomSvc(t)

	v1, err := m.SaveCustomImage("still", 5, bytes.NewReader(pngBytes))
	if err != nil || v1 <= 0 {
		t.Fatalf("存 PNG：%d %v", v1, err)
	}
	p, ok := m.CustomImagePath("still", 5)
	if !ok || !strings.HasSuffix(p, ".png") {
		t.Fatalf("路径 = %q %v", p, ok)
	}
	// 换一张 JPEG：旧的 PNG 要被清掉，只留一份
	if _, err := m.SaveCustomImage("still", 5, bytes.NewReader(jpegBytes)); err != nil {
		t.Fatal(err)
	}
	p, _ = m.CustomImagePath("still", 5)
	if !strings.HasSuffix(p, ".jpg") {
		t.Errorf("换图后路径 = %q", p)
	}
	if files, _ := filepath.Glob(filepath.Join(m.CustomDir, "still-5.*")); len(files) != 1 {
		t.Errorf("同一张图只该有一个文件：%v", files)
	}

	if _, err := m.SaveCustomImage("still", 5, strings.NewReader("<html>不是图片</html>")); !errors.Is(err, ErrNotImage) {
		t.Errorf("非图片应拒绝：%v", err)
	}
	if _, err := m.SaveCustomImage("still", 5, bytes.NewReader(append(append([]byte{}, jpegBytes[:4]...), make([]byte, MaxCustomImage+10)...))); !errors.Is(err, ErrImageTooLarge) {
		t.Errorf("超大应拒绝：%v", err)
	}
	if _, err := m.SaveCustomImage("avatar", 1, bytes.NewReader(pngBytes)); err == nil {
		t.Error("未知种类应拒绝")
	}
	// 失败的上传不能毁掉原来那张
	if _, ok := m.CustomImagePath("still", 5); !ok {
		t.Error("失败的上传把原图弄丢了")
	}

	if err := m.RemoveCustomImage("still", 5); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.CustomImagePath("still", 5); ok {
		t.Error("删除后不该还在")
	}
	if err := m.RemoveCustomImage("still", 5); err != nil {
		t.Errorf("重复删除不该报错：%v", err)
	}
}

func TestEpisodeCoverPrefersCustomImage(t *testing.T) {
	dir := t.TempDir()
	st, _ := store.Open(filepath.Join(dir, "t.db"))
	defer st.Close()
	wid, _ := st.UpsertWork(&store.Work{BgmSubjectID: 1, TitleCN: "x"})
	eid, _ := st.UpsertEpisode(&store.Episode{WorkID: wid, BgmEpID: 1, Type: store.EpMain, Sort: 1, EpNo: 1, StillURL: "http://127.0.0.1:1/never.jpg"})
	m := New(st, netx.NewHub(), netx.NewStatusBoard(), filepath.Join(dir, "cache"), func() string { return "" })
	m.CustomDir = filepath.Join(dir, "custom")

	v, err := m.SaveCustomImage("still", eid, bytes.NewReader(jpegBytes))
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SetEpisodeStillCustom(eid, v)
	e, _ := st.GetEpisode(eid)
	p, err := m.EpisodeCover(context.Background(), e) // 如果不优先自定义图，这里会去连一个不存在的地址
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(p); !bytes.Equal(raw, jpegBytes) || !strings.HasPrefix(p, m.CustomDir) {
		t.Fatalf("应返回自定义图：%s", p)
	}
}

// 获取剧照的三种模式：自动（后台定时，纠错）、补齐（只填空的）、覆盖（全部重取并清缓存）。
func TestRefreshStillsModes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/3/tv/9":
			_, _ = w.Write([]byte(`{"backdrop_path":"/newbd.jpg"}`))
		case "/3/tv/9/season/1":
			_, _ = w.Write([]byte(`{"episodes":[{"episode_number":1,"still_path":"/n1.jpg"},{"episode_number":2,"still_path":"/n2.jpg"},{"episode_number":3,"still_path":"/n3.jpg"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	setup := func() (*Service, *store.Store, int64, []int64, string) {
		dir := t.TempDir()
		st, _ := store.Open(filepath.Join(dir, "t.db"))
		t.Cleanup(func() { st.Close() })
		wid, _ := st.UpsertWork(&store.Work{BgmSubjectID: 1, TitleCN: "x", TmdbID: "tv/9", BannerURL: "https://old/bd.jpg"})
		var ids []int64
		for k := 1; k <= 3; k++ {
			id, _ := st.UpsertEpisode(&store.Episode{WorkID: wid, BgmEpID: int64(k), Type: store.EpMain, Sort: float64(k), EpNo: float64(k)})
			ids = append(ids, id)
		}
		_ = st.SetEpisodeStill(ids[0], srv.URL+"/t/p/w780/old1.jpg") // 已有（可能是旧的）
		_ = st.SetEpisodeStill(ids[2], srv.URL+"/t/p/w780/mine3.jpg")
		_ = st.SetEpisodeStillCustom(ids[2], 99) // 第 3 集用户自己传过图
		m := New(st, netx.NewHub(), netx.NewStatusBoard(), filepath.Join(dir, "cache"), func() string { return "k" })
		m.tmdbAPI, m.tmdbImg = srv.URL+"/3", srv.URL+"/t/p"
		return m, st, wid, ids, dir
	}
	still := func(st *store.Store, id int64) string { e, _ := st.GetEpisode(id); return e.StillURL }
	img := func(n string) string { return srv.URL + "/t/p/w780/" + n + ".jpg" }

	// 补齐：只填空的第 2 集，已有的第 1 集不动，背景图已有不动
	m, st, wid, ids, _ := setup()
	w, _ := st.GetWork(wid)
	res, err := m.RefreshStills(context.Background(), w, StillsMissing, 0)
	if err != nil {
		t.Fatal(err)
	}
	if still(st, ids[0]) != img("old1") || still(st, ids[1]) != img("n2") || res.Stills != 1 {
		t.Errorf("补齐：ep1=%q ep2=%q 数量 %d", still(st, ids[0]), still(st, ids[1]), res.Stills)
	}
	if w2, _ := st.GetWork(wid); w2.BannerURL != "https://old/bd.jpg" || res.Banner {
		t.Errorf("补齐不该动已有背景图：%q", w2.BannerURL)
	}

	// 覆盖：第 1、2 集都换成 TMDB 的，用户自己传过图的第 3 集不碰，背景图换新，旧的缓存清掉
	m, st, wid, ids, dir := setup()
	covers := filepath.Join(dir, "cache", "covers")
	_ = os.MkdirAll(covers, 0o755)
	for _, n := range []string{"-still-aaaa.jpg", "-frame.jpg"} {
		_ = os.WriteFile(filepath.Join(covers, itoa(int(ids[0]))+n), []byte("old"), 0o644)
	}
	w, _ = st.GetWork(wid)
	res, err = m.RefreshStills(context.Background(), w, StillsReplace, 0)
	if err != nil {
		t.Fatal(err)
	}
	if still(st, ids[0]) != img("n1") || still(st, ids[1]) != img("n2") || res.Stills != 2 {
		t.Errorf("覆盖：ep1=%q ep2=%q 数量 %d", still(st, ids[0]), still(st, ids[1]), res.Stills)
	}
	if still(st, ids[2]) != img("mine3") {
		t.Errorf("用户自己传过图的集不该被覆盖：%q", still(st, ids[2]))
	}
	if w2, _ := st.GetWork(wid); w2.BannerURL != srv.URL+"/t/p/w1280/newbd.jpg" || !res.Banner {
		t.Errorf("覆盖应换新背景图：%q", w2.BannerURL)
	}
	if left, _ := filepath.Glob(filepath.Join(covers, itoa(int(ids[0]))+"-*")); len(left) != 0 {
		t.Errorf("覆盖应清掉旧的封面缓存：%v", left)
	}

	// 只刷新其中一集
	m, st, wid, ids, _ = setup()
	w, _ = st.GetWork(wid)
	if _, err := m.RefreshStills(context.Background(), w, StillsReplace, ids[0]); err != nil {
		t.Fatal(err)
	}
	if still(st, ids[0]) != img("n1") || still(st, ids[1]) != "" {
		t.Errorf("只刷新第 1 集：ep1=%q ep2=%q", still(st, ids[0]), still(st, ids[1]))
	}
}
