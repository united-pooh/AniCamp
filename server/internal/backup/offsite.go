package backup

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/united-pooh/anicamp/server/internal/library"
	"github.com/united-pooh/anicamp/server/internal/logx"
	"github.com/united-pooh/anicamp/server/internal/store"
)

const (
	keepOffsite = 3
	installKey  = "installId" // 这份数据库自己的编号，写进番剧盘备份的文件名
)

// 番剧盘可能是大家都能看的共享目录，所以只列能放上去的，没列到的一律清空：
// 以后新加的表和设置，忘了归类也不会把密钥带出去。
var (
	offsiteTables = []string{
		"users", // 密码是加盐哈希；不带上的话，恢复以后谁都登录不了
		"settings", "series", "works", "merged_works", "work_relations", "collections", "episodes",
		"all_files", "progress", "board_marks", "skip_segments", "skip_compares",
	}
	offsiteSettings = []string{
		"archiveRoot", "archiveId", installKey, "setupStep", "mikanDomain", "pollMinutes", "autoSkip", "fontDir", "fallbackFont", "ffmpegDir", "mediaDirs",
		"globalExcludes", "transcode", "catalogSyncedAt",
	}
)

// Copy 是番剧盘上最近的一份备份。
type Copy struct {
	Dir     string    `json:"dir"`
	ModTime time.Time `json:"modTime"`
}

// LastCopy 返回番剧盘上最近的一份备份；没有或者盘不在时返回 nil。只读内存，盘卡住了页面也能开。
func (s *Service) LastCopy() *Copy {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	return s.lastCopy
}

func (s *Service) setLastCopy(c *Copy) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	s.lastCopy = c
}

// copyOffsite 往番剧盘存一份去掉密钥的备份：系统盘坏了，追番记录还能找回来。
func (s *Service) copyOffsite() (bool, error) {
	if s.Offsite == nil {
		return false, nil
	}
	dir, err := s.Offsite()
	if errors.Is(err, library.ErrOffline) || errors.Is(err, store.ErrNoArchiveRoot) {
		s.setLastCopy(nil)
		return false, nil // 盘不在是另一件事，首页已经在提示；回来了再存
	}
	if err != nil {
		return false, err
	}
	id, err := s.installID()
	if err != nil {
		return false, err
	}
	list, err := ownCopies(dir, id)
	if err != nil {
		return false, err
	}
	if len(list) > 0 {
		s.setLastCopy(&Copy{dir, list[0].ModTime})
		if s.now().Sub(list[0].ModTime) < autoEvery {
			return false, nil
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	at := s.now()
	name := "anicamp-" + at.Format(stampLayout) + "-" + id + ".zip"
	if _, err := s.write(filepath.Join(dir, name), at, redact); err != nil {
		return false, err
	}
	s.setLastCopy(&Copy{dir, at})
	if list, err = ownCopies(dir, id); err != nil {
		return true, err
	}
	for _, b := range list[min(keepOffsite, len(list)):] {
		if err := os.Remove(filepath.Join(dir, b.Name)); err != nil {
			logx.L("backup").Warn("删除番剧盘上的旧备份失败", "name", b.Name, "err", err)
		}
	}
	return true, nil
}

// ownCopies 列出这份数据库自己存的备份，新的在前。别的编号是重装以前留下的，不归我们管。
func ownCopies(dir, id string) ([]Backup, error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var out []Backup
	for _, e := range entries {
		stamp, ok := strings.CutSuffix(e.Name(), "-"+id+".zip")
		if !ok {
			continue
		}
		// 时间认文件名：有的网络盘改不了文件的修改时间
		if at, err := time.ParseInLocation("anicamp-"+stampLayout, stamp, time.Local); err == nil {
			out = append(out, Backup{Name: e.Name(), ModTime: at})
		}
	}
	slices.SortFunc(out, func(a, b Backup) int { return strings.Compare(b.Name, a.Name) })
	return out, nil
}

func (s *Service) installID() (id string, err error) {
	if _, err = s.db.Exec(`INSERT OR IGNORE INTO settings (key, value) VALUES (?, lower(hex(randomblob(4))))`, installKey); err != nil {
		return "", err
	}
	err = s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, installKey).Scan(&id)
	return id, err
}

// redact 把存下来的库里不该出现在番剧盘上的东西清掉。
func redact(snap string) error {
	db, err := sql.Open("sqlite", snap)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return err
	}
	tables, err := names(rows)
	if err != nil {
		return err
	}
	// 清空时不能让触发器把删掉的内容又抄进改动记录；下次打开这个库会建回来
	if rows, err = db.Query(`SELECT name FROM sqlite_master WHERE type = 'trigger'`); err != nil {
		return err
	}
	triggers, err := names(rows)
	if err != nil {
		return err
	}
	for _, name := range triggers {
		if _, err := db.Exec(`DROP TRIGGER "` + name + `"`); err != nil {
			return err
		}
	}
	for _, name := range tables {
		if slices.Contains(offsiteTables, name) {
			continue
		}
		if _, err := db.Exec(`DELETE FROM "` + name + `"`); err != nil {
			return err
		}
	}
	if err := redactSettings(db); err != nil {
		return err
	}
	if _, err := db.Exec(`VACUUM`); err != nil { // 删掉的行还留在空闲页里，重写一遍才真的没了
		return err
	}
	return verify(db)
}

func names(rows *sql.Rows) ([]string, error) {
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

func redactSettings(db *sql.DB) error {
	var raw string
	err := db.QueryRow(`SELECT value FROM settings WHERE key = 'downloaders'`).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	args := make([]any, len(offsiteSettings))
	for i, k := range offsiteSettings {
		args[i] = k
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")
	if _, err := db.Exec(`DELETE FROM settings WHERE key NOT IN (`+marks+`) AND key NOT LIKE 'homeSeenAt:%'`, args...); err != nil {
		return err
	}
	var dl struct {
		Active string `json:"active"`
	}
	if raw == "" || json.Unmarshal([]byte(raw), &dl) != nil || dl.Active == "" {
		return nil
	}
	kept, err := json.Marshal(dl) // 只记用的是哪个下载器，地址和密码恢复后重填
	if err != nil {
		return err
	}
	_, err = db.Exec(`INSERT INTO settings (key, value) VALUES ('downloaders', ?)`, string(kept))
	return err
}

// moveAcross 把文件搬到另一块盘上：先写成临时名，写完整了再改名。
func moveAcross(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	part := filepath.Join(filepath.Dir(dst), ".tmp-backup") // 固定名字：上次断电留下的直接盖掉
	out, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(part, dst)
	}
	if err != nil {
		_ = os.Remove(part)
		return fmt.Errorf("写到 %s 失败：%w", filepath.Dir(dst), err)
	}
	return nil
}
