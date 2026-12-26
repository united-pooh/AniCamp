package media

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// 菜单每次都一样长：原片码率没超过的档位也列出来，标成和原画一样。
func TestQualityOptions(t *testing.T) {
	c := DefaultTranscodeConfig()
	all := []string{"100m", "50m", "25m", "10m", "1080p", "720p", "480p", "360p"}
	cases := []struct {
		name    string
		bitrate int
		same    []string
	}{
		{"BD 原盘 35 Mbps", 35000, []string{"100m", "50m"}},
		{"1080p WebRip 3.2 Mbps", 3200, []string{"100m", "50m", "25m", "10m", "1080p"}},
		{"正好等于上限也不算超", 10000, []string{"100m", "50m", "25m", "10m"}},
		{"很小的片子", 500, all},
		{"码率探测不到：不敢说和原画一样", 0, nil},
	}
	for _, tc := range cases {
		var ids, same []string
		for _, o := range c.optionsFor(&ProbeInfo{Width: 1920, Height: 1080, BitrateKbps: tc.bitrate}) {
			ids = append(ids, o.ID)
			if o.SameAsOriginal {
				same = append(same, o.ID)
			}
		}
		if !reflect.DeepEqual(ids, all) || !reflect.DeepEqual(same, tc.same) {
			t.Errorf("%s：档位 %v，同原画 %v，应为 %v", tc.name, ids, same, tc.same)
		}
	}
	c.Qualities[1].Enabled = false
	if got := c.optionsFor(&ProbeInfo{BitrateKbps: 3000}); len(got) != 7 || got[1].ID != "25m" {
		t.Errorf("关掉的档位不该出现：%+v", got)
	}
}

// 所选码率装得下原片时不重新编码；装不下、或浏览器要求换编码时才转，并且守住上限。
func TestTierKeepsOriginalWhenItFits(t *testing.T) {
	c := DefaultTranscodeConfig()
	src := func(codec string, kbps int) *ProbeInfo {
		return &ProbeInfo{VideoCodec: codec, PixFmt: "yuv420p", Width: 1920, Height: 1080, BitrateKbps: kbps}
	}
	cases := []struct {
		name, quality string
		info          *ProbeInfo
		copy          bool
		height, kbps  int
	}{
		{"H.264 3 Mbps 选 25 Mbps", "25m", src("h264", 3000), true, 0, 25000},
		{"H.264 40 Mbps 选 25 Mbps", "25m", src("h264", 40000), false, 0, 25000},
		{"HEVC 3 Mbps 选 25 Mbps：编码要换", "25m", src("hevc", 3000), false, 0, 25000},
		{"H.264 3 Mbps 选 720p", "720p", src("h264", 3000), false, 720, 2500},
		{"码率未知", "100m", src("h264", 0), false, 0, 100000},
		{"自动", QualityAuto, src("h264", 40000), true, 0, 0},
	}
	for _, tc := range cases {
		s, err := c.spec(tc.info, tc.quality, TargetH264, 0, false)
		if err != nil {
			t.Fatal(err)
		}
		if s.copyVideo != tc.copy || s.height != tc.height || s.videoKbps != tc.kbps {
			t.Errorf("%s：%+v", tc.name, s)
		}
		if tc.height == 0 && s.audioKbps != c.AudioKbps {
			t.Errorf("%s：保持分辨率的档位不该压低音频：%d", tc.name, s.audioKbps)
		}
	}
	if _, err := c.spec(src("h264", 3000), "8k", TargetH264, 0, false); err == nil {
		t.Error("没有的档位应该报错")
	}
}

// 浏览器解得了原片时只换封装，不管设置里的目标格式；要降画质、或装不进 MP4 时照旧按目标格式转。
func TestKeepOriginalVideo(t *testing.T) {
	src := func(codec, pix string, kbps int) *ProbeInfo {
		return &ProbeInfo{VideoCodec: codec, PixFmt: pix, Width: 1920, Height: 1080, BitrateKbps: kbps}
	}
	cases := []struct {
		name, quality, target string
		info                  *ProbeInfo
		copy                  bool
		want                  string
	}{
		{"HEVC 原画，目标 H.264", QualityOriginal, TargetH264, src("hevc", "yuv420p10le", 3000), true, TargetHEVC},
		{"H.264 自动，目标 HEVC", QualityAuto, TargetHEVC, src("h264", "yuv420p", 3000), true, TargetH264},
		{"AV1 原画", "", TargetH264, src("av1", "yuv420p10le", 3000), true, "av1"},
		{"HEVC 1 Mbps 选 720p：码率没超", "720p", TargetH264, src("hevc", "yuv420p10le", 1000), true, TargetHEVC},
		{"HEVC 3 Mbps 选 720p：要降", "720p", TargetH264, src("hevc", "yuv420p10le", 3000), false, TargetH264},
		{"Hi10P 装进去也放不了", QualityOriginal, TargetH264, src("h264", "yuv420p10le", 3000), false, TargetH264},
		{"MPEG-2", QualityOriginal, TargetHEVC, src("mpeg2video", "yuv420p", 3000), false, TargetHEVC},
	}
	c := DefaultTranscodeConfig()
	for _, tc := range cases {
		s, err := c.spec(tc.info, tc.quality, tc.target, 0, true)
		if err != nil {
			t.Fatal(err)
		}
		if s.copyVideo != tc.copy || s.target != tc.want {
			t.Errorf("%s：copy=%v target=%s", tc.name, s.copyVideo, s.target)
		}
		if tc.copy && s.audioKbps != c.AudioKbps {
			t.Errorf("%s：看的是原画，不该压低音频：%d", tc.name, s.audioKbps)
		}
	}
}

func TestCopyOnlyWhenBrowserCanDecode(t *testing.T) {
	cases := []struct {
		codec, pix, target string
		want               bool
	}{
		{"h264", "yuv420p", TargetH264, true},
		{"h264", "yuv420p10le", TargetH264, false}, // Hi10P
		{"hevc", "yuv420p10le", TargetH264, false},
		{"hevc", "yuv420p10le", TargetHEVC, true},
		{"av1", "yuv420p", TargetH264, false},
		{"av1", "yuv420p10le", "av1", true},
		{"vp9", "yuv444p", "vp9", false},
		{"mpeg2video", "yuv420p", "mpeg2video", false},
	}
	for _, c := range cases {
		if got := canCopyVideo(&ProbeInfo{VideoCodec: c.codec, PixFmt: c.pix}, c.target); got != c.want {
			t.Errorf("%s %s → %s = %v", c.codec, c.pix, c.target, got)
		}
	}
}

func TestConfigDefaultsAndValidate(t *testing.T) {
	if got := (TranscodeConfig{}).WithDefaults(); !reflect.DeepEqual(got, DefaultTranscodeConfig()) {
		t.Errorf("空设置应等于默认值：%+v", got)
	}
	c := TranscodeConfig{Rules: map[string]string{"av1": RuleAlways}, Qualities: []Quality{{ID: "720p", VideoKbps: 1800, Enabled: false}}}.WithDefaults()
	if c.Rules["av1"] != RuleAlways || c.Rules["hevc"] != RuleAuto || len(c.Qualities) != 8 || c.Qualities[5].VideoKbps != 1800 || c.Qualities[5].Enabled {
		t.Errorf("要保留改过的、补上没有的：%+v", c)
	}
	if err := DefaultTranscodeConfig().Validate(); err != nil {
		t.Errorf("默认值应该合法：%v", err)
	}
	bad := map[string]func(*TranscodeConfig){
		"目标格式":    func(c *TranscodeConfig) { c.Target = "gif" },
		"规则":      func(c *TranscodeConfig) { c.Rules["av1"] = "maybe" },
		"默认画质不存在": func(c *TranscodeConfig) { c.DefaultQuality = "8k" },
		"默认画质没启用": func(c *TranscodeConfig) { c.DefaultQuality = "720p"; c.Qualities[5].Enabled = false },
		"码率":      func(c *TranscodeConfig) { c.Qualities[0].VideoKbps = 5 },
		"编码速度":    func(c *TranscodeConfig) { c.Preset = "-f" },
		"线程":      func(c *TranscodeConfig) { c.Threads = -1 },
		"缓存上限":    func(c *TranscodeConfig) { c.CacheLimitGB = -5 },
		"音频码率":    func(c *TranscodeConfig) { c.AudioKbps = 9999 },
	}
	for name, change := range bad {
		c := DefaultTranscodeConfig()
		change(&c)
		if c.Validate() == nil {
			t.Errorf("%s无效时应该报错", name)
		}
	}
}

func TestCodecString(t *testing.T) {
	cases := []struct {
		codec, profile, pix string
		level               int
		want                string
	}{
		{"h264", "High", "yuv420p", 40, "avc1.640028"},
		{"h264", "High 10", "yuv420p10le", 51, "avc1.6E0033"},
		{"hevc", "Main 10", "yuv420p10le", 120, "hvc1.2.4.L120.B0"},
		{"av1", "Main", "yuv420p10le", 8, "av01.0.08M.10"},
		{"vp9", "Profile 0", "yuv420p", -99, "vp09.00.40.08"},
		{"mpeg2video", "Main", "yuv420p", 8, ""},
	}
	for _, c := range cases {
		if got := codecString(c.codec, c.profile, c.pix, c.level); got != c.want {
			t.Errorf("%s %s = %q，应为 %q", c.codec, c.profile, got, c.want)
		}
	}
}

func TestKeyframeBounds(t *testing.T) {
	if got := keyframeBounds([]float64{0, 2, 6.5, 9, 12, 13, 19.5, 20}, 20.2); !reflect.DeepEqual(got, []float64{0, 6.5, 12, 19.5}) {
		t.Errorf("bounds = %v", got)
	}
	if keyframeBounds([]float64{0, 40}, 60) != nil {
		t.Error("关键帧太稀时应改为重新编码")
	}
	if keyframeBounds([]float64{5, 10}, 60) != nil || keyframeBounds(nil, 60) != nil {
		t.Error("开头没有关键帧时应改为重新编码")
	}
}

func TestParseSegName(t *testing.T) {
	for name, want := range map[string]int{
		"seg00012.m4s": 12, "seg-0001.m4s": -1, "seg+0001.m4s": -1, "seg1.m4s": -1, "seg00001.ts": -1, "../seg00001.m4s": -1, "init.mp4": -1,
	} {
		if got := ParseSegName(name); got != want {
			t.Errorf("%s = %d，应为 %d", name, got, want)
		}
	}
}

// 现成编译好的 ffmpeg 放在指定目录时，优先于系统里装的。
func TestFindToolPrefersBundled(t *testing.T) {
	dir := t.TempDir()
	want := filepath.Join(dir, "ffmpeg")
	if err := os.WriteFile(want, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANICAMP_FFMPEG_DIR", dir)
	if got := findTool("ffmpeg"); got != want {
		t.Errorf("findTool = %q，应为 %q", got, want)
	}
}

// 缩放后的尺寸：等比、不超过画框、不放大、都是偶数。
func TestScaleFilter(t *testing.T) {
	t.Parallel()
	m := newTestService(t)
	for _, c := range []struct{ in, want string }{
		{"1920x1080", "854x480"}, {"1920x800", "854x356"}, {"1440x1080", "640x480"}, {"320x240", "320x240"},
	} {
		out, err := exec.Command(m.ffmpeg, "-v", "error", "-f", "lavfi", "-i", "color=size="+c.in+":duration=0.1", "-frames:v", "1",
			"-vf", encodeSpec{height: 480}.filter()+",showinfo", "-f", "null", "-", "-loglevel", "info").CombinedOutput()
		if err != nil || !strings.Contains(string(out), " s:"+c.want+" ") {
			t.Errorf("%s 缩到 480p 应为 %s：%v %s", c.in, c.want, err, out)
		}
	}
}

// 播放信息面板里的规格和真正启动 ffmpeg 的参数必须是同一份。
func TestPlanMatchesArgs(t *testing.T) {
	c := DefaultTranscodeConfig()
	hevc := &ProbeInfo{VideoCodec: "hevc", PixFmt: "yuv420p10le", Width: 1920, Height: 1080, BitrateKbps: 40000,
		Audio: []Track{{Index: 0, Codec: "flac"}, {Index: 1, Codec: "ac3"}}}
	cases := []struct {
		name, quality, target string
		action, encoder       string
		height, maxKbps, aac  int
	}{
		{"原画转 H.264", QualityOriginal, TargetH264, "transcode", "libx264", 0, 0, 192},
		{"720p", "720p", TargetH264, "transcode", "libx264", 720, 2500, 128},
		{"原画已是 HEVC", QualityOriginal, TargetHEVC, "copy", "", 0, 0, 192},
		{"25 Mbps", "25m", TargetH264, "transcode", "libx264", 0, 25000, 192},
		{"480p 转 HEVC", "480p", TargetHEVC, "transcode", "libx265", 480, 1200, 96},
	}
	for _, tc := range cases {
		s, err := c.spec(hevc, tc.quality, tc.target, 1, false)
		if err != nil {
			t.Fatal(err)
		}
		p, args := s.plan(hevc), strings.Join(s.args("/data/a.mkv", 0), " ")
		v := p.Video
		if v.Action != tc.action || v.Encoder != tc.encoder || v.Height != tc.height || v.MaxKbps != tc.maxKbps {
			t.Errorf("%s：视频 = %+v", tc.name, v)
		}
		if p.Audio.BitRate != tc.aac*1000 || p.Audio.SourceTrack != 1 || p.Audio.SourceCodec != "ac3" {
			t.Errorf("%s：音频 = %+v", tc.name, p.Audio)
		}
		want := []string{"-map 0:a:1?", "-b:a " + strconv.Itoa(tc.aac) + "k"}
		if tc.action == "copy" {
			want = append(want, "-c:v copy")
		} else {
			want = append(want, "-c:v "+v.Encoder, "-crf "+strconv.Itoa(v.CRF), "-preset "+v.Preset, "-pix_fmt "+v.PixFmt)
		}
		for _, w := range want {
			if !strings.Contains(args, w) {
				t.Errorf("%s：实际参数里没有 %q：%s", tc.name, w, args)
			}
		}
		if strings.Contains(p.Command, "/data/a.mkv") || p.Command != "ffmpeg "+strings.Replace(args, "/data/a.mkv", "<源文件>", 1) {
			t.Errorf("%s：展示的命令 = %s", tc.name, p.Command)
		}
	}
}
