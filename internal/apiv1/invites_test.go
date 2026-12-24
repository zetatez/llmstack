package apiv1

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func registerWithInvite(t *testing.T, r http.Handler, m *captureMailer, email, password, invite string) *httptest.ResponseRecorder {
	t.Helper()
	normalized := strings.ToLower(strings.TrimSpace(email))
	ws := do(r, http.MethodPost, "/api/auth/send-code",
		fmt.Sprintf(`{"email":%q,"invite_code":%q}`, normalized, invite), "", "")
	if ws.Code != http.StatusOK {
		t.Fatalf("send-code with invite = %d body=%s", ws.Code, ws.Body.String())
	}
	code := m.code(normalized)
	return do(r, http.MethodPost, "/api/auth/register",
		fmt.Sprintf(`{"name":"Test User","email":%q,"password":%q,"code":%q,"invite_code":%q}`, normalized, password, code, invite), "", "")
}

func getRegistrationInvite(t *testing.T, r http.Handler) registrationInviteView {
	t.Helper()
	w := do(r, http.MethodGet, basePath+"/invites", "", testAdminToken, "")
	if w.Code != http.StatusOK {
		t.Fatalf("get invite = %d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Data registrationInviteView `json:"data"`
	}
	decodeBody(t, w, &out)
	if out.Data.Code == "" || out.Data.ExpiresAt <= out.Data.RotatedAt {
		t.Fatalf("invite response incomplete: %s", w.Body.String())
	}
	return out.Data
}

func TestInviteCodeRequiredAndRotating(t *testing.T) {
	a := newApp(t)
	r, m := newAuthRouter(a)

	// 默认必须填写邀请码：无邀请码/错误邀请码的请求不会发送验证码。
	if w := do(r, http.MethodPost, "/api/auth/send-code", `{"email":"noinvite@example.com"}`, "", ""); w.Code != http.StatusForbidden {
		t.Fatalf("send-code without invite = %d, want 403; body=%s", w.Code, w.Body.String())
	}
	if w := do(r, http.MethodPost, "/api/auth/send-code",
		`{"email":"badinvite@example.com","invite_code":"not-a-real-code"}`, "", ""); w.Code != http.StatusForbidden {
		t.Fatalf("send-code invalid invite = %d, want 403", w.Code)
	}
	if m.code("noinvite@example.com") != "" || m.code("badinvite@example.com") != "" {
		t.Fatal("verification code must not be sent without a valid invite")
	}
	if w := do(r, http.MethodPost, "/api/auth/register",
		`{"name":"Test User","email":"noinvite@example.com","password":"password123","code":"123456"}`, "", ""); w.Code != http.StatusForbidden {
		t.Fatalf("register without invite = %d, want 403", w.Code)
	}

	// 当前全局邀请码可被多个用户重复使用。
	current := getRegistrationInvite(t, r)
	if current.RotatedAt <= 0 || current.ExpiresAt-current.RotatedAt != int64(registrationInvitePeriod/time.Second) {
		t.Fatalf("invite period wrong: %+v", current)
	}
	if w := registerWithInvite(t, r, m, "alice@example.com", "password123", current.Code); w.Code != http.StatusCreated {
		t.Fatalf("register first user = %d body=%s", w.Code, w.Body.String())
	}
	if w := registerWithInvite(t, r, m, "bob@example.com", "password123", current.Code); w.Code != http.StatusCreated {
		t.Fatalf("register second user = %d body=%s", w.Code, w.Body.String())
	}

	// 手动刷新后旧邀请码立即失效，新邀请码可用。
	w := do(r, http.MethodPost, basePath+"/invites/refresh", `{}`, testAdminToken, "")
	if w.Code != http.StatusOK {
		t.Fatalf("refresh invite = %d body=%s", w.Code, w.Body.String())
	}
	var refreshed struct {
		Data registrationInviteView `json:"data"`
	}
	decodeBody(t, w, &refreshed)
	if refreshed.Data.Code == "" || refreshed.Data.Code == current.Code {
		t.Fatalf("refresh did not rotate code: old=%q new=%q", current.Code, refreshed.Data.Code)
	}
	if ws := do(r, http.MethodPost, "/api/auth/send-code",
		fmt.Sprintf(`{"email":"oldcode@example.com","invite_code":%q}`, current.Code), "", ""); ws.Code != http.StatusForbidden {
		t.Fatalf("old invite after refresh = %d, want 403", ws.Code)
	}
	if ws := do(r, http.MethodPost, "/api/auth/send-code",
		fmt.Sprintf(`{"email":"newcode@example.com","invite_code":%q}`, refreshed.Data.Code), "", ""); ws.Code != http.StatusOK {
		t.Fatalf("new invite after refresh = %d body=%s", ws.Code, ws.Body.String())
	}

	// 超过 3 天后自动轮换：旧码失效，重新获取得到新码。
	expiredAt := time.Now().Unix() - int64(registrationInvitePeriod/time.Second) - 1
	if err := a.SetSetting(registrationInviteRotatedAtKey, fmt.Sprint(expiredAt)); err != nil {
		t.Fatalf("set rotated_at: %v", err)
	}
	autoRotated := getRegistrationInvite(t, r)
	if autoRotated.Code == refreshed.Data.Code {
		t.Fatalf("auto rotation kept old code %q", autoRotated.Code)
	}
	if ws := do(r, http.MethodPost, "/api/auth/send-code",
		fmt.Sprintf(`{"email":"expired@example.com","invite_code":%q}`, refreshed.Data.Code), "", ""); ws.Code != http.StatusForbidden {
		t.Fatalf("expired invite send-code = %d, want 403", ws.Code)
	}
	if ws := do(r, http.MethodPost, "/api/auth/send-code",
		fmt.Sprintf(`{"email":"fresh@example.com","invite_code":%q}`, autoRotated.Code), "", ""); ws.Code != http.StatusOK {
		t.Fatalf("auto rotated invite send-code = %d body=%s", ws.Code, ws.Body.String())
	}

	// 管理员关闭邀请制后允许无邀请码注册（仍受 registration_enabled / 域名白名单控制）。
	if w := do(r, http.MethodPut, basePath+"/settings",
		`{"data":[{"key":"registration_invite_required","val":"0"}]}`, testAdminToken, ""); w.Code != http.StatusOK {
		t.Fatalf("disable invite requirement = %d body=%s", w.Code, w.Body.String())
	}
	if w := do(r, http.MethodPost, "/api/auth/send-code", `{"email":"open@example.com"}`, "", ""); w.Code != http.StatusOK {
		t.Fatalf("send-code with invite requirement off = %d body=%s", w.Code, w.Body.String())
	}
	if w := do(r, http.MethodPost, "/api/auth/register",
		fmt.Sprintf(`{"name":"Test User","email":"open@example.com","password":"password123","code":%q}`, m.code("open@example.com")), "", ""); w.Code != http.StatusCreated {
		t.Fatalf("register with invite requirement off = %d body=%s", w.Code, w.Body.String())
	}
}

func TestInviteAdminAccessAndSettings(t *testing.T) {
	a := newApp(t)
	r, m := newAuthRouter(a)
	ck, _ := registerUser(t, r, m, "regular@example.com", "password123")

	// 普通用户不能查看或刷新邀请码。
	if w := doCookie(r, http.MethodGet, basePath+"/invites", "", ck); w.Code != http.StatusForbidden {
		t.Fatalf("normal user get invite = %d, want 403", w.Code)
	}
	if w := doCookie(r, http.MethodPost, basePath+"/invites/refresh", `{}`, ck); w.Code != http.StatusForbidden {
		t.Fatalf("normal user refresh invite = %d, want 403", w.Code)
	}

	// 管理员可查看当前邀请码；连续获取不会重复轮换。
	first := getRegistrationInvite(t, r)
	second := getRegistrationInvite(t, r)
	if first.Code != second.Code || first.RotatedAt != second.RotatedAt {
		t.Fatalf("invite changed unexpectedly: %+v vs %+v", first, second)
	}

	// 注册关闭时不能提交注册/发码。
	if w := do(r, http.MethodPut, basePath+"/settings",
		`{"data":[{"key":"registration_enabled","val":"0"}]}`, testAdminToken, ""); w.Code != http.StatusOK {
		t.Fatalf("disable registration = %d body=%s", w.Code, w.Body.String())
	}
	if w := do(r, http.MethodPost, "/api/auth/send-code",
		fmt.Sprintf(`{"email":"closed@example.com","invite_code":%q}`, first.Code), "", ""); w.Code != http.StatusForbidden {
		t.Fatalf("send-code when registration disabled = %d, want 403", w.Code)
	}
}
