package fonts

import (
	"bytes"
	"strconv"
	"strings"
)

// assSections 是 ASS 里会出现的小节名。自带字体的编码里也有「[」开头的行，所以要按名字认。
var assSections = map[string]bool{
	"[script info]": true, "[v4 styles]": true, "[v4+ styles]": true, "[events]": true, "[fonts]": true, "[graphics]": true,
	"[aegisub project garbage]": true, "[aegisub extradata]": true,
}

// InASS 找出一份 ASS / SSA 字幕真正用到的字体名，以及它自己带的字体。
// 只看显示出来的文字：没用到的样式、只画图形的行都不算。
func InASS(text string) (used []string, embedded []Font) {
	var (
		section, first string
		styles         = map[string]string{} // 样式名 → 字体名
		styleCols      = []string{"name", "fontname"}
		eventCols      = []string{"layer", "start", "end", "style", "name", "marginl", "marginr", "marginv", "effect", "text"}
		seen           = map[string]bool{}
		data           []byte
		inFont         bool
	)
	use := func(name string) {
		name = clean(name)
		if key := strings.ToLower(name); name != "" && !seen[key] {
			seen[key] = true
			used = append(used, name)
		}
	}
	fontOf := func(style string) string {
		if f, ok := styles[strings.TrimLeft(style, "*")]; ok {
			return f
		}
		if f, ok := styles["Default"]; ok {
			return f
		}
		return first
	}
	flush := func() {
		if raw := decodeEmbedded(data); inFont && len(raw) > 0 {
			if faces, err := Parse(bytes.NewReader(raw), int64(len(raw))); err == nil {
				embedded = append(embedded, Font{Faces: faces})
			}
		}
		data, inFont = nil, false
	}
	var events []string // 样式可能写在对白后面，对白最后再看
	for line := range strings.Lines(strings.TrimPrefix(text, "\ufeff")) {
		line = strings.TrimRight(line, "\r\n")
		if name := strings.ToLower(strings.TrimSpace(line)); strings.HasPrefix(name, "[") && (section != "[fonts]" || assSections[name]) {
			flush()
			section = name
			continue
		}
		if section == "[fonts]" {
			if strings.HasPrefix(line, "fontname:") {
				flush()
				inFont = true
			} else if inFont {
				data = append(data, line...)
			}
			continue
		}
		kind, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch kind = strings.ToLower(strings.TrimSpace(kind)); {
		case section == "[v4+ styles]" || section == "[v4 styles]":
			if kind == "format" {
				styleCols = columns(rest)
			} else if kind == "style" {
				cells := strings.Split(rest, ",")
				name, font := cell(cells, styleCols, "name"), cell(cells, styleCols, "fontname")
				if name = strings.TrimLeft(name, "*"); font != "" {
					styles[name] = font
					if first == "" {
						first = font
					}
				}
			}
		case section == "[events]":
			if kind == "format" {
				eventCols = columns(rest)
			} else if kind == "dialogue" {
				events = append(events, rest)
			}
		}
	}
	flush()
	for _, e := range events {
		cells := strings.SplitN(e, ",", len(eventCols))
		if len(cells) < len(eventCols) {
			continue
		}
		scanLine(cells[len(cells)-1], fontOf(cell(cells, eventCols, "style")), func(style string) (string, bool) {
			f, ok := styles[style]
			return f, ok
		}, use)
	}
	return used, embedded
}

// scanLine 顺着一行对白走，每遇到要显示的文字，就报告当时用的字体。
func scanLine(text, font string, style func(string) (string, bool), use func(string)) {
	base, now, drawing := font, font, false
	for text != "" {
		open := strings.IndexByte(text, '{')
		end := -1
		if open >= 0 {
			end = strings.IndexByte(text[open:], '}')
		}
		if end < 0 { // 没有配对的括号，后面全是文字
			open, end = len(text), 0
		}
		if !drawing && visible(text[:open]) {
			use(now)
		}
		if open == len(text) {
			return
		}
		for _, tag := range strings.Split(text[open+1:open+end], `\`)[1:] {
			tag = strings.TrimSpace(tag)
			switch {
			case strings.HasPrefix(tag, "fn"):
				name := tag[2:]
				if strings.Count(name, ")") > strings.Count(name, "(") { // 写在 \t(…) 里
					name = name[:strings.LastIndexByte(name, ')')]
				}
				if name = strings.TrimSpace(name); name == "" || name == "0" {
					name = base
				}
				now = name
			case strings.HasPrefix(tag, "r"):
				now = base
				if f, ok := style(strings.TrimSpace(tag[1:])); ok {
					now = f
				}
			case len(tag) > 1 && tag[0] == 'p' && tag[1] >= '0' && tag[1] <= '9':
				n, _ := strconv.Atoi(tag[1:])
				drawing = n > 0
			}
		}
		text = text[open+end+1:]
	}
}

var lineBreaks = strings.NewReplacer(`\N`, "", `\n`, "", `\h`, "")

func visible(s string) bool { return strings.TrimSpace(lineBreaks.Replace(s)) != "" }

func columns(format string) []string {
	cols := strings.Split(strings.ToLower(format), ",")
	for i := range cols {
		cols[i] = strings.TrimSpace(cols[i])
	}
	return cols
}

func cell(cells, cols []string, name string) string {
	for i, c := range cols {
		if c == name && i < len(cells) {
			return strings.TrimSpace(cells[i])
		}
	}
	return ""
}

// clean 去掉表示竖排的 @。
func clean(name string) string { return strings.TrimPrefix(strings.TrimSpace(name), "@") }

// decodeEmbedded 解开写在字幕里的字体：每 4 个字符是 3 个字节，每个字符减 33 得到 6 位。
func decodeEmbedded(s []byte) []byte {
	out := make([]byte, 0, len(s)*3/4)
	for ; len(s) > 1; s = s[min(4, len(s)):] {
		var v uint32
		n := min(4, len(s))
		for i := range n {
			v |= uint32(s[i]-33) & 63 << (18 - 6*i)
		}
		out = append(out, []byte{byte(v >> 16), byte(v >> 8), byte(v)}[:n-1]...)
	}
	return out
}
