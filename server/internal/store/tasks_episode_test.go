package store

import (
	"path/filepath"
	"testing"
)

// 剧集详情页只要直接挂在这一集上的任务，新的在前，不能混进别的集。
func TestListTasksByEpisode(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	w, _ := st.UpsertWork(&Work{BgmSubjectID: 1, TitleCN: "x"})
	e1, _ := st.UpsertEpisode(&Episode{WorkID: w, BgmEpID: 1, Type: EpMain, Sort: 1, EpNo: 1})
	e2, _ := st.UpsertEpisode(&Episode{WorkID: w, BgmEpID: 2, Type: EpMain, Sort: 2, EpNo: 2})
	r1, _, _ := st.UpsertRelease(&Release{EpisodeID: e1, Subgroup: "A", Infohash: "a"})
	r2, _, _ := st.UpsertRelease(&Release{EpisodeID: e2, Subgroup: "A", Infohash: "b"})
	first, _ := st.InsertTask(&Task{WorkID: w, EpisodeID: e1, ReleaseID: r1, Downloader: "fake", Status: TaskFailed})
	second, _ := st.InsertTask(&Task{WorkID: w, EpisodeID: e1, ReleaseID: r1, Downloader: "fake", Status: TaskCompleted})
	_, _ = st.InsertTask(&Task{WorkID: w, EpisodeID: e2, ReleaseID: r2, Downloader: "fake", Status: TaskCompleted})

	got, err := st.ListTasksByEpisode(e1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != second || got[1].ID != first {
		t.Fatalf("第 1 集的任务 = %+v", got)
	}
	if none, _ := st.ListTasksByEpisode(99999); len(none) != 0 {
		t.Errorf("不存在的集应为空：%+v", none)
	}
}
