package downloader

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// 登录被拒、断线、没有这个任务是三回事：只有最后一种才说明任务没了。
func TestQBitTellsWhyItGotNoAnswer(t *testing.T) {
	serve := func(h http.HandlerFunc) string {
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		return srv.URL
	}
	closed := httptest.NewServer(nil)
	closed.Close()
	for name, c := range map[string]struct {
		url                string
		login, unreachable bool
		reason             string
	}{
		"密码不对":   {serve(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("Fails.")) }), true, true, "qBittorrent 登录失败：HTTP 200 Fails."},
		"IP 被封":  {serve(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "banned", 403) }), true, true, "qBittorrent 登录失败：HTTP 403 banned"},
		"反代后面没开": {serve(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "bad gateway", 502) }), false, false, "qBittorrent 登录接口：HTTP 502 bad gateway"},
		"没开":     {closed.URL, false, true, "连接被拒绝"},
	} {
		_, err := NewQBit(c.url, "u", "p").Get(t.Context(), "aaaa")
		if err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("%s：%v", name, err)
			continue
		}
		if errors.Is(err, ErrLogin) != c.login || Unreachable(err) != c.unreachable || Reason(err) != c.reason {
			t.Errorf("%s：登录问题 %v、连不上 %v、%q", name, errors.Is(err, ErrLogin), Unreachable(err), Reason(err))
		}
	}

	// 有的代理会把不存在的域名也解析出来，这里不真去查
	lookup := &url.Error{Op: "Post", URL: "http://qb:8080", Err: &net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "qb"}}}
	if !Unreachable(lookup) || Reason(lookup) != "找不到主机 qb" {
		t.Errorf("主机名不对：%q", Reason(lookup))
	}

	slow := NewAria2(serve(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // 读完才发现得了对方断开
		<-r.Context().Done()
	}), "")
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := slow.Get(ctx, "gid"); !Unreachable(err) || Reason(err) != "超时没有回应" {
		t.Errorf("超时：%v", err)
	}
}
