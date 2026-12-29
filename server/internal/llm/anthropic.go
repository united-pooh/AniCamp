package llm

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// 思考也算在里面，给少了会断在半路；再大有的旧模型不收。
const anthropicMaxTokens = 32000

type anthropic struct {
	cfg    Config
	onText func(string)
	blocks []*anthropicBlock
	stop   string
}

// anthropicBlock 保留接口返回的全部字段：思考块要原样带回去，少一个字段都会被拒绝。
type anthropicBlock struct {
	kind   string
	fields map[string]any
	buf    map[string]*strings.Builder // 分段到达的文字、思考、签名
	input  strings.Builder
}

func newAnthropic(cfg Config, onText func(string)) *anthropic {
	return &anthropic{cfg: cfg, onText: onText}
}

func (a *anthropic) url() string {
	base := strings.TrimRight(strings.TrimSpace(a.cfg.BaseURL), "/")
	if strings.HasSuffix(base, "/v1") || strings.HasSuffix(base, "/messages") {
		return endpoint(base, "/messages")
	}
	return base + "/v1/messages"
}

func (a *anthropic) headers(h http.Header) {
	h.Set("Anthropic-Version", "2023-06-01")
	if a.cfg.APIKey != "" {
		h.Set("X-Api-Key", a.cfg.APIKey)
	}
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content []any  `json:"content"`
}

// body 只往后追加，不改前面的内容：新模型会核对思考块之前的系统提示、工具和消息有没有变。
// thinking 不填，新模型默认会思考，旧模型和第三方接口也不会因为不认识而报错。
func (a *anthropic) body(req Request) any {
	cache := map[string]string{"type": "ephemeral"}
	msgs := []anthropicMessage{}
	for _, m := range req.Messages {
		content := []any{}
		switch {
		case len(m.blocks) > 0 && m.origin == a.cfg.BaseURL:
			for _, b := range m.blocks {
				content = append(content, b)
			}
		default:
			for _, r := range m.Results {
				b := map[string]any{"type": "tool_result", "tool_use_id": r.CallID, "content": r.Text}
				if r.IsError {
					b["is_error"] = true
				}
				content = append(content, b)
			}
			if strings.TrimSpace(m.Text) != "" {
				content = append(content, map[string]any{"type": "text", "text": m.Text})
			}
			for _, c := range m.Calls {
				content = append(content, map[string]any{"type": "tool_use", "id": c.ID, "name": c.Name, "input": c.Input})
			}
		}
		if n := len(msgs); n > 0 && msgs[n-1].Role == string(m.Role) {
			msgs[n-1].Content = append(msgs[n-1].Content, content...)
			continue
		}
		msgs = append(msgs, anthropicMessage{Role: string(m.Role), Content: content})
	}
	if n := len(msgs); n > 0 {
		if last := msgs[n-1].Content; len(last) > 0 {
			if b, ok := last[len(last)-1].(map[string]any); ok {
				b["cache_control"] = cache
			}
		}
	}
	tools := []map[string]any{}
	for _, t := range req.Tools {
		tools = append(tools, map[string]any{"name": t.Name, "description": t.Description, "input_schema": t.Schema})
	}
	body := map[string]any{
		"model": a.cfg.Model, "max_tokens": anthropicMaxTokens, "stream": true, "messages": msgs,
		"system": []any{map[string]any{"type": "text", "text": req.System, "cache_control": cache}},
	}
	if len(tools) > 0 {
		body["tools"] = tools
	}
	return body
}

func (a *anthropic) event(data []byte) (bool, error) {
	if data == nil {
		return true, errBroken
	}
	var ev struct {
		Type  string          `json:"type"`
		Index int             `json:"index"`
		Block json.RawMessage `json:"content_block"`
		Delta struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			Thinking    string `json:"thinking"`
			Signature   string `json:"signature"`
			PartialJSON string `json:"partial_json"`
			StopReason  string `json:"stop_reason"`
		} `json:"delta"`
	}
	if err := json.Unmarshal(data, &ev); err != nil {
		return false, fmt.Errorf("看不懂模型接口返回的内容：%w", err)
	}
	switch ev.Type {
	case "error":
		return false, apiError(0, data)
	case "content_block_start":
		b := &anthropicBlock{buf: map[string]*strings.Builder{}}
		if err := json.Unmarshal(ev.Block, &b.fields); err != nil || ev.Index != len(a.blocks) {
			return false, errBroken
		}
		b.kind, _ = b.fields["type"].(string)
		a.blocks = append(a.blocks, b)
		if text, _ := b.fields["text"].(string); b.kind == "text" && text != "" {
			a.onText(text)
		}
	case "content_block_delta":
		if ev.Index < 0 || ev.Index >= len(a.blocks) {
			return false, errBroken
		}
		b := a.blocks[ev.Index]
		switch ev.Delta.Type {
		case "text_delta":
			b.add("text", ev.Delta.Text)
			a.onText(ev.Delta.Text)
		case "thinking_delta":
			b.add("thinking", ev.Delta.Thinking)
		case "signature_delta":
			b.add("signature", ev.Delta.Signature)
		case "input_json_delta":
			b.input.WriteString(ev.Delta.PartialJSON)
		}
	case "message_delta":
		if ev.Delta.StopReason != "" {
			a.stop = ev.Delta.StopReason
		}
	case "message_stop":
		return true, a.end()
	}
	return false, nil
}

func (b *anthropicBlock) add(field, s string) {
	if b.buf[field] == nil {
		first, _ := b.fields[field].(string)
		b.buf[field] = &strings.Builder{}
		b.buf[field].WriteString(first)
	}
	b.buf[field].WriteString(s)
}

func (a *anthropic) end() error {
	switch a.stop {
	case "":
		return errBroken
	case "max_tokens":
		return ErrTruncated
	case "refusal":
		return ErrRefused
	case "model_context_window_exceeded":
		return ErrTooLong
	}
	return nil
}

func (a *anthropic) message() Message {
	m := Message{Role: Assistant, origin: a.cfg.BaseURL}
	var text strings.Builder
	for _, b := range a.blocks {
		for field, s := range b.buf {
			b.fields[field] = s.String()
		}
		switch b.kind {
		case "text":
			s, _ := b.fields["text"].(string)
			if s == "" { // 空的文字块发回去会被拒绝
				continue
			}
			text.WriteString(s)
		case "tool_use":
			raw := []byte(b.input.String())
			if len(raw) == 0 {
				raw, _ = json.Marshal(b.fields["input"])
			}
			id, _ := b.fields["id"].(string)
			name, _ := b.fields["name"].(string)
			call := newCall(id, name, raw)
			b.fields["input"] = call.Input
			m.Calls = append(m.Calls, call)
		}
		if raw, err := json.Marshal(b.fields); err == nil {
			m.blocks = append(m.blocks, raw)
		}
	}
	m.Text = text.String()
	return m
}
