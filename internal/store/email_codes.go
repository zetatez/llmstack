package store

import (
	"database/sql"

	"llmstack/internal/models"
)

// EmailCode 是邮箱验证码记录（仅存哈希）。
type EmailCode struct {
	ID        int64
	Email     string
	Purpose   string
	CodeHash  string
	ExpiresAt int64
	Attempts  int
	Used      int
	CreatedAt int64
}

// CreateEmailCode 写入一条新验证码。
func CreateEmailCode(db *sql.DB, email, purpose, codeHash string, expiresAt int64) error {
	_, err := db.Exec(`INSERT INTO email_verification_codes (email, purpose, code_hash, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?)`, email, purpose, codeHash, expiresAt, models.Now())
	return err
}

// LatestEmailCode 返回某邮箱+用途最新一条未使用的验证码记录。
func LatestEmailCode(db *sql.DB, email, purpose string) (*EmailCode, error) {
	var c EmailCode
	err := db.QueryRow(`SELECT id, email, purpose, code_hash, expires_at, attempts, used, created_at
		FROM email_verification_codes WHERE email=? AND purpose=? AND used=0
		ORDER BY id DESC LIMIT 1`, email, purpose).Scan(
		&c.ID, &c.Email, &c.Purpose, &c.CodeHash, &c.ExpiresAt, &c.Attempts, &c.Used, &c.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// IncrementEmailCodeAttempts 增加验证码尝试次数。
func IncrementEmailCodeAttempts(db *sql.DB, id int64) error {
	_, err := db.Exec(`UPDATE email_verification_codes SET attempts = attempts + 1 WHERE id=?`, id)
	return err
}

// MarkEmailCodeUsed 标记验证码已使用（一次性）。
func MarkEmailCodeUsed(db *sql.DB, id int64) error {
	_, err := db.Exec(`UPDATE email_verification_codes SET used = 1 WHERE id=?`, id)
	return err
}

// LatestEmailCodeCreatedAt 返回某邮箱最近一次发码时间（用于发送冷却）。
func LatestEmailCodeCreatedAt(db *sql.DB, email string) (int64, error) {
	var ts int64
	err := db.QueryRow(`SELECT COALESCE(MAX(created_at), 0) FROM email_verification_codes WHERE email=?`, email).Scan(&ts)
	return ts, err
}
