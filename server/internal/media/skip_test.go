package media

import (
	"math"
	"math/rand"
	"testing"

	"github.com/united-pooh/anicamp/server/internal/store"
)

func TestCommonSegmentFindsSharedIntro(t *testing.T) {
	items := func(sec float64) int { return int(sec / fpItemSec) }
	r := rand.New(rand.NewSource(1))
	noise := func(n int) []uint32 {
		out := make([]uint32, n)
		for i := range out {
			out[i] = r.Uint32()
		}
		return out
	}
	// 90 秒的公共片段，A 里从 20 秒开始，B 里从 5 秒开始
	shared := noise(items(90))
	a := append(append(noise(items(20)), shared...), noise(400)...)
	b := append(append(noise(items(5)), shared...), noise(300)...)
	// B 的公共段里掺一点位翻转，模拟不同编码
	off := items(5)
	for i := off; i < off+len(shared); i += 7 {
		b[i] ^= 0x7
	}
	sa, sb, ok := CommonSegment(a, b)
	if !ok {
		t.Fatal("没找到公共片段")
	}
	if math.Abs(sa[0]-20) > 1 || math.Abs(sb[0]-5) > 1 || math.Abs((sa[1]-sa[0])-90) > 1.5 {
		t.Fatalf("sa=%v sb=%v", sa, sb)
	}
}

func TestCommonSegmentRejectsUnrelated(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	a, b := make([]uint32, 800), make([]uint32, 800)
	for i := range a {
		a[i], b[i] = r.Uint32(), r.Uint32()
	}
	if _, _, ok := CommonSegment(a, b); ok {
		t.Fatal("随机数据不该有公共片段")
	}
}

func TestResolveSkipsPriority(t *testing.T) {
	got := ResolveSkips([]store.SkipSegment{
		{Kind: "op", StartSec: 10, EndSec: 100, Source: store.SkipAniSkip},
		{Kind: "op", StartSec: 12, EndSec: 102, Source: store.SkipManual},
		{Kind: "op", StartSec: 11, EndSec: 101, Source: store.SkipFingerprint},
		{Kind: "ed", StartSec: 1300, EndSec: 1390, Source: store.SkipAniSkip},
		{Kind: "op", Source: store.SkipNone},
	})
	if len(got) != 2 || got[0].Source != store.SkipManual || got[1].Source != store.SkipAniSkip {
		t.Fatalf("got %+v", got)
	}
}

func TestParseTmdbID(t *testing.T) {
	for in, want := range map[string][3]any{
		"tv/105248/season/2": {"tv", int64(105248), 2},
		"tv/335788":          {"tv", int64(335788), 1},
		"movie/12":           {"movie", int64(12), 1},
	} {
		k, id, s, _ := parseTmdbID(in)
		if k != want[0] || id != want[1] || s != want[2] {
			t.Errorf("parseTmdbID(%q) = %s %d %d", in, k, id, s)
		}
	}
}

func TestAllowedImage(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://lain.bgm.tv/pic/cover/l/55/e2/568244_e64dA.jpg": true,
		"https://image.tmdb.org/t/p/w780/abc.jpg":                true,
		"http://lain.bgm.tv/pic/a.jpg":                           false,
		"https://evil.example/a.jpg":                             false,
		"https://lain.bgm.tv.evil.example/a.jpg":                 false,
	} {
		if got := AllowedImage(raw); got != want {
			t.Errorf("AllowedImage(%q) = %v", raw, got)
		}
	}
}
