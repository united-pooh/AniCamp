package store

import (
	"encoding/json"
	"strings"
)

// ---- 章节（B4）----

func (s *Store) UpsertEpisode(e *Episode) (int64, error) {
	var id int64
	err := s.db.QueryRow(
		`SELECT id FROM episodes WHERE work_id = ? AND type = ? AND sort = ?`,
		e.WorkID, e.Type, e.Sort).Scan(&id)
	if err == nil {
		_, err = s.db.Exec(`UPDATE episodes SET ep_no = ?, title = ?, summary = ?, duration_sec = ?, air_date = ? WHERE id = ?`,
			e.EpNo, e.Title, e.Summary, e.DurationSec, e.AirDate, id)
		return id, err
	}
	if err != sqlErrNoRows {
		return 0, err
	}
	res, err := s.db.Exec(
		`INSERT INTO episodes (work_id, bgm_ep_id, type, sort, ep_no, title, summary, duration_sec, air_date)
		 VALUES (?,?,?,?,?,?,?,?,?)`,
		e.WorkID, 0, e.Type, e.Sort, e.EpNo, e.Title, e.Summary, e.DurationSec, e.AirDate)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) ListEpisodes(workID int64) ([]Episode, error) {
	rows, err := s.db.Query(
		`SELECT id, work_id, type, sort, ep_no, title, summary, duration_sec, air_date
		 FROM episodes WHERE work_id = ? ORDER BY type, sort, id`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Episode
	for rows.Next() {
		var e Episode
		if err := rows.Scan(&e.ID, &e.WorkID, &e.Type, &e.Sort, &e.EpNo, &e.Title, &e.Summary, &e.DurationSec, &e.AirDate); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) GetEpisode(id int64) (*Episode, error) {
	var e Episode
	err := s.db.QueryRow(
		`SELECT id, work_id, type, sort, ep_no, title, summary, duration_sec, air_date FROM episodes WHERE id = ?`, id).
		Scan(&e.ID, &e.WorkID, &e.Type, &e.Sort, &e.EpNo, &e.Title, &e.Summary, &e.DurationSec, &e.AirDate)
	if err == sqlErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// ---- 版本 / 字幕组（D4）----

func (s *Store) UpsertRelease(r *Release) (int64, error) {
	var id int64
	err := s.db.QueryRow(
		`SELECT id FROM releases WHERE episode_id = ? AND subgroup = ? AND resolution = ? AND codec = ?`,
		r.EpisodeID, r.Subgroup, r.Resolution, r.Codec).Scan(&id)
	if err == nil {
		_, err = s.db.Exec(
			`UPDATE releases SET lang = ?, source = ?, size_bytes = ?, magnet = ?, torrent_url = ?, published_at = ?, is_default = ? WHERE id = ?`,
			r.Lang, r.Source, r.SizeBytes, r.Magnet, r.TorrentURL, r.PublishedAt, boolInt(r.IsDefault), id)
		return id, err
	}
	if err != sqlErrNoRows {
		return 0, err
	}
	res, err := s.db.Exec(
		`INSERT INTO releases (episode_id, subgroup, lang, resolution, codec, source, size_bytes, magnet, torrent_url, published_at, is_default)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		r.EpisodeID, r.Subgroup, r.Lang, r.Resolution, r.Codec, r.Source, r.SizeBytes,
		r.Magnet, r.TorrentURL, r.PublishedAt, boolInt(r.IsDefault))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) GetRelease(id int64) (*Release, error) {
	var r Release
	var def int
	err := s.db.QueryRow(
		`SELECT id, episode_id, subgroup, lang, resolution, codec, source, size_bytes, magnet, torrent_url, published_at, is_default
		 FROM releases WHERE id = ?`, id).
		Scan(&r.ID, &r.EpisodeID, &r.Subgroup, &r.Lang, &r.Resolution, &r.Codec, &r.Source,
			&r.SizeBytes, &r.Magnet, &r.TorrentURL, &r.PublishedAt, &def)
	if err == sqlErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r.IsDefault = def == 1
	return &r, nil
}

// ListReleasesForWork 一次取回作品下所有集的候选版本，并附带下载/任务状态。
func (s *Store) ListReleasesForWork(workID int64) (map[int64][]Release, error) {
	rows, err := s.db.Query(
		`SELECT r.id, r.episode_id, r.subgroup, r.lang, r.resolution, r.codec, r.source, r.size_bytes,
		        r.magnet, r.torrent_url, r.published_at, r.is_default,
		        (SELECT COUNT(*) FROM files f WHERE f.release_id = r.id) AS downloaded,
		        COALESCE((SELECT t.id FROM tasks t WHERE t.release_id = r.id ORDER BY t.id DESC LIMIT 1), 0),
		        COALESCE((SELECT t.status FROM tasks t WHERE t.release_id = r.id ORDER BY t.id DESC LIMIT 1), ''),
		        COALESCE((SELECT t.progress FROM tasks t WHERE t.release_id = r.id ORDER BY t.id DESC LIMIT 1), 0)
		 FROM releases r JOIN episodes e ON e.id = r.episode_id
		 WHERE e.work_id = ?
		 ORDER BY r.subgroup, r.resolution`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]Release{}
	for rows.Next() {
		var r Release
		var def, dl int
		if err := rows.Scan(&r.ID, &r.EpisodeID, &r.Subgroup, &r.Lang, &r.Resolution, &r.Codec, &r.Source,
			&r.SizeBytes, &r.Magnet, &r.TorrentURL, &r.PublishedAt, &def, &dl,
			&r.TaskID, &r.TaskStatus, &r.TaskPct); err != nil {
			return nil, err
		}
		r.IsDefault = def == 1
		r.Downloaded = dl > 0
		out[r.EpisodeID] = append(out[r.EpisodeID], r)
	}
	return out, rows.Err()
}

// ---- 文件 / 索引（C3）----

func (s *Store) InsertFile(f *File) (int64, error) {
	res, err := s.db.Exec(
		`INSERT INTO files (work_id, episode_id, release_id, role, rel_path, logical_name, size_bytes, hash, task_id, added_at)
		 VALUES (?,?,?,?,?,?,?,?,?,?)`,
		f.WorkID, f.EpisodeID, f.ReleaseID, f.Role, f.RelPath, f.LogicalName,
		f.SizeBytes, f.Hash, f.TaskID, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

const fileColumns = `id, work_id, episode_id, release_id, role, rel_path, logical_name, size_bytes, hash, task_id, added_at`

func scanFile(sc rowScanner) (*File, error) {
	var f File
	var added string
	err := sc.Scan(&f.ID, &f.WorkID, &f.EpisodeID, &f.ReleaseID, &f.Role, &f.RelPath,
		&f.LogicalName, &f.SizeBytes, &f.Hash, &f.TaskID, &added)
	if err != nil {
		return nil, err
	}
	f.AddedAt = mustTime(added)
	return &f, nil
}

func (s *Store) ListFilesByWork(workID int64) ([]File, error) {
	rows, err := s.db.Query(`SELECT `+fileColumns+` FROM files WHERE work_id = ? ORDER BY role, logical_name, id`, workID)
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

func (s *Store) ListFilesByEpisode(episodeID int64) ([]File, error) {
	rows, err := s.db.Query(`SELECT `+fileColumns+` FROM files WHERE episode_id = ? ORDER BY id`, episodeID)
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

func (s *Store) GetFile(id int64) (*File, error) {
	f, err := scanFile(s.db.QueryRow(`SELECT `+fileColumns+` FROM files WHERE id = ?`, id))
	if err == sqlErrNoRows {
		return nil, ErrNotFound
	}
	return f, err
}

func (s *Store) DeleteFile(id int64) error {
	_, err := s.db.Exec(`DELETE FROM files WHERE id = ?`, id)
	return err
}

func (s *Store) DeleteFilesByTask(taskID int64) error {
	_, err := s.db.Exec(`DELETE FROM files WHERE task_id = ?`, taskID)
	return err
}

// ---- manifest 镜像 ----

// ManifestEntry 是写进作品目录 manifest.json 的单条记录（§6）。
type ManifestEntry struct {
	WorkID      int64  `json:"work_id"`
	BgmSubject  int64  `json:"bgm_subject_id"`
	LogicalName string `json:"logical_name"`
	Role        string `json:"role"`
	EpisodeNo   float64 `json:"episode_no"`
	Release     struct {
		Subgroup   string `json:"subgroup"`
		Resolution string `json:"resolution"`
		Codec      string `json:"codec"`
		Source     string `json:"source"`
	} `json:"release"`
	RelPath  string `json:"rel_path"`
	Size     int64  `json:"size"`
	Hash     string `json:"hash"`
	TaskID   int64  `json:"task_id"`
	AddedAt  string `json:"added_at"`
}

func (s *Store) ManifestForWork(workID int64) ([]ManifestEntry, error) {
	rows, err := s.db.Query(
		`SELECT f.work_id, w.bgm_subject_id, f.logical_name, f.role, COALESCE(e.ep_no,0),
		        COALESCE(r.subgroup,''), COALESCE(r.resolution,''), COALESCE(r.codec,''), COALESCE(r.source,''),
		        f.rel_path, f.size_bytes, f.hash, f.task_id, f.added_at
		 FROM files f
		 JOIN works w ON w.id = f.work_id
		 LEFT JOIN episodes e ON e.id = f.episode_id
		 LEFT JOIN releases r ON r.id = f.release_id
		 WHERE f.work_id = ? ORDER BY f.role, f.logical_name, f.id`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ManifestEntry{}
	for rows.Next() {
		var m ManifestEntry
		if err := rows.Scan(&m.WorkID, &m.BgmSubject, &m.LogicalName, &m.Role, &m.EpisodeNo,
			&m.Release.Subgroup, &m.Release.Resolution, &m.Release.Codec, &m.Release.Source,
			&m.RelPath, &m.Size, &m.Hash, &m.TaskID, &m.AddedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func marshalJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

var _ = strings.TrimSpace
