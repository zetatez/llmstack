package apiv1

import (
	"database/sql"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"llmstack/internal/app"
	"llmstack/internal/auth"
	"llmstack/internal/store"
)

// RegisterUserRoutes 挂载管理员用户管理路由（仅管理员令牌/会话/管理员账号可用）。
func RegisterUserRoutes(g *gin.RouterGroup, a *app.App) {
	g.Use(adminOnly(a))
	g.GET("", listUsersHandler(a))
	g.PUT("/:id", updateUserHandler(a))
	g.PUT("/:id/password", resetUserPasswordHandler(a))
	g.DELETE("/:id", deleteUserHandler(a))
}

type adminUserView struct {
	ID           int64  `json:"id"`
	Email        string `json:"email"`
	Name         string `json:"name"`
	Status       int    `json:"status"`
	Role         string `json:"role"`
	CreatedAt    int64  `json:"created_at"`
	LastLoginAt  int64  `json:"last_login_at"`
	ChannelCount int    `json:"channel_count"`
	KeyCount     int    `json:"key_count"`
	RouteCount   int    `json:"route_count"`
	TokenCount   int    `json:"token_count"`
	RequestCount int    `json:"request_count"`
}

const adminUserSelect = `SELECT u.id, u.email, u.name, u.status, u.created_at, u.last_login_at,
	(SELECT COUNT(*) FROM channels WHERE user_id=u.id),
	(SELECT COUNT(*) FROM channel_keys WHERE user_id=u.id),
	(SELECT COUNT(*) FROM model_routes WHERE user_id=u.id),
	(SELECT COUNT(*) FROM gateway_tokens WHERE user_id=u.id),
	(SELECT COUNT(*) FROM request_logs WHERE user_id=u.id)
	FROM users u`

func scanAdminUser(row interface{ Scan(...any) error }, adminID int64) (*adminUserView, error) {
	v := &adminUserView{Role: "user"}
	err := row.Scan(&v.ID, &v.Email, &v.Name, &v.Status, &v.CreatedAt, &v.LastLoginAt,
		&v.ChannelCount, &v.KeyCount, &v.RouteCount, &v.TokenCount, &v.RequestCount)
	if err != nil {
		return nil, err
	}
	if adminID > 0 && v.ID == adminID {
		v.Role = "admin"
	}
	return v, nil
}

func listUsersHandler(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		rows, err := a.DB.Query(adminUserSelect + ` ORDER BY u.id ASC`)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		defer rows.Close()
		out := make([]*adminUserView, 0)
		for rows.Next() {
			v, err := scanAdminUser(rows, a.AdminUserID)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			out = append(out, v)
		}
		if err := rows.Err(); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": out})
	}
}

func loadAdminUser(a *app.App, id int64) (*adminUserView, error) {
	v, err := scanAdminUser(a.DB.QueryRow(adminUserSelect+` WHERE u.id=?`, id), a.AdminUserID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return v, err
}

func invalidateUserTokenCache(a *app.App, userID int64) {
	list, err := store.ListGatewayTokensByUser(a.DB, userID)
	if err != nil {
		return
	}
	for _, t := range list {
		a.InvalidateGatewayTokenCache(t.TokenHash)
	}
}

func updateUserHandler(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "id")
		if !ok {
			return
		}
		var b struct {
			Status *int `json:"status"`
		}
		if !decode(c, &b) {
			return
		}
		if b.Status == nil || (*b.Status != 0 && *b.Status != 1) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "status must be 0 or 1"})
			return
		}
		u, err := store.GetUser(a.DB, id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if u == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
			return
		}
		if a.AdminUserID > 0 && u.ID == a.AdminUserID && *b.Status != 1 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "cannot disable admin account"})
			return
		}
		u.Status = *b.Status
		if err := store.UpdateUser(a.DB, u); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if u.Status != 1 {
			_ = store.DeleteUserSessions(a.DB, u.ID)
			invalidateUserTokenCache(a, u.ID)
		}
		v, err := loadAdminUser(a, id)
		if err != nil || v == nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to reload user"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": v})
	}
}

func resetUserPasswordHandler(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "id")
		if !ok {
			return
		}
		var b struct {
			Password string `json:"password"`
		}
		if !decode(c, &b) {
			return
		}
		if len([]rune(b.Password)) < 8 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "password must be at least 8 characters"})
			return
		}
		u, err := store.GetUser(a.DB, id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if u == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
			return
		}
		hash, err := auth.HashPassword(b.Password)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		if err := store.UpdateUserPassword(a.DB, id, hash); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if err := store.DeleteUserSessions(a.DB, id); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": "password updated"})
	}
}

func deleteUserHandler(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c, "id")
		if !ok {
			return
		}
		u, err := store.GetUser(a.DB, id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if u == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
			return
		}
		if a.AdminUserID > 0 && u.ID == a.AdminUserID {
			c.JSON(http.StatusBadRequest, gin.H{"error": "cannot delete admin account"})
			return
		}
		hashes, err := store.PurgeUser(a.DB, id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		for _, h := range hashes {
			a.InvalidateGatewayTokenCache(h)
		}
		c.JSON(http.StatusOK, gin.H{"data": "deleted"})
	}
}

// registrationEnabled 读取公开注册开关（默认启用）。
func registrationEnabled(a *app.App) bool {
	v, err := a.GetSetting("registration_enabled")
	if err != nil || strings.TrimSpace(v) == "" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "0", "false", "off", "no":
		return false
	}
	return true
}

// registrationEmailAllowed 校验注册邮箱域名白名单（留空表示允许任意域名）。
func registrationEmailAllowed(a *app.App, email string) bool {
	v, err := a.GetSetting("registration_email_domains")
	if err != nil {
		return true
	}
	raw := strings.TrimSpace(v)
	if raw == "" {
		return true
	}
	at := strings.LastIndexByte(email, '@')
	if at < 0 || at == len(email)-1 {
		return false
	}
	domain := strings.ToLower(email[at+1:])
	for _, part := range strings.Split(raw, ",") {
		p := strings.ToLower(strings.TrimSpace(part))
		p = strings.TrimPrefix(p, "@")
		p = strings.TrimPrefix(p, ".")
		if p == "" {
			continue
		}
		if domain == p || strings.HasSuffix(domain, "."+p) {
			return true
		}
	}
	return false
}
