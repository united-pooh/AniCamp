package archive

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/united-pooh/anicamp/server/internal/meta"
)

// 集数的各种写法，从最明确的到最含糊的。每条的第 1 组是集数，第 2 组（有的话）是版本号 v2。
// 「.5」后面不能再有数字：「S01E05.1080p」是第 5 集，不是 5.1。
var episodeForms = []struct {
	re *regexp.Regexp
	// 明确写了是第几集，1080 也照认（航海王真有第 1080 集）；其余的写法里它多半是分辨率
	explicit bool
	// 番名末尾自带的数字也长这样（「某番 2 [1080p]」），要对一下番名
	maybeName bool
}{
	{re: regexp.MustCompile(`(?i)第\s*(\d{1,4}(?:\.\d\b)?)\s*[话話集](?:\s*v(\d))?`), explicit: true},
	{re: regexp.MustCompile(`(?i)S\d{1,2}E(\d{1,4}(?:\.\d\b)?)(?:v(\d))?`), explicit: true},
	{re: regexp.MustCompile(`(?i)\s[-–]\s*(\d{1,4}(?:\.\d\b)?)(?:\s*v(\d))?(?:\s|$|[\[(（【])`), explicit: true},
	{re: regexp.MustCompile(`(?i)[\[【](\d{1,4}(?:\.\d)?)(?:\s*v(\d))?(?:\s*END)?[\]】]`)},
	{re: regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:EP|E|#)\.?\s?(\d{1,4}(?:\.\d\b)?)(?:v(\d))?(?:[^a-z0-9]|$)`), explicit: true},
	{re: regexp.MustCompile(`(?i)\s(\d{1,3})(?:\s*v(\d))?\s*(?:[|｜\[(（【]|$)`), maybeName: true},
	{re: regexp.MustCompile(`(?i)[^\d\s]-(\d{1,4}(?:\.\d\b)?)(?:v(\d))?\s*(?:[\[(（【]|$)`)},
	{re: regexp.MustCompile(`(?i)^\s*(\d{1,4})(?:v(\d))?\s*(?:$|[\[(（【]|\.\s)`), maybeName: true},
}

var reVersion = regexp.MustCompile(`(?i)\dv(\d)\b`)

// EpisodeNumber 从发布标题或文件名里认出是第几集、第几版；认不出时返回 0。
// 发布列表和入库共用这一套，免得列表里是第 1155 集、入库却成了第 115 集。
// names 是这部番的各种名字：番名末尾自带的数字不当成集数。
func EpisodeNumber(s string, names ...string) (no float64, version int) {
	s = strings.ReplaceAll(s, "_", " ")
	for _, form := range episodeForms {
		for _, at := range form.re.FindAllStringSubmatchIndex(s, -1) {
			if form.maybeName && endsWithName(s[:at[3]], names) {
				continue
			}
			n, err := strconv.ParseFloat(s[at[2]:at[3]], 64)
			if err != nil || !plausibleEpisode(n, form.explicit) {
				continue
			}
			if at[4] >= 0 {
				version, _ = strconv.Atoi(s[at[4]:at[5]])
			} else if m := reVersion.FindStringSubmatch(s); m != nil {
				version, _ = strconv.Atoi(m[1])
			}
			return n, version
		}
	}
	return 0, 0
}

func plausibleEpisode(n float64, explicit bool) bool {
	if n <= 0 || n >= 1900 { // 再往上是年份
		return false
	}
	if explicit {
		return true
	}
	switch n {
	case 264, 265, 480, 540, 576, 720, 1080, 1440:
		return false
	}
	return true
}

// endsWithName 判断 s 是不是正好停在某个番名上，标点、空格、大小写不同也算。
func endsWithName(s string, names []string) bool {
	s = meta.LettersAndDigits(s)
	for _, name := range names {
		if name = meta.LettersAndDigits(name); name != "" && strings.HasSuffix(s, name) {
			return true
		}
	}
	return false
}
