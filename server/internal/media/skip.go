package media

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/bits"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/store"
)

// aniskipTolerance：AniSkip 给的片长与本地文件差太多（不同版本时间轴对不上）就不用（D23）。
const aniskipTolerance = 15.0

// ResolveSkips 按「手动 > 指纹 > AniSkip」给每种（op / ed）选一个区间。
func ResolveSkips(all []store.SkipSegment) []store.SkipSegment {
	rank := map[string]int{store.SkipManual: 3, store.SkipFingerprint: 2, store.SkipAniSkip: 1}
	best := map[string]store.SkipSegment{}
	for _, sg := range all {
		if rank[sg.Source] == 0 || sg.EndSec <= sg.StartSec {
			continue
		}
		if cur, ok := best[sg.Kind]; !ok || rank[sg.Source] > rank[cur.Source] {
			best[sg.Kind] = sg
		}
	}
	out := []store.SkipSegment{}
	for _, k := range []string{"op", "ed"} {
		if sg, ok := best[k]; ok {
			out = append(out, sg)
		}
	}
	return out
}

// SkipsFor 返回某文件的跳过区间；缺数据时顺手去 AniSkip 查、或启动指纹检测（后台）。
func (m *Service) SkipsFor(ctx context.Context, f *store.File, path string, work *store.Work, ep *store.Episode, duration float64) ([]store.SkipSegment, error) {
	all, err := m.st.ListSkips(f.ID)
	if err != nil {
		return nil, err
	}
	has := map[string]bool{}
	for _, sg := range all {
		has[sg.Source] = true
	}
	if !has[store.SkipAniSkip] && !has[store.SkipNone] && work.MalID > 0 && ep != nil && ep.Type == store.EpMain && ep.EpNo > 0 {
		if duration <= 0 {
			if info, err := m.Probe(ctx, path); err == nil {
				duration = info.Duration
			}
		}
		if segs, err := m.fetchAniSkip(ctx, work.MalID, int(ep.EpNo), duration); err == nil {
			if len(segs) == 0 {
				_ = m.st.UpsertSkip(store.SkipSegment{FileID: f.ID, Kind: "op", Source: store.SkipNone})
			}
			for _, sg := range segs {
				sg.FileID = f.ID
				_ = m.st.UpsertSkip(sg)
			}
			all, _ = m.st.ListSkips(f.ID)
		}
	}
	if m.fpcalc != "" && m.ffmpeg != "" && (fingerprintLen(all, "op") < fpFullLen || fingerprintLen(all, "ed") < fpFullLen) {
		m.startFingerprint(f.ID)
	}
	return ResolveSkips(all), nil
}

func (m *Service) fetchAniSkip(ctx context.Context, malID int64, ep int, duration float64) ([]store.SkipSegment, error) {
	m.mu.Lock()
	key := malID*10000 + int64(ep)
	if t, ok := m.aniskipAt[key]; ok && time.Since(t) < 6*time.Hour {
		m.mu.Unlock()
		return nil, fmt.Errorf("刚查过")
	}
	m.aniskipAt[key] = time.Now()
	m.mu.Unlock()

	url := fmt.Sprintf("https://api.aniskip.com/v2/skip-times/%d/%d?types=op&types=ed&episodeLength=%d", malID, ep, int(duration))
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, code, err := m.get(ctx, AniSkipSourceName, url, 1<<20)
	if err != nil {
		return nil, err
	}
	if code == http.StatusNotFound {
		return nil, nil
	}
	var resp struct {
		Found   bool `json:"found"`
		Results []struct {
			Interval struct {
				StartTime float64 `json:"startTime"`
				EndTime   float64 `json:"endTime"`
			} `json:"interval"`
			SkipType      string  `json:"skipType"`
			EpisodeLength float64 `json:"episodeLength"`
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	var out []store.SkipSegment
	for _, r := range resp.Results {
		if r.SkipType != "op" && r.SkipType != "ed" {
			continue
		}
		if duration > 0 && r.EpisodeLength > 0 && math.Abs(r.EpisodeLength-duration) > aniskipTolerance {
			continue
		}
		out = append(out, store.SkipSegment{Kind: r.SkipType, StartSec: r.Interval.StartTime, EndSec: r.Interval.EndTime, Source: store.SkipAniSkip})
	}
	return out, nil
}

// ---- 本地音频指纹检测：和同作品的其它集比对，找重复片段 ----

const (
	fpWindow   = 360.0 // 片头在前 6 分钟、片尾在后 6 分钟里找
	fpItemSec  = 0.1238
	fpMinLen   = 15.0  // 泡面番的 OP / ED 至少 15 秒
	fpLongEp   = 900.0 // 超过 15 分钟算正常长度的一集
	fpMinLong  = 40.0  // 正常长度的一集至少 40 秒：预告、转场的配乐也会重复，但一般不超过 30 秒
	fpFullLen  = 80.0  // 完整的 OP / ED 约 90 秒，找到这么长的就不再往下比
	fpMaxLen   = 180.0 // 重复得太长，多半是同一集的另一个版本或回顾，不是 OP / ED
	fpMaxPeers = 12    // 最多和最近的 12 集比（约一季）；没有片头的集不会把长篇全比一遍
)

// fpTrack 是一集开头或结尾那段音频的指纹；start 是这段从第几秒开始，dur 是整集片长。
type fpTrack struct {
	start, dur float64
	items      []uint32
}

// fpRange 返回去哪一段找片头 / 片尾。短片只看各自那一半，不然两段重叠，片头会同时被当成片尾。
func fpRange(kind string, dur float64) (start, length float64) {
	length = math.Min(fpWindow, dur/2)
	if kind == "ed" {
		start = dur - length
	}
	return start, length
}

// fingerprintLen 返回指纹检测已经找到的片头 / 片尾有多长，没有就是 0。
func fingerprintLen(all []store.SkipSegment, kind string) float64 {
	for _, sg := range all {
		if sg.Source == store.SkipFingerprint && sg.Kind == kind {
			return sg.EndSec - sg.StartSec
		}
	}
	return 0
}

func (m *Service) startFingerprint(fileID int64) {
	m.mu.Lock()
	if m.fpRunning[fileID] {
		m.mu.Unlock()
		return
	}
	m.fpRunning[fileID] = true
	m.mu.Unlock()
	go func() {
		defer func() {
			m.mu.Lock()
			delete(m.fpRunning, fileID)
			m.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := m.fingerprintFile(ctx, fileID); err != nil {
			logx.L("media").Warn("指纹检测失败", "fileId", fileID, "err", err)
		}
	}()
}

func (m *Service) fingerprintFile(ctx context.Context, fileID int64) error {
	return m.comparePeers(ctx, fileID, func(id int64, kind string) (fpTrack, error) {
		path, dur, err := m.fileInfo(ctx, id)
		if err != nil {
			return fpTrack{}, err
		}
		if dur <= 0 {
			return fpTrack{}, fmt.Errorf("读不出片长")
		}
		start, length := fpRange(kind, dur)
		items, err := m.fingerprint(ctx, path, start, length)
		return fpTrack{start: start, dur: dur, items: items}, err
	})
}

// comparePeers 片头、片尾分开找：哪个还没找全，就继续和下一集比，直到找到完整的一段或者比完。
// 只比对一集不够：那一集可能没放片头，或者碰巧只有一小段配乐相同。
func (m *Service) comparePeers(ctx context.Context, fileID int64, load func(id int64, kind string) (fpTrack, error)) error {
	peers, err := m.st.PeerFiles(fileID)
	if err != nil {
		return err
	}
	for _, kind := range []string{"op", "ed"} {
		if err := m.compareKind(ctx, fileID, kind, peers, load); err != nil {
			return err
		}
	}
	return nil
}

func (m *Service) compareKind(ctx context.Context, fileID int64, kind string, peers []store.File, load func(id int64, kind string) (fpTrack, error)) error {
	all, err := m.st.ListSkips(fileID)
	if err != nil {
		return err
	}
	compared, err := m.st.ComparedPeers(fileID, kind)
	if err != nil {
		return err
	}
	best := fingerprintLen(all, kind)
	var own *fpTrack
	n := 0
	for _, peer := range peers {
		if best >= fpFullLen || n >= fpMaxPeers {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if compared[peer.ID] {
			n++
			continue
		}
		other, err := load(peer.ID, kind)
		if err != nil {
			continue // 文件不在或读不出来：不算比过，下次再试
		}
		if own == nil {
			t, err := load(fileID, kind)
			if err != nil {
				return err
			}
			own = &t
		}
		n++
		segA, segB, ok := CommonSegment(own.items, other.items)
		if length := segA[1] - segA[0]; ok && isSkipLen(length, math.Max(own.dur, other.dur)) {
			best = math.Max(best, length)
			if err := m.saveFingerprint(fileID, kind, own.start, segA); err != nil {
				return err
			}
			if err := m.saveFingerprint(peer.ID, kind, other.start, segB); err != nil {
				return err
			}
		}
		if err := m.st.MarkCompared(fileID, peer.ID, kind); err != nil {
			return err
		}
	}
	return nil
}

// isSkipLen 判断重复片段的长度像不像 OP / ED；dur 是片长。
func isSkipLen(length, dur float64) bool {
	if dur > fpLongEp {
		return length >= fpMinLong && length <= fpMaxLen
	}
	return length >= fpMinLen && length <= fpMaxLen
}

// saveFingerprint 存下找到的区间；已经有差不多长或更长的就不动。
func (m *Service) saveFingerprint(fileID int64, kind string, start float64, seg [2]float64) error {
	all, err := m.st.ListSkips(fileID)
	if err != nil {
		return err
	}
	if seg[1]-seg[0] <= fingerprintLen(all, kind)+5 {
		return nil
	}
	return m.st.UpsertSkip(store.SkipSegment{FileID: fileID, Kind: kind, StartSec: start + seg[0], EndSec: start + seg[1], Source: store.SkipFingerprint})
}

func (m *Service) fileInfo(ctx context.Context, fileID int64) (string, float64, error) {
	f, dir, err := m.st.FilePath(fileID)
	if err != nil {
		return "", 0, err
	}
	p := filepath.Join(dir, filepath.FromSlash(f.RelPath))
	info, err := m.Probe(ctx, p)
	if err != nil {
		return "", 0, err
	}
	return p, info.Duration, nil
}

// fingerprint 截一段音频算 chromaprint 原始指纹（fpcalc -raw）。
func (m *Service) fingerprint(ctx context.Context, src string, start, length float64) ([]uint32, error) {
	tmp, err := os.CreateTemp("", "anicamp-fp-*.wav")
	if err != nil {
		return nil, err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	cut := exec.CommandContext(ctx, m.ffmpeg, "-v", "error", "-ss", strconv.FormatFloat(start, 'f', 2, 64), "-i", src,
		"-t", strconv.FormatFloat(length, 'f', 2, 64), "-vn", "-ac", "1", "-ar", "11025", "-y", tmp.Name())
	if out, err := cut.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("截取音频失败：%v %s", err, out)
	}
	out, err := exec.CommandContext(ctx, m.fpcalc, "-raw", "-json", "-length", strconv.Itoa(int(fpWindow)), tmp.Name()).Output()
	if err != nil {
		return nil, fmt.Errorf("fpcalc 失败：%w", err)
	}
	var r struct {
		Fingerprint []uint32 `json:"fingerprint"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return nil, err
	}
	return r.Fingerprint, nil
}

// CommonSegment 在两段指纹里找最长的公共片段，返回两边各自的 [开始秒, 结束秒]。
// 做法：枚举对齐偏移，逐项比较（汉明距离 ≤ 8 位算相同），容忍 ≤ 3 项的小间断，取最长连续段。
func CommonSegment(a, b []uint32) ([2]float64, [2]float64, bool) {
	const maxBitDiff, maxGap = 8, 3
	bestLen, bestA, bestB := 0, 0, 0
	for shift := -(len(b) - 1); shift < len(a); shift++ {
		runStart, gap, runLen := -1, 0, 0
		for i := 0; i < len(a); i++ {
			j := i - shift
			if j < 0 || j >= len(b) {
				continue
			}
			match := bits.OnesCount32(a[i]^b[j]) <= maxBitDiff
			switch {
			case match && runStart < 0:
				runStart, gap, runLen = i, 0, 1
			case match:
				runLen = i - runStart + 1
				gap = 0
			case runStart >= 0:
				gap++
				if gap > maxGap {
					if runLen > bestLen {
						bestLen, bestA, bestB = runLen, runStart, runStart-shift
					}
					runStart, runLen = -1, 0
				}
			}
		}
		if runStart >= 0 && runLen > bestLen {
			bestLen, bestA, bestB = runLen, runStart, runStart-shift
		}
	}
	if float64(bestLen)*fpItemSec < fpMinLen {
		return [2]float64{}, [2]float64{}, false
	}
	dur := float64(bestLen) * fpItemSec
	sa, sb := float64(bestA)*fpItemSec, float64(bestB)*fpItemSec
	return [2]float64{sa, sa + dur}, [2]float64{sb, sb + dur}, true
}
