package apiv1

import (
	"net/http"
	"strings"
	"testing"
)

func TestPublicURLSettingControlsGatewayEndpoints(t *testing.T) {
	a := newApp(t)
	r, _ := newAuthRouter(a)

	if w := do(r, http.MethodPut, basePath+"/settings",
		`{"data":[{"key":"public_url","val":"gw.example.com"}]}`, testAdminToken, ""); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid public_url = %d, want 400; body=%s", w.Code, w.Body.String())
	}

	if w := do(r, http.MethodPut, basePath+"/settings",
		`{"data":[{"key":"public_url","val":" https://gw.example.com/ "}]}`, testAdminToken, ""); w.Code != http.StatusOK {
		t.Fatalf("set public_url = %d body=%s", w.Code, w.Body.String())
	}
	w := do(r, http.MethodGet, basePath+"/gateway-endpoints", "", testAdminToken, "")
	if w.Code != http.StatusOK {
		t.Fatalf("get gateway-endpoints = %d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Data []string `json:"data"`
	}
	decodeBody(t, w, &out)
	if len(out.Data) != 1 || out.Data[0] != "https://gw.example.com/v1" {
		t.Fatalf("gateway endpoints with public_url = %v", out.Data)
	}

	if w := do(r, http.MethodPut, basePath+"/settings",
		`{"data":[{"key":"public_url","val":""}]}`, testAdminToken, ""); w.Code != http.StatusOK {
		t.Fatalf("clear public_url = %d body=%s", w.Code, w.Body.String())
	}
	w = do(r, http.MethodGet, basePath+"/gateway-endpoints", "", testAdminToken, "")
	decodeBody(t, w, &out)
	for _, ep := range out.Data {
		if strings.Contains(ep, "gw.example.com") {
			t.Fatalf("public_url still used after clearing: %v", out.Data)
		}
	}
}
