package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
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
	Container  string       `json:"container"`
	VideoCodec string       `json:"videoCodec"`
	Width      int          `json:"width"`
	Height     int          `json:"height"`
	Duration   float64      `json:"duration"`
	BitRate    int64        `json:"bitRate"` // 整体码率 bps
	SizeBytes  int64        `json:"sizeBytes"`
	Video      *VideoStream `json:"video"`
	Audio      []Track      `json:"audio"`
	Subtitles  []Track      `json:"subtitles"`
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

// Probe 用 ffprobe 读文件信息；没改动过的文件（路径 + 大小 + 修改时间一样）直接走内存缓存。
func (m *Service) Probe(ctx context.Context, path string) (*ProbeInfo, error) {
	if m.ffprobe == "" {
		return nil, ErrNoFFmpeg
	}
	var key string
	if fi, err := os.Stat(path); err == nil {
		key = fmt.Sprintf("%s|%d|%d", path, fi.Size(), fi.ModTime().UnixNano())
		m.probeMu.Lock()
		c, ok := m.probeCache[key]
		m.probeMu.Unlock()
		if ok {
			return c, nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, m.ffprobe, "-v", "error", "-show_streams", "-show_format", "-of", "json", path).Output()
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
				info.VideoCodec, info.Width, info.Height = s.CodecName, s.Width, s.Height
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
	info.DirectLikely = videoOK && audioOK && containerOK
	if key != "" {
		m.probeMu.Lock()
		if len(m.probeCache) > 500 {
			m.probeCache = map[string]*ProbeInfo{}
		}
		m.probeCache[key] = info
		m.probeMu.Unlock()
	}
	return info, nil
}

// TranscodePlan 是 HLS 转码兜底的规格：展示给用户看的和真正启动 ffmpeg 的用同一份，不会各说各话。
type TranscodePlan struct {
	Container  string `json:"container"`
	SegmentSec int    `json:"segmentSec"`
	Video      struct {
		Action  string `json:"action"` // copy = 只重新封装；transcode = 重新编码
		Encoder string `json:"encoder"`
		Preset  string `json:"preset"`
		CRF     int    `json:"crf"`
		PixFmt  string `json:"pixFmt"`
	} `json:"video"`
	Audio struct {
		Codec       string `json:"codec"`
		Channels    int    `json:"channels"`
		BitRate     int    `json:"bitRate"` // bps
		SourceTrack int    `json:"sourceTrack"`
		SourceCodec string `json:"sourceCodec"`
	} `json:"audio"`
	Args []string `json:"args"` // 含 {src} / {out} 占位符
}

const (
	planSrc = "{src}"
	planOut = "{out}"
)

// BuildTranscodePlan：视频已是 H.264 时只重新封装（快）；否则转 H.264。音频统一转 AAC 双声道（浏览器兼容 + 能选音轨）。
// info 为空（探测失败）按需要转码处理；audio 越界回到第 0 条音轨。
func BuildTranscodePlan(info *ProbeInfo, audio int) TranscodePlan {
	var p TranscodePlan
	p.Container, p.SegmentSec = "HLS（MPEG-TS 分片）", 6
	p.Video.Action, p.Video.Encoder, p.Video.Preset, p.Video.CRF, p.Video.PixFmt = "transcode", "libx264", "veryfast", 21, "yuv420p"
	if info != nil {
		if info.VideoCodec == "h264" {
			p.Video.Action, p.Video.Encoder, p.Video.Preset, p.Video.CRF, p.Video.PixFmt = "copy", "", "", 0, ""
		}
		if audio >= len(info.Audio) || audio < 0 {
			audio = 0
		}
		if audio < len(info.Audio) {
			p.Audio.SourceCodec = info.Audio[audio].Codec
		}
	}
	p.Audio.Codec, p.Audio.Channels, p.Audio.BitRate, p.Audio.SourceTrack = "aac", 2, 192000, audio
	vcodec := []string{"-c:v", "copy"}
	if p.Video.Action == "transcode" {
		vcodec = []string{"-c:v", p.Video.Encoder, "-preset", p.Video.Preset, "-crf", strconv.Itoa(p.Video.CRF), "-pix_fmt", p.Video.PixFmt}
	}
	p.Args = []string{"-v", "error", "-i", planSrc, "-map", "0:v:0", "-map", fmt.Sprintf("0:a:%d?", audio)}
	p.Args = append(p.Args, vcodec...)
	p.Args = append(p.Args, "-c:a", p.Audio.Codec, "-ac", strconv.Itoa(p.Audio.Channels), "-b:a", strconv.Itoa(p.Audio.BitRate/1000)+"k", "-sn",
		"-f", "hls", "-hls_time", strconv.Itoa(p.SegmentSec), "-hls_playlist_type", "event",
		"-hls_segment_filename", planOut+"/seg%05d.ts", planOut+"/index.m3u8")
	return p
}

func (p TranscodePlan) subst(src, out string) []string {
	args := make([]string, len(p.Args))
	for i, a := range p.Args {
		a = strings.ReplaceAll(a, planSrc, src)
		args[i] = strings.ReplaceAll(a, planOut, out)
	}
	return args
}

// ffmpegArgs 是真正启动 ffmpeg 用的参数。
func (p TranscodePlan) ffmpegArgs(src, dir string) []string { return p.subst(src, dir) }

// DisplayArgs 是给人看的参数：真实路径换成占位符，不把服务器目录结构露出去。
func (p TranscodePlan) DisplayArgs() []string { return p.subst("<源文件>", "<输出目录>") }

// ---- E1 转码兜底：HLS ----

type hlsJob struct {
	dir     string
	cmd     *exec.Cmd
	started time.Time
	done    chan struct{}
	err     error
}

// HLSPath 确保某个文件（某条音轨）的转码在跑，返回 HLS 目录。
// 视频已是 H.264 时只重新封装（快）；音频统一转 AAC 双声道（浏览器兼容 + 能选音轨）。
func (m *Service) HLSPath(ctx context.Context, fileID int64, src string, audio int) (string, error) {
	if m.ffmpeg == "" {
		return "", ErrNoFFmpeg
	}
	key := fmt.Sprintf("%d-a%d", fileID, audio)
	dir := filepath.Join(m.cacheDir, "hls", key)

	m.mu.Lock()
	job, ok := m.hls[key]
	if !ok {
		// 单机自用：同时只转一个，切换文件 / 音轨时停掉其它任务。
		for k, j := range m.hls {
			select {
			case <-j.done:
			default:
				if j.cmd != nil && j.cmd.Process != nil {
					_ = j.cmd.Process.Kill()
				}
			}
			if k != key {
				delete(m.hls, k)
			}
		}
		if fileExists(filepath.Join(dir, "done")) {
			job = &hlsJob{dir: dir, done: make(chan struct{})}
			close(job.done)
		} else {
			var err error
			job, err = m.startHLS(ctx, dir, src, audio)
			if err != nil {
				m.mu.Unlock()
				return "", err
			}
		}
		m.hls[key] = job
	}
	m.mu.Unlock()

	// 等首个分片出来
	playlist := filepath.Join(dir, "index.m3u8")
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(playlist); err == nil && strings.Contains(string(raw), ".ts") {
			return dir, nil
		}
		select {
		case <-job.done:
			if job.err != nil {
				return "", job.err
			}
			if fileExists(playlist) {
				return dir, nil
			}
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
	return "", errors.New("转码启动超时")
}

func (m *Service) startHLS(_ context.Context, dir, src string, audio int) (*hlsJob, error) {
	_ = os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	info, _ := m.Probe(context.Background(), src) // 探测失败时 info 为空，规格按需要转码处理
	args := BuildTranscodePlan(info, audio).ffmpegArgs(src, filepath.ToSlash(dir))
	cmd := exec.Command(m.ffmpeg, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	job := &hlsJob{dir: dir, cmd: cmd, started: time.Now(), done: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		if err != nil {
			msg := strings.TrimSpace(stderr.String())
			if len(msg) > 300 {
				msg = msg[len(msg)-300:]
			}
			job.err = fmt.Errorf("转码失败：%v %s", err, msg)
		} else {
			_ = os.WriteFile(filepath.Join(dir, "done"), []byte("ok"), 0o644)
		}
		close(job.done)
	}()
	return job, nil
}

// ---- E5 字幕：内封轨道 / 外挂文件 → WebVTT ----

// Subtitle 把内封字幕第 index 条（或外挂字幕文件）转成 WebVTT，缓存在数据目录。
func (m *Service) Subtitle(ctx context.Context, cacheKey, src string, index int) (string, error) {
	if m.ffmpeg == "" {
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
	args := []string{"-v", "error", "-i", src}
	if index >= 0 {
		args = append(args, "-map", fmt.Sprintf("0:s:%d", index))
	}
	tmp := dst + ".tmp"
	args = append(args, "-f", "webvtt", "-y", tmp)
	if out, err := exec.CommandContext(ctx, m.ffmpeg, args...).CombinedOutput(); err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("字幕转换失败（图形字幕无法转换）：%v %s", err, strings.TrimSpace(string(out)))
	}
	return dst, os.Rename(tmp, dst)
}

// HLSState 是某个文件某条音轨的转码进度（播放信息面板的「已转码到哪」）。
type HLSState struct {
	Active        bool    `json:"active"`        // ffmpeg 还在跑
	Done          bool    `json:"done"`          // 整部已转完
	Segments      int     `json:"segments"`      // 已出的分片数
	TranscodedSec float64 `json:"transcodedSec"` // 已转码的时长
	ElapsedSec    float64 `json:"elapsedSec"`    // 这次转码已跑了多久（只在跑的时候有）
}

func (m *Service) HLSStatus(fileID int64, audio int) HLSState {
	key := fmt.Sprintf("%d-a%d", fileID, audio)
	dir := filepath.Join(m.cacheDir, "hls", key)
	var st HLSState
	m.mu.Lock()
	job := m.hls[key]
	m.mu.Unlock()
	if job != nil {
		select {
		case <-job.done:
		default:
			st.Active = true
			st.ElapsedSec = time.Since(job.started).Seconds()
		}
	}
	st.Done = fileExists(filepath.Join(dir, "done"))
	if raw, err := os.ReadFile(filepath.Join(dir, "index.m3u8")); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "#EXTINF:"); ok {
				dur, _, _ := strings.Cut(rest, ",")
				if f, err := strconv.ParseFloat(dur, 64); err == nil {
					st.Segments++
					st.TranscodedSec += f
				}
			}
		}
	}
	return st
}
