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
	if !has[store.SkipFingerprint] && m.fpcalc != "" && m.ffmpeg != "" {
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

// ---- 本地音频指纹检测：同作品同字幕组两集比对重复片段 ----

const (
	fpWindow  = 360.0 // 片头在前 6 分钟、片尾在后 6 分钟里找
	fpItemSec = 0.1238
	fpMinLen  = 15.0 // 至少 15 秒的重复才算 OP / ED
)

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
	sibs, err := m.st.SiblingFiles(fileID)
	if err != nil || len(sibs) == 0 {
		return err
	}
	pathA, durA, err := m.fileInfo(ctx, fileID)
	if err != nil {
		return err
	}
	for _, sib := range sibs {
		pathB, durB, err := m.fileInfo(ctx, sib.ID)
		if err != nil {
			continue
		}
		found := false
		for _, kind := range []string{"op", "ed"} {
			startA, startB := 0.0, 0.0
			if kind == "ed" {
				startA, startB = math.Max(0, durA-fpWindow), math.Max(0, durB-fpWindow)
			}
			fa, err := m.fingerprint(ctx, pathA, startA)
			if err != nil {
				return err
			}
			fb, err := m.fingerprint(ctx, pathB, startB)
			if err != nil {
				continue
			}
			segA, segB, ok := CommonSegment(fa, fb)
			if !ok {
				continue
			}
			found = true
			_ = m.st.UpsertSkip(store.SkipSegment{FileID: fileID, Kind: kind, StartSec: startA + segA[0], EndSec: startA + segA[1], Source: store.SkipFingerprint})
			_ = m.st.UpsertSkip(store.SkipSegment{FileID: sib.ID, Kind: kind, StartSec: startB + segB[0], EndSec: startB + segB[1], Source: store.SkipFingerprint})
		}
		if found {
			return nil
		}
	}
	return nil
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
func (m *Service) fingerprint(ctx context.Context, src string, start float64) ([]uint32, error) {
	tmp, err := os.CreateTemp("", "anicamp-fp-*.wav")
	if err != nil {
		return nil, err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	cut := exec.CommandContext(ctx, m.ffmpeg, "-v", "error", "-ss", strconv.FormatFloat(start, 'f', 2, 64), "-i", src,
		"-t", strconv.FormatFloat(fpWindow, 'f', 0, 64), "-vn", "-ac", "1", "-ar", "11025", "-y", tmp.Name())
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
