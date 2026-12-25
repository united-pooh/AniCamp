package people

import (
	"strings"
	"unicode"
)

// Job 是 bgm 动画条目的职位；编号来自 bangumi/common 的 subject_staffs.yml。
type Job struct {
	Code int
	Name string
}

// Jobs 是收录的主要职位，按作品页的显示顺序排。
var Jobs = []Job{
	{1, "原作"}, {2, "导演"}, {74, "总导演"}, {10, "系列构成"}, {3, "脚本"}, {8, "人物设定"},
	{14, "总作画监督"}, {11, "美术监督"}, {6, "音乐"}, {44, "音响监督"}, {67, "动画制作"}, {63, "制作"},
}

// JobCode 是职位名对应的编号；不收录的职位返回 0。
func JobCode(name string) int {
	for _, j := range Jobs {
		if j.Name == name {
			return j.Code
		}
	}
	return 0
}

func jobRank(code int) int {
	for i, j := range Jobs {
		if j.Code == code {
			return i
		}
	}
	return -1
}

var roleNames = []string{"", "主角", "配角", "客串", "闲角", "旁白", "声库"}

func roleName(code int) string {
	if code > 0 && code < len(roleNames) {
		return roleNames[code]
	}
	return ""
}

// RoleCode 是「主角 / 配角 / …」对应的编号；不认识的返回 0。
func RoleCode(name string) int {
	for i, n := range roleNames {
		if i > 0 && n == name {
			return i
		}
	}
	return 0
}

// 配音类型：0 CV 和 2 演员是原版，其余是译制。
var kindNames = map[int]string{1: "译配", 3: "中配", 4: "日配", 5: "英配", 6: "韩配"}

func original(kind int) bool { return kindNames[kind] == "" }

// parseInfobox 从 bgm 的 wiki 信息框里取简体中文名和别名。
func parseInfobox(raw string) (nameCN string, aliases []string) {
	inAlias := false
	for line := range strings.Lines(raw) {
		line = strings.TrimSpace(line)
		switch {
		case inAlias && line == "}":
			inAlias = false
		case inAlias:
			item := strings.TrimSuffix(strings.TrimPrefix(line, "["), "]")
			if _, v, ok := strings.Cut(item, "|"); ok {
				item = v
			}
			if item = strings.TrimSpace(item); item != "" {
				aliases = append(aliases, item)
			}
		case strings.HasPrefix(line, "|"):
			key, value, _ := strings.Cut(line[1:], "=")
			value = strings.TrimSpace(value)
			switch strings.TrimSpace(key) {
			case "简体中文名":
				nameCN = value
			case "别名":
				if value == "{" {
					inAlias = true
				} else if value != "" {
					aliases = append(aliases, value)
				}
			}
		}
	}
	return nameCN, aliases
}

var sameKanji = strings.NewReplacer("﨑", "崎", "髙", "高")

// fold 让大小写、空格和常见异体字不影响搜索。
func fold(s string) string {
	return sameKanji.Replace(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s))
}

func searchText(names ...string) string {
	var out []string
	for _, n := range names {
		if n = fold(n); n != "" {
			out = append(out, n)
		}
	}
	return strings.Join(out, "\n")
}
