package apiv1

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"llmstack/internal/models"
	"llmstack/internal/store"
)

// TestLogsAPIExposesFullErrorDetail 验证查询 API 返回完整错误详情（脱敏、未提前截断），
// 并且历史记录（无 error_detail/upstream_status）仍可正常读取。
func TestLogsAPIExposesFullErrorDetail(t *testing.T) {
	a := newApp(t)
	r := newRouter(a, nil)
	tok := testAdminToken

	longBody := fmt.Sprintf(`{"error":{"message":"upstream rejected","type":"invalid_request_error","detail":%q},"tail":"tail-marker"}`,
		strings.Repeat("长错误上下文 ", 200))
	if err := store.InsertLogs(a.DB, []*models.RequestLog{
		{
			DisplayModel:   "m-err",
			Status:         "error",
			ErrorCode:      "unprocessable entity",
			ErrorDetail:    "Authorization: Bearer sk-should-not-leak-123456\n" + longBody,
			UpstreamStatus: http.StatusUnprocessableEntity,
			CreatedAt:      models.Now(),
		},
		{DisplayModel: "m-ok", Status: "success", CreatedAt: models.Now()},
	}); err != nil {
		t.Fatalf("insert logs: %v", err)
	}

	w := do(r, http.MethodGet, basePath+"/logs?status=error", "", tok, "")
	if w.Code != http.StatusOK {
		t.Fatalf("logs = %d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Data []struct {
			DisplayModel   string `json:"display_model"`
			ErrorCode      string `json:"error_code"`
			ErrorDetail    string `json:"error_detail"`
			UpstreamStatus int    `json:"upstream_status"`
		} `json:"data"`
	}
	decodeBody(t, w, &out)
	if len(out.Data) != 1 {
		t.Fatalf("error logs = %d, want 1: %s", len(out.Data), w.Body.String())
	}
	row := out.Data[0]
	if row.UpstreamStatus != http.StatusUnprocessableEntity {
		t.Fatalf("upstream_status = %d, want 422", row.UpstreamStatus)
	}
	if !strings.Contains(row.ErrorDetail, "tail-marker") || len(row.ErrorDetail) < len(longBody) {
		t.Fatalf("full error body missing or truncated early: len=%d", len(row.ErrorDetail))
	}
	if strings.Contains(row.ErrorDetail, "sk-should-not-leak") {
		t.Fatalf("secret leaked through logs API: %s", row.ErrorDetail)
	}

	// 历史记录（无 error_detail/upstream_status）仍可读且保持默认值。
	if _, err := a.DB.Exec(`INSERT INTO request_logs (display_model, status, error_code, created_at) VALUES ('legacy', 'error', 'legacy-code', ?)`, models.Now()); err != nil {
		t.Fatal(err)
	}
	w = do(r, http.MethodGet, basePath+"/logs?display_model=legacy", "", tok, "")
	if w.Code != http.StatusOK {
		t.Fatalf("legacy logs = %d body=%s", w.Code, w.Body.String())
	}
	var legacy struct {
		Data []struct {
			ErrorCode      string `json:"error_code"`
			ErrorDetail    string `json:"error_detail"`
			UpstreamStatus int    `json:"upstream_status"`
		} `json:"data"`
	}
	decodeBody(t, w, &legacy)
	if len(legacy.Data) != 1 || legacy.Data[0].ErrorCode != "legacy-code" ||
		legacy.Data[0].ErrorDetail != "" || legacy.Data[0].UpstreamStatus != 0 {
		t.Fatalf("legacy row wrong: %+v", legacy.Data)
	}
}

// TestDashboardFailuresIncludeErrorDetail 验证仪表盘最近失败明细也带完整错误详情。
func TestDashboardFailuresIncludeErrorDetail(t *testing.T) {
	a := newApp(t)
	r := newRouter(a, nil)
	tok := testAdminToken
	if err := store.InsertLogs(a.DB, []*models.RequestLog{{
		DisplayModel: "m-fail", Status: "error", ErrorCode: "upstream_error",
		ErrorDetail: "channel=up\nupstream body detail", UpstreamStatus: 500, CreatedAt: models.Now(),
	}}); err != nil {
		t.Fatalf("insert logs: %v", err)
	}
	w := do(r, http.MethodGet, basePath+"/logs/usage/dashboard", "", tok, "")
	if w.Code != http.StatusOK {
		t.Fatalf("dashboard = %d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Data struct {
			Failures []struct {
				ErrorDetail    string `json:"error_detail"`
				UpstreamStatus int    `json:"upstream_status"`
			} `json:"failures"`
		} `json:"data"`
	}
	decodeBody(t, w, &out)
	if len(out.Data.Failures) != 1 || !strings.Contains(out.Data.Failures[0].ErrorDetail, "upstream body detail") ||
		out.Data.Failures[0].UpstreamStatus != 500 {
		t.Fatalf("dashboard failures missing error detail: %+v", out.Data.Failures)
	}
}
