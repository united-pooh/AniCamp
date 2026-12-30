package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/trace"
)

// 按需转码（E1）：播放列表一开始就覆盖整片，播放器要哪个分片就从哪里开始转。
// 这样续播、拖动、切画质都能直接落在当前位置，不用等前面的内容转完。

const (
	hlsInitName   = "init.mp4"
	maxHLSRuns    = 2               // 同时最多几个 ffmpeg；超出时停掉最久没人看的
	hlsLookahead  = 4               // 请求的分片离正在转的位置多近就原地等，不重新起 ffmpeg
	hlsAheadLimit = 40              // 比播放位置多转这么多分片（约 2 分钟）就先停一停
	hlsIdle       = 2 * time.Minute // 这么久没人要分片就停掉 ffmpeg
	hlsWait       = 60 * time.Second
)

var (
	// ErrNoSegment 表示 ffmpeg 已经把源文件转完，但没有产出这一段。
	ErrNoSegment = errors.New("转码没有产出这一段（源文件可能不完整）")
	// ErrStaleStream 表示播放列表是旧的（服务端重启过，且文件或转码设置变了）。
	ErrStaleStream = errors.New("文件或转码设置变了，请重新载入")
	// ErrHardwareBroke 表示显卡转到一半出错：已经交出去的分片和 CPU 转的拼不上，只能重新载入。
	ErrHardwareBroke = errors.New("显卡转码中途出错，这个文件已改用 CPU 转码，请重新载入")
	// ErrTranscodeSlow 表示等太久。
	ErrTranscodeSlow = errors.New("转码太慢，等不到这一段：换低一档画质，或在「设置 → FFmpeg」里把编码速度调快")
)

// HLSRequest 指定一路转码：哪个文件、哪条音轨、哪档画质、什么目标编码（空 = 用设置里的）。
type HLSRequest struct {
	FileID  int64
	Src     string
	Audio   int
	Quality string
	Target  string
	// Copy：浏览器解得了原片的编码，画质不用降时只换封装，不重新编码成 Target
	Copy bool
	// Key 是播放列表里带的缓存键：播放途中改了转码设置，也继续用开播时的参数，不会前后拼不上。
	Key string
}

type hlsStream struct {
	key      string
	softKey  string // 显卡转不了时，换成 CPU 转的那一路的键
	fileID   int64
	src, dir string
	ffmpeg   string // 开播时用的那个；播放途中换了路径也不变
	spec     encodeSpec
	bounds   []float64
	keys     []float64 // 源文件的关键帧（只换封装时才有）
	duration float64

	mu      sync.Mutex
	run     *hlsRun
	lastReq time.Time
	lastSeg int
}

type hlsRun struct {
	start, stop int // 产出 [start, stop) 这些分片
	cancel      context.CancelFunc
	done        chan struct{}

	mu    sync.Mutex
	next  int           // 正在产出的分片
	moved chan struct{} // 每有新文件落盘就关掉换一个新的，叫醒等着的请求

	// 下面两项在 done 关闭之后才能读
	stopped bool // 被主动停掉的（切画质、拖动、别处要用）
	err     error
}

func (r *hlsRun) position() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.next
}

// progress 返回的通道在下一次有文件落盘时关闭。
func (r *hlsRun) progress() <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.moved
}

func (r *hlsRun) advance(next int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next = next
	close(r.moved)
	r.moved = make(chan struct{})
}

func (r *hlsRun) active() bool {
	select {
	case <-r.done:
		return false
	default:
		return true
	}
}

func segName(i int) string { return fmt.Sprintf("seg%05d.m4s", i) }

// ParseSegName 解析分片文件名；不是分片时返回 -1。
func ParseSegName(name string) int {
	num, ok := strings.CutPrefix(name, "seg")
	if !ok {
		return -1
	}
	num, ok = strings.CutSuffix(num, ".m4s")
	if !ok || len(num) != 5 {
		return -1
	}
	n, err := strconv.ParseUint(num, 10, 31)
	if err != nil {
		return -1
	}
	return int(n)
}

func (m *Service) hlsRoot() string { return filepath.Join(m.cacheDir, "hls") }

// stream 找到（或建立）一路转码；只做准备，不启动 ffmpeg。
func (m *Service) stream(ctx context.Context, req HLSRequest) (*hlsStream, error) {
	tools := m.tools.Load()
	if tools.ffmpeg == "" {
		return nil, ErrNoFFmpeg
	}
	if req.Key != "" {
		m.mu.Lock()
		s := m.hls[req.Key]
		m.mu.Unlock()
		if s != nil && s.fileID == req.FileID && s.src == req.Src {
			return s, nil
		}
	}
	info, err := m.Probe(ctx, req.Src)
	if err != nil {
		return nil, err
	}
	if info.VideoCodec == "" {
		return nil, errors.New("文件里没有视频")
	}
	if info.Duration <= 0 {
		return nil, errors.New("探测不到片长，无法转码")
	}
	cfg := m.TranscodeConfig()
	spec, err := cfg.spec(info, req.Quality, req.Target, req.Audio, req.Copy)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(req.Src)
	if err != nil {
		return nil, err
	}
	duration := info.Duration
	if info.VideoDuration > 0 && info.VideoDuration < duration {
		duration = info.VideoDuration
	}

	var bounds, keys []float64
	if spec.copyVideo {
		keys, err = m.keyframes(ctx, req.Src, info)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == nil {
			bounds = keyframeBounds(keys, duration)
		}
		if bounds == nil {
			if spec, err = cfg.spec(info, req.Quality, req.Target, req.Audio, false); err != nil {
				return nil, err
			}
			spec.copyVideo = false
		}
	}
	if bounds == nil {
		bounds = evenBounds(duration)
	}

	if !spec.copyVideo {
		spec.hw = m.hardwareFor(cfg, info, spec.target, req.Src)
	}

	keyFor := func(spec encodeSpec) string {
		return fmt.Sprintf("%d-%s", req.FileID, shortHash(fmt.Sprintf("%s|%d|%d|%s%s", req.Src, st.Size(), st.ModTime().UnixNano(), spec.signature(), tools.dir)))
	}
	key := keyFor(spec)

	if req.Key != "" && req.Key != key {
		return nil, ErrStaleStream
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.hls[key]; ok {
		return s, nil
	}
	s := &hlsStream{key: key, fileID: req.FileID, src: req.Src, dir: filepath.Join(m.hlsRoot(), key), ffmpeg: tools.ffmpeg, spec: spec, bounds: bounds, keys: keys, duration: duration}
	if spec.hw != nil {
		soft := spec
		soft.hw = nil
		s.softKey = keyFor(soft)
	}
	m.hls[key] = s
	return s, nil
}

// useSoftware 在显卡转 s 失败后换成 CPU 转的那一路。播放器手里的地址不变：旧的键也指到新的一路上。
// 已经交出过初始化段的不能换，两种编码器写的参数不一样，拼起来放不了。
func (m *Service) useSoftware(s *hlsStream, cause error) (*hlsStream, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if now := m.hls[s.key]; now != nil && now != s {
		return now, nil // 同时在等的另一个请求已经换好了
	}
	if !m.hwFailed[s.src] {
		m.hwFailed[s.src] = true
		logx.L("media").Warn("显卡转码失败，改用 CPU", "fileId", s.fileID, "encoder", s.spec.hw.name, "err", cause)
	}
	if fileExists(filepath.Join(s.dir, hlsInitName)) {
		return nil, ErrHardwareBroke
	}
	soft := m.hls[s.softKey]
	if soft == nil {
		spec := s.spec
		spec.hw = nil
		soft = &hlsStream{key: s.softKey, fileID: s.fileID, src: s.src, dir: filepath.Join(m.hlsRoot(), s.softKey), ffmpeg: s.ffmpeg, spec: spec, bounds: s.bounds, keys: s.keys, duration: s.duration}
		m.hls[s.softKey] = soft
	}
	m.hls[s.key] = soft
	return soft, nil
}

// HLSPlaylist 生成覆盖整片的播放列表。at 是打算从第几秒开始放：初始化段会从那附近转起，不白转片头。
func (m *Service) HLSPlaylist(ctx context.Context, req HLSRequest, at float64) (string, error) {
	s, err := m.stream(ctx, req)
	if err != nil {
		return "", err
	}
	q := url.Values{"audio": {strconv.Itoa(req.Audio)}, "k": {s.key}}
	if req.Quality != "" {
		q.Set("q", req.Quality)
	}
	if req.Target != "" {
		q.Set("target", req.Target)
	}
	query := q.Encode()

	longest := 0.0
	var body strings.Builder
	for i := range s.bounds {
		d := s.segDuration(i)
		longest = math.Max(longest, d)
		fmt.Fprintf(&body, "#EXTINF:%.6f,\n%s?%s\n", d, segName(i), query)
	}
	return fmt.Sprintf("#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:%d\n#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-PLAYLIST-TYPE:VOD\n"+
		"#EXT-X-INDEPENDENT-SEGMENTS\n#EXT-X-MAP:URI=\"%s?%s&at=%d\"\n%s#EXT-X-ENDLIST\n",
		int(math.Ceil(longest)), hlsInitName, query, s.indexAt(at), body.String()), nil
}

func (s *hlsStream) segDuration(i int) float64 {
	if i+1 < len(s.bounds) {
		return s.bounds[i+1] - s.bounds[i]
	}
	return s.duration - s.bounds[i]
}

// indexAt 是某一时刻所在的分片。
func (s *hlsStream) indexAt(t float64) int {
	return max(sort.Search(len(s.bounds), func(i int) bool { return s.bounds[i] > t })-1, 0)
}

// HLSInit 返回初始化段；还没有就从第 at 个分片开始转。
func (m *Service) HLSInit(ctx context.Context, req HLSRequest, at int) (string, error) {
	s, err := m.stream(ctx, req)
	if err != nil {
		return "", err
	}
	return m.waitFor(ctx, s, min(max(at, 0), len(s.bounds)-1), hlsInitName)
}

// HLSSegment 返回第 n 个分片，没有就现转。
func (m *Service) HLSSegment(ctx context.Context, req HLSRequest, n int) (string, error) {
	s, err := m.stream(ctx, req)
	if err != nil {
		return "", err
	}
	if n < 0 || n >= len(s.bounds) {
		return "", ErrNoSegment
	}
	return m.waitFor(ctx, s, n, segName(n))
}

func (m *Service) waitFor(ctx context.Context, s *hlsStream, n int, name string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, hlsWait)
	defer cancel()
	ctx, span := trace.Start(ctx, "等 ffmpeg 转出分片", "segment", n)
	defer span.Finish()
	s.mu.Lock()
	s.lastReq, s.lastSeg = time.Now(), n
	s.mu.Unlock()

	var mine *hlsRun // 负责转 n 的那次 ffmpeg
	target := filepath.Join(s.dir, name)
	for {
		var moved <-chan struct{}
		if mine != nil {
			moved = mine.progress() // 先拿通道再看文件，两步之间落盘的也不会错过
		}
		if fileExists(target) {
			now := time.Now()
			_ = os.Chtimes(s.dir, now, now) // 缓存按最近使用时间清理
			return target, nil
		}
		if mine != nil && !mine.active() {
			if fileExists(target) {
				continue
			}
			if mine.err != nil && s.spec.hw != nil {
				soft, err := m.useSoftware(s, mine.err)
				if err != nil {
					return "", err
				}
				return m.waitFor(ctx, soft, n, name)
			}
			if mine.err != nil {
				return "", mine.err
			}
			if !mine.stopped {
				return "", ErrNoSegment // 正常跑完了却没有这一段，再转一次也不会有
			}
		}
		run, err := m.ensureRun(s, n)
		if err != nil {
			return "", err
		}
		if run != mine {
			mine = run
			continue
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return "", ErrTranscodeSlow
			}
			return "", ctx.Err()
		case <-run.done:
		case <-moved:
		}
	}
}

// ensureRun 保证有一个 ffmpeg 正在往第 n 个分片转。
func (m *Service) ensureRun(s *hlsStream, n int) (*hlsRun, error) {
	m.runMu.Lock()
	defer m.runMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.run; r != nil && r.active() {
		if at := r.position(); n >= at && n <= at+hlsLookahead && n < r.stop {
			return r, nil
		}
		r.cancel()
	}
	m.stopOtherRuns(s)

	// 后面已经有转好的分片时，转到那里就停
	stop := n + 1
	for stop < len(s.bounds) && !fileExists(filepath.Join(s.dir, segName(stop))) {
		stop++
	}
	r, err := m.startRun(s, n, stop)
	if err != nil {
		return nil, err
	}
	s.run = r
	return r, nil
}

// stopOtherRuns 停掉同一个文件的其它转码（切了画质 / 音轨），再把总数压到上限以内。调用方持有 runMu。
func (m *Service) stopOtherRuns(keep *hlsStream) {
	type live struct {
		run  *hlsRun
		last time.Time
	}
	var others []live
	m.mu.Lock()
	streams := make(map[*hlsStream]bool, len(m.hls)) // 改用 CPU 的那一路有两个键，只能算一次
	for _, s := range m.hls {
		if s != keep {
			streams[s] = true
		}
	}
	m.mu.Unlock()
	for s := range streams {
		s.mu.Lock()
		if s.run != nil && s.run.active() {
			if s.fileID == keep.fileID {
				s.run.cancel()
			} else {
				others = append(others, live{s.run, s.lastReq})
			}
		}
		s.mu.Unlock()
	}
	sort.Slice(others, func(i, j int) bool { return others[i].last.After(others[j].last) })
	for i := maxHLSRuns - 1; i < len(others); i++ {
		others[i].run.cancel()
	}
}

func (m *Service) startRun(s *hlsStream, start, stop int) (*hlsRun, error) {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, s.ffmpeg, s.spec.args(s.src, s.bounds[start])...)
	stderr := &tailBuffer{limit: 600}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("启动 ffmpeg 失败：%w", err)
	}
	r := &hlsRun{start: start, stop: stop, next: start, cancel: cancel, done: make(chan struct{}), moved: make(chan struct{})}
	go func() {
		defer close(r.done)
		defer cancel()
		eof, err := s.collect(ctx, r, stdout)
		r.stopped = ctx.Err() != nil
		if !eof {
			cancel() // 不再读了：让 ffmpeg 退出，否则 Wait 会一直等
		}
		werr := cmd.Wait()
		switch {
		case r.stopped, err == nil && !eof:
			// 主动停的，或后面已经有现成的分片：ffmpeg 的退出码没有意义
		case werr != nil:
			r.err = fmt.Errorf("转码失败：%s", stderr.message(werr))
		default:
			r.err = err
		}
		m.PruneHLS()
	}()
	return r, nil
}

// collect 读 ffmpeg 的输出，按边界把片段拼成分片落盘。eof 表示 ffmpeg 自己转到了结尾。
func (s *hlsStream) collect(ctx context.Context, r *hlsRun, out io.Reader) (eof bool, err error) {
	fr := newFragmentReader(out)
	cur, buf := -1, []byte(nil)
	early := -1 // 没等下一片开始就先交出去的分片
	flush := func() error {
		if cur < 0 {
			return nil
		}
		if err := writeAtomic(filepath.Join(s.dir, segName(cur)), buf); err != nil {
			return err
		}
		r.advance(cur + 1)
		cur, buf = -1, nil
		return nil
	}
	for {
		frag, err := fr.next()
		if errors.Is(err, io.EOF) {
			if ctx.Err() != nil {
				return false, nil // 被停掉的：手上这一片不完整，丢掉
			}
			return true, flush()
		}
		if err != nil {
			return false, err
		}
		if init := filepath.Join(s.dir, hlsInitName); !fileExists(init) {
			if err := writeAtomic(init, fr.init); err != nil {
				return false, err
			}
			r.advance(r.position())
		}
		idx := s.indexAt(frag.at - tsBase + 0.02)
		if idx < r.start {
			continue // 定位点之前的画面
		}
		if idx == early { // 时长估早了，还有一小段属于已经交出去的那片：补在后面，不能盖掉
			name := filepath.Join(s.dir, segName(idx))
			done, err := os.ReadFile(name)
			if err == nil {
				err = writeAtomic(name, append(done, frag.data...))
			}
			if err != nil {
				return false, err
			}
			continue
		}
		if idx != cur {
			if err := flush(); err != nil {
				return false, err
			}
			if idx >= r.stop {
				return false, nil
			}
			if !s.throttle(ctx, idx) {
				return false, nil
			}
			cur = idx
		}
		buf = append(buf, frag.data...)
		if s.fills(idx, frag) { // 转满了马上交出去，不等下一片的画面出来才知道它结束了
			if err := flush(); err != nil {
				return false, err
			}
			early = idx
		}
	}
}

// fills 判断 frag 是不是第 idx 片的最后一段。
func (s *hlsStream) fills(idx int, frag *fragment) bool {
	if frag.dur <= 0 || idx+1 >= len(s.bounds) {
		return false
	}
	start, bound := frag.at-tsBase, s.bounds[idx+1]
	if !s.spec.copyVideo {
		return start+frag.dur >= bound-0.002
	}
	// 只换封装时每段从一个关键帧开始，已知边界前的最后一个关键帧是哪个；
	// 时长是按解码顺序算的，和显示时刻可能差几帧，只用来防关键帧索引不全。
	last := s.keys[sort.SearchFloat64s(s.keys, bound-0.001)-1]
	return start >= last-0.02 && start+frag.dur >= bound-0.25
}

// throttle 转得比播放快太多时先不读 ffmpeg 的输出，管道满了它自己会停下来，不占 CPU 也不多占缓存。
// 太久没人要分片时返回 false，整次转码结束；之后再要会从那里重新开始。
func (s *hlsStream) throttle(ctx context.Context, idx int) bool {
	for {
		s.mu.Lock()
		last, ahead := s.lastReq, idx-s.lastSeg
		s.mu.Unlock()
		if time.Since(last) > hlsIdle {
			return false
		}
		if ahead <= hlsAheadLimit {
			return ctx.Err() == nil
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// tailBuffer 只留 ffmpeg 报错的最后一段。
type tailBuffer struct {
	mu    sync.Mutex
	limit int
	data  []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, p...)
	if over := len(b.data) - b.limit; over > 0 {
		b.data = append([]byte(nil), b.data[over:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) message(err error) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if msg := strings.TrimSpace(strings.ToValidUTF8(string(b.data), "")); msg != "" {
		return msg
	}
	return err.Error()
}

// HLSState 是某一路转码的规格与进度（播放信息面板用）。按需转码是哪里要就转哪里，已转的部分不一定连续。
type HLSState struct {
	Plan          TranscodePlan `json:"plan"`
	Active        bool          `json:"active"` // ffmpeg 正在跑
	Done          bool          `json:"done"`   // 整片都转好了
	Segments      int           `json:"segments"`
	TranscodedSec float64       `json:"transcodedSec"`
}

// HLSStatus 只读，不会启动 ffmpeg。
func (m *Service) HLSStatus(ctx context.Context, req HLSRequest) (HLSState, error) {
	var st HLSState
	s, err := m.stream(ctx, req)
	if err != nil {
		return st, err
	}
	info, err := m.Probe(ctx, req.Src)
	if err != nil {
		return st, err
	}
	st.Plan = s.spec.plan(info)
	s.mu.Lock()
	st.Active = s.run != nil && s.run.active()
	s.mu.Unlock()
	for i := range s.bounds {
		if fileExists(filepath.Join(s.dir, segName(i))) {
			st.Segments++
			st.TranscodedSec += s.segDuration(i)
		}
	}
	st.Done = st.Segments == len(s.bounds)
	return st, nil
}

// ---- 转码缓存 ----

type HLSCache struct {
	Bytes   int64 `json:"bytes"`
	Entries int   `json:"entries"`
}

type cacheEntry struct {
	dir  string
	size int64
	used time.Time
}

func (m *Service) hlsEntries() []cacheEntry {
	dirs, _ := os.ReadDir(m.hlsRoot())
	out := []cacheEntry{}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		e := cacheEntry{dir: filepath.Join(m.hlsRoot(), d.Name())}
		if info, err := d.Info(); err == nil {
			e.used = info.ModTime()
		}
		_ = filepath.WalkDir(e.dir, func(_ string, f fs.DirEntry, err error) error {
			if err == nil && !f.IsDir() {
				if info, err := f.Info(); err == nil {
					e.size += info.Size()
				}
			}
			return nil
		})
		out = append(out, e)
	}
	return out
}

func (m *Service) HLSCacheUsage() HLSCache {
	var c HLSCache
	for _, e := range m.hlsEntries() {
		c.Bytes += e.size
		c.Entries++
	}
	return c
}

// activeDirs 是正在转的目录，清理时不能动。
func (m *Service) activeDirs() map[string]bool {
	m.mu.Lock()
	streams := make([]*hlsStream, 0, len(m.hls))
	for _, s := range m.hls {
		streams = append(streams, s)
	}
	m.mu.Unlock()
	out := map[string]bool{}
	for _, s := range streams {
		s.mu.Lock()
		if (s.run != nil && s.run.active()) || time.Since(s.lastReq) < hlsIdle {
			out[s.dir] = true
		}
		s.mu.Unlock()
	}
	return out
}

// PruneHLS 把转码缓存压到上限以内，先删最久没看的。
func (m *Service) PruneHLS() {
	limit := int64(m.TranscodeConfig().CacheLimitGB) << 30
	m.pruneTo(limit)
}

func (m *Service) pruneTo(limit int64) {
	m.pruneMu.Lock()
	defer m.pruneMu.Unlock()
	entries := m.hlsEntries()
	var total int64
	for _, e := range entries {
		total += e.size
	}
	if total <= limit {
		return
	}
	busy := m.activeDirs()
	sort.Slice(entries, func(i, j int) bool { return entries[i].used.Before(entries[j].used) })
	for _, e := range entries {
		if total <= limit {
			return
		}
		if busy[e.dir] {
			continue
		}
		if os.RemoveAll(e.dir) == nil {
			total -= e.size
		}
	}
}

// ClearHLS 清空转码缓存；正在播放的留着，否则播放会中断。
func (m *Service) ClearHLS() HLSCache {
	m.pruneTo(-1)
	return m.HLSCacheUsage()
}
