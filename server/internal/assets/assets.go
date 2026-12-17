// Package assets 存放随二进制内嵌的演示素材。
//
// sample.mp4 是公开的测试视频（mediaelement 测试集 echo-hereweare.mp4，约 44.6 秒），
// 只用于让「假下载器」能真实落盘、让播放器有东西可放；正式使用时由真实下载器写入真实文件。
package assets

import (
	"bytes"
	_ "embed"
	"encoding/binary"
)

//go:embed sample.mp4
var SampleMP4 []byte

// Duration 解析内嵌示例视频的时长（秒）。只读 mvhd，不依赖 ffprobe。
func Duration() float64 {
	d := SampleMP4
	i := bytes.Index(d, []byte("mvhd"))
	if i < 0 || i+40 > len(d) {
		return 0
	}
	var timescale, duration uint64
	if d[i+4] == 0 { // version 0：32 位字段
		timescale = uint64(binary.BigEndian.Uint32(d[i+16 : i+20]))
		duration = uint64(binary.BigEndian.Uint32(d[i+20 : i+24]))
	} else {
		timescale = binary.BigEndian.Uint64(d[i+24 : i+32])
		duration = binary.BigEndian.Uint64(d[i+32 : i+40])
	}
	if timescale == 0 {
		return 0
	}
	return float64(duration) / float64(timescale)
}
