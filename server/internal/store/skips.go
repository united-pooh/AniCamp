package store

// 跳过片头片尾（D23）：区间按文件（版本）存，来源 manual / fingerprint / aniskip。
type SkipSegment struct {
	FileID   int64   `json:"fileId"`
	Kind     string  `json:"kind"` // op / ed
	StartSec float64 `json:"startSec"`
	EndSec   float64 `json:"endSec"`
	Source   string  `json:"source"`
}

const (
	SkipManual      = "manual"
	SkipFingerprint = "fingerprint"
	SkipAniSkip     = "aniskip"
	SkipNone        = "none" // 查过但没有数据，避免反复请求
)

func (s *Store) ListSkips(fileID int64) ([]SkipSegment, error) {
	rows, err := s.db.Query(`SELECT file_id, kind, start_sec, end_sec, source FROM skip_segments WHERE file_id = ?`, fileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SkipSegment
	for rows.Next() {
		var sg SkipSegment
		if err := rows.Scan(&sg.FileID, &sg.Kind, &sg.StartSec, &sg.EndSec, &sg.Source); err != nil {
			return nil, err
		}
		out = append(out, sg)
	}
	return out, rows.Err()
}

func (s *Store) UpsertSkip(sg SkipSegment) error {
	_, err := s.db.Exec(
		`INSERT INTO skip_segments (file_id, kind, start_sec, end_sec, source, created_at) VALUES (?,?,?,?,?,?)
		 ON CONFLICT(file_id, kind, source) DO UPDATE SET start_sec = excluded.start_sec, end_sec = excluded.end_sec`,
		sg.FileID, sg.Kind, sg.StartSec, sg.EndSec, sg.Source, now())
	return err
}

func (s *Store) DeleteSkip(fileID int64, kind, source string) error {
	_, err := s.db.Exec(`DELETE FROM skip_segments WHERE file_id = ? AND kind = ? AND source = ?`, fileID, kind, source)
	return err
}

// SiblingFiles 返回同作品、同字幕组的其它正片文件（手动标记「一键套用」、指纹比对用）。
func (s *Store) SiblingFiles(fileID int64) ([]File, error) {
	rows, err := s.db.Query(`SELECT f2.id, f2.work_id, f2.episode_id, f2.release_id, f2.role, f2.rel_path, f2.logical_name,
	        f2.size_bytes, f2.hash, f2.task_id, f2.added_at
		FROM files f1
		JOIN releases r1 ON r1.id = f1.release_id
		JOIN files f2 ON f2.work_id = f1.work_id AND f2.role = 'main' AND f2.id <> f1.id
		JOIN releases r2 ON r2.id = f2.release_id AND r2.subgroup = r1.subgroup
		WHERE f1.id = ? ORDER BY f2.id`, fileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []File
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *f)
	}
	return out, rows.Err()
}

// UpdateFileBinding 手动把文件绑到另一集 / 另一个角色（B2 手动映射剧集）。
func (s *Store) UpdateFileBinding(fileID, episodeID int64, role, logical string) error {
	_, err := s.db.Exec(`UPDATE files SET episode_id = ?, role = ?, logical_name = ? WHERE id = ?`,
		episodeID, role, logical, fileID)
	return err
}
