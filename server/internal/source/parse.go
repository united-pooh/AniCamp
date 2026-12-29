// Package source 是下载源适配层（D3 / D25 / D29）：蜜柑计划 + 挂在作品上的自定义 RSS。
package source

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/united-pooh/anicamp/server/internal/meta"
)

// Parsed 是从一条发布标题里解析出的信息。
type Parsed struct {
	Subgroup     string
	EpNo         float64 // 0 = 没认出集数
	EpEnd        float64 // 合集的结束集；单集时为 0
	IsCollection bool
	Version      int
	Resolution   string
	Codec        string
	Lang         string // zh-Hans / zh-Hant / zh-Hans+zh-Hant / ja / ''
	Source       string
}

var (
	reBracket = regexp.MustCompile(`^\s*[\[【]([^\]】]+)[\]】]`)

	reCollection = regexp.MustCompile(`(?:^|[^\d.])(\d{1,3})[-~～](\d{1,3})(?:[^\d.]|$)`)
	reEpChinese  = regexp.MustCompile(`第\s*(\d{1,4}(?:\.\d)?)\s*[话話集]`)
	reEpDash     = regexp.MustCompile(`\s[-–]\s*(\d{1,4}(?:\.\d)?)(?:\s*[vV](\d))?(?:\s|$|[\[(（【])`)
	reEpBracket  = regexp.MustCompile(`[\[【](\d{1,4}(?:\.\d)?)(?:\s*[vV](\d))?(?:\s*END)?[\]】]`)
	reEpSxxExx   = regexp.MustCompile(`(?i)S\d{1,2}E(\d{1,4})(?:[vV](\d))?`)
	reEpTag      = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:EP|E|#)\s?(\d{1,4})(?:[vV](\d))?(?:[^a-z0-9]|$)`)
	reEpLoose    = regexp.MustCompile(`\s(\d{1,3})(?:\s*[vV](\d))?\s*(?:[|｜\[(（【]|$)`)
	reVersion    = regexp.MustCompile(`(?i)\d[vV](\d)\b`)

	reRes    = regexp.MustCompile(`(?i)(2160|1080|720|480)[pPiI]`)
	reResWxH = regexp.MustCompile(`(?i)(?:3840|1920|1280|720|854)\s*[x×]\s*(2160|1080|720|480)`)
	re4K     = regexp.MustCompile(`(?i)\b4K\b`)
	reHEVC   = regexp.MustCompile(`(?i)HEVC|[xh]\.?265`)
	reAVC    = regexp.MustCompile(`(?i)\bAVC\b|[xh]\.?264`)
	reAV1    = regexp.MustCompile(`(?i)\bAV1\b`)
	re10bit  = regexp.MustCompile(`(?i)10[-_ ]?bit|Ma10p|Hi10p`)

	reHans = regexp.MustCompile(`(?i)简|簡体|\bCHS\b|\bGB\b|\bSC\b`)
	reHant = regexp.MustCompile(`(?i)繁|\bCHT\b|\bBIG5\b|\bTC\b`)
	reRaw  = regexp.MustCompile(`(?i)生肉|\bRAW\b`)

	sourcePatterns = []struct {
		re   *regexp.Regexp
		name string
	}{
		{regexp.MustCompile(`(?i)BDRip|BD-?Rip|\bBD\b|Blu-?ray`), "BDRip"},
		{regexp.MustCompile(`(?i)WEB-?DL`), "WEB-DL"},
		{regexp.MustCompile(`(?i)WEB-?Rip`), "WebRip"},
		{regexp.MustCompile(`(?i)\bBaha\b`), "Baha"},
		{regexp.MustCompile(`(?i)\bCR\b|Crunchyroll`), "CR"},
		{regexp.MustCompile(`(?i)ABEMA`), "ABEMA"},
		{regexp.MustCompile(`(?i)B-Global|Bilibili`), "B-Global"},
		{regexp.MustCompile(`(?i)\bNF\b|Netflix`), "Netflix"},
		{regexp.MustCompile(`(?i)TVRip|HDTV`), "TVRip"},
	}

	// 标题开头这些方括号不是字幕组名。
	notSubgroup = regexp.MustCompile(`(?i)^(?:搬运|轉載|转载|新番|生肉|合集|招募.*|.*月新番.*|★.*|检索.*|字幕组招募.*|\d{4}.*|\d{1,2}月.*)$`)
	collWords   = regexp.MustCompile(`(?i)合集|全集|全\s*\d+\s*[话話集]|\bFin\b|\bBatch\b|Complete`)
)

// ParseTitle 解析发布标题。认不出的字段留空，调用方据此决定是否采用。
// names 是这部番的各种名字：番名末尾自带的数字（「某番 2 [1080p]」）不当成集数。
func ParseTitle(title string, names ...string) Parsed {
	var p Parsed
	t := strings.TrimSpace(title)

	rest := t
	for i := 0; i < 3; i++ {
		m := reBracket.FindStringSubmatchIndex(rest)
		if m == nil {
			break
		}
		name := strings.TrimSpace(rest[m[2]:m[3]])
		rest = rest[m[1]:]
		if notSubgroup.MatchString(name) {
			continue
		}
		p.Subgroup = name
		break
	}

	if m := reCollection.FindStringSubmatch(rest); m != nil {
		a, _ := strconv.ParseFloat(m[1], 64)
		b, _ := strconv.ParseFloat(m[2], 64)
		if b > a && a >= 0 && b-a < 400 {
			p.IsCollection = true
			p.EpNo, p.EpEnd = a, b
		}
	}
	if !p.IsCollection && collWords.MatchString(rest) {
		p.IsCollection = true
	}
	if !p.IsCollection {
		p.EpNo, p.Version = episodeNumber(rest, names)
	}

	switch {
	case reRes.MatchString(t):
		p.Resolution = strings.ToLower(reRes.FindStringSubmatch(t)[1]) + "p"
	case reResWxH.MatchString(t):
		p.Resolution = reResWxH.FindStringSubmatch(t)[1] + "p"
	case re4K.MatchString(t):
		p.Resolution = "2160p"
	}

	switch {
	case reHEVC.MatchString(t):
		p.Codec = "HEVC"
	case reAV1.MatchString(t):
		p.Codec = "AV1"
	case reAVC.MatchString(t):
		p.Codec = "AVC"
	}
	if p.Codec != "" && re10bit.MatchString(t) {
		p.Codec += "-10bit"
	}

	hans, hant := reHans.MatchString(t), reHant.MatchString(t)
	switch {
	case hans && hant:
		p.Lang = "zh-Hans+zh-Hant"
	case hans:
		p.Lang = "zh-Hans"
	case hant:
		p.Lang = "zh-Hant"
	case reRaw.MatchString(t):
		p.Lang = "ja"
	}

	for _, sp := range sourcePatterns {
		if sp.re.MatchString(t) {
			p.Source = sp.name
			break
		}
	}
	return p
}

func episodeNumber(s string, names []string) (float64, int) {
	for _, re := range []*regexp.Regexp{reEpChinese, reEpSxxExx, reEpDash, reEpBracket, reEpTag, reEpLoose} {
		for _, at := range re.FindAllStringSubmatchIndex(s, -1) {
			if re == reEpLoose && endsWithName(s[:at[3]], names) {
				continue
			}
			m := make([]string, len(at)/2)
			for i := range m {
				if at[2*i] >= 0 {
					m[i] = s[at[2*i]:at[2*i+1]]
				}
			}
			n, err := strconv.ParseFloat(m[1], 64)
			if err != nil || !plausibleEpisode(n) {
				continue
			}
			v := 0
			if len(m) > 2 && m[2] != "" {
				v, _ = strconv.Atoi(m[2])
			} else if vm := reVersion.FindStringSubmatch(s); vm != nil {
				v, _ = strconv.Atoi(vm[1])
			}
			return n, v
		}
	}
	return 0, 0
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

var (
	reNameBreak = regexp.MustCompile(`[\[\]【】()（）/／|｜★]|\s[-–]\s`)
	reOnlyDigit = regexp.MustCompile(`^\d*$`)
	// 第二季往后的写法，配去掉标点空格的文字用
	reLaterSeason = regexp.MustCompile(`(s0*[2-9]|season0*[2-9]|[2-9](nd|rd|th)season|第?[2-9二三四五六七八九][季期])$`)
)

// titleNames 判断发布标题里写的是不是这部番：拆出来的某一段正好是它的名字。
// 按名字搜会带出别的季（「某番 第二季」「[某番][S02]」），只是包含名字的不算。纯数字的番名（「86」）会跟集数混，不拿来认。
func titleNames(title string, names []string) bool {
	parts := reNameBreak.Split(title, -1)
	for i := range parts {
		parts[i] = meta.LettersAndDigits(parts[i])
	}
	return slices.ContainsFunc(names, func(name string) bool {
		name = meta.LettersAndDigits(name)
		if reOnlyDigit.MatchString(name) || !slices.Contains(parts, name) {
			return false
		}
		return reLaterSeason.MatchString(name) ||
			!slices.ContainsFunc(parts, func(p string) bool { return p != "" && reLaterSeason.FindString(p) == p })
	})
}

func plausibleEpisode(n float64) bool {
	if n <= 0 || n >= 2000 {
		return false
	}
	switch n {
	case 480, 720, 1080, 2160, 264, 265:
		return false
	}
	return true
}

// LangLabel 把语言代码转成界面上的简短标签。
func LangLabel(lang string) string {
	switch lang {
	case "zh-Hans":
		return "简体"
	case "zh-Hant":
		return "繁体"
	case "zh-Hans+zh-Hant":
		return "简繁"
	case "ja":
		return "生肉"
	}
	return "其它"
}
