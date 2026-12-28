package gateway

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"llmstack/internal/models"
	"llmstack/internal/store"
)

func (e *testEnv) waitLog(want int) []*models.RequestLog {
	e.t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		logs, err := store.QueryLogs(e.db, store.LogFilter{Limit: 100})
		if err == nil && len(logs) >= want {
			return logs
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("timed out waiting for %d logs, got %d (err=%v)", want, len(logs), err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestPlainUpstream4xxLogsFullSanitizedBody(t *testing.T) {
	srv := httptestStatus(http.StatusUnprocessableEntity, `{"error":{"message":"bad key sk-upstream-secret123 around here","type":"invalid_request_error"},"padding":"tail-visible"}`)
	defer srv.Close()
	e := newTestEnv(t, srv.URL)
	rec := e.doAuth(http.MethodPost, "/v1/chat/completions", `{"model":"m","stream":false,"messages":[{"role":"user","content":"hi"}]}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("want 422, got %d", rec.Code)
	}
	logs := e.waitLog(1)
	got := logs[0]
	if got.Status != "error" || got.UpstreamStatus != http.StatusUnprocessableEntity {
		t.Fatalf("log status fields wrong: %+v", got)
	}
	if !strings.Contains(got.ErrorDetail, "tail-visible") || !strings.Contains(got.ErrorDetail, "bad key") {
		t.Fatalf("full upstream body missing: %s", got.ErrorDetail)
	}
	if strings.Contains(got.ErrorDetail, "sk-upstream-secret123") {
		t.Fatalf("upstream secret leaked: %s", got.ErrorDetail)
	}
}

func TestRouteErrorLogsChannelAndFullUpstreamBody(t *testing.T) {
	srv := httptestStatus(http.StatusInternalServerError, `{"error":{"message":"upstream overload detail"},"extra":"`+strings.Repeat("x", 500)+`"}`)
	defer srv.Close()
	e := newTestEnv(t, srv.URL)
	rec := e.doAuth(http.MethodPost, "/v1/chat/completions", `{"model":"m","stream":false,"messages":[{"role":"user","content":"hi"}]}`)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("want 502, got %d", rec.Code)
	}
	logs := e.waitLog(1)
	got := logs[0]
	if got.UpstreamStatus != http.StatusInternalServerError || !strings.Contains(got.ErrorDetail, "channel=up") {
		t.Fatalf("route error detail wrong: %+v", got)
	}
	if len(got.ErrorDetail) <= 300 || !strings.Contains(got.ErrorDetail, strings.Repeat("x", 400)) {
		t.Fatalf("route error body looks truncated early: len=%d", len(got.ErrorDetail))
	}
}

func TestMissingAuthLogsFullDetail(t *testing.T) {
	e := newTestEnv(t, "")
	rec := e.do(http.MethodGet, "/v1/models", "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", rec.Code)
	}
	logs := e.waitLog(1)
	if logs[0].ErrorCode != "auth_failed" || logs[0].UpstreamStatus != http.StatusUnauthorized || !strings.Contains(logs[0].ErrorDetail, "missing Authorization") {
		t.Fatalf("auth failure log wrong: %+v", logs[0])
	}
}

func TestStreamInterruptedLogsDetail(t *testing.T) {
	srv := sseAbruptStub(`{"id":"1","choices":[{"delta":{"content":"partial"}}]}`)
	defer srv.Close()
	e := newTestEnv(t, srv.URL)
	rec := e.doAuth(http.MethodPost, "/v1/chat/completions", `{"model":"m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rec.Code)
	}
	logs := e.waitLog(1)
	if logs[0].ErrorCode != "stream_interrupted" || !strings.Contains(logs[0].ErrorDetail, "upstream stream interrupted") {
		t.Fatalf("stream error detail wrong: %+v", logs[0])
	}
}
