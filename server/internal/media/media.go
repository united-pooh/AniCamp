// Package media 管播放侧的本地处理：剧集封面（D22）、探测与转码播放（E1）、字幕轨道（E5）、
// 跳过片头片尾（D23 / E4）。依赖本机的 ffmpeg / ffprobe（必需）和 fpcalc（指纹检测，可选）。
package media

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/store"
)

const (
	TMDBSourceName    = "TMDB"
	AniSkipSourceName = "AniSkip"
)

type Service struct {
	st       *store.Store
	hub      *netx.Hub
	status   *netx.StatusBoard
	cacheDir string
	tmdbKey  func() string

	ffmpeg, ffprobe, fpcalc string

	// TMDB 接口与图片地址（测试时换成本地模拟服务）
	tmdbAPI, tmdbImg string

	mu         sync.Mutex
	stillsAt   map[int64]time.Time
	aniskipAt  map[int64]time.Time
	fpRunning  map[int64]bool
	probes     map[string]*ProbeInfo
	hls        map[string]*hlsStream
	coverLocks map[int64]*sync.Mutex

	runMu   sync.Mutex // 启动 / 停掉 ffmpeg 时持有
	pruneMu sync.Mutex

	keyMu    sync.Mutex
	keyCache map[string][]float64
}

func New(st *store.Store, hub *netx.Hub, status *netx.StatusBoard, cacheDir string, tmdbKey func() string) *Service {
	m := &Service{
		st: st, hub: hub, status: status, cacheDir: cacheDir, tmdbKey: tmdbKey,
		stillsAt: map[int64]time.Time{}, aniskipAt: map[int64]time.Time{}, fpRunning: map[int64]bool{},
		probes: map[string]*ProbeInfo{}, hls: map[string]*hlsStream{}, coverLocks: map[int64]*sync.Mutex{},
		keyCache: map[string][]float64{},
		tmdbAPI:  "https://api.themoviedb.org/3", tmdbImg: "https://image.tmdb.org/t/p",
	}
	m.ffmpeg, m.ffprobe, m.fpcalc = findTool("ffmpeg"), findTool("ffprobe"), findTool("fpcalc")
	return m
}

// findTool 找现成编译好的外部程序：ANICAMP_FFMPEG_DIR 指定的目录 → AniCamp 程序所在目录 → 系统 PATH。
// 路径只能由部署的人决定，不放进网页设置：能改路径就等于能在服务器上执行任意程序。
func findTool(name string) string {
	dirs := []string{os.Getenv("ANICAMP_FFMPEG_DIR")}
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
	}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if dir, err := filepath.Abs(dir); err == nil {
			// 带路径分隔符时 LookPath 只看这个文件（Windows 会自动补 .exe）
			if p, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
				return p
			}
		}
	}
	p, _ := exec.LookPath(name)
	return p
}

// Tools 汇报本机工具是否可用（G4 诊断）。
func (m *Service) Tools() map[string]any {
	return map[string]any{
		"ffmpeg":  m.ffmpeg != "",
		"ffprobe": m.ffprobe != "",
		"fpcalc":  m.fpcalc != "",
		"paths":   map[string]string{"ffmpeg": m.ffmpeg, "ffprobe": m.ffprobe, "fpcalc": m.fpcalc},
	}
}

func (m *Service) get(ctx context.Context, source, url string, limit int64) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", "AniCamp/0.3 (self-hosted anime hub)")
	resp, err := m.hub.Do(req)
	if err != nil {
		m.status.Report(source, m.hub.Proxy().Enabled(), err)
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		m.status.Report(source, m.hub.Proxy().Enabled(), err)
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusUnauthorized {
		err := fmt.Errorf("%s：HTTP %d", source, resp.StatusCode)
		m.status.Report(source, m.hub.Proxy().Enabled(), err)
		return nil, resp.StatusCode, err
	}
	m.status.Report(source, m.hub.Proxy().Enabled(), nil)
	return raw, resp.StatusCode, nil
}

// ---- D22 剧集封面：TMDB 剧照 → 本地截帧 → 作品图（前端兜底）----

// EnsureStills 有 TMDB key 和 TMDB ID 时，后台补单集剧照与作品背景图（12 小时一次）。
func (m *Service) EnsureStills(w *store.Work) {
	key := strings.TrimSpace(m.tmdbKey())
	if key == "" || w.TmdbID == "" {
		return
	}
	m.mu.Lock()
	if t, ok := m.stillsAt[w.ID]; ok && time.Since(t) < 12*time.Hour {
		m.mu.Unlock()
		return
	}
	m.stillsAt[w.ID] = time.Now()
	m.mu.Unlock()
	go func(w store.Work) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_ = m.fetchStills(ctx, &w, key)
	}(*w)
}

// parseTmdbID 解析 bangumi-data 的 TMDB 字段：tv/123、tv/123/season/2、movie/123。
func parseTmdbID(id string) (kind string, tmdb int64, season int) {
	parts := strings.Split(strings.Trim(id, "/"), "/")
	if len(parts) < 2 {
		return "", 0, 0
	}
	n, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return "", 0, 0
	}
	season = 1
	if len(parts) >= 4 && parts[2] == "season" {
		if s, err := strconv.Atoi(parts[3]); err == nil {
			season = s
		}
	}
	return parts[0], n, season
}

func (m *Service) fetchStills(ctx context.Context, w *store.Work, key string) error {
	kind, id, season := parseTmdbID(w.TmdbID)
	if id == 0 {
		return nil
	}
	base := m.tmdbAPI
	if w.BannerURL == "" {
		raw, code, err := m.get(ctx, TMDBSourceName, fmt.Sprintf("%s/%s/%d?api_key=%s&language=zh-CN", base, kind, id, key), 2<<20)
		if err == nil && code == http.StatusOK {
			var d struct {
				Backdrop string `json:"backdrop_path"`
			}
			if json.Unmarshal(raw, &d) == nil && d.Backdrop != "" {
				_ = m.st.SetBanner(w.ID, m.tmdbImg+"/w1280"+d.Backdrop)
			}
		}
	}
	if kind != "tv" {
		return nil
	}
	raw, code, err := m.get(ctx, TMDBSourceName, fmt.Sprintf("%s/tv/%d/season/%d?api_key=%s&language=zh-CN", base, id, season, key), 4<<20)
	if err != nil || code != http.StatusOK {
		return err
	}
	var s struct {
		Episodes []struct {
			EpisodeNumber int    `json:"episode_number"`
			Still         string `json:"still_path"`
		} `json:"episodes"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	eps, err := m.st.ListEpisodes(w.ID)
	if err != nil {
		return err
	}
	for _, te := range s.Episodes {
		if te.Still == "" {
			continue
		}
		for _, e := range eps {
			if e.Type == store.EpMain && int(e.EpNo) == te.EpisodeNumber && e.StillURL == "" {
				_ = m.st.SetEpisodeStill(e.ID, m.tmdbImg+"/w780"+te.Still)
			}
		}
	}
	return nil
}

// ErrNoCover 表示这一集既没有剧照也没有可截帧的文件，前端用作品图兜底。
var ErrNoCover = fmt.Errorf("没有单集封面")

func (m *Service) coverLock(epID int64) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.coverLocks[epID]
	if !ok {
		l = &sync.Mutex{}
		m.coverLocks[epID] = l
	}
	return l
}

// EpisodeCover 返回单集封面的本地缓存路径。缓存放数据目录，不写进归档目录（D22）。
func (m *Service) EpisodeCover(ctx context.Context, ep *store.Episode) (string, error) {
	l := m.coverLock(ep.ID)
	l.Lock()
	defer l.Unlock()
	dir := filepath.Join(m.cacheDir, "covers")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if ep.StillURL != "" {
		p := filepath.Join(dir, fmt.Sprintf("%d-still.jpg", ep.ID))
		if fileExists(p) {
			return p, nil
		}
		raw, code, err := m.get(ctx, TMDBSourceName, ep.StillURL, 8<<20)
		if err == nil && code == http.StatusOK && len(raw) > 0 {
			if err := os.WriteFile(p, raw, 0o644); err == nil {
				return p, nil
			}
		}
	}
	p := filepath.Join(dir, fmt.Sprintf("%d-frame.jpg", ep.ID))
	if fileExists(p) {
		return p, nil
	}
	if m.ffmpeg == "" {
		return "", ErrNoCover
	}
	files, err := m.st.ListFilesByEpisode(ep.ID)
	if err != nil {
		return "", err
	}
	for _, f := range files {
		if f.Role != store.RoleMain {
			continue
		}
		_, dirPath, err := m.st.FilePath(f.ID)
		if err != nil {
			continue
		}
		src := filepath.Join(dirPath, filepath.FromSlash(f.RelPath))
		if !fileExists(src) {
			continue
		}
		at := 300.0
		if info, err := m.Probe(ctx, src); err == nil && info.Duration > 0 {
			at = info.Duration * 0.3
		}
		if err := m.grabFrame(ctx, src, p, at); err == nil {
			return p, nil
		}
	}
	return "", ErrNoCover
}

func (m *Service) grabFrame(ctx context.Context, src, dst string, at float64) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tmp := dst + ".tmp.jpg"
	cmd := exec.CommandContext(ctx, m.ffmpeg, "-v", "error", "-ss", strconv.FormatFloat(at, 'f', 2, 64), "-i", src,
		"-frames:v", "1", "-vf", "scale=640:-2", "-q:v", "4", "-y", tmp)
	if out, err := cmd.CombinedOutput(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("截帧失败：%v %s", err, strings.TrimSpace(string(out)))
	}
	return os.Rename(tmp, dst)
}

func shortHash(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && info.Size() > 0
}

// ---- 图片中转：bgm / TMDB 的图经数据源客户端（走代理）取回并缓存（D28）----

const ImageSourceName = "图片（bgm / TMDB 图床）"

var imageHosts = map[string]bool{
	"lain.bgm.tv":    true,
	"image.tmdb.org": true,
}

// AllowedImage 只中转已知图床的图，防止被当成通用代理用。
func AllowedImage(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return false
	}
	return imageHosts[u.Host]
}

// Image 返回图片的本地缓存路径；没有就经数据源客户端下载。
func (m *Service) Image(ctx context.Context, raw string) (string, error) {
	if !AllowedImage(raw) {
		return "", fmt.Errorf("不中转这个地址的图片")
	}
	sum := sha1.Sum([]byte(raw))
	ext := strings.ToLower(filepath.Ext(strings.SplitN(raw, "?", 2)[0]))
	if len(ext) > 5 || ext == "" {
		ext = ".img"
	}
	dir := filepath.Join(m.cacheDir, "img", hex.EncodeToString(sum[:1]))
	p := filepath.Join(dir, hex.EncodeToString(sum[:])+ext)
	if fileExists(p) {
		return p, nil
	}
	data, code, err := m.get(ctx, ImageSourceName, raw, 16<<20)
	if err != nil {
		return "", err
	}
	if code != http.StatusOK || len(data) == 0 {
		return "", fmt.Errorf("图床返回 HTTP %d", code)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return "", err
	}
	return p, os.Rename(tmp, p)
}
