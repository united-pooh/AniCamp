package store

import (
	"reflect"
	"testing"
)

func TestNextEpisodesMatchesSingleLookups(t *testing.T) {
	st := openTemp(t)
	u, err := st.CreateUser("u", "secret1", true)
	if err != nil {
		t.Fatal(err)
	}
	var files []int64
	for w := int64(1); w <= 2; w++ {
		work, _ := st.UpsertWork(&Work{BgmSubjectID: w, TitleCN: "番"})
		for i := int64(1); i <= 2; i++ {
			ep, err := st.UpsertEpisode(&Episode{WorkID: work, BgmEpID: w*10 + i, Type: EpMain, Sort: float64(i), EpNo: float64(i), Title: "标题"})
			if err != nil {
				t.Fatal(err)
			}
			f, err := st.InsertFile(&File{WorkID: work, EpisodeID: ep, Role: RoleMain, Path: "e.mkv"})
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, f)
			if i == 1 {
				if err := st.UpsertProgress(&Progress{UserID: u.ID, WorkID: work, EpisodeID: ep, FileID: f, PositionSec: 60, DurationSec: 1400}); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	got, err := st.NextEpisodes(u.ID, append(files, 999))
	if err != nil || len(got) != len(files) {
		t.Fatalf("查到 %d 个文件（%v），应为 %d", len(got), err, len(files))
	}
	for i, id := range files {
		f, _ := st.GetFile(id)
		ep, _ := st.GetEpisode(f.EpisodeID)
		n := got[id]
		if !reflect.DeepEqual(n.File, *f) || !reflect.DeepEqual(n.Episode, *ep) {
			t.Errorf("文件 %d：一起查和单独查的不一样\n%+v\n%+v", id, n, f)
		}
		if watched := i%2 == 0; (n.Progress != nil) != watched || (watched && n.Progress.PositionSec != 60) {
			t.Errorf("文件 %d 的进度 = %+v", id, n.Progress)
		}
	}
	if other, _ := st.NextEpisodes(u.ID+1, files); other[files[0]].Progress != nil {
		t.Error("带出了别人的进度")
	}
}
