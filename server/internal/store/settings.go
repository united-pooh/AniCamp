package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var sqlErrNoRows = sql.ErrNoRows

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func mustTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// GetSetting 读取设置；不存在返回空串。
func (s *Store) GetSetting(key string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sqlErrNoRows) {
		return "", nil
	}
	return v, err
}

const upsertSetting = `INSERT INTO settings (key, value) VALUES (?,?)
	ON CONFLICT(key) DO UPDATE SET value = excluded.value`

func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(upsertSetting, key, value)
	return err
}

func (s *Store) AllSettings() (map[string]string, error) {
	rows, err := s.db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// GetJSON / SetJSON 让设置项能存结构化值。
func (s *Store) GetJSON(key string, dst any) error {
	raw, err := s.GetSetting(key)
	if err != nil || strings.TrimSpace(raw) == "" {
		return err
	}
	return json.Unmarshal([]byte(raw), dst)
}

func (s *Store) SetJSON(key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.SetSetting(key, string(raw))
}
