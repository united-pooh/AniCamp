package llm

import (
	"bytes"
	"encoding/json"
)

// newCall 整理模型给的工具参数。字符串里的换行、错误转义先修好；还不是完整的 JSON 对象就标成 Bad，
// 由助手告诉模型重来，绝不能当成空参数去执行。
func newCall(id, name string, raw []byte) ToolCall {
	c := ToolCall{ID: id, Name: name, Input: json.RawMessage("{}")}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 { // 没有参数的工具，有的接口什么都不发
		return c
	}
	if !json.Valid(raw) {
		raw = repairStrings(raw)
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil || object == nil {
		c.Bad = true
		return c
	}
	c.Input = append(json.RawMessage(nil), raw...)
	return c
}

// repairStrings 只修字符串内部的两种常见错误：没转义的控制字符、无效的反斜杠转义。
// 括号没闭合这类结构问题不修，照样会校验失败。
func repairStrings(data []byte) []byte {
	out := make([]byte, 0, len(data)+8)
	in := false
	for i := 0; i < len(data); i++ {
		c := data[i]
		switch {
		case !in:
			in = c == '"'
			out = append(out, c)
		case c == '"':
			in = false
			out = append(out, c)
		case c == '\\':
			if n := escapeLen(data[i:]); n > 0 {
				out = append(out, data[i:i+n]...)
				i += n - 1
			} else {
				out = append(out, '\\', '\\')
			}
		case c < 0x20:
			esc, _ := json.Marshal(string(rune(c)))
			out = append(out, esc[1:len(esc)-1]...)
		default:
			out = append(out, c)
		}
	}
	return out
}

// escapeLen 返回开头这个转义序列的长度，无效就是 0。
func escapeLen(s []byte) int {
	if len(s) < 2 {
		return 0
	}
	if bytes.IndexByte([]byte(`"\/bfnrt`), s[1]) >= 0 {
		return 2
	}
	if s[1] != 'u' || len(s) < 6 {
		return 0
	}
	for _, h := range s[2:6] {
		if !(h >= '0' && h <= '9' || h >= 'a' && h <= 'f' || h >= 'A' && h <= 'F') {
			return 0
		}
	}
	return 6
}
