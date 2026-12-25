// Package catalog 把 bgm / bangumi-data / AniList 的数据同步进库（B1 统一层）。
package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/united-pooh/anicamp/server/internal/netx"
	"github.com/united-pooh/anicamp/server/internal/trace"
)

const (
	BangumiDataURL    = "https://cdn.jsdelivr.net/npm/bangumi-data@0/dist/data.json"
	BangumiDataSource = "bangumi-data"
	bangumiDataTTL    = 24 * time.Hour
)

// BDEntry 是 bangumi-data 里一部作品对外部站点的 ID 映射（D3 / D25）。
type BDEntry struct {
	BgmID     int64
	ZhHans    string
	MikanID   int64
	TmdbID    string // tv/123、tv/123/season/2、movie/123
	MalID     int64
	AnilistID int64
	Begin     string
	End       string
}

type bdFile struct {
	Items []struct {
		Title          string              `json:"title"`
		TitleTranslate map[string][]string `json:"titleTranslate"`
		Begin          string              `json:"begin"`
		End            string              `json:"end"`
		Sites          []struct {
			Site string `json:"site"`
			ID   string `json:"id"`
		} `json:"sites"`
	} `json:"items"`
}

type BangumiData struct {
	hub    *netx.Hub
	status *netx.StatusBoard
	path   string
	URL    string // 默认 BangumiDataURL；测试时换成本地模拟服务

	mu       sync.RWMutex
	byBgm    map[int64]BDEntry
	loadedAt time.Time
}

func NewBangumiData(hub *netx.Hub, status *netx.StatusBoard, cacheDir string) *BangumiData {
	return &BangumiData{hub: hub, status: status, path: filepath.Join(cacheDir, "bangumi-data.json"), URL: BangumiDataURL}
}

// Ensure 保证映射可用：缓存新鲜就读缓存，否则经数据源客户端下载。
// 下载失败时若有旧缓存仍然使用，但会把失败报到状态面板上。
func (b *BangumiData) Ensure(ctx context.Context) error {
	b.mu.RLock()
	fresh := b.byBgm != nil && time.Since(b.loadedAt) < bangumiDataTTL
	b.mu.RUnlock()
	if fresh {
		return nil
	}
	if info, err := os.Stat(b.path); err == nil && time.Since(info.ModTime()) < bangumiDataTTL {
		if err := b.loadFile(info.ModTime()); err == nil {
			return nil
		}
	}
	dlErr := b.download(ctx)
	b.status.Report(BangumiDataSource, b.hub.Proxy().Enabled(), dlErr)
	if dlErr == nil {
		return b.loadFile(time.Now())
	}
	if info, err := os.Stat(b.path); err == nil {
		if err := b.loadFile(info.ModTime()); err == nil {
			return fmt.Errorf("bangumi-data 更新失败，暂用 %s 的缓存：%w", info.ModTime().Format("01-02 15:04"), dlErr)
		}
	}
	return dlErr
}

func (b *BangumiData) download(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.URL, nil)
	if err != nil {
		return err
	}
	resp, err := b.hub.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("bangumi-data：HTTP %d", resp.StatusCode)
	}
	if err := os.MkdirAll(filepath.Dir(b.path), 0o755); err != nil {
		return err
	}
	tmp := b.path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, io.LimitReader(resp.Body, 64<<20)); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, b.path)
}

func (b *BangumiData) loadFile(at time.Time) error {
	_, span := trace.Start(context.Background(), "读取 bangumi-data 缓存")
	defer span.Finish()
	raw, err := os.ReadFile(b.path)
	if err != nil {
		return err
	}
	var f bdFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return fmt.Errorf("bangumi-data 解析失败：%w", err)
	}
	idx := make(map[int64]BDEntry, len(f.Items))
	for _, it := range f.Items {
		var e BDEntry
		for _, s := range it.Sites {
			switch s.Site {
			case "bangumi":
				e.BgmID, _ = strconv.ParseInt(s.ID, 10, 64)
			case "mikan":
				e.MikanID, _ = strconv.ParseInt(s.ID, 10, 64)
			case "tmdb":
				e.TmdbID = strings.TrimSpace(s.ID)
			case "mal":
				e.MalID, _ = strconv.ParseInt(s.ID, 10, 64)
			case "aniList":
				e.AnilistID, _ = strconv.ParseInt(s.ID, 10, 64)
			}
		}
		if e.BgmID == 0 {
			continue
		}
		if zh := it.TitleTranslate["zh-Hans"]; len(zh) > 0 {
			e.ZhHans = strings.TrimSpace(zh[0])
		}
		e.Begin, e.End = it.Begin, it.End
		idx[e.BgmID] = e
	}
	b.mu.Lock()
	b.byBgm = idx
	b.loadedAt = at
	b.mu.Unlock()
	return nil
}

func (b *BangumiData) Get(bgmID int64) (BDEntry, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	e, ok := b.byBgm[bgmID]
	return e, ok
}
