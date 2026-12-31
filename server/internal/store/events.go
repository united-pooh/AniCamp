package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// 改动记录：番、视频、收藏、下载……每次变化记一条，写着什么时候、谁、从什么改成什么。
//
// 由数据库的触发器自动记，和改动在同一个事务里，不靠每处代码自己写，也就不会漏。
// 它只用来查，现在的数据仍以各张表为准；某一条没记上或清掉了，不影响任何功能。

const (
	EventWork       = "work"
	EventEpisode    = "episode"
	EventFile       = "file"
	EventTask       = "task"
	EventCollection = "collection"
	EventProgress   = "progress"
	EventSkip       = "skip"
	EventMerge      = "merge"

	EventAdd    = "add"
	EventEdit   = "edit"
	EventRemove = "remove"

	// 从哪里改的
	ViaWeb  = "web"
	ViaAI   = "ai"
	ViaAuto = "auto" // 后台自己做的
)

type Event struct {
	ID        int64          `json:"id"`
	At        string         `json:"at"`
	Op        int64          `json:"op"` // 同一次操作里的几条相同；0 = 没说
	UserID    int64          `json:"-"`
	Who       string         `json:"who"`    // 用户名
	Via       string         `json:"via"`    // 空 = 没说是从哪里改的
	Client    string         `json:"client"` // Via 是 ai 时，用的哪个令牌
	What      string         `json:"what"`   // 当时在做什么，如「合并作品」
	Kind      string         `json:"kind"`
	Action    string         `json:"action"`
	ObjectID  int64          `json:"objectId"`
	WorkID    int64          `json:"workId"`
	EpisodeID int64          `json:"episodeId"`
	Work      string         `json:"work"`    // 番现在的名字，删了就是空
	Episode   string         `json:"episode"` // 哪一集，删了就是空
	Before    map[string]any `json:"before"`  // 改动只有变了的列（和认得出是哪个文件的列）；加入和删除是整行，空的不写
	After     map[string]any `json:"after"`
}

// ---- 谁改的 ----

// Source 说明改动是谁、在做什么时发生的。
type Source struct {
	UserID int64
	Who    string
	Via    string
	Client string
	What   string
	Op     int64
}

type sourceKey struct{}

// WithSource 让 ctx 带上来源，之后用 For(ctx) 写的都记在它名下。
func WithSource(ctx context.Context, src *Source) context.Context {
	return context.WithValue(ctx, sourceKey{}, src)
}

// Background 是后台任务用的来源，what 是它在做什么。
func Background(ctx context.Context, what string) context.Context {
	return WithSource(ctx, &Source{Via: ViaAuto, What: what, Op: NewOp()})
}

// Doing 换个说法说明在做什么，还是同一个人、同一次操作。
func Doing(ctx context.Context, what string) context.Context {
	var src Source
	if by := SourceOf(ctx); by != nil {
		src = *by
	}
	src.What = what
	return WithSource(ctx, &src)
}

func SourceOf(ctx context.Context) *Source {
	src, _ := ctx.Value(sourceKey{}).(*Source)
	return src
}

// NewOp 给一次操作编号：同一次操作里改的几样东西靠它归到一起。
func NewOp() int64 { return time.Now().UnixMicro() }

// For 返回同一个库，但写进去的改动记在 ctx 带的来源名下；ctx 没带来源时就是 s 自己。
func (s *Store) For(ctx context.Context) *Store { return s.As(SourceOf(ctx)) }

// As 同 For，直接给来源。
func (s *Store) As(src *Source) *Store {
	if src == nil || src == s.by {
		return s
	}
	st := *s
	st.by = src
	if _, inTx := s.db.(*sql.Tx); !inTx {
		st.db = signed{s.pool, src}
	}
	return &st
}

// signed 给单条写入署名：写完在同一个事务里补上是谁。读还是直接读。
type signed struct {
	*sql.DB
	by *Source
}

func (c signed) Exec(query string, args ...any) (res sql.Result, err error) {
	tx, err := c.Begin()
	if err != nil {
		return nil, err
	}
	err = sign(tx, c.by, func() error {
		res, err = tx.Exec(query, args...)
		return err
	})
	if err != nil {
		tx.Rollback()
		return nil, err
	}
	return res, tx.Commit()
}

// sign 把 write 期间新记下的都署上 by。全库只有一个连接，这期间不会混进别人的。
func sign(tx *sql.Tx, by *Source, write func() error) error {
	if by == nil {
		return write()
	}
	var last int64
	if err := tx.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM events`).Scan(&last); err != nil {
		return err
	}
	if err := write(); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE events SET op = ?, user_id = ?, who = ?, via = ?, client = ?, what = ? WHERE id > ?`,
		by.Op, by.UserID, by.Who, by.Via, by.Client, by.What, last)
	return err
}

// ---- 自动记 ----

// eventTable 说明一张表怎么记。列都从数据库里现查，以后加了列自动会记。
type eventTable struct {
	table, kind string
	id          string   // 认这一行用的列
	work        string   // 哪部番、哪一集、归哪个用户；%s 换成 OLD 或 NEW
	episode     string   //
	owner       string   //
	when        string   // 只记满足它的行
	noAdd       string   // 新增时满足它的不记
	only        []string // 非空时，只有这几列变了才记
	ignore      []string // 只有这些变了不记：变得太频繁，或者随时能重取
	hide        []string // 从来不写进记录：又长又能重取
	keep        []string // 没变也写上：不写就认不出改的是哪一个
}

var eventTables = []eventTable{
	{
		table: "works", kind: EventWork, id: "id", work: "%s.id", episode: "0", owner: "0",
		ignore: []string{"updated_at", "synced_at", "releases_at", "episodes_at", "rating", "popularity", "source_error", "air_time"},
		hide:   []string{"summary", "tags", "source_candidates"},
	},
	{ // 章节表从 bgm 来，几百集一起进来的不记；挪了集号、改过标题才记
		table: "episodes", kind: EventEpisode, id: "id", work: "%s.work_id", episode: "%s.id", owner: "0", noAdd: "1",
		only: []string{"work_id", "bgm_ep_id", "type", "sort", "ep_no", "title_override", "summary_override", "still_custom"},
		hide: []string{"summary"},
	},
	{
		table: "all_files", kind: EventFile, id: "id", work: "%s.work_id", episode: "%s.episode_id", owner: "0",
		keep:   []string{"path"},
		ignore: []string{"hash", "release_id", "task_id"}, // 后两个会随发布和下载任务的清理变空
	},
	{
		table: "tasks", kind: EventTask, id: "id", work: "%s.work_id", episode: "%s.episode_id", owner: "0",
		ignore: []string{"progress", "speed_bps", "downloaded_bytes", "total_bytes", "updated_at"},
		hide:   []string{"files_json"},
	},
	{
		table: "collections", kind: EventCollection, id: "work_id", work: "%s.work_id", episode: "0", owner: "%s.user_id",
		ignore: []string{"updated_at"},
	},
	{ // 播放时每隔几秒存一次位置，只记看完没有；清掉的进度整行留着
		table: "progress", kind: EventProgress, id: "episode_id", work: "%s.work_id", episode: "%s.episode_id", owner: "%s.user_id",
		noAdd: "NEW.finished = 0", only: []string{"finished", "work_id", "episode_id"},
	},
	{ // 自动查到的随时能重取，只记手动标的
		table: "skip_segments", kind: EventSkip, id: "file_id", owner: "0", keep: []string{"kind", "start_sec", "end_sec"}, when: "%s.source = 'manual'",
		work:    "(SELECT work_id FROM all_files WHERE id = %s.file_id)",
		episode: "(SELECT episode_id FROM all_files WHERE id = %s.file_id)",
	},
	{table: "merged_works", kind: EventMerge, id: "bgm_subject_id", work: "%s.work_id", episode: "0", owner: "0"},
}

// notRecorded 是不记的表和原因。
var notRecorded = map[string]string{
	"users":          "有密码",
	"sessions":       "登录状态",
	"settings":       "有密码和密钥；改了哪一项看操作日志",
	"work_rss":       "链接里常带个人密钥",
	"mcp_tokens":     "访问令牌",
	"mcp_calls":      "本身就是记录",
	"mcp_changes":    "本身就是记录",
	"events":         "本身就是记录",
	"releases":       "发布列表，随时能重取",
	"magnet_params":  "发布列表的一部分",
	"series":         "归属变了会记在番上",
	"work_relations": "从 bgm 来，随时能重取",
	"board_marks":    "首页的「新」标记",
	"skip_compares":  "哪两个文件比对过片头，丢了重算",
}

// recordChanges 建好触发器；列变了就重建。
func recordChanges(db conn) error {
	have, err := recorders(db)
	if err != nil {
		return err
	}
	for _, t := range eventTables {
		cols, err := columnsOf(db, t.table)
		if err != nil {
			return err
		}
		for name, text := range t.triggers(cols) {
			if have[name] != text {
				if _, err := db.Exec(`DROP TRIGGER IF EXISTS ` + name); err != nil {
					return err
				}
				if _, err := db.Exec(text); err != nil {
					return fmt.Errorf("改动记录 %s：%w", name, err)
				}
			}
			delete(have, name)
		}
	}
	return drop(db, have) // 不再记的表
}

// stopRecording 在升级前去掉触发器：搬数据不算改动，触发器用到的列也才删得掉。升级完由 recordChanges 建回来。
func stopRecording(db conn) error {
	have, err := recorders(db)
	if err != nil {
		return err
	}
	return drop(db, have)
}

func drop(db conn, triggers map[string]string) error {
	for name := range triggers {
		if _, err := db.Exec(`DROP TRIGGER ` + name); err != nil {
			return err
		}
	}
	return nil
}

// recorders 是库里现有的触发器：名字和建它的语句。
func recorders(db conn) (map[string]string, error) {
	rows, err := db.Query(`SELECT name, sql FROM sqlite_master WHERE type = 'trigger' AND name GLOB 'event_*'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var name, text string
		if err := rows.Scan(&name, &text); err != nil {
			return nil, err
		}
		out[name] = text
	}
	return out, rows.Err()
}

func columnsOf(db conn, table string) ([]string, error) {
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return nil, err
	}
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

func (t eventTable) triggers(cols []string) map[string]string {
	var all, watched []string
	for _, c := range cols {
		if slices.Contains(t.hide, c) {
			continue
		}
		all = append(all, c)
		if len(t.only) > 0 && !slices.Contains(t.only, c) || slices.Contains(t.ignore, c) {
			continue
		}
		watched = append(watched, c)
	}
	on := func(expr, row string) string { return strings.ReplaceAll(expr, "%s", row) }
	record := func(action, row, before, after string) string {
		return fmt.Sprintf(` BEGIN
 INSERT INTO events (at, kind, action, object_id, work_id, episode_id, owner_id, before, after)
 VALUES (strftime('%%Y-%%m-%%dT%%H:%%M:%%SZ', 'now'), '%s', '%s', %s.%s, COALESCE(%s, 0), COALESCE(%s, 0), %s, %s, %s);
END`, t.kind, action, row, t.id, on(t.work, row), on(t.episode, row), on(t.owner, row), before, after)
	}
	when := func(row string, more ...string) string {
		if t.when != "" {
			more = append(more, on(t.when, row))
		}
		if len(more) == 0 {
			return ""
		}
		return " WHEN " + strings.Join(more, " AND ")
	}
	// row 是整行，空的不写
	row := func(r string) string {
		parts := make([]string, len(all))
		for i, c := range all {
			parts[i] = fmt.Sprintf("SELECT '%s' k, %s.%s v", c, r, c)
		}
		return `(SELECT json_group_object(k, v) FROM (` + strings.Join(parts, " UNION ALL ") + `)
   WHERE v IS NOT NULL AND v IS NOT '' AND v IS NOT 0 AND v IS NOT '[]')`
	}
	// diff 只有变了的列
	parts, changed := make([]string, len(watched)), make([]string, len(watched))
	for i, c := range watched {
		parts[i] = fmt.Sprintf("SELECT '%s' k, OLD.%s b, NEW.%s a", c, c, c)
		changed[i] = fmt.Sprintf("OLD.%s IS NOT NEW.%s", c, c)
	}
	diff := func(v string) string {
		return `(SELECT json_group_object(k, ` + v + `) FROM (` + strings.Join(parts, " UNION ALL ") + `) WHERE b IS NOT a OR k IN ('` + strings.Join(t.keep, "', '") + `'))`
	}
	name := func(action string) string { return "event_" + t.table + "_" + action }
	create := func(action, timing string) string {
		return fmt.Sprintf("CREATE TRIGGER %s AFTER %s ON %s", name(action), timing, t.table)
	}
	out := map[string]string{
		name(EventEdit): create(EventEdit, "UPDATE") + when("NEW", "("+strings.Join(changed, " OR ")+")") +
			record(EventEdit, "NEW", diff("b"), diff("a")),
		name(EventRemove): create(EventRemove, "DELETE") + when("OLD") + record(EventRemove, "OLD", row("OLD"), "'{}'"),
	}
	if t.noAdd != "1" {
		var more []string
		if t.noAdd != "" {
			more = append(more, "NOT ("+t.noAdd+")")
		}
		out[name(EventAdd)] = create(EventAdd, "INSERT") + when("NEW", more...) + record(EventAdd, "NEW", "'{}'", row("NEW"))
	}
	return out
}

// ---- 查 ----

// EventFilter 是查记录的条件，0 = 不限。
type EventFilter struct {
	Viewer    int64 // 谁在看：别人的收藏和进度不给看
	WorkID    int64
	EpisodeID int64 // 从这一集改绑走的也算
	Before    int64 // 只要编号比它小的，翻页用
	Limit     int
}

// ListEvents 从新到旧列出改动；more 表示后面还有。
func (s *Store) ListEvents(f EventFilter) (list []Event, more bool, err error) {
	rows, err := s.db.Query(`SELECT v.id, v.at, v.op, v.user_id, v.who, v.via, v.client, v.what, v.kind, v.action, v.object_id,
		  v.work_id, v.episode_id, COALESCE(NULLIF(w.title_override, ''), w.title_cn, ''), COALESCE(e.type, -1), COALESCE(e.ep_no, 0),
		  v.before, v.after
		FROM events v LEFT JOIN works w ON w.id = v.work_id LEFT JOIN episodes e ON e.id = v.episode_id
		WHERE v.owner_id IN (0, ?) AND (? = 0 OR v.work_id = ?) AND (? = 0 OR v.episode_id = ? OR v.before ->> 'episode_id' = ?) AND (? = 0 OR v.id < ?)
		ORDER BY v.id DESC LIMIT ?`,
		f.Viewer, f.WorkID, f.WorkID, f.EpisodeID, f.EpisodeID, f.EpisodeID, f.Before, f.Before, f.Limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	list = []Event{}
	for rows.Next() {
		var e Event
		var epType int
		var epNo float64
		var before, after string
		if err := rows.Scan(&e.ID, &e.At, &e.Op, &e.UserID, &e.Who, &e.Via, &e.Client, &e.What, &e.Kind, &e.Action, &e.ObjectID,
			&e.WorkID, &e.EpisodeID, &e.Work, &epType, &epNo, &before, &after); err != nil {
			return nil, false, err
		}
		if err := json.Unmarshal([]byte(before), &e.Before); err != nil {
			return nil, false, err
		}
		if err := json.Unmarshal([]byte(after), &e.After); err != nil {
			return nil, false, err
		}
		if epType >= 0 {
			e.Episode = EpisodeName(epType, epNo)
		}
		if len(list) == f.Limit {
			return list, true, rows.Err()
		}
		list = append(list, e)
	}
	return list, false, rows.Err()
}

// PruneEvents 清掉 before 之前的记录。
func (s *Store) PruneEvents(before time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM events WHERE at < ?`, before.UTC().Format(time.RFC3339))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
