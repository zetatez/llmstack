package store

import (
	"database/sql"

	"llmstack/internal/models"
)

// CreateUserSession 建立用户登录会话（库内只存令牌哈希）。
func CreateUserSession(db *sql.DB, userID int64, tokenHash string, expiresAt int64) error {
	_, err := db.Exec(`INSERT INTO user_sessions (user_id, token_hash, created_at, expires_at) VALUES (?, ?, ?, ?)`,
		userID, tokenHash, models.Now(), expiresAt)
	return err
}

// UserSessionUserID 校验会话令牌并返回归属用户 id；无效/过期返回 0。
func UserSessionUserID(db *sql.DB, tokenHash string) (int64, error) {
	var userID, expiresAt int64
	var revoked int
	err := db.QueryRow(`SELECT user_id, expires_at, revoked FROM user_sessions WHERE token_hash=?`, tokenHash).Scan(&userID, &expiresAt, &revoked)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if expiresAt > 0 && expiresAt <= models.Now() {
		_, _ = db.Exec(`DELETE FROM user_sessions WHERE token_hash=?`, tokenHash)
		return 0, nil
	}
	if revoked != 0 {
		return 0, nil
	}
	return userID, nil
}

// DeleteUserSession 删除单条用户会话（登出）。
func DeleteUserSession(db *sql.DB, tokenHash string) error {
	_, err := db.Exec(`DELETE FROM user_sessions WHERE token_hash=?`, tokenHash)
	return err
}

// RevokeUserSession 标记会话已撤销；保留记录便于审计。
func RevokeUserSession(db *sql.DB, tokenHash string) error {
	_, err := db.Exec(`UPDATE user_sessions SET revoked=1 WHERE token_hash=?`, tokenHash)
	return err
}

// DeleteExpiredIDOrUserSessions 清理指定用户的所有会话（保留旧 API 兼容）。
func DeleteUserSessionsExcept(db *sql.DB, userID int64, keepHash string) error {
	_, err := db.Exec(`DELETE FROM user_sessions WHERE user_id=? AND token_hash<>?`, userID, keepHash)
	return err
}

// DeleteUserSessions 吊销某个用户的全部会话（禁用/改密时调用）。
func DeleteUserSessions(db *sql.DB, userID int64) error {
	_, err := db.Exec(`DELETE FROM user_sessions WHERE user_id=?`, userID)
	return err
}

// CleanupExpiredUserSessions 清理过期用户会话。
func CleanupExpiredUserSessions(db *sql.DB) error {
	_, err := db.Exec(`DELETE FROM user_sessions WHERE expires_at > 0 AND expires_at <= ?`, models.Now())
	return err
}

// DeleteUserGatewayTokens 删除某个用户的全部网关令牌，返回被删除令牌的哈希列表（用于失效缓存）。
func DeleteUserGatewayTokens(db *sql.DB, userID int64) ([]string, error) {
	rows, err := db.Query(`SELECT token_hash FROM gateway_tokens WHERE user_id=?`, userID)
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
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_, err = db.Exec(`DELETE FROM gateway_tokens WHERE user_id=?`, userID)
	return hashes, err
}
