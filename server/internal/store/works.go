package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type WorkFilter struct {
	Season     string
	Tag        string
	Query      string
	Weekday    int
	Airing     bool
	Collection string // 收藏状态筛选（D26）
	Favorite   bool
	UserID     int64
	Limit      int
	Removed    bool   // 移出媒体库的也要
	Mine       bool   // 只要自己的：加过、收藏过、下载过或看过的
	OrderBy    string // "" 热度 / "air" 放送时间
}

const workColumns = `w.id, COALESCE(w.series_id,0), COALESCE(s.name,''), w.sort_order,
 w.bgm_subject_id, w.anilist_id, w.title_cn, w.title_orig, w.title_romaji,
 w.cover_url, w.banner_url, w.cover_custom, w.banner_custom, w.accent_color, w.year, w.season, w.air_date, w.weekday, w.air_time,
 w.episodes_count, COALESCE(NULLIF(w.summary_override,''), w.summary), w.tags, w.rating, w.popularity,
 w.studio, w.format, w.status, w.subgroup_pref,
 w.title_override, w.mikan_id, w.tmdb_id, w.mal_id, w.air_end, w.auto_download, w.exclude_json,
 w.source_state, w.source_candidates, w.source_error, w.releases_at, w.synced_at, w.episodes_at,
 w.auto_ep_from, w.auto_ep_to, w.removed_at <> ''`

const workFrom = `FROM works w LEFT JOIN series s ON s.id = w.series_id`

type rowScanner interface{ Scan(dest ...any) error }

func scanWork(sc rowScanner) (*Work, error) {
	var w Work
	var tags, excludes, candidates string
	var auto int
	err := sc.Scan(
		&w.ID, &w.SeriesID, &w.SeriesName, &w.SortOrder,
		&w.BgmSubjectID, &w.AnilistID, &w.TitleCN, &w.TitleOrig, &w.TitleRomaji,
		&w.CoverURL, &w.BannerURL, &w.CoverCustom, &w.BannerCustom, &w.AccentColor, &w.Year, &w.Season, &w.AirDate, &w.Weekday, &w.AirTime,
		&w.EpisodesCount, &w.Summary, &tags, &w.Rating, &w.Popularity,
		&w.Studio, &w.Format, &w.Status, &w.SubgroupPref,
		&w.TitleOverride, &w.MikanID, &w.TmdbID, &w.MalID, &w.AirEnd, &auto, &excludes,
		&w.SourceState, &candidates, &w.SourceError, &w.ReleasesAt, &w.SyncedAt, &w.EpisodesAt,
		&w.AutoEpFrom, &w.AutoEpTo, &w.Removed,
	)
	if err != nil {
		return nil, err
	}
	w.AutoDownload = auto == 1
	w.TitleAuto = w.TitleCN
	if w.TitleOverride != "" {
		w.TitleCN = w.TitleOverride
	}
	_ = json.Unmarshal([]byte(tags), &w.Tags)
	if w.Tags == nil {
		w.Tags = []string{}
	}
	_ = json.Unmarshal([]byte(excludes), &w.Excludes)
	if w.Excludes == nil {
		w.Excludes = []string{}
	}
	_ = json.Unmarshal([]byte(candidates), &w.SourceCandidates)
	if w.SourceCandidates == nil {
		w.SourceCandidates = []SourceCandidate{}
	}
	return &w, nil
}

// UpsertWork 以 bgm_subject_id（>0 时）或 anilist_id 为自然键做插入或更新。
// 只更新元数据字段；用户侧的字段（改名、偏好、自动下载、下载源对应）不动。
func (s *Store) UpsertWork(w *Work) (int64, error) {
	tags, err := json.Marshal(w.Tags)
	if err != nil {
		return 0, err
	}
	ts := now()

	var existing int64
	switch {
	case w.BgmSubjectID > 0:
		into, err := s.mergedWork(w.BgmSubjectID)
		if err != nil || into > 0 { // 已经并到别的作品上，那部有自己的资料
			return into, err
		}
		err = s.db.QueryRow(`SELECT id FROM works WHERE bgm_subject_id = ?`, w.BgmSubjectID).Scan(&existing)
	case w.AnilistID > 0:
		err = s.db.QueryRow(`SELECT id FROM works WHERE anilist_id = ?`, w.AnilistID).Scan(&existing)
	default:
		err = s.db.QueryRow(`SELECT id FROM works WHERE title_cn = ? AND year = ?`, w.TitleCN, w.Year).Scan(&existing)
	}
	if err != nil && err != sqlErrNoRows {
		return 0, err
	}
	anilist := w.AnilistID
	if anilist > 0 && w.BgmSubjectID > 0 { // 分两季放的，bgm 是两部、AniList 只有一部：编号归先来的
		var taken bool
		if err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM works WHERE anilist_id = ? AND id <> ?)`, anilist, existing).Scan(&taken); err != nil {
			return 0, err
		}
		if taken {
			anilist = 0
		}
	}

	if existing > 0 {
		_, err = s.db.Exec(`UPDATE works SET
			anilist_id = CASE WHEN ?>0 THEN ? ELSE anilist_id END,
			title_cn = ?, title_orig = ?, title_romaji = ?, cover_url = ?,
			banner_url = CASE WHEN ? <> '' THEN ? ELSE banner_url END,
			accent_color = CASE WHEN ? <> '' THEN ? ELSE accent_color END,
			year = ?, season = ?, air_date = ?, weekday = ?,
			air_time = CASE WHEN ? <> '' THEN ? ELSE air_time END,
			episodes_count = ?, summary = ?, tags = ?,
			rating = ?, popularity = ?, studio = ?, format = ?, status = ?,
			mikan_id = CASE WHEN ?>0 AND mikan_id = 0 THEN ? ELSE mikan_id END,
			tmdb_id = CASE WHEN ? <> '' THEN ? ELSE tmdb_id END,
			mal_id = CASE WHEN ?>0 THEN ? ELSE mal_id END,
			air_end = ?, synced_at = ?, updated_at = ?
			WHERE id = ?`,
			anilist, anilist,
			w.TitleCN, w.TitleOrig, w.TitleRomaji, w.CoverURL,
			w.BannerURL, w.BannerURL,
			w.AccentColor, w.AccentColor,
			w.Year, w.Season, w.AirDate, w.Weekday,
			w.AirTime, w.AirTime,
			w.EpisodesCount, w.Summary, string(tags),
			w.Rating, w.Popularity, w.Studio, w.Format, w.Status,
			w.MikanID, w.MikanID,
			w.TmdbID, w.TmdbID,
			w.MalID, w.MalID,
			w.AirEnd, ts, ts, existing,
		)
		return existing, err
	}

	res, err := s.db.Exec(`INSERT INTO works
		(series_id, sort_order, bgm_subject_id, anilist_id, title_cn, title_orig, title_romaji,
		 cover_url, banner_url, accent_color, year, season, air_date, weekday, air_time, episodes_count,
		 summary, tags, rating, popularity, studio, format, status, subgroup_pref,
		 mikan_id, tmdb_id, mal_id, air_end, synced_at, created_at, updated_at)
		VALUES (NULLIF(?,0),?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		w.SeriesID, w.SortOrder, w.BgmSubjectID, anilist, w.TitleCN, w.TitleOrig, w.TitleRomaji,
		w.CoverURL, w.BannerURL, w.AccentColor, w.Year, w.Season, w.AirDate, w.Weekday, w.AirTime, w.EpisodesCount,
		w.Summary, string(tags), w.Rating, w.Popularity, w.Studio, w.Format, w.Status, w.SubgroupPref,
		w.MikanID, w.TmdbID, w.MalID, w.AirEnd, ts, ts, ts,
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

// WorkByBgm 按 bgm 条目找作品：合并掉的找到并入的那部，移出媒体库的也找得到（Removed）。
func (s *Store) WorkByBgm(bgmID int64) (*Work, error) {
	into, err := s.mergedWork(bgmID)
	if err != nil {
		return nil, err
	}
	if into > 0 {
		return s.GetWork(into)
	}
	row := s.db.QueryRow(`SELECT `+workColumns+` `+workFrom+` WHERE w.bgm_subject_id = ?`, bgmID)
	w, err := scanWork(row)
	if err == sqlErrNoRows {
		return nil, ErrNotFound
	}
	return w, err
}

// WorkByMikan 找已经对应到这个蜜柑番剧的作品。
func (s *Store) WorkByMikan(mikanID int64) (*Work, error) {
	row := s.db.QueryRow(`SELECT `+workColumns+` `+workFrom+` WHERE w.mikan_id = ? ORDER BY w.removed_at <> '', w.id LIMIT 1`, mikanID)
	w, err := scanWork(row)
	if err == sqlErrNoRows {
		return nil, ErrNotFound
	}
	return w, err
}

func (s *Store) ListWorks(f WorkFilter) ([]Work, error) {
	var where []string
	var args []any
	if !f.Removed {
		where = append(where, `w.removed_at = ''`)
	}
	if f.Season != "" {
		where = append(where, `w.season = ?`)
		args = append(args, f.Season)
	}
	if f.Weekday > 0 {
		where = append(where, `w.weekday = ?`)
		args = append(args, f.Weekday)
	}
	if f.Airing {
		where = append(where, `w.status = 'RELEASING'`)
	}
	if f.Query != "" {
		like := "%" + f.Query + "%"
		where = append(where, `(w.title_cn LIKE ? OR w.title_override LIKE ? OR w.title_orig LIKE ? OR w.title_romaji LIKE ? OR w.tags LIKE ? OR COALESCE(s.name,'') LIKE ?)`)
		args = append(args, like, like, like, like, like, like)
	}
	if f.Collection != "" {
		where = append(where, `EXISTS (SELECT 1 FROM collections c WHERE c.work_id = w.id AND c.user_id = ? AND c.status = ?)`)
		args = append(args, f.UserID, f.Collection)
	}
	if f.Favorite {
		where = append(where, `EXISTS (SELECT 1 FROM collections c WHERE c.work_id = w.id AND c.user_id = ? AND c.favorite = 1)`)
		args = append(args, f.UserID)
	}
	if f.Mine {
		where = append(where, `(w.added_at <> ''
			OR EXISTS (SELECT 1 FROM collections c WHERE c.work_id = w.id AND c.user_id = ? AND (c.status <> '' OR c.favorite = 1))
			OR EXISTS (SELECT 1 FROM progress p WHERE p.work_id = w.id AND p.user_id = ?)
			OR EXISTS (SELECT 1 FROM files f WHERE f.work_id = w.id)
			OR EXISTS (SELECT 1 FROM tasks t WHERE t.work_id = w.id))`)
		args = append(args, f.UserID, f.UserID)
	}
	if f.Tag != "" {
		where = append(where, `EXISTS (SELECT 1 FROM json_each(w.tags) WHERE json_each.value = ?)`)
		args = append(args, f.Tag)
	}

	q := `SELECT ` + workColumns + ` ` + workFrom
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, ` AND `)
	}
	switch f.OrderBy {
	case "air":
		q += ` ORDER BY w.weekday, CASE WHEN w.air_time = '' THEN '99:99' ELSE w.air_time END, w.popularity DESC, w.id`
	default:
		q += ` ORDER BY w.popularity DESC, w.id ASC`
	}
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

// WorkPrefs 是作品级的用户设置：改名（B2）、自动下载与排除词（D27 / D5）。
type WorkPrefs struct {
	TitleOverride *string   `json:"titleOverride"`
	AutoDownload  *bool     `json:"autoDownload"`
	AutoEpFrom    *float64  `json:"autoEpFrom"`
	AutoEpTo      *float64  `json:"autoEpTo"`
	Excludes      *[]string `json:"excludes"`
	SubgroupPref  *string   `json:"subgroupPref"`
}

func (s *Store) UpdateWorkPrefs(workID int64, p WorkPrefs) error {
	if p.TitleOverride != nil {
		if _, err := s.db.Exec(`UPDATE works SET title_override = ?, updated_at = ? WHERE id = ?`,
			strings.TrimSpace(*p.TitleOverride), now(), workID); err != nil {
			return err
		}
	}
	if p.AutoDownload != nil {
		if _, err := s.db.Exec(`UPDATE works SET auto_download = ?, updated_at = ? WHERE id = ?`,
			boolInt(*p.AutoDownload), now(), workID); err != nil {
			return err
		}
	}
	if p.AutoEpFrom != nil || p.AutoEpTo != nil {
		w, err := s.GetWork(workID)
		if err != nil {
			return err
		}
		from, to := w.AutoEpFrom, w.AutoEpTo
		if p.AutoEpFrom != nil {
			from = *p.AutoEpFrom
		}
		if p.AutoEpTo != nil {
			to = *p.AutoEpTo
		}
		if from < 0 || to < 0 || (to > 0 && from > to) {
			return fmt.Errorf("集数区间无效：起始集不能大于结束集")
		}
		if _, err := s.db.Exec(`UPDATE works SET auto_ep_from = ?, auto_ep_to = ?, updated_at = ? WHERE id = ?`,
			from, to, now(), workID); err != nil {
			return err
		}
	}
	if p.Excludes != nil {
		clean := []string{}
		for _, e := range *p.Excludes {
			if e = strings.TrimSpace(e); e != "" {
				clean = append(clean, e)
			}
		}
		if _, err := s.db.Exec(`UPDATE works SET exclude_json = ?, updated_at = ? WHERE id = ?`,
			marshalJSON(clean), now(), workID); err != nil {
			return err
		}
	}
	if p.SubgroupPref != nil {
		if err := s.SetSubgroupPref(workID, strings.TrimSpace(*p.SubgroupPref)); err != nil {
			return err
		}
	}
	return nil
}

// SetWorkSource 记录作品与蜜柑番剧的对应结果（D25）。
func (s *Store) SetWorkSource(workID, mikanID int64, state string, candidates []SourceCandidate, errMsg string) error {
	if candidates == nil {
		candidates = []SourceCandidate{}
	}
	_, err := s.db.Exec(`UPDATE works SET mikan_id = ?, source_state = ?, source_candidates = ?, source_error = ?, updated_at = ? WHERE id = ?`,
		mikanID, state, marshalJSON(candidates), errMsg, now(), workID)
	return err
}

func (s *Store) TouchReleases(workID int64, errMsg string) error {
	_, err := s.db.Exec(`UPDATE works SET releases_at = ?, source_error = ? WHERE id = ?`, now(), errMsg, workID)
	return err
}

func (s *Store) TouchEpisodes(workID int64) error {
	_, err := s.db.Exec(`UPDATE works SET episodes_at = ? WHERE id = ?`, now(), workID)
	return err
}

func (s *Store) SetAirTime(workID int64, airTime string) error {
	_, err := s.db.Exec(`UPDATE works SET air_time = ? WHERE id = ?`, airTime, workID)
	return err
}

func (s *Store) SetBanner(workID int64, banner string) error {
	_, err := s.db.Exec(`UPDATE works SET banner_url = ? WHERE id = ?`, banner, workID)
	return err
}

// RemoveWork 把作品移出媒体库：哪里都不再出现，进度、收藏和视频的记录都留着。
func (s *Store) RemoveWork(id int64) error {
	_, err := s.db.Exec(`UPDATE works SET removed_at = ? WHERE id = ?`, now(), id)
	return err
}

func (s *Store) RestoreWork(id int64) error {
	_, err := s.db.Exec(`UPDATE works SET removed_at = '' WHERE id = ?`, id)
	return err
}

// AddWork 记下这部番是用户自己加进媒体库的；以前移出过的也回来。
func (s *Store) AddWork(id int64) error {
	_, err := s.db.Exec(`UPDATE works SET removed_at = '', added_at = ? WHERE id = ?`, now(), id)
	return err
}

// DeleteWork 彻底删掉作品及其章节、版本、任务、索引、进度（外键级联）。
func (s *Store) DeleteWork(id int64) error {
	_, err := s.db.Exec(`DELETE FROM works WHERE id = ?`, id)
	return err
}

// ---- 收藏状态与最爱（D26）----

type CollectionState struct {
	Status   string `json:"status"`
	Favorite bool   `json:"favorite"`
}

func (s *Store) Collections(userID int64) (map[int64]CollectionState, error) {
	rows, err := s.db.Query(`SELECT work_id, status, favorite FROM collections WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]CollectionState{}
	for rows.Next() {
		var id int64
		var c CollectionState
		var fav int
		if err := rows.Scan(&id, &c.Status, &fav); err != nil {
			return nil, err
		}
		c.Favorite = fav == 1
		out[id] = c
	}
	return out, rows.Err()
}

func (s *Store) Collection(userID, workID int64) (CollectionState, error) {
	var c CollectionState
	var fav int
	err := s.db.QueryRow(`SELECT status, favorite FROM collections WHERE user_id = ? AND work_id = ?`, userID, workID).
		Scan(&c.Status, &fav)
	if err == sqlErrNoRows {
		return CollectionState{}, nil
	}
	c.Favorite = fav == 1
	return c, err
}

func (s *Store) SetCollectionStatus(userID, workID int64, status string) error {
	if !ValidCollection(status) {
		return fmt.Errorf("未知的收藏状态：%s", status)
	}
	_, err := s.db.Exec(
		`INSERT INTO collections (user_id, work_id, status, favorite, updated_at) VALUES (?,?,?,0,?)
		 ON CONFLICT(user_id, work_id) DO UPDATE SET status = excluded.status, updated_at = excluded.updated_at`,
		userID, workID, status, now())
	return err
}

func (s *Store) SetFavorite(userID, workID int64, fav bool) error {
	_, err := s.db.Exec(
		`INSERT INTO collections (user_id, work_id, status, favorite, updated_at) VALUES (?,?,'',?,?)
		 ON CONFLICT(user_id, work_id) DO UPDATE SET favorite = excluded.favorite, updated_at = excluded.updated_at`,
		userID, workID, boolInt(fav), now())
	return err
}

// DoingWorkIDs 返回所有用户里状态为「在看」的作品（更新检测的轮询范围，D27）。
func (s *Store) DoingWorkIDs() ([]int64, error) {
	rows, err := s.db.Query(`SELECT DISTINCT work_id FROM collections WHERE status = 'doing'
		AND work_id IN (SELECT id FROM works WHERE removed_at = '')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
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
	var locked int
	err := s.db.QueryRow(`SELECT id, name, locked FROM series WHERE id = ?`, id).Scan(&sr.ID, &sr.Name, &locked)
	if err == sqlErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sr.Locked = locked == 1
	return &sr, nil
}

func (s *Store) ListSeries() ([]Series, error) {
	rows, err := s.db.Query(`SELECT id, name, locked FROM series ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Series
	for rows.Next() {
		var sr Series
		var locked int
		if err := rows.Scan(&sr.ID, &sr.Name, &locked); err != nil {
			return nil, err
		}
		sr.Locked = locked == 1
		out = append(out, sr)
	}
	return out, rows.Err()
}

func (s *Store) CreateSeries(name string) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO series (name, created_at) VALUES (?,?)`, name, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// RestoreSeries 按原编号重建已经删掉的系列；还在的不动。
func (s *Store) RestoreSeries(id int64, name string) error {
	_, err := s.db.Exec(`INSERT INTO series (id, name, created_at) VALUES (?,?,?) ON CONFLICT(id) DO NOTHING`, id, name, now())
	return err
}

func (s *Store) RenameSeries(id int64, name string) error {
	_, err := s.db.Exec(`UPDATE series SET name = ? WHERE id = ?`, name, id)
	return err
}

func (s *Store) LockSeries(id int64) error {
	_, err := s.db.Exec(`UPDATE series SET locked = 1 WHERE id = ?`, id)
	return err
}

// MergeSeries 把 from 系列的作品并到 into 后面，并删掉 from。
func (s *Store) MergeSeries(from, into int64) error {
	var maxOrder int
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(sort_order),0) FROM works WHERE series_id = ?`, into).Scan(&maxOrder)
	if _, err := s.db.Exec(`UPDATE works SET series_id = ?, sort_order = sort_order + ? WHERE series_id = ?`, into, maxOrder, from); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM series WHERE id = ?`, from)
	return err
}

func (s *Store) WorksInSeries(seriesID int64) ([]Work, error) {
	rows, err := s.db.Query(
		`SELECT `+workColumns+` `+workFrom+` WHERE w.series_id = ? AND w.removed_at = '' ORDER BY w.sort_order, w.year, w.id`, seriesID)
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
	WorkID          int64   `json:"workId"`
	TotalMain       int     `json:"totalMain"`
	DownloadedMain  int     `json:"downloadedMain"`
	WatchedMain     int     `json:"watchedMain"`
	LastEpisodeID   int64   `json:"lastEpisodeId"`
	LastFileID      int64   `json:"lastFileId"`
	LastPositionSec float64 `json:"lastPositionSec"`
	LastDurationSec float64 `json:"lastDurationSec"`
	LastFinished    bool    `json:"lastFinished"`
	LastUpdatedAt   string  `json:"lastUpdatedAt"`
	AiredMain       int     `json:"airedMain"`
	LatestAiredEp   float64 `json:"latestAiredEp"`   // 「更新至第 N 话」
	LatestWatchedEp float64 `json:"latestWatchedEp"` // 「看到第 N 话」
	NextAirAt       string  `json:"nextAirAt"`       // 下一集精确放送时刻（有 AniList 数据时）
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// AiredSQL 是「这一集已播出」的 SQL 条件（D27）：有精确时刻按时刻；只有日期时按日本时间当天结束算。
// 需要两个参数：当前 UTC 时刻（RFC3339）与日本时间的今天（YYYY-MM-DD）。
const AiredSQL = `((e.air_at <> '' AND e.air_at <= ?) OR (e.air_at = '' AND e.air_date <> '' AND e.air_date < ?))`

// AiredArgs 返回 AiredSQL 需要的两个参数。
func AiredArgs(at time.Time) []any {
	jst := time.FixedZone("JST", 9*3600)
	return []any{at.UTC().Format(time.RFC3339), at.In(jst).Format("2006-01-02")}
}

func (s *Store) WorkStats(userID int64, workIDs []int64) (map[int64]WorkStat, error) {
	out := map[int64]WorkStat{}
	if len(workIDs) == 0 {
		return out, nil
	}
	ids := make([]any, 0, len(workIDs))
	for _, id := range workIDs {
		ids = append(ids, id)
	}
	ph := placeholders(len(workIDs))
	nowArgs := AiredArgs(time.Now())

	q := `SELECT e.work_id,
	   SUM(CASE WHEN e.type = 0 THEN 1 ELSE 0 END),
	   SUM(CASE WHEN e.type = 0 AND EXISTS (SELECT 1 FROM files f WHERE f.episode_id = e.id AND f.role = 'main') THEN 1 ELSE 0 END),
	   SUM(CASE WHEN e.type = 0 AND ` + AiredSQL + ` THEN 1 ELSE 0 END),
	   COALESCE(MAX(CASE WHEN e.type = 0 AND ` + AiredSQL + ` THEN e.ep_no END), 0),
	   COALESCE(MIN(CASE WHEN e.type = 0 AND e.air_at > ? THEN e.air_at END), '')
	  FROM episodes e WHERE e.work_id IN (` + ph + `) GROUP BY e.work_id`
	args := append(append(append(append([]any{}, nowArgs...), nowArgs...), nowArgs[0]), ids...)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var st WorkStat
		if err := rows.Scan(&st.WorkID, &st.TotalMain, &st.DownloadedMain, &st.AiredMain, &st.LatestAiredEp, &st.NextAirAt); err != nil {
			rows.Close()
			return nil, err
		}
		out[st.WorkID] = st
	}
	rows.Close()

	// 进度：每部作品取最近一条；已看完的正片计数并记最大集号。
	pArgs := append([]any{userID}, ids...)
	pq := `SELECT p.work_id, p.episode_id, p.file_id, p.position_sec, p.duration_sec, p.finished, p.updated_at,
	          COALESCE(e.type, -1), COALESCE(e.ep_no, 0)
	   FROM progress p LEFT JOIN episodes e ON e.id = p.episode_id
	   WHERE p.user_id = ? AND p.work_id IN (` + ph + `) ORDER BY p.updated_at ASC`
	prows, err := s.db.Query(pq, pArgs...)
	if err != nil {
		return nil, err
	}
	defer prows.Close()
	for prows.Next() {
		var workID, epID, fileID int64
		var pos, dur, epNo float64
		var fin, typ int
		var updated string
		if err := prows.Scan(&workID, &epID, &fileID, &pos, &dur, &fin, &updated, &typ, &epNo); err != nil {
			return nil, err
		}
		st := out[workID]
		st.WorkID = workID
		if fin == 1 && typ == EpMain {
			st.WatchedMain++
			if epNo > st.LatestWatchedEp {
				st.LatestWatchedEp = epNo
			}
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

// LockedSeriesIDs 返回手动编辑过的系列（B3），自动聚类不再改动它们。
func (s *Store) LockedSeriesIDs() (map[int64]bool, error) {
	rows, err := s.db.Query(`SELECT id FROM series WHERE locked = 1`)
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

// stillAiring 是「正片还有 today 或之后才播的」；参数：EpMain、today。
const stillAiring = `EXISTS (SELECT 1 FROM episodes e WHERE e.work_id = works.id AND e.type = ? AND e.air_date >= ?)`

// EndAiring 把作品标成完结；后面还有没播的集就不动。
func (s *Store) EndAiring(workID int64, today string) error {
	_, err := s.db.Exec(`UPDATE works SET status = 'FINISHED', updated_at = ? WHERE id = ? AND NOT `+stillAiring, now(), workID, EpMain, today)
	return err
}

// KeepAiring 把标成完结、后面却还有没播的集的作品改回放送中。
func (s *Store) KeepAiring(today string) error {
	_, err := s.db.Exec(`UPDATE works SET status = 'RELEASING', updated_at = ? WHERE status = 'FINISHED' AND `+stillAiring, now(), EpMain, today)
	return err
}

// LegacyWorkIDs 返回切片一 AniList 演示种子留下的作品（没有 bgm 条目 ID）。
func (s *Store) LegacyWorkIDs() ([]int64, error) {
	rows, err := s.db.Query(`SELECT id FROM works WHERE bgm_subject_id = 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// DeleteEmptySeries 清掉没有作品的系列。
func (s *Store) DeleteEmptySeries() error {
	_, err := s.db.Exec(`DELETE FROM series WHERE id NOT IN (SELECT DISTINCT series_id FROM works WHERE series_id IS NOT NULL)`)
	return err
}

// SetWorkImageCustom 记下用户上传的海报（poster）/ 背景图（banner）版本号；0 表示清除。
func (s *Store) SetWorkImageCustom(workID int64, kind string, version int64) error {
	var col string
	switch kind {
	case "poster":
		col = "cover_custom"
	case "banner":
		col = "banner_custom"
	default:
		return fmt.Errorf("未知的图片种类：%s", kind)
	}
	_, err := s.db.Exec(`UPDATE works SET `+col+` = ? WHERE id = ?`, version, workID)
	return err
}

// FillWork 「补齐缺少的元数据」：只填 w 里已有值、而库里还是空的字段，已有内容一概不动。
func (s *Store) FillWork(id int64, fresh *Work) error {
	_, err := s.db.Exec(`UPDATE works SET
		title_orig  = CASE WHEN title_orig  = '' THEN ? ELSE title_orig  END,
		title_romaji= CASE WHEN title_romaji= '' THEN ? ELSE title_romaji END,
		cover_url   = CASE WHEN cover_url   = '' THEN ? ELSE cover_url   END,
		banner_url  = CASE WHEN banner_url  = '' THEN ? ELSE banner_url  END,
		summary     = CASE WHEN summary     = '' THEN ? ELSE summary     END,
		studio      = CASE WHEN studio      = '' THEN ? ELSE studio      END,
		format      = CASE WHEN format      = '' THEN ? ELSE format      END,
		air_date    = CASE WHEN air_date    = '' THEN ? ELSE air_date    END,
		tmdb_id     = CASE WHEN tmdb_id     = '' THEN ? ELSE tmdb_id     END,
		year        = CASE WHEN year        = 0  THEN ? ELSE year        END,
		mal_id      = CASE WHEN mal_id      = 0  THEN ? ELSE mal_id      END,
		episodes_count = CASE WHEN episodes_count = 0 THEN ? ELSE episodes_count END,
		updated_at  = ?
		WHERE id = ?`,
		fresh.TitleOrig, fresh.TitleRomaji, fresh.CoverURL, fresh.BannerURL, fresh.Summary, fresh.Studio, fresh.Format,
		fresh.AirDate, fresh.TmdbID, fresh.Year, fresh.MalID, fresh.EpisodesCount, now(), id)
	return err
}
