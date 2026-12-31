package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/store"
)

func (f *fixture) exists(path string) bool {
	_, err := os.Stat(filepath.Join(f.root, path))
	return err == nil
}

// add 放一个文件并登记，返回记录。
func (f *fixture) add(t *testing.T, path, body string) store.File {
	t.Helper()
	f.put(t, path, body)
	file, err := Adopt(f.st, Pick{Path: path, WorkID: f.work, EpisodeID: f.ep})
	if err != nil {
		t.Fatal(err)
	}
	file, err = f.st.GetFile(file.ID)
	if err != nil {
		t.Fatal(err)
	}
	return *file
}

// 删掉的先进回收站，恢复以后和删之前一模一样。
func TestDiscardAndRestore(t *testing.T) {
	f := setup(t)
	f.check(t, true)
	a := f.add(t, "甲/[组] 甲 - 01 [1080p].mkv", "一")
	b := f.add(t, "甲/02.mkv", "二")
	gone := f.add(t, "甲/03.mkv", "三")
	if err := os.Remove(filepath.Join(f.root, gone.Path)); err != nil {
		t.Fatal(err)
	}
	if err := Discard(f.st, []store.File{a, b, gone}); err != nil {
		t.Fatal(err)
	}
	files, _ := f.st.ListFiles()
	trash, _ := f.st.ListTrash()
	if len(files) != 0 || len(trash) != 2 || f.exists(a.Path) || f.exists(b.Path) {
		t.Fatalf("库里还有 %d 个，回收站 %+v", len(files), trash)
	}
	if r := f.scan(t); len(r.Extra)+len(r.Missing) != 0 {
		t.Fatalf("回收站里的不该被检查出来：%+v", r)
	}

	f.put(t, b.Path, "又下了一遍")
	n, err := Restore(f.st, []int64{a.ID, b.ID})
	if n != 1 || err == nil {
		t.Fatalf("恢复了 %d 个 %v；原处有别的文件的不能盖掉", n, err)
	}
	got, err := f.st.GetFile(a.ID)
	if err != nil || *got != a || !f.exists(a.Path) {
		t.Fatalf("恢复后 %+v\n删除前 %+v %v", got, a, err)
	}
	if raw, _ := os.ReadFile(filepath.Join(f.root, b.Path)); string(raw) != "又下了一遍" {
		t.Fatalf("把新的盖掉了：%s", raw)
	}
	if err := os.Remove(filepath.Join(f.root, b.Path)); err != nil {
		t.Fatal(err)
	}
	if n, err := Restore(f.st, []int64{b.ID}); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	if left, _ := os.ReadDir(filepath.Join(MetaDir(f.root), trashDir)); len(left) != 0 {
		t.Fatalf("回收站里留下了 %v", left)
	}
}

func TestDiscardNeedsArchive(t *testing.T) {
	f := setup(t)
	f.check(t, true)
	a := f.add(t, "甲/01.mkv", "一")
	if err := os.Rename(f.root, f.root+"-盘"); err != nil {
		t.Fatal(err)
	}
	if err := Discard(f.st, []store.File{a}); !errors.Is(err, ErrOffline) {
		t.Fatalf("盘不在：%v", err)
	}
	if files, _ := f.st.ListFiles(); len(files) != 1 {
		t.Fatal("盘不在时记录也不能动")
	}
}

// 移出过的番，把视频恢复了，番也回来。
func TestRestoreBringsWorkBack(t *testing.T) {
	f := setup(t)
	f.check(t, true)
	a := f.add(t, "甲/01.mkv", "一")
	if err := Discard(f.st, []store.File{a}); err != nil {
		t.Fatal(err)
	}
	_ = f.st.RemoveWork(f.work)
	if n, err := Restore(f.st, []int64{a.ID}); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	if w, _ := f.st.GetWork(f.work); w.Removed {
		t.Fatal("视频回来了，番还藏着")
	}
}

func TestEmptyAndPurge(t *testing.T) {
	f := setup(t)
	f.check(t, true)
	old, recent, stray := f.add(t, "甲/01.mkv", "一一"), f.add(t, "甲/02.mkv", "二"), f.add(t, "甲/03.mkv", "三")
	if err := Discard(f.st, []store.File{old, recent, stray}); err != nil {
		t.Fatal(err)
	}
	month := time.Now().AddDate(0, 0, -TrashDays-1)
	if _, err := f.st.DB().Exec(`UPDATE all_files SET trashed_at = ? WHERE id = ?`, month.UTC().Format(time.RFC3339), old.ID); err != nil {
		t.Fatal(err)
	}
	trash, _ := f.st.ListTrash()
	for _, x := range trash {
		if x.ID == stray.ID { // 数据库恢复成了删除以前的样子
			_ = f.st.DropTrash(x.ID)
			if n, _, err := purge(f.st); err != nil || n != 1 {
				t.Fatalf("到期的应当只有一个：%d %v", n, err)
			}
			if !f.exists(x.TrashPath) {
				t.Fatal("不认识的也要放够时间才清")
			}
			if err := os.Chtimes(filepath.Dir(filepath.Join(f.root, x.TrashPath)), month, month); err != nil {
				t.Fatal(err)
			}
			if n, _, err := purge(f.st); err != nil || n != 1 || f.exists(x.TrashPath) {
				t.Fatalf("放够时间了：%d %v", n, err)
			}
		}
	}
	if trash, _ = f.st.ListTrash(); len(trash) != 1 || trash[0].ID != recent.ID || !f.exists(trash[0].TrashPath) {
		t.Fatalf("刚删的应当还在：%+v", trash)
	}
	n, freed, err := EmptyTrash(f.st, time.Now())
	if err != nil || n != 1 || freed != recent.SizeBytes || f.exists(trash[0].TrashPath) {
		t.Fatalf("清空：%d 个 %d 字节 %v", n, freed, err)
	}
}

// 清空以后后悔，把数据库恢复成清空前的备份：视频在回收站里，检查文件时放回原处。
func TestScanTakesBackFromTrash(t *testing.T) {
	f := setup(t)
	f.check(t, true)
	a := f.add(t, "甲/01.mkv", big("一"))
	if err := Discard(f.st, []store.File{a}); err != nil {
		t.Fatal(err)
	}
	if err := f.st.DropTrash(a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.DB().Exec(`INSERT INTO all_files (id, work_id, episode_id, path, size_bytes, hash, added_at) VALUES (?,?,?,?,?,?,?)`,
		a.ID, a.WorkID, a.EpisodeID, a.Path, a.SizeBytes, a.Hash, "2026-01-01"); err != nil {
		t.Fatal(err)
	}
	if r := f.scan(t); r.Moved != 1 || len(r.Missing) != 0 || !f.exists(a.Path) {
		t.Fatalf("%+v", r)
	}
}

// 半年前的改动记录会清掉，之后的都留着；后台自己清回收站也要署名。
func TestWatcherPrunes(t *testing.T) {
	f := setup(t)
	f.check(t, true)
	a := f.add(t, "甲/01.mkv", "一")
	if err := Discard(f.st, []store.File{a}); err != nil {
		t.Fatal(err)
	}
	month := time.Now().AddDate(0, 0, -40).UTC().Format(time.RFC3339)
	for _, q := range []string{
		`UPDATE all_files SET trashed_at = '` + month + `' WHERE trashed_at <> ''`,
		`UPDATE events SET at = '2020-01-01T00:00:00Z' WHERE id = (SELECT MIN(id) FROM events)`,
	} {
		if _, err := f.st.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	before, _, _ := f.st.ListEvents(store.EventFilter{Limit: 100})
	NewWatcher(f.st).purge(context.Background())
	after, _, err := f.st.ListEvents(store.EventFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if last := after[0]; last.Action != store.EventRemove || last.Via != store.ViaAuto || last.What != "清理回收站" {
		t.Fatalf("后台清掉的 = %+v", last)
	}
	if len(after) != len(before) || after[len(after)-1].ID == before[len(before)-1].ID { // 多一条删除，少一条过期的
		t.Fatalf("清理前 %d 条，清理后 %d 条", len(before), len(after))
	}
}
