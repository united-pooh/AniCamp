package media

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

const assHead = `[Script Info]
ScriptType: v4.00+
PlayResX: 640
PlayResY: 360

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,方正准圆,40,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,2,0,2,10,10,10,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
`

func TestDecodeText(t *testing.T) {
	simplified := assHead + "Dialogue: 0,0:00:01.00,0:00:02.00,Default,,0,0,0,,我们今天去营地看星星，好不好？\n"
	traditional := strings.ReplaceAll(assHead, "方正准圆", "華康儷中黑") + "Dialogue: 0,0:00:01.00,0:00:02.00,Default,,0,0,0,,我們今天去營地看星星，好不好？\n"
	utf16Of := func(s string, order binary.AppendByteOrder, bom bool) []byte {
		var out []byte
		if bom {
			out = order.AppendUint16(out, 0xFEFF)
		}
		for _, u := range utf16.Encode([]rune(s)) {
			out = order.AppendUint16(out, u)
		}
		return out
	}
	gbk, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(simplified))
	if err != nil {
		t.Fatal(err)
	}
	big5, err := traditionalchinese.Big5.NewEncoder().Bytes([]byte(traditional))
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		raw  []byte
		want string
	}{
		"UTF-8":        {[]byte(simplified), simplified},
		"UTF-8 BOM":    {[]byte("\ufeff" + simplified), simplified},
		"UTF-16LE BOM": {utf16Of(simplified, binary.LittleEndian, true), simplified},
		"UTF-16BE BOM": {utf16Of(simplified, binary.BigEndian, true), simplified},
		"UTF-16LE":     {utf16Of(simplified, binary.LittleEndian, false), simplified},
		"GBK":          {gbk, simplified},
		"Big5":         {big5, traditional},
	} {
		if got := decodeText(c.raw, "a.ass"); got != c.want {
			t.Errorf("%s 解错了：%q", name, got[max(0, len(got)-60):])
		}
	}
	// UTF-8 里混了一个坏字节，不能整篇当成 GBK
	if got := decodeText([]byte(strings.Replace(simplified, "星星", "星\xff星", 1)), "a.ass"); !strings.Contains(got, "我们今天去营地看星\ufffd星") {
		t.Errorf("坏了一个字节就认不出来了：%q", got[len(got)-60:])
	}
}

func TestReadASS(t *testing.T) {
	dir := t.TempDir()
	good, bad := filepath.Join(dir, "a.ass"), filepath.Join(dir, "b.ass")
	_ = os.WriteFile(good, []byte("\ufeff"+assHead), 0o644)
	_ = os.WriteFile(bad, []byte("1\n00:00:01,000 --> 00:00:02,000\n其实是 srt\n"), 0o644)
	if got, err := ReadASS(good); err != nil || got != assHead {
		t.Errorf("读字幕：%v %q", err, got)
	}
	if _, err := ReadASS(bad); !errors.Is(err, ErrNotASS) {
		t.Errorf("不是 ASS 的要拦下：%v", err)
	}
}

// makeASS 生成一段带 ASS 字幕和附带文件的 MKV。
func makeASS(t *testing.T, m *Service, attach []string, extra ...string) string {
	t.Helper()
	dir := t.TempDir()
	sub, out := filepath.Join(dir, "in.ass"), filepath.Join(dir, "a.mkv")
	text := assHead + `Dialogue: 3,0:00:01.00,0:00:02.50,Default,,0,0,0,,{\pos(100,50)\fnKaiTi\t(\fs80)}营地` + "\n"
	if err := os.WriteFile(sub, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"-v", "error", "-f", "lavfi", "-i", "testsrc=size=160x90:rate=4:duration=4", "-i", sub}
	for _, a := range attach {
		args = append(args, "-attach", a)
	}
	args = append(args, "-map", "0:v", "-map", "1:s", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:s", "copy")
	for i, a := range attach {
		mime := "application/x-truetype-font"
		if filepath.Ext(a) == ".txt" {
			mime = "text/plain"
		}
		args = append(args, "-metadata:s:t:"+string(rune('0'+i)), "mimetype="+mime)
	}
	if b, err := exec.Command(m.ffmpeg(), append(append(args, extra...), out)...).CombinedOutput(); err != nil {
		t.Skipf("本机 ffmpeg 生成不了 ASS 样片：%v %s", err, b)
	}
	return out
}

func TestEmbeddedASS(t *testing.T) {
	m := newTestService(t)
	ctx := context.Background()
	for name, extra := range map[string][]string{"plain": nil, "offset": {"-output_ts_offset", "10"}} {
		src := makeASS(t, m, nil, extra...)
		got, err := m.EmbeddedASS(ctx, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"Style: Default,方正准圆,40", "PlayResX: 640", `0:00:01.00,0:00:02.50,Default,,0,0,0,,{\pos(100,50)\fnKaiTi\t(\fs80)}营地`} {
			if !strings.Contains(got, want) {
				t.Errorf("%s：少了 %q\n%s", name, want, got)
			}
		}
		if _, err := m.EmbeddedASS(ctx, src, 1); !errors.Is(err, ErrNotASS) {
			t.Errorf("没有的轨道：%v", err)
		}
		// 取过的直接用
		ffmpeg := m.ffmpeg()
		m.tools.Load().ffmpeg = filepath.Join(t.TempDir(), "没有这个程序")
		if _, err := m.EmbeddedASS(ctx, src, 0); err != nil {
			t.Errorf("%s：没用缓存：%v", name, err)
		}
		m.tools.Load().ffmpeg = ffmpeg
	}
	// 图形字幕和文字字幕不是一回事
	if _, err := m.EmbeddedASS(ctx, makePGS(t, m, "p.mkv", "4", pgsCue(1, 2)), 0); !errors.Is(err, ErrNotASS) {
		t.Errorf("PGS：%v", err)
	}
}

func TestAttachedFonts(t *testing.T) {
	m := newTestService(t)
	var font string
	for _, p := range []string{os.Getenv("WINDIR") + `\Fonts\arial.ttf`, "/System/Library/Fonts/Supplemental/Arial.ttf",
		"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf", "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc"} {
		if fileExists(p) {
			font = p
			break
		}
	}
	if font == "" {
		t.Skip("本机没有能拿来测的字体")
	}
	want, err := os.ReadFile(font)
	if err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(t.TempDir(), "readme.txt")
	_ = os.WriteFile(note, []byte("不是字体"), 0o644)
	src := makeASS(t, m, []string{note, font})
	list := m.AttachedFonts(src)
	if len(list) != 1 || list[0].ID != "0" || len(list[0].Faces) == 0 {
		t.Fatalf("附带的字体：%+v", list)
	}
	f, err := m.OpenAttachedFont(src, 0)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(f)
	f.Close()
	if err != nil || string(got) != string(want) {
		t.Errorf("读出来的字体和原来的不一样：%d 字节，应为 %d（%v）", len(got), len(want), err)
	}
	for _, n := range []int{-1, 1} {
		if _, err := m.OpenAttachedFont(src, n); !errors.Is(err, ErrNoFont) {
			t.Errorf("第 %d 个：%v", n, err)
		}
	}
	if list := m.AttachedFonts(note); len(list) != 0 {
		t.Errorf("不是 MKV：%+v", list)
	}
}

// 外挂字幕是 GBK 时，退回纯文字也要能看。
func TestSubtitleReadsGBK(t *testing.T) {
	dir := t.TempDir()
	m := New(nil, nil, nil, filepath.Join(dir, "cache"), func() string { return "" })
	if m.ffmpeg() == "" {
		t.Skip("本机没有 ffmpeg")
	}
	for name, text := range map[string]string{
		"a.ass": "[Script Info]\nScriptType: v4.00+\n\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\nDialogue: 0,0:00:01.00,0:00:03.00,Default,,0,0,0,,你好，营地\n",
		"b.srt": "1\n00:00:01,000 --> 00:00:03,000\n你好，营地\n",
	} {
		raw, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		src := filepath.Join(dir, name)
		if err := os.WriteFile(src, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		vtt, err := m.Subtitle(context.Background(), name, src, -1)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got, _ := os.ReadFile(vtt); !strings.Contains(string(got), "你好，营地") {
			t.Fatalf("%s 转出来是 %q", name, got)
		}
	}
}
