package media

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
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

// ---- E5 字幕：内封 PGS 图形字幕（蓝光字幕）----
//
// PGS 是一张张图，转不成文字。这里原样取出来，由网页解码后叠在画面上，视频不用重新编码。
// 字幕夹在整个文件里，一次取完得把几 GB 读一遍，所以跟着播放位置一段一段取，取过的缓存在磁盘。

const (
	pgsCodec = "hdmv_pgs_subtitle"
	pgsPart  = 300.0 // 每段多少秒
	pgsLead  = 30.0  // 往前多取一点：段开头还显示着的那条，是在前面出现的
	pgsTail  = 2.0   // 视频读过段尾这么久才停：字幕和画面在文件里的先后会差一点
)

var ErrNotPGS = errors.New("没有这条 PGS 图形字幕")

// PGSPart 是一段字幕：File 是 .sup 原始数据，时刻以片头为 0；能用在 [Start, End) 秒。
type PGSPart struct {
	File       string
	Start, End float64
}

// PGS 取第 index 条内封字幕里 at 秒所在的那一段。
func (m *Service) PGS(ctx context.Context, src string, index int, at float64) (*PGSPart, error) {
	if m.ffmpeg() == "" {
		return nil, ErrNoFFmpeg
	}
	info, err := m.Probe(ctx, src)
	if err != nil {
		return nil, err
	}
	if index < 0 || index >= len(info.Subtitles) || info.Subtitles[index].Codec != pgsCodec {
		return nil, ErrNotPGS
	}
	st, err := os.Stat(src)
	if err != nil {
		return nil, err
	}
	n := math.Floor(math.Max(at, 0) / pgsPart)
	part := &PGSPart{Start: n * pgsPart, End: (n + 1) * pgsPart}
	dir := filepath.Join(m.cacheDir, "subs", "pgs-"+shortHash(fmt.Sprintf("%s|%d|%d|%d", src, st.Size(), st.ModTime().UnixNano(), index)))
	part.File = filepath.Join(dir, strconv.Itoa(int(n))+".sup")

	// 换到别处看时请求会中断，但这一段已经在读了，读完存下来，回来就不用再读
	run := m.pgsRuns.DoChan(part.File, func() (any, error) {
		if _, err := os.Stat(part.File); err == nil { // 这一段没有字幕时文件是空的，也算取过
			return nil, nil
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		raw, err := m.extractPGS(ctx, src, index, info.VideoCodec != "", part.Start-pgsLead, part.End+pgsTail)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		return nil, writeAtomic(part.File, raw)
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-run:
		if r.Err != nil {
			return nil, r.Err
		}
		return part, nil
	}
}

// extractPGS 取出 [from, to) 秒的字幕。只选字幕的话，ffmpeg 要等到下一条字幕才知道该停，
// 字幕稀疏时会一直读到片尾；所以让它同时报告视频读到了哪里，过了 to 就叫它收尾。
func (m *Service) extractPGS(ctx context.Context, src string, index int, hasVideo bool, from, to float64) ([]byte, error) {
	ctx, span := trace.Start(ctx, "ffmpeg 取 PGS 字幕")
	defer span.Finish()
	args := []string{"-v", "error", "-stats_period", "0.1", "-copyts", "-start_at_zero"}
	if from > 0 {
		args = append(args, "-ss", strconv.FormatFloat(from, 'f', 3, 64))
	}
	args = append(args, "-i", src, "-map", fmt.Sprintf("0:s:%d", index), "-c", "copy", "-f", "sup", "pipe:1")
	if hasVideo {
		args = append(args, "-map", "0:v:0", "-c", "copy", "-f", "framecrc", "-flush_packets", "1", "pipe:2")
	}
	cmd := exec.CommandContext(ctx, m.ffmpeg(), args...)
	var sup bytes.Buffer
	cmd.Stdout = &sup
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	var problems []string
	tick, stopped := 0.0, false
	for lines := bufio.NewScanner(stderr); lines.Scan(); {
		line := lines.Text()
		if tb, ok := strings.CutPrefix(line, "#tb 0: "); ok {
			num, den, _ := strings.Cut(tb, "/")
			a, _ := strconv.ParseFloat(num, 64)
			b, _ := strconv.ParseFloat(den, 64)
			if b > 0 {
				tick = a / b
			}
		} else if rest, ok := strings.CutPrefix(line, "0, "); ok { // 每个视频包一行：流号, dts, pts, …
			dts, _, _ := strings.Cut(rest, ",")
			if v, err := strconv.ParseFloat(strings.TrimSpace(dts), 64); err == nil && !stopped && v*tick >= to {
				stopped = true
				_, _ = stdin.Write([]byte("q")) // 正常收尾，已经读到的字幕都会写完
			}
		} else if !strings.HasPrefix(line, "#") && len(problems) < 5 {
			problems = append(problems, line)
		}
	}
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("读取图形字幕超时")
		}
		return nil, fmt.Errorf("读取图形字幕失败：%w %s", err, strings.Join(problems, " "))
	}
	return cutPGS(sup.Bytes(), to), nil
}

// cutPGS 去掉 to 秒之后的字幕：ffmpeg 收尾前会多读一点，多出来的归后面那几段。
// 每个数据段的格式是 PG、显示时刻（4 字节，1/90000 秒）、解码时刻、类型、长度、内容。
func cutPGS(sup []byte, to float64) []byte {
	const head = 13
	for i := 0; i+head <= len(sup); i += head + int(binary.BigEndian.Uint16(sup[i+11:])) {
		if float64(binary.BigEndian.Uint32(sup[i+2:]))/90000 > to {
			return sup[:i]
		}
	}
	return sup
}
