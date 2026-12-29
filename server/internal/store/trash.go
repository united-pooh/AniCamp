package store

// Trashed 是回收站里的一个文件：File 是删除前的记录，恢复时原样放回去。
type Trashed struct {
	File
	WorkTitle string `json:"workTitle"`
	TrashPath string `json:"-"` // 现在放在哪里，相对归档根目录
	DeletedAt string `json:"deletedAt"`
}

const keptColumns = `id, work_id, episode_id, role, path, logical_name, size_bytes, hash, added_at,
 subgroup, lang, resolution, codec, source, infohash, ep_confirmed`

// TrashFile 把一个文件的记录从媒体库挪进回收站，编号不变。
func (s *Store) TrashFile(id int64, trashPath string) error {
	return s.Batch(func(st *Store) error {
		if _, err := st.db.Exec(`INSERT INTO trash (`+keptColumns+`, trash_path, deleted_at)
			SELECT `+keptColumns+`, ?, ? FROM files WHERE id = ?`, trashPath, now(), id); err != nil {
			return err
		}
		return st.DeleteFile(id)
	})
}

// UntrashFile 把记录放回媒体库；它所在的番移出过的话，也一起回来。
func (s *Store) UntrashFile(id int64) error {
	return s.Batch(func(st *Store) error {
		for _, q := range []string{
			`INSERT INTO files (` + keptColumns + `) SELECT ` + keptColumns + ` FROM trash WHERE id = ?`,
			`UPDATE works SET removed_at = '' WHERE id = (SELECT work_id FROM trash WHERE id = ?)`,
			`DELETE FROM trash WHERE id = ?`,
		} {
			if _, err := st.db.Exec(q, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// DropTrash 彻底忘掉回收站里的一个文件。
func (s *Store) DropTrash(id int64) error {
	_, err := s.db.Exec(`DELETE FROM trash WHERE id = ?`, id)
	return err
}

// ListTrash 列出回收站，后删的在前。
func (s *Store) ListTrash() ([]Trashed, error) {
	rows, err := s.db.Query(`SELECT t.id, t.work_id, t.episode_id, t.role, t.path, t.logical_name, t.size_bytes, t.hash,
		  COALESCE(NULLIF(w.title_override,''), w.title_cn), t.trash_path, t.deleted_at
		FROM trash t JOIN works w ON w.id = t.work_id ORDER BY t.deleted_at DESC, t.work_id, t.logical_name, t.id`)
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
