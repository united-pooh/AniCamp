package source

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strconv"
)

// TorrentInfo 是从 .torrent 文件里预解析出的清单（D3：判断合集 / 正片 / 单集）。
type TorrentInfo struct {
	Name     string
	Infohash string
	Files    []string // 相对任务保存目录的路径（多文件种子带顶层目录）
	Size     int64
}

// ParseTorrent 解析 .torrent（bencode）。
func ParseTorrent(raw []byte) (*TorrentInfo, error) {
	d := &bdecoder{buf: raw}
	root, err := d.value()
	if err != nil {
		return nil, err
	}
	top, ok := root.(map[string]any)
	if !ok {
		return nil, errors.New("种子格式错误：顶层不是字典")
	}
	info, ok := top["info"].(map[string]any)
	if !ok {
		return nil, errors.New("种子格式错误：缺少 info")
	}
	ti := &TorrentInfo{}
	if span, ok := d.spans["info"]; ok {
		sum := sha1.Sum(raw[span[0]:span[1]])
		ti.Infohash = hex.EncodeToString(sum[:])
	}
	ti.Name, _ = info["name"].(string)
	if files, ok := info["files"].([]any); ok {
		for _, f := range files {
			fm, _ := f.(map[string]any)
			parts, _ := fm["path"].([]any)
			segs := []string{ti.Name}
			for _, p := range parts {
				if s, ok := p.(string); ok {
					segs = append(segs, s)
				}
			}
			ti.Files = append(ti.Files, path.Join(segs...))
			if n, ok := fm["length"].(int64); ok {
				ti.Size += n
			}
		}
	} else {
		ti.Files = []string{ti.Name}
		if n, ok := info["length"].(int64); ok {
			ti.Size = n
		}
	}
	return ti, nil
}

type bdecoder struct {
	buf   []byte
	pos   int
	depth int
	spans map[string][2]int // 顶层字典里各键值的原始字节区间（算 infohash 用）
}

func (d *bdecoder) value() (any, error) {
	if d.pos >= len(d.buf) {
		return nil, errors.New("种子数据意外结束")
	}
	switch c := d.buf[d.pos]; {
	case c == 'i':
		end := bytes.IndexByte(d.buf[d.pos:], 'e')
		if end < 0 {
			return nil, errors.New("整数没有结束符")
		}
		n, err := strconv.ParseInt(string(d.buf[d.pos+1:d.pos+end]), 10, 64)
		d.pos += end + 1
		return n, err
	case c == 'l':
		d.pos++
		d.depth++
		var out []any
		for d.pos < len(d.buf) && d.buf[d.pos] != 'e' {
			v, err := d.value()
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		d.pos++
		d.depth--
		return out, nil
	case c == 'd':
		d.pos++
		d.depth++
		out := map[string]any{}
		for d.pos < len(d.buf) && d.buf[d.pos] != 'e' {
			k, err := d.value()
			if err != nil {
				return nil, err
			}
			key, ok := k.(string)
			if !ok {
				return nil, errors.New("字典键不是字符串")
			}
			start := d.pos
			v, err := d.value()
			if err != nil {
				return nil, err
			}
			if d.depth == 1 {
				if d.spans == nil {
					d.spans = map[string][2]int{}
				}
				d.spans[key] = [2]int{start, d.pos}
			}
			out[key] = v
		}
		d.pos++
		d.depth--
		return out, nil
	case c >= '0' && c <= '9':
		colon := bytes.IndexByte(d.buf[d.pos:], ':')
		if colon < 0 {
			return nil, errors.New("字符串长度没有冒号")
		}
		n, err := strconv.Atoi(string(d.buf[d.pos : d.pos+colon]))
		if err != nil || n < 0 {
			return nil, fmt.Errorf("字符串长度无效")
		}
		start := d.pos + colon + 1
		if start+n > len(d.buf) {
			return nil, errors.New("字符串越界")
		}
		d.pos = start + n
		return string(d.buf[start : start+n]), nil
	default:
		return nil, fmt.Errorf("未知的 bencode 类型 %q", c)
	}
}
