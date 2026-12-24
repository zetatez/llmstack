package main

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"llmstack/internal/config"
)

// 访问日志不能带查询串：/v1/listen?api_key=ek_xxx 的会话令牌不得落入日志。
func TestAccessLogOmitsQueryString(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const wsToken = "ek_ws_session_token_abc123"

	var buf bytes.Buffer
	origOut := log.Writer()
	origFlags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(origOut)
		log.SetFlags(origFlags)
	})

	r := gin.New()
	r.Use(accessLogMiddleware())
	r.GET("/v1/listen", func(c *gin.Context) { c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodGet, "/v1/listen?api_key="+wsToken, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}

	got := buf.String()
	if !strings.Contains(got, "/v1/listen") || !strings.Contains(got, "GET") || !strings.Contains(got, "200") {
		t.Fatalf("log = %q, want method/path/status", got)
	}
	if strings.Contains(got, wsToken) {
		t.Fatalf("log leaked api_key value %q: %q", wsToken, got)
	}
	if strings.Contains(got, "api_key=") {
		t.Fatalf("log leaked api_key query parameter: %q", got)
	}
	if strings.Contains(got, "?") {
		t.Fatalf("log must not include query string: %q", got)
	}
}

// 启动日志里的代理地址必须去掉 userinfo，避免凭据进日志。
func TestMaskProxyForLog(t *testing.T) {
	got := maskProxyForLog("socks5://user:pass@proxy:1080")
	if got != "socks5://proxy:1080" {
		t.Fatalf("maskProxyForLog = %q, want socks5://proxy:1080", got)
	}
	if strings.Contains(got, "user") || strings.Contains(got, "pass") || strings.Contains(got, "@") {
		t.Fatalf("masked proxy still contains userinfo: %q", got)
	}
	if !strings.Contains(got, "proxy:1080") {
		t.Fatalf("masked proxy lost host:port: %q", got)
	}
	if plain := maskProxyForLog("socks5://127.0.0.1:7891"); plain != "socks5://127.0.0.1:7891" {
		t.Fatalf("proxy without userinfo changed: %q", plain)
	}
}

func TestShutdownGraceFromConfig(t *testing.T) {
	// 默认 280（字段省略时）
	cfg := config.Default()
	if cfg.ShutdownGrace != 280 {
		t.Fatalf("default ShutdownGrace = %d, want 280", cfg.ShutdownGrace)
	}
}

func TestShutdownGraceLoadedFromYAML(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(p, []byte("shutdown_grace: 5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.ShutdownGrace != 5 {
		t.Fatalf("ShutdownGrace = %d, want 5", cfg.ShutdownGrace)
	}
}

func TestShutdownGraceInvalidFallsBack(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(p, []byte("shutdown_grace: 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.ShutdownGrace != 280 {
		t.Fatalf("ShutdownGrace = %d, want default 280", cfg.ShutdownGrace)
	}
}
