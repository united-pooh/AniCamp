package media

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"golang.org/x/sync/errgroup"
)

// 首页一屏有上百张封面，一张一个请求要排队，每张还是 400 宽、几十 KB。
// 所以先把封面缩到海报墙用得着的大小，首页再把它们打成一个包，一次传完（Pack）。

const (
	thumbW, thumbH = 280, 420 // 4K 屏上最大的海报约 260 宽
	thumbQuality   = 75
	thumbMaxPixels = 50_000_000 // 用户传的图可能很大，再大就不缩了，照原样单独请求
	packMaxStage   = 512 << 10  // 舞台大图排在包的最前面，太大会拖慢后面的封面
)

// Cover 是一部作品的封面。
type Cover struct {
	URL    string // 给前端的地址，包里用它认图
	Custom int64  // 用户自己传过海报时是作品编号，否则是 0
}

func (m *Service) thumbPath(url string) string {
	sum := sha1.Sum([]byte(url))
	name := hex.EncodeToString(sum[:])
	return filepath.Join(m.cacheDir, "thumbs", name[:2], name+".jpg")
}

// coverSource 是这张封面在本地的原图，还没下载过就是空串。
func (m *Service) coverSource(c Cover) string {
	if c.Custom > 0 {
		p, _ := m.CustomImagePath("poster", c.Custom)
		return p
	}
	for _, p := range []string{m.imageCachePath(m.cardImage(c.URL)), m.imageCachePath(c.URL)} {
		if fileExists(p) {
			return p
		}
	}
	return ""
}

// makeThumb 缩一张封面；已经有了、本地没有原图、以前缩不了的都直接跳过。
func (m *Service) makeThumb(c Cover) error {
	dst := m.thumbPath(c.URL)
	if _, bad := m.thumbBad.Load(c.URL); bad || c.URL == "" || fileExists(dst) {
		return nil
	}
	src := m.coverSource(c)
	if src == "" {
		return nil
	}
	_, err, _ := m.thumbRuns.Do(dst, func() (any, error) {
		m.thumbSlots <- struct{}{}
		defer func() { <-m.thumbSlots }()
		return nil, shrink(src, dst)
	})
	if err != nil {
		m.thumbBad.Store(c.URL, true)
	}
	return err
}

// MakeThumbs 把还没缩的封面都缩好。
func (m *Service) MakeThumbs(ctx context.Context, covers []Cover) {
	var g errgroup.Group
	g.SetLimit(cap(m.thumbSlots))
	for _, c := range covers {
		if ctx.Err() != nil {
			break
		}
		g.Go(func() error {
			_ = m.makeThumb(c) // 缩不了的照原样单独请求，页面上不缺图
			return nil
		})
	}
	_ = g.Wait()
}

func thumbWorkers() int { return max(1, runtime.NumCPU()/2) }

// shrink 把 src 缩到刚好盖满 thumbW × thumbH，不裁切、不放大。
func shrink(src, dst string) error {
	raw, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width*cfg.Height > thumbMaxPixels {
		return fmt.Errorf("图片尺寸不合适：%d×%d", cfg.Width, cfg.Height)
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	b := img.Bounds()
	scale := min(1, max(float64(thumbW)/float64(b.Dx()), float64(thumbH)/float64(b.Dy())))
	out := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(b.Dx())*scale+0.5)), max(1, int(float64(b.Dy())*scale+0.5))))
	draw.Draw(out, out.Bounds(), image.Black, image.Point{}, draw.Src) // JPEG 没有透明
	draw.CatmullRom.Scale(out, out.Bounds(), img, b, draw.Over, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: thumbQuality}); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

// PackFile 是包里的一张图：Key 是前端认图用的名字，Path 是本地文件。
type PackFile struct{ Key, Path string }

// Pack 是打成一个包的图。格式：4 字节小端的目录长度、JSON 目录、按目录顺序接在一起的图片。
type Pack struct {
	Tag   string // 内容不变它就不变
	files []PackFile
}

// NewPack 按顺序收进已经备好的图：先舞台大图，再封面。没备好的不等，在后台去缩，这次由页面单独请求。
func (m *Service) NewPack(stage PackFile, covers []Cover) *Pack {
	p := &Pack{}
	sum := sha1.New()
	add := func(f PackFile, limit int64) bool {
		info, err := os.Stat(f.Path)
		if err != nil || info.Size() == 0 || info.Size() > limit {
			return false
		}
		fmt.Fprintf(sum, "%s\n%d %d\n", f.Key, info.Size(), info.ModTime().UnixNano())
		p.files = append(p.files, f)
		return true
	}
	if stage.Path != "" {
		add(stage, packMaxStage)
	}
	seen := map[string]bool{"": true}
	var missing []Cover
	for _, c := range covers {
		if seen[c.URL] {
			continue
		}
		seen[c.URL] = true
		if !add(PackFile{c.URL, m.thumbPath(c.URL)}, 1<<20) {
			missing = append(missing, c)
		}
	}
	if len(missing) > 0 && m.thumbFill.CompareAndSwap(false, true) {
		go func() {
			defer m.thumbFill.Store(false)
			m.MakeThumbs(context.Background(), missing)
		}()
	}
	p.Tag = `"` + hex.EncodeToString(sum.Sum(nil)[:10]) + `"`
	return p
}

type packEntry struct {
	Key  string `json:"k"`
	Size int    `json:"n"`
	Type string `json:"t"`
}

// Bytes 读出整个包。刚好被清掉的图跳过，不影响别的。
func (p *Pack) Bytes() ([]byte, error) {
	entries := make([]packEntry, 0, len(p.files))
	var body bytes.Buffer
	for _, f := range p.files {
		raw, err := os.ReadFile(f.Path)
		if err != nil {
			continue
		}
		entries = append(entries, packEntry{f.Key, len(raw), http.DetectContentType(raw)})
		body.Write(raw)
	}
	head, err := json.Marshal(entries)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, 4+len(head)+body.Len())
	out = binary.LittleEndian.AppendUint32(out, uint32(len(head)))
	return append(append(out, head...), body.Bytes()...), nil
}

// ReadPack 拆开一个包，给测试和排查用。
func ReadPack(r io.Reader) (map[string][]byte, []string, error) {
	var n uint32
	if err := binary.Read(r, binary.LittleEndian, &n); err != nil {
		return nil, nil, err
	}
	if n > 4<<20 {
		return nil, nil, errors.New("目录太长")
	}
	head := make([]byte, n)
	if _, err := io.ReadFull(r, head); err != nil {
		return nil, nil, err
	}
	var entries []packEntry
	if err := json.Unmarshal(head, &entries); err != nil {
		return nil, nil, err
	}
	files, order := map[string][]byte{}, []string{}
	for _, e := range entries {
		raw := make([]byte, e.Size)
		if _, err := io.ReadFull(r, raw); err != nil {
			return nil, nil, err
		}
		files[e.Key] = raw
		order = append(order, e.Key)
	}
	return files, order, nil
}
