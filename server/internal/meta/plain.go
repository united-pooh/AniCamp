package meta

import (
	"html"
	"regexp"
	"strings"
)

var (
	brRe        = regexp.MustCompile(`(?i)<\s*br\s*/?\s*>`)
	tagRe       = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)
	inlineSpace = regexp.MustCompile(`[ \t]+`)
	blankLines  = regexp.MustCompile(`\n{3,}`)
)

// PlainText 把来源里夹带的 HTML 洗成纯文本：<br> 还原成换行，其余标签剥掉，实体解码。
//
// bgm 的简介基本是纯文本，但 AniList 的 description 带 <br><br><i>…</i>，
// 直接显示会把标签原样印在界面上。写入和读取各走一遍，历史行也能洗干净。
func PlainText(s string) string {
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = brRe.ReplaceAllString(s, "\n")
	s = tagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(inlineSpace.ReplaceAllString(l, " "))
	}
	return strings.TrimSpace(blankLines.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}
