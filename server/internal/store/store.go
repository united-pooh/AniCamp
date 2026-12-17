// Package store 是 SQLite 存储层。
//
// 「索引即库」（D10）：媒体库的真相是这里的 files 表 + 各作品目录下的 manifest.json，
// 绝不靠扫描目录推断集数。两者不一致时以 DB 为准，可用 C7 的一致性校验重建 manifest。
package store

import (
	"database/sql"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct{ db *sql.DB }

func Open(path string) (*Store, error) {
	dsn := fmt.Sprintf(
		"file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)",
		path,
	)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// 单机自用：单连接避免写锁竞争，WAL 下读也不受影响。
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) DB() *sql.DB { return s.db }

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func (s *Store) migrate() error {
	_, err := s.db.Exec(schema)
	return err
}

const schema = `
CREATE TABLE IF NOT EXISTS users (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  username      TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  is_admin      INTEGER NOT NULL DEFAULT 0,
  created_at    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
  token      TEXT PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  expires_at TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS series (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  name       TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS works (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,
  series_id      INTEGER REFERENCES series(id) ON DELETE SET NULL,
  sort_order     INTEGER NOT NULL DEFAULT 0,
  bgm_subject_id INTEGER NOT NULL DEFAULT 0,
  anilist_id     INTEGER NOT NULL DEFAULT 0,
  title_cn       TEXT NOT NULL DEFAULT '',
  title_orig     TEXT NOT NULL DEFAULT '',
  title_romaji   TEXT NOT NULL DEFAULT '',
  cover_url      TEXT NOT NULL DEFAULT '',
  banner_url     TEXT NOT NULL DEFAULT '',
  accent_color   TEXT NOT NULL DEFAULT '',
  year           INTEGER NOT NULL DEFAULT 0,
  season         TEXT NOT NULL DEFAULT '',
  air_date       TEXT NOT NULL DEFAULT '',
  weekday        INTEGER NOT NULL DEFAULT 0,
  air_time       TEXT NOT NULL DEFAULT '',
  episodes_count INTEGER NOT NULL DEFAULT 0,
  summary        TEXT NOT NULL DEFAULT '',
  tags           TEXT NOT NULL DEFAULT '[]',
  rating         REAL NOT NULL DEFAULT 0,
  popularity     INTEGER NOT NULL DEFAULT 0,
  studio         TEXT NOT NULL DEFAULT '',
  format         TEXT NOT NULL DEFAULT '',
  status         TEXT NOT NULL DEFAULT '',
  subgroup_pref  TEXT NOT NULL DEFAULT '',
  created_at     TEXT NOT NULL,
  updated_at     TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_works_anilist ON works(anilist_id) WHERE anilist_id > 0;

CREATE TABLE IF NOT EXISTS work_relations (
  work_id         INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
  related_work_id INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
  relation_type   TEXT NOT NULL,
  PRIMARY KEY (work_id, related_work_id, relation_type)
);

CREATE TABLE IF NOT EXISTS follows (
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  work_id    INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
  created_at TEXT NOT NULL,
  PRIMARY KEY (user_id, work_id)
);

CREATE TABLE IF NOT EXISTS episodes (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  work_id      INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
  bgm_ep_id    INTEGER NOT NULL DEFAULT 0,
  type         INTEGER NOT NULL DEFAULT 0,
  sort         REAL NOT NULL DEFAULT 0,
  ep_no        REAL NOT NULL DEFAULT 0,
  title        TEXT NOT NULL DEFAULT '',
  summary      TEXT NOT NULL DEFAULT '',
  duration_sec INTEGER NOT NULL DEFAULT 0,
  air_date     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_episodes_work ON episodes(work_id, type, sort);

CREATE TABLE IF NOT EXISTS releases (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  episode_id   INTEGER NOT NULL REFERENCES episodes(id) ON DELETE CASCADE,
  subgroup     TEXT NOT NULL DEFAULT '',
  lang         TEXT NOT NULL DEFAULT '',
  resolution   TEXT NOT NULL DEFAULT '',
  codec        TEXT NOT NULL DEFAULT '',
  source       TEXT NOT NULL DEFAULT '',
  size_bytes   INTEGER NOT NULL DEFAULT 0,
  magnet       TEXT NOT NULL DEFAULT '',
  torrent_url  TEXT NOT NULL DEFAULT '',
  published_at TEXT NOT NULL DEFAULT '',
  is_default   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_releases_ep ON releases(episode_id);

CREATE TABLE IF NOT EXISTS tasks (
  id               INTEGER PRIMARY KEY AUTOINCREMENT,
  work_id          INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
  episode_id       INTEGER NOT NULL REFERENCES episodes(id) ON DELETE CASCADE,
  release_id       INTEGER NOT NULL REFERENCES releases(id) ON DELETE CASCADE,
  downloader       TEXT NOT NULL,
  external_id      TEXT NOT NULL DEFAULT '',
  save_path        TEXT NOT NULL DEFAULT '',
  status           TEXT NOT NULL DEFAULT 'waiting',
  progress         REAL NOT NULL DEFAULT 0,
  speed_bps        INTEGER NOT NULL DEFAULT 0,
  downloaded_bytes INTEGER NOT NULL DEFAULT 0,
  total_bytes      INTEGER NOT NULL DEFAULT 0,
  error            TEXT NOT NULL DEFAULT '',
  files_json       TEXT NOT NULL DEFAULT '[]',
  is_collection    INTEGER NOT NULL DEFAULT 0,
  created_at       TEXT NOT NULL,
  updated_at       TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status, updated_at);

CREATE TABLE IF NOT EXISTS files (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  work_id      INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
  episode_id   INTEGER NOT NULL DEFAULT 0,
  release_id   INTEGER NOT NULL DEFAULT 0,
  role         TEXT NOT NULL DEFAULT 'main',
  rel_path     TEXT NOT NULL,
  logical_name TEXT NOT NULL DEFAULT '',
  size_bytes   INTEGER NOT NULL DEFAULT 0,
  hash         TEXT NOT NULL DEFAULT '',
  task_id      INTEGER NOT NULL DEFAULT 0,
  added_at     TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_files_work ON files(work_id, role);
CREATE INDEX IF NOT EXISTS idx_files_task ON files(task_id);

CREATE TABLE IF NOT EXISTS progress (
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  work_id      INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
  episode_id   INTEGER NOT NULL REFERENCES episodes(id) ON DELETE CASCADE,
  file_id      INTEGER NOT NULL DEFAULT 0,
  position_sec REAL NOT NULL DEFAULT 0,
  duration_sec REAL NOT NULL DEFAULT 0,
  finished     INTEGER NOT NULL DEFAULT 0,
  updated_at   TEXT NOT NULL,
  PRIMARY KEY (user_id, work_id, episode_id)
);

CREATE TABLE IF NOT EXISTS subscriptions (
  id              INTEGER PRIMARY KEY AUTOINCREMENT,
  work_id         INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
  subgroup_pref   TEXT NOT NULL DEFAULT '',
  exclude_json    TEXT NOT NULL DEFAULT '[]',
  enabled         INTEGER NOT NULL DEFAULT 1,
  last_checked_at TEXT NOT NULL DEFAULT '',
  created_at      TEXT NOT NULL
);
`
