// Command seedfetch 从 AniList 抓取某季番组，生成演示种子数据 seed.json。
//
// 用法：go run ./cmd/seedfetch -season FALL -year 2026 -per 20 -out internal/meta/seed/seed.json
//
// 说明：本机连不上 bgm.tv（见 memory/gotchas.md），所以切片一用 AniList 的真实番组
// 顶替元数据；章节表与字幕组候选由 seed 包按规则合成。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/united-pooh/anicamp/server/internal/meta/anilist"
	"github.com/united-pooh/anicamp/server/internal/meta/seed"
)

var genreZH = map[string]string{
	"Action": "动作", "Adventure": "冒险", "Comedy": "喜剧", "Drama": "剧情",
	"Ecchi": "福利", "Fantasy": "奇幻", "Horror": "恐怖", "Mahou Shoujo": "魔法少女",
	"Mecha": "机战", "Music": "音乐", "Mystery": "悬疑", "Psychological": "心理",
	"Romance": "恋爱", "Sci-Fi": "科幻", "Slice of Life": "日常", "Sports": "运动",
	"Supernatural": "超自然", "Thriller": "惊悚", "Suspense": "悬疑",
}

var htmlTag = regexp.MustCompile(`<[^>]+>`)

func main() {
	season := flag.String("season", "FALL", "AniList 季度：WINTER/SPRING/SUMMER/FALL")
	year := flag.Int("year", 2026, "季度年份")
	per := flag.Int("per", 20, "抓取条数")
	out := flag.String("out", "internal/meta/seed/seed.json", "输出路径")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	client := anilist.New()
	media, err := client.Season(ctx, *season, *year, *per)
	if err != nil {
		log.Fatalf("拉取季度失败：%v", err)
	}
	log.Printf("当季番组 %d 部", len(media))

	have := map[int]bool{}
	for _, m := range media {
		have[m.ID] = true
	}
	var related []int
	for _, m := range media {
		for _, e := range m.Relations.Edges {
			if e.Node.Type != "ANIME" {
				continue
			}
			if e.RelationType != "SEQUEL" && e.RelationType != "PREQUEL" {
				continue
			}
			if !have[e.Node.ID] {
				have[e.Node.ID] = true
				related = append(related, e.Node.ID)
			}
		}
	}
	if len(related) > 0 {
		extra, err := client.ByIDs(ctx, related)
		if err != nil {
			log.Printf("补齐关联条目失败（忽略）：%v", err)
		} else {
			log.Printf("补齐关联条目 %d 部", len(extra))
			media = append(media, extra...)
		}
	}

	ds := seed.Dataset{
		Season: *season, SeasonYear: *year, Source: "AniList GraphQL（演示种子）",
		FetchedAt: time.Now().UTC().Format(time.RFC3339),
	}
	for _, m := range media {
		ds.Works = append(ds.Works, toWork(m))
	}

	raw, err := json.MarshalIndent(ds, "", "  ")
	if err != nil {
		log.Fatalf("序列化失败：%v", err)
	}
	if err := os.WriteFile(*out, raw, 0o644); err != nil {
		log.Fatalf("写文件失败：%v", err)
	}
	fmt.Printf("已写入 %s（%d 部作品，%d 字节）\n", *out, len(ds.Works), len(raw))
}

func toWork(m anilist.Media) seed.Work {
	title := m.Title.English
	if title == "" {
		title = m.Title.Romaji
	}
	airDate := ""
	if m.StartDate.Year > 0 {
		airDate = fmt.Sprintf("%04d-%02d-%02d", m.StartDate.Year, m.StartDate.Month, m.StartDate.Day)
	}
	weekday := 0
	if t, err := time.Parse("2006-01-02", airDate); err == nil {
		wd := int(t.Weekday())
		if wd == 0 {
			wd = 7
		}
		weekday = wd
	}

	eps := m.Episodes
	if eps <= 0 {
		eps = 12 // 集数未知的长篇，按 12 话占位
	}

	var tags []string
	for _, g := range m.Genres {
		if zh, ok := genreZH[g]; ok {
			tags = append(tags, zh)
		} else {
			tags = append(tags, g)
		}
	}

	studio := ""
	if len(m.Studios.Nodes) > 0 {
		studio = m.Studios.Nodes[0].Name
	}

	summary := strings.TrimSpace(htmlTag.ReplaceAllString(m.Description, ""))
	summary = strings.ReplaceAll(summary, "\n\n\n", "\n\n")

	w := seed.Work{
		AnilistID: int64(m.ID), TitleCN: title, TitleOrig: m.Title.Native, TitleRomaji: m.Title.Romaji,
		CoverURL: m.CoverImage.ExtraLarge, BannerURL: m.BannerImage, AccentColor: m.CoverImage.Color,
		Year: m.SeasonYear, Season: m.Season, AirDate: airDate, Weekday: weekday,
		EpisodesCount: eps, Summary: summary, Tags: tags,
		Rating: float64(m.AverageScore) / 10, Popularity: m.Popularity,
		Studio: studio, Format: m.Format, Status: m.Status,
	}
	if w.Year == 0 && m.StartDate.Year > 0 {
		w.Year = m.StartDate.Year
	}
	if w.CoverURL == "" {
		w.CoverURL = m.CoverImage.Large
	}
	for _, e := range m.Relations.Edges {
		if e.Node.Type != "ANIME" {
			continue
		}
		switch e.RelationType {
		case "SEQUEL":
			w.Relations = append(w.Relations, seed.Relation{AnilistID: int64(e.Node.ID), Type: "sequel"})
		case "PREQUEL":
			w.Relations = append(w.Relations, seed.Relation{AnilistID: int64(e.Node.ID), Type: "prequel"})
		}
	}
	return w
}
