package store

import (
	"os"
	"path/filepath"
	"testing"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// 升级时把「任务的绝对目录 + 文件的相对路径」换成文件自己的路径，连同字幕组和画质一起存到文件上。
func TestUpgradeGivesFilesTheirOwnPath(t *testing.T) {
	root := filepath.Join(t.TempDir(), "番剧")
	path := filepath.Join(t.TempDir(), "t.db")
	openAt(t, path, 9, func(st *Store) {
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO settings (key, value) VALUES ('archiveRoot', ?)`, []any{root + "/"}},
			{`INSERT INTO works (id, bgm_subject_id, title_cn, created_at, updated_at) VALUES (1, 1, '甲', '', ''), (2, 2, '乙', '', ''), (3, 3, '丙', '', '')`, nil},
			{`INSERT INTO episodes (id, work_id, bgm_ep_id, sort, ep_no) VALUES (1, 1, 1, 1, 1), (2, 2, 2, 1, 1), (3, 3, 3, 1, 1)`, nil},
			{`INSERT INTO releases (id, episode_id, subgroup, lang, resolution, codec, source, infohash) VALUES (1, 1, '某组', 'chs', '1080p', 'HEVC', 'WebRip', 'abc')`, nil},
			{`INSERT INTO releases (id, episode_id) VALUES (2, 2)`, nil},
			{`INSERT INTO tasks (id, work_id, episode_id, release_id, downloader, save_path, created_at, updated_at) VALUES
				(1, 1, 1, 1, 'fake', ?, '', ''), (2, 2, 2, 2, 'fake', '/别处/乙', '', '')`, []any{filepath.Join(root, "系列", "甲")}},
			{`INSERT INTO files (id, work_id, episode_id, release_id, rel_path, task_id, added_at) VALUES
				(1, 1, 1, 1, '合集/01.mkv', 1, ''), (2, 2, 2, 2, '01.mkv', 2, ''), (3, 3, 3, 0, '孤儿.mkv', 99, '')`, nil},
		} {
			if _, err := st.db.Exec(q.sql, q.args...); err != nil {
				t.Fatalf("%s：%v", q.sql, err)
			}
		}
	})
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	f, full, err := st.LocateFile(1)
	if err != nil || f.Path != "系列/甲/合集/01.mkv" || full != filepath.Join(root, "系列", "甲", "合集", "01.mkv") {
		t.Fatalf("根目录里的文件 = %+v %q %v", f, full, err)
	}
	if f.Subgroup != "某组" || f.Lang != "chs" || f.Resolution != "1080p" || f.Codec != "HEVC" || f.Source != "WebRip" || f.Infohash != "abc" {
		t.Fatalf("版本信息没有抄到文件上：%+v", f)
	}
	if f, full, _ = st.LocateFile(2); f.Path != "/别处/乙/01.mkv" || full != f.Path {
		t.Fatalf("根目录外的文件应保留绝对路径：%+v %q", f, full)
	}
	if f, _, _ = st.LocateFile(3); f.Path != "孤儿.mkv" {
		t.Fatalf("找不到目录的文件不要猜，得到 %q", f.Path)
	}
	for id, want := range map[int64]string{1: "系列/甲", 2: "", 3: ""} {
		if got, err := st.WorkDir(id); err != nil || got != want {
			t.Errorf("作品 %d 的目录 = %q %v，want %q", id, got, err, want)
		}
	}
}

// 任务、发布都删掉以后，视频照样找得到，也还知道是哪个字幕组的。
func TestFileOutlivesTaskAndRelease(t *testing.T) {
	st := newTestStore(t)
	root := t.TempDir()
	if err := st.SetSetting("archiveRoot", root); err != nil {
		t.Fatal(err)
	}
	w, _ := st.UpsertWork(&Work{BgmSubjectID: 1, TitleCN: "甲"})
	ep, _ := st.UpsertEpisode(&Episode{WorkID: w, BgmEpID: 1, Type: EpMain, Sort: 1, EpNo: 1})
	rel, _, _ := st.UpsertRelease(&Release{EpisodeID: ep, Subgroup: "某组", Resolution: "1080p", Infohash: "abc"})
	tid, _ := st.InsertTask(&Task{WorkID: w, EpisodeID: ep, ReleaseID: rel, Downloader: "fake", Status: TaskCompleted})
	id, err := st.InsertFile(&File{WorkID: w, EpisodeID: ep, ReleaseID: rel, Role: RoleMain, Path: "甲/01.mkv", TaskID: tid})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`DELETE FROM releases`); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.ListTasks(""); len(list) != 0 {
		t.Fatalf("任务应随发布一起删掉，还剩 %d 条", len(list))
	}
	f, full, err := st.LocateFile(id)
	if err != nil || full != filepath.Join(root, "甲", "01.mkv") || f.Subgroup != "某组" || f.Infohash != "abc" {
		t.Fatalf("文件 = %+v %q %v", f, full, err)
	}
}

func TestLocateNeedsArchiveRoot(t *testing.T) {
	st := newTestStore(t)
	w, _ := st.UpsertWork(&Work{BgmSubjectID: 1, TitleCN: "甲"})
	id, _ := st.InsertFile(&File{WorkID: w, Role: RoleMain, Path: "甲/01.mkv"})
	if _, full, err := st.LocateFile(id); err != ErrNoArchiveRoot {
		t.Fatalf("没设归档根目录时不能拼出相对当前目录的路径：%q %v", full, err)
	}
}

// 两部同名的番各用各的目录；已经定下的目录不再变。
func TestWorkDirsNeverShared(t *testing.T) {
	st := newTestStore(t)
	a, _ := st.UpsertWork(&Work{BgmSubjectID: 11, TitleCN: "同名"})
	b, _ := st.UpsertWork(&Work{BgmSubjectID: 22, TitleCN: "同名"})
	for _, c := range []struct {
		id   int64
		dir  string
		want string
	}{{a, "同名", "同名"}, {b, "同名", "同名 [22]"}, {a, "改过的名字", "同名"}, {b, "改过的名字", "同名 [22]"}} {
		if got, err := st.ClaimWorkDir(c.id, c.dir); err != nil || got != c.want {
			t.Errorf("作品 %d 要用 %q，得到 %q %v，want %q", c.id, c.dir, got, err, c.want)
		}
	}
}

func TestMergeKeepsArchiveDir(t *testing.T) {
	st := newTestStore(t)
	from, _ := st.UpsertWork(&Work{BgmSubjectID: 1, TitleCN: "甲"})
	into, _ := st.UpsertWork(&Work{BgmSubjectID: 2, TitleCN: "乙"})
	if _, err := st.ClaimWorkDir(from, "甲"); err != nil {
		t.Fatal(err)
	}
	if err := st.MergeWorks(from, into); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.WorkDir(into); got != "甲" {
		t.Fatalf("合并后接着用原来的目录，得到 %q", got)
	}
	if _, err := os.Stat("甲"); err == nil {
		t.Fatal("合并不该动磁盘")
	}
}
