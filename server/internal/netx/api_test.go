package netx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLANAddresses(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost": true, "127.0.0.1": true, "::1": true, "192.168.1.9": true, "10.0.0.3": true, "172.20.0.2": true,
		"100.100.1.1": true, "ollama": true, "nas.local": true, "box.lan": true,
		"api.openai.com": false, "8.8.8.8": false, "172.32.0.1": false, "local.example.com": false, "2606:4700::1": false,
	} {
		if got := isLAN(host); got != want {
			t.Errorf("isLAN(%q) = %v", host, got)
		}
	}
}

// 内网地址直连，外网地址走代理：代理收到的请求里不该有内网的。
func TestDoAPIRoutes(t *testing.T) {
	var viaProxy []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		viaProxy = append(viaProxy, r.URL.Host)
	}))
	defer proxy.Close()
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer local.Close()

	h := NewHub()
	if err := h.SetProxy(Proxy{URL: proxy.URL}); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{local.URL, "http://model.example.com/v1"} {
		req, _ := http.NewRequest(http.MethodPost, u, strings.NewReader("{}"))
		resp, err := h.DoAPI(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	if len(viaProxy) != 1 || viaProxy[0] != "model.example.com" {
		t.Fatalf("经代理的请求 = %v", viaProxy)
	}
}

// Go 跳转到别的域名时只去掉 Authorization，X-Api-Key 会照样带过去，所以干脆不跟随。
func TestDoAPIDoesNotFollowRedirects(t *testing.T) {
	leaked := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked = true }))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer srv.Close()
	req, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader("{}"))
	req.Header.Set("X-Api-Key", "k")
	resp, err := NewHub().DoAPI(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if leaked || resp.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("跟随了跳转：leaked=%v status=%d", leaked, resp.StatusCode)
	}
}
