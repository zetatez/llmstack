package apiv1

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestAdminUserManagementLifecycle(t *testing.T) {
	a := newApp(t)
	r, m := newAuthRouter(a)

	ckA, idA := registerUser(t, r, m, "member@example.com", "password123")
	if w := doCookie(r, http.MethodPost, basePath+"/channels",
		`{"name":"c1","base_url":"http://x","keys":["sk-a"]}`, ckA); w.Code != http.StatusOK {
		t.Fatalf("create channel = %d body=%s", w.Code, w.Body.String())
	}
	if w := doCookie(r, http.MethodPost, basePath+"/tokens", `{"name":"t1"}`, ckA); w.Code != http.StatusOK {
		t.Fatalf("create token = %d body=%s", w.Code, w.Body.String())
	}

	// 普通用户不能访问用户管理
	if w := doCookie(r, http.MethodGet, basePath+"/users", "", ckA); w.Code != http.StatusForbidden {
		t.Fatalf("normal user list users = %d, want 403", w.Code)
	}

	// 管理员查看用户列表与资源统计
	w := do(r, http.MethodGet, basePath+"/users", "", testAdminToken, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"email":"member@example.com"`) ||
		!strings.Contains(w.Body.String(), `"channel_count":1`) || !strings.Contains(w.Body.String(), `"token_count":1`) {
		t.Fatalf("admin list users = %d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "password") {
		t.Fatalf("user list must not expose password hash: %s", w.Body.String())
	}

	// 禁用用户：旧会话立即失效，无法登录
	if w := do(r, http.MethodPut, fmt.Sprintf("%s/users/%d", basePath, idA), `{"status":0}`, testAdminToken, ""); w.Code != http.StatusOK {
		t.Fatalf("disable user = %d body=%s", w.Code, w.Body.String())
	}
	if w := doCookie(r, http.MethodGet, basePath+"/channels", "", ckA); w.Code != http.StatusUnauthorized {
		t.Fatalf("disabled user old session = %d, want 401", w.Code)
	}
	if w := do(r, http.MethodPost, "/api/auth/login", `{"email":"member@example.com","password":"password123"}`, "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("disabled user login = %d, want 401", w.Code)
	}

	// 重新启用后可登录，但旧会话不会恢复
	if w := do(r, http.MethodPut, fmt.Sprintf("%s/users/%d", basePath, idA), `{"status":1}`, testAdminToken, ""); w.Code != http.StatusOK {
		t.Fatalf("enable user = %d body=%s", w.Code, w.Body.String())
	}
	if w := doCookie(r, http.MethodGet, basePath+"/channels", "", ckA); w.Code != http.StatusUnauthorized {
		t.Fatalf("old session after re-enable = %d, want 401", w.Code)
	}
	w = do(r, http.MethodPost, "/api/auth/login", `{"email":"member@example.com","password":"password123"}`, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("login after enable = %d body=%s", w.Code, w.Body.String())
	}
	ckA2 := sessionCookie(t, w)

	// 管理员重置密码：旧密码失效、旧会话失效、新密码可登录
	if w := do(r, http.MethodPut, fmt.Sprintf("%s/users/%d/password", basePath, idA), `{"password":"short"}`, testAdminToken, ""); w.Code != http.StatusBadRequest {
		t.Fatalf("short password reset = %d, want 400", w.Code)
	}
	if w := do(r, http.MethodPut, fmt.Sprintf("%s/users/%d/password", basePath, idA), `{"password":"newpassword123"}`, testAdminToken, ""); w.Code != http.StatusOK {
		t.Fatalf("reset password = %d body=%s", w.Code, w.Body.String())
	}
	if w := doCookie(r, http.MethodGet, basePath+"/channels", "", ckA2); w.Code != http.StatusUnauthorized {
		t.Fatalf("session after password reset = %d, want 401", w.Code)
	}
	if w := do(r, http.MethodPost, "/api/auth/login", `{"email":"member@example.com","password":"password123"}`, "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("old password login = %d, want 401", w.Code)
	}
	if w := do(r, http.MethodPost, "/api/auth/login", `{"email":"member@example.com","password":"newpassword123"}`, "", ""); w.Code != http.StatusOK {
		t.Fatalf("new password login = %d body=%s", w.Code, w.Body.String())
	}

	// 删除用户：账号与其资源全部清理
	if w := do(r, http.MethodDelete, fmt.Sprintf("%s/users/%d", basePath, idA), "", testAdminToken, ""); w.Code != http.StatusOK {
		t.Fatalf("delete user = %d body=%s", w.Code, w.Body.String())
	}
	for _, q := range []string{
		`SELECT COUNT(*) FROM users WHERE id=?`,
		`SELECT COUNT(*) FROM channel_keys WHERE user_id=?`,
		`SELECT COUNT(*) FROM gateway_tokens WHERE user_id=?`,
		`SELECT COUNT(*) FROM user_sessions WHERE user_id=?`,
	} {
		var n int
		if err := a.DB.QueryRow(q, idA).Scan(&n); err != nil || n != 0 {
			t.Fatalf("cleanup query %q = %d err=%v, want 0", q, n, err)
		}
	}
	// 渠道为全局共享资源，删除创建者不应连带删除渠道。
	var sharedChannels int
	if err := a.DB.QueryRow(`SELECT COUNT(*) FROM channels`).Scan(&sharedChannels); err != nil || sharedChannels != 1 {
		t.Fatalf("shared channel after user delete = %d err=%v, want 1", sharedChannels, err)
	}
	if w := do(r, http.MethodPost, "/api/auth/login", `{"email":"member@example.com","password":"newpassword123"}`, "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("deleted user login = %d, want 401", w.Code)
	}
	if w := do(r, http.MethodDelete, fmt.Sprintf("%s/users/%d", basePath, idA), "", testAdminToken, ""); w.Code != http.StatusNotFound {
		t.Fatalf("delete missing user = %d, want 404", w.Code)
	}
}

func TestRegistrationSettingsControl(t *testing.T) {
	a := newApp(t)
	r, m := newAuthRouter(a)
	tok := testAdminToken

	// 关闭公开注册
	if w := do(r, http.MethodPut, basePath+"/settings",
		`{"data":[{"key":"registration_enabled","val":"0"}]}`, tok, ""); w.Code != http.StatusOK {
		t.Fatalf("disable registration setting = %d body=%s", w.Code, w.Body.String())
	}
	if w := do(r, http.MethodPost, "/api/auth/send-code", `{"email":"nobody@example.com"}`, "", ""); w.Code != http.StatusForbidden {
		t.Fatalf("send-code when disabled = %d, want 403", w.Code)
	}
	if w := do(r, http.MethodPost, "/api/auth/register",
		`{"name":"Nobody","email":"nobody@example.com","password":"password123","code":"123456"}`, "", ""); w.Code != http.StatusForbidden {
		t.Fatalf("register when disabled = %d, want 403", w.Code)
	}

	// 开启注册但限制邮箱域名
	if w := do(r, http.MethodPut, basePath+"/settings",
		`{"data":[{"key":"registration_enabled","val":"1"},{"key":"registration_email_domains","val":"example.com, partner.org"}]}`, tok, ""); w.Code != http.StatusOK {
		t.Fatalf("set registration domains = %d body=%s", w.Code, w.Body.String())
	}
	invite := issueInviteCode(t, r)
	if w := do(r, http.MethodPost, "/api/auth/send-code",
		fmt.Sprintf(`{"email":"user@other.net","invite_code":%q}`, invite), "", ""); w.Code != http.StatusForbidden {
		t.Fatalf("send-code disallowed domain = %d, want 403", w.Code)
	}
	if w := do(r, http.MethodPost, "/api/auth/send-code",
		fmt.Sprintf(`{"email":"user@sub.example.com","invite_code":%q}`, invite), "", ""); w.Code != http.StatusOK {
		t.Fatalf("send-code allowed subdomain = %d body=%s", w.Code, w.Body.String())
	}
	if m.code("user@sub.example.com") == "" {
		t.Fatal("verification code should be sent for allowed domain")
	}
}
