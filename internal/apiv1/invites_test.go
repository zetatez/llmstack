package apiv1

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type inviteCreateResp struct {
	Data inviteView `json:"data"`
	Code string     `json:"code"`
}

func createInvite(t *testing.T, r http.Handler, body string) (int64, string) {
	t.Helper()
	w := do(r, http.MethodPost, basePath+"/invites", body, testAdminToken, "")
	if w.Code != http.StatusCreated {
		t.Fatalf("create invite = %d body=%s", w.Code, w.Body.String())
	}
	var out inviteCreateResp
	decodeBody(t, w, &out)
	if out.Code == "" || out.Data.ID == 0 {
		t.Fatalf("create invite response incomplete: %s", w.Body.String())
	}
	return out.Data.ID, out.Code
}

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
		fmt.Sprintf(`{"email":%q,"password":%q,"code":%q,"invite_code":%q}`, normalized, password, code, invite), "", "")
}

func TestInviteCodeRequiredForRegistration(t *testing.T) {
	a := newApp(t)
	r, m := newAuthRouter(a)

	// 默认开启邀请制：无邀请码/错误邀请码的请求不会发送验证码。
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
		`{"email":"noinvite@example.com","password":"password123","code":"123456"}`, "", ""); w.Code != http.StatusForbidden {
		t.Fatalf("register without invite = %d, want 403", w.Code)
	}

	// 一次性邀请码只能成功注册一次。
	_, invite := createInvite(t, r, `{"note":"alice"}`)
	if w := registerWithInvite(t, r, m, "alice@example.com", "password123", invite); w.Code != http.StatusCreated {
		t.Fatalf("register with invite = %d body=%s", w.Code, w.Body.String())
	}
	if ws := do(r, http.MethodPost, "/api/auth/send-code",
		fmt.Sprintf(`{"email":"bob@example.com","invite_code":%q}`, invite), "", ""); ws.Code != http.StatusForbidden {
		t.Fatalf("reused invite send-code = %d, want 403; body=%s", ws.Code, ws.Body.String())
	}
	if w := do(r, http.MethodPost, "/api/auth/register",
		fmt.Sprintf(`{"email":"bob@example.com","password":"password123","code":"123456","invite_code":%q}`, invite), "", ""); w.Code != http.StatusForbidden {
		t.Fatalf("reused invite register = %d, want 403", w.Code)
	}

	// 多次邀请码可用多次。
	_, multi := createInvite(t, r, `{"note":"team","max_uses":2}`)
	if w := registerWithInvite(t, r, m, "m1@example.com", "password123", multi); w.Code != http.StatusCreated {
		t.Fatalf("multi invite first use = %d body=%s", w.Code, w.Body.String())
	}
	if w := registerWithInvite(t, r, m, "m2@example.com", "password123", multi); w.Code != http.StatusCreated {
		t.Fatalf("multi invite second use = %d body=%s", w.Code, w.Body.String())
	}
	if ws := do(r, http.MethodPost, "/api/auth/send-code",
		fmt.Sprintf(`{"email":"m3@example.com","invite_code":%q}`, multi), "", ""); ws.Code != http.StatusForbidden {
		t.Fatalf("exhausted invite = %d, want 403", ws.Code)
	}

	// 关闭邀请制后允许无邀请码注册（仍受 registration_enabled / 域名白名单控制）。
	if w := do(r, http.MethodPut, basePath+"/settings",
		`{"data":[{"key":"registration_invite_required","val":"0"}]}`, testAdminToken, ""); w.Code != http.StatusOK {
		t.Fatalf("disable invite requirement = %d body=%s", w.Code, w.Body.String())
	}
	if w := do(r, http.MethodPost, "/api/auth/send-code", `{"email":"open@example.com"}`, "", ""); w.Code != http.StatusOK {
		t.Fatalf("send-code with invite requirement off = %d body=%s", w.Code, w.Body.String())
	}
	if w := do(r, http.MethodPost, "/api/auth/register",
		fmt.Sprintf(`{"email":"open@example.com","password":"password123","code":%q}`, m.code("open@example.com")), "", ""); w.Code != http.StatusCreated {
		t.Fatalf("register with invite requirement off = %d body=%s", w.Code, w.Body.String())
	}
}

func TestInviteExpiryRevokeAndAdminAccess(t *testing.T) {
	a := newApp(t)
	r, m := newAuthRouter(a)
	tok := testAdminToken
	ck, _ := registerUser(t, r, m, "regular@example.com", "password123")

	// 普通用户不能管理邀请码。
	if w := doCookie(r, http.MethodGet, basePath+"/invites", "", ck); w.Code != http.StatusForbidden {
		t.Fatalf("normal user list invites = %d, want 403", w.Code)
	}
	if w := doCookie(r, http.MethodPost, basePath+"/invites", `{}`, ck); w.Code != http.StatusForbidden {
		t.Fatalf("normal user create invite = %d, want 403", w.Code)
	}

	// 列表不暴露明文或哈希。
	id, code := createInvite(t, r, `{"note":"consultant"}`)
	w := do(r, http.MethodGet, basePath+"/invites", "", tok, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"note":"consultant"`) {
		t.Fatalf("list invites = %d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), code) || strings.Contains(w.Body.String(), "code_hash") {
		t.Fatalf("list invites leaked code/hash: %s", w.Body.String())
	}

	// 过期邀请码不可用。
	if _, err := a.DB.Exec(`UPDATE registration_invites SET expires_at=1 WHERE id=?`, id); err != nil {
		t.Fatalf("expire invite: %v", err)
	}
	if ws := do(r, http.MethodPost, "/api/auth/send-code",
		fmt.Sprintf(`{"email":"expired@example.com","invite_code":%q}`, code), "", ""); ws.Code != http.StatusForbidden {
		t.Fatalf("expired invite send-code = %d, want 403; body=%s", ws.Code, ws.Body.String())
	}

	// 撤销后不可用。
	_, code2 := createInvite(t, r, `{"note":"revoke-me"}`)
	w = do(r, http.MethodGet, basePath+"/invites", "", tok, "")
	var list struct {
		Data []inviteView `json:"data"`
	}
	decodeBody(t, w, &list)
	var target int64
	for _, v := range list.Data {
		if v.Note == "revoke-me" {
			target = v.ID
		}
	}
	if target == 0 {
		t.Fatalf("created invite missing from list: %s", w.Body.String())
	}
	if w := do(r, http.MethodDelete, fmt.Sprintf("%s/invites/%d", basePath, target), "", tok, ""); w.Code != http.StatusOK {
		t.Fatalf("revoke invite = %d body=%s", w.Code, w.Body.String())
	}
	if w := do(r, http.MethodDelete, fmt.Sprintf("%s/invites/%d", basePath, target), "", tok, ""); w.Code != http.StatusNotFound {
		t.Fatalf("revoke missing invite = %d, want 404", w.Code)
	}
	if ws := do(r, http.MethodPost, "/api/auth/send-code",
		fmt.Sprintf(`{"email":"revoked@example.com","invite_code":%q}`, code2), "", ""); ws.Code != http.StatusForbidden {
		t.Fatalf("revoked invite send-code = %d, want 403", ws.Code)
	}

	// 参数校验。
	if w := do(r, http.MethodPost, basePath+"/invites", `{"max_uses":0}`, tok, ""); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid max_uses = %d, want 400", w.Code)
	}
	if w := do(r, http.MethodPost, basePath+"/invites", `{"expires_in_hours":-1}`, tok, ""); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid expires_in_hours = %d, want 400", w.Code)
	}
}
