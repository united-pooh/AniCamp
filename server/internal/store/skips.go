package store

import "slices"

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

// SiblingFiles 返回同作品、同字幕组的其它正片文件（手动标记「一键套用」用）。
func (s *Store) SiblingFiles(fileID int64) ([]File, error) {
	return s.listFiles(`JOIN files me ON me.id = ?
		WHERE f.work_id = me.work_id AND f.role = 'main' AND f.id <> me.id AND f.subgroup <> '' AND f.subgroup = me.subgroup
		ORDER BY f.id`, fileID)
}

// PeerFiles 返回同作品其它集的正片，给指纹比对用：集数离得近的排前面，每集只取一个文件（同字幕组的优先）。
// 不限同一个字幕组：指纹结果按各文件自己的时间轴存，不同组的时间轴对不齐也没关系。
func (s *Store) PeerFiles(fileID int64) ([]File, error) {
	files, err := s.listFiles(`JOIN files me ON me.id = ?
		LEFT JOIN episodes e1 ON e1.id = me.episode_id
		JOIN episodes e2 ON e2.id = f.episode_id
		WHERE f.work_id = me.work_id AND f.role = 'main' AND f.episode_id <> me.episode_id
		ORDER BY e2.type <> COALESCE(e1.type, 0), ABS(e2.ep_no - COALESCE(e1.ep_no, 0)), e2.id,
		         f.subgroup = me.subgroup DESC, f.id`, fileID)
	seen := map[int64]bool{}
	return slices.DeleteFunc(files, func(f File) bool {
		dup := seen[f.EpisodeID]
		seen[f.EpisodeID] = true
		return dup
	}), err
}

// ComparedPeers 返回已经和 fileID 比对过 kind（op / ed）指纹的文件。
func (s *Store) ComparedPeers(fileID int64, kind string) (map[int64]bool, error) {
	rows, err := s.db.Query(`SELECT file_b FROM skip_compares WHERE file_a = ? AND kind = ?
		UNION SELECT file_a FROM skip_compares WHERE file_b = ? AND kind = ?`, fileID, kind, fileID, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (s *Store) MarkCompared(a, b int64, kind string) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO skip_compares (file_a, file_b, kind) VALUES (?,?,?)`, min(a, b), max(a, b), kind)
	return err
}

// UpdateFileBinding 手动把文件绑到另一集 / 另一个角色（B2 手动映射剧集）。
func (s *Store) UpdateFileBinding(fileID, episodeID int64, role, logical string) error {
	_, err := s.db.Exec(`UPDATE all_files SET episode_id = ?, role = ?, logical_name = ?, ep_confirmed = 1 WHERE id = ?`,
		episodeID, role, logical, fileID)
	return err
}
