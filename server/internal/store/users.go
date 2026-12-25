package store

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrNotFound = errors.New("not found")

// ErrHasUsers 表示已经有用户，不能再创建首个管理员。
var ErrHasUsers = errors.New("已经有用户了")

const (
	pbkdf2Iter = 210_000
	pbkdf2Len  = 32
	saltLen    = 16
)

// HashPassword 用 PBKDF2-HMAC-SHA256（stdlib）派生，避免引入外部依赖。
func HashPassword(password string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, pbkdf2Iter, pbkdf2Len)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", pbkdf2Iter, hex.EncodeToString(salt), hex.EncodeToString(key)), nil
}

func VerifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	var iter int
	if _, err := fmt.Sscanf(parts[1], "%d", &iter); err != nil || iter <= 0 {
		return false
	}
	salt, err := hex.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := hex.DecodeString(parts[3])
	if err != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

func (s *Store) CountUsers() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

func (s *Store) CreateUser(username, password string, isAdmin bool) (*User, error) {
	hash, err := HashPassword(password)
	if err != nil {
		return nil, err
	}
	ts := now()
	res, err := s.db.Exec(
		`INSERT INTO users (username, password_hash, is_admin, created_at) VALUES (?,?,?,?)`,
		username, hash, boolInt(isAdmin), ts,
	)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &User{ID: id, Username: username, IsAdmin: isAdmin, CreatedAt: mustTime(ts)}, nil
}

// CreateFirstAdmin 创建首个管理员，并一起写入首次设置的内容：要么全部成功，要么什么都不留下。
// 已经有用户时返回 ErrHasUsers。
func (s *Store) CreateFirstAdmin(username, password string, settings map[string]string) (*User, error) {
	hash, err := HashPassword(password)
	if err != nil {
		return nil, err
	}
	tx, err := s.pool.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	ts := now()
	res, err := tx.Exec(
		`INSERT INTO users (username, password_hash, is_admin, created_at)
		 SELECT ?, ?, 1, ? WHERE NOT EXISTS (SELECT 1 FROM users)`,
		username, hash, ts,
	)
	if err != nil {
		return nil, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return nil, err
	} else if n == 0 {
		return nil, ErrHasUsers
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	for k, v := range settings {
		if _, err := tx.Exec(upsertSetting, k, v); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &User{ID: id, Username: username, IsAdmin: true, CreatedAt: mustTime(ts)}, nil
}

// UserByName 返回用户与密码哈希（仅供登录校验）。
func (s *Store) UserByName(username string) (*User, string, error) {
	var u User
	var hash, created string
	var admin int
	err := s.db.QueryRow(
		`SELECT id, username, password_hash, is_admin, created_at FROM users WHERE username = ?`, username,
	).Scan(&u.ID, &u.Username, &hash, &admin, &created)
	if errors.Is(err, sqlErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	u.IsAdmin = admin == 1
	u.CreatedAt = mustTime(created)
	return &u, hash, nil
}

func (s *Store) UserByID(id int64) (*User, error) {
	var u User
	var created string
	var admin int
	err := s.db.QueryRow(
		`SELECT id, username, is_admin, created_at FROM users WHERE id = ?`, id,
	).Scan(&u.ID, &u.Username, &admin, &created)
	if errors.Is(err, sqlErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.IsAdmin = admin == 1
	u.CreatedAt = mustTime(created)
	return &u, nil
}

func (s *Store) CreateSession(userID int64, ttl time.Duration) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf)
	expires := time.Now().UTC().Add(ttl).Format(time.RFC3339)
	if _, err := s.db.Exec(
		`INSERT INTO sessions (token, user_id, expires_at, created_at) VALUES (?,?,?,?)`,
		token, userID, expires, now(),
	); err != nil {
		return "", err
	}
	return token, nil
}

func (s *Store) SessionUser(token string) (*User, error) {
	var userID int64
	var expires string
	err := s.db.QueryRow(`SELECT user_id, expires_at FROM sessions WHERE token = ?`, token).
		Scan(&userID, &expires)
	if errors.Is(err, sqlErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if t := mustTime(expires); time.Now().UTC().After(t) {
		_ = s.DeleteSession(token)
		return nil, ErrNotFound
	}
	return s.UserByID(userID)
}

func (s *Store) DeleteSession(token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token = ?`, token)
	return err
}

func (s *Store) PruneSessions() error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE expires_at < ?`, now())
	return err
}

// FirstUserID 返回第一个用户（单管理员场景下的后台任务用）。
func (s *Store) FirstUserID() (int64, error) {
	var id int64
	err := s.db.QueryRow(`SELECT id FROM users ORDER BY id LIMIT 1`).Scan(&id)
	if err == sqlErrNoRows {
		return 0, nil
	}
	return id, err
}
