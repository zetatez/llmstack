package store

import (
	"database/sql"

	"llmstack/internal/models"
)

const gatewayTokenCols = `id, user_id, name, token_hash, token_enc, enabled, expires_at, last_used_at, created_at`

func scanGatewayToken(row interface{ Scan(...any) error }) (*models.GatewayToken, error) {
	t := &models.GatewayToken{}
	err := row.Scan(&t.ID, &t.UserID, &t.Name, &t.TokenHash, &t.TokenEnc, &t.Enabled,
		&t.ExpiresAt, &t.LastUsedAt, &t.CreatedAt)
	if err != nil {
		return nil, err
	}
	return t, nil
}

// ListGatewayTokens 返回全部网关令牌（管理端展示）。
func ListGatewayTokens(db *sql.DB) ([]*models.GatewayToken, error) {
	return listGatewayTokensWhere(db, "1=1")
}

// ListGatewayTokensByUser 返回某个用户的网关令牌（用户端展示）。
func ListGatewayTokensByUser(db *sql.DB, userID int64) ([]*models.GatewayToken, error) {
	return listGatewayTokensWhere(db, "user_id=?", userID)
}

func listGatewayTokensWhere(db *sql.DB, where string, args ...any) ([]*models.GatewayToken, error) {
	rows, err := db.Query(`SELECT `+gatewayTokenCols+` FROM gateway_tokens WHERE `+where+` ORDER BY id ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*models.GatewayToken, 0)
	for rows.Next() {
		t, err := scanGatewayToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetGatewayToken 按 id 获取令牌。
func GetGatewayToken(db *sql.DB, id int64) (*models.GatewayToken, error) {
	return scanGatewayTokenRow(db.QueryRow(`SELECT `+gatewayTokenCols+` FROM gateway_tokens WHERE id=?`, id))
}

// GetGatewayTokenForUser 按 id 获取令牌并校验归属用户（0 表示管理员/全局）。
func GetGatewayTokenForUser(db *sql.DB, id, user_id int64) (*models.GatewayToken, error) {
	return scanGatewayTokenRow(db.QueryRow(`SELECT `+gatewayTokenCols+` FROM gateway_tokens WHERE id=? AND user_id=?`, id, user_id))
}

func scanGatewayTokenRow(row *sql.Row) (*models.GatewayToken, error) {
	t, err := scanGatewayToken(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return t, err
}

// GetGatewayTokenByHash 按令牌哈希查找启用且未过期的令牌（网关鉴权）。
// 归属用户被禁用的令牌同样拒绝。
func GetGatewayTokenByHash(db *sql.DB, hash string) (*models.GatewayToken, error) {
	row := db.QueryRow(`SELECT gt.id, gt.user_id, gt.name, gt.token_hash, gt.token_enc, gt.enabled,
			gt.expires_at, gt.last_used_at, gt.created_at
		FROM gateway_tokens gt
		LEFT JOIN users u ON u.id = gt.user_id
		WHERE gt.token_hash=? AND gt.enabled=1 AND (gt.expires_at=0 OR gt.expires_at > ?)
			AND (gt.user_id=0 OR u.status=1)`, hash, models.Now())
	t, err := scanGatewayToken(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return t, err
}

// CreateGatewayToken 插入令牌并返回新 id。
func CreateGatewayToken(db *sql.DB, t *models.GatewayToken) (int64, error) {
	res, err := db.Exec(`
		INSERT INTO gateway_tokens (user_id, name, token_hash, token_enc, enabled, expires_at, last_used_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		t.UserID, t.Name, t.TokenHash, t.TokenEnc, t.Enabled, t.ExpiresAt, t.LastUsedAt, models.Now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateGatewayToken 更新令牌名称/启用状态/过期时间。
func UpdateGatewayToken(db *sql.DB, t *models.GatewayToken) error {
	_, err := db.Exec(`UPDATE gateway_tokens SET name=?, enabled=?, expires_at=? WHERE id=?`,
		t.Name, t.Enabled, t.ExpiresAt, t.ID)
	return err
}

// UpdateGatewayTokenForUser 带归属校验更新令牌，返回 false 表示不存在或不属于该用户。
func UpdateGatewayTokenForUser(db *sql.DB, t *models.GatewayToken) (bool, error) {
	res, err := db.Exec(`UPDATE gateway_tokens SET name=?, enabled=?, expires_at=? WHERE id=? AND user_id=?`,
		t.Name, t.Enabled, t.ExpiresAt, t.ID, t.UserID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SetGatewayTokenSecret 轮换令牌哈希与加密明文。
func SetGatewayTokenSecret(db *sql.DB, id int64, hash, encrypted string) error {
	_, err := db.Exec(`UPDATE gateway_tokens SET token_hash=?, token_enc=? WHERE id=?`, hash, encrypted, id)
	return err
}

// SetGatewayTokenSecretForUser 带归属校验轮换令牌密钥。
func SetGatewayTokenSecretForUser(db *sql.DB, id, user_id int64, hash, encrypted string) (bool, error) {
	res, err := db.Exec(`UPDATE gateway_tokens SET token_hash=?, token_enc=? WHERE id=? AND user_id=?`, hash, encrypted, id, user_id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DeleteGatewayToken 删除令牌。
func DeleteGatewayToken(db *sql.DB, id int64) error {
	_, err := db.Exec(`DELETE FROM gateway_tokens WHERE id=?`, id)
	return err
}

// DeleteGatewayTokenForUser 带归属校验删除令牌。
func DeleteGatewayTokenForUser(db *sql.DB, id, user_id int64) (bool, error) {
	res, err := db.Exec(`DELETE FROM gateway_tokens WHERE id=? AND user_id=?`, id, user_id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// TouchGatewayToken 更新令牌最近使用时间。
func TouchGatewayToken(db *sql.DB, id int64) error {
	_, err := db.Exec(`UPDATE gateway_tokens SET last_used_at=? WHERE id=?`, models.Now(), id)
	return err
}
