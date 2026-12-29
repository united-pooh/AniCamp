package media

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/united-pooh/anicamp/server/internal/fonts"
)

// ---- E5 字幕：MKV 里附带的字体 ----
//
// 字体原样夹在 MKV 里，记下从哪到哪就能直接读，不用先导出一份占硬盘。

const (
	mkvAttachments  = 0x1941A469
	mkvAttachedFile = 0x61A7
	mkvFileName     = 0x466E
	mkvFileMime     = 0x4660
	mkvFileData     = 0x465C
)

var ErrNoFont = errors.New("没有这个字体")

type attachment struct{ at, size int64 }

// AttachedFonts 列出视频里附带的字体，编号就是 OpenAttachedFont 要的那个。不是 MKV 或没带字体时为空。
func (m *Service) AttachedFonts(src string) []fonts.Font {
	f, err := os.Open(src)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil
	}
	var out []fonts.Font
	for i, a := range mkvFontFiles(f) {
		if faces, err := fonts.Parse(io.NewSectionReader(f, a.at, a.size), a.size); err == nil {
			out = append(out, fonts.Font{ID: strconv.Itoa(i), Size: a.size, ModTime: info.ModTime().UnixNano(), Faces: faces})
		}
	}
	return out
}

// AttachedFont 是一个打开着的附带字体，用完要关。
type AttachedFont struct {
	*io.SectionReader
	io.Closer
	ModTime time.Time
}

// OpenAttachedFont 打开视频里第 n 个附带的字体。
func (m *Service) OpenAttachedFont(src string, n int) (*AttachedFont, error) {
	f, err := os.Open(src)
	if err != nil {
		return nil, err
	}
	list := mkvFontFiles(f)
	info, err := f.Stat()
	if n < 0 || n >= len(list) || err != nil {
		f.Close()
		return nil, ErrNoFont
	}
	return &AttachedFont{io.NewSectionReader(f, list[n].at, list[n].size), f, info.ModTime()}, nil
}

// mkvFontFiles 找出附件里的字体文件在哪。附件可能在开头，也可能在片尾，由文件头里的目录指过去。
func mkvFontFiles(f *os.File) (out []attachment) {
	id, size, at, err := mkvHeader(f, 0)
	if err != nil || id != mkvEBML {
		return nil
	}
	if id, _, at, err = mkvHeader(f, at+size); err != nil || id != mkvSegment {
		return nil
	}
	segment, found := at, int64(0)
	for pos := segment; found == 0; {
		id, size, body, err := mkvHeader(f, pos)
		if err != nil || id == mkvCluster {
			break
		}
		switch id {
		case mkvAttachments:
			found = pos
		case mkvSeekHead:
			data, err := mkvRead(f, body, size)
			if err != nil {
				return nil
			}
			mkvChildren(data, func(id uint32, b []byte) {
				if v := mkvFields(b); id == mkvSeek && v[mkvSeekID] == mkvAttachments {
					found = segment + int64(v[mkvSeekPos])
				}
			})
		}
		pos = body + size
	}
	if found == 0 {
		return nil
	}
	id, size, body, err := mkvHeader(f, found)
	if err != nil || id != mkvAttachments {
		return nil
	}
	mkvEach(f, body, body+size, func(id uint32, at, size int64) {
		if id != mkvAttachedFile {
			return
		}
		var file attachment
		var name, mime string
		mkvEach(f, at, at+size, func(id uint32, at, size int64) {
			switch id {
			case mkvFileData:
				file = attachment{at, size}
			case mkvFileName, mkvFileMime:
				if raw, err := mkvRead(f, at, min(size, 4096)); err == nil && id == mkvFileName {
					name = strings.ToLower(string(raw))
				} else if err == nil {
					mime = strings.ToLower(string(raw))
				}
			}
		})
		switch ext := filepath.Ext(name); {
		case file.size == 0:
		case ext == ".ttf", ext == ".otf", ext == ".ttc", ext == ".otc",
			strings.Contains(mime, "font"), strings.Contains(mime, "truetype"), strings.Contains(mime, "opentype"):
			out = append(out, file)
		}
	})
	return out
}

// mkvEach 逐个报告 [from, to) 里的元素在文件里的位置，不读内容。
func mkvEach(r io.ReaderAt, from, to int64, fn func(id uint32, at, size int64)) {
	for from < to {
		id, size, body, err := mkvHeader(r, from)
		if err != nil || size < 0 || body+size > to {
			return
		}
		fn(id, body, size)
		from = body + size
	}
}
