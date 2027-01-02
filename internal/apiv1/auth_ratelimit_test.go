package apiv1

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

// authTestLimiter 注入可控时钟的限流器，返回推进时间函数。
func authTestLimiter(t *testing.T) (*rateLimiter, func(time.Duration)) {
	t.Helper()
	now := time.Now()
	l := newRateLimiter()
	l.now = func() time.Time { return now }
	setAuthRateLimiter(l)
	t.Cleanup(resetAuthRateLimiter)
	return l, func(d time.Duration) { now = now.Add(d) }
}

func authLoginReq(r http.Handler, email, password, ip string) *http.Response {
	w := doRemote(r, http.MethodPost, "/api/auth/login",
		fmt.Sprintf(`{"email":%q,"password":%q}`, email, password), "", ip)
	return w.Result()
}

func TestLoginEmailRateLimitAndReset(t *testing.T) {
	a := newApp(t)
	r, m := newAuthRouter(a)
	if err := a.SetSetting(settingAuthLoginEmailPerMin, "3"); err != nil {
		t.Fatal(err)
	}
	authTestLimiter(t)
	registerUser(t, r, m, "bob@example.com", "password123")
	registerUser(t, r, m, "eve@example.com", "password123")

	for i := 0; i < 3; i++ {
		if res := authLoginReq(r, "bob@example.com", "wrong-password", "198.51.100.21:1111"); res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d, want 401", i, res.StatusCode)
		}
	}
	// 第 4 次即使密码正确也应 429，并带 Retry-After；报文不泄露账号是否存在。
	res := authLoginReq(r, "bob@example.com", "password123", "198.51.100.21:1111")
	if res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("over-limit = %d, want 429", res.StatusCode)
	}
	if res.Header.Get("Retry-After") == "" {
		t.Fatal("429 should include Retry-After")
	}
	// 不同邮箱（同 IP）不受该邮箱计数影响。
	if res := authLoginReq(r, "eve@example.com", "password123", "198.51.100.21:1111"); res.StatusCode != http.StatusOK {
		t.Fatalf("other email = %d, want 200", res.StatusCode)
	}
	// 同一邮箱换 IP 仍受该邮箱失败计数约束（防分布式爆破）。
	if res := authLoginReq(r, "bob@example.com", "password123", "198.51.100.22:2222"); res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("other ip same email = %d, want 429", res.StatusCode)
	}
	// 未注册邮箱使用同样的限流键与通用 429 报文，不泄露账号是否存在。
	for i := 0; i < 3; i++ {
		res := authLoginReq(r, "ghost@example.com", "wrong-password", "198.51.100.23:3333")
		if res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("ghost attempt %d = %d, want 401", i, res.StatusCode)
		}
	}
	res = authLoginReq(r, "ghost@example.com", "wrong-password", "198.51.100.24:4444")
	if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") == "" {
		t.Fatalf("ghost over-limit = %d, want 429 with Retry-After", res.StatusCode)
	}
}

func TestLoginSuccessResetsEmailCounter(t *testing.T) {
	a := newApp(t)
	r, m := newAuthRouter(a)
	if err := a.SetSetting(settingAuthLoginEmailPerMin, "3"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetSetting(settingAuthLoginIPPerMin, "100"); err != nil {
		t.Fatal(err)
	}
	authTestLimiter(t)
	registerUser(t, r, m, "reset@example.com", "password123")

	for i := 0; i < 2; i++ {
		authLoginReq(r, "reset@example.com", "wrong-password", "198.51.100.31:1111")
	}
	if res := authLoginReq(r, "reset@example.com", "password123", "198.51.100.31:1111"); res.StatusCode != http.StatusOK {
		t.Fatalf("valid login before limit = %d, want 200", res.StatusCode)
	}
	// 成功后失败计数清零：仍可再次失败三次而不立即 429。
	for i := 0; i < 3; i++ {
		if res := authLoginReq(r, "reset@example.com", "wrong-password", "198.51.100.31:1111"); res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("post-reset attempt %d = %d, want 401", i, res.StatusCode)
		}
	}
	if res := authLoginReq(r, "reset@example.com", "password123", "198.51.100.31:1111"); res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("after 3 fresh failures = %d, want 429", res.StatusCode)
	}
}

func TestLoginIPRateLimit(t *testing.T) {
	a := newApp(t)
	r, m := newAuthRouter(a)
	if err := a.SetSetting(settingAuthLoginIPPerMin, "2"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetSetting(settingAuthLoginEmailPerMin, "100"); err != nil {
		t.Fatal(err)
	}
	authTestLimiter(t)
	registerUser(t, r, m, "ip1@example.com", "password123")
	registerUser(t, r, m, "ip2@example.com", "password123")

	const ip = "198.51.100.41:1111"
	if res := authLoginReq(r, "ip1@example.com", "password123", ip); res.StatusCode != http.StatusOK {
		t.Fatalf("first = %d", res.StatusCode)
	}
	if res := authLoginReq(r, "ip2@example.com", "password123", ip); res.StatusCode != http.StatusOK {
		t.Fatalf("second = %d", res.StatusCode)
	}
	if res := authLoginReq(r, "ip1@example.com", "password123", ip); res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("third from same IP = %d, want 429", res.StatusCode)
	}
	if res := authLoginReq(r, "ip1@example.com", "password123", "198.51.100.42:2222"); res.StatusCode != http.StatusOK {
		t.Fatalf("other IP = %d, want 200", res.StatusCode)
	}
}

func TestSendCodeRateLimitIPAndEmail(t *testing.T) {
	a := newApp(t)
	r, m := newAuthRouter(a)
	if err := a.SetSetting(settingAuthSendCodeIP, "2"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetSetting(settingAuthSendCodeEmail, "100"); err != nil {
		t.Fatal(err)
	}
	authTestLimiter(t)
	invite := issueInviteCode(t, r)

	send := func(email, ip string) *http.Response {
		w := doRemote(r, http.MethodPost, "/api/auth/send-code",
			fmt.Sprintf(`{"email":%q,"invite_code":%q}`, email, invite), "", ip)
		return w.Result()
	}
	const ip = "198.51.100.51:1111"
	if res := send("sc1@example.com", ip); res.StatusCode != http.StatusOK {
		t.Fatalf("first send-code = %d", res.StatusCode)
	}
	if res := send("sc2@example.com", ip); res.StatusCode != http.StatusOK {
		t.Fatalf("second send-code = %d", res.StatusCode)
	}
	res := send("sc3@example.com", ip)
	if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") == "" {
		t.Fatalf("third send-code from IP = %d (Retry-After=%q), want 429", res.StatusCode, res.Header.Get("Retry-After"))
	}
	// 其它 IP 用新邮箱不受该 IP 计数影响。
	if res := send("sc4@example.com", "198.51.100.52:2222"); res.StatusCode != http.StatusOK {
		t.Fatalf("other IP send-code = %d, want 200", res.StatusCode)
	}
	if m.code("sc4@example.com") == "" {
		t.Fatal("expected verification code to be sent")
	}
	// 既有 60 秒重发冷却仍生效（并带 Retry-After）。
	if res := send("sc1@example.com", "198.51.100.53:3333"); res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") == "" {
		t.Fatalf("resend cooldown = %d (Retry-After=%q), want 429", res.StatusCode, res.Header.Get("Retry-After"))
	}

	// 邮箱维度：同一邮箱跨 IP 也受 15 分钟窗口限制（此处阈值调为 1）。
	if err := a.SetSetting(settingAuthSendCodeEmail, "1"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetSetting(settingAuthSendCodeIP, "100"); err != nil {
		t.Fatal(err)
	}
	authTestLimiter(t)
	if res := send("same@example.com", "198.51.100.61:1111"); res.StatusCode != http.StatusOK {
		t.Fatalf("same-email first = %d", res.StatusCode)
	}
	// 清除验证码记录以绕过 60 秒重发冷却，单独验证邮箱维度限流桶。
	if _, err := a.DB.Exec(`DELETE FROM email_verification_codes WHERE email=?`, "same@example.com"); err != nil {
		t.Fatal(err)
	}
	if res := send("same@example.com", "198.51.100.62:2222"); res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("same-email second from other IP = %d, want 429", res.StatusCode)
	}
}

func TestSendCodeDailyLimit(t *testing.T) {
	a := newApp(t)
	r, _ := newAuthRouter(a)
	if err := a.SetSetting(settingAuthSendCodeEmailDay, "1"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetSetting(settingAuthSendCodeEmail, "100"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetSetting(settingAuthSendCodeIP, "100"); err != nil {
		t.Fatal(err)
	}
	authTestLimiter(t)
	invite := issueInviteCode(t, r)
	body := fmt.Sprintf(`{"email":"daily@example.com","invite_code":%q}`, invite)
	if w := doRemote(r, http.MethodPost, "/api/auth/send-code", body, "", "198.51.100.71:1111"); w.Code != http.StatusOK {
		t.Fatalf("first daily send-code = %d body=%s", w.Code, w.Body.String())
	}
	w := doRemote(r, http.MethodPost, "/api/auth/send-code", body, "", "198.51.100.72:2222")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("second send-code should hit daily/cooldown limit = %d, want 429", w.Code)
	}
}

func TestRegisterIPRateLimit(t *testing.T) {
	a := newApp(t)
	r, _ := newAuthRouter(a)
	if err := a.SetSetting(settingAuthRegisterIP, "2"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetSetting("registration_invite_required", "0"); err != nil {
		t.Fatal(err)
	}
	authTestLimiter(t)

	reg := func(email, ip string) *http.Response {
		w := doRemote(r, http.MethodPost, "/api/auth/register",
			fmt.Sprintf(`{"name":"U","email":%q,"password":%q,"code":"123456"}`, email, "password123"), "", ip)
		return w.Result()
	}
	const ip = "198.51.100.81:1111"
	// 前两次（无效验证码）应返回 400，但仍计数。
	for i := 0; i < 2; i++ {
		if res := reg(fmt.Sprintf("reg%d@example.com", i), ip); res.StatusCode != http.StatusBadRequest {
			t.Fatalf("register %d = %d, want 400", i, res.StatusCode)
		}
	}
	res := reg("reg2@example.com", ip)
	if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") == "" {
		t.Fatalf("third register from IP = %d, want 429 with Retry-After", res.StatusCode)
	}
	// 其它 IP 不受影响。
	if res := reg("reg3@example.com", "198.51.100.82:2222"); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("other IP register = %d, want 400", res.StatusCode)
	}
}

func TestRateLimiterSweepExpiresEntries(t *testing.T) {
	now := time.Now()
	l := newRateLimiter()
	l.now = func() time.Time { return now }

	for i := 0; i < 5; i++ {
		if ok, _ := l.Add(fmt.Sprintf("min:%d", i), 10, time.Minute); !ok {
			t.Fatalf("min key %d should pass", i)
		}
	}
	if ok, _ := l.Add("day:1", 10, 24*time.Hour); !ok {
		t.Fatal("day key should pass")
	}
	if got := l.size(); got != 6 {
		t.Fatalf("size = %d, want 6", got)
	}
	now = now.Add(2 * time.Minute)
	if n := l.Sweep(now); n != 5 {
		t.Fatalf("sweep removed %d, want 5 expired minute entries", n)
	}
	if got := l.size(); got != 1 {
		t.Fatalf("after sweep size = %d, want 1 (day entry kept)", got)
	}
	// 过期后同一 key 重新计数。
	if ok, _ := l.Add("min:0", 10, time.Minute); !ok {
		t.Fatal("expired key should be usable again")
	}
}

func TestRateLimiterConcurrentSafe(t *testing.T) {
	l := newRateLimiter()
	done := make(chan struct{})
	for i := 0; i < 8; i++ {
		go func() {
			for j := 0; j < 500; j++ {
				l.Add("shared", 100, time.Minute)
				l.Allow("shared", 100, time.Minute)
				if j%50 == 0 {
					l.Reset("shared")
					l.Sweep(time.Now())
				}
			}
			done <- struct{}{}
		}()
	}
	for i := 0; i < 8; i++ {
		<-done
	}
}

func TestAuthLimitSettingsExposedAndMutable(t *testing.T) {
	a := newApp(t)
	r := newRouter(a, nil)
	tok := testAdminToken

	w := do(r, http.MethodGet, basePath+"/settings", "", tok, "")
	if w.Code != http.StatusOK {
		t.Fatalf("get settings = %d body=%s", w.Code, w.Body.String())
	}
	var got struct {
		Data []SettingItem `json:"data"`
	}
	decodeBody(t, w, &got)
	vals := map[string]string{}
	classes := map[string]string{}
	for _, it := range got.Data {
		vals[it.Key] = it.Val
		classes[it.Key] = it.Classification
	}
	for key, want := range map[string]string{
		settingAuthLoginIPPerMin:    "20",
		settingAuthLoginEmailPerMin: "10",
		settingAuthSendCodeIP:       "10",
		settingAuthSendCodeEmail:    "3",
		settingAuthSendCodeEmailDay: "10",
		settingAuthRegisterIP:       "10",
	} {
		if vals[key] != want {
			t.Fatalf("setting %s default = %q, want %q", key, vals[key], want)
		}
		if classes[key] != "Auth limit" {
			t.Fatalf("setting %s classification = %q, want Auth limit", key, classes[key])
		}
	}
	// 管理员可通过 settings API 热改阈值。
	w = do(r, http.MethodPut, basePath+"/settings",
		fmt.Sprintf(`{"data":[{"key":%q,"val":"4"}]}`, settingAuthLoginEmailPerMin), tok, "")
	if w.Code != http.StatusOK {
		t.Fatalf("update auth limit = %d body=%s", w.Code, w.Body.String())
	}
	if got := authLimit(a, settingAuthLoginEmailPerMin, defaultAuthLoginEmail); got != 4 {
		t.Fatalf("authLimit after update = %d, want 4", got)
	}
	// 非法值回退默认；0 表示禁用该维度。
	if err := a.SetSetting(settingAuthLoginEmailPerMin, "abc"); err != nil {
		t.Fatal(err)
	}
	if got := authLimit(a, settingAuthLoginEmailPerMin, defaultAuthLoginEmail); got != defaultAuthLoginEmail {
		t.Fatalf("invalid setting should fall back to default, got %d", got)
	}
	if err := a.SetSetting(settingAuthLoginEmailPerMin, "0"); err != nil {
		t.Fatal(err)
	}
	l := newRateLimiter()
	if ok, _ := l.Add("k", authLimit(a, settingAuthLoginEmailPerMin, defaultAuthLoginEmail), time.Minute); !ok {
		t.Fatal("0 threshold should disable limiting")
	}
}
