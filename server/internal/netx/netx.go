// Package netx 管 AniCamp 对外发请求用的 HTTP 客户端（D28）。
//
// 两类客户端：
//   - 数据源客户端：蜜柑 / 自定义 RSS / bgm / TMDB / AniList / AniSkip / bangumi-data，
//     配置了代理时一律走代理，代理不可达直接报错，不退回直连。
//   - 下载器客户端：qB / aria2 永远直连，也不读系统代理环境变量。
package netx

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/trace"
)

// Proxy 是设置页「网络与代理」里配置的全局代理。
type Proxy struct {
	URL      string `json:"url"` // http://host:port、https://host:port、socks5://host:port；空 = 不用代理
	Username string `json:"username"`
	Password string `json:"password"`
}

func (p Proxy) Enabled() bool { return strings.TrimSpace(p.URL) != "" }

// Parse 校验代理地址并带上账号密码。
func (p Proxy) Parse() (*url.URL, error) {
	raw := strings.TrimSpace(p.URL)
	if raw == "" {
		return nil, nil
	}
	if !strings.Contains(raw, "://") {
		return nil, fmt.Errorf("代理地址要带协议，例如 http://127.0.0.1:7890 或 socks5://127.0.0.1:7891")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("代理地址无效：%w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, fmt.Errorf("不支持的代理协议 %q，只支持 HTTP / HTTPS / SOCKS5", u.Scheme)
	}
	if u.Host == "" {
		return nil, errors.New("代理地址缺少主机和端口")
	}
	if p.Username != "" {
		u.User = url.UserPassword(p.Username, p.Password)
	}
	return u, nil
}

func baseTransport() *http.Transport {
	return &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
	}
}

// Direct 返回不走任何代理（包括环境变量）的客户端，给下载器用。
func Direct(timeout time.Duration) *http.Client {
	return &http.Client{Transport: baseTransport(), Timeout: timeout}
}

// Hub 持有当前的数据源客户端；改了代理设置后整体换掉。
type Hub struct {
	mu     sync.RWMutex
	proxy  Proxy
	client *http.Client
	long   *http.Client // 同一条线路，没有总时限
	lan    *http.Client // 内网直连，不受代理设置影响
}

func NewHub() *Hub {
	h := &Hub{lan: newLANClient()}
	_ = h.SetProxy(Proxy{})
	return h
}

// SetProxy 换代理。地址无效时保持原状并返回错误。
func (h *Hub) SetProxy(p Proxy) error {
	u, err := p.Parse()
	if err != nil {
		return err
	}
	tr := baseTransport()
	if u != nil {
		tr.Proxy = http.ProxyURL(u)
	}
	h.mu.Lock()
	h.proxy = p
	h.client = &http.Client{Transport: tr, Timeout: 90 * time.Second}
	h.long = &http.Client{Transport: tr}
	h.mu.Unlock()
	return nil
}

// Client 返回数据源客户端。
func (h *Hub) Client() *http.Client {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.client
}

func (h *Hub) Proxy() Proxy {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.proxy
}

// Do 发请求；配置了代理时把错误标成「经代理」，方便用户判断是代理还是源站的问题。
func (h *Hub) Do(req *http.Request) (*http.Response, error) {
	return h.traced(h.Client(), req)
}

// DoLong 同 Do，但不限总时长，给几百 MB 的下载用；调用方自己负责发现卡住并取消。
func (h *Hub) DoLong(req *http.Request) (*http.Response, error) {
	h.mu.RLock()
	c := h.long
	h.mu.RUnlock()
	return h.traced(c, req)
}

func (h *Hub) traced(c *http.Client, req *http.Request) (*http.Response, error) {
	_, span := trace.Start(req.Context(), "外部 "+req.URL.Host+traceRoute(req.URL.Path))
	resp, err := h.do(c, req)
	if err != nil {
		span.Set("err", err.Error())
		span.Finish()
		return nil, err
	}
	if span != nil {
		span.Set("headerAt", time.Now().UnixMicro())
		resp.Body = &tracedBody{resp.Body, span}
	}
	return resp, nil
}

// tracedBody 读完响应体才算这次请求结束。
type tracedBody struct {
	io.ReadCloser
	span *trace.Span
}

func (b *tracedBody) Close() error {
	defer b.span.Finish()
	return b.ReadCloser.Close()
}

var reTraceID = regexp.MustCompile(`/([0-9a-f]{8,}[^/]*|\d+)`)

// traceRoute 去掉路径里的编号，同一种请求才能聚合到一起。
func traceRoute(path string) string {
	if !trace.Enabled() {
		return ""
	}
	return reTraceID.ReplaceAllString(path, "/:id")
}

func (h *Hub) do(c *http.Client, req *http.Request) (*http.Response, error) {
	var resp *http.Response
	var err error
	for attempt := 0; ; attempt++ {
		resp, err = c.Do(req)
		if err == nil || attempt >= len(retryWait) || !retryable(req, err) {
			break
		}
		logx.L("netx").Debug("连接被掐断，重试", "host", req.URL.Host, "attempt", attempt+1, "err", err)
		select {
		case <-req.Context().Done():
			return nil, err
		case <-time.After(retryWait[attempt]):
		}
	}
	if err != nil && h.Proxy().Enabled() {
		return nil, fmt.Errorf("经代理访问 %s 失败：%w", req.URL.Host, err)
	}
	return resp, err
}

// 代理节点偶尔会直接掐断连接（客户端看到 EOF / reset）；幂等请求等一下再试，最多两次。
var retryWait = []time.Duration{400 * time.Millisecond, 1200 * time.Millisecond}

func retryable(req *http.Request, err error) bool {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		return false
	}
	if req.Body != nil && req.Body != http.NoBody {
		return false
	}
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET)
}
