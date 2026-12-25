package media

import (
	"encoding/binary"
	"errors"
	"io"
	"math/bits"
	"os"
	"sort"
)

// Matroska 元素编号（只列出找关键帧索引要用的）
const (
	mkvEBML        = 0x1A45DFA3
	mkvSegment     = 0x18538067
	mkvSeekHead    = 0x114D9B74
	mkvSeek        = 0x4DBB
	mkvSeekID      = 0x53AB
	mkvSeekPos     = 0x53AC
	mkvInfo        = 0x1549A966
	mkvTimeScale   = 0x2AD7B1
	mkvTracks      = 0x1654AE6B
	mkvTrackEntry  = 0xAE
	mkvTrackNumber = 0xD7
	mkvTrackType   = 0x83
	mkvCluster     = 0x1F43B675
	mkvCues        = 0x1C53BB6B
	mkvCuePoint    = 0xBB
	mkvCueTime     = 0xB3
	mkvCuePos      = 0xB7
	mkvCueTrack    = 0xF7
)

const maxMkvElement = 32 << 20

var errNoCues = errors.New("没有关键帧索引")

// mkvKeyframes 从 MKV / WebM 自带的索引里读第一条视频轨的关键帧时刻（秒，升序）。
// 只读文件头和索引，几毫秒；用 ffprobe 数一遍要把整个文件读完，放在机械盘或网络盘上要十几秒。
func mkvKeyframes(path string) ([]float64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	id, size, at, err := mkvHeader(f, 0)
	if err != nil || id != mkvEBML {
		return nil, errNoCues
	}
	if id, _, at, err = mkvHeader(f, at+size); err != nil || id != mkvSegment {
		return nil, errNoCues
	}
	segment := at

	scale, video, cues := uint64(1_000_000), uint64(0), int64(0)
	for pos := segment; ; {
		id, size, body, err := mkvHeader(f, pos)
		if err != nil || id == mkvCluster {
			break
		}
		switch id {
		case mkvSeekHead, mkvInfo, mkvTracks:
			data, err := mkvRead(f, body, size)
			if err != nil {
				return nil, err
			}
			mkvChildren(data, func(id uint32, b []byte) {
				switch id {
				case mkvTimeScale:
					scale = mkvUint(b)
				case mkvSeek:
					if v := mkvFields(b); v[mkvSeekID] == mkvCues {
						cues = segment + int64(v[mkvSeekPos])
					}
				case mkvTrackEntry:
					if v := mkvFields(b); v[mkvTrackType] == 1 && video == 0 {
						video = v[mkvTrackNumber]
					}
				}
			})
		case mkvCues:
			cues = pos
		}
		pos = body + size
	}
	if cues == 0 || video == 0 {
		return nil, errNoCues
	}
	id, size, body, err := mkvHeader(f, cues)
	if err != nil || id != mkvCues {
		return nil, errNoCues
	}
	data, err := mkvRead(f, body, size)
	if err != nil {
		return nil, err
	}
	var keys []float64
	mkvChildren(data, func(id uint32, point []byte) {
		if id != mkvCuePoint {
			return
		}
		var t uint64
		ours := false
		mkvChildren(point, func(id uint32, b []byte) {
			switch id {
			case mkvCueTime:
				t = mkvUint(b)
			case mkvCuePos:
				ours = ours || mkvFields(b)[mkvCueTrack] == video
			}
		})
		if ours {
			keys = append(keys, float64(t)*float64(scale)/1e9)
		}
	})
	if len(keys) == 0 {
		return nil, errNoCues
	}
	sort.Float64s(keys)
	return keys, nil
}

// mkvHeader 读 pos 处的元素头，返回编号、内容长度和内容开始的位置。
func mkvHeader(r io.ReaderAt, pos int64) (id uint32, size, body int64, err error) {
	var buf [12]byte
	n, err := r.ReadAt(buf[:], pos)
	if n < 2 {
		return 0, 0, 0, err
	}
	id, size, head, ok := mkvParse(buf[:n])
	if !ok {
		return 0, 0, 0, errNoCues
	}
	return id, size, pos + int64(head), nil
}

func mkvParse(b []byte) (id uint32, size int64, head int, ok bool) {
	if len(b) == 0 || b[0] == 0 {
		return
	}
	n := bits.LeadingZeros8(b[0]) + 1
	if n > 4 || len(b) <= n || b[n] == 0 {
		return
	}
	for _, c := range b[:n] {
		id = id<<8 | uint32(c)
	}
	m := bits.LeadingZeros8(b[n]) + 1
	if len(b) < n+m {
		return
	}
	v := uint64(b[n]) & (1<<(8-m) - 1)
	for _, c := range b[n+1 : n+m] {
		v = v<<8 | uint64(c)
	}
	return id, int64(v), n + m, true
}

func mkvRead(r io.ReaderAt, pos, size int64) ([]byte, error) {
	if size < 0 || size > maxMkvElement {
		return nil, errNoCues
	}
	data := make([]byte, size)
	if _, err := r.ReadAt(data, pos); err != nil {
		return nil, err
	}
	return data, nil
}

func mkvChildren(data []byte, fn func(id uint32, body []byte)) {
	for len(data) > 0 {
		id, size, head, ok := mkvParse(data)
		if !ok || size > int64(len(data)-head) {
			return
		}
		fn(id, data[head:head+int(size)])
		data = data[head+int(size):]
	}
}

// mkvFields 把一层子元素都当整数读出来。
func mkvFields(data []byte) map[uint32]uint64 {
	out := map[uint32]uint64{}
	mkvChildren(data, func(id uint32, b []byte) { out[id] = mkvUint(b) })
	return out
}

func mkvUint(b []byte) uint64 {
	if len(b) > 8 {
		return 0
	}
	var buf [8]byte
	copy(buf[8-len(b):], b)
	return binary.BigEndian.Uint64(buf[:])
}
