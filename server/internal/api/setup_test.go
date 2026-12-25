package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/store"
)

func (e *env) step(t *testing.T) string {
	t.Helper()
	_, raw := e.do(t, "GET", "/api/v1/auth/me", nil, "")
	var got struct{ SetupStep string }
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	return got.SetupStep
}

func TestSetupStepsAdvanceOnce(t *testing.T) {
	e := newEnv(t)
	if got := e.step(t); got != "" {
		t.Fatalf("没有进度的旧库应算已完成，得到 %q", got)
	}
	_ = e.st.SetSetting(setupStepKey, setupProxy)
	next := func(step, want string) {
		t.Helper()
		e.send(t, "POST", "/api/v1/setup/next", `{"step":"`+step+`"}`, http.StatusOK)
		if got := e.step(t); got != want {
			t.Fatalf("做完 %s 后是 %q，want %q", step, got, want)
		}
	}
	next(setupDownloader, setupProxy) // 还没到这一步
	next(setupProxy, setupDownloader)
	next(setupProxy, setupDownloader) // 连点
	next(setupDownloader, "")
	next(setupDownloader, "")
}

func TestFirstAdminIsCreatedOnce(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, name := range []string{"a", "b"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = st.CreateFirstAdmin(name, "secret1", map[string]string{setupStepKey: setupProxy})
		}()
	}
	wg.Wait()
	if n, _ := st.CountUsers(); n != 1 || (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("用户数 %d，错误 %v", n, errs)
	}
	if v, _ := st.GetSetting(setupStepKey); v != setupProxy {
		t.Fatalf("进度没一起写入：%q", v)
	}
}

func TestArchiveDirMustBeWritable(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "archive")
	if err := ensureWritable(dir); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("试写的文件没删掉：%v", left)
	}
	if os.Getuid() == 0 {
		t.Skip("root 不受权限限制")
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := ensureWritable(dir); err == nil {
		t.Fatal("没有写入权限时应该报错")
	}
}

// 改了地址还没保存，测的就该是新地址。
func TestDownloaderTestUsesGivenConnection(t *testing.T) {
	e := newEnv(t)
	qb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("v5.1.0"))
	}))
	defer qb.Close()
	test := func(body string) (ok bool, msg string) {
		t.Helper()
		resp, raw := e.do(t, "POST", "/api/v1/downloaders/test", strings.NewReader(body), "application/json")
		var got struct {
			OK    bool
			Error string
		}
		if err := json.Unmarshal(raw, &got); err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("%d %s", resp.StatusCode, raw)
		}
		return got.OK, got.Error
	}
	if ok, msg := test(`{"name":"qbittorrent","qbittorrent":{"url":"` + qb.URL + `"}}`); !ok {
		t.Fatalf("应该连得上：%s", msg)
	}
	if ok, msg := test(`{"name":"qbittorrent","qbittorrent":{"url":"127.0.0.1:8080"}}`); ok || !strings.Contains(msg, "协议") {
		t.Fatalf("缺协议的地址：ok=%v %q", ok, msg)
	}
	if ok, _ := test(`{"name":"qbittorrent"}`); ok {
		t.Fatal("没保存过又没带地址，不该成功")
	}
}
