package media

import (
	"context"
	"errors"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviewStep(t *testing.T) {
	for dur, want := range map[float64]float64{0: 0, 30: 2, 90: 2, 600: 4, 1440: 10, 7200: 10} {
		if got := previewStep(&ProbeInfo{VideoCodec: "h264", Duration: dur}); got != want {
			t.Errorf("%g 秒的片子每 %g 秒一张，应为 %g", dur, got, want)
		}
	}
	if got := previewStep(&ProbeInfo{Duration: 1440}); got != 0 {
		t.Errorf("没有画面的文件不该有预览图，得到 %g", got)
	}
}

func TestPreviewShowsItsOwnPart(t *testing.T) {
	dir := t.TempDir()
	m := New(nil, nil, nil, filepath.Join(dir, "cache"), func() string { return "" })
	if m.ffmpeg() == "" || m.ffprobe() == "" {
		t.Skip("没有 ffmpeg")
	}
	if out, _ := exec.Command(m.ffmpeg(), "-v", "error", "-encoders").Output(); !strings.Contains(string(out), " libx264 ") {
		t.Skip("ffmpeg 没有 libx264")
	}
	// 每 2 秒换一种亮度，共 9 秒，正好一段一种
	inputs, concat := []string{"-v", "error"}, ""
	for i, c := range []string{"0x000000", "0x404040", "0x808080", "0xc0c0c0", "0xffffff"} {
		d := "2"
		if i == 4 {
			d = "1"
		}
		inputs = append(inputs, "-f", "lavfi", "-i", "color="+c+":s=128x96:r=10:d="+d)
		concat += "[" + string(rune('0'+i)) + ":v]"
	}
	for name, enc := range map[string][]string{
		"每段都有关键帧":        {"-g", "10"},
		"只有开头有关键帧":       {"-g", "999", "-sc_threshold", "0"},
		"关键帧前面的画面要参考上一组": {"-g", "10", "-bf", "3", "-x264-params", "open-gop=1"},
		"有的段没有关键帧":       {"-g", "50", "-sc_threshold", "0"}, // 在 0、5 秒
	} {
		t.Run(name, func(t *testing.T) {
			src := filepath.Join(t.TempDir(), "a.mkv")
			args := append(append([]string{}, inputs...), "-filter_complex", concat+"concat=n=5", "-c:v", "libx264", "-pix_fmt", "yuv420p")
			if out, err := exec.Command(m.ffmpeg(), append(append(args, enc...), src)...).CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, out)
			}
			ctx := context.Background()
			for n, want := range []int{0, 0x40, 0x80, 0xc0, 0xff} {
				p, err := m.Preview(ctx, src, n)
				if err != nil {
					t.Fatalf("第 %d 张：%v", n, err)
				}
				f, err := os.Open(p)
				if err != nil {
					t.Fatal(err)
				}
				img, _, err := image.Decode(f)
				f.Close()
				if err != nil {
					t.Fatal(err)
				}
				if b := img.Bounds(); b.Dx() != 320 || b.Dy() != 240 {
					t.Errorf("第 %d 张是 %v，应为 320×240", n, b)
				}
				r, _, _, _ := img.At(160, 120).RGBA()
				if got := int(r >> 8); got < want-12 || got > want+12 {
					t.Errorf("第 %d 张截到了别处的画面：亮度 %d，应为 %d", n, got, want)
				}
			}
			for _, n := range []int{-1, 5, 1 << 40} {
				if _, err := m.Preview(ctx, src, n); !errors.Is(err, ErrNoPreview) {
					t.Errorf("第 %d 张不存在，得到 %v", n, err)
				}
			}
		})
	}
}
