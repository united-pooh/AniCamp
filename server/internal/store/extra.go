package store

// 统计与路径查询等零散方法。

func (s *Store) CountWorks() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM works WHERE removed_at = ''`).Scan(&n)
	return n, err
}

func (s *Store) CountFiles() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM files`).Scan(&n)
	return n, err
}

func (s *Store) DeleteAllProgress() error {
	_, err := s.db.Exec(`DELETE FROM progress`)
	return err
}

// FileCountsByTask 返回每个任务已入库的文件数。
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
