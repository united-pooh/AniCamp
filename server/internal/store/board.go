package store

import "time"

// BoardMark 记录某一集第一次进入「我的追番」某一组的时刻，用来判断「新」（§8.3）。
type BoardMark struct {
	EpisodeID int64
	Group     string
	Since     time.Time
}

func (s *Store) BoardMarks(userID int64) (map[[2]any]time.Time, error) {
	rows, err := s.db.Query(`SELECT episode_id, grp, since FROM board_marks WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[[2]any]time.Time{}
	for rows.Next() {
		var ep int64
		var grp, since string
		if err := rows.Scan(&ep, &grp, &since); err != nil {
			return nil, err
		}
		out[[2]any{ep, grp}] = mustTime(since)
	}
	return out, rows.Err()
}

// SyncBoardMarks 把当前在各组里的集写成标记：新出现的记下当前时刻，已离开的删掉。
func (s *Store) SyncBoardMarks(userID int64, current map[[2]any]bool, at time.Time) (map[[2]any]time.Time, error) {
	existing, err := s.BoardMarks(userID)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	ts := at.UTC().Format(time.RFC3339)
	for k := range current {
		if _, ok := existing[k]; ok {
			continue
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO board_marks (user_id, episode_id, grp, since) VALUES (?,?,?,?)`,
			userID, k[0], k[1], ts); err != nil {
			tx.Rollback()
			return nil, err
		}
		existing[k] = mustTime(ts)
	}
	for k := range existing {
		if current[k] {
			continue
		}
		if _, err := tx.Exec(`DELETE FROM board_marks WHERE user_id = ? AND episode_id = ? AND grp = ?`,
			userID, k[0], k[1]); err != nil {
			tx.Rollback()
			return nil, err
		}
		delete(existing, k)
	}
	return existing, tx.Commit()
}

// ActiveTasksByEpisode 返回各集最近一个未完成任务（等待 / 下载中 / 暂停）。
func (s *Store) ActiveTasksByEpisode(workID int64) (map[int64]Task, error) {
	rows, err := s.db.Query(`SELECT id, episode_id, status, progress FROM tasks
		WHERE work_id = ? AND status IN ('waiting','downloading','paused') ORDER BY id`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]Task{}
	for rows.Next() {
		var t Task
		if err := rows.Scan(&t.ID, &t.EpisodeID, &t.Status, &t.Progress); err != nil {
			return nil, err
		}
		out[t.EpisodeID] = t
	}
	return out, rows.Err()
}
