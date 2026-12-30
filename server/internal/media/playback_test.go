package media

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/store"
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

func TestProbeSubtitleAndFrame(t *testing.T) {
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

	frame := filepath.Join(dir, "frame.jpg")
	if err := m.grabFrame(ctx, src, frame, 2); err != nil {
		t.Fatal(err)
	}
	if !fileExists(frame) {
		t.Fatal("截帧没有输出")
	}
}

// 没剧照的特别篇也从自己的视频里截一帧当封面。
func TestSpecialEpisodeCoverFromVideo(t *testing.T) {
	dir := t.TempDir()
	src := makeSample(t, dir)
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SetSetting("archiveRoot", dir); err != nil {
		t.Fatal(err)
	}
	work, _ := st.UpsertWork(&store.Work{BgmSubjectID: 1, TitleCN: "番"})
	id, _ := st.UpsertEpisode(&store.Episode{WorkID: work, BgmEpID: 1, Type: store.EpSP, Sort: 1, EpNo: 1})
	if _, err := st.InsertFile(&store.File{WorkID: work, EpisodeID: id, Role: store.RoleSP, Path: filepath.Base(src)}); err != nil {
		t.Fatal(err)
	}
	m := New(st, nil, nil, filepath.Join(dir, "cache"), func() string { return "" })
	ep, _ := st.GetEpisode(id)
	if p, err := m.EpisodeCover(context.Background(), ep); err != nil || !fileExists(p) {
		t.Fatalf("封面 = %q %v", p, err)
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
