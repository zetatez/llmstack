package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// openAIError decodes the OpenAI error envelope; ok is false when the body uses
// a different shape (for example the old {"error":"string"}).
func openAIError(t *testing.T, body string) (message, typ string, ok bool) {
	t.Helper()
	var v struct {
		Error *struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		return "", "", false
	}
	if v.Error == nil {
		return "", "", false
	}
	return v.Error.Message, v.Error.Type, true
}

func requireOpenAIError(t *testing.T, status int, body string, wantStatus int, wantMsg, wantType string) {
	t.Helper()
	if status != wantStatus {
		t.Fatalf("status = %d, want %d; body=%s", status, wantStatus, body)
	}
	msg, typ, ok := openAIError(t, body)
	if !ok {
		t.Fatalf("body is not an OpenAI error object: %s", body)
	}
	if msg != wantMsg {
		t.Fatalf("message = %q, want %q", msg, wantMsg)
	}
	if typ != wantType {
		t.Fatalf("type = %q, want %q", typ, wantType)
	}
}

// The five handlers that used to reply {"error":"..."} must now use the
// OpenAI error envelope with a string message and a non-empty type.
func TestErrorResponsesUseOpenAIEnvelope(t *testing.T) {
	// models query failure: warm the token cache, then close the DB under it.
	e := newTestEnv(t, "")
	if rec := e.doAuth(http.MethodGet, "/v1/models", ""); rec.Code != http.StatusOK {
		t.Fatalf("warm-up list failed: %d %s", rec.Code, rec.Body.String())
	}
	if err := e.db.Close(); err != nil {
		t.Fatal(err)
	}
	rec := e.doAuth(http.MethodGet, "/v1/models", "")
	requireOpenAIError(t, rec.Code, rec.Body.String(), http.StatusInternalServerError,
		"query models failed", "server_error")

	// models scan failure: a NULL display_name makes rows.Scan fail.
	scan := newTestEnv(t, "http://127.0.0.1:1")
	var chID int64
	if err := scan.db.QueryRow(`SELECT id FROM channels LIMIT 1`).Scan(&chID); err != nil {
		t.Fatal(err)
	}
	if _, err := scan.db.Exec(`DROP TABLE model_routes`); err != nil {
		t.Fatal(err)
	}
	if _, err := scan.db.Exec(`CREATE TABLE model_routes (
		id INTEGER PRIMARY KEY, user_id INTEGER, display_name TEXT, channel_id INTEGER,
		upstream_model TEXT, priority INTEGER, weight INTEGER, enabled INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if _, err := scan.db.Exec(`INSERT INTO model_routes (user_id, display_name, channel_id, upstream_model, priority, weight, enabled)
		VALUES (0, NULL, ?, 'm', 0, 1, 1)`, chID); err != nil {
		t.Fatal(err)
	}
	rec = scan.doAuth(http.MethodGet, "/v1/models", "")
	requireOpenAIError(t, rec.Code, rec.Body.String(), http.StatusInternalServerError,
		"scan models failed", "server_error")

	// chat body read failure.
	bodyErr := newTestEnv(t, "")
	req := httptestNewRequest("/v1/chat/completions", failingReader{})
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec = httptestRecorder()
	bodyErr.uh.ServeHTTP(rec, req)
	requireOpenAIError(t, rec.Code, rec.Body.String(), http.StatusBadRequest,
		"read body failed", "invalid_request_error")

	// responses body read failure.
	req = httptestNewRequest("/v1/responses", failingReader{})
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec = httptestRecorder()
	bodyErr.uh.ServeHTTP(rec, req)
	requireOpenAIError(t, rec.Code, rec.Body.String(), http.StatusBadRequest,
		"read body failed", "invalid_request_error")

	// responses request body too large.
	big := `{"model":"m","input":"` + strings.Repeat("a", maxRequestBody+1) + `"}`
	rec = bodyErr.doAuth(http.MethodPost, "/v1/responses", big)
	requireOpenAIError(t, rec.Code, rec.Body.String(), http.StatusRequestEntityTooLarge,
		"request body too large", "invalid_request_error")
}

func TestMapRouteErrorDoesNotLeakUpstreamDetail(t *testing.T) {
	err := errors.New(`channel foo: upstream status 500 body secret-upstream-detail`)
	code, msg := mapRouteError(err, "m")
	if code != http.StatusBadGateway {
		t.Fatalf("code = %d, want 502", code)
	}
	if msg != "upstream request failed" {
		t.Fatalf("message = %q, want generic text", msg)
	}
	for _, leak := range []string{"foo", "secret-upstream-detail", "upstream status"} {
		if strings.Contains(msg, leak) {
			t.Fatalf("mapped message leaks %q: %s", leak, msg)
		}
	}
	if got := routeErrorType(code); got != "server_error" {
		t.Fatalf("routeErrorType(502) = %q, want server_error", got)
	}
	if got := routeErrorType(http.StatusServiceUnavailable); got != "upstream_error" {
		t.Fatalf("routeErrorType(503) = %q, want upstream_error", got)
	}
}

func TestUpstreamFailureBodyIsGeneric(t *testing.T) {
	srv := httptestStatus(http.StatusInternalServerError, `secret-upstream-detail`)
	defer srv.Close()
	e := newTestEnv(t, srv.URL)
	rec := e.doAuth(http.MethodPost, "/v1/chat/completions",
		`{"model":"m","stream":false,"messages":[{"role":"user","content":"hi"}]}`)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("want 502, got %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	requireOpenAIError(t, rec.Code, body, http.StatusBadGateway, "upstream request failed", "server_error")
	for _, leak := range []string{"secret-upstream-detail", "upstream status", "up:"} {
		if strings.Contains(body, leak) {
			t.Fatalf("response leaks %q: %s", leak, body)
		}
	}
}

func TestResponsesFrameBufferIsBounded(t *testing.T) {
	// An upstream frame that never terminates must be dropped rather than
	// buffered forever; a later complete frame still parses and the stream ends
	// with response.failed instead of response.completed.
	huge := strings.Repeat("x", maxResponsesFrameBytes+1024)
	var b strings.Builder
	b.WriteString(huge)
	b.WriteString("\n\n")
	b.WriteString("data: {\"choices\":[{\"delta\":{\"content\":\"after-overflow\"}}]}\n\n")
	b.WriteString("data: [DONE]\n\n")
	srv := sseStub(b.String())
	defer srv.Close()
	e := newTestEnv(t, srv.URL)
	rec := e.doAuth(http.MethodPost, "/v1/responses", `{"model":"m","input":"hi","stream":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "response.failed") {
		t.Fatalf("expected response.failed after frame overflow, got %s", body)
	}
	if strings.Contains(body, "response.completed") {
		t.Fatalf("overflowed stream must not report completed: %s", body)
	}
	if !strings.Contains(body, "after-overflow") {
		t.Fatalf("a later complete frame must still parse: %s", body)
	}
	if !strings.Contains(body, "[DONE]") {
		t.Fatalf("expected [DONE] sentinel, got %s", body)
	}
}
