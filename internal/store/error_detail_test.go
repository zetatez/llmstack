package store

import (
	"strings"
	"testing"
	"unicode/utf8"

	"llmstack/internal/models"
)

func TestSanitizeErrorDetailRedactsSecrets(t *testing.T) {
	in := `Authorization: Bearer sk-secret1234567890
api_key: supersecretvalue
Cookie: session=abcdef; theme=dark
{"api_key":"json-secret-value","password":"p4ssw0rd"}`
	out := SanitizeErrorDetail(in)
	for _, leaked := range []string{"sk-secret1234567890", "supersecretvalue", "abcdef", "json-secret-value", "p4ssw0rd"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("secret %q leaked: %s", leaked, out)
		}
	}
	if !strings.Contains(out, "[REDACTED]") {
		t.Fatalf("expected redaction marker: %s", out)
	}
	standalone := SanitizeErrorDetail("upstream said Bearer abcdef during handshake")
	if strings.Contains(standalone, "abcdef") {
		t.Fatalf("standalone bearer credential leaked: %s", standalone)
	}

	proxy := SanitizeErrorDetail(`Post "https://proxyuser:{{eikasia_secret_8471749e9f71f38f}}@proxy.example:8080/v1?api_key=abc123" failed`)
	for _, leaked := range []string{"proxyuser", "proxypass", "abc123"} {
		if strings.Contains(proxy, leaked) {
			t.Fatalf("proxy credential %q leaked: %s", leaked, proxy)
		}
	}
}

func TestSanitizeErrorDetailTruncatesAtLimit(t *testing.T) {
	in := strings.Repeat("错误详情🙂", 20000)
	out := SanitizeErrorDetail(in)
	if len(out) > MaxErrorDetailBytes {
		t.Fatalf("len=%d > limit=%d", len(out), MaxErrorDetailBytes)
	}
	if !utf8.ValidString(out) {
		t.Fatal("truncated detail must remain valid UTF-8")
	}
	if !strings.Contains(out, "[truncated:") {
		t.Fatalf("missing truncation marker: %q", out[len(out)-80:])
	}
}

func TestInsertLogsPersistsErrorFieldsSanitized(t *testing.T) {
	db := setupDB(t)
	now := models.Now()
	if err := InsertLogs(db, []*models.RequestLog{{
		DisplayModel: "m", Status: "error", ErrorCode: "UP",
		ErrorDetail: "Authorization: Bearer sk-leak999999\ntrace=keep", UpstreamStatus: 502,
		CreatedAt: now,
	}}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	got, err := QueryLogs(db, LogFilter{Limit: 10})
	if err != nil || len(got) != 1 {
		t.Fatalf("query: %+v err=%v", got, err)
	}
	if got[0].UpstreamStatus != 502 || !strings.Contains(got[0].ErrorDetail, "trace=keep") {
		t.Fatalf("persisted fields wrong: %+v", got[0])
	}
	if strings.Contains(got[0].ErrorDetail, "sk-leak999999") {
		t.Fatalf("secret persisted: %s", got[0].ErrorDetail)
	}
}

func TestMigrate032BackfillsLegacyErrorColumns(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL DEFAULT 0)`); err != nil {
		t.Fatal(err)
	}
	for _, name := range migrationNamesUpTo(t, 31) {
		body, rerr := migrationsFS.ReadFile("migrations/" + name)
		if rerr != nil {
			t.Fatal(rerr)
		}
		if _, eerr := db.Exec(string(body)); eerr != nil {
			t.Fatalf("apply %s: %v", name, eerr)
		}
		if _, eerr := db.Exec(`INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (?, 0)`, versionOf(name)); eerr != nil {
			t.Fatal(eerr)
		}
	}
	if _, err := db.Exec(`INSERT INTO request_logs (display_model, status, error_code, created_at) VALUES ('legacy', 'error', 'old-code', 1)`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate 032: %v", err)
	}
	var detail string
	var status int
	if err := db.QueryRow(`SELECT error_detail, upstream_status FROM request_logs WHERE display_model='legacy'`).Scan(&detail, &status); err != nil {
		t.Fatal(err)
	}
	if detail != "" || status != 0 {
		t.Fatalf("legacy defaults wrong: detail=%q status=%d", detail, status)
	}
	logs, err := QueryLogs(db, LogFilter{})
	if err != nil || len(logs) != 1 || logs[0].ErrorCode != "old-code" {
		t.Fatalf("legacy row unreadable: %+v err=%v", logs, err)
	}
}
