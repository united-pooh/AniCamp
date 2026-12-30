package media

import (
	"context"
	"image"
	_ "image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestResumeFrameIsTheFrameOnScreen(t *testing.T) {
	dir := t.TempDir()
	m := New(nil, nil, nil, filepath.Join(dir, "cache"), func() string { return "" })
	if m.ffmpeg() == "" || m.ffprobe() == "" {
		t.Skip("没有 ffmpeg")
	}
	// 前 2 秒黑、后 2 秒白，10 帧 / 秒：最后一张黑的在 1.9 秒
	src := filepath.Join(dir, "a.mkv")
	if out, err := exec.Command(m.ffmpeg(), "-v", "error", "-f", "lavfi", "-i", "color=black:s=64x36:r=10:d=2",
		"-f", "lavfi", "-i", "color=white:s=64x36:r=10:d=2", "-filter_complex", "concat=n=2", "-c:v", "mjpeg", "-pix_fmt", "yuvj420p", src).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	white := func(p string) bool {
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		img, _, err := image.Decode(f)
		if err != nil {
			t.Fatal(err)
		}
		r, _, _, _ := img.At(320, 180).RGBA()
		return r > 0x8000
	}
	ctx := context.Background()
	for _, c := range []struct {
		at   float64
		want bool
	}{{0, false}, {1.95, false}, {2, true}, {2.05, true}} {
		p, err := m.ResumeFrame(ctx, 1, 7, 3, src, c.at)
		if err != nil {
			t.Fatalf("%.2f 秒：%v", c.at, err)
		}
		if white(p) != c.want {
			t.Errorf("%.2f 秒截到了相邻镜头的画面", c.at)
		}
	}
	other, err := m.ResumeFrame(ctx, 2, 7, 3, src, 1)
	if err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "cache", "covers", "7-resume-1-*")); len(left) != 1 {
		t.Errorf("每人每集只留最新一张，剩下 %v", left)
	}
	if !fileExists(other) {
		t.Error("不该删掉别的用户的画面")
	}
	if _, err := m.ResumeFrame(ctx, 1, 7, 3, src, 99); err == nil {
		t.Error("超出片长应该报错，好退回剧照")
	}
}
