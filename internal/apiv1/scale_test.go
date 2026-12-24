package apiv1

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"llmstack/internal/models"
	"llmstack/internal/store"
)

func TestChannelAndKeyPaginationSearch(t *testing.T) {
	a := newApp(t)
	r := newRouter(a, nil)
	tok := testAdminToken

	// 60 个渠道：分页、总数、搜索均走服务端，不一次返回全部。
	for i := 0; i < 60; i++ {
		ch := &models.Channel{
			UserID: 0, Name: fmt.Sprintf("chan-%03d", i), BaseURL: "http://upstream",
			Adapter: "openai", Priority: i, Weight: 1, TimeoutMS: 5000,
			Enabled: 1, HealthState: "healthy", CreatedAt: models.Now(), UpdatedAt: models.Now(),
		}
		if _, err := store.CreateChannel(a.DB, ch); err != nil {
			t.Fatalf("create channel %d: %v", i, err)
		}
	}
	var chPage struct {
		Data     []models.Channel `json:"data"`
		Total    int              `json:"total"`
		Page     int              `json:"page"`
		PageSize int              `json:"page_size"`
	}
	w := do(r, http.MethodGet, basePath+"/channels?page=2&page_size=10", "", tok, "")
	if w.Code != http.StatusOK {
		t.Fatalf("list channels page = %d body=%s", w.Code, w.Body.String())
	}
	decodeBody(t, w, &chPage)
	if len(chPage.Data) != 10 || chPage.Total != 60 || chPage.Page != 2 || chPage.PageSize != 10 {
		t.Fatalf("channel page = %d/%d page=%d size=%d, want 10/60 page2 size10", len(chPage.Data), chPage.Total, chPage.Page, chPage.PageSize)
	}
	if chPage.Data[0].Name != "chan-010" {
		t.Fatalf("second page should start at chan-010, got %q", chPage.Data[0].Name)
	}
	w = do(r, http.MethodGet, basePath+"/channels?q=chan-05", "", tok, "")
	decodeBody(t, w, &chPage)
	if chPage.Total != 10 || len(chPage.Data) != 10 || chPage.Data[0].Name != "chan-050" {
		t.Fatalf("channel search = total %d len %d first %q", chPage.Total, len(chPage.Data), chPage.Data[0].Name)
	}
	// LIKE 特殊字符按字面量搜索，不成为通配符。
	w = do(r, http.MethodGet, basePath+"/channels?q=%25", "", tok, "")
	decodeBody(t, w, &chPage)
	if chPage.Total != 0 {
		t.Fatalf("literal %% search should match none, got %d", chPage.Total)
	}

	// 单渠道 120 个 Key：服务端分页、搜索、状态过滤。
	chID, err := store.CreateChannel(a.DB, &models.Channel{
		UserID: 0, Name: "many-keys", BaseURL: "http://upstream", Adapter: "openai",
		Weight: 1, TimeoutMS: 5000, Enabled: 1, HealthState: "healthy", CreatedAt: models.Now(), UpdatedAt: models.Now(),
	})
	if err != nil {
		t.Fatalf("create many-keys channel: %v", err)
	}
	items := make([]store.KeyInput, 0, 120)
	for i := 0; i < 120; i++ {
		enc, err := a.Secret.Encrypt(fmt.Sprintf("sk-secret-%04d", i))
		if err != nil {
			t.Fatalf("encrypt key %d: %v", i, err)
		}
		items = append(items, store.KeyInput{UserID: 0, Name: fmt.Sprintf("key-%03d", i), Encrypted: enc})
	}
	if err := store.AddChannelKeys(a.DB, chID, items); err != nil {
		t.Fatalf("add 120 keys: %v", err)
	}

	var kPage struct {
		Data     []keyView `json:"data"`
		Total    int       `json:"total"`
		Page     int       `json:"page"`
		PageSize int       `json:"page_size"`
		Stats    struct {
			Total   int `json:"total"`
			Enabled int `json:"enabled"`
		} `json:"stats"`
	}
	keysPath := fmt.Sprintf("%s/channels/%d/keys", basePath, chID)
	w = do(r, http.MethodGet, keysPath+"?page=3&page_size=50", "", tok, "")
	if w.Code != http.StatusOK {
		t.Fatalf("list keys page = %d body=%s", w.Code, w.Body.String())
	}
	decodeBody(t, w, &kPage)
	if len(kPage.Data) != 20 || kPage.Total != 120 || kPage.Stats.Total != 120 || kPage.Stats.Enabled != 120 {
		t.Fatalf("key page len=%d total=%d stats=%+v", len(kPage.Data), kPage.Total, kPage.Stats)
	}
	if kPage.Data[0].Name != "key-100" || kPage.Data[0].KeyTail != "0100" {
		t.Fatalf("third page should start at key-100, got %+v", kPage.Data[0])
	}
	w = do(r, http.MethodGet, keysPath+"?q=key-07", "", tok, "")
	decodeBody(t, w, &kPage)
	if kPage.Total != 10 || len(kPage.Data) != 10 || !strings.HasPrefix(kPage.Data[0].Name, "key-07") {
		t.Fatalf("key search total=%d len=%d first=%q", kPage.Total, len(kPage.Data), kPage.Data[0].Name)
	}

	// 禁用其中一个 Key 后按状态过滤，并验证 stats 仍统计全池。
	oneID := kPage.Data[0].ID
	if w := do(r, http.MethodPut, fmt.Sprintf("%s/channels/keys/%d", basePath, oneID), `{"enabled":0}`, tok, ""); w.Code != http.StatusOK {
		t.Fatalf("disable key = %d body=%s", w.Code, w.Body.String())
	}
	w = do(r, http.MethodGet, keysPath+"?status=disabled", "", tok, "")
	decodeBody(t, w, &kPage)
	if kPage.Total != 1 || len(kPage.Data) != 1 || kPage.Data[0].ID != oneID || kPage.Stats.Enabled != 119 {
		t.Fatalf("disabled filter total=%d len=%d stats=%+v", kPage.Total, len(kPage.Data), kPage.Stats)
	}
}
