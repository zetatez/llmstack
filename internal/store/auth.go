package store

import (
	"database/sql"
	"errors"
	"strings"

	"llmstack/internal/models"
)

// ErrEmailExists 表示邮箱已被注册（邮箱按小写规范化）。
var ErrEmailExists = errors.New("email already exists")

// CreateUserSessionAndRotate 在同一事务中撤销该用户旧的会话并建立新会话。
func CreateUserSessionAndRotate(db *sql.DB, user_id int64, tokenHash string, expiresAt int64) error {
	return withTx(db, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE user_sessions SET revoked=1 WHERE user_id=? AND revoked=0`, user_id); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO user_sessions (user_id, token_hash, created_at, expires_at) VALUES (?, ?, ?, ?)`,
			user_id, tokenHash, models.Now(), expiresAt)
		return err
	})
}

// RegisterUser 在事务中创建用户并写入首个会话；重复邮箱返回 ErrEmailExists。
func RegisterUser(db *sql.DB, u *models.User, tokenHash string, expiresAt int64) (int64, error) {
	var id int64
	err := withTx(db, func(tx *sql.Tx) error {
		email := strings.ToLower(strings.TrimSpace(u.Email))
		u.Email = email
		now := models.Now()
		if u.CreatedAt == 0 {
			u.CreatedAt = now
		}
		u.UpdatedAt = now
		res, err := tx.Exec(`INSERT INTO users (email, name, password_hash, status, created_at, updated_at, last_login_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, email, u.Name, u.PasswordHash, u.Status, u.CreatedAt, u.UpdatedAt, u.LastLoginAt)
		if err != nil {
			if isUniqueViolation(err) {
				return ErrEmailExists
			}
			return err
		}
		id, err = res.LastInsertId()
		if err != nil {
			return err
		}
		u.ID = id
		_, err = tx.Exec(`INSERT INTO user_sessions (user_id, token_hash, created_at, expires_at) VALUES (?, ?, ?, ?)`,
			id, tokenHash, models.Now(), expiresAt)
		return err
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

// isUniqueViolation 识别 SQLite UNIQUE 约束错误。
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") || strings.Contains(msg, "unique failed")
}
