package store

import "fmt"

// 缺什么：给 MCP 列待办用。
const (
	GapEpisodeTitle   = "episode_title"
	GapEpisodeSummary = "episode_summary"
	GapWorkSummary    = "work_summary"
	GapMikan          = "mikan_pending"
	GapTmdb           = "tmdb"
)

type Gap struct {
	WorkID    int64
	Work      string
	EpisodeID int64 // 缺的是作品上的内容时为 0
	Episode   string
	TitleOrig string
	AirDate   string
}

// ListGaps 列出缺某一项的作品或剧集；workID = 0 表示整个库。total 是不分页的总数。
func (s *Store) ListGaps(kind string, workID int64, offset, limit int) (items []Gap, total int, err error) {
	where, ok := map[string]string{
		GapEpisodeTitle:   `COALESCE(NULLIF(e.title_override,''), e.title) = ''`,
		GapEpisodeSummary: `COALESCE(NULLIF(e.summary_override,''), e.summary) = ''`,
		GapWorkSummary:    `COALESCE(NULLIF(w.summary_override,''), w.summary) = ''`,
		GapMikan:          `w.source_state = 'pending'`,
		GapTmdb:           `w.tmdb_id = ''`,
	}[kind]
	if !ok {
		return nil, 0, fmt.Errorf("不认识的缺口：%s", kind)
	}
	episodes := kind == GapEpisodeTitle || kind == GapEpisodeSummary
	cols, from, order := `w.id, COALESCE(NULLIF(w.title_override,''), w.title_cn), 0, 0, 0, w.title_orig, w.air_date`, `works w`, `w.id`
	if episodes {
		cols = `w.id, COALESCE(NULLIF(w.title_override,''), w.title_cn), e.id, e.type, e.ep_no, e.title_orig, e.air_date`
		from = `episodes e JOIN works w ON w.id = e.work_id`
		where += fmt.Sprintf(` AND e.type IN (%d, %d)`, EpMain, EpSP)
		order = `w.id, e.type, e.sort`
	}
	where = ` FROM ` + from + ` WHERE ` + where + ` AND w.removed_at = '' AND (? = 0 OR w.id = ?)`
	if err := s.db.QueryRow(`SELECT COUNT(*)`+where, workID, workID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(`SELECT `+cols+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`, workID, workID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items = []Gap{}
	for rows.Next() {
		var g Gap
		var typ int
		var no float64
		if err := rows.Scan(&g.WorkID, &g.Work, &g.EpisodeID, &typ, &no, &g.TitleOrig, &g.AirDate); err != nil {
			return nil, 0, err
		}
		if episodes {
			g.Episode = EpisodeName(typ, no)
		}
		items = append(items, g)
	}
	return items, total, rows.Err()
}
