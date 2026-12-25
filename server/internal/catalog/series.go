package catalog

import (
	"context"
	"regexp"
	"sort"
	"strings"

	"github.com/united-pooh/anicamp/server/internal/store"
	"github.com/united-pooh/anicamp/server/internal/trace"
)

var seasonSuffixes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\s*\d{1,2}(?:st|nd|rd|th)\s*season$`),
	regexp.MustCompile(`(?i)\s*season\s*\d{1,2}$`),
	regexp.MustCompile(`\s*第\s*[\d一二三四五六七八九十]{1,3}\s*[季期部]$`),
	regexp.MustCompile(`\s*第?\s*\d+\s*部分$`),
	regexp.MustCompile(`(?i)\s+(?:part|cour)\s*\d+$`),
	regexp.MustCompile(`[\s　]+(?:\d{1,2}|II|III|IV|V|Ⅱ|Ⅲ|Ⅳ|Ⅴ)$`),
}

// SeriesName 从最早一部作品的中文名里去掉季数后缀，得到系列名（D24：目录用中文主名）。
func SeriesName(title string) string {
	name := strings.TrimSpace(title)
	for changed := true; changed; {
		changed = false
		for _, re := range seasonSuffixes {
			next := strings.TrimSpace(re.ReplaceAllString(name, ""))
			if next != name && next != "" {
				name, changed = next, true
			}
		}
	}
	if name == "" {
		return strings.TrimSpace(title)
	}
	return name
}

// ClusterSeries 按关联条目（续集 + 前传）自动聚类成系列，并按首播时间排序（D13）。
// 已经手动编辑过的系列（B3）不会被重新聚类覆盖。
func ClusterSeries(st *store.Store) error {
	_, span := trace.Start(context.Background(), "整理系列")
	defer span.Finish()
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
	locked, err := st.LockedSeriesIDs()
	if err != nil {
		return err
	}
	clusters := map[int64][]store.Work{}
	for _, w := range works {
		if _, ok := parent[w.ID]; !ok {
			continue
		}
		if locked[w.SeriesID] {
			continue
		}
		root := find(w.ID)
		clusters[root] = append(clusters[root], w)
	}

	return st.Batch(func(st *store.Store) error {
		for _, ws := range clusters {
			if len(ws) < 2 {
				continue
			}
			sort.Slice(ws, func(i, j int) bool {
				if ws[i].AirDate != ws[j].AirDate {
					if ws[i].AirDate == "" {
						return false
					}
					if ws[j].AirDate == "" {
						return true
					}
					return ws[i].AirDate < ws[j].AirDate
				}
				return ws[i].ID < ws[j].ID
			})
			// 已有系列的沿用（目录名不变，D7：归档路径创建时定死）。
			var sid int64
			for _, w := range ws {
				if w.SeriesID > 0 {
					sid = w.SeriesID
					break
				}
			}
			if sid == 0 {
				if sid, err = st.UpsertSeries(SeriesName(ws[0].TitleAuto)); err != nil {
					return err
				}
			}
			for i, w := range ws {
				if err := st.AssignSeries(w.ID, sid, i+1); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
