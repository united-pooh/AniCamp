package archive

import "testing"

// 发布标题和文件名用的是同一套写法，认出来的集数也要一样。
func TestEpisodeNumber(t *testing.T) {
	names := []string{"赛博朋克：边缘行者 2", "Cyberpunk: Edgerunners 2", "86", "One Piece"}
	for _, c := range []struct {
		in      string
		no      float64
		version int
	}{
		{"[Lilith-Raws] 药屋少女的呢喃 - 01 [Baha][WebDL 1080p AVC AAC][CHT][MP4]", 1, 0},
		{"[Sakurato] Title - 12.5 [1080p]", 12.5, 0},
		{"[Studio GreenTea] Kusuriya no Hitorigoto [49][WebRip][HEVC-10bit 1080p AAC ASSx2]", 49, 0},
		{"Title S01E03", 3, 0},
		{"Title.S01E05.1080p.WEB-DL", 5, 0},
		{"第 5 话", 5, 0},
		{"[组] 某番 第1153集 [1080p]", 1153, 0},
		{"[Group] Title EP07 [720p]", 7, 0},
		{"[Feibanyama] One Piece EP1155 [IQIYI WebRip 2160p HEVC OPUS]", 1155, 0},
		{"[Group] One Piece - 1153 [1080p]", 1153, 0},
		{"[Group] One Piece - 1080 [1080p]", 1080, 0},
		{"[Group] One Piece - 720 [1080p]", 720, 0},
		{"[Group] Title [03v2][1080p]", 3, 2},
		{"[Group] Title - 03v2 [1080p]", 3, 2},
		{"[Group]_Title_-_07_[1080p]", 7, 0},
		{"[Group] Title-07[1080p]", 7, 0},
		{"[Group] Title [12 END][1080p]", 12, 0},
		{"01", 1, 0},
		{"02v2 [1080p]", 2, 2},
		{"03. 标题", 3, 0},
		{"[组] 赛博朋克 边缘行者 2 [02][1080p]", 2, 0},
		{"[组] Cyberpunk Edgerunners 2 02 [1080p]", 2, 0},
		{"[86] 86 - 05 [1080p]", 5, 0},
		// 下面这些都不是集数
		{"[Group] Title [1080p][2024]", 0, 0},
		{"[Group] Title [1080][1998]", 0, 0},
		{"[Group] Title 720 (x265)", 0, 0},
		{"[组] 赛博朋克 边缘行者 2 [1080p]", 0, 0},
		{"86 [1080p]", 0, 0},
		{"5-toubun no Hanayome Movie [1080p]", 0, 0},
		{"某剧场版 [BDRip 1920x1080 HEVC-10bit FLAC 5.1]", 0, 0},
	} {
		if no, v := EpisodeNumber(c.in, names...); no != c.no || v != c.version {
			t.Errorf("%s\n  认成第 %v 集 v%d，应为第 %v 集 v%d", c.in, no, v, c.no, c.version)
		}
	}
}

// 番名里带数字的续作：文件名里只有番名时，不能把「2」当成第 2 集。
func TestClassifyKnowsTheName(t *testing.T) {
	names := []string{"Cyberpunk: Edgerunners 2"}
	for in, want := range map[string]float64{
		"[组] Cyberpunk Edgerunners 2 [1080p].mkv":      0,
		"[组] Cyberpunk Edgerunners 2 - 03 [1080p].mkv": 3,
		"[组] Cyberpunk Edgerunners 2 - 03 [1080p].ass": 3,
		"SPs/[组] Cyberpunk Edgerunners 2 [SP02v2].mkv": 2,
	} {
		if got := Classify(in, names...); got.EpisodeNo != want {
			t.Errorf("%s → %+v，应为第 %v 集", in, got, want)
		}
	}
}
