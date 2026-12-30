package media

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/united-pooh/anicamp/server/internal/store"
)

// fakeTools 在一个新目录里放几个假程序，body 是 sh 脚本的内容。
func fakeTools(t *testing.T, body map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, script := range body {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const (
	fakeFFmpeg  = `echo "ffmpeg version 9.9-test Copyright"`
	fakeFFprobe = `echo "ffprobe version 9.9-test Copyright"`
)

func TestCheckFFmpegDir(t *testing.T) {
	ctx := context.Background()
	good := fakeTools(t, map[string]string{"ffmpeg": fakeFFmpeg, "ffprobe": fakeFFprobe, "other": "true"})
	for path, want := range map[string]string{"": "", good: good, filepath.Join(good, "ffmpeg"): good} {
		if got, err := CheckFFmpegDir(ctx, path); err != nil || got != want {
			t.Errorf("%q → %q %v，应为 %q", path, got, err, want)
		}
	}

	locked := fakeTools(t, map[string]string{"ffmpeg": fakeFFmpeg, "ffprobe": fakeFFprobe})
	if err := os.Chmod(filepath.Join(locked, "ffmpeg"), 0o644); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"bin":                        "完整路径",
		filepath.Join(good, "没有"):    "没有这个路径",
		filepath.Join(good, "other"): "所在的目录",
		t.TempDir():                  "里面没有 ffmpeg",
		fakeTools(t, map[string]string{"ffmpeg": fakeFFmpeg}): "里面没有 ffprobe",
		locked: "没有执行权限",
		fakeTools(t, map[string]string{"ffmpeg": "echo 缺少 libx264.so >&2; exit 127", "ffprobe": fakeFFprobe}): "缺少 libx264.so",
		fakeTools(t, map[string]string{"ffmpeg": "echo hello", "ffprobe": fakeFFprobe}):                       "不是 ffmpeg",
	} {
		if _, err := CheckFFmpegDir(ctx, path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q：%v，应该提到「%s」", path, err, want)
		}
	}
}

// 改了路径马上换过去，不用重启；清空就回到自动查找。
func TestReloadToolsSwitches(t *testing.T) {
	t.Setenv("ANICAMP_FFMPEG_DIR", "")
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := New(st, nil, nil, t.TempDir(), func() string { return "" })
	auto := m.ffmpeg()
	pretendHardware(m)
	m.hwFailed["a"], m.probes["a"] = true, &ProbeInfo{}

	dir := fakeTools(t, map[string]string{"ffmpeg": fakeFFmpeg, "ffprobe": fakeFFprobe})
	if err := st.SetSetting(FFmpegDirKey, dir); err != nil {
		t.Fatal(err)
	}
	m.ReloadTools()
	if m.ffmpeg() != filepath.Join(dir, "ffmpeg") || m.ffprobe() != filepath.Join(dir, "ffprobe") {
		t.Errorf("没有换过去：%q %q", m.ffmpeg(), m.ffprobe())
	}
	if hw, _ := m.hardware(); hw[TargetH264] != nil {
		t.Error("显卡要用新的 ffmpeg 重新试")
	}
	if len(m.hwFailed) != 0 || len(m.probes) != 0 {
		t.Error("旧 ffmpeg 得出的结论不能留着")
	}
	if s := m.FFmpegStatus(context.Background()); s.Version != "9.9-test" || s.DirMissing || s.EnvDir != "" {
		t.Errorf("状态：%+v", s)
	}

	// 运行中目录没了（盘掉了）：打开设置页时退回自动查找，并且说得出来；盘回来了再换回去
	away := dir + "-away"
	if err := os.Rename(dir, away); err != nil {
		t.Fatal(err)
	}
	if s := m.FFmpegStatus(context.Background()); s.Path != auto || !s.DirMissing {
		t.Errorf("目录没了：%+v", s)
	}
	same := m.tools.Load()
	if m.FFmpegStatus(context.Background()); m.tools.Load() != same {
		t.Error("没有变化就不用重新试显卡")
	}
	if err := os.Rename(away, dir); err != nil {
		t.Fatal(err)
	}
	if s := m.FFmpegStatus(context.Background()); s.Path != filepath.Join(dir, "ffmpeg") || s.DirMissing {
		t.Errorf("目录回来了：%+v", s)
	}
	if err := st.SetSetting(FFmpegDirKey, ""); err != nil {
		t.Fatal(err)
	}
	m.ReloadTools()
	if s := m.FFmpegStatus(context.Background()); s.Path != auto || s.DirMissing {
		t.Errorf("清空以后：%+v", s)
	}

	// 部署时用环境变量指定了，就以它为准
	env := fakeTools(t, map[string]string{"ffmpeg": fakeFFmpeg, "ffprobe": fakeFFprobe})
	t.Setenv("ANICAMP_FFMPEG_DIR", env)
	if err := st.SetSetting(FFmpegDirKey, dir); err != nil {
		t.Fatal(err)
	}
	m.ReloadTools()
	if s := m.FFmpegStatus(context.Background()); s.Path != filepath.Join(env, "ffmpeg") || s.EnvDir != env || s.DirMissing {
		t.Errorf("环境变量：%+v", s)
	}
}

// 正在放的继续用开播时的 ffmpeg；重新打开才用新的，两边的分片不放在一起。
func TestSwitchFFmpegKeepsPlaying(t *testing.T) {
	m := newTestService(t)
	src := makeVideo(t, m, "a.mkv", "320x240", 9, "-c:v", "mpeg4", "-c:a", "ac3")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	old, err := m.stream(ctx, HLSRequest{FileID: 1, Src: src})
	if err != nil {
		t.Fatal(err)
	}
	next := newTools(filepath.Dir(m.ffmpeg()))
	m.tools.Store(next)
	fresh, err := m.stream(ctx, HLSRequest{FileID: 1, Src: src})
	if err != nil {
		t.Fatal(err)
	}
	if fresh.key == old.key {
		t.Error("换了 ffmpeg 要另起一路")
	}
	next.ffmpeg = filepath.Join(t.TempDir(), "没有这个程序")
	if _, err := m.HLSSegment(ctx, HLSRequest{FileID: 1, Src: src, Key: old.key}, 0); err != nil {
		t.Errorf("正在放的断了：%v", err)
	}
}
