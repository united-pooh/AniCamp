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
	Index    int    `json:"index"` // 同类轨道里的序号（ffmpeg 0:a:N / 0:s:N）
	Codec    string `json:"codec"`
	Language string `json:"language"`
	Title    string `json:"title"`
	Default  bool   `json:"default"`
}

// ProbeInfo 是 ffprobe 的结果（E1 播放协商）。
type ProbeInfo struct {
	Container  string  `json:"container"`
	VideoCodec string  `json:"videoCodec"`
	Width      int     `json:"width"`
	Height     int     `json:"height"`
	Duration   float64 `json:"duration"`
	Audio      []Track `json:"audio"`
	Subtitles  []Track `json:"subtitles"`
	// DirectLikely 是服务端的粗判：容器与编码大概率能被浏览器直放。最终以浏览器 canPlayType / 实际播放为准。
	DirectLikely bool `json:"directLikely"`
}

var ErrNoFFmpeg = errors.New("本机没有 ffmpeg / ffprobe，无法转码或探测（Docker 镜像里自带）")

func (m *Service) Probe(ctx context.Context, path string) (*ProbeInfo, error) {
	if m.ffprobe == "" {
		return nil, ErrNoFFmpeg
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, m.ffprobe, "-v", "error", "-show_streams", "-show_format", "-of", "json", path).Output()
	if err != nil {
		return nil, fmt.Errorf("ffprobe 失败：%w", err)
	}
	var raw struct {
		Streams []struct {
			CodecType   string            `json:"codec_type"`
			CodecName   string            `json:"codec_name"`
			Width       int               `json:"width"`
			Height      int               `json:"height"`
			Tags        map[string]string `json:"tags"`
			Disposition map[string]int    `json:"disposition"`
		} `json:"streams"`
		Format struct {
			FormatName string `json:"format_name"`
			Duration   string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	info := &ProbeInfo{Container: raw.Format.FormatName, Audio: []Track{}, Subtitles: []Track{}}
	info.Duration, _ = strconv.ParseFloat(raw.Format.Duration, 64)
	for _, s := range raw.Streams {
		t := Track{Codec: s.CodecName, Language: s.Tags["language"], Title: s.Tags["title"], Default: s.Disposition["default"] == 1}
		switch s.CodecType {
		case "video":
			if info.VideoCodec == "" && s.Disposition["attached_pic"] == 0 {
				info.VideoCodec, info.Width, info.Height = s.CodecName, s.Width, s.Height
			}
		case "audio":
			t.Index = len(info.Audio)
			info.Audio = append(info.Audio, t)
		case "subtitle":
			t.Index = len(info.Subtitles)
			info.Subtitles = append(info.Subtitles, t)
		}
	}
	container := info.Container
	videoOK := map[string]bool{"h264": true, "vp8": true, "vp9": true, "av1": true, "hevc": true}[info.VideoCodec]
	audioOK := len(info.Audio) == 0 || map[string]bool{"aac": true, "mp3": true, "opus": true, "vorbis": true, "flac": true}[info.Audio[0].Codec]
	containerOK := strings.Contains(container, "mp4") || strings.Contains(container, "webm") || strings.Contains(container, "mov")
	info.DirectLikely = videoOK && audioOK && containerOK
	return info, nil
}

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
	vcodec := []string{"-c:v", "libx264", "-preset", "veryfast", "-crf", "21", "-pix_fmt", "yuv420p"}
	if info, err := m.Probe(context.Background(), src); err == nil {
		if info.VideoCodec == "h264" {
			vcodec = []string{"-c:v", "copy"}
		}
		if audio >= len(info.Audio) {
			audio = 0
		}
	}
	args := []string{"-v", "error", "-i", src, "-map", "0:v:0", "-map", fmt.Sprintf("0:a:%d?", audio)}
	args = append(args, vcodec...)
	args = append(args, "-c:a", "aac", "-ac", "2", "-b:a", "192k", "-sn",
		"-f", "hls", "-hls_time", "6", "-hls_playlist_type", "event",
		"-hls_segment_filename", filepath.Join(dir, "seg%05d.ts"), filepath.Join(dir, "index.m3u8"))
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
