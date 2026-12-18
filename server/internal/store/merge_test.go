package store

import (
	"path/filepath"
	"testing"
)

// B2 关联合并：把误建的作品（比如手动导入时选错的条目）的下载、索引、进度、收藏并到正确的作品上。
func TestMergeWorks(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, _ := st.CreateUser("u", "secret1", true)

	into, _ := st.UpsertWork(&Work{BgmSubjectID: 1, TitleCN: "正确的作品"})
	from, _ := st.UpsertWork(&Work{BgmSubjectID: 2, TitleCN: "误建的作品"})
	in1, _ := st.UpsertEpisode(&Episode{WorkID: into, BgmEpID: 11, Type: EpMain, Sort: 1, EpNo: 1})
	fr1, _ := st.UpsertEpisode(&Episode{WorkID: from, BgmEpID: 21, Type: EpMain, Sort: 1, EpNo: 1})
	fr9, _ := st.UpsertEpisode(&Episode{WorkID: from, BgmEpID: 29, Type: EpSP, Sort: 9, EpNo: 9})

	rel, _, _ := st.UpsertRelease(&Release{EpisodeID: fr1, Subgroup: "A", Infohash: "h1"})
	tid, _ := st.InsertTask(&Task{WorkID: from, EpisodeID: fr1, ReleaseID: rel, Downloader: "fake", Status: TaskCompleted})
	fid, _ := st.InsertFile(&File{WorkID: from, EpisodeID: fr1, ReleaseID: rel, Role: RoleMain, RelPath: "a.mkv", TaskID: tid})
	_ = st.UpsertProgress(&Progress{UserID: u.ID, WorkID: from, EpisodeID: fr1, PositionSec: 100, DurationSec: 1400})
	_ = st.SetCollectionStatus(u.ID, from, ColDoing)
	_ = st.SetFavorite(u.ID, from, true)

	if err := st.MergeWorks(from, into); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetWork(from); err != ErrNotFound {
		t.Fatalf("source work should be gone, err = %v", err)
	}
	f, err := st.GetFile(fid)
	if err != nil || f.WorkID != into || f.EpisodeID != in1 {
		t.Fatalf("file not moved: %+v %v", f, err)
	}
	task, err := st.GetTask(tid)
	if err != nil || task.WorkID != into || task.EpisodeID != in1 {
		t.Fatalf("task not moved (cascade deleted?): %+v %v", task, err)
	}
	prog, _ := st.ProgressForWork(u.ID, into)
	if len(prog) != 1 || prog[0].EpisodeID != in1 || prog[0].PositionSec != 100 {
		t.Fatalf("progress not moved: %+v", prog)
	}
	c, _ := st.Collection(u.ID, into)
	if c.Status != ColDoing || !c.Favorite {
		t.Fatalf("collection not merged: %+v", c)
	}
	// 目标作品没有对应章节的（SP09）整条搬过去
	eps, _ := st.ListEpisodes(into)
	found := false
	for _, e := range eps {
		if e.ID == fr9 && e.WorkID == into {
			found = true
		}
	}
	if !found {
		t.Fatalf("unmatched episode not moved: %+v", eps)
	}
}
