// Package media 管播放侧的本地处理：剧集封面（D22）、探测与转码播放（E1）、字幕轨道（E5）、
// 跳过片头片尾（D23 / E4）。依赖本机的 ffmpeg / ffprobe（必需）和 fpcalc（指纹检测，可选）。
package media

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"

	"github.com/united-pooh/anicamp/server/internal/fonts"
	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/trace"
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

	// ExtraImage 额外放行的图片地址（蜜柑海报）；为 nil 时只中转 bgm / TMDB 图床。
	ExtraImage func(raw string) bool

	// CustomDir 放用户自己上传的剧照 / 海报 / 背景图（不在 cache 里，缓存可以随时清）。
	CustomDir string

	// Fonts 给特效字幕找字体。
	Fonts *fonts.Index

	tools atomic.Pointer[tools] // 外部程序；用 ReloadTools 换

	// TMDB 接口与图片地址（测试时换成本地模拟服务）
	tmdbAPI, tmdbImg, bgmImg string

	mu         sync.Mutex
	stillsAt   map[int64]time.Time
	aniskipAt  map[int64]time.Time
	fpRunning  map[int64]bool
	probes     map[string]*ProbeInfo
	hls        map[string]*hlsStream
	coverLocks map[int64]*sync.Mutex

	runMu   sync.Mutex // 启动 / 停掉 ffmpeg 时持有
	pruneMu sync.Mutex

	hwFailed map[string]bool // 硬件转失败过的文件，之后用 CPU 转（mu 保护）

	keyMu    sync.Mutex
	keyCache map[string][]float64

	pgsRuns singleflight.Group // 同一段图形字幕同时只取一次
	assRuns singleflight.Group // 同一条内封字幕同时只取一次

	previews     singleflight.Group // 同一张预览图同时只截一次
	previewSlots chan struct{}

	thumbRuns  singleflight.Group // 同一张封面同时只缩一次
	thumbSlots chan struct{}
	thumbFill  atomic.Bool // 首页缺的封面正在后台缩
	thumbBad   sync.Map    // 缩不了的封面，不反复试
}

func New(st *store.Store, hub *netx.Hub, status *netx.StatusBoard, cacheDir string, tmdbKey func() string) *Service {
	m := &Service{
		st: st, hub: hub, status: status, cacheDir: cacheDir, tmdbKey: tmdbKey,
		stillsAt: map[int64]time.Time{}, aniskipAt: map[int64]time.Time{}, fpRunning: map[int64]bool{},
		probes: map[string]*ProbeInfo{}, hls: map[string]*hlsStream{}, coverLocks: map[int64]*sync.Mutex{},
		keyCache: map[string][]float64{}, hwFailed: map[string]bool{}, previewSlots: make(chan struct{}, previewRuns),
		thumbSlots: make(chan struct{}, thumbWorkers()),
		tmdbAPI:    "https://api.themoviedb.org/3", tmdbImg: "https://image.tmdb.org/t/p", bgmImg: "https://lain.bgm.tv",
	}
	m.Fonts = fonts.New(filepath.Join(cacheDir, "fonts", "index.json"), func() fonts.Places {
		main, _ := st.GetSetting("fontDir")
		backup, _ := st.GetSetting("fallbackFont")
		return fonts.Places{Main: main, Backup: backup}
	})
	m.ReloadTools()
	return m
}

// Tools 汇报本机工具是否可用（G4 诊断）。
func (m *Service) Tools() map[string]any {
	t := m.tools.Load()
	return map[string]any{
		"ffmpeg":  t.ffmpeg != "",
		"ffprobe": t.ffprobe != "",
		"fpcalc":  t.fpcalc != "",
		"paths":   map[string]string{"ffmpeg": t.ffmpeg, "ffprobe": t.ffprobe, "fpcalc": t.fpcalc},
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
		ctx, cancel := context.WithTimeout(store.Background(context.Background(), "补剧照"), time.Minute)
		defer cancel()
		_ = m.fetchStills(ctx, &w, key)
	}(*w)
}

// parseTmdbID 解析 bangumi-data 的 TMDB 字段：
//
//	tv/123                         整部剧（本作从第 1 集起）
//	tv/123/season/2                第 2 季
//	tv/123/season/1/episode/13     第 1 季里从第 13 集起——TMDB 把各季连续编号放进同一季时，续作用它标起点
//	movie/123
func parseTmdbID(id string) (kind string, tmdb int64, season, start int) {
	parts := strings.Split(strings.Trim(id, "/"), "/")
	if len(parts) < 2 {
		return "", 0, 0, 0
	}
	n, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return "", 0, 0, 0
	}
	season, start = 1, 1
	for i := 2; i+1 < len(parts); i += 2 {
		v, err := strconv.Atoi(parts[i+1])
		if err != nil || v < 1 {
			continue
		}
		switch parts[i] {
		case "season":
			season = v
		case "episode":
			start = v
		}
	}
	return parts[0], n, season, start
}

// stillDateTolerance：本地这一集与 TMDB 对应集的首播日相差超过它，就当对错了号，不用这张剧照。
const stillDateTolerance = 45 * 24 * time.Hour

func datesAgree(local, remote string) bool {
	a, errA := time.Parse("2006-01-02", local)
	b, errB := time.Parse("2006-01-02", remote)
	if errA != nil || errB != nil {
		return true // 缺日期没法判断，不拦
	}
	d := a.Sub(b)
	if d < 0 {
		d = -d
	}
	return d <= stillDateTolerance
}

// StillsMode 是获取剧照的方式。
type StillsMode int

const (
	StillsAuto    StillsMode = iota // 后台定时：以 TMDB 为准纠正，不清缓存
	StillsMissing                   // 用户点「补齐缺少的」：只填空的，已有的一律不动
	StillsReplace                   // 用户点「覆盖所有」：全部按 TMDB 重取，并清掉旧的封面缓存
)

// StillsResult 是一次获取的结果，给界面报「更新了多少」。
type StillsResult struct {
	Stills int  `json:"stills"` // 写入 / 更新了几集的剧照
	Banner bool `json:"banner"` // 背景图有没有更新
}

// RefreshStills 按 TMDB 补 / 换单集剧照和作品背景图。onlyEpisode > 0 时只处理那一集。
// 用户自己上传过图的集不碰：自定义图优先级最高，要换回自动得先在「编辑图片」里恢复默认。
func (m *Service) RefreshStills(ctx context.Context, w *store.Work, mode StillsMode, onlyEpisode int64) (StillsResult, error) {
	return m.PrepareStills(ctx, w, mode, onlyEpisode)(w)
}

// PrepareStills 先去 TMDB 取图，和 bgm 的请求同时进行；返回的函数等作品、章节都写好了再调，把图对到各集上写进库。
func (m *Service) PrepareStills(ctx context.Context, w *store.Work, mode StillsMode, onlyEpisode int64) func(fresh *store.Work) (StillsResult, error) {
	key := strings.TrimSpace(m.tmdbKey())
	load := func(w store.Work) func() (*tmdbImages, error) {
		return sync.OnceValues(func() (*tmdbImages, error) {
			return m.loadStills(ctx, w.TmdbID, key, wantsBanner(&w, mode, onlyEpisode))
		})
	}
	early := load(*w)
	if key != "" && w.TmdbID != "" {
		go func() { _, _ = early() }()
	}
	return func(fresh *store.Work) (StillsResult, error) {
		if key == "" {
			return StillsResult{}, errors.New("还没有填 TMDB API key（设置 → bgm 与 TMDB）")
		}
		if fresh.TmdbID == "" {
			return StillsResult{}, errors.New("这部作品没有 TMDB 对应（bangumi-data 里没有它的 TMDB 标记）")
		}
		images := early
		if fresh.TmdbID != w.TmdbID || wantsBanner(fresh, mode, onlyEpisode) != wantsBanner(w, mode, onlyEpisode) {
			images = load(*fresh) // 对应关系刚变，提前取的不能用
		}
		got, err := images()
		if err != nil {
			return StillsResult{}, err
		}
		return m.applyStills(ctx, fresh, got, mode, onlyEpisode)
	}
}

func (m *Service) fetchStills(ctx context.Context, w *store.Work, key string) error {
	images, err := m.loadStills(ctx, w.TmdbID, key, wantsBanner(w, StillsAuto, 0))
	if err == nil {
		_, err = m.applyStills(ctx, w, images, StillsAuto, 0)
	}
	return err
}

func wantsBanner(w *store.Work, mode StillsMode, only int64) bool {
	return w.BannerURL == "" || (mode == StillsReplace && only == 0)
}

// tmdbImages 是 TMDB 上一部作品的背景图和某一季各集的剧照（都是路径，没有就是空串）。
type tmdbImages struct {
	backdrop string
	episodes map[int]struct{ still, air string }
}

func (m *Service) loadStills(ctx context.Context, tmdbID, key string, banner bool) (*tmdbImages, error) {
	ctx, span := trace.Start(ctx, "获取剧照")
	defer span.Finish()
	out := &tmdbImages{episodes: map[int]struct{ still, air string }{}}
	kind, id, season, _ := parseTmdbID(tmdbID)
	if id == 0 {
		return out, nil
	}
	g, ctx := errgroup.WithContext(ctx)
	if banner {
		g.Go(func() error { // 背景图取不到不影响剧照
			raw, code, err := m.get(ctx, TMDBSourceName, fmt.Sprintf("%s/%s/%d?api_key=%s&language=zh-CN", m.tmdbAPI, kind, id, key), 2<<20)
			if err == nil && code == http.StatusOK {
				var d struct {
					Backdrop string `json:"backdrop_path"`
				}
				if json.Unmarshal(raw, &d) == nil {
					out.backdrop = d.Backdrop
				}
			}
			return nil
		})
	}
	if kind == "tv" {
		g.Go(func() error {
			raw, code, err := m.get(ctx, TMDBSourceName, fmt.Sprintf("%s/tv/%d/season/%d?api_key=%s&language=zh-CN", m.tmdbAPI, id, season, key), 4<<20)
			if err != nil {
				return err
			}
			if code != http.StatusOK {
				return fmt.Errorf("TMDB 返回 HTTP %d", code)
			}
			var s struct {
				Episodes []struct {
					EpisodeNumber int    `json:"episode_number"`
					AirDate       string `json:"air_date"`
					Still         string `json:"still_path"`
				} `json:"episodes"`
			}
			if err := json.Unmarshal(raw, &s); err != nil {
				return err
			}
			for _, e := range s.Episodes {
				out.episodes[e.EpisodeNumber] = struct{ still, air string }{e.Still, e.AirDate}
			}
			return nil
		})
	}
	return out, g.Wait()
}

// applyStills 把取回来的图写进库。
func (m *Service) applyStills(ctx context.Context, w *store.Work, images *tmdbImages, mode StillsMode, only int64) (StillsResult, error) {
	var res StillsResult
	kind, id, _, start := parseTmdbID(w.TmdbID)
	if images.backdrop != "" && wantsBanner(w, mode, only) {
		if want := m.tmdbImg + "/w1280" + images.backdrop; want != w.BannerURL {
			if mode == StillsReplace {
				m.PurgeImage(w.BannerURL)
			}
			if m.st.For(ctx).SetBanner(w.ID, want) == nil {
				res.Banner = true
			}
		}
	}
	if id == 0 || kind != "tv" {
		return res, nil
	}
	eps, err := m.st.ListEpisodes(w.ID)
	if err != nil {
		return res, err
	}
	changes := map[int64]string{}
	for _, e := range eps {
		if e.Type != store.EpMain || e.EpNo < 1 || e.EpNo != math.Trunc(e.EpNo) {
			continue
		}
		if (only > 0 && e.ID != only) || e.StillCustom > 0 {
			continue
		}
		// 本作第 k 集 = TMDB 的第 start+k-1 集；首播日对不上就宁可没有也不用别季的图
		want := ""
		if te, ok := images.episodes[start+int(e.EpNo)-1]; ok && te.still != "" && datesAgree(e.AirDate, te.air) {
			want = m.tmdbImg + "/w780" + te.still
		}
		if want == e.StillURL || (mode == StillsMissing && e.StillURL != "") {
			continue
		}
		if mode == StillsMissing && want == "" {
			continue
		}
		changes[e.ID] = want
	}
	if err := m.st.For(ctx).Batch(func(st *store.Store) error {
		for id, still := range changes {
			if err := st.SetEpisodeStill(id, still); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return res, err
	}
	res.Stills = len(changes)
	if mode == StillsReplace {
		for id := range changes {
			m.PurgeEpisodeCovers(id)
		}
	}
	return res, nil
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

func (m *Service) stillPath(ep *store.Episode) string {
	// 文件名带上剧照网址的哈希：网址换了（纠正了错剧照）就不会再读到旧图
	sum := sha1.Sum([]byte(ep.StillURL))
	return filepath.Join(m.cacheDir, "covers", fmt.Sprintf("%d-still-%s.jpg", ep.ID, hex.EncodeToString(sum[:4])))
}

func (m *Service) framePath(epID int64) string {
	return filepath.Join(m.cacheDir, "covers", fmt.Sprintf("%d-frame.jpg", epID))
}

func (m *Service) resumePrefix(userID, epID int64) string {
	return filepath.Join(m.cacheDir, "covers", fmt.Sprintf("%d-resume-%d-", epID, userID))
}

func (m *Service) resumePath(userID, epID, fileID int64, at float64) string {
	return fmt.Sprintf("%s%d-%d.jpg", m.resumePrefix(userID, epID), fileID, int64(math.Round(at*1000)))
}

func ready(p string) string {
	if fileExists(p) {
		return p
	}
	return ""
}

// ReadyEpisodeCover 是 EpisodeCover 已经备好的那张，没有就是空串；不下载、不截帧。
func (m *Service) ReadyEpisodeCover(ep *store.Episode) string {
	if ep.StillCustom > 0 {
		p, _ := m.CustomImagePath("still", ep.ID)
		return p
	}
	if ep.StillURL != "" { // 有剧照却还没下好时不拿截帧顶替，免得一会儿又换一张
		return ready(m.stillPath(ep))
	}
	return ready(m.framePath(ep.ID))
}

// ReadyResumeFrame 是 ResumeFrame 已经截好的那张，没有就是空串。
func (m *Service) ReadyResumeFrame(userID, episodeID, fileID int64, at float64) string {
	return ready(m.resumePath(userID, episodeID, fileID, at))
}

// ReadyImage 是 Image 已经下好的那张，没有就是空串。
func (m *Service) ReadyImage(raw string) string { return ready(m.imageCachePath(raw)) }

// EpisodeCover 返回单集封面的本地缓存路径。缓存放数据目录，不写进归档目录（D22）。
func (m *Service) EpisodeCover(ctx context.Context, ep *store.Episode) (string, error) {
	if ep.StillCustom > 0 {
		if p, ok := m.CustomImagePath("still", ep.ID); ok {
			return p, nil
		}
	}
	l := m.coverLock(ep.ID)
	l.Lock()
	defer l.Unlock()
	dir := filepath.Join(m.cacheDir, "covers")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if ep.StillURL != "" {
		p := m.stillPath(ep)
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
	p := m.framePath(ep.ID)
	if fileExists(p) {
		return p, nil
	}
	if m.ffmpeg() == "" {
		return "", ErrNoCover
	}
	files, err := m.st.ListFilesByEpisode(ep.ID)
	if err != nil {
		return "", err
	}
	for _, f := range files {
		if f.Role == store.RoleSub {
			continue
		}
		_, src, err := m.st.LocateFile(f.ID)
		if err != nil || !fileExists(src) {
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

// ResumeFrame 是某个用户在 src 里看到 at 秒退出时的那一帧。每人每集只留最新的一张。
func (m *Service) ResumeFrame(ctx context.Context, userID, episodeID, fileID int64, src string, at float64) (string, error) {
	if m.ffmpeg() == "" {
		return "", ErrNoCover
	}
	l := m.coverLock(episodeID)
	l.Lock()
	defer l.Unlock()
	dir := filepath.Join(m.cacheDir, "covers")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	prefix, p := m.resumePrefix(userID, episodeID), m.resumePath(userID, episodeID, fileID, at)
	if fileExists(p) {
		return p, nil
	}
	// 屏幕上停着的是 at 之前最近的一帧，而 ffmpeg 给的是 at 之后的第一帧：往前让一帧，刚好切镜头时才不会截到下一个画面
	frame := 1.0 / 24
	if info, err := m.Probe(ctx, src); err == nil && info.Video != nil && info.Video.FPS > 0 {
		frame = 1 / info.Video.FPS
	}
	if err := m.grabFrame(ctx, src, p, max(0, at-frame+0.002)); err != nil {
		return "", err
	}
	old, _ := filepath.Glob(prefix + "*")
	for _, f := range old {
		if f != p {
			_ = os.Remove(f)
		}
	}
	return p, nil
}

func (m *Service) grabFrame(ctx context.Context, src, dst string, at float64) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ctx, span := trace.Start(ctx, "ffmpeg 截帧")
	defer span.Finish()
	tmp := dst + ".tmp.jpg"
	cmd := exec.CommandContext(ctx, m.ffmpeg(), "-v", "error", "-ss", strconv.FormatFloat(at, 'f', 3, 64), "-i", src,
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

// AllowsImage 是已知图床，或 ExtraImage 认可的地址（蜜柑海报：域名随设置变）。
func (m *Service) AllowsImage(raw string) bool {
	return AllowedImage(raw) || (m.ExtraImage != nil && m.ExtraImage(raw))
}

// imageCachePath 是图片中转缓存里某个地址对应的文件。
func (m *Service) imageCachePath(raw string) string {
	sum := sha1.Sum([]byte(raw))
	ext := strings.ToLower(filepath.Ext(strings.SplitN(raw, "?", 2)[0]))
	if len(ext) > 5 || ext == "" {
		ext = ".img"
	}
	return filepath.Join(m.cacheDir, "img", hex.EncodeToString(sum[:1]), hex.EncodeToString(sum[:])+ext)
}

type imageStatusError int

func (e imageStatusError) Error() string { return fmt.Sprintf("图床返回 HTTP %d", int(e)) }

// cardImage 是同一张图的 400 宽版本，只有 bgm 封面有；别的图原样返回。
func (m *Service) cardImage(raw string) string {
	if name, ok := strings.CutPrefix(raw, m.bgmImg+"/pic/cover/l/"); ok {
		return m.bgmImg + "/r/400/pic/cover/l/" + name
	}
	return raw
}

// CardImage 是 Image 的海报卡版本：bgm 原图常有几百 KB，一屏二十来张，卡片用 400 宽的就够。
// 图床没有小图时退回原图。
func (m *Service) CardImage(ctx context.Context, raw string) (string, error) {
	small := m.cardImage(raw)
	p, err := m.Image(ctx, small)
	var bad imageStatusError
	if small == raw || err == nil || (!errors.As(err, &bad) && !fileExists(m.imageCachePath(raw))) {
		return p, err // 连不上图床时不再试第二遍
	}
	return m.Image(ctx, raw)
}

// PrefetchCards 提前下好海报小图并缩好，翻媒体库、开首页时不用等。图床连不上就停，下次再补。
func (m *Service) PrefetchCards(ctx context.Context, urls []string) (fetched int) {
	defer func() {
		covers := make([]Cover, 0, len(urls))
		for _, u := range urls {
			covers = append(covers, Cover{URL: u})
		}
		m.MakeThumbs(ctx, covers)
	}()
	for _, raw := range urls {
		if ctx.Err() != nil {
			return fetched
		}
		if !m.AllowsImage(raw) || fileExists(m.imageCachePath(m.cardImage(raw))) || fileExists(m.imageCachePath(raw)) {
			continue
		}
		_, err := m.CardImage(ctx, raw)
		var bad imageStatusError
		switch {
		case err == nil:
			fetched++
		case !errors.As(err, &bad): // 图床说没有这张图时跳过，继续下一张
			return fetched
		}
	}
	return fetched
}

// Image 返回图片的本地缓存路径；没有就经数据源客户端下载。
func (m *Service) Image(ctx context.Context, raw string) (string, error) {
	if !m.AllowsImage(raw) {
		return "", fmt.Errorf("不中转这个地址的图片")
	}
	p := m.imageCachePath(raw)
	dir := filepath.Dir(p)
	if fileExists(p) {
		return p, nil
	}
	data, code, err := m.get(ctx, ImageSourceName, raw, 16<<20)
	if err != nil {
		return "", err
	}
	if code != http.StatusOK || len(data) == 0 {
		return "", imageStatusError(code)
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
