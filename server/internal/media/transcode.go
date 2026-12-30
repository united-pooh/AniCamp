package media

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// TranscodeSettingKey 是 FFmpeg 配置在 settings 表里的键。
const TranscodeSettingKey = "transcode"

const (
	QualityAuto     = "auto"     // 不测速：能直接放原画就放，浏览器放不了才转码
	QualityOriginal = "original" // 原文件，不压码率
)

const (
	TargetH264 = "h264" // MP4 · H.264 + AAC：所有浏览器都能放
	TargetHEVC = "hevc" // MP4 · HEVC + AAC：更省流量，要浏览器支持

	RuleAuto   = "auto"   // 浏览器能放就直放，不能放才转
	RuleAlways = "always" // 总是转成目标格式
	RuleNever  = "never"  // 不自动转，只直放
)

// SourceFormats 是可以单独定转换规则的来源编码。
var SourceFormats = []string{"av1", "vp9", "hevc", "h264", "other"}

var presets = []string{"ultrafast", "superfast", "veryfast", "faster", "fast", "medium"}

// Quality 是一档画质，意思是「不超过这个码率」：画面简单时实际会更低。
type Quality struct {
	ID        string `json:"id"`
	Height    int    `json:"height"` // 0 = 保持原分辨率
	VideoKbps int    `json:"videoKbps"`
	Enabled   bool   `json:"enabled"`
}

// TranscodeConfig 是设置页「FFmpeg」里的全部参数。
type TranscodeConfig struct {
	Target         string            `json:"target"`
	Rules          map[string]string `json:"rules"`
	DefaultQuality string            `json:"defaultQuality"`
	Qualities      []Quality         `json:"qualities"`
	Preset         string            `json:"preset"`
	Threads        int               `json:"threads"` // 0 = 由 ffmpeg 决定
	Hwaccel        string            `json:"hwaccel"` // auto = 有能用的显卡就用；off = 只用 CPU
	AudioKbps      int               `json:"audioKbps"`
	CacheLimitGB   int               `json:"cacheLimitGB"`
}

func DefaultTranscodeConfig() TranscodeConfig {
	rules := map[string]string{}
	for _, f := range SourceFormats {
		rules[f] = RuleAuto
	}
	return TranscodeConfig{
		Target: TargetH264, Rules: rules, DefaultQuality: QualityAuto,
		Qualities: []Quality{
			{ID: "100m", VideoKbps: 100000, Enabled: true},
			{ID: "50m", VideoKbps: 50000, Enabled: true},
			{ID: "25m", VideoKbps: 25000, Enabled: true},
			{ID: "10m", VideoKbps: 10000, Enabled: true},
			{ID: "1080p", Height: 1080, VideoKbps: 5000, Enabled: true},
			{ID: "720p", Height: 720, VideoKbps: 2500, Enabled: true},
			{ID: "480p", Height: 480, VideoKbps: 1200, Enabled: true},
			{ID: "360p", Height: 360, VideoKbps: 600, Enabled: true},
		},
		Preset: "veryfast", Hwaccel: HwaccelAuto, AudioKbps: 192, CacheLimitGB: 20,
	}
}

// WithDefaults 补全缺的字段：老数据库里没有这项设置，或以后加了新的画质档 / 来源编码时用默认值。
func (c TranscodeConfig) WithDefaults() TranscodeConfig {
	d := DefaultTranscodeConfig()
	if c.Target == "" {
		c.Target = d.Target
	}
	if c.DefaultQuality == "" {
		c.DefaultQuality = d.DefaultQuality
	}
	if c.Preset == "" {
		c.Preset = d.Preset
	}
	if c.Hwaccel == "" {
		c.Hwaccel = d.Hwaccel
	}
	if c.AudioKbps == 0 {
		c.AudioKbps = d.AudioKbps
	}
	if c.CacheLimitGB == 0 {
		c.CacheLimitGB = d.CacheLimitGB
	}
	for f, r := range c.Rules {
		if _, known := d.Rules[f]; known && r != "" {
			d.Rules[f] = r
		}
	}
	c.Rules = d.Rules
	for i, q := range d.Qualities {
		for _, have := range c.Qualities {
			if have.ID == q.ID {
				d.Qualities[i].VideoKbps, d.Qualities[i].Enabled = have.VideoKbps, have.Enabled
			}
		}
	}
	c.Qualities = d.Qualities
	return c
}

// Validate 校验设置页提交的值；报错信息直接给用户看。
func (c TranscodeConfig) Validate() error {
	if c.Target != TargetH264 && c.Target != TargetHEVC {
		return errors.New("目标格式只支持 MP4（H.264）和 MP4（HEVC）")
	}
	for f, r := range c.Rules {
		if r != RuleAuto && r != RuleAlways && r != RuleNever {
			return fmt.Errorf("%s 的转换规则无效", f)
		}
	}
	okDefault := c.DefaultQuality == QualityAuto || c.DefaultQuality == QualityOriginal
	for _, q := range c.Qualities {
		if q.VideoKbps < 100 || q.VideoKbps > 200000 {
			return fmt.Errorf("%s 的码率上限要在 100–200000 kbps 之间", q.ID)
		}
		if q.ID == c.DefaultQuality {
			if !q.Enabled {
				return fmt.Errorf("默认画质 %s 没有启用", q.ID)
			}
			okDefault = true
		}
	}
	if !okDefault {
		return errors.New("默认画质无效")
	}
	okPreset := false
	for _, p := range presets {
		okPreset = okPreset || p == c.Preset
	}
	if !okPreset {
		return errors.New("编码速度无效")
	}
	if c.Hwaccel != HwaccelAuto && c.Hwaccel != HwaccelOff {
		return errors.New("硬件加速只能选自动或关闭")
	}
	if c.Threads < 0 || c.Threads > 128 {
		return errors.New("CPU 线程数要在 0–128 之间")
	}
	if c.AudioKbps < 48 || c.AudioKbps > 512 {
		return errors.New("音频码率要在 48–512 kbps 之间")
	}
	if c.CacheLimitGB < 1 || c.CacheLimitGB > 10000 {
		return errors.New("转码缓存上限要在 1–10000 GB 之间")
	}
	return nil
}

// TranscodeConfig 读当前设置。
func (m *Service) TranscodeConfig() TranscodeConfig {
	var c TranscodeConfig
	if m.st != nil {
		_ = m.st.GetJSON(TranscodeSettingKey, &c)
	}
	return c.WithDefaults()
}

// SourceFormat 把 ffprobe 的编码名归到规则里的来源编码。
func SourceFormat(codec string) string {
	switch codec {
	case "av1", "hevc", "h264":
		return codec
	case "vp9", "vp8":
		return "vp9"
	}
	return "other"
}

// ---- 某个文件能选的画质 ----

// QualityOption 是播放器画质菜单里的一项。
type QualityOption struct {
	ID        string `json:"id"`
	Height    int    `json:"height"`
	VideoKbps int    `json:"videoKbps"`
	// SameAsOriginal：原片码率没超过这一档，不用压
	SameAsOriginal bool `json:"sameAsOriginal"`
}

// PlaybackOptions 随探测结果一起给播放器：规则、目标格式、可选画质。
type PlaybackOptions struct {
	Rule           string          `json:"rule"`
	Target         string          `json:"target"`
	DefaultQuality string          `json:"defaultQuality"`
	Qualities      []QualityOption `json:"qualities"`
	// CopyVideo：视频能原样装进 MP4，浏览器解得了的话不用重新编码，只换封装（快、无损）
	CopyVideo bool `json:"copyVideo"`
	// PreviewStep：进度条预览图每隔多少秒一张；0 = 没有
	PreviewStep float64 `json:"previewStep"`
}

func (m *Service) PlaybackOptions(info *ProbeInfo) PlaybackOptions {
	c := m.TranscodeConfig()
	return PlaybackOptions{
		Rule: c.Rules[SourceFormat(info.VideoCodec)], Target: c.Target, DefaultQuality: c.DefaultQuality,
		Qualities: c.optionsFor(info), CopyVideo: canCopyVideo(info, info.VideoCodec), PreviewStep: previewStep(info),
	}
}

func (c TranscodeConfig) optionsFor(info *ProbeInfo) []QualityOption {
	out := []QualityOption{}
	for _, q := range c.Qualities {
		if q.Enabled {
			out = append(out, QualityOption{ID: q.ID, Height: q.Height, VideoKbps: q.VideoKbps,
				SameAsOriginal: info.BitrateKbps > 0 && info.BitrateKbps <= q.VideoKbps})
		}
	}
	return out
}

// boxWidth 是某一档 16:9 画框的宽（1920x800 这种宽幅片按画框缩，不按高度缩）。
func boxWidth(height int) int { return (height*16/9 + 1) / 2 * 2 }

// canCopyVideo：视频已经是 target 这种编码，能原样装进 MP4，而且有浏览器解得了（H.264 必须是 8bit 4:2:0，Hi10P 浏览器放不了）。
// AV1 / VP9 不是转码目标，只会原样装进去。
func canCopyVideo(info *ProbeInfo, target string) bool {
	switch target {
	case TargetH264:
		return info.VideoCodec == "h264" && (info.PixFmt == "yuv420p" || info.PixFmt == "yuvj420p")
	case TargetHEVC, "av1", "vp9":
		return info.VideoCodec == target && (info.PixFmt == "yuv420p" || info.PixFmt == "yuv420p10le")
	}
	return false
}

// ---- ffmpeg 参数 ----

// segmentSeconds 是分片的目标时长；重新编码时强制在整数倍处放关键帧。
// 一个分片要整段转完、传完才有画面，太长会拖慢开播和拖动。
const segmentSeconds = 3.0

// tsBase 给所有输出时间戳加一个固定偏移，让带 B 帧的开头也不会出现负的解码时间。
// 播放器以第一个分片为准换算时间，这个偏移不会反映到进度上。
const tsBase = 10.0

const encodePixFmt = "yuv420p"

type encodeSpec struct {
	copyVideo bool
	target    string
	height    int // 0 = 不缩放
	videoKbps int // 0 = 不设上限
	audioKbps int
	audio     int
	preset    string
	threads   int
	hw        *hwEncoder // nil = 用 CPU
}

// spec 由画质和配置得出编码参数；没有这一档时报错。
// keep = 浏览器解得了原片的编码：画质不用降时只换封装，不管 target 是什么。
func (c TranscodeConfig) spec(info *ProbeInfo, quality, target string, audio int, keep bool) (encodeSpec, error) {
	if target != TargetH264 && target != TargetHEVC {
		target = c.Target
	}
	if audio < 0 || audio >= len(info.Audio) {
		audio = 0
	}
	s := encodeSpec{target: target, audioKbps: c.AudioKbps, audio: audio, preset: c.Preset, threads: c.Threads}
	s.copyVideo = canCopyVideo(info, target)
	if keep && canCopyVideo(info, info.VideoCodec) && c.keepsOriginal(info, quality) {
		s.copyVideo, s.target = true, info.VideoCodec
	}
	if quality == "" || quality == QualityAuto || quality == QualityOriginal {
		return s, nil
	}
	for _, q := range c.optionsFor(info) {
		if q.ID != quality {
			continue
		}
		s.height, s.videoKbps = q.Height, q.VideoKbps
		s.copyVideo = s.copyVideo && q.SameAsOriginal
		// 低画质是给差网络用的，音频也跟着收
		if q.Height == 0 || s.copyVideo {
			return s, nil
		}
		if q.Height <= 480 {
			s.audioKbps = min(s.audioKbps, 96)
		} else if q.Height <= 720 {
			s.audioKbps = min(s.audioKbps, 128)
		}
		return s, nil
	}
	return s, fmt.Errorf("没有 %s 这一档画质，可能在设置里关掉了", quality)
}

// keepsOriginal：选这一档看到的就是原片的画质，不用降码率。
func (c TranscodeConfig) keepsOriginal(info *ProbeInfo, quality string) bool {
	if quality == "" || quality == QualityAuto || quality == QualityOriginal {
		return true
	}
	for _, q := range c.optionsFor(info) {
		if q.ID == quality {
			return q.SameAsOriginal
		}
	}
	return false
}

func (s encodeSpec) encoder() string {
	if s.hw != nil {
		return s.hw.name
	}
	if s.target == TargetHEVC {
		return "libx265"
	}
	return "libx264"
}

func (s encodeSpec) crf() int {
	crf := 21
	switch {
	case s.videoKbps > 0 && s.height == 0:
		crf = 18 // 高码率档就是冲着画质来的，码率由上限管
	case s.videoKbps > 0:
		crf = 23
	}
	if s.target == TargetHEVC {
		crf += 4
	}
	return crf
}

// args 生成从 start 秒开始、把 fragmented MP4 写到标准输出的 ffmpeg 参数。
func (s encodeSpec) args(src string, start float64) []string {
	sec := func(v float64) string { return strconv.FormatFloat(v, 'f', 3, 64) }
	args := []string{"-v", "error", "-nostdin"}
	seek := start
	if start > 0 {
		if s.copyVideo {
			// 复制视频只能从关键帧开始。ffmpeg 会把定位点往前提约 0.13 秒，这里补回来，
			// 保证落在 start 这个关键帧上而不是上一个。
			seek = start + 0.15
			args = append(args, "-noaccurate_seek")
		}
		args = append(args, "-ss", sec(seek))
	}
	if s.hw != nil {
		args = append(args, s.hw.decodeArgs()...)
	}
	args = append(args, "-i", src, "-map", "0:v:0", "-map", fmt.Sprintf("0:a:%d?", s.audio), "-sn", "-dn",
		"-map_metadata", "-1", "-map_chapters", "-1")
	keyframes := fmt.Sprintf("expr:gte(t,n_forced*%g)", segmentSeconds)
	switch {
	case s.copyVideo:
		args = append(args, "-c:v", "copy")
	case s.hw != nil:
		args = append(args, "-vf", hwUpload+","+s.filter(), "-force_key_frames", keyframes)
		args = append(args, s.hw.encodeArgs(s.crf(), s.videoKbps)...)
		if s.target == TargetH264 {
			args = append(args, "-profile:v", "high")
		}
	default:
		args = append(args, "-vf", s.filter(), "-preset", s.preset, "-pix_fmt", encodePixFmt,
			"-force_key_frames", keyframes, "-forced-idr", "1", "-c:v", s.encoder())
		if s.target == TargetHEVC {
			x265 := "log-level=error:open-gop=0"
			if s.threads > 0 {
				x265 += fmt.Sprintf(":pools=%d", s.threads)
			}
			args = append(args, "-x265-params", x265)
		} else {
			args = append(args, "-profile:v", "high")
		}
		args = append(args, "-crf", strconv.Itoa(s.crf()))
		if s.videoKbps > 0 {
			args = append(args, "-maxrate", fmt.Sprintf("%dk", s.videoKbps), "-bufsize", fmt.Sprintf("%dk", s.videoKbps*2))
		}
		if s.threads > 0 {
			args = append(args, "-threads", strconv.Itoa(s.threads))
		}
	}
	if s.target == TargetHEVC {
		args = append(args, "-tag:v", "hvc1") // Safari 只认 hvc1
	}
	return append(args,
		"-c:a", "aac", "-ac", "2", "-b:a", fmt.Sprintf("%dk", s.audioKbps),
		"-max_muxing_queue_size", "2048", "-flush_packets", "1", // 转好一段就立刻交出来
		"-output_ts_offset", sec(seek+tsBase), "-avoid_negative_ts", "disabled",
		"-video_track_timescale", strconv.Itoa(videoTimescale),
		"-movflags", "+frag_keyframe+empty_moov+default_base_moof+frag_discont", "-use_editlist", "0",
		"-f", "mp4", "pipe:1")
}

// filter 把画面等比缩进画框里，宽高取偶数（H.264 要求）；只用老版本 ffmpeg 也认的写法。
func (s encodeSpec) filter() string {
	scale, format := "scale", ""
	if s.hw != nil {
		scale, format = "scale_vaapi", ":format=nv12" // 10bit 在这一步转成 8bit。别加 out_range：Intel 驱动只改标签不换算像素，全范围的片子颜色会错
	}
	if s.height == 0 {
		return scale + "=w=trunc(iw/2)*2:h=trunc(ih/2)*2" + format
	}
	ratio := fmt.Sprintf("min(1,min(%d/iw,%d/ih))", boxWidth(s.height), s.height)
	return fmt.Sprintf("%s=w='round(iw*%s/2)*2':h='round(ih*%s/2)*2'%s", scale, ratio, ratio, format)
}

// signature 进缓存目录名：参数或分片长度变了就用新目录，不会放出旧参数的分片。
func (s encodeSpec) signature() string {
	if s.copyVideo {
		return fmt.Sprintf("copy-%s-a%d-%d-s%g", s.target, s.audio, s.audioKbps, segmentSeconds)
	}
	if s.hw != nil {
		return fmt.Sprintf("%s-h%d-v%d-a%d-%d-%s-%s-s%g", s.target, s.height, s.videoKbps, s.audio, s.audioKbps, s.hw.name, s.hw.capped, segmentSeconds)
	}
	return fmt.Sprintf("%s-h%d-v%d-a%d-%d-%s-s%g", s.target, s.height, s.videoKbps, s.audio, s.audioKbps, s.preset, segmentSeconds)
}

// TranscodePlan 是播放信息面板里展示的转码规格，和真正启动 ffmpeg 用的是同一份 encodeSpec。
type TranscodePlan struct {
	SegmentSec int `json:"segmentSec"`
	Video      struct {
		Action  string `json:"action"` // copy = 只换封装；transcode = 重新编码
		Encoder string `json:"encoder"`
		Preset  string `json:"preset"`
		CRF     int    `json:"crf"` // 硬件编码时是 QP / 画质值，数值意义相近
		// Hardware：由显卡编码（解码也尽量用显卡）
		Hardware bool   `json:"hardware"`
		PixFmt   string `json:"pixFmt"`
		Height   int    `json:"height"`  // 0 = 分辨率不变
		MaxKbps  int    `json:"maxKbps"` // 0 = 不设上限
	} `json:"video"`
	Audio struct {
		Codec       string `json:"codec"`
		Channels    int    `json:"channels"`
		BitRate     int    `json:"bitRate"` // bps
		SourceTrack int    `json:"sourceTrack"`
		SourceCodec string `json:"sourceCodec"`
	} `json:"audio"`
	Command string `json:"command"` // 给人看的命令：源文件路径换成占位符，不露出服务器目录
}

func (s encodeSpec) plan(info *ProbeInfo) TranscodePlan {
	p := TranscodePlan{SegmentSec: int(segmentSeconds), Command: "ffmpeg " + strings.Join(s.args("<源文件>", 0), " ")}
	p.Video.Action = "copy"
	if !s.copyVideo {
		p.Video.Action, p.Video.Encoder, p.Video.Preset, p.Video.CRF = "transcode", s.encoder(), s.preset, s.crf()
		p.Video.PixFmt, p.Video.Height, p.Video.MaxKbps = encodePixFmt, s.height, s.videoKbps
		if s.hw != nil {
			p.Video.Hardware, p.Video.Preset = true, "" // 编码速度只对 CPU 编码有意义
		}
	}
	p.Audio.Codec, p.Audio.Channels, p.Audio.BitRate, p.Audio.SourceTrack = "aac", 2, s.audioKbps*1000, s.audio
	if s.audio < len(info.Audio) {
		p.Audio.SourceCodec = info.Audio[s.audio].Codec
	}
	return p
}

// ---- 编码描述串（浏览器 canPlayType / isTypeSupported 用）----

// codecString 按 RFC 6381 描述视频编码；认不出的返回空串，由播放器直接试播。
func codecString(codec, profile, pixFmt string, level int) string {
	depth := 8
	if strings.Contains(pixFmt, "10") {
		depth = 10
	} else if strings.Contains(pixFmt, "12") {
		depth = 12
	}
	switch codec {
	case "h264":
		p := "6400"
		switch {
		case strings.Contains(profile, "Baseline"):
			p = "42E0"
		case profile == "Main":
			p = "4D40"
		case strings.Contains(profile, "4:2:2"):
			p = "7A00"
		case strings.Contains(profile, "4:4:4"):
			p = "F400"
		case strings.Contains(profile, "10"):
			p = "6E00"
		}
		if level <= 0 {
			level = 40
		}
		return fmt.Sprintf("avc1.%s%02X", p, level)
	case "hevc":
		if level <= 0 {
			level = 120
		}
		if depth > 8 {
			return fmt.Sprintf("hvc1.2.4.L%d.B0", level)
		}
		return fmt.Sprintf("hvc1.1.6.L%d.B0", level)
	case "av1":
		p := 0
		switch profile {
		case "High":
			p = 1
		case "Professional":
			p = 2
		}
		if level < 0 {
			level = 8
		}
		return fmt.Sprintf("av01.%d.%02dM.%02d", p, level, depth)
	case "vp9":
		p := 0
		if n, err := strconv.Atoi(strings.TrimPrefix(profile, "Profile ")); err == nil {
			p = n
		}
		if level <= 0 {
			level = 40
		}
		return fmt.Sprintf("vp09.%02d.%02d.%02d", p, level, depth)
	case "vp8":
		return "vp8"
	}
	return ""
}

// ---- 诊断：设置页「FFmpeg」用 ----

type FFmpegStatus struct {
	Path     string          `json:"path"`
	Probe    string          `json:"probe"`
	Version  string          `json:"version"`
	Encoders map[string]bool `json:"encoders"`
	Hardware HardwareStatus  `json:"hardware"`
	// EnvDir：部署时用环境变量指定的目录，有它时设置页不能改路径
	EnvDir string `json:"envDir"`
	// DirMissing：指定的目录里没有 ffmpeg，Path 是别处找到的
	DirMissing bool `json:"dirMissing"`
}

// FFmpegStatus 报告 ffmpeg 版本和两种目标格式需要的编码器在不在。
func (m *Service) FFmpegStatus(ctx context.Context) FFmpegStatus {
	if m.tools.Load().dirMissing() {
		m.ReloadTools() // 运行中目录没了或又回来了
	}
	t := m.tools.Load()
	st := FFmpegStatus{
		Path: t.ffmpeg, Probe: t.ffprobe, Encoders: map[string]bool{TargetH264: false, TargetHEVC: false}, Hardware: m.HardwareStatus(),
		EnvDir: FFmpegEnvDir(), DirMissing: t.dirMissing(),
	}
	if t.ffmpeg == "" {
		return st
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, t.ffmpeg, "-hide_banner", "-version").Output(); err == nil {
		first := strings.SplitN(string(out), "\n", 2)[0]
		if f := strings.Fields(first); len(f) >= 3 && f[1] == "version" {
			st.Version = f[2]
		}
	}
	if out, err := exec.CommandContext(ctx, t.ffmpeg, "-hide_banner", "-encoders").Output(); err == nil {
		st.Encoders[TargetH264] = strings.Contains(string(out), " libx264 ")
		st.Encoders[TargetHEVC] = strings.Contains(string(out), " libx265 ")
	}
	return st
}

// ---- 分片边界 ----

// evenBounds：重新编码时按固定时长切。结尾不足半秒的并进上一片，免得播放列表里多出一个没有画面的分片。
func evenBounds(duration float64) []float64 {
	n := max(int(math.Ceil((duration-0.5)/segmentSeconds)), 1)
	out := make([]float64, n)
	for i := range out {
		out[i] = float64(i) * segmentSeconds
	}
	return out
}

// keyframeBounds：复制视频时只能在关键帧处切。关键帧太稀或开头没有关键帧时返回 nil，改为重新编码。
func keyframeBounds(keys []float64, duration float64) []float64 {
	if len(keys) == 0 || keys[0] > 1 {
		return nil
	}
	out := []float64{0}
	for _, k := range keys {
		if k-out[len(out)-1] >= segmentSeconds && k < duration-0.5 {
			out = append(out, k)
		}
	}
	for i := range out {
		end := duration
		if i+1 < len(out) {
			end = out[i+1]
		}
		if end-out[i] > 30 {
			return nil
		}
	}
	return out
}
