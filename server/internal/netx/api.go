package netx

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// DoAPI 给要带密钥的模型接口用：内网地址直连，其余走全局代理；不限总时长；
// 不跟随跳转，免得密钥被带到别的网站。
func (h *Hub) DoAPI(req *http.Request) (*http.Response, error) {
	if isLAN(req.URL.Hostname()) {
		return h.lan.Do(req)
	}
	h.mu.RLock()
	c := *h.long
	h.mu.RUnlock()
	c.CheckRedirect = stayHere
	return h.traced(&c, req)
}

func stayHere(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func newLANClient() *http.Client {
	tr := baseTransport()
	tr.ResponseHeaderTimeout = 5 * time.Minute // 本地模型要先加载，头一次可能很久才有回应
	return &http.Client{Transport: tr, CheckRedirect: stayHere}
}

var tailscale = netip.MustParsePrefix("100.64.0.0/10")

func isLAN(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		a, _ := netip.AddrFromSlice(ip)
		a = a.Unmap()
		return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || tailscale.Contains(a)
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if !strings.Contains(host, ".") { // localhost、同一个 Docker 网络里的服务名
		return true
	}
	for _, s := range []string{".localhost", ".local", ".lan", ".internal"} {
		if strings.HasSuffix(host, s) {
			return true
		}
	}
	return false
}
