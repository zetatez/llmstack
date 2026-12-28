package apiv1

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"llmstack/internal/app"
	"llmstack/internal/models"
	"llmstack/internal/router"
	"llmstack/internal/store"
)

type captureMailer struct {
	mu    sync.Mutex
	codes map[string]string
}

func (m *captureMailer) SendVerificationCode(to, code string, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.codes == nil {
		m.codes = map[string]string{}
	}
	m.codes[to] = code
	return nil
}

func (m *captureMailer) code(to string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.codes[to]
}

// newAuthRouter 注册用户认证 API 与管理端业务 API（同一实例内测试跨用户隔离）。
func newAuthRouter(a *app.App) (*gin.Engine, *captureMailer) {
	gin.SetMode(gin.TestMode)
	opLimit = newOpLimiter()
	m := &captureMailer{}
	a.Mailer = m
	r := gin.New()
	RegisterAuth(r.Group("/api/auth"), a)
	Register(r.Group(basePath), a, nil)
	return r, m
}

func sessionCookie(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name != adminSessionCookie && c.Value != "" {
			return c
		}
	}
	return nil
}

func issueInviteCode(t *testing.T, r http.Handler) string {
	t.Helper()
	w := do(r, http.MethodGet, basePath+"/invites", "", testAdminToken, "")
	if w.Code != http.StatusOK {
		t.Fatalf("get current invite = %d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Data registrationInviteView `json:"data"`
	}
	decodeBody(t, w, &out)
	if out.Data.Code == "" {
		t.Fatalf("invite response missing code: %s", w.Body.String())
	}
	return out.Data.Code
}

// registerPending 完成公开自助注册并返回待审批会话与用户 id。
func registerPending(t *testing.T, r http.Handler, m *captureMailer, email, password string) (*http.Cookie, int64) {
	t.Helper()
	normalized := strings.ToLower(strings.TrimSpace(email))
	invite := issueInviteCode(t, r)
	ws := do(r, http.MethodPost, "/api/auth/send-code",
		fmt.Sprintf(`{"email":%q,"invite_code":%q}`, normalized, invite), "", "")
	if ws.Code != http.StatusOK {
		t.Fatalf("send-code %s = %d body=%s", email, ws.Code, ws.Body.String())
	}
	code := m.code(normalized)
	if code == "" {
		t.Fatalf("no verification code captured for %s", email)
	}
	w := do(r, http.MethodPost, "/api/auth/register",
		fmt.Sprintf(`{"name":"Test User","email":%q,"password":%q,"code":%q,"invite_code":%q}`, email, password, code, invite), "", "")
	if w.Code != http.StatusCreated {
		t.Fatalf("register %s = %d body=%s", email, w.Code, w.Body.String())
	}
	ck := sessionCookie(t, w)
	if ck == nil {
		t.Fatal("register must set session cookie")
	}
	var out struct {
		User struct {
			ID     int64  `json:"id"`
			Email  string `json:"email"`
			Status int    `json:"status"`
		} `json:"user"`
	}
	decodeBody(t, w, &out)
	if out.User.ID == 0 || out.User.Email == "" {
		t.Fatalf("register response missing user: %s", w.Body.String())
	}
	if out.User.Status != models.UserStatusPending {
		t.Fatalf("register status = %d, want pending (%d)", out.User.Status, models.UserStatusPending)
	}
	return ck, out.User.ID
}

// approveUser 由管理员审批通过新注册用户。
func approveUser(t *testing.T, r http.Handler, id int64) {
	t.Helper()
	w := do(r, http.MethodPut, fmt.Sprintf("%s/users/%d", basePath, id), `{"status":1}`, testAdminToken, "")
	if w.Code != http.StatusOK {
		t.Fatalf("approve user = %d body=%s", w.Code, w.Body.String())
	}
}

// registerUser 注册并审批通过一个可正常使用的普通用户。
func registerUser(t *testing.T, r http.Handler, m *captureMailer, email, password string) (*http.Cookie, int64) {
	t.Helper()
	ck, id := registerPending(t, r, m, email, password)
	approveUser(t, r, id)
	return ck, id
}

func TestPendingRegistrationRequiresAdminApproval(t *testing.T) {
	a := newApp(t)
	r, m := newAuthRouter(a)

	// 使用邀请码注册后进入待审批状态。
	ck, id := registerPending(t, r, m, "pending@example.com", "password123")

	// 待审批账号可查看 /me 和登录，但不能使用任何业务 API。
	if w := doCookie(r, http.MethodGet, "/api/auth/me", "", ck); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":2`) {
		t.Fatalf("pending me = %d body=%s", w.Code, w.Body.String())
	}
	if w := doCookie(r, http.MethodGet, basePath+"/channels", "", ck); w.Code != http.StatusForbidden {
		t.Fatalf("pending user channels = %d, want 403; body=%s", w.Code, w.Body.String())
	}
	wLogin := do(r, http.MethodPost, "/api/auth/login", `{"email":"pending@example.com","password":"password123"}`, "", "")
	if wLogin.Code != http.StatusOK || !strings.Contains(wLogin.Body.String(), `"status":2`) {
		t.Fatalf("pending login = %d body=%s", wLogin.Code, wLogin.Body.String())
	}
	ckLogin := sessionCookie(t, wLogin)
	if ckLogin == nil {
		t.Fatal("pending login must set session cookie")
	}

	// 管理员列表显示待审批状态；审批通过后原会话立即可用。
	w := do(r, http.MethodGet, basePath+"/users", "", testAdminToken, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":2`) {
		t.Fatalf("admin list pending user = %d body=%s", w.Code, w.Body.String())
	}
	approveUser(t, r, id)
	if w := doCookie(r, http.MethodGet, basePath+"/channels", "", ckLogin); w.Code != http.StatusOK {
		t.Fatalf("approved user channels = %d, want 200; body=%s", w.Code, w.Body.String())
	}

	// 管理员拒绝（禁用）后待审批账号无法登录，也不能使用会话。
	ck2, id2 := registerPending(t, r, m, "reject@example.com", "password123")
	if w := do(r, http.MethodPut, fmt.Sprintf("%s/users/%d", basePath, id2), `{"status":0}`, testAdminToken, ""); w.Code != http.StatusOK {
		t.Fatalf("reject pending user = %d body=%s", w.Code, w.Body.String())
	}
	if w := doCookie(r, http.MethodGet, "/api/auth/me", "", ck2); w.Code != http.StatusUnauthorized {
		t.Fatalf("rejected pending me = %d, want 401", w.Code)
	}
	if w := do(r, http.MethodPost, "/api/auth/login", `{"email":"reject@example.com","password":"password123"}`, "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("rejected pending login = %d, want 401", w.Code)
	}
}

func TestAuthRegisterValidationAndDuplicate(t *testing.T) {
	a := newApp(t)
	r, m := newAuthRouter(a)

	invite := issueInviteCode(t, r)
	// 非法邮箱 / 过短密码 -> 400
	for _, body := range []string{
		fmt.Sprintf(`{"name":"Test User","email":"not-an-email","password":"password123","invite_code":%q}`, invite),
		fmt.Sprintf(`{"name":"Test User","email":"a@b.com","password":"short","invite_code":%q}`, invite),
		fmt.Sprintf(`{"name":"Test User","email":"","password":"password123","invite_code":%q}`, invite),
		fmt.Sprintf(`{"email":"noname@example.com","password":"password123","invite_code":%q}`, invite),
	} {
		if w := do(r, http.MethodPost, "/api/auth/register", body, "", ""); w.Code != http.StatusBadRequest {
			t.Fatalf("register %s = %d, want 400", body, w.Code)
		}
	}

	// 未提供/错误验证码不能注册
	if w := do(r, http.MethodPost, "/api/auth/register",
		fmt.Sprintf(`{"name":"Test User","email":"nocode@example.com","password":"password123","invite_code":%q}`, invite), "", ""); w.Code != http.StatusBadRequest {
		t.Fatalf("register without code = %d, want 400", w.Code)
	}
	ws := do(r, http.MethodPost, "/api/auth/send-code",
		fmt.Sprintf(`{"email":"wrongcode@example.com","invite_code":%q}`, invite), "", "")
	if ws.Code != http.StatusOK {
		t.Fatalf("send-code wrongcode = %d body=%s", ws.Code, ws.Body.String())
	}
	if w := do(r, http.MethodPost, "/api/auth/register",
		fmt.Sprintf(`{"name":"Test User","email":"wrongcode@example.com","password":"password123","code":"000000","invite_code":%q}`, invite),
		"", ""); w.Code != http.StatusBadRequest && m.code("wrongcode@example.com") != "000000" {
		t.Fatalf("register wrong code = %d, want 400", w.Code)
	}

	// 大小写/空白规范化后邮箱唯一，重复返回 409
	_, _ = registerUser(t, r, m, "User@Example.com", "password123")
	newInvite := issueInviteCode(t, r)
	w := do(r, http.MethodPost, "/api/auth/register",
		fmt.Sprintf(`{"name":"Test User","email":"  user@example.com ","password":"anotherpass","code":"123456","invite_code":%q}`, newInvite), "", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("duplicate register = %d, want 409; body=%s", w.Code, w.Body.String())
	}

	// 密码仅保存 bcrypt 哈希
	u, err := store.GetUserByEmail(a.DB, "USER@example.com")
	if err != nil || u == nil {
		t.Fatalf("user lookup: %v", err)
	}
	if u.PasswordHash == "password123" || !strings.HasPrefix(u.PasswordHash, "$2") {
		t.Fatalf("password hash not bcrypt: %q", u.PasswordHash)
	}
	if u.Name != "Test User" {
		t.Fatalf("user name = %q, want Test User", u.Name)
	}
}

func TestAuthLoginLogoutMeAndSessionRotation(t *testing.T) {
	a := newApp(t)
	r, m := newAuthRouter(a)

	// 未登录访问 /auth/me 与业务 API -> 401
	if w := do(r, http.MethodGet, "/api/auth/me", "", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous me = %d, want 401", w.Code)
	}
	if w := do(r, http.MethodGet, basePath+"/channels", "", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous channels = %d, want 401", w.Code)
	}

	ck, _ := registerUser(t, r, m, "alice@example.com", "password123")
	if w := doCookie(r, http.MethodGet, "/api/auth/me", "", ck); w.Code != http.StatusOK {
		t.Fatalf("me with session = %d, body=%s", w.Code, w.Body.String())
	} else if !strings.Contains(w.Body.String(), `"email":"alice@example.com"`) {
		t.Fatalf("me body = %s", w.Body.String())
	}

	// 错误密码与不存在邮箱均返回相同 401 信息
	wWrong := do(r, http.MethodPost, "/api/auth/login", `{"email":"alice@example.com","password":"wrong-password"}`, "", "")
	wMissing := do(r, http.MethodPost, "/api/auth/login", `{"email":"nobody@example.com","password":"wrong-password"}`, "", "")
	if wWrong.Code != http.StatusUnauthorized || wMissing.Code != http.StatusUnauthorized {
		t.Fatalf("login failures = %d/%d, want 401", wWrong.Code, wMissing.Code)
	}
	if wWrong.Body.String() != wMissing.Body.String() {
		t.Fatalf("login errors leak account existence: %q vs %q", wWrong.Body.String(), wMissing.Body.String())
	}

	// 成功登录轮换会话：旧 Cookie 失效，新 Cookie 可用
	wLogin := do(r, http.MethodPost, "/api/auth/login", `{"email":"ALICE@example.com","password":"password123"}`, "", "")
	if wLogin.Code != http.StatusOK {
		t.Fatalf("login = %d, body=%s", wLogin.Code, wLogin.Body.String())
	}
	ck2 := sessionCookie(t, wLogin)
	if ck2 == nil {
		t.Fatal("login must set session cookie")
	}
	if w := doCookie(r, http.MethodGet, "/api/auth/me", "", ck); w.Code != http.StatusUnauthorized {
		t.Fatalf("rotated old session = %d, want 401", w.Code)
	}
	if w := doCookie(r, http.MethodGet, "/api/auth/me", "", ck2); w.Code != http.StatusOK {
		t.Fatalf("new session me = %d, want 200", w.Code)
	}

	// 登出 204、清 Cookie 并撤销服务端会话
	wOut := doCookie(r, http.MethodPost, "/api/auth/logout", "", ck2)
	if wOut.Code != http.StatusNoContent {
		t.Fatalf("logout = %d, want 204", wOut.Code)
	}
	cleared := false
	for _, c := range wOut.Result().Cookies() {
		if c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatalf("logout must clear cookie: %+v", wOut.Result().Cookies())
	}
	if w := doCookie(r, http.MethodGet, "/api/auth/me", "", ck2); w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session me = %d, want 401", w.Code)
	}
}

func TestUserSessionCookieAttributes(t *testing.T) {
	a := newApp(t)
	r, m := newAuthRouter(a)

	invite := issueInviteCode(t, r)
	// 默认（明文 HTTP）：HttpOnly + SameSite=Lax + Path=/ + MaxAge=会话 TTL，且不带 Secure。
	if ws := do(r, http.MethodPost, "/api/auth/send-code",
		fmt.Sprintf(`{"email":"cookie@example.com","invite_code":%q}`, invite), "", ""); ws.Code != http.StatusOK {
		t.Fatalf("send-code = %d, body=%s", ws.Code, ws.Body.String())
	}
	w := do(r, http.MethodPost, "/api/auth/register",
		fmt.Sprintf(`{"name":"Test User","email":"cookie@example.com","password":"password123","code":%q,"invite_code":%q}`, m.code("cookie@example.com"), invite), "", "")
	if w.Code != http.StatusCreated {
		t.Fatalf("register = %d, body=%s", w.Code, w.Body.String())
	}
	ck := sessionCookie(t, w)
	if ck == nil {
		t.Fatal("missing user session cookie")
	}
	if !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/" {
		t.Fatalf("cookie attrs wrong: HttpOnly=%v SameSite=%v Path=%q", ck.HttpOnly, ck.SameSite, ck.Path)
	}
	if ck.MaxAge != int(sessionTTL) {
		t.Fatalf("cookie MaxAge = %d, want session TTL %d", ck.MaxAge, sessionTTL)
	}
	if ck.Secure {
		t.Fatal("plain HTTP cookie should not be Secure")
	}

	// 反代 HTTPS：Secure 置位。
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login",
		strings.NewReader(`{"email":"cookie@example.com","password":"password123"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-Proto", "https")
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req)
	if w2.Code != http.StatusOK {
		t.Fatalf("login via https proxy = %d, body=%s", w2.Code, w2.Body.String())
	}
	ck2 := sessionCookie(t, w2)
	if ck2 == nil || !ck2.Secure {
		t.Fatalf("cookie behind https proxy should be Secure: %+v", ck2)
	}
}

func TestCrossUserResourceIsolation(t *testing.T) {
	a := newApp(t)
	r, m := newAuthRouter(a)

	ckA, idA := registerUser(t, r, m, "owner@example.com", "password123")
	ckB, _ := registerUser(t, r, m, "other@example.com", "password123")

	// 用户 A 创建渠道、Key、模型路由、网关令牌、日志
	w := doCookie(r, http.MethodPost, basePath+"/channels",
		`{"name":"c1","base_url":"http://x","keys":["sk-owner-key"]}`, ckA)
	if w.Code != http.StatusOK {
		t.Fatalf("user A create channel = %d, body=%s", w.Code, w.Body.String())
	}
	var chOut struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}
	decodeBody(t, w, &chOut)
	chID := chOut.Data.ID

	var keys struct {
		Data []keyView `json:"data"`
	}
	decodeBody(t, doCookie(r, http.MethodGet, fmt.Sprintf("%s/channels/%d/keys", basePath, chID), "", ckA), &keys)
	if len(keys.Data) != 1 {
		t.Fatalf("user A keys = %d, want 1", len(keys.Data))
	}
	keyID := keys.Data[0].ID

	routeBody := fmt.Sprintf(`{"display_name":"m1","channel_id":%d,"upstream_model":"up"}`, chID)
	w = doCookie(r, http.MethodPost, basePath+"/model-routes", routeBody, ckA)
	if w.Code != http.StatusOK {
		t.Fatalf("user A create route = %d, body=%s", w.Code, w.Body.String())
	}
	var routeOut struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}
	decodeBody(t, w, &routeOut)
	routeID := routeOut.Data.ID

	w = doCookie(r, http.MethodPost, basePath+"/tokens", `{"name":"t1"}`, ckA)
	if w.Code != http.StatusOK {
		t.Fatalf("user A create token = %d, body=%s", w.Code, w.Body.String())
	}
	var tokOut struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}
	decodeBody(t, w, &tokOut)
	tokID := tokOut.Data.ID

	if err := store.InsertLogs(a.DB, []*models.RequestLog{{
		UserID: idA, DisplayModel: "m1", ChannelID: chID, KeyID: keyID,
		Status: "success", TotalTokens: 5, CreatedAt: models.Now(),
	}}); err != nil {
		t.Fatalf("insert log: %v", err)
	}

	// 渠道与路由全局共享：用户 B 能看到 A 创建的渠道、路由。
	if w := doCookie(r, http.MethodGet, basePath+"/channels", "", ckB); w.Code != http.StatusOK ||
		!strings.Contains(w.Body.String(), `"name":"c1"`) {
		t.Fatalf("user B should see shared channel: %d %s", w.Code, w.Body.String())
	}
	if w := doCookie(r, http.MethodGet, fmt.Sprintf("%s/channels/%d", basePath, chID), "", ckB); w.Code != http.StatusOK {
		t.Fatalf("user B channel detail = %d %s", w.Code, w.Body.String())
	}
	if w := doCookie(r, http.MethodGet, basePath+"/model-routes", "", ckB); w.Code != http.StatusOK ||
		!strings.Contains(w.Body.String(), `"display_name":"m1"`) {
		t.Fatalf("user B should see shared route: %d %s", w.Code, w.Body.String())
	}

	// 令牌和日志仍按用户隔离。
	for _, path := range []string{basePath + "/tokens", basePath + "/logs"} {
		w := doCookie(r, http.MethodGet, path, "", ckB)
		if w.Code != http.StatusOK {
			t.Fatalf("user B GET %s = %d", path, w.Code)
		}
		if strings.Contains(w.Body.String(), `"name":"t1"`) ||
			strings.Contains(w.Body.String(), `"display_model":"m1"`) {
			t.Fatalf("user B saw user A private data on %s: %s", path, w.Body.String())
		}
	}

	// Key 池全量可见，但非本人 Key 只暴露元数据。
	var bKeys struct {
		Data []keyView `json:"data"`
	}
	decodeBody(t, doCookie(r, http.MethodGet, fmt.Sprintf("%s/channels/%d/keys", basePath, chID), "", ckB), &bKeys)
	if len(bKeys.Data) != 1 || bKeys.Data[0].UserEmail != "owner@example.com" || bKeys.Data[0].KeyTail != "" || bKeys.Data[0].SKMasked != "••••••••" {
		t.Fatalf("user B key pool should expose metadata only: %+v", bKeys.Data)
	}
	if strings.Contains(fmt.Sprint(bKeys.Data), "sk-owner-key") {
		t.Fatalf("user B key pool leaked secret material: %+v", bKeys.Data)
	}

	// 非本人 Key 不可查看明文、测试、修改、删除；他人令牌同样不可访问。
	denied := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, fmt.Sprintf("%s/channels/keys/%d/secret", basePath, keyID), ""},
		{http.MethodPost, fmt.Sprintf("%s/channels/keys/%d/test", basePath, keyID), `{}`},
		{http.MethodPut, fmt.Sprintf("%s/channels/keys/%d", basePath, keyID), `{"name":"hack","sk":"sk-hacked"}`},
		{http.MethodDelete, fmt.Sprintf("%s/channels/keys/%d", basePath, keyID), ""},
		{http.MethodGet, fmt.Sprintf("%s/tokens/%d/secret", basePath, tokID), ""},
		{http.MethodPut, fmt.Sprintf("%s/tokens/%d", basePath, tokID), `{"enabled":0}`},
		{http.MethodPost, fmt.Sprintf("%s/tokens/%d/rotate", basePath, tokID), `{}`},
		{http.MethodDelete, fmt.Sprintf("%s/tokens/%d", basePath, tokID), ""},
	}
	for _, c := range denied {
		w := doCookie(r, c.method, c.path, c.body, ckB)
		if w.Code != http.StatusNotFound {
			t.Fatalf("user B %s %s = %d, want 404; body=%s", c.method, c.path, w.Code, w.Body.String())
		}
	}

	// 普通用户可管理共享渠道、添加自己的 Key、管理共享路由。
	if w := doCookie(r, http.MethodPut, fmt.Sprintf("%s/channels/%d", basePath, chID), `{"note":"shared"}`, ckB); w.Code != http.StatusOK {
		t.Fatalf("user B update shared channel = %d, body=%s", w.Code, w.Body.String())
	}
	if w := doCookie(r, http.MethodPost, fmt.Sprintf("%s/channels/%d/keys", basePath, chID), `{"keys":["sk-other-key"]}`, ckB); w.Code != http.StatusOK {
		t.Fatalf("user B add own key = %d, body=%s", w.Code, w.Body.String())
	}
	decodeBody(t, doCookie(r, http.MethodGet, fmt.Sprintf("%s/channels/%d/keys", basePath, chID), "", ckB), &bKeys)
	if len(bKeys.Data) != 2 {
		t.Fatalf("user B keys after add = %d, want 2", len(bKeys.Data))
	}
	var ownKeyID int64
	for _, k := range bKeys.Data {
		if k.UserEmail == "other@example.com" {
			ownKeyID = k.ID
			if k.KeyTail == "" {
				t.Fatalf("user B own key should expose metadata: %+v", k)
			}
		}
	}
	if ownKeyID == 0 {
		t.Fatalf("user B own key missing: %+v", bKeys.Data)
	}
	if w := doCookie(r, http.MethodGet, fmt.Sprintf("%s/channels/keys/%d/secret", basePath, ownKeyID), "", ckB); w.Code != http.StatusOK {
		t.Fatalf("user B reveal own key = %d, body=%s", w.Code, w.Body.String())
	}
	if w := doCookie(r, http.MethodPut, fmt.Sprintf("%s/model-routes/%d", basePath, routeID), `{"weight":2}`, ckB); w.Code != http.StatusOK {
		t.Fatalf("user B update shared route = %d, body=%s", w.Code, w.Body.String())
	}
	w = doCookie(r, http.MethodPost, basePath+"/model-routes",
		fmt.Sprintf(`{"display_name":"m2","channel_id":%d,"upstream_model":"up2"}`, chID), ckB)
	if w.Code != http.StatusOK {
		t.Fatalf("user B create shared route = %d, body=%s", w.Code, w.Body.String())
	}
	decodeBody(t, w, &routeOut)
	if w := doCookie(r, http.MethodDelete, fmt.Sprintf("%s/model-routes/%d", basePath, routeOut.Data.ID), "", ckB); w.Code != http.StatusOK {
		t.Fatalf("user B delete own shared route = %d, body=%s", w.Code, w.Body.String())
	}

	// 普通用户不能修改全局系统设置
	if w := doCookie(r, http.MethodGet, basePath+"/settings", "", ckB); w.Code != http.StatusForbidden {
		t.Fatalf("user B get settings = %d, want 403", w.Code)
	}
	if w := doCookie(r, http.MethodPut, basePath+"/settings", `{"data":[{"key":"default_timeout_ms","val":"1"}]}`, ckB); w.Code != http.StatusForbidden {
		t.Fatalf("user B update settings = %d, want 403", w.Code)
	}

	// 用户 A 仍能正常看到自己的全部资源
	if w := doCookie(r, http.MethodGet, basePath+"/channels", "", ckA); !strings.Contains(w.Body.String(), `"name":"c1"`) {
		t.Fatalf("user A lost shared channel: %s", w.Body.String())
	}
	if w := doCookie(r, http.MethodGet, basePath+"/tokens", "", ckA); !strings.Contains(w.Body.String(), `"name":"t1"`) {
		t.Fatalf("user A lost own token: %s", w.Body.String())
	}
	if w := doCookie(r, http.MethodGet, basePath+"/logs", "", ckA); !strings.Contains(w.Body.String(), `"display_model":"m1"`) {
		t.Fatalf("user A lost own log: %s", w.Body.String())
	}
	// 用户 B 的越权编辑/删除尝试不得改变用户 A 的 Key 明文。
	if w := doCookie(r, http.MethodGet, fmt.Sprintf("%s/channels/keys/%d/secret", basePath, keyID), "", ckA); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "sk-owner-key") {
		t.Fatalf("user A key was modified or deleted by user B: %d %s", w.Code, w.Body.String())
	}
}

// 遗留渠道（user_id=0）也属于共享渠道：新用户可查看、修改并添加自己的 Key。
func TestLegacyUnownedChannelAccessibleToNewUsers(t *testing.T) {
	a := newApp(t)
	r, m := newAuthRouter(a)
	ck, _ := registerUser(t, r, m, "newbie@example.com", "password123")

	// 管理员令牌创建的遗留渠道（AdminUserID=0 -> user_id=0）
	w := do(r, http.MethodPost, basePath+"/channels", `{"name":"legacy","base_url":"http://x","keys":["sk-legacy"]}`, testAdminToken, "")
	if w.Code != http.StatusOK {
		t.Fatalf("admin create legacy channel = %d, body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}
	decodeBody(t, w, &out)
	if w := doCookie(r, http.MethodGet, fmt.Sprintf("%s/channels/%d", basePath, out.Data.ID), "", ck); w.Code != http.StatusOK {
		t.Fatalf("new user read legacy channel = %d, want 200", w.Code)
	}
	if w := doCookie(r, http.MethodGet, basePath+"/channels", "", ck); !strings.Contains(w.Body.String(), `"name":"legacy"`) {
		t.Fatalf("new user list should include legacy channel: %s", w.Body.String())
	}
	if w := doCookie(r, http.MethodPut, fmt.Sprintf("%s/channels/%d", basePath, out.Data.ID), `{"note":"shared"}`, ck); w.Code != http.StatusOK {
		t.Fatalf("new user modify legacy channel = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	if w := doCookie(r, http.MethodPost, fmt.Sprintf("%s/channels/%d/keys", basePath, out.Data.ID), `{"keys":["sk-new"]}`, ck); w.Code != http.StatusOK {
		t.Fatalf("new user add key to legacy channel = %d, want 200; body=%s", w.Code, w.Body.String())
	}
}

func TestNormalUserCanSyncRoutes(t *testing.T) {
	a := newApp(t)
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	m := &captureMailer{}
	a.Mailer = m
	called := false
	RegisterAuth(engine.Group("/api/auth"), a)
	Register(engine.Group(basePath), a, func() map[string]any {
		called = true
		return map[string]any{"total": 0}
	})
	ck, _ := registerUser(t, engine, m, "syncuser@example.com", "password123")
	w := doCookie(engine, http.MethodPost, basePath+"/model-sync", "", ck)
	if w.Code != http.StatusOK || !called {
		t.Fatalf("normal user model-sync = %d (called=%v), want 200; body=%s", w.Code, called, w.Body.String())
	}
}

func TestNormalUserCanClearCooldowns(t *testing.T) {
	a := newApp(t)
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	m := &captureMailer{}
	a.Mailer = m
	pen := router.NewPenalizer()
	RegisterAuth(engine.Group("/api/auth"), a)
	Register(engine.Group(basePath), a, nil, pen)
	ck, _ := registerUser(t, engine, m, "clear@example.com", "password123")

	chID, err := store.CreateChannel(a.DB, &models.Channel{
		Name: "cool", BaseURL: "http://x", Adapter: "openai", Weight: 1, TimeoutMS: 1000,
		Enabled: 1, HealthState: "healthy",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetChannelCooldown(a.DB, chID, models.Now()+3600); err != nil {
		t.Fatal(err)
	}
	enc, _ := a.Secret.Encrypt("sk-cool")
	if err := store.AddChannelKeys(a.DB, chID, []store.KeyInput{{Encrypted: enc}}); err != nil {
		t.Fatal(err)
	}
	keys, _ := store.ListChannelKeys(a.DB, chID)
	keyID := keys[0].ID
	if err := store.SetChannelKeyQuotaExhausted(a.DB, keyID, true); err != nil {
		t.Fatal(err)
	}
	pen.PenalizeKey(keyID, time.Minute)

	w := doCookie(engine, http.MethodPost, basePath+"/penalties/reset", "{}", ck)
	if w.Code != http.StatusOK {
		t.Fatalf("normal user clear cooldowns = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	ch, _ := store.GetChannel(a.DB, chID)
	if ch == nil || ch.HealthState != "healthy" || ch.CooldownUntil != 0 {
		t.Fatalf("channel should be healthy after reset: %+v", ch)
	}
	k, _ := store.GetChannelKey(a.DB, keyID)
	if k == nil || k.QuotaExhausted != 0 {
		t.Fatalf("key quota flag should be cleared: %+v", k)
	}
	if pen.KeyPenalized(keyID) {
		t.Fatal("in-memory key penalty should be cleared")
	}
}

// 未登录调用清空冷却必须 401；待审批账号仍被 authMiddleware 拦截。
func TestClearCooldownsRequiresLogin(t *testing.T) {
	a := newApp(t)
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	pen := router.NewPenalizer()
	Register(engine.Group(basePath), a, nil, pen)

	if w := doCookie(engine, http.MethodPost, basePath+"/penalties/reset", "{}", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous clear cooldowns = %d, want 401; body=%s", w.Code, w.Body.String())
	}
}

// 管理员可以代为查看/修改/删除任意用户的 Key，避免成员离开后 Key 无人可管。
func TestAdminCanManageAnyUserKey(t *testing.T) {
	a := newApp(t)
	r, m := newAuthRouter(a)
	ck, _ := registerUser(t, r, m, "keyowner@example.com", "password123")

	w := doCookie(r, http.MethodPost, basePath+"/channels", `{"name":"shared","base_url":"http://x","keys":["sk-owner-secret"]}`, ck)
	if w.Code != http.StatusOK {
		t.Fatalf("user create channel = %d body=%s", w.Code, w.Body.String())
	}
	var chOut struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}
	decodeBody(t, w, &chOut)

	var keys struct {
		Data []keyView `json:"data"`
	}
	decodeBody(t, doCookie(r, http.MethodGet, fmt.Sprintf("%s/channels/%d/keys", basePath, chOut.Data.ID), "", ck), &keys)
	if len(keys.Data) != 1 {
		t.Fatalf("keys = %d, want 1", len(keys.Data))
	}
	keyID := keys.Data[0].ID

	// 管理员列表可看到明文掩码；普通用户之间仍受限（见 TestCrossUserIsolation）。
	var adminKeys struct {
		Data []keyView `json:"data"`
	}
	decodeBody(t, do(r, http.MethodGet, fmt.Sprintf("%s/channels/%d/keys", basePath, chOut.Data.ID), "", testAdminToken, ""), &adminKeys)
	if len(adminKeys.Data) != 1 || adminKeys.Data[0].KeyTail == "" {
		t.Fatalf("admin key list should expose metadata: %+v", adminKeys.Data)
	}
	// 查看明文
	if w := do(r, http.MethodGet, fmt.Sprintf("%s/channels/keys/%d/secret", basePath, keyID), "", testAdminToken, ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "sk-owner-secret") {
		t.Fatalf("admin reveal key = %d body=%s", w.Code, w.Body.String())
	}
	// 修改禁用
	if w := do(r, http.MethodPut, fmt.Sprintf("%s/channels/keys/%d", basePath, keyID), `{"enabled":0,"remark":"admin disabled"}`, testAdminToken, ""); w.Code != http.StatusOK {
		t.Fatalf("admin update key = %d body=%s", w.Code, w.Body.String())
	}
	k, _ := store.GetChannelKey(a.DB, keyID)
	if k == nil || k.Enabled != 0 || k.Remark != "admin disabled" {
		t.Fatalf("admin update not applied: %+v", k)
	}
	// 删除
	if w := do(r, http.MethodDelete, fmt.Sprintf("%s/channels/keys/%d", basePath, keyID), "", testAdminToken, ""); w.Code != http.StatusOK {
		t.Fatalf("admin delete key = %d body=%s", w.Code, w.Body.String())
	}
	if k, _ := store.GetChannelKey(a.DB, keyID); k != nil {
		t.Fatalf("key should be deleted: %+v", k)
	}
}
