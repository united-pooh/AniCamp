// Package archive 负责归档规范（C1/C2）与资源角色分流（C4）。
//
// 铁律：文件永不改名、永不搬移。下载器直接落盘到归档目录，
// 标准名（SxxExx）只写进数据库，仅供展示与逻辑引用。
package archive

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

var unsafeChars = regexp.MustCompile(`[/\\:*?"<>|\x00-\x1f]`)

// Sanitize 把一个名字变成安全的路径片段（不删内容，只替换非法字符）。
func Sanitize(name string) string {
	s := unsafeChars.ReplaceAllString(strings.TrimSpace(name), " ")
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		s = "未命名"
	}
	if s == "." || s == ".." {
		s = "_" + s
	}
	return s
}

// WorkDir 计算作品的归档目录（相对归档根目录）：<系列名>/<作品名>，没有系列就是 <作品名>。
func WorkDir(seriesName, workTitle string) string {
	work := Sanitize(workTitle)
	if strings.TrimSpace(seriesName) == "" {
		return work
	}
	return Sanitize(seriesName) + "/" + work
}

// Rel 把完整路径换成数据库里的写法：相对归档根目录、用 / 分隔；不在根目录里的保留绝对路径，也用 / 分隔。
func Rel(root, full string) string {
	if abs, err := filepath.Abs(full); err == nil {
		full = abs
	}
	if !Within(root, full) || root == "" {
		return filepath.ToSlash(full)
	}
	root, _ = filepath.Abs(root)
	rel, err := filepath.Rel(root, full)
	if err != nil {
		return filepath.ToSlash(full)
	}
	return filepath.ToSlash(rel)
}

// Abs 是 Rel 的反过来：数据库里的路径 → 磁盘上的完整路径。
func Abs(root, path string) string {
	path = filepath.FromSlash(path)
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(root, path)
}

// Within 判断 path 在不在归档根目录里；没设根目录时不限制。
func Within(root, path string) bool {
	if root == "" {
		return true
	}
	root, err1 := filepath.Abs(root)
	path, err2 := filepath.Abs(path)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// pad2 把集号格式化成两位（01、12），小数集（12.5）原样保留。
func pad2(n float64) string {
	if n == float64(int64(n)) {
		return fmt.Sprintf("%02d", int64(n))
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.1f", n), "0"), ".")
}

// LogicalName 生成展示用的标准名（§6 模板）。只写索引，不改文件名。
//
//	正片：《作品名》 - S01E01
//	SP  ：《作品名》 - S01SP01
//	OP/ED/PV/CM：《作品名》 - OP01 / ED01 / PV01 / CM01
func LogicalName(workTitle string, season int, kind Kind, epNo float64) string {
	if season <= 0 {
		season = 1
	}
	title := "《" + strings.TrimSpace(workTitle) + "》"
	switch kind {
	case KindSP:
		return fmt.Sprintf("%s - S%02dSP%s", title, season, pad2(epNo))
	case KindOP:
		return fmt.Sprintf("%s - OP%s", title, pad2(epNo))
	case KindED:
		return fmt.Sprintf("%s - ED%s", title, pad2(epNo))
	case KindPV:
		return fmt.Sprintf("%s - PV%s", title, pad2(epNo))
	case KindCM:
		return fmt.Sprintf("%s - CM%s", title, pad2(epNo))
	default:
		return fmt.Sprintf("%s - S%02dE%s", title, season, pad2(epNo))
	}
}
