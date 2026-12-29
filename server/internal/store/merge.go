package store

import "fmt"

// MergeWorks 把 from 作品的下载任务、索引文件、版本、进度、收藏、自定义 RSS 并到 into（B2 关联合并），然后删掉 from。
// 章节按（类型, 集号）对上，对不上再按排序号；都对不上的章节整条搬过去。文件不动，归档目录不变。
func (s *Store) MergeWorks(from, into int64) error {
	if from == into {
		return fmt.Errorf("不能把作品合并到自己")
	}
	if _, err := s.GetWork(into); err != nil {
		return fmt.Errorf("目标作品不存在")
	}
	srcEps, err := s.ListEpisodes(from)
	if err != nil {
		return err
	}
	dstEps, err := s.ListEpisodes(into)
	if err != nil {
		return err
	}
	match := func(e Episode) int64 {
		for _, d := range dstEps {
			if d.Type == e.Type && d.EpNo == e.EpNo && e.EpNo > 0 {
				return d.ID
			}
		}
		for _, d := range dstEps {
			if d.Type == e.Type && d.Sort == e.Sort {
				return d.ID
			}
		}
		return 0
	}

	tx, err := s.pool.Begin()
	if err != nil {
		return err
	}
	exec := func(q string, args ...any) error {
		if _, err := tx.Exec(q, args...); err != nil {
			tx.Rollback()
			return err
		}
		return nil
	}
	for _, e := range srcEps {
		target := match(e)
		if target == 0 {
			if err := exec(`UPDATE episodes SET work_id = ? WHERE id = ?`, into, e.ID); err != nil {
				return err
			}
			continue
		}
		for _, q := range []string{
			`UPDATE releases SET episode_id = ? WHERE episode_id = ?`,
			`UPDATE files SET episode_id = ? WHERE episode_id = ?`,
			`UPDATE tasks SET episode_id = ? WHERE episode_id = ?`,
			// 进度按（用户, 作品, 集）唯一：目标集已有进度时保留目标的
			`UPDATE OR IGNORE progress SET episode_id = ?, work_id = ` + fmt.Sprint(into) + ` WHERE episode_id = ?`,
			`UPDATE OR IGNORE board_marks SET episode_id = ? WHERE episode_id = ?`,
		} {
			if err := exec(q, target, e.ID); err != nil {
				return err
			}
		}
		if err := exec(`DELETE FROM progress WHERE episode_id = ?`, e.ID); err != nil {
			return err
		}
	}
	for _, q := range []string{
		`UPDATE tasks SET work_id = ? WHERE work_id = ?`,
		`UPDATE files SET work_id = ? WHERE work_id = ?`,
		`UPDATE OR IGNORE progress SET work_id = ? WHERE work_id = ?`,
		`UPDATE work_rss SET work_id = ? WHERE work_id = ?`,
	} {
		if err := exec(q, into, from); err != nil {
			return err
		}
	}
	// 收藏：目标没有状态时沿用来源的；最爱取两者之一
	if err := exec(`INSERT INTO collections (user_id, work_id, status, favorite, updated_at)
		SELECT user_id, ?, status, favorite, updated_at FROM collections WHERE work_id = ?
		ON CONFLICT(user_id, work_id) DO UPDATE SET
		  status = CASE WHEN collections.status = '' THEN excluded.status ELSE collections.status END,
		  favorite = MAX(collections.favorite, excluded.favorite)`, into, from); err != nil {
		return err
	}
	if err := exec(`UPDATE works SET subgroup_pref = (SELECT subgroup_pref FROM works WHERE id = ?)
		WHERE id = ? AND subgroup_pref = ''`, from, into); err != nil {
		return err
	}
	if err := exec(`UPDATE works SET archive_dir = (SELECT archive_dir FROM works WHERE id = ?)
		WHERE id = ? AND archive_dir = ''`, from, into); err != nil {
		return err
	}
	if err := exec(`DELETE FROM works WHERE id = ?`, from); err != nil {
		return err
	}
	return tx.Commit()
}
