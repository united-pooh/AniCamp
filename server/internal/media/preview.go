package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/united-pooh/anicamp/server/internal/trace"
)

// ---- E2 进度条预览图 ----
//
// 片子按固定间隔分段，每段一张小图，鼠标指到哪段才截哪段，截过的缓存在磁盘。
// 整片一次截完要把几 GB 读一遍，会和正在播放的抢硬盘。

const previewRuns = 3 // 同时最多几个 ffmpeg 在截预览图

// ErrNoPreview 表示这个位置截不出预览图。
var ErrNoPreview = errors.New("这个位置没有预览图")

// previewStep 是每段多少秒：一集动画 10 秒一张，短片密一些。没有画面时为 0。
func previewStep(info *ProbeInfo) float64 {
	if info.VideoCodec == "" || info.Duration <= 0 {
		return 0
	}
	return math.Round(min(max(info.Duration/150, 2), 10))
}

// Preview 返回第 n 段的预览图。
func (m *Service) Preview(ctx context.Context, src string, n int) (string, error) {
	if m.ffmpeg() == "" {
		return "", ErrNoFFmpeg
	}
	info, err := m.Probe(ctx, src)
	if err != nil {
		return "", err
	}
	step := previewStep(info)
	if step == 0 || n < 0 || float64(n)*step >= info.Duration {
		return "", ErrNoPreview
	}
	st, err := os.Stat(src)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(m.cacheDir, "previews", shortHash(fmt.Sprintf("%s|%d|%d|%g", src, st.Size(), st.ModTime().UnixNano(), step)))
	p := filepath.Join(dir, strconv.Itoa(n)+".jpg")

	// 鼠标移开时请求会中断，但这张已经在截了，截完存下来
	run := m.previews.DoChan(p, func() (any, error) {
		if fileExists(p) {
			return nil, nil
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		select {
		case m.previewSlots <- struct{}{}:
			defer func() { <-m.previewSlots }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		raw, err := m.grabPreview(ctx, src, float64(n)*step, step, info)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		return nil, writeAtomic(p, raw)
	})
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case r := <-run:
		return p, r.Err
	}
}

// grabPreview 截 [at, at+step) 秒里的一帧：定位到这一段结尾前最近的关键帧，从那里解出第一张落在这一段里的画面。
// 关键帧就在这一段里时只要解几帧；不在的话会一路解到 at。
// 别用 -skip_frame nokey 省事：HEVC 会把后一个关键帧排到前一个的前面，截到别处去。
func (m *Service) grabPreview(ctx context.Context, src string, at, step float64, info *ProbeInfo) ([]byte, error) {
	ctx, span := trace.Start(ctx, "ffmpeg 截预览图")
	defer span.Finish()
	end := info.Duration
	if info.VideoDuration > 0 {
		end = min(end, info.VideoDuration)
	}
	to := min(at+step, end)
	from := max(min(at, end-1), 0) // 最后一段可能不到一帧长，往前让一点
	// 过滤器里的时刻以定位点 to 为 0。关键帧前面还可能有几帧要参考更早的画面，解出来是花的，等关键帧出来再选
	pick := fmt.Sprintf("select='st(0,max(ld(0),key));ld(0)*gte(t,%.3f)',setpts=0,scale=320:trunc(320/dar/2)*2", from-to)
	cmd := exec.CommandContext(ctx, m.ffmpeg(), "-v", "error", "-nostdin", "-threads", "1",
		"-noaccurate_seek", "-ss", strconv.FormatFloat(to, 'f', 3, 64), "-i", src,
		"-map", "0:v:0", "-frames:v", "1", "-vf", pick, "-q:v", "5", "-f", "mjpeg", "pipe:1")
	var out, problem bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problem
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%w：%w %s", ErrNoPreview, err, strings.TrimSpace(problem.String()))
	}
	if out.Len() == 0 {
		return nil, ErrNoPreview
	}
	return out.Bytes(), nil
}
