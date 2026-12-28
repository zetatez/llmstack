package apiv1

import (
	"fmt"
	"net/http"
	"testing"

	"llmstack/internal/models"
	"llmstack/internal/store"
)

// TestAdminSeesAllUsersLogsAndNormalUserOnlyOwn 验证管理员全局日志视图、
// 按用户筛选、普通用户强制隔离、无归属日志权限以及分页/统计一致性。
func TestAdminSeesAllUsersLogsAndNormalUserOnlyOwn(t *testing.T) {
	a := newApp(t)
	r, m := newAuthRouter(a)
	tok := testAdminToken

	ckA, idA := registerUser(t, r, m, "alice@example.com", "password123")
	_, idB := registerUser(t, r, m, "bob@example.com", "password123")

	now := models.Now()
	if err := store.InsertLogs(a.DB, []*models.RequestLog{
		{UserID: idA, DisplayModel: "m-alice", Status: "success", TotalTokens: 10, CreatedAt: now},
		{UserID: idB, DisplayModel: "m-bob", Status: "success", TotalTokens: 20, CreatedAt: now},
		{UserID: 0, DisplayModel: "m-legacy", Status: "success", TotalTokens: 30, CreatedAt: now},
	}); err != nil {
		t.Fatalf("insert logs: %v", err)
	}

	type logOut struct {
		UserID    int64  `json:"user_id"`
		UserEmail string `json:"user_email"`
		Model     string `json:"display_model"`
	}
	type listOut struct {
		Data []logOut `json:"data"`
	}
	type countOut struct {
		Data int64 `json:"data"`
	}

	// 管理员全局：能看到所有用户 + 无归属日志，并附带 user_email。
	w := do(r, http.MethodGet, basePath+"/logs", "", tok, "")
	if w.Code != http.StatusOK {
		t.Fatalf("admin logs = %d body=%s", w.Code, w.Body.String())
	}
	var all listOut
	decodeBody(t, w, &all)
	if len(all.Data) != 3 {
		t.Fatalf("admin should see 3 logs, got %d: %s", len(all.Data), w.Body.String())
	}
	emails := map[string]string{}
	for _, l := range all.Data {
		emails[l.Model] = l.UserEmail
	}
	if emails["m-alice"] != "alice@example.com" || emails["m-bob"] != "bob@example.com" || emails["m-legacy"] != "" {
		t.Fatalf("admin log emails wrong: %+v", emails)
	}

	// 管理员按 user_id / email 筛选。
	w = do(r, http.MethodGet, fmt.Sprintf("%s/logs?user_id=%d", basePath, idB), "", tok, "")
	var byID listOut
	decodeBody(t, w, &byID)
	if len(byID.Data) != 1 || byID.Data[0].Model != "m-bob" {
		t.Fatalf("filter by user_id wrong: %+v", byID.Data)
	}
	w = do(r, http.MethodGet, basePath+"/logs?email=alice@example.com", "", tok, "")
	var byEmail listOut
	decodeBody(t, w, &byEmail)
	if len(byEmail.Data) != 1 || byEmail.Data[0].Model != "m-alice" {
		t.Fatalf("filter by email wrong: %+v", byEmail.Data)
	}

	// 管理员分页与 total 一致。
	w = do(r, http.MethodGet, basePath+"/logs/count", "", tok, "")
	var cnt countOut
	decodeBody(t, w, &cnt)
	if cnt.Data != 3 {
		t.Fatalf("admin total = %d, want 3", cnt.Data)
	}
	w = do(r, http.MethodGet, basePath+"/logs?limit=1&offset=1", "", tok, "")
	var page listOut
	decodeBody(t, w, &page)
	if len(page.Data) != 1 {
		t.Fatalf("admin page = %d rows, want 1", len(page.Data))
	}
	w = do(r, http.MethodGet, fmt.Sprintf("%s/logs/count?user_id=%d", basePath, idA), "", tok, "")
	decodeBody(t, w, &cnt)
	if cnt.Data != 1 {
		t.Fatalf("admin filtered total = %d, want 1", cnt.Data)
	}

	// 普通用户只看到自己的日志；传 user_id/email 也不能越权。
	for _, q := range []string{"", fmt.Sprintf("?user_id=%d", idB), "?email=bob@example.com"} {
		w = doCookie(r, http.MethodGet, basePath+"/logs"+q, "", ckA)
		if w.Code != http.StatusOK {
			t.Fatalf("user A logs%s = %d", q, w.Code)
		}
		var own listOut
		decodeBody(t, w, &own)
		if len(own.Data) != 1 || own.Data[0].Model != "m-alice" || own.Data[0].UserID != idA {
			t.Fatalf("user A logs%s leaked others: %+v", q, own.Data)
		}
		w = doCookie(r, http.MethodGet, basePath+"/logs/count"+q, "", ckA)
		decodeBody(t, w, &cnt)
		if cnt.Data != 1 {
			t.Fatalf("user A count%s = %d, want 1", q, cnt.Data)
		}
	}

	// 普通用户看不到无归属（user_id=0）日志。
	w = doCookie(r, http.MethodGet, basePath+"/logs", "", ckA)
	if w.Code != http.StatusOK || contains(w.Body.String(), "m-legacy") {
		t.Fatalf("user A saw legacy log: %s", w.Body.String())
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
