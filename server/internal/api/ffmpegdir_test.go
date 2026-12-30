package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFFmpegDirSetting(t *testing.T) {
	t.Setenv("ANICAMP_FFMPEG_DIR", "")
	e := newEnv(t)
	dir := t.TempDir()
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\necho "+name+" version 9.9-test\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	put := func(value string, want int) map[string]any {
		t.Helper()
		var set, out map[string]any
		e.json(t, "GET", "/api/v1/settings", "", 200, &set)
		set["ffmpegDir"] = value
		e.json(t, "PUT", "/api/v1/settings", toJSON(t, set), want, &out)
		return out
	}
	status := func() (s struct {
		FFmpeg struct {
			Path, Version, EnvDir string
			DirMissing            bool
		}
	}) {
		t.Helper()
		e.json(t, "GET", "/api/v1/transcode", "", 200, &s)
		return s
	}

	// 填到程序本身也认，存下来的是目录；马上生效
	if out := put(" "+filepath.Join(dir, "ffmpeg"), 200); out["ffmpegDir"] != dir {
		t.Errorf("存下来的路径：%v", out["ffmpegDir"])
	}
	if s := status().FFmpeg; s.Path != filepath.Join(dir, "ffmpeg") || s.Version != "9.9-test" {
		t.Errorf("没有马上换过去：%+v", s)
	}
	if out := put(t.TempDir(), 400); !strings.Contains(toJSON(t, out), "FFmpeg 路径：里面没有 ffmpeg") {
		t.Errorf("要说清楚错在哪：%v", out)
	}
	if s := status().FFmpeg; s.Path != filepath.Join(dir, "ffmpeg") {
		t.Errorf("填错了不能影响正在用的：%+v", s)
	}

	// 能改路径就等于能在服务器上运行程序：只给管理员
	if _, err := e.st.DB().Exec(`UPDATE users SET is_admin = 0`); err != nil {
		t.Fatal(err)
	}
	put("", 403)
	put(dir, 200) // 没改路径，别的设置照样能存
	if _, err := e.st.DB().Exec(`UPDATE users SET is_admin = 1`); err != nil {
		t.Fatal(err)
	}

	// 目录后来没了：别的设置照样能存，状态里说得出来
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	put(dir, 200)

	// 部署时用环境变量指定了，网页上不能改
	t.Setenv("ANICAMP_FFMPEG_DIR", dir)
	if out := put("", 400); !strings.Contains(toJSON(t, out), "ANICAMP_FFMPEG_DIR") {
		t.Errorf("要说清楚为什么不能改：%v", out)
	}
	if s := status().FFmpeg; s.EnvDir != dir {
		t.Errorf("环境变量：%+v", s)
	}
}
