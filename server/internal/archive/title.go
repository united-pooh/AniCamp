package archive

import (
	"regexp"
	"slices"

	"github.com/united-pooh/anicamp/server/internal/meta"
)

var (
	reNameBreak = regexp.MustCompile(`[\[\]【】()（）/／|｜★]|\s[-–]\s`)
	reOnlyDigit = regexp.MustCompile(`^\d*$`)
	// 第二季往后的写法，配去掉标点空格的文字用
	reLaterSeason = regexp.MustCompile(`(s0*[2-9]|season0*[2-9]|[2-9](nd|rd|th)season|第?[2-9二三四五六七八九][季期])$`)
)

// NamesWork 判断一个标题里写的是不是这部番：拆出来的某一段正好是它的名字。
// 别的季（「某番 第二季」「[某番][S02]」）也包含名字，不算。纯数字的番名（「86」）会跟集数混，不拿来认。
func NamesWork(title string, names []string) bool {
	parts, later := splitTitle(title)
	return slices.ContainsFunc(names, func(name string) bool {
		name = meta.LettersAndDigits(name)
		return usableName(name) && slices.Contains(parts, name) && (!later || reLaterSeason.MatchString(name))
	})
}

func usableName(normalized string) bool { return !reOnlyDigit.MatchString(normalized) }

// splitTitle 把标题拆成一段一段；later 表示其中单独有一段写着第二季往后。
func splitTitle(title string) (parts []string, later bool) {
	parts = reNameBreak.Split(title, -1)
	for i := range parts {
		parts[i] = meta.LettersAndDigits(parts[i])
		later = later || (parts[i] != "" && reLaterSeason.FindString(parts[i]) == parts[i])
	}
	return parts, later
}

// NameIndex 用番名找作品，给「这个文件是哪部番」用：几百部番、几千个文件时不用两两去比。
type NameIndex map[string][]int64

func (x NameIndex) Add(id int64, names []string) {
	for _, name := range names {
		if name = meta.LettersAndDigits(name); usableName(name) && !slices.Contains(x[name], id) {
			x[name] = append(x[name], id)
		}
	}
}

// Find 返回标题里写的是哪部番；一部都对不上，或者对上好几部，都返回 0。
func (x NameIndex) Find(title string) (found int64) {
	parts, later := splitTitle(title)
	for _, part := range parts {
		if later && !reLaterSeason.MatchString(part) {
			continue
		}
		for _, id := range x[part] {
			if found != 0 && found != id {
				return 0
			}
			found = id
		}
	}
	return found
}
