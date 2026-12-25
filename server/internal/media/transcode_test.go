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

func ids(opts []QualityOption) []string {
	out := []string{}
	for _, o := range opts {
		out = append(out, o.ID)
	}
	return out
}

func TestQualityOptions(t *testing.T) {
	c := DefaultTranscodeConfig()
	cases := []struct {
		name          string
		w, h, bitrate int
		want          []string
	}{
		{"1080p 高码率原片：同分辨率也能省流量", 1920, 1080, 10000, []string{"1080p", "720p", "480p", "360p"}},
		{"1080p 低码率（AV1 / HEVC）：再给 1080p 没意义", 1920, 1080, 2000, []string{"720p", "480p", "360p"}},
		{"4K", 3840, 2160, 0, []string{"1080p", "720p", "480p", "360p"}},
		{"宽幅 1920x800 也算 1080p 档", 1920, 800, 9000, []string{"1080p", "720p", "480p", "360p"}},
		{"480p 老番", 640, 480, 900, []string{"360p"}},
	}
	for _, tc := range cases {
		got := c.optionsFor(&ProbeInfo{Width: tc.w, Height: tc.h, BitrateKbps: tc.bitrate})
		if !reflect.DeepEqual(ids(got), tc.want) {
			t.Errorf("%s：%v，应为 %v", tc.name, ids(got), tc.want)
		}
		for i, o := range got {
			if i > 0 && o.VideoKbps >= got[i-1].VideoKbps {
				t.Errorf("%s：%s 不比上一档省", tc.name, o.ID)
			}
			if tc.bitrate > 0 && o.VideoKbps >= tc.bitrate {
				t.Errorf("%s：%s 的码率 %d 不比原片低", tc.name, o.ID, o.VideoKbps)
			}
		}
	}
	c.Qualities[1].Enabled = false
	if got := ids(c.optionsFor(&ProbeInfo{Width: 3840, Height: 2160})); !reflect.DeepEqual(got, []string{"1080p", "480p", "360p"}) {
		t.Errorf("关掉的档位不该出现：%v", got)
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
	if c.Rules["av1"] != RuleAlways || c.Rules["hevc"] != RuleAuto || len(c.Qualities) != 4 || c.Qualities[1].VideoKbps != 1800 || c.Qualities[1].Enabled {
		t.Errorf("要保留改过的、补上没有的：%+v", c)
	}
	if err := DefaultTranscodeConfig().Validate(); err != nil {
		t.Errorf("默认值应该合法：%v", err)
	}
	bad := map[string]func(*TranscodeConfig){
		"目标格式":    func(c *TranscodeConfig) { c.Target = "gif" },
		"规则":      func(c *TranscodeConfig) { c.Rules["av1"] = "maybe" },
		"默认画质不存在": func(c *TranscodeConfig) { c.DefaultQuality = "8k" },
		"默认画质没启用": func(c *TranscodeConfig) { c.DefaultQuality = "720p"; c.Qualities[1].Enabled = false },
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
	if got := keyframeBounds([]float64{0, 2, 6.5, 9, 12, 13, 19.5, 20}, 20.2); !reflect.DeepEqual(got, []float64{0, 6.5, 13, 19.5}) {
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
	hevc := &ProbeInfo{VideoCodec: "hevc", PixFmt: "yuv420p10le", Width: 1920, Height: 1080, BitrateKbps: 9000,
		Audio: []Track{{Index: 0, Codec: "flac"}, {Index: 1, Codec: "ac3"}}}
	cases := []struct {
		name, quality, target string
		action, encoder       string
		height, maxKbps, aac  int
	}{
		{"原画转 H.264", QualityOriginal, TargetH264, "transcode", "libx264", 0, 0, 192},
		{"720p", "720p", TargetH264, "transcode", "libx264", 720, 2500, 128},
		{"原画已是 HEVC", QualityOriginal, TargetHEVC, "copy", "", 0, 0, 192},
		{"480p 转 HEVC", "480p", TargetHEVC, "transcode", "libx265", 480, 1200, 96},
	}
	for _, tc := range cases {
		s, err := c.spec(hevc, tc.quality, tc.target, 1)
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
