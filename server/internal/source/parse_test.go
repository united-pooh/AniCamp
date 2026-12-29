package source

import "testing"

func TestParseTitle(t *testing.T) {
	cases := []struct {
		title string
		want  Parsed
	}{
		{"[LoliHouse] PSYREN -决战游戏- / PSYЯEN - 08 [WebRip 1080p HEVC-10bit AAC][简繁内封字幕]",
			Parsed{Subgroup: "LoliHouse", EpNo: 8, Resolution: "1080p", Codec: "HEVC-10bit", Lang: "zh-Hans+zh-Hant", Source: "WebRip"}},
		{"[搬运][Erai-raws]PSYREN~决战游戏~ 08|サイレン 08|PSYREN 08 (1080P 繁简中字 多国字幕)",
			Parsed{Subgroup: "Erai-raws", EpNo: 8, Resolution: "1080p", Lang: "zh-Hans+zh-Hant"}},
		{"[黒ネズミたち] PSYREN ～决战游戏～ / Psyren - 08 (ABEMA 1920x1080 AVC AAC MKV)",
			Parsed{Subgroup: "黒ネズミたち", EpNo: 8, Resolution: "1080p", Codec: "AVC", Source: "ABEMA"}},
		{"[Nix-Raws] PSYREN -决战游戏- / PSYREN -サイレン / PSYREN S01E05 [CR WEB-DL 1080p AVC AAC][简繁内封]",
			Parsed{Subgroup: "Nix-Raws", EpNo: 5, Resolution: "1080p", Codec: "AVC", Lang: "zh-Hans+zh-Hant", Source: "WEB-DL"}},
		{"【喵萌奶茶屋】★10月新番★[药屋少女的呢喃 / Kusuriya no Hitorigoto][25][1080p][简日双语][招募翻译]",
			Parsed{Subgroup: "喵萌奶茶屋", EpNo: 25, Resolution: "1080p", Lang: "zh-Hans"}},
		{"[ANi] 藥屋少女的呢喃 - 25 [1080P][Baha][WEB-DL][AAC AVC][CHT][MP4]",
			Parsed{Subgroup: "ANi", EpNo: 25, Resolution: "1080p", Codec: "AVC", Lang: "zh-Hant", Source: "WEB-DL"}},
		{"[Nekomoe kissaten&LoliHouse] Kusuriya no Hitorigoto - 03v2 [WebRip 1080p HEVC-10bit AAC ASSx2]",
			Parsed{Subgroup: "Nekomoe kissaten&LoliHouse", EpNo: 3, Version: 2, Resolution: "1080p", Codec: "HEVC-10bit", Source: "WebRip"}},
		{"[桜都字幕组] 某番 [05][1080p][简体内嵌]",
			Parsed{Subgroup: "桜都字幕组", EpNo: 5, Resolution: "1080p", Lang: "zh-Hans"}},
		{"[北宇治字幕组] 某番 第12话 [WebRip][1080p][简日内嵌]",
			Parsed{Subgroup: "北宇治字幕组", EpNo: 12, Resolution: "1080p", Lang: "zh-Hans", Source: "WebRip"}},
		{"[VCB-Studio] 某番 / Some Anime [01-12 Fin][Ma10p_1080p][x265_flac]",
			Parsed{Subgroup: "VCB-Studio", EpNo: 1, EpEnd: 12, IsCollection: true, Resolution: "1080p", Codec: "HEVC-10bit"}},
		{"[DBD-Raws][某番][01-24TV全集][1080P][BDRip][HEVC-10bit][FLAC][MKV]",
			Parsed{Subgroup: "DBD-Raws", EpNo: 1, EpEnd: 24, IsCollection: true, Resolution: "1080p", Codec: "HEVC-10bit", Source: "BDRip"}},
	}
	for _, c := range cases {
		got := ParseTitle(c.title)
		if got != c.want {
			t.Errorf("ParseTitle(%q)\n got  %+v\n want %+v", c.title, got, c.want)
		}
	}
}

func TestParseTitleSeasonDashIsNotCollection(t *testing.T) {
	p := ParseTitle("[字幕组] 某番 2 - 05 [1080p]")
	if p.IsCollection || p.EpNo != 5 {
		t.Fatalf("got %+v", p)
	}
}

// 番名末尾自带的数字不是集数：「Edgerunners 2 [WebRip]」是整季，不是第 2 集。
func TestParseTitleIgnoresTheNumberInTheName(t *testing.T) {
	names := []string{"赛博朋克：边缘行者 2", "Cyberpunk: Edgerunners 2", ""}
	for _, c := range []struct {
		title string
		want  float64
	}{
		{"[Zzz睡不醒代发][emm21539] Cyberpunk Edgerunners 2 [WebRip][Ma10p_2160p][x265_2eac3]", 0},
		{"[组] 赛博朋克：边缘行者 2 [1080p]", 0},
		{"[组] Cyberpunk Edgerunners 2 02 [1080p]", 2},
		{"[组] Cyberpunk Edgerunners 2 - 02 [1080p]", 2},
		{"[组] Cyberpunk Edgerunners 2 [02][1080p]", 2},
		{"[组] 别的写法 02 [1080p]", 2},
	} {
		if got := ParseTitle(c.title, names...).EpNo; got != c.want {
			t.Errorf("%s：第 %v 集，应为 %v", c.title, got, c.want)
		}
	}
}
