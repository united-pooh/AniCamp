package store

import (
	"encoding/json"
)

// ---- 章节（B4）----

const episodeColumns = `id, work_id, type, sort, ep_no, COALESCE(NULLIF(title_override,''), title), COALESCE(NULLIF(summary_override,''), summary),
 duration_sec, air_date, bgm_ep_id, title_orig, air_at, still_url, still_custom`

func scanEpisode(sc rowScanner) (*Episode, error) {
	var e Episode
	err := sc.Scan(&e.ID, &e.WorkID, &e.Type, &e.Sort, &e.EpNo, &e.Title, &e.Summary, &e.DurationSec, &e.AirDate,
		&e.BgmEpID, &e.TitleOrig, &e.AirAt, &e.StillURL, &e.StillCustom)
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// UpsertEpisode 以 bgm 章节 ID（有时）或（作品, 类型, 排序）为自然键。
// 放送时刻与剧照只在传入非空时覆盖，避免同步章节表时冲掉 AniList / TMDB 补来的数据。
func (s *Store) UpsertEpisode(e *Episode) (int64, error) {
	var id int64
	var err error
	if e.BgmEpID > 0 {
		err = s.db.QueryRow(`SELECT id FROM episodes WHERE work_id = ? AND bgm_ep_id = ?`, e.WorkID, e.BgmEpID).Scan(&id)
		if err == sqlErrNoRows {
			err = s.db.QueryRow(`SELECT id FROM episodes WHERE work_id = ? AND type = ? AND sort = ? AND bgm_ep_id = 0`,
				e.WorkID, e.Type, e.Sort).Scan(&id)
		}
	} else {
		// 没有 bgm 章节 ID 的是入库时登记的兜底章节：只和兜底章节合并，绝不覆盖 bgm 的章节。
		err = s.db.QueryRow(`SELECT id FROM episodes WHERE work_id = ? AND type = ? AND sort = ? AND bgm_ep_id = 0`,
			e.WorkID, e.Type, e.Sort).Scan(&id)
	}
	if err == nil {
		_, err = s.db.Exec(`UPDATE episodes SET bgm_ep_id = CASE WHEN ?>0 THEN ? ELSE bgm_ep_id END,
			type = ?, sort = ?, ep_no = ?, title = ?, title_orig = ?, summary = ?, duration_sec = ?, air_date = ?,
			air_at = CASE WHEN ? <> '' THEN ? ELSE air_at END,
			still_url = CASE WHEN ? <> '' THEN ? ELSE still_url END
			WHERE id = ?`,
			e.BgmEpID, e.BgmEpID, e.Type, e.Sort, e.EpNo, e.Title, e.TitleOrig, e.Summary, e.DurationSec, e.AirDate,
			e.AirAt, e.AirAt, e.StillURL, e.StillURL, id)
		return id, err
	}
	if err != sqlErrNoRows {
		return 0, err
	}
	res, err := s.db.Exec(
		`INSERT INTO episodes (work_id, bgm_ep_id, type, sort, ep_no, title, title_orig, summary, duration_sec, air_date, air_at, still_url)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		e.WorkID, e.BgmEpID, e.Type, e.Sort, e.EpNo, e.Title, e.TitleOrig, e.Summary, e.DurationSec, e.AirDate, e.AirAt, e.StillURL)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) SetEpisodeAirAt(id int64, airAt string) error {
	_, err := s.db.Exec(`UPDATE episodes SET air_at = ? WHERE id = ?`, airAt, id)
	return err
}

// SetEpisodeStillCustom 记下用户上传的剧照版本号；0 表示清除（回到自动获取）。
func (s *Store) SetEpisodeStillCustom(id int64, version int64) error {
	_, err := s.db.Exec(`UPDATE episodes SET still_custom = ? WHERE id = ?`, version, id)
	return err
}

// FillEpisode 「补齐缺少的元数据」：按 UpsertEpisode 同样的自然键找到这一集，只填库里还是空的字段；找不到就新增。
func (s *Store) FillEpisode(e *Episode) (int64, error) {
	var id int64
	err := s.db.QueryRow(`SELECT id FROM episodes WHERE work_id = ? AND bgm_ep_id = ?`, e.WorkID, e.BgmEpID).Scan(&id)
	if err == sqlErrNoRows {
		err = s.db.QueryRow(`SELECT id FROM episodes WHERE work_id = ? AND type = ? AND sort = ? AND bgm_ep_id = 0`,
			e.WorkID, e.Type, e.Sort).Scan(&id)
	}
	if err == sqlErrNoRows {
		return s.UpsertEpisode(e)
	}
	if err != nil {
		return 0, err
	}
	_, err = s.db.Exec(`UPDATE episodes SET
		bgm_ep_id    = CASE WHEN bgm_ep_id = 0 AND ? > 0 THEN ? ELSE bgm_ep_id END,
		title        = CASE WHEN title = ''        THEN ? ELSE title END,
		title_orig   = CASE WHEN title_orig = ''   THEN ? ELSE title_orig END,
		summary      = CASE WHEN summary = ''      THEN ? ELSE summary END,
		duration_sec = CASE WHEN duration_sec = 0  THEN ? ELSE duration_sec END,
		air_date     = CASE WHEN air_date = ''     THEN ? ELSE air_date END,
		air_at       = CASE WHEN air_at = ''       THEN ? ELSE air_at END,
		still_url    = CASE WHEN still_url = ''    THEN ? ELSE still_url END
		WHERE id = ?`,
		e.BgmEpID, e.BgmEpID, e.Title, e.TitleOrig, e.Summary, e.DurationSec, e.AirDate, e.AirAt, e.StillURL, id)
	return id, err
}

func (s *Store) SetEpisodeStill(id int64, still string) error {
	_, err := s.db.Exec(`UPDATE episodes SET still_url = ? WHERE id = ?`, still, id)
	return err
}

func (s *Store) ListEpisodes(workID int64) ([]Episode, error) {
	rows, err := s.db.Query(`SELECT `+episodeColumns+` FROM episodes WHERE work_id = ? ORDER BY type, sort, id`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Episode
	for rows.Next() {
		e, err := scanEpisode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

func (s *Store) GetEpisode(id int64) (*Episode, error) {
	e, err := scanEpisode(s.db.QueryRow(`SELECT `+episodeColumns+` FROM episodes WHERE id = ?`, id))
	if err == sqlErrNoRows {
		return nil, ErrNotFound
	}
	return e, err
}

// ---- 版本 / 字幕组（D4）----

// UpsertRelease 以种子 infohash（有时）或（集, 字幕组, 分辨率, 编码）为自然键。
// 返回 (id, 是否新出现)。
func (s *Store) UpsertRelease(r *Release) (int64, bool, error) {
	var id int64
	var err error
	if r.Infohash != "" {
		err = s.db.QueryRow(`SELECT id FROM releases WHERE episode_id = ? AND infohash = ?`, r.EpisodeID, r.Infohash).Scan(&id)
	} else {
		err = s.db.QueryRow(
			`SELECT id FROM releases WHERE episode_id = ? AND subgroup = ? AND resolution = ? AND codec = ? AND infohash = ''`,
			r.EpisodeID, r.Subgroup, r.Resolution, r.Codec).Scan(&id)
	}
	if err == nil {
		_, err = s.db.Exec(
			`UPDATE releases SET subgroup = ?, lang = ?, resolution = ?, codec = ?, source = ?, size_bytes = ?, magnet = ?, torrent_url = ?,
			 published_at = ?, is_default = ?, title = ?, origin = ?, pack = ?, ep_from = ?, ep_to = ? WHERE id = ?`,
			r.Subgroup, r.Lang, r.Resolution, r.Codec, r.Source, r.SizeBytes, r.Magnet, r.TorrentURL,
			r.PublishedAt, boolInt(r.IsDefault), r.Title, r.Origin, boolInt(r.Pack), r.EpFrom, r.EpTo, id)
		return id, false, err
	}
	if err != sqlErrNoRows {
		return 0, false, err
	}
	res, err := s.db.Exec(
		`INSERT INTO releases (episode_id, subgroup, lang, resolution, codec, source, size_bytes, magnet, torrent_url,
		   published_at, is_default, title, infohash, origin, first_seen_at, pack, ep_from, ep_to)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.EpisodeID, r.Subgroup, r.Lang, r.Resolution, r.Codec, r.Source, r.SizeBytes,
		r.Magnet, r.TorrentURL, r.PublishedAt, boolInt(r.IsDefault), r.Title, r.Infohash, r.Origin, now(),
		boolInt(r.Pack), r.EpFrom, r.EpTo)
	if err != nil {
		return 0, false, err
	}
	id, err = res.LastInsertId()
	return id, true, err
}

// DropUnusedReleases 删掉这部番里这些种子的发布；下载过或入过库的留着。
func (s *Store) DropUnusedReleases(workID int64, infohashes []string) error {
	if len(infohashes) == 0 {
		return nil
	}
	raw, err := json.Marshal(infohashes)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`DELETE FROM releases WHERE infohash IN (SELECT value FROM json_each(?))
		AND episode_id IN (SELECT id FROM episodes WHERE work_id = ?)
		AND NOT EXISTS (SELECT 1 FROM tasks t WHERE t.release_id = releases.id)
		AND NOT EXISTS (SELECT 1 FROM files f WHERE f.release_id = releases.id)`, string(raw), workID)
	return err
}

const releaseColumns = `r.id, r.episode_id, r.subgroup, r.lang, r.resolution, r.codec, r.source, r.size_bytes,
 r.magnet, r.torrent_url, r.published_at, r.is_default, r.title, r.infohash, r.origin, r.first_seen_at,
 r.pack, r.ep_from, r.ep_to`

// scanRelease 读 releaseColumns，extra 接在后面（下载 / 任务状态等附加列）。
func scanRelease(sc rowScanner, r *Release, extra ...any) error {
	var def, pack int
	dest := []any{&r.ID, &r.EpisodeID, &r.Subgroup, &r.Lang, &r.Resolution, &r.Codec, &r.Source,
		&r.SizeBytes, &r.Magnet, &r.TorrentURL, &r.PublishedAt, &def, &r.Title, &r.Infohash, &r.Origin, &r.FirstSeenAt,
		&pack, &r.EpFrom, &r.EpTo}
	if err := sc.Scan(append(dest, extra...)...); err != nil {
		return err
	}
	r.IsDefault = def == 1
	r.Pack = pack == 1
	return nil
}

func (s *Store) GetRelease(id int64) (*Release, error) {
	var r Release
	err := scanRelease(s.db.QueryRow(`SELECT `+releaseColumns+` FROM releases r WHERE r.id = ?`, id), &r)
	if err == sqlErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// ListReleasesForWork 一次取回作品的所有候选版本，附带下载/任务状态：各集的单集版本，和整季合集。
func (s *Store) ListReleasesForWork(workID int64) (byEpisode map[int64][]Release, packs []Release, err error) {
	rows, err := s.db.Query(
		`SELECT `+releaseColumns+`,
		        (SELECT COUNT(*) FROM files f WHERE f.release_id = r.id) AS downloaded,
		        COALESCE((SELECT t.id FROM tasks t WHERE t.release_id = r.id ORDER BY t.id DESC LIMIT 1), 0),
		        COALESCE((SELECT t.status FROM tasks t WHERE t.release_id = r.id ORDER BY t.id DESC LIMIT 1), ''),
		        COALESCE((SELECT t.progress FROM tasks t WHERE t.release_id = r.id ORDER BY t.id DESC LIMIT 1), 0)
		 FROM releases r JOIN episodes e ON e.id = r.episode_id
		 WHERE e.work_id = ?
		 ORDER BY r.published_at DESC, r.subgroup, r.resolution`, workID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	byEpisode, packs = map[int64][]Release{}, []Release{}
	for rows.Next() {
		var r Release
		var dl int
		if err := scanRelease(rows, &r, &dl, &r.TaskID, &r.TaskStatus, &r.TaskPct); err != nil {
			return nil, nil, err
		}
		r.Downloaded = dl > 0
		if r.Pack {
			packs = append(packs, r)
		} else {
			byEpisode[r.EpisodeID] = append(byEpisode[r.EpisodeID], r)
		}
	}
	return byEpisode, packs, rows.Err()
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
	WorkID      int64   `json:"work_id"`
	BgmSubject  int64   `json:"bgm_subject_id"`
	LogicalName string  `json:"logical_name"`
	Role        string  `json:"role"`
	EpisodeNo   float64 `json:"episode_no"`
	Release     struct {
		Subgroup   string `json:"subgroup"`
		Resolution string `json:"resolution"`
		Codec      string `json:"codec"`
		Source     string `json:"source"`
	} `json:"release"`
	RelPath string `json:"rel_path"`
	Size    int64  `json:"size"`
	Hash    string `json:"hash"`
	TaskID  int64  `json:"task_id"`
	AddedAt string `json:"added_at"`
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
