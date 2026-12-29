package store

// ---- 挂在作品上的自定义 RSS（D29）----

type WorkRSS struct {
	ID       int64  `json:"id"`
	WorkID   int64  `json:"workId"`
	URL      string `json:"url"`
	IsBackup bool   `json:"isBackup"`
}

func (s *Store) ListWorkRSS(workID int64) ([]WorkRSS, error) {
	rows, err := s.db.Query(`SELECT id, work_id, url, is_backup FROM work_rss WHERE work_id = ? ORDER BY is_backup, id`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkRSS{}
	for rows.Next() {
		var r WorkRSS
		var backup int
		if err := rows.Scan(&r.ID, &r.WorkID, &r.URL, &backup); err != nil {
			return nil, err
		}
		r.IsBackup = backup == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) AddWorkRSS(workID int64, url string, backup bool) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO work_rss (work_id, url, is_backup, created_at) VALUES (?,?,?,?)`,
		workID, url, boolInt(backup), now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) DeleteWorkRSS(workID, id int64) error {
	_, err := s.db.Exec(`DELETE FROM work_rss WHERE id = ? AND work_id = ?`, id, workID)
	return err
}

// PendingSourceWorks 返回「在看」但在蜜柑上找不到发布、也没有自定义 RSS 的作品（D25 待确认）。
func (s *Store) PendingSourceWorks() ([]Work, error) {
	rows, err := s.db.Query(`SELECT ` + workColumns + ` ` + workFrom + `
		WHERE w.removed_at = '' AND w.id IN (SELECT work_id FROM collections WHERE status = 'doing')
		  AND w.source_state NOT IN ('ok', '` + SourceByName + `')
		  AND NOT EXISTS (SELECT 1 FROM work_rss r WHERE r.work_id = w.id)
		ORDER BY w.popularity DESC`)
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
