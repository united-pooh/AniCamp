package media

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// videoTimescale 是输出 MP4 里视频轨的时间刻度（ffmpeg 参数里写死，这里按它换算秒）。
const videoTimescale = 90000

// maxBoxSize 防止坏数据让服务端申请巨大的内存。
const maxBoxSize = 1 << 30

// fragment 是一个 moof+mdat：从视频关键帧开始的一小段。
type fragment struct {
	at   float64 // 第一帧视频的显示时刻（秒，含 tsBase）
	dur  float64 // 视频总时长（秒）；片段里没写就是 0
	data []byte
}

// fragmentReader 把 ffmpeg 标准输出的 fragmented MP4 拆成「初始化段 + 一个个片段」。
type fragmentReader struct {
	r    *bufio.Reader
	init []byte
}

func newFragmentReader(r io.Reader) *fragmentReader {
	return &fragmentReader{r: bufio.NewReaderSize(r, 1<<16)}
}

// next 返回下一个片段；第一次返回前 init 已就绪。流结束时返回 io.EOF。
func (f *fragmentReader) next() (*fragment, error) {
	var cur *fragment
	for {
		kind, box, err := readBox(f.r)
		if err != nil {
			return nil, err
		}
		switch kind {
		case "ftyp", "moov":
			f.init = append(f.init, box...)
		case "moof":
			at, dur, err := moofTime(box[8:])
			if err != nil {
				return nil, err
			}
			cur = &fragment{at: at, dur: dur, data: box}
		case "mdat":
			if cur == nil {
				return nil, errors.New("MP4 片段缺少 moof")
			}
			cur.data = append(cur.data, box...)
			return cur, nil
		}
		// styp / sidx / mfra 等不影响播放，丢掉
	}
}

func readBox(r io.Reader) (string, []byte, error) {
	var head [8]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return "", nil, err // 正好在盒子边界结束时是 io.EOF
	}
	size := uint64(binary.BigEndian.Uint32(head[:4]))
	kind := string(head[4:8])
	header := head[:]
	if size == 1 {
		var ext [8]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return "", nil, io.ErrUnexpectedEOF
		}
		size = binary.BigEndian.Uint64(ext[:])
		header = append(append([]byte{}, head[:]...), ext[:]...)
	}
	if size < uint64(len(header)) || size > maxBoxSize {
		return "", nil, fmt.Errorf("MP4 盒子 %q 大小异常：%d", kind, size)
	}
	box := make([]byte, size)
	copy(box, header)
	if _, err := io.ReadFull(r, box[len(header):]); err != nil {
		return "", nil, io.ErrUnexpectedEOF
	}
	return kind, box, nil
}

// children 遍历一层子盒子。
func children(data []byte, fn func(kind string, body []byte)) {
	for len(data) >= 8 {
		size := int(binary.BigEndian.Uint32(data[:4]))
		if size < 8 || size > len(data) {
			return
		}
		fn(string(data[4:8]), data[8:size])
		data = data[size:]
	}
}

// moofTime 取视频轨（输出里固定是 1 号轨）第一帧的显示时刻和总时长。
func moofTime(moof []byte) (at, dur float64, err error) {
	found := false
	var ticks, length int64
	children(moof, func(kind string, traf []byte) {
		if kind != "traf" || found {
			return
		}
		var track uint32
		var decode, offset, sum int64
		var each uint32 // 没有逐帧写时长时，每一帧都是这么长
		children(traf, func(kind string, b []byte) {
			switch kind {
			case "tfhd":
				if len(b) >= 8 {
					track = binary.BigEndian.Uint32(b[4:8])
					each = defaultDuration(b)
				}
			case "tfdt":
				if len(b) >= 12 && b[0] == 1 {
					decode = int64(binary.BigEndian.Uint64(b[4:12]))
				} else if len(b) >= 8 {
					decode = int64(binary.BigEndian.Uint32(b[4:8]))
				}
			case "trun":
				if sum == 0 {
					offset = firstCompositionOffset(b)
				}
				sum += samplesDuration(b, each)
			}
		})
		if track == 1 {
			ticks, length, found = decode+offset, sum, true
		}
	})
	if !found {
		return 0, 0, errors.New("MP4 片段里没有视频")
	}
	return float64(ticks) / videoTimescale, float64(length) / videoTimescale, nil
}

func defaultDuration(tfhd []byte) uint32 {
	flags := binary.BigEndian.Uint32(tfhd[:4]) & 0xffffff
	pos := 8
	if flags&0x1 != 0 {
		pos += 8
	}
	if flags&0x2 != 0 {
		pos += 4
	}
	if flags&0x8 == 0 || len(tfhd) < pos+4 {
		return 0
	}
	return binary.BigEndian.Uint32(tfhd[pos : pos+4])
}

func samplesDuration(trun []byte, each uint32) (sum int64) {
	if len(trun) < 8 {
		return 0
	}
	flags := binary.BigEndian.Uint32(trun[:4]) & 0xffffff
	count := int64(binary.BigEndian.Uint32(trun[4:8]))
	if flags&0x100 == 0 {
		return count * int64(each)
	}
	pos, size := 8, 0
	for _, f := range []uint32{0x1, 0x4} {
		if flags&f != 0 {
			pos += 4
		}
	}
	for _, f := range []uint32{0x100, 0x200, 0x400, 0x800} {
		if flags&f != 0 {
			size += 4
		}
	}
	for ; count > 0 && len(trun) >= pos+4; count-- {
		sum += int64(binary.BigEndian.Uint32(trun[pos : pos+4]))
		pos += size
	}
	return sum
}

func firstCompositionOffset(b []byte) int64 {
	if len(b) < 8 {
		return 0
	}
	flags := binary.BigEndian.Uint32(b[:4]) & 0xffffff
	if flags&0x800 == 0 || binary.BigEndian.Uint32(b[4:8]) == 0 {
		return 0
	}
	pos := 8
	for _, f := range []uint32{0x1, 0x4, 0x100, 0x200, 0x400} { // 数据偏移、首帧标志、首帧的时长 / 大小 / 标志
		if flags&f != 0 {
			pos += 4
		}
	}
	if len(b) < pos+4 {
		return 0
	}
	return int64(int32(binary.BigEndian.Uint32(b[pos : pos+4])))
}
