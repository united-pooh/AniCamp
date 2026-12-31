// Package store 是 SQLite 存储层。
//
// 「索引即库」（D10）：媒体库的真相是这里的 files，绝不靠扫描目录推断集数。
// files 是视图，只有没删的；写要写 all_files，它还包括回收站里的。
// 表按「丢了能不能找回来」分三类，前两类不依赖第三类：
//   - 找不回来的：进度、收藏、改名、手动改绑、手动标的片头片尾
//   - 能从硬盘重建的：files（路径、对应哪一集、字幕组）
//   - 能从网上重取的：bgm 资料、releases、tasks
package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/united-pooh/anicamp/server/internal/trace"
)

type Store struct {
	db            conn
	pool          *sql.DB
	by            *Source // 写进去的改动记在谁名下，见 For
	beforeUpgrade func(db *sql.DB, from int) error
}

// conn 是普通连接和事务共有的部分：同一套存取方法放在事务里也能用（见 Batch）。
type conn interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// Option 调整打开数据库的方式。
type Option func(*Store)

// BeforeUpgrade 在旧版本的库升级之前调用 fn，from 是升级前的版本；fn 报错就不升级，库保持原样。
func BeforeUpgrade(fn func(db *sql.DB, from int) error) Option {
	return func(s *Store) { s.beforeUpgrade = fn }
}

func Open(path string, opts ...Option) (*Store, error) {
	dsn := fmt.Sprintf(
		"file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)",
		path,
	)
	driver := "sqlite"
	if trace.Enabled() {
		var err error
		if driver, err = trace.SQLDriver(driver); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, err
	}
	// 单机自用：单连接避免写锁竞争，WAL 下读也不受影响。
	db.SetMaxOpenConns(1)
	s := &Store{db: db, pool: db}
	for _, opt := range opts {
		opt(s)
	}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.pool.Close() }

func (s *Store) DB() *sql.DB { return s.pool }

// Batch 把 fn 里的写入放进一个事务：一次落盘，不必每条各写一次。fn 只能用传给它的 st，
// 也不要在里面等网络——全库只有一个连接，事务没结束别的查询都得等。
func (s *Store) Batch(fn func(st *Store) error) error {
	tx, err := s.pool.Begin()
	if err != nil {
		return err
	}
	if err := sign(tx, s.by, func() error { return fn(&Store{db: tx, pool: s.pool, by: s.by}) }); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// migrate 建表并升级到最新版本。所有步骤在一个事务里：有一步失败，库就停在原来的版本。
func (s *Store) migrate() error {
	var version, tables int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table'`).Scan(&tables); err != nil {
		return err
	}
	if tables > 0 && version < len(migrations) && s.beforeUpgrade != nil {
		if err := s.beforeUpgrade(s.pool, version); err != nil {
			return fmt.Errorf("升级前备份失败，没有升级：%w", err)
		}
	}
	err := s.Batch(func(st *Store) error {
		if version == 0 { // 后来不用的表已经删了，别再建出来
			if _, err := st.db.Exec(schema); err != nil {
				return err
			}
		}
		if version < len(migrations) {
			if err := stopRecording(st.db); err != nil {
				return err
			}
		}
		for i := version; i < len(migrations); i++ {
			for _, stmt := range migrations[i] {
				if _, err := st.db.Exec(stmt); err != nil {
					return fmt.Errorf("迁移 %d 失败（%s）：%w", i+1, strings.TrimSpace(stmt), err)
				}
			}
			if fn := migrationFuncs[i]; fn != nil {
				if err := fn(st.db); err != nil {
					return fmt.Errorf("迁移 %d 失败：%w", i+1, err)
				}
			}
			if _, err := st.db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
				return err
			}
		}
		return recordChanges(st.db)
	})
	if err == nil && tables > 0 && version < len(migrations) {
		_, _ = s.pool.Exec(`VACUUM`) // 把升级腾出来的空间还给硬盘；没做成只是文件大一点
	}
	return err
}

// migrationFuncs[i] 是 migrations[i] 里 SQL 写不了的部分，跟在它后面跑。
var migrationFuncs = map[int]func(db conn) error{9: ownPaths}

// magnetFromHash 挑出能从 infohash 拼回来的磁链。
const magnetFromHash = `length(infohash) = 40 AND lower(substr(magnet, 1, 60)) = 'magnet:?xt=urn:btih:' || infohash
 AND substr(magnet, 61, 1) IN ('', '&')`

// migrations[i] 把库从版本 i 升到 i+1。只追加，不改已发布的条目。
var migrations = [][]string{
	// v0.3：bgm 真实数据、收藏状态、下载源对应、更新检测、封面、跳过片头片尾。
	{
		`ALTER TABLE works ADD COLUMN title_override TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE works ADD COLUMN mikan_id INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE works ADD COLUMN tmdb_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE works ADD COLUMN mal_id INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE works ADD COLUMN air_end TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE works ADD COLUMN auto_download INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE works ADD COLUMN exclude_json TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE works ADD COLUMN source_state TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE works ADD COLUMN source_candidates TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE works ADD COLUMN source_error TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE works ADD COLUMN releases_at TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE works ADD COLUMN synced_at TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE works ADD COLUMN episodes_at TEXT NOT NULL DEFAULT ''`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_works_bgm ON works(bgm_subject_id) WHERE bgm_subject_id > 0`,
		`ALTER TABLE series ADD COLUMN locked INTEGER NOT NULL DEFAULT 0`,

		`ALTER TABLE episodes ADD COLUMN title_orig TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE episodes ADD COLUMN air_at TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE episodes ADD COLUMN still_url TEXT NOT NULL DEFAULT ''`,

		`ALTER TABLE releases ADD COLUMN title TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE releases ADD COLUMN infohash TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE releases ADD COLUMN origin TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE releases ADD COLUMN first_seen_at TEXT NOT NULL DEFAULT ''`,
		`CREATE INDEX IF NOT EXISTS idx_releases_hash ON releases(infohash)`,

		`CREATE TABLE IF NOT EXISTS collections (
		   user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		   work_id    INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
		   status     TEXT NOT NULL DEFAULT '',
		   favorite   INTEGER NOT NULL DEFAULT 0,
		   updated_at TEXT NOT NULL,
		   PRIMARY KEY (user_id, work_id)
		 )`,
		`INSERT OR IGNORE INTO collections (user_id, work_id, status, favorite, updated_at)
		   SELECT user_id, work_id, 'doing', 0, created_at FROM follows`,

		`CREATE TABLE IF NOT EXISTS work_rss (
		   id         INTEGER PRIMARY KEY AUTOINCREMENT,
		   work_id    INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
		   url        TEXT NOT NULL,
		   is_backup  INTEGER NOT NULL DEFAULT 0,
		   created_at TEXT NOT NULL
		 )`,

		`CREATE TABLE IF NOT EXISTS board_marks (
		   user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		   episode_id INTEGER NOT NULL REFERENCES episodes(id) ON DELETE CASCADE,
		   grp        TEXT NOT NULL,
		   since      TEXT NOT NULL,
		   PRIMARY KEY (user_id, episode_id, grp)
		 )`,

		`CREATE TABLE IF NOT EXISTS skip_segments (
		   id         INTEGER PRIMARY KEY AUTOINCREMENT,
		   file_id    INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
		   kind       TEXT NOT NULL,
		   start_sec  REAL NOT NULL,
		   end_sec    REAL NOT NULL,
		   source     TEXT NOT NULL,
		   created_at TEXT NOT NULL,
		   UNIQUE (file_id, kind, source)
		 )`,
	},
	// v0.3.1：订阅规则的集数区间（D5）。0 表示不限。
	{
		`ALTER TABLE works ADD COLUMN auto_ep_from REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE works ADD COLUMN auto_ep_to REAL NOT NULL DEFAULT 0`,
	},
	// 没有首播日期的关联作品曾被默认成「已完结」，导致没日期的集全算已播出。
	{
		`UPDATE works SET status = 'NOT_YET_RELEASED' WHERE bgm_subject_id > 0 AND air_date = '' AND status = 'FINISHED'`,
	},
	// 整季合集（§5.2）：以前拉取时直接丢掉，现在存下来供「批量下载 · 合集」选。
	{
		`ALTER TABLE releases ADD COLUMN pack INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE releases ADD COLUMN ep_from REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE releases ADD COLUMN ep_to REAL NOT NULL DEFAULT 0`,
	},
	// 用户自己传的剧照 / 海报 / 背景图：记下版本号（上传时的 unix 秒），0 = 没有。同步元数据时不会动它。
	{
		`ALTER TABLE episodes ADD COLUMN still_custom INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE works ADD COLUMN cover_custom INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE works ADD COLUMN banner_custom INTEGER NOT NULL DEFAULT 0`,
	},
	// 「这一集 / 这个版本有没有文件、有没有任务」每个列表都要查，没有索引就得逐行翻整张表。
	{
		`CREATE INDEX IF NOT EXISTS idx_files_episode ON files(episode_id, role)`,
		`CREATE INDEX IF NOT EXISTS idx_files_release ON files(release_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_release ON tasks(release_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_work ON tasks(work_id, status)`,
		// 首页只要「哪一集有哪些字幕组」：全在索引里，不用去读带种子链接的整行
		`DROP INDEX IF EXISTS idx_releases_ep`,
		`CREATE INDEX IF NOT EXISTS idx_releases_group ON releases(episode_id, pack, subgroup)`,
	},
	// 从任务列表移除：视频的存放目录记在任务上，所以有文件的任务只标记、不删行。
	{
		`ALTER TABLE tasks ADD COLUMN dismissed INTEGER NOT NULL DEFAULT 0`,
	},
	// 哪两个文件比对过片头 / 片尾指纹（D23）：没有片头的集不用每次打开都重算，有新集入库时只比新的。
	{
		`CREATE TABLE IF NOT EXISTS skip_compares (
		   file_a INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
		   file_b INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
		   kind   TEXT NOT NULL,
		   PRIMARY KEY (file_a, file_b, kind)
		 )`,
		`CREATE INDEX IF NOT EXISTS idx_skip_compares_b ON skip_compares(file_b)`,
	},
	// MCP：改过的标题和简介单独存（同步不会冲掉），修改记录和访问令牌。
	// 记录不设外键：作品删了，改过什么仍然要查得到。
	{
		`ALTER TABLE works ADD COLUMN summary_override TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE episodes ADD COLUMN title_override TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE episodes ADD COLUMN summary_override TEXT NOT NULL DEFAULT ''`,
		`CREATE TABLE mcp_calls (
		   id       INTEGER PRIMARY KEY AUTOINCREMENT,
		   at       TEXT NOT NULL,
		   user_id  INTEGER NOT NULL,
		   username TEXT NOT NULL,
		   source   TEXT NOT NULL,
		   model    TEXT NOT NULL DEFAULT '',
		   prompt   TEXT NOT NULL DEFAULT '',
		   reason   TEXT NOT NULL DEFAULT '',
		   tool     TEXT NOT NULL,
		   args     TEXT NOT NULL DEFAULT '',
		   status   TEXT NOT NULL,
		   result   TEXT NOT NULL DEFAULT '',
		   error    TEXT NOT NULL DEFAULT ''
		 )`,
		`CREATE TABLE mcp_changes (
		   id        INTEGER PRIMARY KEY AUTOINCREMENT,
		   call_id   INTEGER NOT NULL,
		   kind      TEXT NOT NULL,
		   object_id INTEGER NOT NULL,
		   object    TEXT NOT NULL,
		   field     TEXT NOT NULL,
		   before    TEXT NOT NULL,
		   after     TEXT NOT NULL,
		   restore   TEXT NOT NULL,
		   applied   TEXT NOT NULL,
		   undone_at TEXT NOT NULL DEFAULT '',
		   undone_by TEXT NOT NULL DEFAULT ''
		 )`,
		`CREATE INDEX idx_mcp_changes_call ON mcp_changes(call_id)`,
		`CREATE TABLE mcp_tokens (
		   id           INTEGER PRIMARY KEY AUTOINCREMENT,
		   user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		   name         TEXT NOT NULL,
		   hash         TEXT NOT NULL UNIQUE,
		   tail         TEXT NOT NULL,
		   can_write    INTEGER NOT NULL DEFAULT 0,
		   created_at   TEXT NOT NULL,
		   last_used_at TEXT NOT NULL DEFAULT ''
		 )`,
	},
	// 文件自己记路径和版本信息，不再靠下载任务和发布列表；作品记住自己的归档目录。
	{
		`ALTER TABLE files RENAME COLUMN rel_path TO path`,
		`ALTER TABLE files ADD COLUMN subgroup TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE files ADD COLUMN lang TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE files ADD COLUMN resolution TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE files ADD COLUMN codec TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE files ADD COLUMN source TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE files ADD COLUMN infohash TEXT NOT NULL DEFAULT ''`,
		`UPDATE files SET (subgroup, lang, resolution, codec, source, infohash) =
		   (SELECT subgroup, lang, resolution, codec, source, infohash FROM releases r WHERE r.id = files.release_id)
		 WHERE EXISTS (SELECT 1 FROM releases r WHERE r.id = files.release_id)`,
		`ALTER TABLE works ADD COLUMN archive_dir TEXT NOT NULL DEFAULT ''`,
	},
	// 用户确认过这个文件就是这一集：文件名看着像别的集也不再问。
	{
		`ALTER TABLE files ADD COLUMN ep_confirmed INTEGER NOT NULL DEFAULT 0`,
	},
	// 移出媒体库的番留着记录；合并掉的番记住并到了哪部。同步再取到它们时不会又冒出来。
	{
		`ALTER TABLE works ADD COLUMN removed_at TEXT NOT NULL DEFAULT ''`,
		`CREATE TABLE merged_works (
		   bgm_subject_id INTEGER PRIMARY KEY,
		   title          TEXT NOT NULL,
		   work_id        INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
		   merged_at      TEXT NOT NULL
		 )`,
	},
	// 回收站：删掉的文件先留着，记录和 files 一样，恢复时原样放回。
	{
		`CREATE TABLE trash (
		   id           INTEGER PRIMARY KEY,
		   work_id      INTEGER NOT NULL REFERENCES works(id) ON DELETE CASCADE,
		   episode_id   INTEGER NOT NULL,
		   role         TEXT NOT NULL,
		   path         TEXT NOT NULL,
		   logical_name TEXT NOT NULL,
		   size_bytes   INTEGER NOT NULL,
		   hash         TEXT NOT NULL,
		   added_at     TEXT NOT NULL,
		   subgroup     TEXT NOT NULL,
		   lang         TEXT NOT NULL,
		   resolution   TEXT NOT NULL,
		   codec        TEXT NOT NULL,
		   source       TEXT NOT NULL,
		   infohash     TEXT NOT NULL,
		   ep_confirmed INTEGER NOT NULL,
		   trash_path   TEXT NOT NULL,
		   deleted_at   TEXT NOT NULL
		 )`,
	},
	// 用户自己加进媒体库的番，和同步放送表、补系列时带进来的分得开。
	{
		`ALTER TABLE works ADD COLUMN added_at TEXT NOT NULL DEFAULT ''`,
	},
	// 磁链里只有种子校验值每条不同，后面的服务器列表几千条都一样：列表只存一份，磁链用的时候拼。
	// follows、subscriptions 早就换成了 collections 和作品自己的设置。
	{
		`CREATE TABLE magnet_params (id INTEGER PRIMARY KEY, params TEXT NOT NULL UNIQUE)`,
		`ALTER TABLE releases ADD COLUMN magnet_params INTEGER NOT NULL DEFAULT 0`,
		`INSERT INTO magnet_params (params) SELECT DISTINCT substr(magnet, 61) FROM releases WHERE length(magnet) > 60 AND ` + magnetFromHash,
		`UPDATE releases SET magnet = '', magnet_params = COALESCE((SELECT id FROM magnet_params WHERE params = substr(magnet, 61)), 0)
		 WHERE ` + magnetFromHash,
		`DROP TABLE IF EXISTS follows`,
		`DROP TABLE IF EXISTS subscriptions`,
	},
	// 删掉的文件不再搬去另一张表，原地标记：搬一次就会丢没抄到的，挂在文件上的片头片尾标记也跟着没了。
	// files 从此是只读的视图，只看得到没删的；写都写 all_files。
	{
		`ALTER TABLE files RENAME TO all_files`,
		`ALTER TABLE all_files ADD COLUMN trash_path TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE all_files ADD COLUMN trashed_at TEXT NOT NULL DEFAULT ''`,
		`INSERT INTO all_files (id, work_id, episode_id, role, path, logical_name, size_bytes, hash, added_at,
		   subgroup, lang, resolution, codec, source, infohash, ep_confirmed, trash_path, trashed_at)
		 SELECT id, work_id, episode_id, role, path, logical_name, size_bytes, hash, added_at,
		   subgroup, lang, resolution, codec, source, infohash, ep_confirmed, trash_path, deleted_at FROM trash`,
		`DROP TABLE trash`,
		`CREATE VIEW files AS SELECT * FROM all_files WHERE trashed_at = ''`,
	},
	// 改动记录，见 events.go。不设外键：番删了，改过什么仍然要查得到。
	{
		`CREATE TABLE events (
		   id         INTEGER PRIMARY KEY AUTOINCREMENT,
		   at         TEXT NOT NULL,
		   op         INTEGER NOT NULL DEFAULT 0,
		   user_id    INTEGER NOT NULL DEFAULT 0,
		   who        TEXT NOT NULL DEFAULT '',
		   via        TEXT NOT NULL DEFAULT '',
		   client     TEXT NOT NULL DEFAULT '',
		   what       TEXT NOT NULL DEFAULT '',
		   kind       TEXT NOT NULL,
		   action     TEXT NOT NULL,
		   object_id  INTEGER NOT NULL,
		   work_id    INTEGER NOT NULL,
		   episode_id INTEGER NOT NULL,
		   owner_id   INTEGER NOT NULL,
		   before     TEXT NOT NULL,
		   after      TEXT NOT NULL
		 )`,
		`CREATE INDEX idx_events_work ON events(work_id, id)`,
		`CREATE INDEX idx_events_at ON events(at)`,
	},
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
