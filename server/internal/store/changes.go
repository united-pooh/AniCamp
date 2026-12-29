package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// ---- 改过的标题和简介：单独存一列，读的时候优先用，bgm 同步不碰 ----

const (
	KindWork    = "work"
	KindEpisode = "episode"

	FieldTitle   = "title"
	FieldSummary = "summary"
	FieldMikan   = "mikan"
	FieldSeries  = "series"
)

func overrideColumn(kind, field string) (table, col string, err error) {
	switch kind {
	case KindWork:
		table = "works"
	case KindEpisode:
		table = "episodes"
	default:
		return "", "", fmt.Errorf("不能修改的对象：%s", kind)
	}
	switch field {
	case FieldTitle, FieldSummary:
		return table, field + "_override", nil
	}
	return "", "", fmt.Errorf("不能修改的字段：%s", field)
}

// GetOverride 返回改过的值；空串 = 没改过，用的是 bgm 的内容。
func (s *Store) GetOverride(kind string, id int64, field string) (string, error) {
	table, col, err := overrideColumn(kind, field)
	if err != nil {
		return "", err
	}
	var v string
	err = s.db.QueryRow(`SELECT `+col+` FROM `+table+` WHERE id = ?`, id).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return v, err
}

// SetOverride 写入改过的值；空串 = 恢复成 bgm 的内容。
func (s *Store) SetOverride(kind string, id int64, field, value string) error {
	table, col, err := overrideColumn(kind, field)
	if err != nil {
		return err
	}
	return affectedOne(s.db.Exec(`UPDATE `+table+` SET `+col+` = ? WHERE id = ?`, strings.TrimSpace(value), id))
}

// affectedOne 没有改到任何一行时返回 ErrNotFound。
func affectedOne(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- 修改记录：一次操作一行 Call，改动的每一项一行 Change ----

const (
	CallRunning = "running"
	CallDone    = "done"
	CallFailed  = "failed"
)

type Call struct {
	ID       int64    `json:"id"`
	At       string   `json:"at"`
	UserID   int64    `json:"userId"`
	Username string   `json:"username"`
	Source   string   `json:"source"` // 从哪里来的：令牌的名字
	Model    string   `json:"model"`
	Prompt   string   `json:"prompt"` // 触发它的那句话；外部客户端不会告诉我们，留空
	Reason   string   `json:"reason"`
	Tool     string   `json:"tool"`
	Args     string   `json:"-"`
	Status   string   `json:"status"`
	Result   string   `json:"result"`
	Error    string   `json:"error"`
	Changes  []Change `json:"changes"`
}

type Change struct {
	ID       int64  `json:"id"`
	CallID   int64  `json:"callId"`
	Kind     string `json:"kind"`
	ObjectID int64  `json:"objectId"`
	Object   string `json:"object"` // 当时的名字，作品删了也看得懂
	Field    string `json:"field"`
	Before   string `json:"before"` // 给人看的
	After    string `json:"after"`
	Restore  string `json:"-"` // 撤销时写回去的原始值（JSON）
	Applied  string `json:"-"` // 当时写进去的原始值（JSON），用来判断后来有没有又改过
	UndoneAt string `json:"undoneAt"`
	UndoneBy string `json:"undoneBy"`
}

func (s *Store) InsertCall(c *Call) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO mcp_calls (at, user_id, username, source, model, prompt, reason, tool, args, status, result, error)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		now(), c.UserID, c.Username, c.Source, c.Model, c.Prompt, c.Reason, c.Tool, c.Args, c.Status, c.Result, c.Error)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) FinishCall(id int64, status, result, errMsg string) error {
	return affectedOne(s.db.Exec(`UPDATE mcp_calls SET status = ?, result = ?, error = ? WHERE id = ?`, status, result, errMsg, id))
}

// FailRunningCalls 服务重启时，把上次没跑完的标成失败。
func (s *Store) FailRunningCalls(reason string) error {
	_, err := s.db.Exec(`UPDATE mcp_calls SET status = ?, error = ? WHERE status = ?`, CallFailed, reason, CallRunning)
	return err
}

func (s *Store) InsertChange(c *Change) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO mcp_changes (call_id, kind, object_id, object, field, before, after, restore, applied)
		VALUES (?,?,?,?,?,?,?,?,?)`,
		c.CallID, c.Kind, c.ObjectID, c.Object, c.Field, c.Before, c.After, c.Restore, c.Applied)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

const changeSelect = `SELECT id, call_id, kind, object_id, object, field, before, after, restore, applied, undone_at, undone_by FROM mcp_changes`

func scanChange(sc rowScanner) (*Change, error) {
	var c Change
	if err := sc.Scan(&c.ID, &c.CallID, &c.Kind, &c.ObjectID, &c.Object, &c.Field, &c.Before, &c.After,
		&c.Restore, &c.Applied, &c.UndoneAt, &c.UndoneBy); err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Store) queryChanges(q string, args ...any) ([]Change, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Change{}
	for rows.Next() {
		c, err := scanChange(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (s *Store) GetChange(id int64) (*Change, error) {
	c, err := scanChange(s.db.QueryRow(changeSelect+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

// ChangesOfCall 按写入的先后返回一次操作改了哪些。
func (s *Store) ChangesOfCall(callID int64) ([]Change, error) {
	return s.queryChanges(changeSelect+` WHERE call_id = ? ORDER BY id`, callID)
}

// MarkUndone 标成已撤销；已经撤销过的返回 ErrNotFound。
func (s *Store) MarkUndone(id int64, by string) error {
	return affectedOne(s.db.Exec(`UPDATE mcp_changes SET undone_at = ?, undone_by = ? WHERE id = ? AND undone_at = ''`, now(), by, id))
}

// ListCalls 从新到旧列出修改记录，每条带上改动。before > 0 时只要编号比它小的（翻页用）；more 表示后面还有。
func (s *Store) ListCalls(before int64, limit int) (calls []Call, more bool, err error) {
	rows, err := s.db.Query(`SELECT id, at, user_id, username, source, model, prompt, reason, tool, args, status, result, error
		FROM mcp_calls WHERE (? = 0 OR id < ?) ORDER BY id DESC LIMIT ?`, before, before, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	calls = []Call{}
	at := map[int64]int{}
	var ids []any
	for rows.Next() {
		c := Call{Changes: []Change{}}
		if err := rows.Scan(&c.ID, &c.At, &c.UserID, &c.Username, &c.Source, &c.Model, &c.Prompt, &c.Reason, &c.Tool,
			&c.Args, &c.Status, &c.Result, &c.Error); err != nil {
			return nil, false, err
		}
		if len(calls) == limit {
			more = true
			break
		}
		at[c.ID] = len(calls)
		ids = append(ids, c.ID)
		calls = append(calls, c)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	rows.Close() // 全库只有一个连接，先还回去再查改动
	if len(ids) == 0 {
		return calls, false, nil
	}
	changes, err := s.queryChanges(changeSelect+` WHERE call_id IN (`+placeholders(len(ids))+`) ORDER BY id`, ids...)
	if err != nil {
		return nil, false, err
	}
	for _, c := range changes {
		i := at[c.CallID]
		calls[i].Changes = append(calls[i].Changes, c)
	}
	return calls, more, nil
}
