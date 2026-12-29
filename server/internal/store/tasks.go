package store

import "encoding/json"

const taskSelect = `SELECT t.id, t.work_id, t.episode_id, t.release_id, t.downloader, t.external_id,
 t.save_path, t.status, t.progress, t.speed_bps, t.downloaded_bytes, t.total_bytes, t.error,
 t.files_json, t.is_collection, t.created_at, t.updated_at, t.dismissed,
 COALESCE(NULLIF(w.title_override,''), w.title_cn), w.cover_url, w.cover_custom, COALESCE(NULLIF(e.title_override,''), e.title), e.ep_no, e.type, r.subgroup, r.resolution
 FROM tasks t
 JOIN works w ON w.id = t.work_id
 JOIN episodes e ON e.id = t.episode_id
 JOIN releases r ON r.id = t.release_id`

func scanTask(sc rowScanner) (*Task, error) {
	var t Task
	var files string
	var coll int
	var created, updated string
	err := sc.Scan(&t.ID, &t.WorkID, &t.EpisodeID, &t.ReleaseID, &t.Downloader, &t.ExternalID,
		&t.SavePath, &t.Status, &t.Progress, &t.SpeedBps, &t.DownloadedBytes, &t.TotalBytes, &t.Error,
		&files, &coll, &created, &updated, &t.Dismissed,
		&t.WorkTitle, &t.CoverURL, &t.CoverCustom, &t.EpisodeTitle, &t.EpisodeNo, &t.EpisodeType, &t.Subgroup, &t.Resolution)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(files), &t.Files)
	if t.Files == nil {
		t.Files = []string{}
	}
	t.IsCollection = coll == 1
	t.CreatedAt, t.UpdatedAt = mustTime(created), mustTime(updated)
	return &t, nil
}

func (s *Store) InsertTask(t *Task) (int64, error) {
	files := marshalJSON(t.Files)
	ts := now()
	res, err := s.db.Exec(
		`INSERT INTO tasks (work_id, episode_id, release_id, downloader, external_id, save_path,
		 status, progress, speed_bps, downloaded_bytes, total_bytes, error, files_json, is_collection,
		 created_at, updated_at)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.WorkID, t.EpisodeID, t.ReleaseID, t.Downloader, t.ExternalID, t.SavePath,
		t.Status, t.Progress, t.SpeedBps, t.DownloadedBytes, t.TotalBytes, t.Error, files,
		boolInt(t.IsCollection), ts, ts)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateTaskState 只更新运行时状态，不动绑定关系。
func (s *Store) UpdateTaskState(t *Task) error {
	_, err := s.db.Exec(
		`UPDATE tasks SET status = ?, progress = ?, speed_bps = ?, downloaded_bytes = ?, total_bytes = ?,
		 error = ?, updated_at = ? WHERE id = ?`,
		t.Status, t.Progress, t.SpeedBps, t.DownloadedBytes, t.TotalBytes, t.Error, now(), t.ID)
	return err
}

// PendingTasks 返回还没交给下载器的任务，先建的在前。
func (s *Store) PendingTasks() ([]Task, error) {
	rows, err := s.db.Query(taskSelect + ` WHERE t.status = 'waiting' AND t.external_id = '' ORDER BY t.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// MarkTaskSubmitted 记下下载器给的编号和种子里的文件清单；状态等下次轮询再更新。
func (s *Store) MarkTaskSubmitted(t *Task) error {
	_, err := s.db.Exec(`UPDATE tasks SET external_id = ?, files_json = ?, is_collection = ?, updated_at = ? WHERE id = ?`,
		t.ExternalID, marshalJSON(t.Files), boolInt(t.IsCollection), now(), t.ID)
	return err
}

// RequeueTask 把任务放回「等待」，重新交给下载器；以前从列表移除过的也重新显示。
func (s *Store) RequeueTask(t *Task) error {
	_, err := s.db.Exec(`UPDATE tasks SET downloader = ?, external_id = '', save_path = ?, files_json = ?, is_collection = ?,
		 status = 'waiting', progress = 0, speed_bps = 0, downloaded_bytes = 0, total_bytes = 0, error = '', dismissed = 0, updated_at = ? WHERE id = ?`,
		t.Downloader, t.SavePath, marshalJSON(t.Files), boolInt(t.IsCollection), now(), t.ID)
	return err
}

func (s *Store) GetTask(id int64) (*Task, error) {
	t, err := scanTask(s.db.QueryRow(taskSelect+` WHERE t.id = ?`, id))
	if err == sqlErrNoRows {
		return nil, ErrNotFound
	}
	return t, err
}

// ListTasks 返回全部任务，包括已从列表移除的；给用户看的列表用 ListVisibleTasks。
func (s *Store) ListTasks(status string) ([]Task, error) {
	return s.listTasks(`(? = '' OR t.status = ?)`, status, status)
}

// ListVisibleTasks 返回任务页要显示的任务（新的在前）。
func (s *Store) ListVisibleTasks(status string) ([]Task, error) {
	return s.listTasks(`t.dismissed = 0 AND (? = '' OR t.status = ?)`, status, status)
}

func (s *Store) listTasks(where string, args ...any) ([]Task, error) {
	rows, err := s.db.Query(taskSelect+` WHERE `+where+` ORDER BY t.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// ListTasksByEpisode 返回直接挂在这一集上的任务（新的在前）。
func (s *Store) ListTasksByEpisode(episodeID int64) ([]Task, error) {
	rows, err := s.db.Query(taskSelect+` WHERE t.episode_id = ? ORDER BY t.id DESC`, episodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// ActiveTasks 返回需要轮询的任务（等待中 / 下载中 / 已暂停）。
func (s *Store) ActiveTasks() ([]Task, error) {
	rows, err := s.db.Query(taskSelect + ` WHERE t.status IN ('waiting','downloading','paused') ORDER BY t.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// DismissTask 把任务移出列表；行还留着，它的文件才找得到目录。
func (s *Store) DismissTask(id int64) error {
	_, err := s.db.Exec(`UPDATE tasks SET dismissed = 1, updated_at = ? WHERE id = ?`, now(), id)
	return err
}

func (s *Store) DeleteTask(id int64) error {
	_, err := s.db.Exec(`DELETE FROM tasks WHERE id = ?`, id)
	return err
}

// TaskForRelease 取某版本最近一次任务（用于判断是否重复下发）。
func (s *Store) TaskForRelease(releaseID int64) (*Task, error) {
	t, err := scanTask(s.db.QueryRow(taskSelect+` WHERE t.release_id = ? ORDER BY t.id DESC LIMIT 1`, releaseID))
	if err == sqlErrNoRows {
		return nil, ErrNotFound
	}
	return t, err
}

// LatestSavePath 返回这部作品最近一个任务的归档目录（没有时为空串）。
func (s *Store) LatestSavePath(workID int64) (string, error) {
	var p string
	err := s.db.QueryRow(`SELECT save_path FROM tasks WHERE work_id = ? AND save_path <> '' ORDER BY id DESC LIMIT 1`, workID).Scan(&p)
	if err == sqlErrNoRows {
		return "", nil
	}
	return p, err
}
