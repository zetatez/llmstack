package outbound

import (
	"net/http"
	"testing"
	"time"
)

// 自定义 DialContext 后必须显式 ForceAttemptHTTP2，否则并发流式请求只能各开
// HTTP/1.1 连接并重复 TLS 握手；MaxConnsPerHost 给每 host 连接总数封顶。
func TestNewTransportHTTP2AndConnectionCap(t *testing.T) {
	tr := newTransport(time.Second)
	if !tr.ForceAttemptHTTP2 {
		t.Fatal("ForceAttemptHTTP2 = false, want true (custom DialContext disables HTTP/2 by default)")
	}
	if tr.MaxConnsPerHost != 64 {
		t.Fatalf("MaxConnsPerHost = %d, want 64", tr.MaxConnsPerHost)
	}
	// 既有池参数保持不变。
	if tr.MaxIdleConns != 256 {
		t.Fatalf("MaxIdleConns = %d, want 256", tr.MaxIdleConns)
	}
	if tr.MaxIdleConnsPerHost != 64 {
		t.Fatalf("MaxIdleConnsPerHost = %d, want 64", tr.MaxIdleConnsPerHost)
	}
	if tr.IdleConnTimeout != 90*time.Second {
		t.Fatalf("IdleConnTimeout = %v, want 90s", tr.IdleConnTimeout)
	}
	if tr.TLSHandshakeTimeout != tlsHandshakeTimeout || tlsHandshakeTimeout != 5*time.Second {
		t.Fatalf("TLSHandshakeTimeout = %v (const %v), want 5s", tr.TLSHandshakeTimeout, tlsHandshakeTimeout)
	}
	if tr.ExpectContinueTimeout != time.Second {
		t.Fatalf("ExpectContinueTimeout = %v, want 1s", tr.ExpectContinueTimeout)
	}
	if tr.ResponseHeaderTimeout != time.Second {
		t.Fatalf("ResponseHeaderTimeout = %v, want 1s", tr.ResponseHeaderTimeout)
	}
	// 共享入口返回的 Transport 同样带上 HTTP/2 与连接上限。
	ResetForTest()
	defer ResetForTest()
	for _, shared := range []*http.Transport{Transport(), StreamTransport(time.Second)} {
		if !shared.ForceAttemptHTTP2 {
			t.Fatal("shared transport should enable ForceAttemptHTTP2")
		}
		if shared.MaxConnsPerHost != 64 {
			t.Fatalf("shared transport MaxConnsPerHost = %d, want 64", shared.MaxConnsPerHost)
		}
	}
}

// 同一进程内的非流式请求必须复用同一个 Transport（连接池），否则每个请求
// 都要重新做 SOCKS5 拨号 + TLS 握手，显著放大延迟。
func TestTransportIsShared(t *testing.T) {
	ResetForTest()
	defer ResetForTest()

	a := Transport()
	b := Transport()
	if a != b {
		t.Fatal("Transport() should return the same shared *http.Transport")
	}
}

// 流式 Transport 按响应头超时分档缓存；默认 0 归一为 60s。
func TestStreamTransportCache(t *testing.T) {
	ResetForTest()
	defer ResetForTest()

	a := StreamTransport(time.Second)
	b := StreamTransport(time.Second)
	if a != b {
		t.Fatal("same header timeout should reuse the same transport")
	}
	if a.ResponseHeaderTimeout != time.Second {
		t.Fatalf("ResponseHeaderTimeout = %v, want 1s", a.ResponseHeaderTimeout)
	}

	d := StreamTransport(0)
	if d.ResponseHeaderTimeout != 60*time.Second {
		t.Fatalf("default ResponseHeaderTimeout = %v, want 60s", d.ResponseHeaderTimeout)
	}
	if d == a {
		t.Fatal("different header timeouts should use different transports")
	}
}

// 代理切换后必须丢弃旧连接池，避免复用按旧代理建立的连接。
func TestSetProxyResetsTransports(t *testing.T) {
	ResetForTest()
	defer ResetForTest()

	before := Transport()
	beforeStream := StreamTransport(time.Second)

	if err := SetProxy("socks5://127.0.0.1:1080"); err != nil {
		t.Fatalf("SetProxy: %v", err)
	}
	after := Transport()
	if after == before {
		t.Fatal("proxy change should rebuild the base transport")
	}
	if got := StreamTransport(time.Second); got == beforeStream {
		t.Fatal("proxy change should rebuild stream transports")
	}
	if SOCKSForTest() == nil {
		t.Fatal("socks dialer should be configured")
	}

	if err := SetProxy(""); err != nil {
		t.Fatalf("SetProxy(empty): %v", err)
	}
	if SOCKSForTest() != nil {
		t.Fatal("empty proxy should clear socks dialer")
	}
	if tr := Transport(); tr.Proxy != nil {
		t.Fatal("empty proxy should clear http proxy")
	}
}
