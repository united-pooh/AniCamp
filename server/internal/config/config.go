// Package config 存放进程级启动参数。
// 业务设置（归档根、下载器连接、数据源……）存在数据库的 settings 表里，由「设置」页维护。
package config

import (
	"os"
	"path/filepath"
	"strconv"
	"time"
)

type Config struct {
	DataDir    string
	Listen     string
	WebDir     string
	SessionTTL time.Duration
}

func Load() Config {
	c := Config{
		DataDir:    env("ANICAMP_DATA", "./data"),
		Listen:     env("ANICAMP_LISTEN", ":8080"),
		WebDir:     env("ANICAMP_WEB", "../web/dist"),
		SessionTTL: 7 * 24 * time.Hour,
	}
	if h, err := strconv.Atoi(os.Getenv("ANICAMP_SESSION_HOURS")); err == nil && h > 0 {
		c.SessionTTL = time.Duration(h) * time.Hour
	}
	return c
}

func (c Config) DBPath() string { return filepath.Join(c.DataDir, "anicamp.db") }

func (c Config) BackupDir() string { return filepath.Join(c.DataDir, "backups") }

// CustomDir 放用户自己上传的图，不放 cache（缓存可以清）。
func (c Config) CustomDir() string { return filepath.Join(c.DataDir, "custom") }

func (c Config) EnsureDataDir() error { return os.MkdirAll(c.DataDir, 0o755) }

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
