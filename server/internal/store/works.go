package store

import (
	"encoding/json"
	"fmt"
	"strings"
)

type WorkFilter struct {
	Season   string
	Tag      string
	Query    string
	Weekday  int
	Followed bool
	UserID   int64
	Limit    int
}

const workColumns = `w.id, COALESCE(w.series_id,0), COALESCE(s.name,''), w.sort_order,
 w.bgm_subject_id, w.anilist_id, w.title_cn, w.title_orig, w.title_romaji,
 w.cover_url, w.banner_url, w.accent_color, w.year, w.season, w.air_date, w.weekday, w.air_time,
 w.episodes_count, w.summary, w.tags, w.rating, w.popularity,
 w.studio, w.format, w.status, w.subgroup_pref`

const workFrom = `FROM works w LEFT JOIN series s ON s.id = w.series_id`

type rowScanner interface{ Scan(dest ...any) error }

func scanWork(sc rowScanner) (*Work, error) {
	var w Work
	var tags string
	err := sc.Scan(
		&w.ID, &w.SeriesID, &w.SeriesName, &w.SortOrder,
		&w.BgmSubjectID, &w.AnilistID, &w.TitleCN, &w.TitleOrig, &w.TitleRomaji,
		&w.CoverURL, &w.BannerURL, &w.AccentColor, &w.Year, &w.Season, &w.AirDate, &w.Weekday, &w.AirTime,
		&w.EpisodesCount, &w.Summary, &tags, &w.Rating, &w.Popularity,
		&w.Studio, &w.Format, &w.Status, &w.SubgroupPref,
	)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(tags), &w.Tags)
	if w.Tags == nil {
		w.Tags = []string{}
	}
	return &w, nil
}

// UpsertWork 以 anilist_id（>0 时）或 bgm_subject_id 为自然键做插入或更新。
func (s *Store) UpsertWork(w *Work) (int64, error) {
	tags, err := json.Marshal(w.Tags)
	if err != nil {
		return 0, err
	}
	ts := now()

	var existing int64
	switch {
	case w.AnilistID > 0:
		err = s.db.QueryRow(`SELECT id FROM works WHERE anilist_id = ?`, w.AnilistID).Scan(&existing)
	case w.BgmSubjectID > 0:
		err = s.db.QueryRow(`SELECT id FROM works WHERE bgm_subject_id = ?`, w.BgmSubjectID).Scan(&existing)
	default:
		err = s.db.QueryRow(`SELECT id FROM works WHERE title_cn = ? AND year = ?`, w.TitleCN, w.Year).Scan(&existing)
	}
	if err != nil && err != sqlErrNoRows {
		return 0, err
	}

	if existing > 0 {
		_, err = s.db.Exec(`UPDATE works SET
			series_id = COALESCE(NULLIF(?,0), series_id),
			bgm_subject_id = CASE WHEN ?>0 THEN ? ELSE bgm_subject_id END,
			title_cn = ?, title_orig = ?, title_romaji = ?, cover_url = ?, banner_url = ?, accent_color = ?,
			year = ?, season = ?, air_date = ?, weekday = ?, air_time = ?, episodes_count = ?, summary = ?, tags = ?,
			rating = ?, popularity = ?, studio = ?, format = ?, status = ?, updated_at = ?
			WHERE id = ?`,
			w.SeriesID, w.BgmSubjectID, w.BgmSubjectID,
			w.TitleCN, w.TitleOrig, w.TitleRomaji, w.CoverURL, w.BannerURL, w.AccentColor,
			w.Year, w.Season, w.AirDate, w.Weekday, w.AirTime, w.EpisodesCount, w.Summary, string(tags),
			w.Rating, w.Popularity, w.Studio, w.Format, w.Status, ts, existing,
		)
		return existing, err
	}

	res, err := s.db.Exec(`INSERT INTO works
		(series_id, sort_order, bgm_subject_id, anilist_id, title_cn, title_orig, title_romaji,
		 cover_url, banner_url, accent_color, year, season, air_date, weekday, air_time, episodes_count,
		 summary, tags, rating, popularity, studio, format, status, subgroup_pref, created_at, updated_at)
		VALUES (NULLIF(?,0),?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		w.SeriesID, w.SortOrder, w.BgmSubjectID, w.AnilistID, w.TitleCN, w.TitleOrig, w.TitleRomaji,
		w.CoverURL, w.BannerURL, w.AccentColor, w.Year, w.Season, w.AirDate, w.Weekday, w.AirTime, w.EpisodesCount,
		w.Summary, string(tags), w.Rating, w.Popularity, w.Studio, w.Format, w.Status, w.SubgroupPref, ts, ts,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) GetWork(id int64) (*Work, error) {
	row := s.db.QueryRow(`SELECT `+workColumns+` `+workFrom+` WHERE w.id = ?`, id)
	w, err := scanWork(row)
	if err == sqlErrNoRows {
		return nil, ErrNotFound
	}
	return w, err
}

func (s *Store) ListWorks(f WorkFilter) ([]Work, error) {
	var where []string
	var args []any
	if f.Season != "" {
		where = append(where, `w.season = ?`)
		args = append(args, f.Season)
	}
	if f.Weekday > 0 {
		where = append(where, `w.weekday = ?`)
		args = append(args, f.Weekday)
	}
	if f.Query != "" {
		like := "%" + f.Query + "%"
		where = append(where, `(w.title_cn LIKE ? OR w.title_orig LIKE ? OR w.title_romaji LIKE ? OR w.tags LIKE ?)`)
		args = append(args, like, like, like, like)
	}
	if f.Followed {
		where = append(where, `EXISTS (SELECT 1 FROM follows fo WHERE fo.work_id = w.id AND fo.user_id = ?)`)
		args = append(args, f.UserID)
	}
	if f.Tag != "" {
		where = append(where, `EXISTS (SELECT 1 FROM json_each(w.tags) WHERE json_each.value = ?)`)
		args = append(args, f.Tag)
	}

	q := `SELECT ` + workColumns + ` ` + workFrom
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, ` AND `)
	}
	q += ` ORDER BY w.popularity DESC, w.id ASC`
	if f.Limit > 0 {
		q += fmt.Sprintf(` LIMIT %d`, f.Limit)
	}

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Work
	for rows.Next() {
		w, err := scanWork(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *w)
	}
	return out, rows.Err()
}

func (s *Store) SetSubgroupPref(workID int64, subgroup string) error {
	_, err := s.db.Exec(`UPDATE works SET subgroup_pref = ?, updated_at = ? WHERE id = ?`, subgroup, now(), workID)
	return err
}

func (s *Store) SetFollow(userID, workID int64, follow bool) error {
	if follow {
		_, err := s.db.Exec(
			`INSERT INTO follows (user_id, work_id, created_at) VALUES (?,?,?)
			 ON CONFLICT(user_id, work_id) DO NOTHING`, userID, workID, now())
		return err
	}
	_, err := s.db.Exec(`DELETE FROM follows WHERE user_id = ? AND work_id = ?`, userID, workID)
	return err
}

func (s *Store) FollowedWorkIDs(userID int64) (map[int64]bool, error) {
	rows, err := s.db.Query(`SELECT work_id FROM follows WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// ---- 系列（B3）----

func (s *Store) UpsertSeries(name string) (int64, error) {
	var id int64
	err := s.db.QueryRow(`SELECT id FROM series WHERE name = ?`, name).Scan(&id)
	if err == nil {
		return id, nil
	}
	if err != sqlErrNoRows {
		return 0, err
	}
	res, err := s.db.Exec(`INSERT INTO series (name, created_at) VALUES (?,?)`, name, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) GetSeries(id int64) (*Series, error) {
	var sr Series
	err := s.db.QueryRow(`SELECT id, name FROM series WHERE id = ?`, id).Scan(&sr.ID, &sr.Name)
	if err == sqlErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &sr, nil
}

func (s *Store) ListSeries() ([]Series, error) {
	rows, err := s.db.Query(`SELECT id, name FROM series ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Series
	for rows.Next() {
		var sr Series
		if err := rows.Scan(&sr.ID, &sr.Name); err != nil {
			return nil, err
		}
		out = append(out, sr)
	}
	return out, rows.Err()
}

func (s *Store) WorksInSeries(seriesID int64) ([]Work, error) {
	rows, err := s.db.Query(
		`SELECT `+workColumns+` `+workFrom+` WHERE w.series_id = ? ORDER BY w.sort_order, w.year, w.id`, seriesID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Work
	for rows.Next() {
		w, err := scanWork(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *w)
	}
	return out, rows.Err()
}

func (s *Store) AssignSeries(workID, seriesID int64, sortOrder int) error {
	_, err := s.db.Exec(
		`UPDATE works SET series_id = NULLIF(?,0), sort_order = ?, updated_at = ? WHERE id = ?`,
		seriesID, sortOrder, now(), workID)
	return err
}

// ---- 关联条目（B3 自动聚类的输入）----

type Relation struct {
	WorkID        int64  `json:"workId"`
	RelatedWorkID int64  `json:"relatedWorkId"`
	Type          string `json:"type"` // sequel / prequel
}

func (s *Store) UpsertRelation(workID, relatedID int64, relType string) error {
	_, err := s.db.Exec(
		`INSERT INTO work_relations (work_id, related_work_id, relation_type) VALUES (?,?,?)
		 ON CONFLICT DO NOTHING`, workID, relatedID, relType)
	return err
}

func (s *Store) ListRelations() ([]Relation, error) {
	rows, err := s.db.Query(`SELECT work_id, related_work_id, relation_type FROM work_relations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Relation
	for rows.Next() {
		var r Relation
		if err := rows.Scan(&r.WorkID, &r.RelatedWorkID, &r.Type); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---- 作品级统计（列表卡片用）----

type WorkStat struct {
	WorkID             int64   `json:"workId"`
	TotalMain          int     `json:"totalMain"`
	DownloadedMain     int     `json:"downloadedMain"`
	WatchedMain        int     `json:"watchedMain"`
	LastEpisodeID      int64   `json:"lastEpisodeId"`
	LastFileID         int64   `json:"lastFileId"`
	LastPositionSec    float64 `json:"lastPositionSec"`
	LastDurationSec    float64 `json:"lastDurationSec"`
	LastFinished       bool    `json:"lastFinished"`
	LastUpdatedAt      string  `json:"lastUpdatedAt"`
	AiredMain          int     `json:"airedMain"`
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func (s *Store) WorkStats(userID int64, workIDs []int64) (map[int64]WorkStat, error) {
	out := map[int64]WorkStat{}
	if len(workIDs) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(workIDs)+1)
	for _, id := range workIDs {
		args = append(args, id)
	}
	ph := placeholders(len(workIDs))

	// 本篇总数 / 已下载 / 已放送
	q := `SELECT e.work_id,
	   SUM(CASE WHEN e.type = 0 THEN 1 ELSE 0 END),
	   SUM(CASE WHEN e.type = 0 AND EXISTS (SELECT 1 FROM files f WHERE f.episode_id = e.id AND f.role = 'main') THEN 1 ELSE 0 END),
	   SUM(CASE WHEN e.type = 0 AND (e.air_date = '' OR e.air_date <= date('now')) THEN 1 ELSE 0 END)
	  FROM episodes e WHERE e.work_id IN (` + ph + `) GROUP BY e.work_id`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var st WorkStat
		var total, dl, aired int
		if err := rows.Scan(&st.WorkID, &total, &dl, &aired); err != nil {
			rows.Close()
			return nil, err
		}
		st.TotalMain, st.DownloadedMain, st.AiredMain = total, dl, aired
		out[st.WorkID] = st
	}
	rows.Close()

	// 进度：每部作品取最近一条
	pArgs := append([]any{userID}, args...)
	pq := `SELECT p.work_id, p.episode_id, p.file_id, p.position_sec, p.duration_sec, p.finished, p.updated_at
	   FROM progress p WHERE p.user_id = ? AND p.work_id IN (` + ph + `) ORDER BY p.updated_at ASC`
	prows, err := s.db.Query(pq, pArgs...)
	if err != nil {
		return nil, err
	}
	defer prows.Close()
	for prows.Next() {
		var workID, epID, fileID int64
		var pos, dur float64
		var fin int
		var updated string
		if err := prows.Scan(&workID, &epID, &fileID, &pos, &dur, &fin, &updated); err != nil {
			return nil, err
		}
		st := out[workID]
		st.WorkID = workID
		if fin == 1 && epID > 0 {
			st.WatchedMain++
		}
		// ASC 遍历，最后一条即最近
		st.LastEpisodeID, st.LastFileID = epID, fileID
		st.LastPositionSec, st.LastDurationSec = pos, dur
		st.LastFinished = fin == 1
		st.LastUpdatedAt = updated
		out[workID] = st
	}
	return out, prows.Err()
}
