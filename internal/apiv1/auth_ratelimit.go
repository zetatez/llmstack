package apiv1

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"llmstack/internal/app"
)

// 认证接口限流默认阈值（可由 settings 覆盖，见 authLimitCatalog）。
const (
	defaultAuthLoginIP     = 20 // 每 IP 每分钟 login 尝试
	defaultAuthLoginEmail  = 10 // 每邮箱每分钟 login 失败
	defaultAuthSendCodeIP  = 10 // 每 IP 每 15 分钟 send-code
	defaultAuthSendCodeEm  = 3  // 每邮箱每 15 分钟 send-code
	defaultAuthSendCodeDay = 10 // 每邮箱每天 send-code
	defaultAuthRegisterIP  = 10 // 每 IP 每 15 分钟 register
)

const (
	authRateLoginWindow    = time.Minute
	authRateSendCodeWindow = 15 * time.Minute
	authRateSendCodeDay    = 24 * time.Hour
	authRateRegisterWindow = 15 * time.Minute
	authRateSweepInterval  = time.Minute
)

var (
	authRateMu sync.RWMutex
	authRate   = newRateLimiter()
)

func resetAuthRateLimiter() {
	authRateMu.Lock()
	authRate = newRateLimiter()
	authRateMu.Unlock()
}

func setAuthRateLimiter(l *rateLimiter) {
	authRateMu.Lock()
	authRate = l
	authRateMu.Unlock()
}

func getAuthRateLimiter() *rateLimiter {
	authRateMu.RLock()
	defer authRateMu.RUnlock()
	return authRate
}

type rateEntry struct {
	count  int
	start  time.Time
	window time.Duration
}

// rateLimiter 固定窗口限流器（并发安全、单进程内存态）。
// key 前缀包含作用域与维度（如 auth_login|ip|1.2.3.4），窗口长度随参数传入，
// 因此修改 settings 后条目自动按新窗口重置。
type rateLimiter struct {
	mu  sync.Mutex
	m   map[string]*rateEntry
	now func() time.Time
}

func newRateLimiter() *rateLimiter {
	return &rateLimiter{m: map[string]*rateEntry{}, now: time.Now}
}

// Allow 预检查 key 在 window 内是否仍可放行（不计数）。
func (l *rateLimiter) Allow(key string, max int, window time.Duration) (bool, int) {
	if max <= 0 || window <= 0 {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	e := l.m[key]
	if e == nil || now.Sub(e.start) >= window {
		return true, 0
	}
	if e.count >= max {
		return false, retryAfter(now, e.start, window)
	}
	return true, 0
}

// Add 记录一次尝试；返回记录后是否仍不超过 max。
func (l *rateLimiter) Add(key string, max int, window time.Duration) (bool, int) {
	if max <= 0 || window <= 0 {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	e := l.m[key]
	if e == nil || now.Sub(e.start) >= window || e.window != window {
		e = &rateEntry{start: now, window: window}
		l.m[key] = e
	}
	e.count++
	if e.count > max {
		return false, retryAfter(now, e.start, window)
	}
	if len(l.m) > 4096 {
		l.sweepLocked(now)
	}
	return true, 0
}

// Reset 清除某个 key 的计数（如登录成功后清除该邮箱的失败计数）。
func (l *rateLimiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, key)
}

func retryAfter(now, start time.Time, window time.Duration) int {
	rem := window - now.Sub(start)
	if rem <= 0 {
		return 1
	}
	secs := int(rem / time.Second)
	if rem > time.Duration(secs)*time.Second {
		secs++
	}
	if secs < 1 {
		secs = 1
	}
	return secs
}

// Sweep 清理窗口已过期的条目，返回清理数量。
func (l *rateLimiter) Sweep(now time.Time) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sweepLocked(now)
}

func (l *rateLimiter) sweepLocked(now time.Time) int {
	n := 0
	for k, e := range l.m {
		win := e.window
		if win <= 0 {
			win = authRateSendCodeDay
		}
		if now.Sub(e.start) >= win {
			delete(l.m, k)
			n++
		}
	}
	// 兜底：条目仍过多时按最旧起点裁掉一批，避免内存无界增长。
	if len(l.m) > 8192 {
		var oldest time.Time
		for _, e := range l.m {
			if oldest.IsZero() || e.start.Before(oldest) {
				oldest = e.start
			}
		}
		cutoff := oldest.Add(time.Minute)
		for k, e := range l.m {
			if !e.start.After(cutoff) {
				delete(l.m, k)
				n++
			}
		}
	}
	return n
}

func (l *rateLimiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.m)
}

var authRateSweepOnce sync.Once

// ensureAuthRateSweeper 启动后台定期清理（每分钟），避免限流表常驻过期条目。
func ensureAuthRateSweeper() {
	authRateSweepOnce.Do(func() {
		go func() {
			t := time.NewTicker(authRateSweepInterval)
			defer t.Stop()
			for range t.C {
				getAuthRateLimiter().Sweep(time.Now())
			}
		}()
	})
}

// ---- settings ----

const (
	settingAuthLoginIPPerMin    = "auth_login_ip_per_min"
	settingAuthLoginEmailPerMin = "auth_login_email_per_min"
	settingAuthSendCodeIP       = "auth_send_code_ip_per_15min"
	settingAuthSendCodeEmail    = "auth_send_code_email_per_15min"
	settingAuthSendCodeEmailDay = "auth_send_code_email_per_day"
	settingAuthRegisterIP       = "auth_register_ip_per_15min"
)

var authLimitCatalog = []settingDef{
	{classification: "Auth limit", key: settingAuthLoginIPPerMin, description: "Login attempts per IP per minute (0 = disabled)", def: strconv.Itoa(defaultAuthLoginIP), mutable: true},
	{classification: "Auth limit", key: settingAuthLoginEmailPerMin, description: "Failed login attempts per email per minute (0 = disabled)", def: strconv.Itoa(defaultAuthLoginEmail), mutable: true},
	{classification: "Auth limit", key: settingAuthSendCodeIP, description: "Verification code requests per IP per 15 minutes (0 = disabled)", def: strconv.Itoa(defaultAuthSendCodeIP), mutable: true},
	{classification: "Auth limit", key: settingAuthSendCodeEmail, description: "Verification code requests per email per 15 minutes (0 = disabled)", def: strconv.Itoa(defaultAuthSendCodeEm), mutable: true},
	{classification: "Auth limit", key: settingAuthSendCodeEmailDay, description: "Verification code requests per email per day (0 = disabled)", def: strconv.Itoa(defaultAuthSendCodeDay), mutable: true},
	{classification: "Auth limit", key: settingAuthRegisterIP, description: "Registration attempts per IP per 15 minutes (0 = disabled)", def: strconv.Itoa(defaultAuthRegisterIP), mutable: true},
}

// authLimit 读取可热改的认证限流阈值；空/非法/负数回退默认值，0 表示禁用该维度。
func authLimit(a *app.App, key string, def int) int {
	v, err := a.GetSetting(key)
	if err != nil || strings.TrimSpace(v) == "" {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 0 {
		return def
	}
	return n
}

// authLimitKey 拼接限流键：scope + 维度 + 值（邮箱按规范化值计数，不暴露是否存在）。
func authLimitKey(scope, dim, val string) string {
	return scope + "|" + dim + "|" + val
}

// writeRateLimited 返回标准 429（带 Retry-After），消息不泄露账号是否存在。
func writeRateLimited(c *gin.Context, retry int) {
	if retry <= 0 {
		retry = 1
	}
	c.Header("Retry-After", fmt.Sprintf("%d", retry))
	c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "too many requests"})
}
