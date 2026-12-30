package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"

	"github.com/united-pooh/anicamp/server/internal/trace"
)

// ---- E5 字幕：ASS / SSA 特效字幕 ----
//
// 原文照发，由网页里的 libass 画：字体、颜色、位置、动画都在，视频不用重新编码。

const maxASS = 128 << 20 // 自带字体的字幕能有几十 MB

var ErrNotASS = errors.New("这条字幕不是 ASS / SSA")

// ReadASS 读一个外挂的 ASS / SSA 字幕，统一成 UTF-8。
func ReadASS(path string) (string, error) {
	text, err := readSubtitle(path)
	if err != nil {
		return "", err
	}
	if !strings.Contains(strings.ToLower(text), "[events]") {
		return "", ErrNotASS
	}
	return text, nil
}

func readSubtitle(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.Size() > maxASS {
		return "", errors.New("字幕文件太大")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return decodeText(raw, filepath.Base(path)), nil
}

// EmbeddedASS 原样取出第 index 条内封 ASS 字幕。字幕夹在整个文件里，要读一遍全片，所以取过的存在缓存里。
func (m *Service) EmbeddedASS(ctx context.Context, src string, index int) (string, error) {
	if m.ffmpeg() == "" {
		return "", ErrNoFFmpeg
	}
	info, err := m.Probe(ctx, src)
	if err != nil {
		return "", err
	}
	if index < 0 || index >= len(info.Subtitles) || (info.Subtitles[index].Codec != "ass" && info.Subtitles[index].Codec != "ssa") {
		return "", ErrNotASS
	}
	st, err := os.Stat(src)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(m.cacheDir, "subs")
	dst := filepath.Join(dir, shortHash(fmt.Sprintf("%s|%d|%d|%d", src, st.Size(), st.ModTime().UnixNano(), index))+".ass")
	// 换到别处看时请求会中断，但已经读了一半，读完存下来，回来就不用再读
	run := m.assRuns.DoChan(dst, func() (any, error) {
		if fileExists(dst) {
			return nil, nil
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
		defer cancel()
		ctx, span := trace.Start(ctx, "ffmpeg 取 ASS 字幕")
		defer span.Finish()
		var out, problems bytes.Buffer
		cmd := exec.CommandContext(ctx, m.ffmpeg(), "-v", "error", "-i", src, "-map", fmt.Sprintf("0:s:%d", index), "-c", "copy", "-f", "ass", "pipe:1")
		cmd.Stdout, cmd.Stderr = &out, &problems
		if err := cmd.Run(); err != nil {
			if ctx.Err() != nil {
				return nil, errors.New("读取字幕超时")
			}
			return nil, fmt.Errorf("读取字幕失败：%w %s", err, strings.TrimSpace(problems.String()))
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		return nil, writeAtomic(dst, out.Bytes())
	})
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case r := <-run:
		if r.Err != nil {
			return "", r.Err
		}
	}
	raw, err := os.ReadFile(dst)
	return strings.ToValidUTF8(string(raw), "\ufffd"), err
}

var traditionalName = regexp.MustCompile(`(?i)(^|[^a-z])(cht|tc|big5|zh-?hant|zh-?tw)([^a-z]|$)|繁`)

// decodeText 认出文字的编码并转成 UTF-8：老字幕常是 UTF-16、GBK 或 Big5。
func decodeText(raw []byte, name string) string {
	switch {
	case bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}):
		raw = raw[3:]
	case bytes.HasPrefix(raw, []byte{0xFF, 0xFE}):
		return fromUTF16(raw[2:], binary.LittleEndian)
	case bytes.HasPrefix(raw, []byte{0xFE, 0xFF}):
		return fromUTF16(raw[2:], binary.BigEndian)
	case len(raw) > 3 && raw[0] == '[' && raw[1] == 0:
		return fromUTF16(raw, binary.LittleEndian)
	case len(raw) > 3 && raw[0] == 0 && raw[1] == '[':
		return fromUTF16(raw, binary.BigEndian)
	}
	good, bad := 0, 0
	for rest := raw; len(rest) > 0; {
		r, n := utf8.DecodeRune(rest)
		if r == utf8.RuneError && n == 1 {
			bad++
		} else if n > 1 {
			good++
		}
		rest = rest[n:]
	}
	if good >= bad*10 { // 别的编码几乎处处不合 UTF-8；只有零星几处的，是文件里坏了几个字节
		return strings.ToValidUTF8(string(raw), "\ufffd")
	}
	decode := func(e encoding.Encoding) (string, int) {
		b, _ := e.NewDecoder().Bytes(raw)
		return string(b), bytes.Count(b, []byte("\ufffd"))
	}
	gbk, gbkBad := decode(simplifiedchinese.GB18030)
	big5, big5Bad := decode(traditionalchinese.Big5)
	// 同一串字节往往两种都解得开。GB2312 的常用字第二个字节都在 A1 以上，Big5 有将近一半在 7E 以下。
	low, pairs := 0, 0
	for i := 0; i+1 < len(raw); i++ {
		if raw[i] >= 0x81 {
			pairs++
			if raw[i+1] < 0x80 {
				low++
			}
			i++
		}
	}
	traditional := low*5 > pairs || (low*20 > pairs && traditionalName.MatchString(name))
	if big5Bad < gbkBad || (big5Bad == gbkBad && traditional) {
		return big5
	}
	return gbk
}

func fromUTF16(b []byte, order binary.ByteOrder) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = order.Uint16(b[i*2:])
	}
	return string(utf16.Decode(u))
}
