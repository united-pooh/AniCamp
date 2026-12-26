package archive

import (
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Kind 是资源在作品里的细分种类。
type Kind string

const (
	KindMain  Kind = "main"
	KindSP    Kind = "sp"
	KindOP    Kind = "op"
	KindED    Kind = "ed"
	KindPV    Kind = "pv"
	KindCM    Kind = "cm"
	KindOther Kind = "other"
)

// Classified 是一条种子内文件的分流结果。
type Classified struct {
	RelPath   string  `json:"relPath"`
	Role      string  `json:"role"` // main / sp / extra / sub / ignored
	Kind      Kind    `json:"kind"`
	EpisodeNo float64 `json:"episodeNo"`
}

var (
	videoExt = map[string]bool{
		".mkv": true, ".mp4": true, ".avi": true, ".wmv": true, ".m4v": true,
		".ts": true, ".flv": true, ".webm": true, ".mov": true, ".rmvb": true,
		".rm": true, ".mpg": true, ".mpeg": true,
	}
	subtitleExt = map[string]bool{
		".ass": true, ".srt": true, ".ssa": true, ".vtt": true, ".sub": true, ".idx": true, ".sup": true,
	}
	// C6：CDs / Scans 等非剧集资源不入库、不展示，文件留在原地。
	ignoreDirTokens = map[string]bool{
		"cd": true, "cds": true, "scan": true, "scans": true, "扫图": true, "图片": true,
		"image": true, "images": true, "art": true, "artwork": true, "ost": true,
		"soundtrack": true, "music": true, "font": true, "fonts": true, "booklet": true,
	}
	ignoreExt = map[string]bool{
		".flac": true, ".mp3": true, ".wav": true, ".ape": true, ".m4a": true, ".ogg": true, ".opus": true,
		".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true, ".bmp": true, ".tiff": true,
		".pdf": true, ".txt": true, ".nfo": true, ".sfv": true, ".md5": true, ".cue": true, ".log": true,
		".url": true, ".htm": true, ".html": true, ".xml": true, ".json": true,
	}

	tokenSep       = regexp.MustCompile(`[\s\.\-_,\[\]\(\)\{\}【】（）「」『』]+`)
	extraTokenRe   = regexp.MustCompile(`^(nc(op|ed)|op|ed|pv|cm|iv|menu|preview|trailer|teaser|creditless|opening|ending|logo)\d*$`)
	spTokenRe      = regexp.MustCompile(`^(sp|ova|oad|special|specials|recap)\d*$`)
	spChineseRe    = regexp.MustCompile(`(特別編|特别篇|総集編|总集篇|番外)`)
	extraChineseRe = regexp.MustCompile(`(无字幕片头|无字幕片尾|片头|片尾|预告|菜单)`)
	trailingDigits = regexp.MustCompile(`(\d{1,3}(?:\.\d)?)$`)
	epPatterns     = []*regexp.Regexp{
		regexp.MustCompile(`(?i)s\d{1,2}e(\d{1,3}(?:\.\d)?)`),
		regexp.MustCompile(`(?i)\bep\.?\s*(\d{1,3}(?:\.\d)?)`),
		regexp.MustCompile(`第\s*(\d{1,3}(?:\.\d)?)\s*[话話集]`),
		regexp.MustCompile(`-\s*(\d{1,3}(?:\.\d)?)\s*[\[\(]`),
		regexp.MustCompile(`\[(\d{1,3}(?:\.\d)?)\]`),
		regexp.MustCompile(`-\s*(\d{1,3}(?:\.\d)?)\s*$`),
	}
	resolutionLike = map[string]bool{"480": true, "720": true, "1080": true, "1440": true, "2160": true, "4320": true}
)

func tokens(s string) []string {
	parts := tokenSep.Split(strings.ToLower(s), -1)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func hasIgnoreDir(relPath string) bool {
	dir := path.Dir(relPath)
	if dir == "." || dir == "/" {
		return false
	}
	for _, seg := range strings.Split(dir, "/") {
		for _, tk := range tokens(seg) {
			if ignoreDirTokens[tk] {
				return true
			}
		}
		if ignoreDirTokens[strings.ToLower(strings.TrimSpace(seg))] {
			return true
		}
	}
	return false
}

// Classify 判断一个种子内相对路径的资源角色与集号。
//
// 判定顺序（先命中先返回）：忽略 → 附加内容 → 特别篇 → 正片。
func Classify(relPath string) Classified {
	c := Classified{RelPath: relPath, Role: "ignored", Kind: KindOther}

	clean := strings.ReplaceAll(relPath, "\\", "/")
	base := path.Base(clean)
	ext := strings.ToLower(path.Ext(base))
	stem := strings.TrimSuffix(base, path.Ext(base))

	// 1) 忽略：CDs / Scans 目录、音频、图片、文本
	if hasIgnoreDir(clean) || ignoreExt[ext] {
		return c
	}
	// 外挂字幕（E5）：按集号绑到正片，播放时作为字幕轨道；外挂的图形字幕（sub/idx/sup）播放器还不认，仍忽略。
	if subtitleExt[ext] {
		switch ext {
		case ".ass", ".ssa", ".srt", ".vtt":
			c.Role, c.Kind = "sub", KindMain
			c.EpisodeNo = extractEpisodeNo(stem)
		}
		return c
	}
	if !videoExt[ext] {
		return c
	}

	tks := tokens(stem)

	// 2) 附加内容：NCOP / NCED / OP / ED / PV / CM / 预告 / 菜单
	if extraChineseRe.MatchString(stem) {
		c.Role, c.Kind = "extra", kindFromTokens(tks, KindPV)
		c.EpisodeNo = numberAfterToken(tks, extraTokenRe)
		return c
	}
	for _, tk := range tks {
		if extraTokenRe.MatchString(tk) {
			c.Role = "extra"
			c.Kind = kindFromToken(tk)
			c.EpisodeNo = trailingNumber(tk)
			return c
		}
	}

	// 3) 特别篇：SP / OVA / OAD / 特別編
	if spChineseRe.MatchString(stem) {
		c.Role, c.Kind = "sp", KindSP
		c.EpisodeNo = extractEpisodeNo(stem)
		return c
	}
	for i, tk := range tks {
		if spTokenRe.MatchString(tk) {
			c.Role, c.Kind = "sp", KindSP
			c.EpisodeNo = trailingNumber(tk)
			if c.EpisodeNo == 0 {
				// 「OVA 2」这种写法：集号跟在 SP 记号后面。
				c.EpisodeNo = numberAfter(tks, i+1)
			}
			return c
		}
	}

	// 4) 正片
	c.Role, c.Kind = "main", KindMain
	c.EpisodeNo = extractEpisodeNo(stem)
	return c
}

func kindFromToken(tk string) Kind {
	switch {
	case strings.HasPrefix(tk, "ncop"), strings.HasPrefix(tk, "op"), strings.HasPrefix(tk, "opening"):
		return KindOP
	case strings.HasPrefix(tk, "nced"), strings.HasPrefix(tk, "ed"), strings.HasPrefix(tk, "ending"):
		return KindED
	case strings.HasPrefix(tk, "pv"), strings.HasPrefix(tk, "preview"),
		strings.HasPrefix(tk, "trailer"), strings.HasPrefix(tk, "teaser"):
		return KindPV
	case strings.HasPrefix(tk, "cm"), strings.HasPrefix(tk, "iv"),
		strings.HasPrefix(tk, "menu"), strings.HasPrefix(tk, "logo"):
		return KindCM
	default:
		return KindOther
	}
}

func kindFromTokens(tks []string, def Kind) Kind {
	for _, tk := range tks {
		if extraTokenRe.MatchString(tk) {
			return kindFromToken(tk)
		}
	}
	return def
}

func numberAfterToken(tks []string, re *regexp.Regexp) float64 {
	for _, tk := range tks {
		if re.MatchString(tk) {
			return trailingNumber(tk)
		}
	}
	return 0
}

func trailingNumber(tk string) float64 {
	m := trailingDigits.FindStringSubmatch(tk)
	if m == nil {
		return 0
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	return n
}

var pureNumberRe = regexp.MustCompile(`^\d{1,3}(?:\.\d)?$`)

// numberAfter 从 from 起找第一个纯数字记号（排除分辨率/年份）。
func numberAfter(tks []string, from int) float64 {
	for i := from; i < len(tks); i++ {
		if !pureNumberRe.MatchString(tks[i]) {
			continue
		}
		if n, ok := plausibleEpisode(tks[i]); ok {
			return n
		}
	}
	return 0
}

// extractEpisodeNo 从文件名提取集号；排除分辨率与年份这类假阳性。
func extractEpisodeNo(stem string) float64 {
	for _, re := range epPatterns {
		for _, m := range re.FindAllStringSubmatch(stem, -1) {
			if n, ok := plausibleEpisode(m[1]); ok {
				return n
			}
		}
	}
	return 0
}

func plausibleEpisode(raw string) (float64, bool) {
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	if resolutionLike[raw] {
		return 0, false
	}
	if n >= 1900 && n <= 2099 {
		return 0, false
	}
	if n > 999 {
		return 0, false
	}
	return n, true
}

// ClassifyAll 批量分流；返回结果里 ignored 的条目同样保留，方便调用方核对「文件未被改名、未被删除」。
func ClassifyAll(paths []string) []Classified {
	out := make([]Classified, 0, len(paths))
	for _, p := range paths {
		out = append(out, Classify(p))
	}
	return out
}

// IsCollection 判断一个种子是否合集（vcb-s 形态）：出现多集正片，或同时含正片与 SP/附加内容。
func IsCollection(cs []Classified) bool {
	mainCount, otherCount := 0, 0
	for _, c := range cs {
		switch c.Role {
		case "main":
			mainCount++
		case "sp", "extra":
			otherCount++
		}
	}
	return mainCount > 1 || (mainCount >= 1 && otherCount >= 1)
}
