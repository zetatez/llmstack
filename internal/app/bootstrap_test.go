package app

import (
	"testing"

	"llmstack/internal/auth"
	"llmstack/internal/config"
	"llmstack/internal/models"
	"llmstack/internal/store"
)

// 配置 admin_email + admin_password 时创建管理员（密码只存哈希），并把遗留数据归属给它；
// 第二次启动（即使密码改变）不得覆盖已保存的密码哈希。
func TestBootstrapAdminCreatesAndBackfillsLegacyData(t *testing.T) {
	cfg := &config.Config{
		AdminToken:    "tok",
		EncryptSeed:   "seed",
		AdminEmail:    "Admin@Example.com",
		AdminPassword: "initial-pass-123",
	}
	a := newApp(t, cfg)
	if a.AdminUserID == 0 {
		t.Fatal("AdminUserID should be set after bootstrap")
	}
	u, err := store.GetUser(a.DB, a.AdminUserID)
	if err != nil || u == nil {
		t.Fatalf("admin user missing: %v", err)
	}
	if u.Email != "admin@example.com" {
		t.Fatalf("admin email = %q, want normalized lowercase", u.Email)
	}
	if u.PasswordHash == "initial-pass-123" || !auth.CheckPassword(u.PasswordHash, "initial-pass-123") {
		t.Fatal("admin password must be stored as a bcrypt hash")
	}

	// 遗留数据（user_id=0）应归属管理员
	chID, err := store.CreateChannel(a.DB, &models.Channel{Name: "legacy", BaseURL: "http://x", Adapter: "openai", Weight: 1, TimeoutMS: 1000, Enabled: 1})
	if err != nil {
		t.Fatal(err)
	}
	_ = store.AddChannelKeys(a.DB, chID, []store.KeyInput{{Name: "k", Encrypted: "e"}})
	if _, err := store.CreateModelRoute(a.DB, &models.ModelRoute{DisplayName: "m", ChannelID: chID, UpstreamModel: "m", Weight: 1, Enabled: 1}); err != nil {
		t.Fatal(err)
	}
	tokEnc, _ := a.Secret.Encrypt("sk-legacy")
	if _, err := store.CreateGatewayToken(a.DB, &models.GatewayToken{Name: "legacy-token", TokenHash: "h", TokenEnc: tokEnc, Enabled: 1}); err != nil {
		t.Fatal(err)
	}
	moved, err := store.BackfillLegacyOwner(a.DB, a.AdminUserID)
	if err != nil || moved != 4 {
		t.Fatalf("BackfillLegacyOwner = %d, %v; want 4", moved, err)
	}
	var owners int
	if err := a.DB.QueryRow(`SELECT COUNT(*) FROM channels WHERE user_id=?`, a.AdminUserID).Scan(&owners); err != nil || owners != 1 {
		t.Fatalf("legacy channel owner = %d, err=%v", owners, err)
	}
	if err := a.DB.QueryRow(`SELECT COUNT(*) FROM gateway_tokens WHERE user_id=?`, a.AdminUserID).Scan(&owners); err != nil || owners != 1 {
		t.Fatalf("legacy token owner = %d, err=%v", owners, err)
	}
	// 再执行一次回填不重复计数且幂等
	if moved2, err := store.BackfillLegacyOwner(a.DB, a.AdminUserID); err != nil || moved2 != 0 {
		t.Fatalf("second backfill = %d, %v; want 0", moved2, err)
	}
}

func TestBootstrapAdminPasswordNotOverwrittenOnRestart(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	first, err := New(&config.Config{
		AdminToken: "tok", EncryptSeed: "seed",
		AdminEmail: "admin@example.com", AdminPassword: "original-password-1",
	}, db)
	if err != nil {
		t.Fatalf("first New: %v", err)
	}
	u1, _ := store.GetUser(db, first.AdminUserID)
	hash1 := u1.PasswordHash

	second, err := New(&config.Config{
		AdminToken: "tok", EncryptSeed: "seed",
		AdminEmail: "ADMIN@example.com", AdminPassword: "different-password-2",
	}, db)
	if err != nil {
		t.Fatalf("second New: %v", err)
	}
	if second.AdminUserID != first.AdminUserID {
		t.Fatalf("admin id changed on restart: %d -> %d", first.AdminUserID, second.AdminUserID)
	}
	u2, _ := store.GetUser(db, second.AdminUserID)
	if u2.PasswordHash != hash1 {
		t.Fatal("restart must not overwrite existing admin password hash")
	}
	if !auth.CheckPassword(u2.PasswordHash, "original-password-1") {
		t.Fatal("original admin password should still work")
	}
}

// 未配置管理员时，遗留数据保持 user_id=0，不会被任意新用户看到。
func TestBootstrapWithoutAdminKeepsLegacyUnowned(t *testing.T) {
	cfg := &config.Config{AdminToken: "tok", EncryptSeed: "seed"}
	a := newApp(t, cfg)
	if a.AdminUserID != 0 {
		t.Fatalf("AdminUserID = %d, want 0", a.AdminUserID)
	}
	chID, err := store.CreateChannel(a.DB, &models.Channel{Name: "legacy", BaseURL: "http://x", Adapter: "openai", Weight: 1, TimeoutMS: 1000, Enabled: 1})
	if err != nil {
		t.Fatal(err)
	}
	if list, err := store.ListChannelsByUser(a.DB, 1); err != nil || len(list) != 0 {
		t.Fatalf("new user must not see legacy channels: len=%d err=%v", len(list), err)
	}
	var n int
	if err := a.DB.QueryRow(`SELECT COUNT(*) FROM channels WHERE user_id=0`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("legacy channel should stay unowned: n=%d err=%v", n, err)
	}
	_ = chID
}
