package store

import (
	"errors"
	"fmt"

	"github.com/united-pooh/anicamp/server/internal/archive"
)

var ErrNoArchiveRoot = errors.New("尚未设置归档根目录，请先完成首次设置")

const (
	archiveRootKey = "archiveRoot"
	mediaDirsKey   = "mediaDirs"
)

// ArchiveRoot 返回归档根目录；还没设置时报 ErrNoArchiveRoot。
func (s *Store) ArchiveRoot() (string, error) {
	root, err := s.GetSetting(archiveRootKey)
	if err == nil && root == "" {
		err = ErrNoArchiveRoot
	}
	return root, err
}

// MediaDirs 是归档目录以外的视频目录。里面的文件登记了就能放，但只读：不往里写，也不删。
func (s *Store) MediaDirs() ([]string, error) {
	var dirs []string
	err := s.GetJSON(mediaDirsKey, &dirs)
	return dirs, err
}

func (s *Store) SetMediaDirs(dirs []string) error { return s.SetJSON(mediaDirsKey, dirs) }

// LocateFile 返回文件记录和它在磁盘上的完整路径。
func (s *Store) LocateFile(id int64) (*File, string, error) {
	f, err := s.GetFile(id)
	if err != nil {
		return nil, "", err
	}
	root, err := s.ArchiveRoot()
	if err != nil {
		return f, "", err
	}
	return f, archive.Abs(root, f.Path), nil
}

// RebaseArchive 把归档根目录从 from 换成 to。文件记的是相对路径，不用改；
// 任务要交给下载器的是绝对路径，跟着换；以前在根目录外、现在在里面的文件改记相对路径。
func (s *Store) RebaseArchive(from, to string) error {
	if err := s.SetSetting(archiveRootKey, to); err != nil {
		return err
	}
	if from != "" {
		tasks, err := s.ListTasks("")
		if err != nil {
			return err
		}
		for _, t := range tasks {
			dir := archive.Abs(to, archive.Rel(from, t.SavePath))
			if t.SavePath == "" || dir == t.SavePath {
				continue
			}
			if _, err := s.db.Exec(`UPDATE tasks SET save_path = ? WHERE id = ?`, dir, t.ID); err != nil {
				return err
			}
		}
	}
	files, err := s.ListFiles()
	if err != nil {
		return err
	}
	for _, f := range files {
		if path := archive.Rel(to, archive.Abs(to, f.Path)); path != f.Path {
			if _, err := s.db.Exec(`UPDATE all_files SET path = ? WHERE id = ?`, path, f.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// WorkDirs 返回每部作品的归档目录（相对归档根目录）；还没下过的不在里面。
func (s *Store) WorkDirs() (map[string]int64, error) {
	rows, err := s.db.Query(`SELECT archive_dir, id FROM works WHERE archive_dir <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var dir string
		var id int64
		if err := rows.Scan(&dir, &id); err != nil {
			return nil, err
		}
		out[dir] = id
	}
	return out, rows.Err()
}

// WorkDir 返回这部作品的归档目录（相对归档根目录），还没下过时是空串。
func (s *Store) WorkDir(workID int64) (string, error) {
	var dir string
	err := s.db.QueryRow(`SELECT archive_dir FROM works WHERE id = ?`, workID).Scan(&dir)
	if err == sqlErrNoRows {
		return "", ErrNotFound
	}
	return dir, err
}

// ClaimWorkDir 给作品定下归档目录，定过就一直用原来那个：后来改名、聚出系列都不会分到两处。
// 名字已经被别的作品用了就加上 bgm 编号，两部同名的番不会混在一起。
func (s *Store) ClaimWorkDir(workID int64, dir string) (string, error) {
	_, err := s.db.Exec(`UPDATE works SET archive_dir = CASE
		  WHEN EXISTS (SELECT 1 FROM works o WHERE o.archive_dir = ?1 AND o.id <> ?2)
		  THEN ?1 || ' [' || CASE WHEN bgm_subject_id > 0 THEN bgm_subject_id ELSE 'w' || id END || ']'
		  ELSE ?1 END
		WHERE id = ?2 AND archive_dir = ''`, dir, workID)
	if err != nil {
		return "", err
	}
	return s.WorkDir(workID)
}

// ownPaths 是迁移的一步：以前文件只记相对任务目录的路径，这里换成相对归档根目录的；作品的目录也记下来。
// 任务已经没了的文件算不出目录，原样留着，检查文件时会列出来。
func ownPaths(db conn) error {
	st := &Store{db: db}
	root, err := st.GetSetting(archiveRootKey)
	if err != nil {
		return err
	}
	type row struct {
		id        int64
		dir, path string
	}
	read := func(q string) ([]row, error) {
		rows, err := db.Query(q)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.id, &r.dir, &r.path); err != nil {
				return nil, err
			}
			out = append(out, r)
		}
		return out, rows.Err()
	}
	files, err := read(`SELECT f.id, t.save_path, f.path FROM files f JOIN tasks t ON t.id = f.task_id WHERE t.save_path <> ''`)
	if err != nil {
		return err
	}
	for _, f := range files {
		if _, err := db.Exec(`UPDATE files SET path = ? WHERE id = ?`, archive.Rel(root, archive.Abs(f.dir, f.path)), f.id); err != nil {
			return fmt.Errorf("文件 %d：%w", f.id, err)
		}
	}
	works, err := read(`SELECT work_id, save_path, '' FROM tasks WHERE save_path <> '' ORDER BY id`)
	if err != nil {
		return err
	}
	for _, w := range works {
		if root == "" || !archive.Within(root, w.dir) {
			continue
		}
		if _, err := db.Exec(`UPDATE works SET archive_dir = ? WHERE id = ?`, archive.Rel(root, w.dir), w.id); err != nil {
			return err
		}
	}
	return nil
}
