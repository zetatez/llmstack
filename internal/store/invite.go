package store

import (
	"database/sql"
	"errors"

	"llmstack/internal/models"
)

// ErrInviteUnavailable 表示邀请码无效、已过期、已撤销或使用次数耗尽。
var ErrInviteUnavailable = errors.New("invite unavailable")

// Invite 是注册邀请码记录（仅保存哈希，明文只在创建时返回一次）。
type Invite struct {
	ID         int64  `json:"id"`
	CodeHash   string `json:"-"`
	Note       string `json:"note"`
	MaxUses    int    `json:"max_uses"`
	UsedCount  int    `json:"used_count"`
	ExpiresAt  int64  `json:"expires_at"`
	Revoked    int    `json:"revoked"`
	CreatedAt  int64  `json:"created_at"`
	LastUsedAt int64  `json:"last_used_at"`
}

const inviteCols = `id, code_hash, note, max_uses, used_count, expires_at, revoked, created_at, last_used_at`

func scanInvite(row interface{ Scan(...any) error }) (*Invite, error) {
	v := &Invite{}
	err := row.Scan(&v.ID, &v.CodeHash, &v.Note, &v.MaxUses, &v.UsedCount,
		&v.ExpiresAt, &v.Revoked, &v.CreatedAt, &v.LastUsedAt)
	if err != nil {
		return nil, err
	}
	return v, nil
}

// CreateInvite 写入邀请码哈希并返回记录。
func CreateInvite(db *sql.DB, codeHash, note string, maxUses int, expiresAt int64) (*Invite, error) {
	now := models.Now()
	res, err := db.Exec(`INSERT INTO registration_invites
		(code_hash, note, max_uses, used_count, expires_at, revoked, created_at, last_used_at)
		VALUES (?, ?, ?, 0, ?, 0, ?, 0)`, codeHash, note, maxUses, expiresAt, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &Invite{
		ID: id, CodeHash: codeHash, Note: note, MaxUses: maxUses,
		ExpiresAt: expiresAt, CreatedAt: now,
	}, nil
}

// ListInvites 按创建时间倒序返回邀请码元数据（历史已撤销记录不再展示）。
func ListInvites(db *sql.DB) ([]*Invite, error) {
	rows, err := db.Query(`SELECT ` + inviteCols + ` FROM registration_invites WHERE revoked=0 ORDER BY id DESC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*Invite, 0)
	for rows.Next() {
		v, err := scanInvite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetInviteByHash 按哈希查找邀请码记录；不存在返回 nil。
func GetInviteByHash(db *sql.DB, codeHash string) (*Invite, error) {
	v, err := scanInvite(db.QueryRow(`SELECT `+inviteCols+` FROM registration_invites WHERE code_hash=?`, codeHash))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return v, err
}

// InviteUsable 判断邀请码在给定时间是否可用；MaxUses=0 表示不限使用次数。
func InviteUsable(v *Invite, now int64) bool {
	if v == nil || v.Revoked != 0 {
		return false
	}
	if v.MaxUses > 0 && v.UsedCount >= v.MaxUses {
		return false
	}
	return v.ExpiresAt == 0 || v.ExpiresAt > now
}

// DeleteInvite 撤销并删除邀请码记录；记录不存在返回 ErrNotFound。
func DeleteInvite(db *sql.DB, id int64) error {
	res, err := db.Exec(`DELETE FROM registration_invites WHERE id=?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// RegisterUserWithInvite 在单个事务中校验并消耗邀请码、创建用户与会话。
// MaxUses=0 表示不限使用次数；邮箱重复返回 ErrEmailExists；
// 邀请码被并发消耗/撤销/过期返回 ErrInviteUnavailable。
func RegisterUserWithInvite(db *sql.DB, u *models.User, tokenHash string, expiresAt, inviteID int64) (int64, error) {
	var id int64
	err := withTx(db, func(tx *sql.Tx) error {
		now := models.Now()
		res, err := tx.Exec(`UPDATE registration_invites
			SET used_count=used_count+1, last_used_at=?
			WHERE id=? AND revoked=0 AND (max_uses=0 OR used_count < max_uses) AND (expires_at=0 OR expires_at > ?)`,
			now, inviteID, now)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrInviteUnavailable
		}
		u.UpdatedAt = now
		if u.CreatedAt == 0 {
			u.CreatedAt = now
		}
		res, err = tx.Exec(`INSERT INTO users (email, name, password_hash, status, created_at, updated_at, last_login_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, u.Email, u.Name, u.PasswordHash, u.Status, u.CreatedAt, u.UpdatedAt, u.LastLoginAt)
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
			id, tokenHash, now, expiresAt)
		return err
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}
