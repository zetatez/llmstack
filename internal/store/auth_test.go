package store

import (
	"errors"
	"testing"

	"llmstack/internal/models"
)

func TestRegisterUserTransactional(t *testing.T) {
	db := setupDB(t)
	u := &models.User{Email: " User@Example.com ", PasswordHash: "hash", Status: 1}
	id, err := RegisterUser(db, u, "sess-hash-1", models.Now()+3600)
	if err != nil || id == 0 {
		t.Fatalf("RegisterUser = %d, %v", id, err)
	}
	if u.Email != "user@example.com" {
		t.Fatalf("email not normalized: %q", u.Email)
	}
	// 事务内同时写入了首个会话
	if uid, err := UserSessionUserID(db, "sess-hash-1"); err != nil || uid != id {
		t.Fatalf("session owner = %d, err=%v; want %d", uid, err, id)
	}

	// 重复邮箱（大小写不同）返回 ErrEmailExists，且不残留新会话
	dup := &models.User{Email: "USER@example.com", PasswordHash: "hash2", Status: 1}
	if _, err := RegisterUser(db, dup, "sess-hash-2", models.Now()+3600); !errors.Is(err, ErrEmailExists) {
		t.Fatalf("duplicate register err = %v, want ErrEmailExists", err)
	}
	if uid, err := UserSessionUserID(db, "sess-hash-2"); err != nil || uid != 0 {
		t.Fatalf("failed registration left a session: uid=%d err=%v", uid, err)
	}
}

func TestCreateUserSessionAndRotateRevokesOld(t *testing.T) {
	db := setupDB(t)
	u := &models.User{Email: "rot@example.com", PasswordHash: "h", Status: 1}
	id, err := CreateUser(db, u)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateUserSessionAndRotate(db, id, "old-hash", models.Now()+3600); err != nil {
		t.Fatal(err)
	}
	if err := CreateUserSessionAndRotate(db, id, "new-hash", models.Now()+3600); err != nil {
		t.Fatal(err)
	}
	if uid, _ := UserSessionUserID(db, "old-hash"); uid != 0 {
		t.Fatalf("rotated old session still valid: uid=%d", uid)
	}
	if uid, _ := UserSessionUserID(db, "new-hash"); uid != id {
		t.Fatalf("new session invalid: uid=%d", uid)
	}
	// 撤销后不再有效
	if err := RevokeUserSession(db, "new-hash"); err != nil {
		t.Fatal(err)
	}
	if uid, _ := UserSessionUserID(db, "new-hash"); uid != 0 {
		t.Fatalf("revoked session still valid: uid=%d", uid)
	}
}

func TestExpiredUserSessionInvalid(t *testing.T) {
	db := setupDB(t)
	u := &models.User{Email: "exp@example.com", PasswordHash: "h", Status: 1}
	id, _ := CreateUser(db, u)
	if err := CreateUserSession(db, id, "expired-hash", models.Now()-10); err != nil {
		t.Fatal(err)
	}
	if uid, err := UserSessionUserID(db, "expired-hash"); err != nil || uid != 0 {
		t.Fatalf("expired session accepted: uid=%d err=%v", uid, err)
	}
	// 过期会话被清理
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM user_sessions WHERE token_hash='expired-hash'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("expired session not purged: n=%d err=%v", n, err)
	}
}
