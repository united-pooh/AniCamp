package catalog

import (
	"testing"

	"github.com/united-pooh/anicamp/server/internal/meta"
)

func TestSeriesName(t *testing.T) {
	cases := map[string]string{
		"黑色五叶草 第二季":                     "黑色五叶草",
		"药屋少女的呢喃 第2季":                   "药屋少女的呢喃",
		"赛博朋克：边缘行者 2":                   "赛博朋克：边缘行者",
		"Black Clover Season 2":         "Black Clover",
		"葬送的芙莉莲 第二季 第2部分":               "葬送的芙莉莲",
		"间谍过家家":                         "间谍过家家",
		"Re:从零开始的异世界生活 第三季":             "Re:从零开始的异世界生活",
		"86 -不存在的战区-":                   "86 -不存在的战区-",
		"进击的巨人 The Final Season Part 2": "进击的巨人 The Final Season",
	}
	for in, want := range cases {
		if got := SeriesName(in); got != want {
			t.Errorf("SeriesName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWorkStatusFromSubjectDate(t *testing.T) {
	s := &Syncer{bd: &BangumiData{}}
	cases := map[string]string{
		"":           "NOT_YET_RELEASED", // 还没定档：不能当成已完结，否则没日期的集全算「已播出」
		"2099-01-01": "NOT_YET_RELEASED",
		"2010-04-01": "FINISHED",
	}
	for date, want := range cases {
		w := s.workFromSubject(&meta.Subject{ID: 1, Name: "x", Date: date}, nil, importOpts{})
		if w.Status != want {
			t.Errorf("date %q → %s, want %s", date, w.Status, want)
		}
	}
	if w := s.workFromSubject(&meta.Subject{ID: 1, Name: "x"}, nil, importOpts{airing: true}); w.Status != "RELEASING" {
		t.Errorf("airing → %s", w.Status)
	}
}
