package store

import (
	"fmt"
	"path/filepath"
	"testing"
)

// dump 把一张表里和某个文件有关的行原样读出来，以后加了新的列也比得到。
func dump(t *testing.T, st *Store, query string, args ...any) string {
	t.Helper()
	rows, err := st.db.Query(query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	out := ""
	for rows.Next() {
		vals, to := make([]any, len(cols)), make([]any, len(cols))
		for i := range vals {
			to[i] = &vals[i]
		}
		if err := rows.Scan(to...); err != nil {
			t.Fatal(err)
		}
		for i, c := range cols {
			out += fmt.Sprintf("%s=%v ", c, vals[i])
		}
		out += "\n"
	}
	return out
}

// 进回收站再恢复，所有信息都和删除前一样；在回收站里的时候，哪里都看不到它。
func TestTrashKeepsEverything(t *testing.T) {
	st := openTemp(t)
	w, _ := st.UpsertWork(&Work{BgmSubjectID: 1, TitleCN: "番"})
	ep, _ := st.UpsertEpisode(&Episode{WorkID: w, BgmEpID: 1, Type: EpMain, Sort: 1, EpNo: 1})
	rel, _, _ := st.UpsertRelease(&Release{EpisodeID: ep, Subgroup: "某组", Infohash: hashA, Origin: "mikan"})
	id, err := st.InsertFile(&File{WorkID: w, EpisodeID: ep, ReleaseID: rel, TaskID: 7, Role: RoleMain, Path: "a.mkv", Hash: "h", SizeBytes: 9})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertSkip(SkipSegment{FileID: id, Kind: "op", StartSec: 10, EndSec: 100, Source: SkipManual}); err != nil {
		t.Fatal(err)
	}
	all := func() string {
		return dump(t, st, `SELECT * FROM files WHERE id = ?`, id) + dump(t, st, `SELECT * FROM skip_segments WHERE file_id = ?`, id)
	}
	before := all()
	if err := st.TrashFile(id, ".anicamp/trash/x/a.mkv"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetFile(id); err != ErrNotFound {
		t.Fatalf("在回收站里的不该查得到：%v", err)
	}
	if list, _ := st.ListFiles(); len(list) != 0 {
		t.Fatalf("也不该列出来：%+v", list)
	}
	if list, _ := st.ListTrash(); len(list) != 1 || list[0].TrashPath != ".anicamp/trash/x/a.mkv" || list[0].DeletedAt == "" {
		t.Fatalf("回收站里应当有它：%+v", list)
	}
	if err := st.TrashFile(id, "y"); err != ErrNotFound {
		t.Fatalf("已经在回收站里的不能再放一次：%v", err)
	}
	if err := st.UntrashFile(id); err != nil {
		t.Fatal(err)
	}
	if after := all(); after != before {
		t.Fatalf("恢复后变了\n前 %s后 %s", before, after)
	}
	if err := st.DropTrash(id); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetFile(id); err != nil {
		t.Fatalf("清回收站不能碰没删的文件：%v", err)
	}
}

// 以前的回收站是另一张表，升级时并回来。
func TestOldTrashMovesIn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	openAt(t, path, 15, func(st *Store) {
		for _, q := range []string{
			`INSERT INTO works (id, title_cn, created_at, updated_at) VALUES (1, '甲', '', '')`,
			`INSERT INTO files (id, work_id, episode_id, role, path, added_at) VALUES (3, 1, 2, 'main', '在.mkv', '')`,
			`INSERT INTO skip_segments (file_id, kind, start_sec, end_sec, source, created_at) VALUES (3, 'op', 1, 2, 'manual', '')`,
			`INSERT INTO trash VALUES (4, 1, 2, 'main', '删.mkv', '《甲》', 5, 'h', '2026-01-01T00:00:00Z', '某组', '', '', '', '', '', 1, '.anicamp/trash/z/删.mkv', '2026-12-29T00:00:00Z')`,
		} {
			if _, err := st.db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
	})
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if list, _ := st.ListTrash(); len(list) != 1 || list[0].ID != 4 || list[0].TrashPath != ".anicamp/trash/z/删.mkv" || list[0].SizeBytes != 5 {
		t.Fatalf("回收站 = %+v", list)
	}
	if skips, _ := st.ListSkips(3); len(skips) != 1 {
		t.Fatalf("没删的文件，片头标记应当还在：%+v", skips)
	}
	if err := st.UntrashFile(4); err != nil {
		t.Fatal(err)
	}
	if f, err := st.GetFile(4); err != nil || f.Path != "删.mkv" || f.Subgroup != "某组" || !f.EpConfirmed {
		t.Fatalf("恢复出来 %+v %v", f, err)
	}
	if id, _ := st.InsertFile(&File{WorkID: 1, Path: "新.mkv", Role: RoleMain}); id != 5 {
		t.Fatalf("新文件编号 %d，不能和以前的重复", id)
	}
}
