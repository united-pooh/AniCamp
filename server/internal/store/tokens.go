package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
)

// MCPToken 是外部客户端连 /mcp 用的访问令牌。库里只有哈希，原文只在新建时返回一次。
type MCPToken struct {
	ID         int64  `json:"id"`
	UserID     int64  `json:"-"`
	Name       string `json:"name"`
	Tail       string `json:"tail"` // 末 4 位，用来辨认是哪一个
	CanWrite   bool   `json:"canWrite"`
	CreatedAt  string `json:"createdAt"`
	LastUsedAt string `json:"lastUsedAt"`
}

func hashToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

func (s *Store) CreateMCPToken(userID int64, name string, canWrite bool) (plain string, t *MCPToken, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", nil, err
	}
	plain = "anicamp_" + hex.EncodeToString(buf)
	t = &MCPToken{UserID: userID, Name: name, Tail: plain[len(plain)-4:], CanWrite: canWrite, CreatedAt: now()}
	res, err := s.db.Exec(`INSERT INTO mcp_tokens (user_id, name, hash, tail, can_write, created_at) VALUES (?,?,?,?,?,?)`,
		userID, name, hashToken(plain), t.Tail, boolInt(canWrite), t.CreatedAt)
	if err != nil {
		return "", nil, err
	}
	t.ID, err = res.LastInsertId()
	return plain, t, err
}

const tokenSelect = `SELECT id, user_id, name, tail, can_write, created_at, last_used_at FROM mcp_tokens`

func scanToken(sc rowScanner) (*MCPToken, error) {
	var t MCPToken
	err := sc.Scan(&t.ID, &t.UserID, &t.Name, &t.Tail, &t.CanWrite, &t.CreatedAt, &t.LastUsedAt)
	return &t, err
}

// MCPTokenByPlain 核对令牌，并记下使用时间。
func (s *Store) MCPTokenByPlain(plain string) (*MCPToken, error) {
	t, err := scanToken(s.db.QueryRow(tokenSelect+` WHERE hash = ?`, hashToken(plain)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	_, err = s.db.Exec(`UPDATE mcp_tokens SET last_used_at = ? WHERE id = ?`, now(), t.ID)
	return t, err
}

func (s *Store) ListMCPTokens() ([]MCPToken, error) {
	rows, err := s.db.Query(tokenSelect + ` ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MCPToken{}
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

func (s *Store) DeleteMCPToken(id int64) error {
	return affectedOne(s.db.Exec(`DELETE FROM mcp_tokens WHERE id = ?`, id))
}
