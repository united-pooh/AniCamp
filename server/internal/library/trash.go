package library

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/united-pooh/anicamp/server/internal/archive"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// TrashDays 是删掉的文件在回收站里留多少天。
const TrashDays = 30

const trashDir = "trash"

// Discard 把文件移进回收站：盘上挪到 .anicamp/trash，记录也收起来，恢复时原样放回。
// 盘上早就没了的，只去掉记录。
func Discard(st *store.Store, files []store.File) error {
	if len(files) == 0 {
		return nil
	}
	root, err := Check(st)
	if err != nil {
		return err
	}
	for _, f := range files { // 先都看一遍，不删到一半才停
		if full := archive.Abs(root, f.Path); !archive.Within(root, full) {
			return fmt.Errorf("%s 不在归档目录里，不能删，只能移出媒体库", full)
		}
	}
	for _, f := range files {
		full := archive.Abs(root, f.Path)
		at, err := moveToTrash(root, full, f.ID)
		if os.IsNotExist(err) {
			if err := st.DeleteFile(f.ID); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("删除文件失败：%w", err)
		}
		if err := st.TrashFile(f.ID, archive.Rel(root, at)); err != nil {
			_ = os.Rename(at, full) // 记录没写成，文件也放回去
			dropDir(filepath.Dir(at))
			return err
		}
	}
	return nil
}

// moveToTrash 每个文件放一个单独的目录，不会重名。归档目录下面又挂着别的盘时，
// 跨盘移不过去，就放进那块盘自己的回收站。
func moveToTrash(root, full string, id int64) (at string, err error) {
	if _, err := os.Lstat(full); err != nil {
		return "", err
	}
	slot := fmt.Sprintf("%s-%d", time.Now().Format("20060102-150405"), id)
	for _, base := range between(root, filepath.Dir(full)) {
		dir := filepath.Join(MetaDir(base), trashDir, slot)
		if err = os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			return "", err
		}
		if err = os.Mkdir(dir, 0o755); err != nil {
			return "", err
		}
		at = filepath.Join(dir, filepath.Base(full))
		if err = os.Rename(full, at); err == nil {
			return at, nil
		}
		dropDir(dir)
		if !errors.Is(err, syscall.EXDEV) {
			return "", err
		}
	}
	return "", err
}

// between 从 root 开始，一层层列到 dir。
func between(root, dir string) []string {
	out := []string{dir}
	for dir != root && dir != filepath.Dir(dir) {
		dir = filepath.Dir(dir)
		out = append(out, dir)
	}
	slices.Reverse(out)
	return out
}

// dropDir 去掉回收站里空出来的目录；别处的盘上，空的回收站也一起去掉。不是空的删不掉，不要紧。
func dropDir(dir string) {
	for range 3 {
		if os.Remove(dir) != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

// Restore 把回收站里的文件放回原处，返回恢复了几个和第一个失败的原因。
func Restore(st *store.Store, ids []int64) (n int, first error) {
	root, err := Check(st)
	if err != nil {
		return 0, err
	}
	all, err := st.ListTrash()
	if err != nil {
		return 0, err
	}
	for _, t := range all {
		if !slices.Contains(ids, t.ID) {
			continue
		}
		if err := restore(st, root, t); err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		n++
	}
	return n, first
}

func restore(st *store.Store, root string, t store.Trashed) error {
	at, full := archive.Abs(root, t.TrashPath), archive.Abs(root, t.Path)
	if _, err := os.Lstat(at); os.IsNotExist(err) {
		return fmt.Errorf("%s 已经不在回收站里了", filepath.Base(full))
	}
	if err := putBack(at, full); err != nil {
		return err
	}
	if err := st.UntrashFile(t.ID); err != nil {
		_ = os.MkdirAll(filepath.Dir(at), 0o755)
		_ = os.Rename(full, at)
		return err
	}
	return nil
}

func putBack(at, full string) error {
	if _, err := os.Lstat(full); err == nil {
		return fmt.Errorf("%s 原来的位置已经有别的文件", filepath.Base(full))
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	if err := os.Rename(at, full); err != nil {
		return fmt.Errorf("恢复失败：%w", err)
	}
	dropDir(filepath.Dir(at))
	return nil
}

// EmptyTrash 彻底删掉 before 之前进回收站的文件，返回删了几个、腾出多少空间。
func EmptyTrash(st *store.Store, before time.Time) (n int, freed int64, err error) {
	root, err := Check(st)
	if err != nil {
		return 0, 0, err
	}
	all, err := st.ListTrash()
	if err != nil {
		return 0, 0, err
	}
	for _, t := range all {
		at, _ := time.Parse(time.RFC3339, t.DeletedAt)
		if at.After(before) {
			continue
		}
		full := archive.Abs(root, t.TrashPath)
		if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
			return n, freed, fmt.Errorf("删除文件失败：%w", err)
		}
		dropDir(filepath.Dir(full))
		if err := st.DropTrash(t.ID); err != nil {
			return n, freed, err
		}
		n++
		freed += t.SizeBytes
	}
	return n, freed, nil
}

// purge 清掉放够 TrashDays 天的。数据库恢复成旧备份以后，回收站里会有它不认识的文件，也按这个时间清。
func purge(st *store.Store) (n int, freed int64, err error) {
	before := time.Now().AddDate(0, 0, -TrashDays)
	if n, freed, err = EmptyTrash(st, before); err != nil {
		return n, freed, err
	}
	root, err := Check(st)
	if err != nil {
		return n, freed, err
	}
	strays, err := strays(st, root)
	if err != nil {
		return n, freed, err
	}
	for _, x := range strays {
		full := archive.Abs(root, x.Path)
		info, err := os.Stat(filepath.Dir(full)) // 目录的时间就是文件放进来的时间
		if err != nil || info.ModTime().After(before) {
			continue
		}
		if err := os.Remove(full); err != nil {
			return n, freed, err
		}
		dropDir(filepath.Dir(full))
		n++
		freed += x.SizeBytes
	}
	return n, freed, nil
}

// strays 是回收站里数据库不认识的文件。
func strays(st *store.Store, root string) ([]Extra, error) {
	all, err := st.ListTrash()
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, t := range all {
		known[t.TrashPath] = true
	}
	var out []Extra
	err = filepath.WalkDir(filepath.Join(MetaDir(root), trashDir), func(full string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".") {
			return nil // 还没有回收站
		}
		if rel := archive.Rel(root, full); !known[rel] {
			if info, err := d.Info(); err == nil {
				out = append(out, Extra{Path: rel, SizeBytes: info.Size()})
			}
		}
		return nil
	})
	return out, err
}
