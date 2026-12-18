package catalog

import "testing"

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
