package store

import "testing"

func TestListGaps(t *testing.T) {
	st := openTemp(t)
	a, _ := st.UpsertWork(&Work{BgmSubjectID: 1, TitleCN: "甲", Summary: "有", TmdbID: "tv/1"})
	b, _ := st.UpsertWork(&Work{BgmSubjectID: 2, TitleCN: "乙"})
	_ = st.SetWorkSource(b, 0, "pending", nil, "")
	var last int64
	for i := 1; i <= 3; i++ {
		last, _ = st.UpsertEpisode(&Episode{WorkID: a, BgmEpID: int64(i), Type: EpMain, Sort: float64(i), EpNo: float64(i), TitleOrig: "原題"})
	}
	_, _ = st.UpsertEpisode(&Episode{WorkID: b, BgmEpID: 9, Type: EpMain, Sort: 1, EpNo: 1, Title: "有标题", Summary: "有简介"})
	_, _ = st.UpsertEpisode(&Episode{WorkID: b, BgmEpID: 10, Type: EpPV, Sort: 1, EpNo: 1}) // PV 没有标题很正常
	_ = st.SetOverride(KindEpisode, last, FieldTitle, "改过的")

	for _, c := range []struct {
		kind         string
		work         int64
		offset, want int
		total        int
	}{
		{GapEpisodeTitle, 0, 0, 2, 2},
		{GapEpisodeTitle, 0, 1, 1, 2},
		{GapEpisodeTitle, b, 0, 0, 0},
		{GapEpisodeSummary, 0, 0, 3, 3},
		{GapWorkSummary, 0, 0, 1, 1},
		{GapMikan, 0, 0, 1, 1},
		{GapTmdb, 0, 0, 1, 1},
	} {
		items, total, err := st.ListGaps(c.kind, c.work, c.offset, 10)
		if err != nil || len(items) != c.want || total != c.total {
			t.Errorf("%s 作品 %d：%d 条，共 %d，%v", c.kind, c.work, len(items), total, err)
		}
	}
	items, _, _ := st.ListGaps(GapEpisodeTitle, a, 0, 1)
	if g := items[0]; g.Work != "甲" || g.Episode != "第 1 集" || g.TitleOrig != "原題" || g.EpisodeID == 0 {
		t.Errorf("缺口 = %+v", g)
	}
	if _, _, err := st.ListGaps("什么", 0, 0, 1); err == nil {
		t.Error("不认识的种类应当报错")
	}
}
