package media

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// pretendHardware 让 m 以为有一块显卡（设备其实不存在，真转起来会失败）。
func pretendHardware(m *Service) *hwEncoder {
	e := &hwEncoder{device: "/dev/dri/none", name: "h264_vaapi", capped: "QVBR"}
	m.tools.Load().hwOnce.Do(func() { m.tools.Load().hwEncoders = map[string]*hwEncoder{TargetH264: e} })
	return e
}

func TestHardwareArgs(t *testing.T) {
	info := &ProbeInfo{VideoCodec: "hevc", PixFmt: "yuv420p10le", Width: 1920, Height: 1080, BitrateKbps: 40000, Audio: []Track{{Codec: "flac"}}}
	c := DefaultTranscodeConfig()
	soft, err := c.spec(info, "720p", TargetH264, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	hard := soft
	hard.hw = &hwEncoder{device: "/dev/dri/renderD128", name: "h264_vaapi", lowPower: true, capped: "QVBR"}
	args := strings.Join(hard.args("a.mkv", 30), " ")
	for _, w := range []string{
		"-hwaccel vaapi -hwaccel_device hw -hwaccel_output_format vaapi -i a.mkv", // 解码参数要在 -i 前面
		"format=nv12|vaapi,hwupload,scale_vaapi=", "-c:v h264_vaapi -low_power 1 -rc_mode QVBR", "-maxrate 2500k", "-force_key_frames",
	} {
		if !strings.Contains(args, w) {
			t.Errorf("参数里没有 %q：%s", w, args)
		}
	}
	for _, w := range []string{"-preset", "-crf", "-pix_fmt", "-forced-idr", "libx264"} {
		if strings.Contains(args, w) {
			t.Errorf("硬件编码器不认 %s：%s", w, args)
		}
	}
	if hard.signature() == soft.signature() {
		t.Error("显卡和 CPU 转的分片不能放进同一个缓存目录")
	}
	if p := hard.plan(info); !p.Video.Hardware || p.Video.Encoder != "h264_vaapi" || p.Video.Preset != "" {
		t.Errorf("规格 = %+v", p.Video)
	}
	hard.videoKbps = 0
	if args := strings.Join(hard.args("a.mkv", 0), " "); !strings.Contains(args, "-rc_mode CQP -qp ") || strings.Contains(args, "-maxrate") {
		t.Errorf("不限码率时按画质编：%s", args)
	}
}

func TestHardwareSetting(t *testing.T) {
	m := New(nil, nil, nil, t.TempDir(), func() string { return "" })
	e := pretendHardware(m)
	c := DefaultTranscodeConfig()
	yuv := &ProbeInfo{PixFmt: "yuv420p10le"}
	if m.hardwareFor(c, yuv, TargetH264, "a") != e || m.hardwareFor(c, yuv, TargetHEVC, "a") != nil {
		t.Error("只有试得通的格式才用显卡")
	}
	m.hwFailed["a"] = true
	if m.hardwareFor(c, yuv, TargetH264, "a") != nil || m.hardwareFor(c, yuv, TargetH264, "b") != e {
		t.Error("只有失败过的那个文件改用 CPU")
	}
	for _, pix := range []string{"gbrp", "yuv444p10le", "yuv422p"} {
		if m.hardwareFor(c, &ProbeInfo{PixFmt: pix}, TargetH264, "b") != nil {
			t.Errorf("%s 应该用 CPU", pix)
		}
	}
	c.Hwaccel = HwaccelOff
	if m.hardwareFor(c, yuv, TargetH264, "b") != nil {
		t.Error("关掉以后不该用显卡")
	}
	if c.Hwaccel = "cuda"; c.Validate() == nil {
		t.Error("不认识的硬件加速方式应该报错")
	}
}

// 没有显卡、或驱动不能用时要说得出原因，并且照常用 CPU。
func TestHardwareMissing(t *testing.T) {
	m := newTestService(t)
	old := renderDevices
	t.Cleanup(func() { renderDevices = old })
	renderDevices = func() []string { return []string{filepath.Join(t.TempDir(), "renderD999")} }
	if st := m.HardwareStatus(); st.Device != "" || st.Reason == "" || st.Encoders[TargetH264] {
		t.Errorf("status = %+v", st)
	}
}

// 显卡转不起来时换成 CPU，播放器手里的地址照样能用。
func TestHardwareFailureFallsBack(t *testing.T) {
	t.Parallel()
	m := newTestService(t)
	pretendHardware(m)
	src := makeVideo(t, m, "a.mkv", "320x240", 9, "-c:v", "mpeg4", "-c:a", "ac3")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	req := HLSRequest{FileID: 1, Src: src}
	s, err := m.stream(ctx, req)
	if err != nil || s.spec.hw == nil {
		t.Fatalf("应该先试显卡：%+v %v", s, err)
	}
	req.Key = s.key
	// 播放器会同时要初始化段和分片
	type got struct {
		path string
		err  error
	}
	ch := make(chan got, 2)
	go func() { p, err := m.HLSInit(ctx, req, 0); ch <- got{p, err} }()
	go func() { p, err := m.HLSSegment(ctx, req, 0); ch <- got{p, err} }()
	a, b := <-ch, <-ch
	if a.err != nil || b.err != nil || filepath.Dir(a.path) != filepath.Dir(b.path) {
		t.Fatalf("应该都由 CPU 转出来：%+v %+v", a, b)
	}
	if _, err := m.HLSSegment(ctx, req, 2); err != nil {
		t.Errorf("后面的分片用旧地址也要得到：%v", err)
	}
	if st, err := m.HLSStatus(ctx, req); err != nil || st.Plan.Video.Hardware || st.Plan.Video.Encoder != "libx264" {
		t.Errorf("播放信息要如实显示 CPU：%+v %v", st.Plan.Video, err)
	}
	if again, _ := m.stream(ctx, HLSRequest{FileID: 1, Src: src}); again == nil || again.spec.hw != nil || again.key != s.softKey {
		t.Errorf("再打开时直接用 CPU：%+v", again)
	}
}

// 显卡已经交出过初始化段才坏掉：不能把 CPU 转的分片接上去，要让人重新载入。
func TestHardwareBreaksMidway(t *testing.T) {
	t.Parallel()
	m := newTestService(t)
	pretendHardware(m)
	src := makeVideo(t, m, "a.mkv", "320x240", 9, "-c:v", "mpeg4", "-c:a", "ac3")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	s, err := m.stream(ctx, HLSRequest{FileID: 1, Src: src})
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(s.dir, 0o755)
	_ = os.WriteFile(filepath.Join(s.dir, hlsInitName), []byte("x"), 0o644)
	if _, err := m.HLSSegment(ctx, HLSRequest{FileID: 1, Src: src, Key: s.key}, 1); !errors.Is(err, ErrHardwareBroke) {
		t.Errorf("err = %v", err)
	}
	if _, err := m.HLSSegment(ctx, HLSRequest{FileID: 1, Src: src}, 1); err != nil {
		t.Errorf("重新载入后应该能放：%v", err)
	}
}

// 真的用显卡转：没有显卡的机器上跳过。解码尽量用显卡，解不了的（10bit H.264）由 CPU 解。
func TestRealHardware(t *testing.T) {
	m := newTestService(t)
	if st := m.HardwareStatus(); !st.Encoders[TargetH264] {
		t.Skip("没有能用的显卡：" + st.Reason)
	}
	x264 := []string{"-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-pix_fmt"}
	sources := []struct {
		name, file string
		args       []string
	}{
		{"h264", "a.mkv", append(x264[:7:7], "yuv420p")},
		{"h264-10bit", "b.mkv", append(x264[:7:7], "yuv420p10le")},
		{"h264-full", "c.mkv", append(x264[:7:7], "yuvj420p")}, // 全范围色彩
		{"hevc-10bit", "d.mkv", []string{"-c:v", "libx265", "-preset", "ultrafast", "-pix_fmt", "yuv420p10le", "-x265-params", "log-level=error", "-c:a", "aac"}},
		{"vp9", "e.webm", []string{"-c:v", "libvpx-vp9", "-deadline", "realtime", "-cpu-used", "8", "-pix_fmt", "yuv420p", "-c:a", "libopus"}},
		{"h264-10bit-full", "g.mkv", append(x264[:7:7], "yuv420p10le", "-vf", "scale=out_range=pc", "-color_range", "pc")},
		{"av1-10bit", "f.mkv", []string{"-c:v", "libsvtav1", "-preset", "12", "-pix_fmt", "yuv420p10le", "-c:a", "libopus"}},
	}
	for _, src := range sources {
		t.Run(src.name, func(t *testing.T) {
			t.Parallel()
			file := makeVideo(t, m, src.file, "854x480", 12, src.args...)
			want := luma(t, m, file)
			for _, target := range []string{TargetH264, TargetHEVC} {
				for _, quality := range []string{"360p", "10m", QualityOriginal} {
					t.Run(target+"/"+quality, func(t *testing.T) { checkHardware(t, m, file, target, quality, want) })
				}
			}
		})
	}
}

// luma 是第一帧按标准范围算的平均亮度：范围或位深转错了，这个数会差很多。
func luma(t *testing.T, m *Service, file string) float64 {
	t.Helper()
	out, err := exec.Command(m.ffmpeg(), "-v", "error", "-i", file, "-frames:v", "1",
		"-vf", "scale=640:360:out_range=tv,format=yuv420p,signalstats,metadata=print:key=lavfi.signalstats.YAVG:file=-", "-f", "null", "-").Output()
	if err != nil {
		t.Fatal(err)
	}
	_, num, _ := strings.Cut(strings.TrimSpace(string(out)), "YAVG=")
	v, err := strconv.ParseFloat(strings.Fields(num + " x")[0], 64)
	if err != nil {
		t.Fatalf("读不到亮度：%s", out)
	}
	return v
}

func checkHardware(t *testing.T, m *Service, file, target, quality string, wantLuma float64) {
	hw := m.tools.Load().hwEncoders[target]
	if hw == nil {
		t.Skip("显卡不能编 " + target)
	}
	probed, err := m.Probe(context.Background(), file)
	if err != nil {
		t.Fatal(err)
	}
	info := *probed
	info.BitrateKbps = 0 // 不让它因为码率够低就直接复制
	spec, err := DefaultTranscodeConfig().spec(&info, quality, target, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	spec.copyVideo, spec.hw = false, hw
	var first []byte
	for _, start := range []float64{0, 6} {
		cmd := exec.Command(m.ffmpeg(), spec.args(file, start)...)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		raw, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v：%s", err, stderr.String())
		}
		fr := newFragmentReader(strings.NewReader(string(raw)))
		cuts := map[int]bool{}
		lo := 0.0
		for n := 0; ; n++ {
			frag, err := fr.next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			at := frag.at - tsBase
			if n == 0 {
				lo = at
			}
			if k := int(at/segmentSeconds + 0.1); near(at, float64(k)*segmentSeconds, 0.1) {
				cuts[k] = true
			}
		}
		if !near(lo, start, 0.05) {
			t.Errorf("从 %.0f 秒开始，第一帧却在 %.3f", start, lo)
		}
		if want := 4 - int(start)/3; len(cuts) != want {
			t.Errorf("从 %.0f 秒开始，每 3 秒都要能切开：%v", start, cuts)
		}
		if first == nil {
			first = fr.init
		} else if !reflect.DeepEqual(first, fr.init) {
			t.Error("两次的初始化段不一样，分片会拼不上")
		}
		if start > 0 {
			continue
		}
		out := filepath.Join(t.TempDir(), "out.mp4")
		_ = os.WriteFile(out, raw, 0o644)
		got, err := m.Probe(context.Background(), out)
		if err != nil || got.VideoCodec != target || (got.PixFmt != "yuv420p" && got.PixFmt != "yuvj420p") {
			t.Fatalf("应转成 8bit 的 %s：%s %s %v", target, got.VideoCodec, got.PixFmt, err)
		}
		if quality == "360p" && got.Height != 360 {
			t.Errorf("高 %d，应为 360", got.Height)
		}
		if y := luma(t, m, out); !near(y, wantLuma, 1) {
			t.Errorf("平均亮度 %.1f，原片是 %.1f", y, wantLuma)
		}
		if b, err := exec.Command(m.ffmpeg(), "-v", "error", "-i", out, "-f", "null", "-").CombinedOutput(); err != nil || len(b) > 0 {
			t.Errorf("转出来的解码有错：%v %s", err, b)
		}
	}
}
