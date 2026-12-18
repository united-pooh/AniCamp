package store

// 统计与路径查询等零散方法。

func (s *Store) CountWorks() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM works`).Scan(&n)
	return n, err
}

func (s *Store) CountFiles() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM files`).Scan(&n)
	return n, err
}

// FilePath 返回文件记录及其所在的归档目录（来自创建它的任务）。
func (s *Store) FilePath(id int64) (*File, string, error) {
	row := s.db.QueryRow(
		`SELECT f.id, f.work_id, f.episode_id, f.release_id, f.role, f.rel_path,
		        f.logical_name, f.size_bytes, f.hash, f.task_id, f.added_at,
		        COALESCE(t.save_path, '')
		 FROM files f LEFT JOIN tasks t ON t.id = f.task_id
		 WHERE f.id = ?`, id)
	var f File
	var added, savePath string
	err := row.Scan(&f.ID, &f.WorkID, &f.EpisodeID, &f.ReleaseID, &f.Role, &f.RelPath,
		&f.LogicalName, &f.SizeBytes, &f.Hash, &f.TaskID, &added, &savePath)
	if err == sqlErrNoRows {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	f.AddedAt = mustTime(added)
	return &f, savePath, nil
}

func (s *Store) DeleteAllProgress() error {
	_, err := s.db.Exec(`DELETE FROM progress`)
	return err
}

// FileCountsByTask 返回每个任务已入库的文件数。
// 任务删除弹层用它判断「只删任务」是否安全：文件靠 task.save_path 定位归档目录，
// 任务没了，文件就失去路径（播放会失效）。
func (s *Store) FileCountsByTask() (map[int64]int, error) {
	rows, err := s.db.Query(`SELECT task_id, COUNT(*) FROM files WHERE task_id > 0 GROUP BY task_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}
