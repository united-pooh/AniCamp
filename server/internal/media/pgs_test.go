package media

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

// pgsSegment 拼一个 .sup 段：PG、显示时刻、解码时刻、类型、长度、内容。
func pgsSegment(at float64, kind byte, body []byte) []byte {
	b := []byte("PG")
	b = binary.BigEndian.AppendUint32(b, uint32(math.Round(at*90000)))
	b = binary.BigEndian.AppendUint32(b, 0)
	b = append(b, kind)
	b = binary.BigEndian.AppendUint16(b, uint16(len(body)))
	return append(b, body...)
}

// pgsCue 从 from 秒显示一个 2×1 的白点，到 to 秒消失。
func pgsCue(from, to float64) []byte {
	head := func(state byte, objects ...byte) []byte {
		return append([]byte{0x07, 0x80, 0x04, 0x38, 0x10, 0, 0, state, 0, 0}, objects...) // 1920×1080
	}
	window := []byte{1, 0, 0, 100, 3, 132, 0, 2, 0, 1}
	return slices.Concat(
		pgsSegment(from, 0x16, head(0x80, 1, 0, 0, 0, 0, 0, 100, 3, 132)),
		pgsSegment(from, 0x17, window),
		pgsSegment(from, 0x14, []byte{0, 0, 1, 235, 128, 128, 255}),
		pgsSegment(from, 0x15, []byte{0, 0, 0, 0xC0, 0, 0, 8, 0, 2, 0, 1, 1, 1, 0, 0}),
		pgsSegment(from, 0x80, nil),
		pgsSegment(to, 0x16, head(0x00, 0)),
		pgsSegment(to, 0x17, window),
		pgsSegment(to, 0x80, nil),
	)
}

// makePGS 生成一段带 PGS 字幕的片子；extra 加在输出文件前面。
func makePGS(t *testing.T, m *Service, name, seconds string, sup []byte, extra ...string) string {
	t.Helper()
	dir := t.TempDir()
	subs, out := filepath.Join(dir, "in.sup"), filepath.Join(dir, name)
	if err := os.WriteFile(subs, sup, 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"-v", "error", "-copyts", "-f", "lavfi", "-i", "testsrc=size=160x90:rate=4:duration=" + seconds, "-i", subs,
		"-map", "0:v", "-map", "1:s", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-g", "8", "-c:s", "copy"}
	if b, err := exec.Command(m.ffmpeg(), append(append(args, extra...), out)...).CombinedOutput(); err != nil {
		t.Skipf("本机 ffmpeg 生成不了 PGS 样片：%v %s", err, b)
	}
	return out
}

// pgsTimes 列出 .sup 里每次换画面的时刻。
func pgsTimes(t *testing.T, file string) []float64 {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var out []float64
	for len(raw) >= 13 {
		if string(raw[:2]) != "PG" {
			t.Fatalf("不是 .sup 数据：% x", raw[:13])
		}
		if raw[10] == 0x16 {
			out = append(out, math.Round(float64(binary.BigEndian.Uint32(raw[2:]))/9000)/10)
		}
		raw = raw[13+int(binary.BigEndian.Uint16(raw[11:])):]
	}
	return out
}

func TestPGSParts(t *testing.T) {
	m := newTestService(t)
	sup := slices.Concat(pgsCue(5, 8), pgsCue(295, 310), pgsCue(910, 913))
	for name, extra := range map[string][]string{"plain.mkv": nil, "offset.mkv": {"-output_ts_offset", "10"}} {
		t.Run(name, func(t *testing.T) {
			src := makePGS(t, m, name, "920", sup, extra...)
			// 每一段要有自己的字幕，还要有开头那一刻仍显示着的；不带别处的
			for _, c := range []struct {
				at, start float64
				has, not  []float64
			}{
				{0, 0, []float64{5, 8, 295}, []float64{910}},
				{299.9, 0, []float64{5, 8, 295}, []float64{910}},
				{300, 300, []float64{295, 310}, []float64{5, 8, 910}},
				{700, 600, nil, []float64{5, 295, 310, 910}},
				{915, 900, []float64{910, 913}, []float64{5, 295, 310}},
			} {
				p, err := m.PGS(context.Background(), src, 0, c.at)
				if err != nil {
					t.Fatal(err)
				}
				if p.Start != c.start || p.End != c.start+pgsPart {
					t.Errorf("%g 秒取到 [%g, %g)", c.at, p.Start, p.End)
				}
				got := pgsTimes(t, p.File)
				for _, v := range c.has {
					if !slices.Contains(got, v) {
						t.Errorf("%g 秒那段少了 %g 秒的字幕：%v", c.at, v, got)
					}
				}
				for _, v := range c.not {
					if slices.Contains(got, v) {
						t.Errorf("%g 秒那段多了 %g 秒的字幕：%v", c.at, v, got)
					}
				}
			}
		})
	}
}

func TestPGSRequests(t *testing.T) {
	m := newTestService(t)
	src := makePGS(t, m, "a.mkv", "20", pgsCue(5, 8))
	ctx := context.Background()

	// 同时要同一段：都拿到，只留一个文件
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := m.PGS(ctx, src, 0, 3); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	p, err := m.PGS(ctx, src, 0, 3)
	if err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(filepath.Dir(p.File)); len(left) != 1 {
		t.Errorf("缓存目录里应当只有一个文件：%v", left)
	}

	// 取过的直接用，不再跑 ffmpeg；没字幕的空段也算取过
	late, err := m.PGS(ctx, src, 0, 9000)
	if err != nil {
		t.Fatal(err)
	}
	if got := pgsTimes(t, late.File); len(got) != 0 {
		t.Errorf("片尾之后不该有字幕：%v", got)
	}
	m.tools.Load().ffmpeg = filepath.Join(t.TempDir(), "没有这个程序")
	for _, at := range []float64{3, 9000} {
		if _, err := m.PGS(ctx, src, 0, at); err != nil {
			t.Errorf("%g 秒那段没用缓存：%v", at, err)
		}
	}

	if _, err := m.PGS(ctx, src, 1, 0); !errors.Is(err, ErrNotPGS) {
		t.Errorf("没有的轨道：%v", err)
	}
}
