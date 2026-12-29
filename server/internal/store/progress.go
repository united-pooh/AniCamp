package store

import "time"

// UpsertProgress 写入/更新观看进度（§8.2）。
// 同一 (用户, 作品, 集) 只保留一行；file_id 记录最后观看的版本。
func (s *Store) UpsertProgress(p *Progress) error {
	_, err := s.db.Exec(
		`INSERT INTO progress (user_id, work_id, episode_id, file_id, position_sec, duration_sec, finished, updated_at)
		 VALUES (?,?,?,?,?,?,?,?)
		 ON CONFLICT(user_id, work_id, episode_id) DO UPDATE SET
		   file_id = excluded.file_id,
		   position_sec = excluded.position_sec,
		   duration_sec = excluded.duration_sec,
		   finished = excluded.finished,
		   updated_at = excluded.updated_at`,
		p.UserID, p.WorkID, p.EpisodeID, p.FileID, p.PositionSec, p.DurationSec, boolInt(p.Finished), now())
	return err
}

func (s *Store) ProgressForWork(userID, workID int64) ([]Progress, error) {
	rows, err := s.db.Query(`SELECT `+progressColumns+` FROM progress WHERE user_id = ? AND work_id = ?`, userID, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Progress
	for rows.Next() {
		p, err := scanProgress(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

const progressColumns = `user_id, work_id, episode_id, file_id, position_sec, duration_sec, finished, updated_at`

func scanProgress(sc rowScanner) (Progress, error) {
	var p Progress
	var fin int
	var updated string
	err := sc.Scan(&p.UserID, &p.WorkID, &p.EpisodeID, &p.FileID, &p.PositionSec, &p.DurationSec, &fin, &updated)
	p.Finished = fin == 1
	p.UpdatedAt = mustTime(updated)
	return p, err
}

// SetFinished 手动标记已看 / 未看。
func (s *Store) SetFinished(userID, workID, episodeID int64, finished bool) error {
	_, err := s.db.Exec(
		`INSERT INTO progress (user_id, work_id, episode_id, file_id, position_sec, duration_sec, finished, updated_at)
		 VALUES (?,?,?,0,0,0,?,?)
		 ON CONFLICT(user_id, work_id, episode_id) DO UPDATE SET finished = excluded.finished, updated_at = excluded.updated_at`,
		userID, workID, episodeID, boolInt(finished), now())
	return err
}

func (s *Store) ResetProgress(userID, workID, episodeID int64) error {
	_, err := s.db.Exec(
		`DELETE FROM progress WHERE user_id = ? AND work_id = ? AND episode_id = ?`,
		userID, workID, episodeID)
	return err
}

// ContinueItem 是首页「继续观看」的一行。
type ContinueItem struct {
	WorkID       int64     `json:"workId"`
	WorkTitle    string    `json:"workTitle"`
	CoverURL     string    `json:"coverUrl"`
	BannerURL    string    `json:"bannerUrl"`
	AccentColor  string    `json:"accentColor"`
	EpisodeID    int64     `json:"episodeId"`
	EpisodeNo    float64   `json:"episodeNo"`
	EpisodeType  int       `json:"episodeType"`
	EpisodeTitle string    `json:"episodeTitle"`
	FileID       int64     `json:"fileId"`
	PositionSec  float64   `json:"positionSec"`
	DurationSec  float64   `json:"durationSec"`
	Finished     bool      `json:"finished"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// ContinueWatching 按最近观看时间倒序，取未看完的进度。
func (s *Store) ContinueWatching(userID int64, limit int) ([]ContinueItem, error) {
	if limit <= 0 {
		limit = 12
	}
	rows, err := s.db.Query(
		`SELECT p.work_id, COALESCE(NULLIF(w.title_override,''), w.title_cn), w.cover_url, w.banner_url, w.accent_color,
		        p.episode_id, e.ep_no, e.type, COALESCE(NULLIF(e.title_override,''), e.title), p.file_id,
		        p.position_sec, p.duration_sec, p.finished, p.updated_at
		 FROM progress p
		 JOIN works w ON w.id = p.work_id
		 JOIN episodes e ON e.id = p.episode_id
		 WHERE p.user_id = ? AND p.finished = 0 AND p.position_sec > 0 AND w.removed_at = ''
		 ORDER BY p.updated_at DESC
		 LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ContinueItem
	for rows.Next() {
		var it ContinueItem
		var fin int
		var updated string
		if err := rows.Scan(&it.WorkID, &it.WorkTitle, &it.CoverURL, &it.BannerURL, &it.AccentColor,
			&it.EpisodeID, &it.EpisodeNo, &it.EpisodeType, &it.EpisodeTitle, &it.FileID,
			&it.PositionSec, &it.DurationSec, &fin, &updated); err != nil {
			return nil, err
		}
		it.Finished = fin == 1
		it.UpdatedAt = mustTime(updated)
		out = append(out, it)
	}
	return out, rows.Err()
}
