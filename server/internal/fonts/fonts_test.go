package fonts

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

type nameRec struct {
	platform, lang, id uint16
	text               string
}

type fakeFont struct {
	cff     bool
	names   []nameRec
	weight  uint16
	italic  bool
	chinese bool
}

func win(id uint16, text string) nameRec { return nameRec{platformWindows, 0x409, id, text} }

// named 是最常见的样子：一个家族名加一个全名。
func named(family string, weight uint16, chinese bool) fakeFont {
	return fakeFont{names: []nameRec{win(nameFamily, family), win(nameFull, family+" Full")}, weight: weight, chinese: chinese}
}

// sfnt 拼一个只有 name 和 OS/2 表的字体；base 是它在文件里的起点。
func (f fakeFont) sfnt(base int) []byte {
	be := binary.BigEndian
	var recs, strs []byte
	for _, n := range f.names {
		raw := []byte(n.text)
		if n.platform != platformMac {
			raw = nil
			for _, u := range utf16.Encode([]rune(n.text)) {
				raw = be.AppendUint16(raw, u)
			}
		}
		for _, v := range []uint16{n.platform, 1, n.lang, n.id, uint16(len(raw)), uint16(len(strs))} {
			recs = be.AppendUint16(recs, v)
		}
		strs = append(strs, raw...)
	}
	name := be.AppendUint16(nil, 0)
	name = be.AppendUint16(name, uint16(len(f.names)))
	name = be.AppendUint16(name, uint16(6+len(recs)))
	name = slices.Concat(name, recs, strs)
	os2 := make([]byte, 96)
	be.PutUint16(os2, 4)
	be.PutUint16(os2[4:], f.weight)
	if f.italic {
		os2[63] = 1
	}
	if f.chinese {
		be.PutUint32(os2[78:], 1<<18)
	}
	kind := uint32(tagTrueType)
	if f.cff {
		kind = tagCFF
	}
	out := be.AppendUint32(nil, kind)
	out = be.AppendUint16(out, 2)
	out = append(out, make([]byte, 6)...)
	at := base + 12 + 32
	for _, t := range []struct {
		tag  uint32
		data []byte
	}{{tagOS2, os2}, {tagName, name}} {
		for _, v := range []uint32{t.tag, 0, uint32(at), uint32(len(t.data))} {
			out = be.AppendUint32(out, v)
		}
		at += len(t.data)
	}
	return slices.Concat(out, os2, name)
}

func collection(list ...fakeFont) []byte {
	be := binary.BigEndian
	head := be.AppendUint32(nil, tagCollection)
	head = be.AppendUint32(head, 0x00010000)
	head = be.AppendUint32(head, uint32(len(list)))
	at := 12 + 4*len(list)
	var body []byte
	for _, f := range list {
		head = be.AppendUint32(head, uint32(at+len(body)))
		body = append(body, f.sfnt(at+len(body))...)
	}
	return append(head, body...)
}

func parse(t *testing.T, raw []byte) []Face {
	t.Helper()
	faces, err := Parse(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	return faces
}

func TestParseNames(t *testing.T) {
	names := []nameRec{win(nameFamily, "FZZhunYuan"), {platformWindows, langChinese, nameFamily, "方正准圆_GBK"},
		win(nameFull, "FZZhunYuan Bold"), win(namePostScript, "FZZY-PS"), {platformMac, 0, nameFamily, "MacName"}}
	for _, c := range []struct {
		cff  bool
		want []string
	}{
		{false, []string{"FZZhunYuan", "方正准圆_GBK", "FZZhunYuan Bold"}}, // TrueType 认全名
		{true, []string{"FZZhunYuan", "方正准圆_GBK", "FZZY-PS"}},          // CFF 认 PostScript 名
	} {
		f := parse(t, fakeFont{cff: c.cff, names: names, weight: 700, italic: true}.sfnt(0))[0]
		if !slices.Equal(f.Names, c.want) {
			t.Errorf("cff=%v：%q，应为 %q", c.cff, f.Names, c.want)
		}
		if f.Weight != 700 || !f.Italic || !f.Chinese {
			t.Errorf("粗细、斜体、中文认错了：%+v", f)
		}
	}
	// 只有 Mac 平台名字的老字体
	if f := parse(t, fakeFont{names: []nameRec{{platformMac, 0, nameFamily, "OldMac"}}, weight: 5}.sfnt(0))[0]; f.Names[0] != "OldMac" || f.Weight != 500 || f.Chinese {
		t.Errorf("老字体：%+v", f)
	}
	// 一个文件里有好几个
	if got := parse(t, collection(named("甲", 400, true), named("乙", 700, false))); len(got) != 2 || got[0].Names[0] != "甲" || got[1].Names[0] != "乙" {
		t.Errorf("ttc：%+v", got)
	}
	// 坏文件只报错，不崩
	good := named("甲", 400, true).sfnt(0)
	for n := range len(good) {
		_, _ = Parse(bytes.NewReader(good[:n]), int64(n))
	}
	for _, raw := range [][]byte{nil, []byte("not a font at all"), {0x74, 0x74, 0x63, 0x66, 0, 1, 0, 0, 0xff, 0xff, 0xff, 0xff}} {
		if _, err := Parse(bytes.NewReader(raw), int64(len(raw))); err == nil {
			t.Errorf("% x 不该算字体", raw)
		}
	}
}

const head = `[Script Info]
ScriptType: v4.00+

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour
Style: Default,方正准圆,50,&H00FFFFFF
Style: Top,@Kai Ti,50,&H00FFFFFF
Style: Unused,没用到,50,&H00FFFFFF
Style: Draw,画图用,50,&H00FFFFFF

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
`

func TestInASS(t *testing.T) {
	for name, c := range map[string]struct{ text, want string }{
		"样式里的字体":        {`Dialogue: 0,0:00:01.00,0:00:02.00,Default,,0,0,0,,你好，世界`, "方正准圆"},
		"竖排的 @ 去掉":      {`Dialogue: 0,0,0,Top,,0,0,0,,x`, "Kai Ti"},
		"没有的样式用默认的":     {`Dialogue: 0,0,0,Nope,,0,0,0,,x`, "方正准圆"},
		"注释不算":          {`Comment: 0,0,0,Default,,0,0,0,,x`, ""},
		"行内换字体":         {`Dialogue: 0,0,0,Default,,0,0,0,,a{\fnA B\fs20}b{\fn}c{\fnC}`, "方正准圆|A B"},
		"换了没显示文字的不算":    {`Dialogue: 0,0,0,Default,,0,0,0,,{\pos(1,2)\fnA}{\fnB}字`, "B"},
		"只画图形的不算":       {`Dialogue: 0,0,0,Draw,,0,0,0,,{\an7\p1}m 0 0 l 1 1{\p0}`, ""},
		"画完图形接着写字":      {`Dialogue: 0,0,0,Draw,,0,0,0,,{\p1}m 0 0{\p0}字`, "画图用"},
		`\pos 不是 \p`:    {`Dialogue: 0,0,0,Draw,,0,0,0,,{\pos(1,1)\pbo3}字`, "画图用"},
		`\r 换样式`:        {`Dialogue: 0,0,0,Default,,0,0,0,,{\fnA\rTop}字{\r}字`, "Kai Ti|方正准圆"},
		"动画里的字体":        {`Dialogue: 0,0,0,Default,,0,0,0,,{\t(0,1,\fnA)}字`, "A"},
		"只有换行":          {`Dialogue: 0,0,0,Default,,0,0,0,,{\fnA}\N\h `, ""},
		"没配对的括号":        {`Dialogue: 0,0,0,Default,,0,0,0,,{\fnA`, "方正准圆"},
		"大小写算同一个":       {"Dialogue: 0,0,0,Default,,0,0,0,,{\\fnabc}x\nDialogue: 0,0,0,Default,,0,0,0,,{\\fnABC}x", "abc"},
		"样式名带星号":        {`Dialogue: 0,0,0,*Top,,0,0,0,,x`, "Kai Ti"},
		"正文里有逗号":        {`Dialogue: 0,0,0,Default,,0,0,0,,a,b,{\fnA}c`, "方正准圆|A"},
		"Windows 换行也认得": {"Dialogue: 0,0,0,Default,,0,0,0,,{\\fnA}x\r\n", "A"},
	} {
		used, own := InASS("\ufeff" + head + c.text)
		if got := strings.Join(used, "|"); got != c.want || len(own) != 0 {
			t.Errorf("%s：%q，应为 %q", name, got, c.want)
		}
	}
}

func TestInASSEmbedded(t *testing.T) {
	raw := named("自带的", 400, true).sfnt(0)
	var enc []byte
	for i := 0; i < len(raw); i += 3 {
		var g [3]byte
		n := copy(g[:], raw[i:])
		v := uint32(g[0])<<16 | uint32(g[1])<<8 | uint32(g[2])
		for j := range n + 1 {
			enc = append(enc, byte(v>>(18-6*j)&63)+33)
		}
	}
	body := ""
	for ; len(enc) > 0; enc = enc[min(80, len(enc)):] {
		body += string(enc[:min(80, len(enc))]) + "\n"
	}
	_, own := InASS(strings.Replace(head, "[Events]", "[Fonts]\nfontname: a_0.ttf\n"+body+"fontname: broken.ttf\n[[[[\n\n[Events]", 1) + `Dialogue: 0,0,0,Default,,0,0,0,,{\fn自带的}x`)
	if len(own) != 1 || own[0].Faces[0].Names[0] != "自带的" || own[0].ID != "" {
		t.Fatalf("自带的字体没认出来：%+v", own)
	}
}

func write(t *testing.T, path string, raw []byte) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func newIndex(t *testing.T, p *Places) (*Index, string) {
	t.Helper()
	dir := t.TempDir()
	x := New(filepath.Join(dir, "cache", "index.json"), func() Places { return *p })
	x.System = []string{filepath.Join(dir, "system"), filepath.Join(dir, "没有这个目录")}
	return x, dir
}

func ids(list []Font) (out []string) {
	for _, f := range list {
		out = append(out, filepath.Base(f.Path))
	}
	return
}

func TestFindOrder(t *testing.T) {
	var p Places
	x, dir := newIndex(t, &p)
	p = Places{Main: filepath.Join(dir, "main"), Backup: filepath.Join(dir, "backup")}
	write(t, filepath.Join(dir, "main", "深", "一层", "both.ttf"), named("两边都有", 400, true).sfnt(0))
	write(t, filepath.Join(dir, "main", "bold.TTF"), named("两边都有", 700, true).sfnt(0))
	write(t, filepath.Join(dir, "main", "zz 重复.ttf"), named("两边都有", 700, true).sfnt(0))
	write(t, filepath.Join(dir, "main", "readme.txt"), []byte("x"))
	write(t, filepath.Join(dir, "main", "坏的.ttf"), []byte("x"))
	write(t, filepath.Join(dir, "backup", "d both.ttf"), named("两边都有", 400, true).sfnt(0))
	write(t, filepath.Join(dir, "backup", "a latin.ttf"), named("Latin", 400, false).sfnt(0))
	write(t, filepath.Join(dir, "backup", "b black.ttf"), named("特粗", 900, true).sfnt(0))
	write(t, filepath.Join(dir, "backup", "c regular.ttf"), named("常规体", 400, true).sfnt(0))
	write(t, filepath.Join(dir, "system", "sys.ttc"), collection(named("Noto Sans CJK JP", 400, true), named("Noto Sans CJK SC", 400, true)))

	own := []Font{{ID: "0", Faces: []Face{{Names: []string{"视频带的"}}}}, {Faces: []Face{{Names: []string{"字幕带的"}}}}}
	m := x.Find(context.Background(), []string{"两边都有", "latin", "noto sans cjk sc", "哪儿都没有", "视频带的", "字幕带的"}, own)
	if got, want := ids(m.Fonts), []string{"bold.TTF", "both.ttf", "a latin.ttf", "sys.ttc", "."}; !slices.Equal(got, want) {
		t.Errorf("找到 %q，应为 %q", got, want)
	}
	if !strings.HasPrefix(m.Fonts[1].Path, p.Main) {
		t.Errorf("字体路径该排在备用前面：%s", m.Fonts[1].Path)
	}
	if !slices.Equal(m.Missing, []string{"哪儿都没有"}) {
		t.Errorf("缺的：%q", m.Missing)
	}
	if m.Name != "常规体" {
		t.Errorf("备用目录里该挑中文常规体，得到 %q", m.Name)
	}
	main, backup, scanning := x.State()
	if main.Fonts != 3 || backup.Fonts != 4 || scanning != 0 {
		t.Errorf("状态：%+v %+v %d", main, backup, scanning)
	}

	// 编号只对扫到的字体有效
	if got, ok := x.Path(m.Fonts[0].ID); !ok || got != m.Fonts[0].Path {
		t.Errorf("按编号取：%q %v", got, ok)
	}
	for _, id := range []string{"", "..", "readme.txt", p.Main} {
		if got, ok := x.Path(id); ok {
			t.Errorf("%q 不该取到 %q", id, got)
		}
	}
}

func TestSubstitute(t *testing.T) {
	var p Places
	x, dir := newIndex(t, &p)
	ctx := context.Background()
	name := func() string {
		x.Rescan(ctx)
		return x.find(nil, nil).Name
	}
	if got := name(); got != "" || x.find(nil, nil).Substitute != nil {
		t.Errorf("什么字体都没有时：%q", got)
	}
	write(t, filepath.Join(dir, "main", "m.ttf"), named("主目录的", 400, true).sfnt(0))
	p.Main = filepath.Join(dir, "main")
	if got := name(); got != "主目录的" {
		t.Errorf("只有字体路径里有中文：%q", got)
	}
	write(t, filepath.Join(dir, "system", "sys.ttc"), collection(named("Noto Sans CJK JP", 400, true), named("Noto Sans CJK SC", 400, true)))
	if got := name(); got != "Noto Sans CJK SC" {
		t.Errorf("系统字体该挑简体的：%q", got)
	}
	// 备用目录里只有英文字体，中文还得用系统的
	write(t, filepath.Join(dir, "latin", "l.ttf"), named("Latin", 400, false).sfnt(0))
	p.Backup = filepath.Join(dir, "latin")
	if got := name(); got != "Noto Sans CJK SC" {
		t.Errorf("备用目录没有中文：%q", got)
	}
	// 指明一个文件就用它，粗的也行
	p.Backup = write(t, filepath.Join(dir, "one.ttf"), named("指定的", 900, false).sfnt(0))
	if got := name(); got != "指定的" {
		t.Errorf("备用是一个文件：%q", got)
	}
	if m := x.find([]string{"指定的"}, nil); len(m.Fonts) != 1 {
		t.Errorf("备用文件也要能按名字找到：%+v", m)
	}
}

func TestRescan(t *testing.T) {
	var p Places
	x, dir := newIndex(t, &p)
	p.Main = filepath.Join(dir, "main")
	ctx := context.Background()
	a := write(t, filepath.Join(p.Main, "a.ttf"), named("甲", 400, true).sfnt(0))
	find := func(x *Index, name string) bool { return len(x.Find(ctx, []string{name}, nil).Missing) == 0 }
	if !find(x, "甲") {
		t.Fatal("第一次用时应当先扫一遍")
	}

	// 刚扫过就不再扫；过一会儿新放进去的能找到
	write(t, filepath.Join(p.Main, "b.ttf"), named("乙", 400, true).sfnt(0))
	if find(x, "乙") {
		t.Error("刚扫过，不该马上又扫")
	}
	x.scanned = time.Now().Add(-time.Minute)
	if !find(x, "乙") {
		t.Error("新放进去的字体没找到")
	}

	// 重启后用存下来的结果：大小和修改时间没变就不重读
	info, _ := os.Stat(a)
	broken := bytes.Repeat([]byte{0}, int(info.Size()))
	if err := os.WriteFile(a, broken, 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(a, info.ModTime(), info.ModTime())
	y := New(x.file, x.places)
	y.System = nil
	if !find(y, "甲") {
		t.Error("没用上存下来的索引")
	}
	// 内容换了要重读
	_ = os.Chtimes(a, time.Now(), info.ModTime().Add(time.Hour))
	y.Rescan(ctx)
	if find(y, "甲") {
		t.Error("文件换过了，还当是旧的")
	}

	// 盘掉了：报错，读过的结果留着
	away := p.Main + "-away"
	if err := os.Rename(p.Main, away); err != nil {
		t.Fatal(err)
	}
	y.Rescan(ctx)
	if main, _, _ := y.State(); main.Error == "" || main.Fonts != 0 {
		t.Errorf("目录不见了：%+v", main)
	}
	if len(y.known) != 2 {
		t.Errorf("读过的结果应当留着：%d", len(y.known))
	}

	// 改了路径，后台会扫到新的
	p.Main = away
	if _, _, scanning := y.State(); scanning == 0 {
		t.Error("刚改过路径，应当显示正在扫描")
	}
	y.Refresh()
	for range 100 {
		if _, _, scanning := y.State(); scanning == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !find(y, "乙") {
		t.Error("换路径后没扫到")
	}
}

// 刚改过路径就播放：按新路径找，不能拿旧清单回答。
func TestFindAfterPathChange(t *testing.T) {
	var p Places
	x, dir := newIndex(t, &p)
	ctx := context.Background()
	write(t, filepath.Join(dir, "old", "old.ttf"), named("甲", 400, true).sfnt(0))
	write(t, filepath.Join(dir, "new", "new.ttf"), named("甲", 400, true).sfnt(0))
	write(t, filepath.Join(dir, "new", "more.ttf"), named("乙", 400, true).sfnt(0))
	p.Main = filepath.Join(dir, "old")
	x.Rescan(ctx)

	p.Main = filepath.Join(dir, "new")
	m := x.Find(ctx, []string{"甲", "乙"}, nil)
	if got := ids(m.Fonts); !slices.Equal(got, []string{"new.ttf", "more.ttf"}) || len(m.Missing) > 0 {
		t.Errorf("换路径后找到 %q，缺 %q", got, m.Missing)
	}

	// 改路径时正好有一次扫描在跑，它扫的还是旧路径：等它完了要再扫一次
	gate := make(chan struct{})
	x.runs.DoChan("", func() (any, error) { <-gate; return nil, nil })
	p.Main = filepath.Join(dir, "old")
	time.AfterFunc(50*time.Millisecond, func() { close(gate) })
	if got := ids(x.Find(ctx, []string{"甲"}, nil).Fonts); !slices.Equal(got, []string{"old.ttf"}) {
		t.Errorf("旧的扫描完了没有再扫：%q", got)
	}

	// 等到时间了还没扫到新路径：宁可说缺，也不给旧路径的字体
	gate = make(chan struct{})
	defer close(gate)
	x.runs.DoChan("", func() (any, error) { <-gate; return nil, nil })
	p.Main = filepath.Join(dir, "new")
	ctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if m := x.Find(ctx, []string{"甲"}, nil); len(m.Fonts) > 0 || m.Substitute != nil || len(m.Missing) != 1 {
		t.Errorf("没扫到新路径时给了旧字体：%+v", m)
	}
}

func TestCheckPath(t *testing.T) {
	dir := t.TempDir()
	good, bad := write(t, filepath.Join(dir, "a.ttf"), named("甲", 400, true).sfnt(0)), write(t, filepath.Join(dir, "b.ttf"), []byte("x"))
	secret := write(t, filepath.Join(dir, "secret.txt"), named("甲", 400, true).sfnt(0))
	for _, c := range []struct {
		path   string
		fileOK bool
		ok     bool
	}{
		{"", false, true}, {dir, false, true}, {dir, true, true}, {good, true, true}, {good, false, false}, {bad, true, false},
		{secret, true, false}, {filepath.Join(dir, "没有"), true, false}, {"fonts", false, false},
	} {
		if err := CheckPath(c.path, c.fileOK); (err == nil) != c.ok {
			t.Errorf("%q（可以填文件：%v）：%v", c.path, c.fileOK, err)
		}
	}
}
