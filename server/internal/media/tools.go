package media

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/united-pooh/anicamp/server/internal/logx"
)

// FFmpegDirKey 是「FFmpeg 路径」在 settings 表里的键；空 = 自动查找。
// 能改它就等于能在服务器上运行任意程序，所以只给管理员改；部署时设了环境变量的，网页上不能改。
const FFmpegDirKey = "ffmpegDir"

const ffmpegDirEnv = "ANICAMP_FFMPEG_DIR"

// FFmpegEnvDir 是部署时用环境变量指定的目录，没指定时为空。
func FFmpegEnvDir() string { return os.Getenv(ffmpegDirEnv) }

// tools 是一组找好的外部程序，以及用它试出来的显卡。换路径时整组换掉。
type tools struct {
	dir                     string // 指定的目录，空 = 自动查找
	ffmpeg, ffprobe, fpcalc string // 空 = 没找到

	hwOnce     sync.Once // 试一次显卡能不能用
	hwEncoders map[string]*hwEncoder
	hwReason   string
}

func newTools(dir string) *tools {
	return &tools{dir: dir, ffmpeg: findTool("ffmpeg", dir), ffprobe: findTool("ffprobe", dir), fpcalc: findTool("fpcalc", dir)}
}

// dirMissing：指定的目录和正在用的 ffmpeg 对不上，多半是目录没挂上，或者后来才没了。
func (t *tools) dirMissing() bool { return t.dir != "" && toolIn(t.dir, "ffmpeg") != t.ffmpeg }

// findTool 找现成编译好的外部程序：指定的目录 → AniCamp 程序所在目录 → 系统 PATH。
func findTool(name, dir string) string {
	dirs := []string{dir}
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
	}
	for _, dir := range dirs {
		if p := toolIn(dir, name); p != "" {
			return p
		}
	}
	p, _ := exec.LookPath(name)
	return p
}

func toolIn(dir, name string) string {
	if dir == "" {
		return ""
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	// 带路径分隔符时 LookPath 只看这个文件（Windows 会自动补 .exe）
	p, err := exec.LookPath(filepath.Join(dir, name))
	if err != nil {
		return ""
	}
	return p
}

func (m *Service) ffmpeg() string  { return m.tools.Load().ffmpeg }
func (m *Service) ffprobe() string { return m.tools.Load().ffprobe }
func (m *Service) fpcalc() string  { return m.tools.Load().fpcalc }

// ReloadTools 按设置重新找一遍外部程序（启动时与改路径后调用）。正在放的那几路继续用开播时的 ffmpeg。
func (m *Service) ReloadTools() {
	dir := FFmpegEnvDir()
	if dir == "" && m.st != nil {
		dir, _ = m.st.GetSetting(FFmpegDirKey)
	}
	t := newTools(dir)
	if now := m.tools.Load(); now != nil && now.dir == t.dir && now.ffmpeg == t.ffmpeg && now.ffprobe == t.ffprobe && now.fpcalc == t.fpcalc {
		return // 没有变化，显卡不用重新试
	}
	if t.dirMissing() {
		logx.L("media").Warn("指定的目录里没有 ffmpeg", "dir", dir, "using", t.ffmpeg)
	}
	m.tools.Store(t)
	m.mu.Lock()
	clear(m.probes)
	clear(m.hwFailed)
	m.mu.Unlock()
}

// CheckFFmpegDir 检查设置页填的路径，返回要存的目录；报错信息直接给用户看。
// 填到 ffmpeg 程序本身的，取它所在的目录。
func CheckFFmpegDir(ctx context.Context, path string) (string, error) {
	if path == "" {
		return "", nil
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("要填完整路径")
	}
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", errors.New("服务器上没有这个路径")
	case err != nil:
		return "", errors.New("打不开")
	case !info.IsDir():
		if strings.TrimSuffix(filepath.Base(path), ".exe") != "ffmpeg" {
			return "", errors.New("要填 ffmpeg 所在的目录")
		}
		path = filepath.Dir(path)
	}
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		if err := tryTool(ctx, path, name); err != nil {
			return "", err
		}
	}
	return path, nil
}

// tryTool 真的运行一下：架构不对、缺动态库的，光看文件在不在看不出来。
func tryTool(ctx context.Context, dir, name string) error {
	bin := toolIn(dir, name)
	if bin == "" {
		if fileExists(filepath.Join(dir, name)) {
			return fmt.Errorf("里面的 %s 没有执行权限", name)
		}
		return fmt.Errorf("里面没有 %s", name)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "-version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("里面的 %s 运行不了：%s", name, lastLine(string(out), err))
	}
	if !strings.HasPrefix(string(out), name+" version ") {
		return fmt.Errorf("里面的 %s 不是 %s 程序", name, name)
	}
	return nil
}
