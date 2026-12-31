package media

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 90, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// 首页的包：舞台大图在最前，封面缩小后按页面顺序排；本地还没有的不在包里，由页面单独请求。
func TestPackHoldsCoversInPageOrder(t *testing.T) {
	m, dir := newCustomSvc(t)
	save := func(url string, raw []byte) {
		p := m.imageCachePath(url)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	save("https://x/big.png", pngOf(t, 800, 1100))
	save("https://x/small.png", pngOf(t, 100, 150))
	save("https://x/broken.png", []byte("不是图片"))
	if _, err := m.SaveCustomImage("poster", 7, bytes.NewReader(pngOf(t, 600, 600))); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(dir, "stage.png")
	if err := os.WriteFile(stage, pngOf(t, 32, 18), 0o644); err != nil {
		t.Fatal(err)
	}
	covers := []Cover{{URL: "https://x/small.png"}, {URL: "https://x/none.png"}, {URL: "/api/custom?v=1", Custom: 7}, {URL: "https://x/broken.png"}, {URL: "https://x/big.png"}, {URL: "https://x/small.png"}, {}}
	m.MakeThumbs(context.Background(), covers)

	pack := m.NewPack(PackFile{"舞台", stage}, covers)
	raw, err := pack.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	files, order, err := ReadPack(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"舞台", "https://x/small.png", "/api/custom?v=1", "https://x/big.png"}; !slices.Equal(order, want) {
		t.Fatalf("包里是 %v，应为 %v", order, want)
	}
	for key, want := range map[string]image.Point{
		"舞台":                  {32, 18},   // 原样
		"https://x/small.png": {100, 150}, // 不放大
		"https://x/big.png":   {305, 420}, // 刚好盖满，不裁切
		"/api/custom?v=1":     {420, 420},
	} {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(files[key]))
		if err != nil || (image.Point{cfg.Width, cfg.Height}) != want {
			t.Errorf("%s 是 %d×%d（%v），应为 %v", key, cfg.Width, cfg.Height, err, want)
		}
	}

	if again := m.NewPack(PackFile{"舞台", stage}, covers); again.Tag != pack.Tag {
		t.Errorf("内容没变，标记却从 %s 变成 %s", pack.Tag, again.Tag)
	}
	m.PurgeImage("https://x/big.png") // 换封面时旧的小图也要清掉
	if less := m.NewPack(PackFile{"舞台", stage}, covers); less.Tag == pack.Tag || len(less.files) != 3 {
		t.Errorf("清掉一张后还有 %d 张，标记 %s", len(less.files), less.Tag)
	}
	if err := os.WriteFile(stage, make([]byte, packMaxStage+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if p := m.NewPack(PackFile{"舞台", stage}, nil); len(p.files) != 0 {
		t.Error("太大的舞台图会拖慢后面的封面，不该放进包里")
	}
}
