// Package llm 调用用户自己配的模型接口：OpenAI 兼容和 Anthropic 两种，都用流式。
// 协议处理的要点取自 paw（internal/capability/model），只留助手用得到的部分。
package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/netx"
)

// 接口类型
const (
	OpenAI    = "openai"
	Anthropic = "anthropic"
)

type Config struct {
	Kind    string `json:"kind"`
	BaseURL string `json:"baseUrl"`
	APIKey  string `json:"apiKey"`
	Model   string `json:"model"`
}

// Validate 检查能不能拿去发请求。API Key 可以空着，本地模型常常不要。
func (c Config) Validate() error {
	if c.Kind != OpenAI && c.Kind != Anthropic {
		return errors.New("接口类型不对")
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("地址要带协议，例如 https://api.openai.com/v1")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("地址里不要带账号密码，也不要带 ? 和 # 后面的部分")
	}
	if c.Model == "" {
		return errors.New("模型名没有填")
	}
	return nil
}

type Role string

const (
	User      Role = "user"
	Assistant Role = "assistant"
)

type Message struct {
	Role    Role
	Text    string
	Calls   []ToolCall   // 只有 Assistant
	Results []ToolResult // 只有 User

	reasoning string            // OpenAI 兼容接口的 reasoning_content，部分模型要求工具调用时原样带回
	blocks    []json.RawMessage // Anthropic 原样的内容块，思考内容带签名，不能改
	origin    string            // blocks 来自哪个地址；换了接口就不能再发
}

type ToolCall struct {
	ID    string
	Name  string
	Input json.RawMessage // 一定是完整的 JSON 对象
	Bad   bool            // 模型给的参数不是完整的 JSON，不能执行
}

type ToolResult struct {
	CallID  string
	Text    string
	IsError bool
}

type Tool struct {
	Name        string
	Description string
	Schema      json.RawMessage
}

type Request struct {
	System   string
	Messages []Message
	Tools    []Tool
}

var (
	ErrTooLong   = errors.New("这段对话太长了，请开始新对话")
	ErrTruncated = errors.New("回答太长，被截断了")
	ErrRefused   = errors.New("模型拒绝回答")
	ErrIdle      = errors.New("模型太久没有回应")
	errBroken    = errors.New("回答到一半断开了")
)

type Client struct {
	do    func(*http.Request) (*http.Response, error)
	idle  time.Duration   // 多久收不到新内容就放弃
	waits []time.Duration // 每次重试前等多久
}

func New(hub *netx.Hub) *Client {
	return &Client{do: hub.DoAPI, idle: 3 * time.Minute, waits: []time.Duration{2 * time.Second, 8 * time.Second}}
}

// Stream 发一次请求，边收边把文字交给 onText，收完返回整条回答。
// 出错时也返回已经收到的文字，工具调用只在回答完整时才有。
func (c *Client) Stream(ctx context.Context, cfg Config, req Request, onText func(string)) (Message, error) {
	if err := cfg.Validate(); err != nil {
		return Message{}, err
	}
	p := protocol(newOpenAI(cfg, onText))
	if cfg.Kind == Anthropic {
		p = newAnthropic(cfg, onText)
	}
	body, err := json.Marshal(p.body(req))
	if err != nil {
		return Message{}, err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	resp, err := c.send(ctx, cfg, p, body)
	if err != nil {
		return Message{}, err
	}
	defer resp.Body.Close()

	watchdog := time.AfterFunc(c.idle, func() { cancel(ErrIdle) })
	defer watchdog.Stop()
	err = readEvents(resp.Body, func() { watchdog.Reset(c.idle) }, p.event)
	msg := p.message()
	if err != nil {
		msg.Calls, msg.blocks = nil, nil
		if cause := context.Cause(ctx); cause != nil {
			err = cause
		}
		return msg, clean(err, cfg)
	}
	return msg, nil
}

// protocol 是一次请求里跟接口类型有关的部分。
type protocol interface {
	url() string
	headers(h http.Header)
	body(req Request) any
	event(data []byte) (done bool, err error) // done 之后不再读
	message() Message
}

const maxLine = 8 << 20

// readEvents 逐条读 SSE 的 data，直到 p 说收完了。连接先断开就算没收完。
func readEvents(r io.Reader, alive func(), event func([]byte) (bool, error)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for sc.Scan() {
		alive()
		data, ok := bytes.CutPrefix(sc.Bytes(), []byte("data:"))
		if !ok {
			continue
		}
		if data = bytes.TrimSpace(data); len(data) == 0 {
			continue
		}
		if done, err := event(data); done || err != nil {
			return err
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("%w：%w", errBroken, err)
	}
	if _, err := event(nil); err != nil { // 有的接口不发结束标记，由各协议自己看收没收全
		return err
	}
	return nil
}

// ---- 发请求 ----

type APIError struct {
	Status int
	Msg    string
}

func (e *APIError) Error() string {
	head := fmt.Sprintf("模型接口返回 %d", e.Status)
	switch {
	case e.Status == 0: // 开始回答之后才报的错
		head = "模型接口出错了"
	case e.Status == http.StatusUnauthorized, e.Status == http.StatusForbidden:
		head = "API Key 不对，或没有权限"
	case e.Status == http.StatusNotFound:
		head = "地址或模型名不对"
	case e.Status == http.StatusTooManyRequests:
		head = "请求太频繁，或额度用完了"
	case e.Status >= 300 && e.Status < 400:
		head = "这个地址会跳转，请填跳转后的地址"
	case e.Status >= 500:
		head = fmt.Sprintf("模型接口出错了（%d）", e.Status)
	}
	if e.Msg == "" {
		return head
	}
	return head + "：" + e.Msg
}

func (c *Client) send(ctx context.Context, cfg Config, p protocol, body []byte) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.url(), bytes.NewReader(body))
		if err != nil {
			return nil, clean(err, cfg)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		p.headers(req.Header)
		resp, err := c.do(req)
		var after time.Duration
		if err == nil {
			if resp.StatusCode == http.StatusOK {
				return resp, nil
			}
			after = retryAfter(resp.Header.Get("Retry-After"))
			err = readError(resp)
		}
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		if attempt >= len(c.waits) || !retryable(err) || after > maxRetryAfter {
			return nil, clean(err, cfg)
		}
		wait := max(c.waits[attempt], after)
		logx.L("assistant").Debug("模型接口没成功，重试", "attempt", attempt+1, "err", clean(err, cfg))
		select {
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		case <-time.After(wait):
		}
	}
}

const maxRetryAfter = 30 * time.Second // 对方要求等更久就直接告诉用户，不让人干等

func retryAfter(v string) time.Duration {
	if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	return 0
}

func retryable(err error) bool {
	var api *APIError
	if errors.As(err, &api) {
		switch api.Status {
		case http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests:
			return true
		}
		return api.Status >= 500
	}
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET)
}

func readError(resp *http.Response) error {
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return apiError(resp.StatusCode, raw)
}

// apiError 从报错内容里取出那句话；是「对话太长」就换成 ErrTooLong。
func apiError(status int, raw []byte) error {
	msg := errorText(raw)
	low := strings.ToLower(string(raw))
	for _, sign := range []string{"context_length_exceeded", "prompt is too long", "maximum context length", "context window", "exceeds the available context"} {
		if status < 500 && strings.Contains(low, sign) {
			return ErrTooLong
		}
	}
	if status == http.StatusRequestEntityTooLarge {
		return ErrTooLong
	}
	return &APIError{Status: status, Msg: msg}
}

// errorText 认得 {"error":{"message":…}}、{"error":"…"}、{"message":…}；都不是就用原文（网页除外）。
func errorText(raw []byte) string {
	var body struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	if json.Unmarshal(raw, &body) != nil {
		s := strings.TrimSpace(string(raw))
		if strings.HasPrefix(s, "<") {
			return ""
		}
		return s
	}
	var inner struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body.Error, &inner) == nil && inner.Message != "" {
		return inner.Message
	}
	var s string
	if json.Unmarshal(body.Error, &s) == nil && s != "" {
		return s
	}
	return body.Message
}

// clean 抹掉报错里的 API Key 和其它密钥：有的接口会把收到的 Key 原样写进报错。
func clean(err error, cfg Config) error {
	for _, keep := range []error{ErrTooLong, ErrTruncated, ErrRefused, ErrIdle, context.Canceled} {
		if errors.Is(err, keep) {
			return keep
		}
	}
	msg := err.Error()
	if len(cfg.APIKey) > 3 {
		msg = strings.ReplaceAll(msg, cfg.APIKey, "***")
	}
	msg = logx.Redact(strings.Join(strings.Fields(msg), " "))
	if utf8.RuneCountInString(msg) > 300 {
		msg = string([]rune(msg)[:300]) + "…"
	}
	return errors.New(msg)
}

// endpoint 把用户填的地址补成完整的接口地址，已经写全的不动。
func endpoint(base, path string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if strings.HasSuffix(base, path) {
		return base
	}
	return base + path
}
