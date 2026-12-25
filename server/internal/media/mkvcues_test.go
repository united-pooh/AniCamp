package media

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 索引里的关键帧要和 ffprobe 逐帧数出来的一致。
func TestMkvKeyframesMatchFFprobe(t *testing.T) {
	m := newTestService(t)
	src := makeVideo(t, m, "a.mkv", "320x240", 40, "-c:v", "libx264", "-g", "50", "-c:a", "aac")
	fast, err := mkvKeyframes(src)
	if err != nil {
		t.Fatal(err)
	}
	slow, err := m.scanKeyframes(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if len(fast) != len(slow) || len(fast) < 10 {
		t.Fatalf("索引 %d 个，逐帧数 %d 个", len(fast), len(slow))
	}
	for i := range fast {
		if math.Abs(fast[i]-slow[i]) > 0.0015 {
			t.Errorf("第 %d 个关键帧：索引 %.3f，实际 %.3f", i, fast[i], slow[i])
		}
	}
}

func TestMkvKeyframesRejectsOthers(t *testing.T) {
	m := newTestService(t)
	mp4 := makeVideo(t, m, "a.mp4", "160x120", 3, "-c:v", "libx264", "-c:a", "aac")
	mkv := makeVideo(t, m, "b.mkv", "160x120", 3, "-c:v", "libx264", "-c:a", "aac")
	raw, err := os.ReadFile(mkv)
	if err != nil {
		t.Fatal(err)
	}
	cut := filepath.Join(t.TempDir(), "cut.mkv") // 没下完的文件，索引在结尾还没有
	if err := os.WriteFile(cut, raw[:len(raw)/2], 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{mp4, cut} {
		if keys, err := mkvKeyframes(p); err == nil {
			t.Errorf("%s 应报没有索引，得到 %v", filepath.Base(p), keys)
		}
	}
	// 读不到索引就照旧用 ffprobe 数
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	info, err := m.Probe(ctx, mp4)
	if err != nil {
		t.Fatal(err)
	}
	if keys, err := m.keyframes(ctx, mp4, info); err != nil || len(keys) == 0 {
		t.Errorf("MP4 应改用 ffprobe：%v %v", keys, err)
	}
}

func FuzzMkvParse(f *testing.F) {
	f.Add([]byte{0x1A, 0x45, 0xDF, 0xA3, 0x80})
	f.Fuzz(func(t *testing.T, data []byte) {
		p := filepath.Join(t.TempDir(), "x.mkv")
		_ = os.WriteFile(p, data, 0o644)
		_, _ = mkvKeyframes(p) // 坏文件只能报错，不能崩
	})
}
