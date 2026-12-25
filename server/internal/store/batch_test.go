package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestBatchCommitsOrRollsBackTogether(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Batch(func(st *Store) error {
		if err := st.SetSetting("a", "1"); err != nil {
			return err
		}
		return st.SetSetting("b", "2")
	}); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("半路失败")
	if err := st.Batch(func(st *Store) error {
		if err := st.SetSetting("a", "改了"); err != nil {
			return err
		}
		return boom
	}); !errors.Is(err, boom) {
		t.Fatalf("应把错误原样返回，得到 %v", err)
	}
	a, _ := st.GetSetting("a")
	b, _ := st.GetSetting("b")
	if a != "1" || b != "2" {
		t.Errorf("a=%q b=%q，失败的那批应整批撤销", a, b)
	}
}

// 列表页对每一集、每个版本都要查有没有文件和任务，这些查询必须走索引。
func TestPerRowLookupsUseIndexes(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, q := range []string{
		`SELECT 1 FROM files WHERE episode_id = 1 AND role = 'main'`,
		`SELECT COUNT(*) FROM files WHERE release_id = 1`,
		`SELECT id FROM releases WHERE episode_id = 1`,
		`SELECT id FROM tasks WHERE release_id = 1 ORDER BY id DESC LIMIT 1`,
		`SELECT id FROM tasks WHERE work_id = 1 AND status IN ('waiting','downloading','paused')`,
	} {
		var a, b, c int
		var plan string
		if err := st.db.QueryRow(`EXPLAIN QUERY PLAN `+q).Scan(&a, &b, &c, &plan); err != nil {
			t.Fatal(err)
		}
		if len(plan) < 6 || plan[:6] != "SEARCH" {
			t.Errorf("%s\n没有走索引：%s", q, plan)
		}
	}
}
