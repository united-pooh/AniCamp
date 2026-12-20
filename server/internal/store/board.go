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
// 整季合集的任务算到它范围内的每一集上（标题没写范围就是全部正片）。
func (s *Store) ActiveTasksByEpisode(workID int64) (map[int64]Task, error) {
	rows, err := s.db.Query(`SELECT t.id, t.episode_id, t.status, t.progress, r.pack, r.ep_from, r.ep_to
		FROM tasks t JOIN releases r ON r.id = t.release_id
		WHERE t.work_id = ? AND t.status IN ('waiting','downloading','paused') ORDER BY t.id`, workID)
	if err != nil {
		return nil, err
	}
	type packTask struct {
		task     Task
		from, to float64
	}
	out := map[int64]Task{}
	var packs []packTask
	for rows.Next() {
		var t Task
		var pack int
		var from, to float64
		if err := rows.Scan(&t.ID, &t.EpisodeID, &t.Status, &t.Progress, &pack, &from, &to); err != nil {
			rows.Close()
			return nil, err
		}
		if pack == 1 {
			// 合集只挂在起始集上做外键，忙不忙按它的集数范围算
			packs = append(packs, packTask{t, from, to})
			continue
		}
		out[t.EpisodeID] = t
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(packs) == 0 {
		return out, err
	}
	eps, err := s.ListEpisodes(workID)
	if err != nil {
		return nil, err
	}
	for _, p := range packs {
		for _, e := range eps {
			if e.Type != EpMain {
				continue
			}
			// 合集可能按本季集数写，也可能按跨季的绝对集数（bgm 的排序号）写
			inRange := func(n float64) bool { return n >= p.from && n <= p.to }
			if p.to > p.from && !inRange(e.EpNo) && !inRange(e.Sort) {
				continue
			}
			out[e.ID] = p.task
		}
	}
	return out, nil
}
