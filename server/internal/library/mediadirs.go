package library

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/united-pooh/anicamp/server/internal/archive"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// places 是能放视频的地方：归档目录，和设置里填的其他视频目录。后者只读。
type places struct {
	root string
	more []string
}

func placesOf(st *store.Store, root string) (places, error) {
	more, err := st.MediaDirs()
	return places{root, more}, err
}

// of 返回 full 在哪一处，都不在时是空串。
func (p places) of(full string) string {
	if archive.Within(p.root, full) {
		return p.root
	}
	for _, dir := range p.more {
		if archive.Within(dir, full) {
			return dir
		}
	}
	return ""
}

// inner 是文件在那一处里面的路径。认番认集只看这一段，不看目录挂在哪。
func (p places) inner(path string) string {
	full := archive.Abs(p.root, path)
	if dir := p.of(full); dir != "" {
		return archive.Rel(dir, full)
	}
	return path
}

// offline 挑出没挂上的其他视频目录：打不开，或者登记过的一个都不见了。
func (p places) offline(files []store.File, there map[int64]bool) (out []string) {
	for _, dir := range p.more {
		seen, gone := 0, 0
		for _, f := range files {
			if p.of(archive.Abs(p.root, f.Path)) != dir {
				continue
			}
			seen++
			if !there[f.ID] {
				gone++
			}
		}
		if _, err := os.ReadDir(dir); err != nil || (seen > 0 && gone == seen) {
			out = append(out, dir)
		}
	}
	return out
}

// Allowed 判断这个位置的文件能不能放：在归档目录里，或在其他视频目录里。
func Allowed(st *store.Store, root, full string) bool {
	p, err := placesOf(st, root)
	return err == nil && p.of(full) != ""
}

// own 只留归档目录里的文件。认盘、算丢失都只看它们。
func own(root string, files []store.File) []store.File {
	return slices.DeleteFunc(slices.Clone(files), func(f store.File) bool { return !archive.Within(root, archive.Abs(root, f.Path)) })
}

// CheckMediaDirs 整理设置里填的其他视频目录。before 里已经有的不看能不能打开：盘没挂上时，别的设置照样能存。
func CheckMediaDirs(root string, dirs, before []string) ([]string, error) {
	out := []string{}
	for _, dir := range dirs {
		if dir = strings.TrimSpace(dir); dir == "" {
			continue
		}
		if !filepath.IsAbs(dir) {
			return nil, fmt.Errorf("%s 不是完整路径", dir)
		}
		dir = filepath.Clean(dir)
		if root != "" && archive.Within(root, dir) {
			return nil, fmt.Errorf("%s 就在归档目录里，不用再填", dir)
		}
		if !slices.Contains(before, dir) {
			if _, err := os.ReadDir(dir); errors.Is(err, fs.ErrNotExist) {
				return nil, fmt.Errorf("服务器上没有 %s", dir)
			} else if err != nil {
				return nil, fmt.Errorf("打不开 %s", dir)
			}
		}
		out = append(out, dir)
	}
	for i, a := range out {
		for j, b := range out {
			if i != j && archive.Within(a, b) {
				return nil, fmt.Errorf("%s 已经包含在 %s 里", b, a)
			}
		}
	}
	return out, nil
}
