package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

// openAt 建一个停在旧版本的库。
func openAt(t *testing.T, path string, version int, fill func(st *Store)) {
	t.Helper()
	all, recorded := migrations, eventTables
	migrations, eventTables = all[:version], nil // 那时候还没有改动记录
	defer func() { migrations, eventTables = all, recorded }()
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if fill != nil {
		fill(st)
	}
}

func userVersion(t *testing.T, db *sql.DB) (v int) {
	t.Helper()
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestBeforeUpgradeRunsOnOldDatabaseOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	var from []int
	hook := BeforeUpgrade(func(db *sql.DB, v int) error {
		if got := userVersion(t, db); got != v {
			t.Errorf("备份时库已经是版本 %d，应当还没动（%d）", got, v)
		}
		from = append(from, v)
		return nil
	})
	st, err := Open(path, hook)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	if len(from) != 0 {
		t.Fatalf("新建的库没有东西要备份，却触发了 %v", from)
	}

	old := filepath.Join(t.TempDir(), "old.db")
	last := len(migrations) - 1
	openAt(t, old, last, nil)
	for range 2 { // 第二次已经是最新版本，不再触发
		if st, err = Open(old, hook); err != nil {
			t.Fatal(err)
		}
		st.Close()
	}
	if len(from) != 1 || from[0] != last {
		t.Fatalf("触发 = %v，want 一次 [%d]", from, last)
	}
}

func TestUpgradeStopsWhenBackupFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	last := len(migrations) - 1
	openAt(t, path, last, nil)
	boom := errors.New("磁盘满了")
	if _, err := Open(path, BeforeUpgrade(func(*sql.DB, int) error { return boom })); !errors.Is(err, boom) {
		t.Fatalf("备份不成就不该升级，err = %v", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if v := userVersion(t, db); v != last {
		t.Fatalf("库被升到了版本 %d，应当停在 %d", v, last)
	}
}

// 几步升级里有一步失败，整次都不算：库停在原来的版本，旧程序还能打开。
func TestFailedUpgradeLeavesOldVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	base := len(migrations)
	openAt(t, path, base, nil)
	all := migrations
	defer func() { migrations = all }()
	migrations = append(all[:base:base], []string{`CREATE TABLE half (id INTEGER)`}, []string{`这句不是 SQL`})
	if _, err := Open(path); err == nil {
		t.Fatal("应当报错")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = 'half'`).Scan(&n)
	if v := userVersion(t, db); v != base || n != 0 {
		t.Fatalf("版本 = %d、半截的表 %d 张，want %d、0", v, n, base)
	}
}
