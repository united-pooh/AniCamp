// Package seed 把演示种子数据写进库。
//
// 切片一的元数据来自 AniList 抓取的真实当季番组（本机连不上 bgm.tv），
// 章节表与字幕组候选是按规则合成的演示数据——它们的作用是让主流程能被真实走通，
// 而不是冒充 bgm 的真实章节表。接入 bgm 后由 B1 统一层覆盖。
package seed

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/united-pooh/anicamp/server/internal/store"
)

type Dataset struct {
	Season     string `json:"season"`
	SeasonYear int    `json:"seasonYear"`
	Source     string `json:"source"`
	FetchedAt  string `json:"fetchedAt"`
	Works      []Work `json:"works"`
}

type Work struct {
	AnilistID     int64      `json:"anilistId"`
	TitleCN       string     `json:"titleCn"`
	TitleOrig     string     `json:"titleOrig"`
	TitleRomaji   string     `json:"titleRomaji"`
	CoverURL      string     `json:"coverUrl"`
	BannerURL     string     `json:"bannerUrl"`
	AccentColor   string     `json:"accentColor"`
	Year          int        `json:"year"`
	Season        string     `json:"season"`
	AirDate       string     `json:"airDate"`
	Weekday       int        `json:"weekday"`
	AirTime       string     `json:"airTime"`
	EpisodesCount int        `json:"episodesCount"`
	Summary       string     `json:"summary"`
	Tags          []string   `json:"tags"`
	Rating        float64    `json:"rating"`
	Popularity    int        `json:"popularity"`
	Studio        string     `json:"studio"`
	Format        string     `json:"format"`
	Status        string     `json:"status"`
	Relations     []Relation `json:"relations"`
}

type Relation struct {
	AnilistID int64  `json:"anilistId"`
	Type      string `json:"type"` // sequel / prequel
}

func Load(path string) (*Dataset, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var ds Dataset
	if err := json.Unmarshal(raw, &ds); err != nil {
		return nil, err
	}
	return &ds, nil
}

// Apply 把数据集写进库：作品 → 章节 → 候选版本 → 关联 → 系列聚类。
func Apply(st *store.Store, ds *Dataset) (int, error) {
	ids := map[int64]int64{}
	for _, w := range ds.Works {
		id, err := st.UpsertWork(&store.Work{
			AnilistID: w.AnilistID, TitleCN: w.TitleCN, TitleOrig: w.TitleOrig, TitleRomaji: w.TitleRomaji,
			CoverURL: w.CoverURL, BannerURL: w.BannerURL, AccentColor: w.AccentColor,
			Year: w.Year, Season: w.Season, AirDate: w.AirDate, Weekday: w.Weekday, AirTime: w.AirTime,
			EpisodesCount: w.EpisodesCount, Summary: w.Summary, Tags: w.Tags,
			Rating: w.Rating, Popularity: w.Popularity, Studio: w.Studio, Format: w.Format, Status: w.Status,
		})
		if err != nil {
			return 0, fmt.Errorf("写入作品 %s: %w", w.TitleCN, err)
		}
		ids[w.AnilistID] = id
	}

	for _, w := range ds.Works {
		workID := ids[w.AnilistID]
		for _, e := range buildEpisodes(w) {
			e.WorkID = workID
			epID, err := st.UpsertEpisode(&e)
			if err != nil {
				return 0, fmt.Errorf("写入章节 %s: %w", e.Title, err)
			}
			for _, r := range buildReleases(w, e, epID) {
				if _, err := st.UpsertRelease(&r); err != nil {
					return 0, fmt.Errorf("写入版本: %w", err)
				}
			}
		}
	}

	for _, w := range ds.Works {
		workID := ids[w.AnilistID]
		for _, r := range w.Relations {
			relID, ok := ids[r.AnilistID]
			if !ok || relID == workID {
				continue
			}
			switch r.Type {
			case "sequel":
				_ = st.UpsertRelation(workID, relID, "sequel")
				_ = st.UpsertRelation(relID, workID, "prequel")
			case "prequel":
				_ = st.UpsertRelation(workID, relID, "prequel")
				_ = st.UpsertRelation(relID, workID, "sequel")
			}
		}
	}

	if err := ClusterSeries(st); err != nil {
		return 0, err
	}
	return len(ds.Works), nil
}

func parseDate(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// buildEpisodes 生成正片章节表 + 少量特典（OP/ED/PV）。
func buildEpisodes(w Work) []store.Episode {
	start := parseDate(w.AirDate)
	count := w.EpisodesCount
	if count <= 0 {
		count = 12
	}
	duration := 1420 // 23:40
	if strings.EqualFold(w.Format, "MOVIE") {
		duration = 5400
	}
	var out []store.Episode
	for i := 1; i <= count; i++ {
		air := ""
		if !start.IsZero() {
			air = start.AddDate(0, 0, (i-1)*7).Format("2006-01-02")
		}
		out = append(out, store.Episode{
			Type: store.EpMain, Sort: float64(i), EpNo: float64(i),
			Title: fmt.Sprintf("第 %d 话", i), DurationSec: duration, AirDate: air,
		})
	}
	air := ""
	if !start.IsZero() {
		air = start.Format("2006-01-02")
	}
	out = append(out,
		store.Episode{Type: store.EpOP, Sort: 201, EpNo: 1, Title: "OP01", DurationSec: 90, AirDate: air},
		store.Episode{Type: store.EpED, Sort: 301, EpNo: 1, Title: "ED01", DurationSec: 90, AirDate: air},
		store.Episode{Type: store.EpPV, Sort: 401, EpNo: 1, Title: "PV01", DurationSec: 120, AirDate: air},
	)
	return out
}

var subgroupPool = []struct{ Name, Lang string }{
	{"喵萌奶茶屋", "zh-Hans"},
	{"桜都字幕组", "zh-Hans"},
	{"动漫国字幕组", "zh-Hant"},
	{"幻月字幕组", "zh-Hant"},
	{"Lilith-Raws", "zh-Hans"},
	{"ANi", "zh-Hans"},
}

var sources = []string{"WebDL", "BDRip", "TVRip"}

func hashInt(vals ...int64) int64 {
	h := sha1.New()
	for _, v := range vals {
		fmt.Fprintf(h, "%d|", v)
	}
	sum := h.Sum(nil)
	var n int64
	for i := 0; i < 8; i++ {
		n = n<<8 | int64(sum[i])
	}
	if n < 0 {
		n = -n
	}
	return n
}

// buildReleases 为一集合成若干候选版本（字幕组 × 分辨率 × 编码）。
// 磁链是格式正确但内容虚构的演示值。
func buildReleases(w Work, ep store.Episode, epID int64) []store.Release {
	h := hashInt(w.AnilistID, int64(ep.EpNo*10), int64(ep.Type))
	n := 4
	if ep.Type != store.EpMain {
		n = 2
	}
	published := ""
	if ep.AirDate != "" {
		if t := parseDate(ep.AirDate); !t.IsZero() {
			published = t.AddDate(0, 0, 1).Format("2006-01-02")
		}
	}
	var out []store.Release
	for i := 0; i < n; i++ {
		sg := subgroupPool[(int(h)+i*2)%len(subgroupPool)]
		res := "1080p"
		if i%3 == 2 {
			res = "720p"
		}
		codec := "HEVC-10bit"
		if i%2 == 1 {
			codec = "AVC"
		}
		source := sources[(int(h)+i)%len(sources)]

		base := int64(520 << 20) // 1080p 约 520MB
		if res == "720p" {
			base = int64(230 << 20)
		}
		if ep.Type != store.EpMain {
			base = int64(60 << 20)
		}
		size := int64(float64(base) * (0.8 + float64((h+int64(i)*7919)%40)/100))

		dn := fmt.Sprintf("[%s] %s - %02d [%s][%s]", sg.Name, w.TitleRomaji, int(ep.EpNo), res, codec)
		btih := sha1.Sum([]byte(dn + fmt.Sprint(epID)))
		magnet := fmt.Sprintf("magnet:?xt=urn:btih:%s&dn=%s", hex.EncodeToString(btih[:]), url.QueryEscape(dn))

		out = append(out, store.Release{
			EpisodeID: epID, Subgroup: sg.Name, Lang: sg.Lang, Resolution: res,
			Codec: codec, Source: source, SizeBytes: size, Magnet: magnet,
			PublishedAt: published, IsDefault: i == 0,
		})
	}
	return out
}

var seasonSuffix = regexp.MustCompile(`(?i)\s*(?:(\d{1,2})(?:st|nd|rd|th)\s*season|season\s*\d{1,2}|第\s*\d{1,2}\s*[季期]|\s+\d{1,2})\s*$`)

// SeriesName 从最早一部作品的标题里去掉季数后缀，得到系列名。
func SeriesName(title string) string {
	name := seasonSuffix.ReplaceAllString(strings.TrimSpace(title), "")
	name = strings.TrimSpace(name)
	if name == "" {
		return strings.TrimSpace(title)
	}
	return name
}

// ClusterSeries 按关联条目（续集 + 前传）自动聚类成系列，并按首播时间排序（D13）。
func ClusterSeries(st *store.Store) error {
	rels, err := st.ListRelations()
	if err != nil {
		return err
	}
	parent := map[int64]int64{}
	var find func(int64) int64
	find = func(x int64) int64 {
		p, ok := parent[x]
		if !ok {
			parent[x] = x
			return x
		}
		if p != x {
			parent[x] = find(p)
		}
		return parent[x]
	}
	union := func(a, b int64) {
		ra, rb := find(a), find(b)
		if ra != rb {
			parent[ra] = rb
		}
	}
	for _, r := range rels {
		if r.Type != "sequel" && r.Type != "prequel" {
			continue
		}
		union(r.WorkID, r.RelatedWorkID)
	}

	works, err := st.ListWorks(store.WorkFilter{})
	if err != nil {
		return err
	}
	clusters := map[int64][]store.Work{}
	for _, w := range works {
		if _, ok := parent[w.ID]; !ok {
			continue
		}
		root := find(w.ID)
		clusters[root] = append(clusters[root], w)
	}

	for _, ws := range clusters {
		if len(ws) < 2 {
			continue
		}
		sort.Slice(ws, func(i, j int) bool {
			if ws[i].AirDate != ws[j].AirDate {
				return ws[i].AirDate < ws[j].AirDate
			}
			return ws[i].ID < ws[j].ID
		})
		title := ws[0].TitleRomaji
		if title == "" {
			title = ws[0].TitleCN
		}
		sid, err := st.UpsertSeries(SeriesName(title))
		if err != nil {
			return err
		}
		for i, w := range ws {
			if err := st.AssignSeries(w.ID, sid, i+1); err != nil {
				return err
			}
		}
	}
	return nil
}
