package store

import (
	"database/sql"
	"strings"

	"llmstack/internal/models"
)

const userCols = `id, email, name, password_hash, status, created_at, updated_at, last_login_at`

func scanUser(row interface{ Scan(...any) error }) (*models.User, error) {
	u := &models.User{}
	err := row.Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &u.Status,
		&u.CreatedAt, &u.UpdatedAt, &u.LastLoginAt)
	if err != nil {
		return nil, err
	}
	return u, nil
}

// CreateUser 插入新用户并返回 id。
func CreateUser(db *sql.DB, u *models.User) (int64, error) {
	now := models.Now()
	if u.CreatedAt == 0 {
		u.CreatedAt = now
	}
	u.UpdatedAt = now
	res, err := db.Exec(`INSERT INTO users (email, name, password_hash, status, created_at, updated_at, last_login_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		strings.ToLower(strings.TrimSpace(u.Email)), u.Name, u.PasswordHash, u.Status,
		u.CreatedAt, u.UpdatedAt, u.LastLoginAt)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetUserByEmail 按小写邮箱查找用户。
func GetUserByEmail(db *sql.DB, email string) (*models.User, error) {
	row := db.QueryRow(`SELECT `+userCols+` FROM users WHERE email=?`, strings.ToLower(strings.TrimSpace(email)))
	u, err := scanUser(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return u, err
}

// GetUser 按 id 查找用户。
func GetUser(db *sql.DB, id int64) (*models.User, error) {
	row := db.QueryRow(`SELECT `+userCols+` FROM users WHERE id=?`, id)
	u, err := scanUser(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return u, err
}

// UserEmailsByIDs 批量返回用户 id -> 邮箱（用于管理端列表展示归属）。
func UserEmailsByIDs(db *sql.DB, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := db.Query(`SELECT id, email FROM users WHERE id IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var email string
		if err := rows.Scan(&id, &email); err != nil {
			return nil, err
		}
		out[id] = email
	}
	return out, rows.Err()
}

// ListUsers 返回全部用户（管理端）。
func ListUsers(db *sql.DB) ([]*models.User, error) {
	rows, err := db.Query(`SELECT ` + userCols + ` FROM users ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*models.User, 0)
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// UpdateUser 更新用户资料/状态。
func UpdateUser(db *sql.DB, u *models.User) error {
	u.UpdatedAt = models.Now()
	_, err := db.Exec(`UPDATE users SET name=?, status=?, password_hash=?, updated_at=? WHERE id=?`,
		u.Name, u.Status, u.PasswordHash, u.UpdatedAt, u.ID)
	return err
}

// TouchUserLogin 更新最近登录时间。
func TouchUserLogin(db *sql.DB, id int64) error {
	_, err := db.Exec(`UPDATE users SET last_login_at=? WHERE id=?`, models.Now(), id)
	return err
}

// DeleteUser 删除用户（级联删除会话；其令牌由调用方先吊销/删除）。
func DeleteUser(db *sql.DB, id int64) error {
	_, err := db.Exec(`DELETE FROM users WHERE id=?`, id)
	return err
}

// UpdateUserPassword 更新密码哈希并吊销全部会话（改密后强制重新登录）。
func UpdateUserPassword(db *sql.DB, id int64, hash string) error {
	_, err := db.Exec(`UPDATE users SET password_hash=?, updated_at=? WHERE id=?`, hash, models.Now(), id)
	return err
}

// PurgeUser 在单个事务中删除用户及其全部归属数据，返回被删除网关令牌的哈希列表（用于失效缓存）。
func PurgeUser(db *sql.DB, id int64) ([]string, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var email string
	if err := tx.QueryRow(`SELECT email FROM users WHERE id=?`, id).Scan(&email); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	rows, err := tx.Query(`SELECT token_hash FROM gateway_tokens WHERE user_id=?`, id)
	if err != nil {
		return nil, err
	}
	var hashes []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			rows.Close()
			return nil, err
		}
		hashes = append(hashes, h)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	queries := []string{
		`DELETE FROM channel_keys WHERE user_id=?`,
		`DELETE FROM gateway_tokens WHERE user_id=?`,
		`DELETE FROM request_logs WHERE user_id=?`,
		`DELETE FROM user_sessions WHERE user_id=?`,
		`DELETE FROM users WHERE id=?`,
	}
	for _, q := range queries {
		if _, err := tx.Exec(q, id); err != nil {
			return nil, err
		}
	}
	if email != "" {
		if _, err := tx.Exec(`DELETE FROM email_verification_codes WHERE email=?`, strings.ToLower(strings.TrimSpace(email))); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return hashes, nil
}
