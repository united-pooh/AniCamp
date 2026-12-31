package store

// Trashed 是回收站里的一个文件。
type Trashed struct {
	File
	WorkTitle string `json:"workTitle"`
	TrashPath string `json:"-"` // 现在放在哪里，相对归档根目录
	DeletedAt string `json:"deletedAt"`
}

// TrashFile 把文件标成在回收站里：别的地方都看不到它，记录和挂在它上面的东西原样留着。
func (s *Store) TrashFile(id int64, trashPath string) error {
	return affectedOne(s.db.Exec(`UPDATE all_files SET trash_path = ?, trashed_at = ? WHERE id = ? AND trashed_at = ''`, trashPath, now(), id))
}

// UntrashFile 去掉标记；它所在的番移出过的话，也一起回来。
func (s *Store) UntrashFile(id int64) error {
	return s.Batch(func(st *Store) error {
		if err := affectedOne(st.db.Exec(`UPDATE all_files SET trash_path = '', trashed_at = '' WHERE id = ? AND trashed_at <> ''`, id)); err != nil {
			return err
		}
		_, err := st.db.Exec(`UPDATE works SET removed_at = '' WHERE removed_at <> '' AND id = (SELECT work_id FROM all_files WHERE id = ?)`, id)
		return err
	})
}

// DropTrash 彻底忘掉回收站里的一个文件。
func (s *Store) DropTrash(id int64) error {
	_, err := s.db.Exec(`DELETE FROM all_files WHERE id = ? AND trashed_at <> ''`, id)
	return err
}

// ListTrash 列出回收站，后删的在前。
func (s *Store) ListTrash() ([]Trashed, error) {
	rows, err := s.db.Query(`SELECT t.id, t.work_id, t.episode_id, t.role, t.path, t.logical_name, t.size_bytes, t.hash,
		  COALESCE(NULLIF(w.title_override,''), w.title_cn), t.trash_path, t.trashed_at
		FROM all_files t JOIN works w ON w.id = t.work_id WHERE t.trashed_at <> '' ORDER BY t.trashed_at DESC, t.work_id, t.logical_name, t.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Trashed{}
	for rows.Next() {
		var t Trashed
		if err := rows.Scan(&t.ID, &t.WorkID, &t.EpisodeID, &t.Role, &t.Path, &t.LogicalName, &t.SizeBytes, &t.Hash,
			&t.WorkTitle, &t.TrashPath, &t.DeletedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
