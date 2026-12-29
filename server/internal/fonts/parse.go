// Package fonts 给特效字幕（ASS / SSA）找字体：读字体文件里的名字，按名字在几个目录里找，找不到就挑一个代替。
//
// 画字幕的是网页里的 libass，所以名字怎么算对上，处处照它的规则来，
// 否则会出现「服务器说找到了，画的时候却没有」。
package fonts

import (
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode/utf16"
)

// Face 是字体文件里的一个字体；.ttc / .otc 一个文件里有好几个。
type Face struct {
	Names   []string `json:"n"` // 字幕里写哪些名字算是它；第一个是家族名
	Weight  int      `json:"w"` // 400 常规、700 粗体
	Italic  bool     `json:"i,omitempty"`
	Chinese bool     `json:"c,omitempty"` // 带简体中文
}

var errNotFont = errors.New("不是能用的字体文件")

const (
	maxFaces     = 256
	maxNameTable = 4 << 20

	tagCollection = 0x74746366 // ttcf
	tagCFF        = 0x4F54544F // OTTO
	tagTrueType   = 0x00010000
	tagAppleTrue  = 0x74727565 // true
	tagName       = 0x6E616D65 // name
	tagOS2        = 0x4F532F32 // OS/2

	platformMac     = 1
	platformWindows = 3
	langChinese     = 0x0804

	nameFamily, nameFull, namePostScript, nameTypoFamily = 1, 4, 6, 16
)

// Parse 读出字体文件里每个字体的名字和粗细。只读几张小表，几十 MB 的字体也很快。
func Parse(r io.ReaderAt, size int64) ([]Face, error) {
	head, err := read(r, 0, 12, size)
	if err != nil {
		return nil, err
	}
	offsets := []int64{0}
	if binary.BigEndian.Uint32(head) == tagCollection {
		n := binary.BigEndian.Uint32(head[8:])
		if n == 0 || n > maxFaces {
			return nil, errNotFont
		}
		list, err := read(r, 12, int64(n)*4, size)
		if err != nil {
			return nil, err
		}
		offsets = offsets[:0]
		for i := range int(n) {
			offsets = append(offsets, int64(binary.BigEndian.Uint32(list[i*4:])))
		}
	}
	var out []Face
	for _, at := range offsets {
		if f, err := parseFace(r, at, size); err == nil {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		return nil, errNotFont
	}
	return out, nil
}

func read(r io.ReaderAt, at, n, size int64) ([]byte, error) {
	if at < 0 || n < 0 || at+n > size {
		return nil, errNotFont
	}
	b := make([]byte, n)
	if _, err := r.ReadAt(b, at); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return b, nil
}

func parseFace(r io.ReaderAt, at, size int64) (Face, error) {
	head, err := read(r, at, 12, size)
	if err != nil {
		return Face{}, err
	}
	kind := binary.BigEndian.Uint32(head)
	if kind != tagTrueType && kind != tagAppleTrue && kind != tagCFF {
		return Face{}, errNotFont
	}
	dir, err := read(r, at+12, int64(binary.BigEndian.Uint16(head[4:]))*16, size)
	if err != nil {
		return Face{}, err
	}
	f := Face{Weight: 400}
	var names nameTable
	for ; len(dir) >= 16; dir = dir[16:] {
		from, length := int64(binary.BigEndian.Uint32(dir[8:])), int64(binary.BigEndian.Uint32(dir[12:]))
		switch binary.BigEndian.Uint32(dir) {
		case tagName:
			table, err := read(r, from, min(length, maxNameTable), size)
			if err != nil {
				return Face{}, err
			}
			names = readNames(table)
		case tagOS2:
			table, err := read(r, from, min(length, 96), size)
			if err != nil || len(table) < 64 {
				continue
			}
			if w := int(binary.BigEndian.Uint16(table[4:])); w >= 100 {
				f.Weight = w
			} else if w > 0 { // 有的老字体写成 1–9
				f.Weight = w * 100
			}
			f.Italic = table[63]&1 != 0
			if binary.BigEndian.Uint16(table) >= 1 && len(table) >= 82 {
				f.Chinese = binary.BigEndian.Uint32(table[78:])&(1<<18) != 0 // 代码页 936
			}
		}
	}
	f.Names = names.match(kind == tagCFF)
	if len(f.Names) == 0 {
		return Face{}, errNotFont
	}
	f.Chinese = f.Chinese || names.chinese
	return f, nil
}

type nameTable struct {
	families, full []string
	postScript     string
	other          string // 没有 Windows 平台的家族名时用
	chinese        bool   // 有简体中文的名字
}

func readNames(b []byte) (t nameTable) {
	if len(b) < 6 {
		return
	}
	strs := int(binary.BigEndian.Uint16(b[4:]))
	var macPS string
	for i := range int(binary.BigEndian.Uint16(b[2:])) {
		if len(b) < 6+(i+1)*12 {
			break
		}
		rec := b[6+i*12:]
		platform, lang, id := binary.BigEndian.Uint16(rec), binary.BigEndian.Uint16(rec[4:]), binary.BigEndian.Uint16(rec[6:])
		from := strs + int(binary.BigEndian.Uint16(rec[10:]))
		to := from + int(binary.BigEndian.Uint16(rec[8:]))
		if to > len(b) {
			continue
		}
		raw := b[from:to]
		if platform == platformMac {
			switch id {
			case namePostScript:
				macPS = string(raw)
			case nameFamily, nameTypoFamily:
				if t.other == "" {
					t.other = string(raw)
				}
			}
			continue
		}
		s := decodeUTF16(raw, binary.BigEndian)
		if platform != platformWindows {
			if (id == nameFamily || id == nameTypoFamily) && t.other == "" {
				t.other = s
			}
			continue
		}
		switch id {
		case nameFamily:
			t.families = append(t.families, s)
			t.chinese = t.chinese || lang == langChinese
		case nameFull:
			t.full = append(t.full, s)
		case namePostScript:
			if t.postScript == "" {
				t.postScript = s
			}
		}
	}
	if t.postScript == "" {
		t.postScript = macPS
	}
	return
}

// match 列出能对上这个字体的名字。家族名都算；全名只对 TrueType 有效，PostScript 名只对 CFF 有效（libass 照 Windows 的规矩办）。
func (t nameTable) match(cff bool) []string {
	all := t.families
	if len(all) == 0 {
		all = []string{t.other}
	}
	if cff {
		all = append(all, t.postScript)
	} else {
		all = append(all, t.full...)
	}
	var out []string
	for _, s := range all {
		if s = strings.TrimRight(s, "\x00"); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func decodeUTF16(b []byte, order binary.ByteOrder) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = order.Uint16(b[i*2:])
	}
	return string(utf16.Decode(u))
}
