package archive

import (
	"regexp"
	"strconv"
)

var seasonPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(\d{1,2})(?:st|nd|rd|th)\s*season`),
	regexp.MustCompile(`(?i)season\s*(\d{1,2})`),
	regexp.MustCompile(`第\s*(\d{1,2})\s*[季期]`),
	regexp.MustCompile(`(?i)\bS(\d{1,2})\b`),
	// 「作品名 2」「作品名 3」这类续作写法
	regexp.MustCompile(`(\d{1,2})\s*$`),
}

// SeasonFromTitle 从标题猜季数，用于 SxxExx 逻辑命名；猜不到按第 1 季。
func SeasonFromTitle(titles ...string) int {
	for _, t := range titles {
		if t == "" {
			continue
		}
		for _, re := range seasonPatterns {
			if m := re.FindStringSubmatch(t); m != nil {
				if n, err := strconv.Atoi(m[1]); err == nil && n > 0 && n <= 30 {
					return n
				}
			}
		}
	}
	return 1
}
