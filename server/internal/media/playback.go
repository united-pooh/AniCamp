package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/united-pooh/anicamp/server/internal/trace"
)

// Track 是一条音轨或字幕轨。
type Track struct {
	Index         int    `json:"index"` // 同类轨道里的序号（ffmpeg 0:a:N / 0:s:N）
	Codec         string `json:"codec"`
	Profile       string `json:"profile"`
	Language      string `json:"language"`
	Title         string `json:"title"`
	Default       bool   `json:"default"`
	Channels      int    `json:"channels"`      // 音频声道数
	ChannelLayout string `json:"channelLayout"` // 5.1、stereo…
	SampleRate    int    `json:"sampleRate"`    // Hz
	BitRate       int64  `json:"bitRate"`       // bps，0 = 容器没写
}

// VideoStream 是主视频流的细节（播放信息面板、剧集详情页用）。
type VideoStream struct {
	Codec          string  `json:"codec"`
	Profile        string  `json:"profile"`
	Level          string  `json:"level"`
	PixFmt         string  `json:"pixFmt"`
	BitDepth       int     `json:"bitDepth"`
	Width          int     `json:"width"`
	Height         int     `json:"height"`
	FPS            float64 `json:"fps"`
	BitRate        int64   `json:"bitRate"`        // bps
	BitRateGuessed bool    `json:"bitRateGuessed"` // 容器没写这条流的码率，按「整体 − 音频」估的
	ColorSpace     string  `json:"colorSpace"`
	ColorTransfer  string  `json:"colorTransfer"`
	ColorPrimaries string  `json:"colorPrimaries"`
	HDR            string  `json:"hdr"` // 空 = SDR；HDR10 / HLG / Dolby Vision
}

// ProbeInfo 是 ffprobe 的结果（E1 播放协商）。
type ProbeInfo struct {
	Container     string       `json:"container"`
	VideoCodec    string       `json:"videoCodec"`
	CodecString   string       `json:"codecString"` // RFC 6381 描述，浏览器据此判断能不能解；认不出时为空
	PixFmt        string       `json:"pixFmt"`
	Width         int          `json:"width"`
	Height        int          `json:"height"`
	Duration      float64      `json:"duration"`
	VideoDuration float64      `json:"-"` // 视频轨自己的时长；探测不到为 0
	StartTime     float64      `json:"-"`
	BitRate       int64        `json:"bitRate"`     // 整体码率 bps
	BitrateKbps   int          `json:"bitrateKbps"` // 同上，按 kbps 给画质档位比较用
	SizeBytes     int64        `json:"sizeBytes"`
	Video         *VideoStream `json:"video"`
	Audio         []Track      `json:"audio"`
	Subtitles     []Track      `json:"subtitles"`
	// DirectLikely 是服务端的粗判：容器与编码大概率能被浏览器直放。最终以浏览器 canPlayType / 实际播放为准。
	DirectLikely bool `json:"directLikely"`
}

var ErrNoFFmpeg = errors.New("本机没有 ffmpeg / ffprobe，无法转码或探测（Docker 镜像里自带）")

func atoi64(s string) int64 { n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64); return n }

func parseFrac(s string) float64 {
	n, d, ok := strings.Cut(s, "/")
	if !ok {
		f, _ := strconv.ParseFloat(s, 64)
		return f
	}
	num, _ := strconv.ParseFloat(n, 64)
	den, _ := strconv.ParseFloat(d, 64)
	if den == 0 {
		return 0
	}
	return num / den
}

// Probe 探测一个文件；同一个文件（大小与修改时间没变）只跑一次 ffprobe。
func (m *Service) Probe(ctx context.Context, path string) (*ProbeInfo, error) {
	if m.ffprobe() == "" {
		return nil, ErrNoFFmpeg
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	key := fmt.Sprintf("%s|%d|%d", path, st.Size(), st.ModTime().UnixNano())
	m.mu.Lock()
	cached := m.probes[key]
	m.mu.Unlock()
	if cached != nil {
		return cached, nil
	}
	info, err := m.runProbe(ctx, path)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	if len(m.probes) > 500 {
		clear(m.probes)
	}
	m.probes[key] = info
	m.mu.Unlock()
	return info, nil
}

func (m *Service) runProbe(ctx context.Context, path string) (*ProbeInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ctx, span := trace.Start(ctx, "ffprobe 探测")
	defer span.Finish()
	out, err := exec.CommandContext(ctx, m.ffprobe(), "-v", "error", "-show_streams", "-show_format", "-of", "json", path).Output()
	if err != nil {
		return nil, fmt.Errorf("ffprobe 失败：%w", err)
	}
	var raw struct {
		Streams []struct {
			CodecType      string            `json:"codec_type"`
			CodecName      string            `json:"codec_name"`
			Profile        string            `json:"profile"`
			Level          int               `json:"level"`
			PixFmt         string            `json:"pix_fmt"`
			Duration       string            `json:"duration"`
			Width          int               `json:"width"`
			Height         int               `json:"height"`
			RFrameRate     string            `json:"r_frame_rate"`
			AvgFrameRate   string            `json:"avg_frame_rate"`
			BitRate        string            `json:"bit_rate"`
			BitsPerRaw     string            `json:"bits_per_raw_sample"`
			ColorSpace     string            `json:"color_space"`
			ColorTransfer  string            `json:"color_transfer"`
			ColorPrimaries string            `json:"color_primaries"`
			Channels       int               `json:"channels"`
			ChannelLayout  string            `json:"channel_layout"`
			SampleRate     string            `json:"sample_rate"`
			Tags           map[string]string `json:"tags"`
			Disposition    map[string]int    `json:"disposition"`
			SideData       []struct {
				Type string `json:"side_data_type"`
			} `json:"side_data_list"`
		} `json:"streams"`
		Format struct {
			FormatName string `json:"format_name"`
			Duration   string `json:"duration"`
			StartTime  string `json:"start_time"`
			BitRate    string `json:"bit_rate"`
			Size       string `json:"size"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	info := &ProbeInfo{Container: raw.Format.FormatName, Audio: []Track{}, Subtitles: []Track{},
		BitRate: atoi64(raw.Format.BitRate), SizeBytes: atoi64(raw.Format.Size)}
	info.Duration, _ = strconv.ParseFloat(raw.Format.Duration, 64)
	info.StartTime, _ = strconv.ParseFloat(raw.Format.StartTime, 64)
	info.BitrateKbps = int(info.BitRate / 1000)
	// mkv 常把码率写在 BPS 标签里而不是流上
	streamBitRate := func(bit string, tags map[string]string) int64 {
		if n := atoi64(bit); n > 0 {
			return n
		}
		for _, k := range []string{"BPS", "BPS-eng", "BPS-chi", "BPS-jpn"} {
			if n := atoi64(tags[k]); n > 0 {
				return n
			}
		}
		return 0
	}
	for _, s := range raw.Streams {
		t := Track{Codec: s.CodecName, Profile: s.Profile, Language: s.Tags["language"], Title: s.Tags["title"],
			Default: s.Disposition["default"] == 1}
		switch s.CodecType {
		case "video":
			if info.VideoCodec == "" && s.Disposition["attached_pic"] == 0 {
				info.VideoCodec, info.Width, info.Height, info.PixFmt = s.CodecName, s.Width, s.Height, s.PixFmt
				info.CodecString = codecString(s.CodecName, s.Profile, s.PixFmt, s.Level)
				info.VideoDuration = streamDuration(s.Duration, s.Tags)
				fps := parseFrac(s.AvgFrameRate)
				if fps <= 0 {
					fps = parseFrac(s.RFrameRate)
				}
				v := &VideoStream{
					Codec: s.CodecName, Profile: s.Profile, PixFmt: s.PixFmt, Width: s.Width, Height: s.Height, FPS: fps,
					BitRate:    streamBitRate(s.BitRate, s.Tags),
					ColorSpace: s.ColorSpace, ColorTransfer: s.ColorTransfer, ColorPrimaries: s.ColorPrimaries,
				}
				if s.Level > 0 {
					v.Level = strconv.FormatFloat(float64(s.Level)/10, 'f', 1, 64)
				}
				v.BitDepth = int(atoi64(s.BitsPerRaw))
				if v.BitDepth == 0 {
					switch {
					case strings.Contains(s.PixFmt, "12le") || strings.Contains(s.PixFmt, "12be"):
						v.BitDepth = 12
					case strings.Contains(s.PixFmt, "10le") || strings.Contains(s.PixFmt, "10be"):
						v.BitDepth = 10
					case s.PixFmt != "":
						v.BitDepth = 8
					}
				}
				switch {
				case s.ColorTransfer == "arib-std-b67":
					v.HDR = "HLG"
				case s.ColorTransfer == "smpte2084":
					v.HDR = "HDR10"
				}
				for _, sd := range s.SideData {
					if strings.Contains(strings.ToUpper(sd.Type), "DOVI") {
						v.HDR = "Dolby Vision"
					}
				}
				info.Video = v
			}
		case "audio":
			t.Index = len(info.Audio)
			t.Channels, t.ChannelLayout = s.Channels, s.ChannelLayout
			t.SampleRate = int(atoi64(s.SampleRate))
			t.BitRate = streamBitRate(s.BitRate, s.Tags)
			info.Audio = append(info.Audio, t)
		case "subtitle":
			t.Index = len(info.Subtitles)
			info.Subtitles = append(info.Subtitles, t)
		}
	}
	// 容器没写视频流码率：用「整体 − 各音轨」估一个，并标明是估的
	if info.Video != nil && info.Video.BitRate == 0 && info.BitRate > 0 {
		rest := info.BitRate
		for _, a := range info.Audio {
			rest -= a.BitRate
		}
		if rest > 0 {
			info.Video.BitRate, info.Video.BitRateGuessed = rest, true
		}
	}
	container := info.Container
	videoOK := map[string]bool{"h264": true, "vp8": true, "vp9": true, "av1": true, "hevc": true}[info.VideoCodec]
	audioOK := len(info.Audio) == 0 || map[string]bool{"aac": true, "mp3": true, "opus": true, "vorbis": true, "flac": true}[info.Audio[0].Codec]
	containerOK := strings.Contains(container, "mp4") || strings.Contains(container, "webm") || strings.Contains(container, "mov")
	if info.VideoCodec == "h264" && !canCopyVideo(info, TargetH264) {
		videoOK = false // Hi10P / 4:4:4 的 H.264 没有浏览器能放
	}
	info.DirectLikely = videoOK && audioOK && containerOK
	return info, nil
}

// streamDuration 取轨道自己的时长：MP4 在 duration，MKV 在 DURATION 标签（00:23:40.002000000）。
func streamDuration(duration string, tags map[string]string) float64 {
	if d, err := strconv.ParseFloat(duration, 64); err == nil {
		return d
	}
	for k, v := range tags {
		if !strings.HasPrefix(strings.ToUpper(k), "DURATION") {
			continue
		}
		parts := strings.Split(v, ":")
		if len(parts) != 3 {
			continue
		}
		h, err1 := strconv.ParseFloat(parts[0], 64)
		m, err2 := strconv.ParseFloat(parts[1], 64)
		s, err3 := strconv.ParseFloat(parts[2], 64)
		if err1 == nil && err2 == nil && err3 == nil {
			return h*3600 + m*60 + s
		}
	}
	return 0
}

// ---- E5 字幕：内封轨道 / 外挂文件 → WebVTT ----

var textSubs = map[string]string{".ass": "ass", ".ssa": "ass", ".srt": "srt"}

// Subtitle 把内封字幕第 index 条（或外挂字幕文件）转成 WebVTT，缓存在数据目录。
func (m *Service) Subtitle(ctx context.Context, cacheKey, src string, index int) (string, error) {
	if m.ffmpeg() == "" {
		return "", ErrNoFFmpeg
	}
	dir := filepath.Join(m.cacheDir, "subs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	dst := filepath.Join(dir, cacheKey+".vtt")
	if fileExists(dst) {
		return dst, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	ctx, span := trace.Start(ctx, "ffmpeg 转字幕")
	defer span.Finish()
	args := []string{"-v", "error"}
	var stdin io.Reader
	if format := textSubs[strings.ToLower(filepath.Ext(src))]; index < 0 && format != "" {
		// ffmpeg 只认 UTF-8 和 UTF-16，GBK、Big5 的要先转好
		text, err := readSubtitle(src)
		if err != nil {
			return "", err
		}
		stdin = strings.NewReader(text)
		args = append(args, "-f", format, "-i", "pipe:0")
	} else {
		args = append(args, "-i", src)
	}
	if index >= 0 {
		args = append(args, "-map", fmt.Sprintf("0:s:%d", index))
	}
	tmp := dst + ".tmp"
	args = append(args, "-f", "webvtt", "-y", tmp)
	cmd := exec.CommandContext(ctx, m.ffmpeg(), args...)
	cmd.Stdin = stdin
	if out, err := cmd.CombinedOutput(); err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("字幕转换失败（图形字幕无法转换）：%v %s", err, strings.TrimSpace(string(out)))
	}
	return dst, os.Rename(tmp, dst)
}
