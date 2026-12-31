package store

import "encoding/json"

// NextEpisode 是一个要播放的文件，和它所属的集、这个人看到哪了（没看过是 nil）。
type NextEpisode struct {
	File     File
	Episode  Episode
	Progress *Progress
}

// NextEpisodes 一次查齐多个文件，键是文件编号；查不到文件或集的不在结果里。
func (s *Store) NextEpisodes(userID int64, fileIDs []int64) (map[int64]NextEpisode, error) {
	ids, err := json.Marshal(fileIDs)
	if err != nil {
		return nil, err
	}
	const files = `(SELECT value FROM json_each(?))`
	byEpisode := map[int64]*NextEpisode{}
	if err := s.scanEach(func(r rowScanner) error {
		e, err := scanEpisode(r)
		if err == nil {
			byEpisode[e.ID] = &NextEpisode{Episode: *e}
		}
		return err
	}, `SELECT `+episodeColumns+` FROM episodes WHERE id IN (SELECT episode_id FROM files WHERE id IN `+files+`)`, string(ids)); err != nil {
		return nil, err
	}
	if err := s.scanEach(func(r rowScanner) error {
		p, err := scanProgress(r)
		if err != nil {
			return err
		}
		// 合并过的作品可能在别的作品名下留着同一集的进度，只认这一集自己作品的
		if n := byEpisode[p.EpisodeID]; n != nil && n.Episode.WorkID == p.WorkID {
			n.Progress = &p
		}
		return nil
	}, `SELECT `+progressColumns+` FROM progress WHERE user_id = ? AND episode_id IN (SELECT episode_id FROM files WHERE id IN `+files+`)`, userID, string(ids)); err != nil {
		return nil, err
	}
	out := make(map[int64]NextEpisode, len(fileIDs))
	err = s.scanEach(func(r rowScanner) error {
		f, err := scanFile(r)
		if err != nil {
			return err
		}
		if n := byEpisode[f.EpisodeID]; n != nil {
			out[f.ID] = NextEpisode{File: *f, Episode: n.Episode, Progress: n.Progress}
		}
		return nil
	}, `SELECT `+fileColumns+` FROM files f WHERE f.id IN `+files, string(ids))
	return out, err
}

func (s *Store) scanEach(scan func(rowScanner) error, q string, args ...any) error {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}
