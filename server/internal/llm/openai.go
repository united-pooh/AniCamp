package llm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type openAI struct {
	cfg       Config
	onText    func(string)
	text      strings.Builder
	reasoning strings.Builder
	calls     []*openAICall
	finish    string
}

type openAICall struct {
	index    int
	id, name string
	args     strings.Builder
}

func newOpenAI(cfg Config, onText func(string)) *openAI { return &openAI{cfg: cfg, onText: onText} }

func (o *openAI) url() string { return endpoint(o.cfg.BaseURL, "/chat/completions") }

func (o *openAI) headers(h http.Header) {
	if o.cfg.APIKey != "" {
		h.Set("Authorization", "Bearer "+o.cfg.APIKey)
	}
}

type openAIMessage struct {
	Role       string           `json:"role"`
	Content    string           `json:"content"`
	Reasoning  string           `json:"reasoning_content,omitempty"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
}

type openAIToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

func (o *openAI) body(req Request) any {
	msgs := []openAIMessage{{Role: "system", Content: req.System}}
	for _, m := range req.Messages {
		for _, r := range m.Results {
			text := r.Text
			if r.IsError {
				text = "出错：" + text
			}
			msgs = append(msgs, openAIMessage{Role: "tool", Content: text, ToolCallID: r.CallID})
		}
		if m.Role == User && m.Text == "" {
			continue
		}
		out := openAIMessage{Role: string(m.Role), Content: m.Text}
		for _, c := range m.Calls {
			call := openAIToolCall{ID: c.ID, Type: "function"}
			call.Function.Name, call.Function.Arguments = c.Name, string(c.Input)
			out.ToolCalls = append(out.ToolCalls, call)
			out.Reasoning = m.reasoning
		}
		msgs = append(msgs, out)
	}
	tools := []map[string]any{}
	for _, t := range req.Tools {
		tools = append(tools, map[string]any{"type": "function", "function": map[string]any{
			"name": t.Name, "description": t.Description, "parameters": t.Schema,
		}})
	}
	body := map[string]any{"model": o.cfg.Model, "messages": msgs, "stream": true}
	if len(tools) > 0 {
		body["tools"] = tools
	}
	return body
}

func (o *openAI) event(data []byte) (bool, error) {
	if data == nil || bytes.Equal(data, []byte("[DONE]")) {
		return true, o.end()
	}
	var chunk struct {
		Choices []struct {
			Delta struct {
				Content   string `json:"content"`
				Reasoning string `json:"reasoning_content"`
				ToolCalls []struct {
					Index    *int   `json:"index"`
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(data, &chunk); err != nil {
		return false, fmt.Errorf("看不懂模型接口返回的内容：%w", err)
	}
	if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
		return false, apiError(0, data)
	}
	if len(chunk.Choices) == 0 {
		return false, nil
	}
	c := chunk.Choices[0]
	if c.Delta.Content != "" {
		o.text.WriteString(c.Delta.Content)
		o.onText(c.Delta.Content)
	}
	o.reasoning.WriteString(c.Delta.Reasoning)
	for _, t := range c.Delta.ToolCalls {
		call := o.call(t.Index, t.ID, t.Function.Name)
		if t.ID != "" {
			call.id = t.ID
		}
		if t.Function.Name != "" {
			call.name = t.Function.Name
		}
		call.args.WriteString(t.Function.Arguments)
	}
	if c.FinishReason != "" {
		o.finish = c.FinishReason
	}
	return false, nil
}

// call 找这一小段属于哪个工具调用。多数接口给 index，有的只给 id，有的几个调用共用一个 index。
func (o *openAI) call(index *int, id, name string) *openAICall {
	for i := len(o.calls) - 1; i >= 0; i-- {
		c := o.calls[i]
		if index != nil && c.index != *index || id != "" && c.id != "" && c.id != id {
			continue
		}
		if index == nil && id == "" && name != "" {
			break
		}
		return c
	}
	c := &openAICall{index: len(o.calls)}
	if index != nil {
		c.index = *index
	}
	o.calls = append(o.calls, c)
	return c
}

func (o *openAI) end() error {
	switch o.finish {
	case "":
		return errBroken
	case "length":
		return ErrTruncated
	case "content_filter":
		return ErrRefused
	}
	return nil
}

func (o *openAI) message() Message {
	m := Message{Role: Assistant, Text: o.text.String(), reasoning: o.reasoning.String()}
	for i, c := range o.calls {
		if c.id == "" {
			c.id = fmt.Sprintf("call_%d", i+1)
		}
		m.Calls = append(m.Calls, newCall(c.id, c.name, []byte(c.args.String())))
	}
	return m
}
