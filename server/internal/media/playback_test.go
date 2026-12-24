package media

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// makeSample 用 ffmpeg 生成一段 6 秒的 HEVC + AC3 + 内封 SRT 字幕的 MKV（浏览器直放不了的典型组合）。
func makeSample(t *testing.T, dir string) string {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("本机没有 ffmpeg")
	}
	srt := filepath.Join(dir, "a.srt")
	if err := os.WriteFile(srt, []byte("1\n00:00:01,000 --> 00:00:03,000\n你好，营地\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "sample.mkv")
	cmd := exec.Command(ffmpeg, "-v", "error",
		"-f", "lavfi", "-i", "testsrc=size=320x240:rate=24:duration=6",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=6",
		"-i", srt,
		"-map", "0:v", "-map", "1:a", "-map", "2:s",
		"-c:v", "libx265", "-preset", "ultrafast", "-x265-params", "log-level=error",
		"-c:a", "ac3", "-c:s", "srt", "-metadata:s:s:0", "language=chi", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg 生成样片失败（可能缺 libx265）：%v %s", err, b)
	}
	return out
}

func TestProbeSubtitleHLSAndFrame(t *testing.T) {
	dir := t.TempDir()
	src := makeSample(t, dir)
	m := New(nil, nil, nil, filepath.Join(dir, "cache"), func() string { return "" })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	info, err := m.Probe(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	if info.VideoCodec != "hevc" || len(info.Audio) != 1 || info.Audio[0].Codec != "ac3" || len(info.Subtitles) != 1 {
		t.Fatalf("probe = %+v", info)
	}
	if info.DirectLikely {
		t.Error("HEVC + AC3 in MKV should not be marked direct-playable")
	}
	if info.Duration < 5 {
		t.Errorf("duration = %v", info.Duration)
	}

	vtt, err := m.Subtitle(ctx, "t-e0", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(vtt)
	if !strings.HasPrefix(string(raw), "WEBVTT") || !strings.Contains(string(raw), "你好，营地") {
		t.Fatalf("vtt = %q", raw)
	}

	hlsDir, err := m.HLSPath(ctx, 1, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	job := m.hls["1-a0"]
	m.mu.Unlock()
	select {
	case <-job.done:
	case <-ctx.Done():
		t.Fatal("转码没在时限内完成")
	}
	if job.err != nil {
		t.Fatal(job.err)
	}
	playlist, _ := os.ReadFile(filepath.Join(hlsDir, "index.m3u8"))
	if !strings.Contains(string(playlist), "seg00000.ts") || !strings.Contains(string(playlist), "#EXT-X-ENDLIST") {
		t.Fatalf("playlist = %s", playlist)
	}
	// 转码结果应是浏览器能放的 H.264 + AAC
	seg, err := m.Probe(ctx, filepath.Join(hlsDir, "seg00000.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if seg.VideoCodec != "h264" || len(seg.Audio) == 0 || seg.Audio[0].Codec != "aac" {
		t.Fatalf("segment = %+v", seg)
	}

	frame := filepath.Join(dir, "frame.jpg")
	if err := m.grabFrame(ctx, src, frame, 2); err != nil {
		t.Fatal(err)
	}
	if !fileExists(frame) {
		t.Fatal("截帧没有输出")
	}
}

func TestTranscodePlanFollowsSource(t *testing.T) {
	h264 := &ProbeInfo{VideoCodec: "h264", Audio: []Track{{Index: 0, Codec: "aac", Channels: 6}, {Index: 1, Codec: "ac3", Channels: 2}}}
	p := BuildTranscodePlan(h264, 1)
	if p.Video.Action != "copy" || p.Video.Encoder != "" {
		t.Errorf("H.264 源只重新封装：%+v", p.Video)
	}
	if p.Audio.Codec != "aac" || p.Audio.Channels != 2 || p.Audio.BitRate != 192000 || p.Audio.SourceTrack != 1 || p.Audio.SourceCodec != "ac3" {
		t.Errorf("音频规格 = %+v", p.Audio)
	}
	if p.Container != "HLS（MPEG-TS 分片）" || p.SegmentSec != 6 {
		t.Errorf("封装 = %q %d", p.Container, p.SegmentSec)
	}

	hevc := BuildTranscodePlan(&ProbeInfo{VideoCodec: "hevc", Audio: []Track{{Codec: "flac"}}}, 5) // 音轨序号越界回到第 0 条
	if hevc.Video.Action != "transcode" || hevc.Video.Encoder != "libx264" || hevc.Video.CRF != 21 || hevc.Video.PixFmt != "yuv420p" || hevc.Video.Preset != "veryfast" {
		t.Errorf("HEVC 源要转成 H.264：%+v", hevc.Video)
	}
	if hevc.Audio.SourceTrack != 0 {
		t.Errorf("音轨越界应回到 0，实际 %d", hevc.Audio.SourceTrack)
	}
	// 探测失败（info 为空）按需要转码处理，和以前一致
	if BuildTranscodePlan(nil, 0).Video.Action != "transcode" {
		t.Error("没有探测结果时按转码处理")
	}

	// 展示用的命令把真实路径换成占位符；真正启动时用的是同一份参数
	shown := strings.Join(hevc.DisplayArgs(), " ")
	if strings.Contains(shown, "/tmp") || !strings.Contains(shown, "<源文件>") || !strings.Contains(shown, "<输出目录>") || !strings.Contains(shown, "libx264") {
		t.Errorf("展示参数 = %s", shown)
	}
	real := strings.Join(hevc.ffmpegArgs("/data/a.mkv", "/cache/hls/1"), " ")
	if !strings.Contains(real, "/data/a.mkv") || !strings.Contains(real, "/cache/hls/1/index.m3u8") || strings.Contains(real, "<源文件>") {
		t.Errorf("实际参数 = %s", real)
	}
}

func TestProbeReportsStreamDetails(t *testing.T) {
	dir := t.TempDir()
	src := makeSample(t, dir)
	m := New(nil, nil, nil, filepath.Join(dir, "cache"), func() string { return "" })
	info, err := m.Probe(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	v := info.Video
	if v == nil || v.Codec != "hevc" || v.Width != 320 || v.Height != 240 || v.PixFmt == "" || v.BitDepth != 8 || v.Profile == "" {
		t.Fatalf("视频流 = %+v", v)
	}
	if v.FPS < 23.9 || v.FPS > 24.1 {
		t.Errorf("帧率 = %v", v.FPS)
	}
	if v.HDR != "" {
		t.Errorf("SDR 样片不该标 HDR：%q", v.HDR)
	}
	a := info.Audio[0]
	if a.Codec != "ac3" || a.Channels != 1 || a.SampleRate != 44100 || a.BitRate <= 0 {
		t.Fatalf("音轨 = %+v", a)
	}
	if info.BitRate <= 0 || info.SizeBytes <= 0 {
		t.Errorf("整体码率 / 大小 = %d / %d", info.BitRate, info.SizeBytes)
	}
	if v.BitRate <= 0 {
		t.Errorf("视频码率应有值（容器没写时按整体减音频估算）：%+v", v)
	}
	// 同一个文件再探一次走缓存（同一份结果）
	again, _ := m.Probe(context.Background(), src)
	if again != info {
		t.Error("没改动的文件应命中探测缓存")
	}
}

func TestHLSStatusReadsPlaylist(t *testing.T) {
	dir := t.TempDir()
	m := New(nil, nil, nil, dir, func() string { return "" })
	hlsDir := filepath.Join(dir, "hls", "7-a0")
	if err := os.MkdirAll(hlsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pl := "#EXTM3U\n#EXT-X-VERSION:3\n#EXTINF:6.000000,\nseg00000.ts\n#EXTINF:6.000000,\nseg00001.ts\n#EXTINF:3.500000,\nseg00002.ts\n"
	if err := os.WriteFile(filepath.Join(hlsDir, "index.m3u8"), []byte(pl), 0o644); err != nil {
		t.Fatal(err)
	}
	st := m.HLSStatus(7, 0)
	if st.Segments != 3 || st.TranscodedSec < 15.4 || st.TranscodedSec > 15.6 || st.Done {
		t.Fatalf("转码中 = %+v", st)
	}
	_ = os.WriteFile(filepath.Join(hlsDir, "done"), []byte("ok"), 0o644)
	if st := m.HLSStatus(7, 0); !st.Done {
		t.Errorf("done 标记在，应为已完成：%+v", st)
	}
	if st := m.HLSStatus(99, 0); st.Segments != 0 || st.Done || st.Active {
		t.Errorf("没转过的文件 = %+v", st)
	}
}
