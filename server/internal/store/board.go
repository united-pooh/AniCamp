package store

import (
	"encoding/json"
	"maps"
	"time"
)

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
	tx, err := s.pool.Begin()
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

// BoardData 是算「我的追番」要用的数据，一次查齐多部作品，不逐部查。
type BoardData struct {
	Episodes map[int64][]Episode       // 作品 → 正片（只有编号和放送时间，没有标题简介），按集数排
	MainFile map[int64]int64           // 集 → 第一个正片文件
	Progress map[int64]Progress        // 集 → 观看进度
	Active   map[int64]Task            // 集 → 未完成的下载任务
	Groups   map[int64]map[string]bool // 集 → 发布过单集版本的字幕组
}

func (s *Store) BoardData(userID int64, workIDs []int64) (*BoardData, error) {
	d := &BoardData{
		Episodes: map[int64][]Episode{}, MainFile: map[int64]int64{}, Progress: map[int64]Progress{},
		Active: map[int64]Task{}, Groups: map[int64]map[string]bool{},
	}
	ids, err := json.Marshal(workIDs)
	if err != nil {
		return nil, err
	}
	const in = ` IN (SELECT value FROM json_each(?)) `
	each := func(scan func(rowScanner) error, q string, args ...any) error {
		rows, err := s.db.Query(q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}

	if err := each(func(r rowScanner) error {
		e := Episode{Type: EpMain}
		if err := r.Scan(&e.ID, &e.WorkID, &e.Sort, &e.EpNo, &e.AirDate, &e.AirAt); err != nil {
			return err
		}
		d.Episodes[e.WorkID] = append(d.Episodes[e.WorkID], e)
		return nil
	}, `SELECT id, work_id, sort, ep_no, air_date, air_at FROM episodes
		WHERE type = 0 AND work_id`+in+`ORDER BY work_id, sort, id`, string(ids)); err != nil {
		return nil, err
	}
	if err := each(func(r rowScanner) error {
		var ep, file int64
		if err := r.Scan(&ep, &file); err != nil {
			return err
		}
		if d.MainFile[ep] == 0 {
			d.MainFile[ep] = file
		}
		return nil
	}, `SELECT episode_id, id FROM files WHERE role = 'main' AND work_id`+in+`ORDER BY logical_name, id`, string(ids)); err != nil {
		return nil, err
	}
	if err := each(func(r rowScanner) error {
		p, err := scanProgress(r)
		if err == nil {
			d.Progress[p.EpisodeID] = p
		}
		return err
	}, `SELECT `+progressColumns+` FROM progress WHERE user_id = ? AND work_id`+in, userID, string(ids)); err != nil {
		return nil, err
	}
	if err := each(func(r rowScanner) error {
		var ep int64
		var group string
		if err := r.Scan(&ep, &group); err != nil {
			return err
		}
		if d.Groups[ep] == nil {
			d.Groups[ep] = map[string]bool{}
		}
		d.Groups[ep][group] = true
		return nil
	}, `SELECT DISTINCT r.episode_id, r.subgroup FROM episodes e JOIN releases r ON r.episode_id = e.id
		WHERE r.pack = 0 AND e.type = 0 AND e.work_id`+in, string(ids)); err != nil {
		return nil, err
	}

	// 正在下载的作品通常没几部，只对它们细查
	var busy []int64
	if err := each(func(r rowScanner) error {
		var id int64
		err := r.Scan(&id)
		busy = append(busy, id)
		return err
	}, `SELECT DISTINCT work_id FROM tasks WHERE status IN ('waiting','downloading','paused') AND work_id`+in, string(ids)); err != nil {
		return nil, err
	}
	for _, id := range busy {
		active, err := s.ActiveTasksByEpisode(id)
		if err != nil {
			return nil, err
		}
		maps.Copy(d.Active, active)
	}
	return d, nil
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
