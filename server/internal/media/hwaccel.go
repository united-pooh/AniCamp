package media

import (
	"context"
	"fmt"
	"github.com/united-pooh/anicamp/server/internal/logx"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// 硬件加速（E1）：Linux 上通过 VAAPI 用核显 / 显卡解码、缩放、编码（Intel 的 Quick Sync 也走这里）。
// 能不能用不看型号，而是真的编几帧试出来；用不了、或某个文件硬件转失败时，都退回 CPU。

const (
	HwaccelAuto = "auto" // 试得出可用的显卡就用，没有就用 CPU
	HwaccelOff  = "off"  // 只用 CPU
)

// hwEncoder 是试出来能用的一种硬件编码方式。
type hwEncoder struct {
	device   string // /dev/dri/renderD128
	name     string // h264_vaapi / hevc_vaapi
	lowPower bool   // 有的驱动只开放低功耗编码单元
	capped   string // 限制码率上限时用的码率控制方式：QVBR 按画质给码率，不支持时用 VBR
}

// HardwareStatus 给设置页看：用的是哪块显卡、哪些目标格式能硬件编码。
type HardwareStatus struct {
	Device   string          `json:"device"` // 空 = 没有可用的显卡
	Encoders map[string]bool `json:"encoders"`
	Reason   string          `json:"reason"` // 用不了的原因
}

var hwEncoderNames = map[string]string{TargetH264: "h264_vaapi", TargetHEVC: "hevc_vaapi"}

// renderDevices 列出能试的显卡；测试时替换。
var renderDevices = func() []string {
	found, _ := filepath.Glob("/dev/dri/renderD*")
	return found
}

// hardware 试一次之后记住结果：设备要在容器启动时映射进来，运行中不会变；换了 ffmpeg 会重新试。
func (m *Service) hardware() (map[string]*hwEncoder, string) {
	t := m.tools.Load()
	t.hwOnce.Do(func() {
		t.hwEncoders, t.hwReason = t.detectHardware()
		for target, e := range t.hwEncoders {
			logx.L("media").Info("可以用硬件转码", "target", target, "encoder", e.name, "device", e.device)
		}
	})
	return t.hwEncoders, t.hwReason
}

func (t *tools) detectHardware() (map[string]*hwEncoder, string) {
	if t.ffmpeg == "" {
		return nil, ErrNoFFmpeg.Error()
	}
	devices := renderDevices()
	if len(devices) == 0 {
		return nil, "没有找到显卡设备（Docker 部署要把 /dev/dri 映射进容器）"
	}
	reason := ""
	for _, dev := range devices {
		found := map[string]*hwEncoder{}
		for target, name := range hwEncoderNames {
			e, err := t.tryEncoder(dev, name)
			if err != nil {
				reason = err.Error()
				continue
			}
			found[target] = e
		}
		if len(found) > 0 {
			return found, ""
		}
	}
	return nil, reason
}

// tryEncoder 真的编几帧，找出这块显卡上 name 能用的参数组合。
func (t *tools) tryEncoder(device, name string) (*hwEncoder, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var last error
	for _, lowPower := range []bool{false, true} {
		for _, capped := range []string{"QVBR", "VBR"} {
			e := &hwEncoder{device: device, name: name, lowPower: lowPower, capped: capped}
			args := append([]string{"-v", "error", "-nostdin"}, e.deviceArgs()...)
			args = append(args, "-f", "lavfi", "-i", "testsrc=size=640x360:rate=24:duration=0.5",
				"-vf", hwUpload+",scale_vaapi=w=320:h=180:format=nv12")
			args = append(append(args, e.encodeArgs(23, 1000)...), "-f", "null", "-")
			out, err := exec.CommandContext(ctx, t.ffmpeg, args...).CombinedOutput()
			if err == nil {
				return e, nil
			}
			last = fmt.Errorf("%s 用不了：%s", name, lastLine(string(out), err))
		}
	}
	return nil, last
}

// hwUpload 让硬件解出来的画面原样通过；硬件解不了的格式（比如 10bit H.264）由 CPU 解完再传进显存。
const hwUpload = "format=nv12|vaapi,hwupload"

func (e *hwEncoder) deviceArgs() []string {
	return []string{"-init_hw_device", "vaapi=hw:" + e.device, "-filter_hw_device", "hw"}
}

// decodeArgs 放在 -i 前面：尽量用硬件解码，解出来的画面留在显存里。
func (e *hwEncoder) decodeArgs() []string {
	return append(e.deviceArgs(), "-hwaccel", "vaapi", "-hwaccel_device", "hw", "-hwaccel_output_format", "vaapi")
}

func (e *hwEncoder) encodeArgs(quality, maxKbps int) []string {
	args := []string{"-c:v", e.name}
	if e.lowPower {
		args = append(args, "-low_power", "1")
	}
	if maxKbps == 0 {
		return append(args, "-rc_mode", "CQP", "-qp", fmt.Sprint(quality))
	}
	args = append(args, "-rc_mode", e.capped)
	if e.capped == "QVBR" {
		args = append(args, "-global_quality", fmt.Sprint(quality))
	}
	rate := fmt.Sprintf("%dk", maxKbps)
	return append(args, "-b:v", rate, "-maxrate", rate, "-bufsize", fmt.Sprintf("%dk", maxKbps*2))
}

// hardwareFor 返回转成 target 时该用的硬件编码方式；nil = 用 CPU。
func (m *Service) hardwareFor(c TranscodeConfig, info *ProbeInfo, target, src string) *hwEncoder {
	// 4:2:2 / 4:4:4 / RGB 显卡基本解不了，CPU 解完再传进显存时亮度范围还会换算错，干脆全用 CPU
	if c.Hwaccel == HwaccelOff || !(strings.HasPrefix(info.PixFmt, "yuv420p") || info.PixFmt == "yuvj420p") {
		return nil
	}
	m.mu.Lock()
	failed := m.hwFailed[src]
	m.mu.Unlock()
	if failed {
		return nil
	}
	found, _ := m.hardware()
	return found[target]
}

// HardwareStatus 报告显卡能不能用。
func (m *Service) HardwareStatus() HardwareStatus {
	found, reason := m.hardware()
	st := HardwareStatus{Encoders: map[string]bool{TargetH264: false, TargetHEVC: false}, Reason: reason}
	for target, e := range found {
		st.Device, st.Encoders[target] = e.device, true
	}
	return st
}

// WarmHardware 在启动或换了 ffmpeg 后先把显卡试好，第一次转码就不用等。
func (m *Service) WarmHardware() { m.hardware() }

func lastLine(out string, err error) string {
	lines := strings.Split(strings.TrimSpace(strings.ToValidUTF8(out, "")), "\n")
	if s := strings.TrimSpace(lines[len(lines)-1]); s != "" {
		return s
	}
	return err.Error()
}
