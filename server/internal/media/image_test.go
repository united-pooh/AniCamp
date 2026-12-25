package media

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/netx"
)

func TestCardImage(t *testing.T) {
	const cover = "/pic/cover/l/55/e2/1_a.jpg"
	for _, x := range []struct {
		name, path, want string
		noSmall, down    bool
		asked            int
	}{
		{name: "bgm 封面取小图", path: cover, want: "/r/400" + cover, asked: 1},
		{name: "图床没有小图就退回原图", path: cover, want: cover, noSmall: true, asked: 2},
		{name: "连不上图床不试两遍", path: cover, down: true, asked: 0},
		{name: "别的图原样取", path: "/t/p/w780/a.jpg", want: "/t/p/w780/a.jpg", asked: 1},
	} {
		t.Run(x.name, func(t *testing.T) {
			asked := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked++
				if x.noSmall && strings.HasPrefix(r.URL.Path, "/r/") {
					http.NotFound(w, r)
					return
				}
				_, _ = w.Write([]byte(r.URL.Path))
			}))
			defer srv.Close()
			m := New(nil, netx.NewHub(), netx.NewStatusBoard(), t.TempDir(), func() string { return "" })
			m.bgmImg = srv.URL
			m.ExtraImage = func(string) bool { return true }
			if x.down {
				srv.Close()
			}
			p, err := m.CardImage(context.Background(), srv.URL+x.path)
			if asked != x.asked {
				t.Errorf("请求了 %d 次，应为 %d", asked, x.asked)
			}
			if x.down {
				if err == nil {
					t.Error("应报错")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if raw, _ := os.ReadFile(p); string(raw) != x.want {
				t.Errorf("取到 %q，应为 %q", raw, x.want)
			}
			m.PurgeImage(srv.URL + x.path)
			if fileExists(p) {
				t.Error("清缓存时小图也要清掉")
			}
		})
	}
}

// 提前下载：已有的跳过，图床没有的那张不影响后面的，连不上就整轮停下。
func TestPrefetchCards(t *testing.T) {
	asked := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked[r.URL.Path]++
		if strings.HasSuffix(r.URL.Path, "/gone.jpg") {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("x"))
	}))
	defer srv.Close()
	m := New(nil, netx.NewHub(), netx.NewStatusBoard(), t.TempDir(), func() string { return "" })
	m.bgmImg = srv.URL
	m.ExtraImage = func(u string) bool { return u != "" }
	cover := func(name string) string { return srv.URL + "/pic/cover/l/" + name }
	urls := []string{"", cover("a.jpg"), cover("gone.jpg"), cover("b.jpg")}
	if n := m.PrefetchCards(context.Background(), urls); n != 2 {
		t.Errorf("下了 %d 张，应为 2", n)
	}
	if n := m.PrefetchCards(context.Background(), urls); n != 0 || asked["/r/400/pic/cover/l/a.jpg"] != 1 {
		t.Errorf("已有的不该再下：%d %v", n, asked)
	}
	srv.Close()
	if n := m.PrefetchCards(context.Background(), []string{cover("c.jpg"), cover("d.jpg")}); n != 0 {
		t.Errorf("连不上时应停下，实际 %d", n)
	}
}
