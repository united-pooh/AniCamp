package source

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/netx"
)

func TestParseMikanPage(t *testing.T) {
	raw, err := os.ReadFile("testdata/mikan_bangumi.html")
	if err != nil {
		t.Fatal(err)
	}
	items := parseMikanPage(string(raw), "https://mikanani.me")
	if len(items) < 3 {
		t.Fatalf("only %d items", len(items))
	}
	first := items[0]
	if first.Subgroup != "LoliHouse" || first.Infohash != "fe3690043c5de004ffa85101b1571c9b8c9d5a8d" {
		t.Errorf("first = %+v", first)
	}
	if first.TorrentURL != "https://mikanani.me/Download/20261215/fe3690043c5de004ffa85101b1571c9b8c9d5a8d.torrent" {
		t.Errorf("torrent = %s", first.TorrentURL)
	}
	if first.SizeBytes < 900<<20 || first.PublishedAt.IsZero() || first.Magnet == "" {
		t.Errorf("size/date/magnet = %d %v %q", first.SizeBytes, first.PublishedAt, first.Magnet)
	}
	var sawRaw bool
	for _, it := range items {
		if it.Subgroup == "生肉/不明字幕" {
			sawRaw = true
		}
	}
	if !sawRaw {
		t.Errorf("second subgroup name not parsed: %+v", items[len(items)-1])
	}
}

func TestParseMikanRSS(t *testing.T) {
	raw, err := os.ReadFile("testdata/mikan.rss")
	if err != nil {
		t.Fatal(err)
	}
	items, err := ParseRSS(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].Infohash != "fe3690043c5de004ffa85101b1571c9b8c9d5a8d" || items[0].TorrentURL == "" || items[0].SizeBytes != 974231936 || items[0].PublishedAt.IsZero() {
		t.Fatalf("items = %+v", items)
	}
}

func TestParseMikanSearch(t *testing.T) {
	raw, err := os.ReadFile("testdata/mikan_search.html")
	if err != nil {
		t.Fatal(err)
	}
	hits := parseMikanSearch(string(raw), "https://mikanani.me")
	if len(hits) != 1 || hits[0].MikanID != 4119 || hits[0].Title != "PSYREN -决战游戏-" {
		t.Fatalf("hits = %+v", hits)
	}
	if want := "https://mikanani.me/images/Bangumi/202610/2fe3f9ae.jpg?width=400&height=400&format=webp"; hits[0].Cover != want {
		t.Fatalf("海报 = %q，应为 %q", hits[0].Cover, want)
	}
}

// 媒体库直接搜蜜柑：点结果后靠蜜柑番剧页上的「Bangumi番组计划链接」找到 bgm 条目补海报、简介和章节。
func TestParseMikanBgmLink(t *testing.T) {
	raw, err := os.ReadFile("testdata/mikan_bangumi_info.html")
	if err != nil {
		t.Fatal(err)
	}
	if id := parseMikanBgmID(string(raw)); id != 525565 {
		t.Fatalf("bgm 条目 = %d，应为 525565", id)
	}
	if id := parseMikanBgmID(`<p class="bangumi-info">官方网站：<br /></p>`); id != 0 {
		t.Fatalf("页面上没有 bgm 链接时应为 0，得到 %d", id)
	}
}

// 图片中转只放行当前蜜柑域名下的海报，不能被当成通用代理。
func TestMikanOwnsImage(t *testing.T) {
	m := NewMikan(nil, nil, func() string { return "mikanime.tv" })
	cases := map[string]bool{
		"https://mikanime.tv/images/Bangumi/202601/0f561b69.jpg?width=400": true,
		"https://mikanani.me/images/Bangumi/202601/0f561b69.jpg":           false, // 不是当前设置的域名
		"https://mikanime.tv/Home/Bangumi/3849":                            false, // 不是图片
		"http://mikanime.tv/images/Bangumi/a.jpg":                          false,
		"https://evil.example/images/a.jpg":                                false,
	}
	for raw, want := range cases {
		if got := m.OwnsImage(raw); got != want {
			t.Errorf("OwnsImage(%q) = %v，应为 %v", raw, got, want)
		}
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("不该读到这里") }

// 蜜柑搜索页 1–2 MB、经代理要传一两分钟，番剧列表只在最前面十几 KB：读到种子表格就停。
func TestReadUntilStopsAtMarker(t *testing.T) {
	r := io.MultiReader(strings.NewReader(`<ul class="an-ul"><li>番剧</li></ul><div class="episode-table">`), failingReader{})
	raw, err := readUntil(r, 1<<20, []byte(`class="episode-table"`))
	if err != nil {
		t.Fatalf("读到标记后还在往下读：%v", err)
	}
	if !strings.Contains(string(raw), "番剧") {
		t.Fatalf("raw = %q", raw)
	}
	// 没有标记时读到上限为止
	raw, err = readUntil(strings.NewReader(strings.Repeat("x", 100)), 40, []byte("STOP"))
	if err != nil || len(raw) < 40 {
		t.Fatalf("上限：%d %v", len(raw), err)
	}
}

// 有些站把个人密钥写在 RSS 地址的路径里：报错会进日志、状态面板和作品的提示，只留域名。
func TestFeedErrorsHideAddress(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	status := netx.NewStatusBoard()
	feed := srv.URL + "/rss/my-secret-key"
	_, err := NewRSS(netx.NewHub(), status).Fetch(context.Background(), feed)
	if err == nil || strings.Contains(err.Error(), "my-secret-key") || !strings.Contains(err.Error(), "HTTP 404") {
		t.Errorf("报错 = %v", err)
	}
	srv.Close()
	_, err = NewRSS(netx.NewHub(), status).Fetch(context.Background(), feed)
	if err == nil || strings.Contains(err.Error(), "my-secret-key") {
		t.Errorf("报错 = %v", err)
	}
	if st := status.All(); len(st) != 1 || strings.Contains(st[0].Error, "my-secret-key") {
		t.Errorf("状态面板 = %+v", st)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = NewRSS(netx.NewHub(), status).Fetch(ctx, feed); !errors.Is(err, context.Canceled) {
		t.Errorf("取消了的请求要认得出来：%v", err)
	}
}
