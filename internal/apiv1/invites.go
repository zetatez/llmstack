package apiv1

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"llmgate/internal/app"
	"llmgate/internal/store"
)

// RegisterInviteRoutes 挂载管理员邀请码管理路由。
func RegisterInviteRoutes(g *gin.RouterGroup, a *app.App) {
	g.Use(adminOnly(a))
	g.GET("", listInvitesHandler(a))
	g.POST("", createInviteHandler(a))
	g.DELETE("/:id", revokeInviteHandler(a))
}

type inviteView struct {
	ID         int64  `json:"id"`
	Note       string `json:"note"`
	MaxUses    int    `json:"max_uses"`
	UsedCount  int    `json:"used_count"`
	ExpiresAt  int64  `json:"expires_at"`
	Revoked    int    `json:"revoked"`
	CreatedAt  int64  `json:"created_at"`
	LastUsedAt int64  `json:"last_used_at"`
}

func toInviteView(v *store.Invite) inviteView {
	return inviteView{
		ID: v.ID, Note: v.Note, MaxUses: v.MaxUses, UsedCount: v.UsedCount,
		ExpiresAt: v.ExpiresAt, Revoked: v.Revoked, CreatedAt: v.CreatedAt, LastUsedAt: v.LastUsedAt,
	}
}

func listInvitesHandler(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		list, err := store.ListInvites(a.DB)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		out := make([]inviteView, 0, len(list))
		for _, v := range list {
			out = append(out, toInviteView(v))
		}
		c.JSON(http.StatusOK, gin.H{"data": out})
	}
}

func createInviteHandler(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		var b struct {
			Note           string `json:"note"`
			MaxUses        *int   `json:"max_uses"`
			ExpiresInHours *int   `json:"expires_in_hours"`
		}
		if !decode(c, &b) {
			return
		}
		maxUses := 1
		if b.MaxUses != nil {
			maxUses = *b.MaxUses
		}
		if maxUses < 1 || maxUses > 1000 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "max_uses must be between 1 and 1000"})
			return
		}
		expiresHours := 7 * 24
		if b.ExpiresInHours != nil {
			expiresHours = *b.ExpiresInHours
		}
		if expiresHours < 0 || expiresHours > 87600 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "expires_in_hours must be between 0 and 87600"})
			return
		}
		var expiresAt int64
		if expiresHours > 0 {
			expiresAt = time.Now().Add(time.Duration(expiresHours) * time.Hour).Unix()
		}
		code, err := app.GenSecret(16)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		note := strings.TrimSpace(b.Note)
		if len([]rune(note)) > 200 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "note is too long"})
			return
		}
		v, err := store.CreateInvite(a.DB, inviteCodeHash(a, code), note, maxUses, expiresAt)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		// 明文邀请码只在创建时返回一次，列表不再展示。
		c.JSON(http.StatusCreated, gin.H{"data": toInviteView(v), "code": code})
	}
}

func revokeInviteHandler(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "id")
		if !ok {
			return
		}
		err := store.RevokeInvite(a.DB, id)
		if err == store.ErrNotFound {
			c.JSON(http.StatusNotFound, gin.H{"error": "invite not found"})
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": "revoked"})
	}
}

// inviteCodeHash 仅保存邀请码的 HMAC 哈希，数据库泄露也无法还原明文。
func inviteCodeHash(a *app.App, code string) string {
	return a.HashSession("invite|" + strings.ToLower(strings.TrimSpace(code)))
}

// registrationInviteRequired 读取邀请码注册开关（默认启用：仅持有效邀请码者可注册）。
func registrationInviteRequired(a *app.App) bool {
	v, err := a.GetSetting("registration_invite_required")
	if err != nil || strings.TrimSpace(v) == "" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "0", "false", "off", "no":
		return false
	}
	return true
}

// validateRegistrationInvite 校验注册邀请码；开启邀请制时返回邀请记录，失败时返回 HTTP 状态与错误提示。
func validateRegistrationInvite(a *app.App, code string) (*store.Invite, int, string) {
	if !registrationInviteRequired(a) {
		return nil, 0, ""
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, http.StatusForbidden, "invite code is required"
	}
	v, err := store.GetInviteByHash(a.DB, inviteCodeHash(a, code))
	if err != nil {
		return nil, http.StatusInternalServerError, "internal error"
	}
	if !store.InviteUsable(v, time.Now().Unix()) {
		return nil, http.StatusForbidden, "invalid or expired invite code"
	}
	return v, 0, ""
}
