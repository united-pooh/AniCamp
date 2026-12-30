package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	m := New(nil, nil, nil, filepath.Join(t.TempDir(), "cache"), func() string { return "" })
	if m.ffmpeg() == "" || m.ffprobe() == "" {
		t.Skip("本机没有 ffmpeg / ffprobe")
	}
	t.Cleanup(func() {
		for _, s := range m.hls {
			if s.run != nil {
				s.run.cancel()
				<-s.run.done
			}
		}
	})
	return m
}

// makeVideo 生成一段带音轨的测试片；extra 是视频编码参数。
func makeVideo(t *testing.T, m *Service, name, size string, seconds int, extra ...string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), name)
	args := []string{"-v", "error",
		"-f", "lavfi", "-i", fmt.Sprintf("testsrc=size=%s:rate=24000/1001:duration=%d", size, seconds),
		"-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=440:duration=%d", seconds),
		"-map", "0:v", "-map", "1:a"}
	args = append(append(args, extra...), out)
	if b, err := exec.Command(m.ffmpeg(), args...).CombinedOutput(); err != nil {
		t.Skipf("生成样片失败（可能缺编码器）：%v %s", err, b)
	}
	return out
}

// packets 用 ffprobe 读「初始化段 + 分片」里某一轨的时间戳（已减去 tsBase）。
func packets(t *testing.T, m *Service, stream, init string, segs ...string) []float64 {
	t.Helper()
	var all []byte
	for _, p := range append([]string{init}, segs...) {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, raw...)
	}
	joined := filepath.Join(t.TempDir(), "joined.mp4")
	if err := os.WriteFile(joined, all, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(m.ffprobe(), "-v", "error", "-select_streams", stream,
		"-show_entries", "packet=pts_time", "-of", "csv=p=0", joined).CombinedOutput()
	if err != nil {
		t.Fatalf("分片拼起来 ffprobe 读不了：%v %s", err, out)
	}
	var pts []float64
	for _, line := range strings.Fields(string(out)) {
		var v float64
		if _, err := fmt.Sscanf(line, "%f", &v); err == nil {
			pts = append(pts, v-tsBase)
		}
	}
	if len(pts) == 0 {
		t.Fatalf("%s 没有数据", stream)
	}
	return pts
}

func span(pts []float64) (lo, hi float64) {
	lo, hi = pts[0], pts[0]
	for _, p := range pts {
		lo, hi = math.Min(lo, p), math.Max(hi, p)
	}
	return
}

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// AV1 / VP9 → MP4（H.264 + AAC），并降到 360p：直接从中间开始要，时间轴要对得上。
func TestTranscodeOnDemandFromMiddle(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, file string
		args       []string
		codec      string
	}{
		{"av1", "a.mkv", []string{"-c:v", "libsvtav1", "-preset", "12", "-pix_fmt", "yuv420p10le", "-c:a", "libopus"}, "av1"},
		{"vp9", "b.webm", []string{"-c:v", "libvpx-vp9", "-deadline", "realtime", "-cpu-used", "8", "-c:a", "libopus"}, "vp9"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m := newTestService(t)
			src := makeVideo(t, m, c.file, "854x480", 30, c.args...)
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			info, err := m.Probe(ctx, src)
			if err != nil || info.VideoCodec != c.codec {
				t.Fatalf("probe = %+v, %v", info, err)
			}
			req := HLSRequest{FileID: 1, Src: src, Quality: "360p"}
			list, err := m.HLSPlaylist(ctx, req, 20)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(list, "#EXTINF") != 10 || !strings.Contains(list, "#EXT-X-ENDLIST") || !strings.Contains(list, "at=6") {
				t.Fatalf("播放列表应一开始就覆盖整片：\n%s", list)
			}
			if !strings.Contains(list, "seg00006.m4s?audio=0&k=1-") || !strings.Contains(list, "&q=360p") {
				t.Fatalf("分片地址要带上音轨与画质：\n%s", list)
			}
			// 先从 18 秒处要（续播），再回到开头
			init, err := m.HLSInit(ctx, req, 6)
			if err != nil {
				t.Fatal(err)
			}
			initFromMiddle, _ := os.ReadFile(init)
			middle, err := m.HLSSegment(ctx, req, 6)
			if err != nil {
				t.Fatal(err)
			}
			if fileExists(filepath.Join(filepath.Dir(middle), segName(0))) {
				t.Error("从中间开始要，不应该去转片头")
			}
			var all []string
			for i := 0; i < 10; i++ {
				p, err := m.HLSSegment(ctx, req, i)
				if err != nil {
					t.Fatalf("分片 %d：%v", i, err)
				}
				lo, hi := span(packets(t, m, "v:0", init, p))
				if want := float64(i) * 3; !near(lo, want, 0.05) || !near(hi, want+3, 0.1) {
					t.Errorf("分片 %d 的画面是 %.3f–%.3f，应为 %.0f–%.0f", i, lo, hi, want, want+3)
				}
				all = append(all, p)
			}
			video, audio := packets(t, m, "v:0", init, all...), packets(t, m, "a:0", init, all...)
			if want := 30 * 24000 / 1001; len(video) < want-3 || len(video) > want+3 {
				t.Errorf("总帧数 %d，应约为 %d", len(video), want)
			}
			if lo, hi := span(audio); !near(lo, 0, 0.1) || !near(hi, 30, 0.2) {
				t.Errorf("音频是 %.3f–%.3f，应为 0–30", lo, hi)
			}
			if now, _ := os.ReadFile(init); !reflect.DeepEqual(now, initFromMiddle) {
				t.Error("重新起 ffmpeg 不应该换掉初始化段")
			}
			joined := filepath.Join(t.TempDir(), "out.mp4")
			raw := initFromMiddle
			for _, p := range all {
				b, _ := os.ReadFile(p)
				raw = append(raw, b...)
			}
			_ = os.WriteFile(joined, raw, 0o644)
			out, err := m.Probe(ctx, joined)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.Container, "mp4") || !canCopyVideo(out, TargetH264) || out.Height != 360 ||
				len(out.Audio) != 1 || out.Audio[0].Codec != "aac" {
				t.Errorf("转出来应是 MP4 · H.264 8bit 360p · AAC：%+v", out)
			}
		})
	}
}

// 每次重新起 ffmpeg 写出的初始化段必须一致，否则后面的分片解不出来。
func TestInitSegmentStableAcrossRuns(t *testing.T) {
	t.Parallel()
	m := newTestService(t)
	src := makeVideo(t, m, "a.mkv", "640x360", 20, "-c:v", "mpeg4", "-c:a", "ac3")
	info, err := m.Probe(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	spec, err := DefaultTranscodeConfig().spec(info, "", "", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	var first []byte
	for _, start := range []float64{0, 6, 12} {
		raw, err := exec.Command(m.ffmpeg(), spec.args(src, start)...).Output()
		if err != nil {
			t.Fatal(err)
		}
		fr := newFragmentReader(strings.NewReader(string(raw)))
		frag, err := fr.next()
		if err != nil {
			t.Fatal(err)
		}
		if !near(frag.at-tsBase, start, 0.05) {
			t.Errorf("从 %.0f 秒开始，第一帧却在 %.3f", start, frag.at-tsBase)
		}
		if first == nil {
			first = fr.init
		} else if !reflect.DeepEqual(first, fr.init) {
			t.Errorf("从 %.0f 秒开始的初始化段和从头开始的不一样", start)
		}
	}
}

// MKV 里已经是 H.264：只换封装，画面一帧不动；分片在源文件关键帧处切。
func TestRemuxH264(t *testing.T) {
	t.Parallel()
	m := newTestService(t)
	src := makeVideo(t, m, "a.mkv", "640x360", 60, "-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "veryfast", "-g", "100", "-bf", "3", "-c:a", "ac3")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	req := HLSRequest{FileID: 2, Src: src}
	s, err := m.stream(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if !s.spec.copyVideo || len(s.bounds) < 4 {
		t.Fatalf("应只换封装：%+v %v", s.spec, s.bounds)
	}
	last := len(s.bounds) - 1
	init, err := m.HLSInit(ctx, req, last-1)
	if err != nil {
		t.Fatal(err)
	}
	order := []int{last - 1, last}
	for i := 0; i < last-1; i++ {
		order = append(order, i)
	}
	segs := make([]string, len(s.bounds))
	for _, i := range order {
		if segs[i], err = m.HLSSegment(ctx, req, i); err != nil {
			t.Fatalf("分片 %d：%v", i, err)
		}
		if lo, _ := span(packets(t, m, "v:0", init, segs[i])); !near(lo, s.bounds[i], 0.01) {
			t.Errorf("分片 %d 从 %.3f 开始，应为关键帧 %.3f", i, lo, s.bounds[i])
		}
	}
	want := 60 * 24000 / 1001
	if got := len(packets(t, m, "v:0", init, segs...)); got < want || got > want+1 {
		t.Errorf("总帧数 %d，应为 %d：换封装不应该丢帧或重复", got, want)
	}
	if lo, hi := span(packets(t, m, "a:0", init, segs...)); !near(lo, 0, 0.1) || !near(hi, 60, 0.2) {
		t.Errorf("音频是 %.3f–%.3f，应为 0–60", lo, hi)
	}
}

// 目标是 H.264，浏览器解得了原片的 HEVC / AV1 / VP9：只换封装，帧一个不少，画面数据不动。
func TestRemuxOtherCodecs(t *testing.T) {
	t.Parallel()
	for codec, extra := range map[string][]string{
		"hevc": {"-c:v", "libx265", "-pix_fmt", "yuv420p10le", "-preset", "ultrafast", "-x265-params", "log-level=error:keyint=48"},
		"av1":  {"-c:v", "libsvtav1", "-pix_fmt", "yuv420p10le", "-preset", "12", "-g", "48"},
		"vp9":  {"-c:v", "libvpx-vp9", "-pix_fmt", "yuv420p", "-deadline", "realtime", "-cpu-used", "8", "-g", "48"},
	} {
		t.Run(codec, func(t *testing.T) {
			t.Parallel()
			m := newTestService(t)
			src := makeVideo(t, m, "a.mkv", "320x240", 12, append(extra, "-c:a", "ac3")...)
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			req := HLSRequest{FileID: 9, Src: src, Target: TargetH264, Copy: true}
			s, err := m.stream(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			if !s.spec.copyVideo || s.spec.target != codec || len(s.bounds) < 3 {
				t.Fatalf("应只换封装：%+v %v", s.spec, s.bounds)
			}
			init, err := m.HLSInit(ctx, req, 0)
			if err != nil {
				t.Fatal(err)
			}
			segs := make([]string, len(s.bounds))
			for i := range segs {
				if segs[i], err = m.HLSSegment(ctx, req, i); err != nil {
					t.Fatalf("分片 %d：%v", i, err)
				}
			}
			want := 12 * 24000 / 1001
			if got := len(packets(t, m, "v:0", init, segs...)); got < want || got > want+1 {
				t.Errorf("总帧数 %d，应为 %d", got, want)
			}
			tag := map[string]string{"hevc": "hvc1", "av1": "av01", "vp9": "vp09"}[codec]
			if raw, _ := os.ReadFile(init); !strings.Contains(string(raw), tag) {
				t.Errorf("初始化段里没有 %s 标记", tag)
			}
		})
	}
}

// 关键帧太稀切不开时要重新编码，而且编成浏览器要的目标格式，不是原片的编码。
func TestKeepFallsBackToTarget(t *testing.T) {
	t.Parallel()
	m := newTestService(t)
	src := makeVideo(t, m, "a.mkv", "160x120", 40, "-c:v", "libx265", "-preset", "ultrafast", "-x265-params", "log-level=error:keyint=-1:scenecut=0", "-c:a", "ac3")
	s, err := m.stream(context.Background(), HLSRequest{FileID: 10, Src: src, Target: TargetH264, Copy: true})
	if err != nil {
		t.Fatal(err)
	}
	if s.spec.copyVideo || s.spec.target != TargetH264 {
		t.Errorf("应重新编码成 H.264：%+v", s.spec)
	}
}

func TestHevcTarget(t *testing.T) {
	t.Parallel()
	m := newTestService(t)
	src := makeVideo(t, m, "a.mkv", "320x240", 12, "-c:v", "mpeg4", "-c:a", "ac3")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	req := HLSRequest{FileID: 3, Src: src, Target: TargetHEVC}
	init, err := m.HLSInit(ctx, req, 1)
	if err != nil {
		t.Fatal(err)
	}
	seg, err := m.HLSSegment(ctx, req, 1)
	if err != nil {
		t.Fatal(err)
	}
	if lo, _ := span(packets(t, m, "v:0", init, seg)); !near(lo, segmentSeconds, 0.05) {
		t.Errorf("分片 1 从 %.3f 开始", lo)
	}
	if raw, _ := os.ReadFile(init); !strings.Contains(string(raw), "hvc1") {
		t.Error("HEVC 要用 hvc1 标记，否则 Safari 放不了")
	}
}

func TestTranscodeErrorsAreReported(t *testing.T) {
	t.Parallel()
	m := newTestService(t)
	m.tools.Load().hwOnce.Do(func() {}) // 只用 CPU：下面靠无效的 preset 出错，显卡不看这个参数
	src := makeVideo(t, m, "a.mkv", "320x240", 12, "-c:v", "mpeg4", "-c:a", "ac3")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := m.HLSPlaylist(ctx, HLSRequest{FileID: 4, Src: src, Quality: "8k"}, 0); err == nil {
		t.Error("没有的画质档位应该报错")
	}
	req := HLSRequest{FileID: 4, Src: src}
	s, err := m.stream(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	s.spec.preset = "no-such-preset"
	if _, err := m.HLSSegment(ctx, req, 0); err == nil || !strings.Contains(err.Error(), "转码失败") {
		t.Errorf("ffmpeg 报错要传出来：%v", err)
	}
}

// 切画质：停掉旧的，新的从当前位置接着转；播放途中改设置不影响正在放的这一路。
func TestSwitchQualityStopsOldRun(t *testing.T) {
	t.Parallel()
	m := newTestService(t)
	src := makeVideo(t, m, "a.mkv", "640x480", 240, "-c:v", "mpeg4", "-c:a", "ac3")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := m.HLSSegment(ctx, HLSRequest{FileID: 5, Src: src}, 2); err != nil {
		t.Fatal(err)
	}
	old, _ := m.stream(ctx, HLSRequest{FileID: 5, Src: src})
	oldRun := old.run
	low, err := m.HLSSegment(ctx, HLSRequest{FileID: 5, Src: src, Quality: "360p"}, 30)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-oldRun.done:
	case <-time.After(5 * time.Second):
		t.Error("切了画质，旧的 ffmpeg 还在跑")
	}
	if fileExists(filepath.Join(filepath.Dir(low), segName(0))) {
		t.Error("新画质应从当前位置开始转")
	}
	s, _ := m.stream(ctx, HLSRequest{FileID: 5, Src: src, Quality: "360p"})
	if again, err := m.stream(ctx, HLSRequest{FileID: 5, Src: src, Quality: "480p", Key: s.key}); err != nil || again != s {
		t.Errorf("带着缓存键时应继续用开播时的那一路：%v", err)
	}
	if _, err := m.stream(ctx, HLSRequest{FileID: 5, Src: src, Key: "5-expired"}); err != ErrStaleStream {
		t.Errorf("过期的缓存键要报错：%v", err)
	}
}

// 转得比看得快很多时要停下来等，不把整片都转完。
func TestTranscodeWaitsForPlayback(t *testing.T) {
	t.Parallel()
	m := newTestService(t)
	src := makeVideo(t, m, "a.mkv", "160x120", 240, "-c:v", "mpeg4", "-c:a", "ac3")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	req := HLSRequest{FileID: 6, Src: src}
	if _, err := m.HLSSegment(ctx, req, 0); err != nil {
		t.Fatal(err)
	}
	s, _ := m.stream(ctx, req)
	for i := 0; i < 600 && s.run.position() <= hlsAheadLimit; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(1500 * time.Millisecond)
	if at := s.run.position(); at != hlsAheadLimit+1 || !s.run.active() {
		t.Errorf("应停在第 %d 片等着，现在在 %d", hlsAheadLimit+1, at)
	}
	// 看到后面去了，接着往下转到片尾
	if _, err := m.HLSSegment(ctx, req, hlsAheadLimit+1); err != nil {
		t.Fatal(err)
	}
	if _, err := m.HLSSegment(ctx, req, len(s.bounds)-1); err != nil {
		t.Fatal(err)
	}
}

func TestCacheLimitDropsOldest(t *testing.T) {
	m := New(nil, nil, nil, t.TempDir(), func() string { return "" })
	now := time.Now()
	for i, name := range []string{"1-old", "2-mid", "3-new"} {
		dir := filepath.Join(m.hlsRoot(), name)
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, segName(0)), make([]byte, 1000), 0o644)
		at := now.Add(time.Duration(i-10) * time.Hour)
		_ = os.Chtimes(dir, at, at)
	}
	m.pruneTo(2000)
	if fileExists(filepath.Join(m.hlsRoot(), "1-old", segName(0))) || !fileExists(filepath.Join(m.hlsRoot(), "2-mid", segName(0))) {
		t.Error("应只删最久没看的")
	}
	// 正在看的不清
	m.hls["x"] = &hlsStream{dir: filepath.Join(m.hlsRoot(), "3-new"), lastReq: now}
	if left := m.ClearHLS(); left.Entries != 1 || left.Bytes != 1000 {
		t.Errorf("清空后应只剩正在看的：%+v", left)
	}
}

// 播放信息面板：只报告，不启动转码；播放途中改了设置，带着缓存键问到的仍是正在放的这一路。
func TestHLSStatusFollowsStream(t *testing.T) {
	t.Parallel()
	m := newTestService(t)
	src := makeVideo(t, m, "a.mkv", "640x480", 20, "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p10le", "-c:a", "aac")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	req := HLSRequest{FileID: 5, Src: src, Quality: "360p"}

	st, err := m.HLSStatus(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if st.Active || st.Done || st.Segments != 0 || st.TranscodedSec != 0 {
		t.Fatalf("还没播放 = %+v", st)
	}
	if entries, _ := os.ReadDir(m.hlsRoot()); len(entries) != 0 {
		t.Fatalf("查进度不该启动转码：%v", entries)
	}
	if st.Plan.Video.Action != "transcode" || st.Plan.Video.Height != 360 {
		t.Fatalf("规格 = %+v", st.Plan)
	}

	if _, err := m.HLSSegment(ctx, req, 1); err != nil {
		t.Fatal(err)
	}
	if st, _ = m.HLSStatus(ctx, req); st.Segments == 0 || st.TranscodedSec < segmentSeconds-0.1 {
		t.Fatalf("转出一片之后 = %+v", st)
	}
	for i := range 7 {
		if _, err := m.HLSSegment(ctx, req, i); err != nil {
			t.Fatal(err)
		}
	}
	st, _ = m.HLSStatus(ctx, req)
	if !st.Done || st.Segments != 7 || !near(st.TranscodedSec, 20, 0.3) {
		t.Fatalf("全部转完 = %+v", st)
	}

	playing, err := m.stream(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	req.Key, req.Quality = playing.key, ""
	if again, err := m.HLSStatus(ctx, req); err != nil || again.Plan.Video.Height != 360 {
		t.Fatalf("带缓存键应认得正在放的这一路：%+v %v", again, err)
	}
}

// 一片转满了就要能拿到，不能等下一片：这里让 ffmpeg 的输出停在第二片之前。
func TestSegmentReadyBeforeNextStarts(t *testing.T) {
	t.Parallel()
	m := newTestService(t)
	encode := makeVideo(t, m, "a.mkv", "320x240", 12, "-c:v", "mpeg4", "-c:a", "ac3")
	remux := makeVideo(t, m, "b.mkv", "320x240", 12, "-c:v", "libx264", "-pix_fmt", "yuv420p", "-g", "30", "-bf", "3", "-c:a", "ac3")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for i, src := range []string{encode, remux} {
		s, err := m.stream(ctx, HLSRequest{FileID: int64(80 + i), Src: src})
		if err != nil {
			t.Fatal(err)
		}
		if s.spec.copyVideo != (src == remux) {
			t.Fatalf("%s 的转法不对：%+v", filepath.Base(src), s.spec)
		}
		raw, err := exec.Command(m.ffmpeg(), s.spec.args(src, 0)...).Output()
		if err != nil {
			t.Fatal(err)
		}
		fr := newFragmentReader(strings.NewReader(string(raw)))
		first := len(raw)
		for size := 0; ; {
			frag, err := fr.next()
			if err != nil {
				t.Fatal(err)
			}
			if size == 0 {
				size = len(fr.init)
			}
			if frag.at-tsBase > s.bounds[1]-0.01 {
				first = size
				break
			}
			size += len(frag.data)
		}
		if err := os.MkdirAll(s.dir, 0o755); err != nil {
			t.Fatal(err)
		}
		pr, pw := io.Pipe()
		go func() { _, _ = pw.Write(raw[:first]) }() // 只给第一片，之后一直没有数据
		r := &hlsRun{stop: len(s.bounds), moved: make(chan struct{})}
		s.lastReq = time.Now()
		go func() { _, _ = s.collect(ctx, r, pr) }()
		for i := 0; r.position() == 0 && i < 100; i++ {
			time.Sleep(20 * time.Millisecond)
		}
		if r.position() != 1 {
			t.Errorf("%s：第一片已经转满，却还没交出来", filepath.Base(src))
		}
		pw.Close()
	}
}

// 时长估早了：迟到的片段要补在后面，不能把已经交出去的分片盖成残缺的。
func TestLateFragmentIsAppended(t *testing.T) {
	box := func(kind string, body []byte) []byte {
		b := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
		return append(append(b, kind...), body...)
	}
	u32 := func(vs ...uint32) (b []byte) {
		for _, v := range vs {
			b = binary.BigEndian.AppendUint32(b, v)
		}
		return b
	}
	frag := func(at, dur float64, data string) []byte {
		traf := box("traf", slices.Concat(
			box("tfhd", u32(0x8, 1, uint32(dur*videoTimescale))),
			box("tfdt", u32(0, uint32((at+tsBase)*videoTimescale))),
			box("trun", u32(0, 1))))
		return append(box("moof", traf), box("mdat", []byte(data))...)
	}
	s := &hlsStream{dir: t.TempDir(), bounds: []float64{0, 3, 6}, duration: 9, lastReq: time.Now()}
	r := &hlsRun{stop: 3, moved: make(chan struct{})}
	out := slices.Concat(box("ftyp", nil), box("moov", nil), frag(0, 3.1, "一"), frag(2.9, 0.1, "二"), frag(3, 3, "三"), frag(6, 3, "四"))
	if eof, err := s.collect(context.Background(), r, bytes.NewReader(out)); !eof || err != nil {
		t.Fatal(eof, err)
	}
	for i, want := range [][]string{{"一", "二"}, {"三"}, {"四"}} {
		raw, err := os.ReadFile(filepath.Join(s.dir, segName(i)))
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range want {
			if !strings.Contains(string(raw), w) {
				t.Errorf("分片 %d 少了「%s」", i, w)
			}
		}
	}
}
