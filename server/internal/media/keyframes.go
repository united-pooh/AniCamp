package media

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/united-pooh/anicamp/server/internal/trace"
)

// keyframes 返回视频关键帧的时刻（秒，升序）。只换封装、不重新编码时，分片只能在这些位置切。
// MKV 直接读自带的索引；没有索引或别的封装由 ffprobe 扫一遍文件，结果缓存到磁盘，同一个文件只扫一次。
func (m *Service) keyframes(ctx context.Context, src string, info *ProbeInfo) ([]float64, error) {
	st, err := os.Stat(src)
	if err != nil {
		return nil, err
	}
	key := fmt.Sprintf("%s|%d|%d", src, st.Size(), st.ModTime().UnixNano())
	m.keyMu.Lock()
	defer m.keyMu.Unlock()
	if m.keyCache[key] != nil {
		return m.keyCache[key], nil
	}
	file := filepath.Join(m.cacheDir, "keyframes", shortHash(key)+".json")
	var keys []float64
	if raw, err := os.ReadFile(file); err == nil && json.Unmarshal(raw, &keys) == nil && len(keys) > 0 {
		m.keyCache[key] = keys
		return keys, nil
	}
	_, span := trace.Start(ctx, "读 MKV 关键帧索引")
	keys, err = mkvKeyframes(src)
	span.Finish()
	if err != nil || keyframeBounds(keys, info.Duration) == nil { // 索引太稀不能用来切
		if keys, err = m.scanKeyframes(ctx, src); err != nil {
			return nil, err
		}
	}
	// ffmpeg 定位和输出都以文件的起始时间为 0，这里跟着减掉
	if info.StartTime != 0 {
		for i := range keys {
			keys[i] = math.Max(keys[i]-info.StartTime, 0)
		}
	}
	m.keyCache[key] = keys
	if raw, err := json.Marshal(keys); err == nil && os.MkdirAll(filepath.Dir(file), 0o755) == nil {
		_ = writeAtomic(file, raw)
	}
	return keys, nil
}

func (m *Service) scanKeyframes(ctx context.Context, src string) ([]float64, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	ctx, span := trace.Start(ctx, "ffprobe 扫关键帧")
	defer span.Finish()
	out, err := exec.CommandContext(ctx, m.ffprobe(), "-v", "error", "-select_streams", "v:0",
		"-show_entries", "packet=pts_time,flags", "-of", "csv=p=0", src).Output()
	if err != nil {
		return nil, fmt.Errorf("读取关键帧失败：%w", err)
	}
	keys := []float64{}
	for _, line := range strings.Split(string(out), "\n") {
		pts, flags, ok := strings.Cut(strings.TrimSpace(line), ",")
		if !ok || !strings.HasPrefix(flags, "K") {
			continue
		}
		if t, err := strconv.ParseFloat(pts, 64); err == nil {
			keys = append(keys, t)
		}
	}
	sort.Float64s(keys)
	return keys, nil
}
