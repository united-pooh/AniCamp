package logx

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestLogger(t *testing.T) (*slog.Logger, *Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := New(Options{Dir: dir, Console: &bytes.Buffer{}, Level: slog.LevelDebug})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return slog.New(st.Handler()), st, dir
}

func TestRedactScrubsSecrets(t *testing.T) {
	cases := map[string]string{
		`Get "https://api.themoviedb.org/3/tv/1?api_key=abcd1234&language=zh"`: "api_key=***",
		`proxy http://user:p%40ss@host.docker.internal:7890 failed`:            "user:***@host.docker.internal",
		`Authorization: Bearer abc.def.ghi`:                                    "Bearer ***",
		`login token=xyz password=hunter2 ok`:                                  "token=***",
		`https://pt.example/rss?passkey=pk12345&cat=1`:                         "passkey=***&cat=1",
		`{"password":"hunter2","ok":true}`:                                     `"password":"***","ok":true`,
		`https://pt.example/rss?rsskey=pk12345`:                                "rsskey=***",
		`https://pt.example/rss?authkey=pk12345&torrent_pass=pk12345`:          "authkey=***&torrent_pass=***",
	}
	for in, want := range cases {
		got := Redact(in)
		if !strings.Contains(got, want) {
			t.Errorf("Redact(%q) = %q，应含 %q", in, got, want)
		}
		for _, leak := range []string{"abcd1234", "p%40ss", "abc.def.ghi", "xyz", "hunter2", "pk12345"} {
			if strings.Contains(got, leak) {
				t.Errorf("Redact(%q) 仍泄露 %q：%q", in, leak, got)
			}
		}
	}
	if got := Redact("元数据同步完成：114 部放送中作品"); got != "元数据同步完成：114 部放送中作品" {
		t.Errorf("正常文本被改动：%q", got)
	}
}

// 种子和 RSS 链接的路径里也可能带个人密钥，对外的报错只留域名。
func TestRedactLinks(t *testing.T) {
	got := RedactLinks(`Get "https://pt.example/rss/pk12345/feed?x=1": 超时；magnet:?xt=urn:btih:pk12345&tr=y 打不开，见 https://pt.example；https://pt.example/pk12345：HTTP 404`)
	want := `Get "https://pt.example/…": 超时；magnet:… 打不开，见 https://pt.example；https://pt.example/…：HTTP 404`
	if got != want {
		t.Errorf("得到 %q，应为 %q", got, want)
	}
}

func TestSensitiveAttrKeysAndErrorsAreRedacted(t *testing.T) {
	lg, st, dir := newTestLogger(t)
	lg.Info("绑定账号", "username", "yuzu", "password", "Atri.114514", "bgmToken", "tok123", "api_key", "k")
	lg.Warn("请求失败", "err", errors.New(`Get "https://x/y?token=SECRET9": timeout`))
	lg.Info("嵌套", slog.Group("proxy", slog.String("url", "http://u:pw@h:1"), slog.String("secret", "s3")))

	entries := st.Entries(Query{})
	var all strings.Builder
	for _, e := range entries {
		all.WriteString(e.Msg)
		for _, a := range e.Attrs {
			all.WriteString(" " + a.K + "=" + a.V)
		}
		all.WriteString("\n")
	}
	_ = st.Close()
	raw, _ := os.ReadFile(filepath.Join(dir, "anicamp.log"))
	for name, text := range map[string]string{"内存缓冲": all.String(), "日志文件": string(raw)} {
		for _, leak := range []string{"Atri.114514", "tok123", "SECRET9", "pw@", "s3"} {
			if strings.Contains(text, leak) {
				t.Errorf("%s泄露了 %q：\n%s", name, leak, text)
			}
		}
		if !strings.Contains(text, "yuzu") {
			t.Errorf("%s 里普通字段 username 丢了：\n%s", name, text)
		}
	}
}

func TestRingBufferKeepsNewestAndQueryFilters(t *testing.T) {
	dir := t.TempDir()
	st, err := New(Options{Dir: dir, Console: &bytes.Buffer{}, Level: slog.LevelDebug, Capacity: 5})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	lg := slog.New(st.Handler())
	for i := 0; i < 8; i++ {
		lg.Info("条目", "i", i)
	}
	lg.Error("出错了", "mod", "tracker")
	got := st.Entries(Query{})
	if len(got) != 5 {
		t.Fatalf("缓冲应只留最新 5 条，实际 %d", len(got))
	}
	if got[len(got)-1].Msg != "出错了" || got[len(got)-1].Mod != "tracker" {
		t.Fatalf("最后一条 = %+v", got[len(got)-1])
	}
	if errs := st.Entries(Query{MinLevel: slog.LevelError}); len(errs) != 1 {
		t.Fatalf("只看 ERROR 应 1 条，实际 %d", len(errs))
	}
	if found := st.Entries(Query{Text: "出错"}); len(found) != 1 {
		t.Fatalf("关键词过滤 = %d", len(found))
	}
	if found := st.Entries(Query{Mod: "tracker"}); len(found) != 1 || found[0].Mod != "tracker" {
		t.Fatalf("按模块过滤 = %+v", found)
	}
	since := got[2].Seq
	if after := st.Entries(Query{Since: since}); len(after) != 2 || after[0].Seq <= since {
		t.Fatalf("Since 过滤结果 = %+v", after)
	}
}

func TestSubscribeReceivesNewEntries(t *testing.T) {
	lg, st, _ := newTestLogger(t)
	ch, cancel := st.Subscribe()
	defer cancel()
	lg.Warn("实时一条")
	select {
	case e := <-ch:
		if e.Msg != "实时一条" || e.Level != "WARN" {
			t.Fatalf("收到 %+v", e)
		}
	case <-time.After(time.Second):
		t.Fatal("订阅者没收到新日志")
	}
}

func TestFileRotationAndExportOrder(t *testing.T) {
	dir := t.TempDir()
	st, err := New(Options{Dir: dir, Console: &bytes.Buffer{}, Level: slog.LevelInfo, MaxSizeMB: 1, MaxBackups: 3})
	if err != nil {
		t.Fatal(err)
	}
	lg := slog.New(st.Handler())
	pad := strings.Repeat("x", 4000)
	for i := 0; i < 600; i++ { // 约 2.4MB，会滚出旧文件
		lg.Info("第"+time.Duration(i).String(), "pad", pad)
	}
	lg.Info("最后一条")
	_ = st.Close()
	files, _ := filepath.Glob(filepath.Join(dir, "anicamp*.log"))
	if len(files) < 2 {
		t.Fatalf("应滚出旧文件，实际 %v", files)
	}
	var out bytes.Buffer
	if err := st.Export(&out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if !strings.HasSuffix(strings.TrimSpace(text), "最后一条") {
		t.Fatalf("导出应按时间从旧到新，最后一条在末尾")
	}
	if first := strings.Index(text, "msg=第0s"); first < 0 {
		t.Fatalf("滚出去的旧文件没进导出（最早一条丢了）")
	}
}
