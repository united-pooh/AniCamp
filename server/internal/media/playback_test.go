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
