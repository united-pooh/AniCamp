package archive

import (
	"regexp"
	"strconv"
	"strings"
)

var seasonPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(\d{1,2})(?:st|nd|rd|th)\s*season`),
	regexp.MustCompile(`(?i)season\s*(\d{1,2})`),
	regexp.MustCompile(`第\s*(\d{1,2}|[一二三四五六七八九十]{1,3})\s*[季期]`),
	regexp.MustCompile(`(?i)\bS(\d{1,2})\b`),
	// 「作品名 2」「作品名 3」这类续作写法
	regexp.MustCompile(`\s(\d{1,2})\s*$`),
}

var cnDigits = map[rune]int{'一': 1, '二': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}

// parseSeasonNumber 认阿拉伯数字和「二」「十二」这类中文数字。
func parseSeasonNumber(s string) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	rs := []rune(strings.TrimSpace(s))
	switch {
	case len(rs) == 1 && rs[0] == '十':
		return 10
	case len(rs) == 1:
		return cnDigits[rs[0]]
	case len(rs) == 2 && rs[0] == '十':
		return 10 + cnDigits[rs[1]]
	case len(rs) == 2 && rs[1] == '十':
		return cnDigits[rs[0]] * 10
	case len(rs) == 3 && rs[1] == '十':
		return cnDigits[rs[0]]*10 + cnDigits[rs[2]]
	}
	return 0
}

// SeasonFromTitle 从标题猜季数，用于 SxxExx 逻辑命名；猜不到按第 1 季。
func SeasonFromTitle(titles ...string) int {
	for _, t := range titles {
		if t == "" {
			continue
		}
		for _, re := range seasonPatterns {
			if m := re.FindStringSubmatch(t); m != nil {
				if n := parseSeasonNumber(m[1]); n > 0 && n <= 30 {
					return n
				}
			}
		}
	}
	return 1
}
