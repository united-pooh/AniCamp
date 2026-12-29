package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/netx"
)

// fake 是假的模型服务：每次请求按顺序回一份准备好的内容，并记下收到的请求。
type fake struct {
	*httptest.Server
	bodies  []map[string]any
	headers []http.Header
	paths   []string
}

func serve(t *testing.T, replies ...any) *fake {
	t.Helper()
	f := &fake{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		f.bodies, f.headers, f.paths = append(f.bodies, body), append(f.headers, r.Header), append(f.paths, r.URL.Path)
		n := min(len(f.bodies), len(replies)) - 1
		switch x := replies[n].(type) {
		case string:
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, x)
		case func(http.ResponseWriter, *http.Request):
			x(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func status(code int, body string, header ...string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		for i := 0; i+1 < len(header); i += 2 {
			w.Header().Set(header[i], header[i+1])
		}
		w.WriteHeader(code)
		fmt.Fprint(w, body)
	}
}

func sse(chunks ...string) string {
	var b strings.Builder
	for _, c := range chunks {
		b.WriteString("event: x\ndata: " + c + "\n\n")
	}
	return b.String()
}

func client() *Client {
	c := New(netx.NewHub())
	c.waits = []time.Duration{time.Millisecond, time.Millisecond}
	return c
}

func (f *fake) cfg(kind string) Config {
	return Config{Kind: kind, BaseURL: f.URL + "/v1", APIKey: "sk-very-secret", Model: "m1"}
}

var ask = Request{System: "系统提示", Messages: []Message{{Role: User, Text: "你好"}},
	Tools: []Tool{{Name: "get_work", Description: "查看作品", Schema: json.RawMessage(`{"type":"object"}`)}}}

func stream(t *testing.T, f *fake, kind string, req Request) (Message, string, error) {
	t.Helper()
	var text strings.Builder
	m, err := client().Stream(t.Context(), f.cfg(kind), req, func(s string) { text.WriteString(s) })
	return m, text.String(), err
}

func dig(v any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[k]
		case int:
			l, _ := v.([]any)
			if k < 0 {
				k += len(l)
			}
			if k < 0 || k >= len(l) {
				return nil
			}
			v = l[k]
		}
	}
	return v
}

func want(t *testing.T, name string, got, want any) {
	t.Helper()
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Errorf("%s = %s，应为 %s", name, g, w)
	}
}

func TestOpenAIStream(t *testing.T) {
	f := serve(t, sse(
		`{"choices":[{"delta":{"role":"assistant","reasoning_content":"想一想"}}]}`,
		`{"choices":[{"delta":{"content":"先"}}]}`,
		`{"choices":[{"delta":{"content":"看看"}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"get_work","arguments":""}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"id\""}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":1,"id":"b","function":{"name":"list_gaps","arguments":"{}"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":":3}"}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`{"choices":[],"usage":{"total_tokens":3}}`,
		`[DONE]`,
	), sse(`{"choices":[{"delta":{"content":"好了"},"finish_reason":"stop"}]}`, `[DONE]`))
	m, text, err := stream(t, f, OpenAI, ask)
	if err != nil {
		t.Fatal(err)
	}
	want(t, "边收边给的文字", text, "先看看")
	want(t, "文字", m.Text, "先看看")
	want(t, "工具调用", m.Calls, []ToolCall{{ID: "a", Name: "get_work", Input: json.RawMessage(`{"id":3}`)}, {ID: "b", Name: "list_gaps", Input: json.RawMessage(`{}`)}})
	want(t, "路径", f.paths[0], "/v1/chat/completions")
	want(t, "鉴权", f.headers[0].Get("Authorization"), "Bearer sk-very-secret")
	want(t, "系统提示", dig(f.bodies[0], "messages", 0), map[string]string{"role": "system", "content": "系统提示"})
	want(t, "工具", dig(f.bodies[0], "tools", 0, "function", "name"), "get_work")

	next := ask
	next.Messages = append(append([]Message{}, ask.Messages...), m, Message{Role: User, Results: []ToolResult{{CallID: "a", Text: "结果"}, {CallID: "b", Text: "不行", IsError: true}}})
	if _, _, err := stream(t, f, OpenAI, next); err != nil {
		t.Fatal(err)
	}
	back := dig(f.bodies[1], "messages", 2)
	want(t, "带回去的参数", dig(back, "tool_calls", 0, "function", "arguments"), `{"id":3}`)
	want(t, "带回去的思考", dig(back, "reasoning_content"), "想一想")
	want(t, "工具结果", dig(f.bodies[1], "messages", 3), map[string]string{"role": "tool", "tool_call_id": "a", "content": "结果"})
	want(t, "工具报错", dig(f.bodies[1], "messages", 4, "content"), "出错：不行")
	want(t, "消息条数", len(f.bodies[1]["messages"].([]any)), 5)
}

// 有的接口不给 index，有的几个调用共用 index 0，有的连 id 都没有。
func TestOpenAIToolCallVariants(t *testing.T) {
	for name, chunks := range map[string][]string{
		"没有 index": {`{"id":"a","function":{"name":"x","arguments":"{}"}}`, `{"id":"b","function":{"name":"y","arguments":"{}"}}`},
		"共用 index": {`{"index":0,"id":"a","function":{"name":"x","arguments":"{}"}}`, `{"index":0,"id":"b","function":{"name":"y","arguments":"{}"}}`},
		"什么都没有":    {`{"function":{"name":"x","arguments":"{}"}}`, `{"function":{"name":"y","arguments":"{}"}}`},
	} {
		var parts []string
		for _, c := range chunks {
			parts = append(parts, `{"choices":[{"delta":{"tool_calls":[`+c+`]}}]}`)
		}
		f := serve(t, sse(append(parts, `{"choices":[{"delta":{},"finish_reason":"stop"}]}`)...))
		m, _, err := stream(t, f, OpenAI, ask)
		if err != nil || len(m.Calls) != 2 || m.Calls[0].Name != "x" || m.Calls[1].Name != "y" || m.Calls[0].ID == m.Calls[1].ID || m.Calls[1].ID == "" {
			t.Errorf("%s：%+v，%v", name, m.Calls, err)
		}
	}
}

const anthropicReply = `{"type":"message_start","message":{}}
{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}
{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":""}}
{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"SIG"}}
{"type":"content_block_stop","index":0}
{"type":"content_block_start","index":1,"content_block":{"type":"redacted_thinking","data":"XX"}}
{"type":"ping"}
{"type":"content_block_start","index":2,"content_block":{"type":"text","text":""}}
{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"先看"}}
{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"看"}}
{"type":"content_block_start","index":3,"content_block":{"type":"tool_use","id":"t1","name":"get_work","input":{}}}
{"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"{\"id\":"}}
{"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"3}"}}
{"type":"content_block_start","index":4,"content_block":{"type":"tool_use","id":"t2","name":"get_status","input":{}}}
{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{}}
{"type":"message_stop"}`

func TestAnthropicStream(t *testing.T) {
	f := serve(t, sse(strings.Split(anthropicReply, "\n")...))
	m, text, err := stream(t, f, Anthropic, ask)
	if err != nil {
		t.Fatal(err)
	}
	want(t, "边收边给的文字", text, "先看看")
	want(t, "工具调用", m.Calls, []ToolCall{{ID: "t1", Name: "get_work", Input: json.RawMessage(`{"id":3}`)}, {ID: "t2", Name: "get_status", Input: json.RawMessage(`{}`)}})
	want(t, "路径", f.paths[0], "/v1/messages")
	want(t, "鉴权", f.headers[0].Get("X-Api-Key"), "sk-very-secret")
	want(t, "缓存标记", dig(f.bodies[0], "messages", 0, "content", 0, "cache_control", "type"), "ephemeral")
	want(t, "没有填 thinking", f.bodies[0]["thinking"], nil)

	next := ask
	next.Messages = append(append([]Message{}, ask.Messages...), m,
		Message{Role: User, Results: []ToolResult{{CallID: "t1", Text: "结果"}, {CallID: "t2", Text: "不行", IsError: true}}},
		Message{Role: User, Text: "继续"})
	if _, _, err := stream(t, f, Anthropic, next); err != nil {
		t.Fatal(err)
	}
	msgs := f.bodies[1]["messages"]
	want(t, "带回去的回答", dig(msgs, 1, "content"), []any{
		map[string]any{"type": "thinking", "thinking": "", "signature": "SIG"},
		map[string]any{"type": "redacted_thinking", "data": "XX"},
		map[string]any{"type": "text", "text": "先看看"},
		map[string]any{"type": "tool_use", "id": "t1", "name": "get_work", "input": map[string]any{"id": 3}},
		map[string]any{"type": "tool_use", "id": "t2", "name": "get_status", "input": map[string]any{}},
	})
	want(t, "连着两条用户消息并成一条", len(msgs.([]any)), 3)
	want(t, "工具报错", dig(msgs, 2, "content", 1, "is_error"), true)
	want(t, "前面的内容没变", dig(f.bodies[1], "system"), dig(f.bodies[0], "system"))
	want(t, "前面的内容没变", dig(msgs, 0, "content", 0, "text"), "你好")

	other := f.cfg(Anthropic)
	other.BaseURL = f.URL // 换了接口，带签名的思考块不能再发
	if _, err := client().Stream(t.Context(), other, next, func(string) {}); err != nil {
		t.Fatal(err)
	}
	want(t, "换接口后的第一块", dig(f.bodies[2], "messages", 1, "content", 0, "type"), "text")
	want(t, "补出来的路径", f.paths[2], "/v1/messages")
}

func TestIncompleteReplies(t *testing.T) {
	call := `{"choices":[{"delta":{"content":"半","tool_calls":[{"index":0,"id":"a","function":{"name":"x","arguments":"{}"}}]}}]}`
	block := `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"半"}}`
	for _, c := range []struct {
		name, kind, reply string
		want              error
	}{
		{"截断", OpenAI, sse(call, `{"choices":[{"delta":{},"finish_reason":"length"}]}`, `[DONE]`), ErrTruncated},
		{"过滤", OpenAI, sse(call, `{"choices":[{"delta":{},"finish_reason":"content_filter"}]}`), ErrRefused},
		{"断开", OpenAI, sse(call), nil},
		{"没说为什么停", OpenAI, sse(call, `[DONE]`), nil},
		{"流里报错", OpenAI, sse(call, `{"error":{"message":"坏了"}}`), nil},
		{"截断", Anthropic, sse(block, `{"type":"message_delta","delta":{"stop_reason":"max_tokens"}}`, `{"type":"message_stop"}`), ErrTruncated},
		{"拒绝", Anthropic, sse(block, `{"type":"message_delta","delta":{"stop_reason":"refusal"}}`, `{"type":"message_stop"}`), ErrRefused},
		{"超上限", Anthropic, sse(block, `{"type":"message_delta","delta":{"stop_reason":"model_context_window_exceeded"}}`, `{"type":"message_stop"}`), ErrTooLong},
		{"断开", Anthropic, sse(block, `{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`), nil},
		{"流里报错", Anthropic, sse(block, `{"type":"error","error":{"type":"overloaded_error","message":"忙"}}`), nil},
	} {
		m, _, err := stream(t, serve(t, c.reply), c.kind, ask)
		if err == nil || c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s %s：err = %v", c.kind, c.name, err)
		}
		if m.Text != "半" || len(m.Calls) != 0 {
			t.Errorf("%s %s：没收完的回答要留下文字、丢掉工具调用，实际 %+v", c.kind, c.name, m)
		}
	}
}

func TestBadToolArguments(t *testing.T) {
	for raw, want := range map[string]string{
		`{"a":1}`:           `{"a":1}`,
		``:                  `{}`,
		"{\"a\":\"x\ny\"}":  `{"a":"x\ny"}`,
		`{"a":"C:\dir\u1"}`: `{"a":"C:\\dir\\u1"}`,
		`{"a":"\u4e00\""}`:  `{"a":"\u4e00\""}`,
		`{"a":1`:            "",
		`[1]`:               "",
		`null`:              "",
	} {
		c := newCall("i", "n", []byte(raw))
		if want == "" {
			if !c.Bad || string(c.Input) != "{}" {
				t.Errorf("%q 应该标成 Bad：%+v", raw, c)
			}
			continue
		}
		if c.Bad || string(c.Input) != want {
			t.Errorf("%q → %s，应为 %s", raw, c.Input, want)
		}
	}
}

func TestErrorsAndRetry(t *testing.T) {
	ok := sse(`{"choices":[{"delta":{"content":"好"},"finish_reason":"stop"}]}`)
	for _, c := range []struct {
		name    string
		replies []any
		calls   int
		want    string
	}{
		{"服务出错会重试", []any{status(503, ""), status(429, ""), ok}, 3, ""},
		{"连接被掐断会重试", []any{func(w http.ResponseWriter, _ *http.Request) {
			c, _, _ := w.(http.Hijacker).Hijack()
			c.Close()
		}, ok}, 2, ""},
		{"最多三次", []any{status(500, `{"error":"炸了"}`)}, 3, "模型接口出错了（500）：炸了"},
		{"要等太久就不等", []any{status(429, "", "Retry-After", "600")}, 1, "请求太频繁，或额度用完了"},
		{"密钥不对不重试", []any{status(401, `{"error":{"message":"bad key sk-very-secret"}}`)}, 1, "API Key 不对，或没有权限：bad key ***"},
		{"网页报错不照抄", []any{status(404, `<html>nginx</html>`)}, 1, "地址或模型名不对"},
		{"太长", []any{status(400, `{"error":{"message":"This model's maximum context length is 8192 tokens"}}`)}, 1, ErrTooLong.Error()},
		{"太长", []any{status(413, ``)}, 1, ErrTooLong.Error()},
	} {
		f := serve(t, c.replies...)
		_, _, err := stream(t, f, OpenAI, ask)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.want || len(f.bodies) != c.calls {
			t.Errorf("%s：%q，请求 %d 次；应为 %q，%d 次", c.name, got, len(f.bodies), c.want, c.calls)
		}
	}
}

func TestIdleAndStop(t *testing.T) {
	hang := func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, sse(`{"choices":[{"delta":{"content":"半"}}]}`))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}
	c := client()
	c.idle = 50 * time.Millisecond
	m, err := c.Stream(t.Context(), serve(t, hang).cfg(OpenAI), ask, func(string) {})
	if !errors.Is(err, ErrIdle) || m.Text != "半" {
		t.Fatalf("卡住：%+v，%v", m, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	m, err = client().Stream(ctx, serve(t, hang).cfg(OpenAI), ask, func(string) { cancel() })
	if !errors.Is(err, context.Canceled) || m.Text != "半" {
		t.Fatalf("停止：%+v，%v", m, err)
	}
}

func TestValidate(t *testing.T) {
	for _, c := range []Config{{}, {Kind: "x", BaseURL: "https://a", Model: "m"}, {Kind: OpenAI, BaseURL: "a.com", Model: "m"}, {Kind: OpenAI, BaseURL: "file:///etc", Model: "m"}, {Kind: OpenAI, BaseURL: "https://a"}, {Kind: OpenAI, BaseURL: "https://u:p@a", Model: "m"}, {Kind: OpenAI, BaseURL: "https://a?key=1", Model: "m"}} {
		if c.Validate() == nil {
			t.Errorf("%+v 应该不合格", c)
		}
	}
}
