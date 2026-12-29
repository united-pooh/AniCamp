package archive

import "testing"

// §10 验收 6：vcb-s 形态合集——正片进 01..N、SP 进特别篇、NCOP/NCED 不参与集数、
// CDs/Scans 被忽略、文件未被改名。
func TestClassifyVCBSCollection(t *testing.T) {
	paths := []string{
		"[VCB-Studio] Kusuriya no Hitorigoto 2 - 01 [1080p][HEVC-10bit].mkv",
		"[VCB-Studio] Kusuriya no Hitorigoto 2 - 02 [1080p][HEVC-10bit].mkv",
		"[VCB-Studio] Kusuriya no Hitorigoto 2 - 12 [1080p][HEVC-10bit].mkv",
		"[VCB-Studio] Kusuriya no Hitorigoto 2 - SP01 [1080p][HEVC-10bit].mkv",
		"[VCB-Studio] Kusuriya no Hitorigoto 2 - NCOP [1080p].mkv",
		"[VCB-Studio] Kusuriya no Hitorigoto 2 - NCED [1080p].mkv",
		"CDs/01. Kusuriya no Hitorigoto.flac",
		"Scans/cover_01.jpg",
		"Scans/back_02.png",
	}
	got := ClassifyAll(paths)

	want := []struct {
		role string
		kind Kind
		epNo float64
	}{
		{"main", KindMain, 1},
		{"main", KindMain, 2},
		{"main", KindMain, 12},
		{"sp", KindSP, 1},
		{"extra", KindOP, 0},
		{"extra", KindED, 0},
		{"ignored", KindOther, 0},
		{"ignored", KindOther, 0},
		{"ignored", KindOther, 0},
	}
	for i, w := range want {
		if got[i].Role != w.role || got[i].Kind != w.kind || got[i].EpisodeNo != w.epNo {
			t.Errorf("%s\n  got  role=%s kind=%s ep=%v\n  want role=%s kind=%s ep=%v",
				paths[i], got[i].Role, got[i].Kind, got[i].EpisodeNo, w.role, w.kind, w.epNo)
		}
	}

	if !IsCollection(got) {
		t.Error("应判定为合集")
	}
	// 忽略项不入库：正片/SP/附加之外都应被过滤掉。
	indexed := 0
	for _, c := range got {
		if c.Role != "ignored" {
			indexed++
		}
	}
	if indexed != 6 {
		t.Errorf("入库条目数 = %d, want 6", indexed)
	}
}

func TestClassifyEpisodeNumbers(t *testing.T) {
	cases := []struct {
		path string
		role string
		epNo float64
	}{
		{"[Lilith-Raws] 药屋少女的呢喃 - 01 [Baha][WebDL 1080p AVC AAC][CHT][MP4].mp4", "main", 1},
		{"[Sakurato] Title - 12.5 [1080p].mkv", "main", 12.5},
		{"Title S01E03.mkv", "main", 3},
		{"第 5 话.mkv", "main", 5},
		{"[Group] Title EP07 [720p].mkv", "main", 7},
		{"[Group] Title [1080p][2024].mkv", "main", 0}, // 不能把分辨率/年份当集号
		{"Extras/PV01.mkv", "extra", 1},
		{"Specials/OVA 2.mkv", "sp", 2},
		{"[Group] Title - 01.ass", "sub", 1},
		{"[Group] Title - 01.sup", "ignored", 0},
		{"readme.txt", "ignored", 0},
	}
	for _, c := range cases {
		got := Classify(c.path)
		if got.Role != c.role || got.EpisodeNo != c.epNo {
			t.Errorf("%s → role=%s ep=%v, want role=%s ep=%v", c.path, got.Role, got.EpisodeNo, c.role, c.epNo)
		}
	}
}

func TestLogicalName(t *testing.T) {
	cases := []struct {
		kind Kind
		epNo float64
		want string
	}{
		{KindMain, 1, "《药屋少女的呢喃》 - S01E01"},
		{KindMain, 12.5, "《药屋少女的呢喃》 - S01E12.5"},
		{KindSP, 1, "《药屋少女的呢喃》 - S01SP01"},
		{KindOP, 1, "《药屋少女的呢喃》 - OP01"},
		{KindED, 2, "《药屋少女的呢喃》 - ED02"},
	}
	for _, c := range cases {
		if got := LogicalName("药屋少女的呢喃", 1, c.kind, c.epNo); got != c.want {
			t.Errorf("LogicalName(%v,%v) = %q, want %q", c.kind, c.epNo, got, c.want)
		}
	}
}

func TestWorkDirAndSanitize(t *testing.T) {
	if got := WorkDir("药屋少女系列", "药屋少女的呢喃"); got != "药屋少女系列/药屋少女的呢喃" {
		t.Errorf("WorkDir = %q", got)
	}
	if got := WorkDir("", "A/B:C"); got != "A B C" {
		t.Errorf("WorkDir sanitize = %q", got)
	}
}

func TestSeasonFromChineseTitle(t *testing.T) {
	cases := map[string]int{
		"黑色五叶草 第二季":   2,
		"药屋少女的呢喃 第3季": 3,
		"某作品 第十二期":    12,
		"赛博朋克：边缘行者 2": 2,
		"间谍过家家":       1,
	}
	for in, want := range cases {
		if got := SeasonFromTitle(in); got != want {
			t.Errorf("SeasonFromTitle(%q) = %d, want %d", in, got, want)
		}
	}
}

// 番名里带 Art、Music 的目录不是画集和音乐。
func TestTitleWordsAreNotScanFolders(t *testing.T) {
	for path, want := range map[string]string{
		"[VCB-Studio] Sword Art Online/[VCB-Studio] Sword Art Online [01][1080p].mkv": "main",
		"Music Girls/01.mkv": "main",
		"某番/Art/01.mkv":      "ignored",
		"某番/[Music]/01.mkv":  "ignored",
		"某番/BD Scans/01.mkv": "ignored",
	} {
		if got := Classify(path).Role; got != want {
			t.Errorf("%s 认成 %s，应为 %s", path, got, want)
		}
	}
}
