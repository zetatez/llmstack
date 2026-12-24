package apiv1

import (
	"crypto/subtle"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"llmstack/internal/app"
)

const (
	registrationInviteCodeKey      = "registration_invite_code"
	registrationInviteRotatedAtKey = "registration_invite_rotated_at"
	registrationInvitePeriod       = 3 * 24 * time.Hour
)

// registrationInviteMu 串行化邀请码的读取、自动轮换和手动刷新。
var registrationInviteMu sync.Mutex

// RegisterInviteRoutes 挂载管理员邀请码路由：查看当前邀请码与手动刷新。
func RegisterInviteRoutes(g *gin.RouterGroup, a *app.App) {
	g.Use(adminOnly(a))
	g.GET("", getInviteHandler(a))
	g.POST("/refresh", refreshInviteHandler(a))
}

type registrationInviteView struct {
	Code      string `json:"code"`
	RotatedAt int64  `json:"rotated_at"`
	ExpiresAt int64  `json:"expires_at"`
}

// currentRegistrationInvite 返回当前全局邀请码；首次访问或超过 3 天时自动生成新码。
func currentRegistrationInvite(a *app.App, force bool) (registrationInviteView, error) {
	registrationInviteMu.Lock()
	defer registrationInviteMu.Unlock()

	code, err := a.GetSetting(registrationInviteCodeKey)
	if err != nil {
		return registrationInviteView{}, err
	}
	rotatedRaw, err := a.GetSetting(registrationInviteRotatedAtKey)
	if err != nil {
		return registrationInviteView{}, err
	}
	rotatedAt, _ := strconv.ParseInt(strings.TrimSpace(rotatedRaw), 10, 64)
	now := time.Now().Unix()
	period := int64(registrationInvitePeriod / time.Second)

	if force || strings.TrimSpace(code) == "" || rotatedAt <= 0 || now >= rotatedAt+period {
		code, err = app.GenSecret(8)
		if err != nil {
			return registrationInviteView{}, err
		}
		rotatedAt = now
		if err := a.SetSetting(registrationInviteCodeKey, code); err != nil {
			return registrationInviteView{}, err
		}
		if err := a.SetSetting(registrationInviteRotatedAtKey, strconv.FormatInt(rotatedAt, 10)); err != nil {
			return registrationInviteView{}, err
		}
	}
	return registrationInviteView{
		Code:      code,
		RotatedAt: rotatedAt,
		ExpiresAt: rotatedAt + period,
	}, nil
}

func getInviteHandler(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		info, err := currentRegistrationInvite(a, false)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": info})
	}
}

func refreshInviteHandler(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		info, err := currentRegistrationInvite(a, true)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": info})
	}
}

// registrationInviteRequired 读取邀请码注册开关（默认开启：必须填写有效邀请码才能注册）。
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

// validateRegistrationInvite 校验注册邀请码；失败时返回 HTTP 状态与错误提示。
func validateRegistrationInvite(a *app.App, code string) (int, string) {
	if !registrationInviteRequired(a) {
		return 0, ""
	}
	code = strings.ToLower(strings.TrimSpace(code))
	if code == "" {
		return http.StatusForbidden, "invite code is required"
	}
	info, err := currentRegistrationInvite(a, false)
	if err != nil {
		return http.StatusInternalServerError, "internal error"
	}
	want := strings.ToLower(strings.TrimSpace(info.Code))
	if subtle.ConstantTimeCompare([]byte(code), []byte(want)) != 1 {
		return http.StatusForbidden, "invalid or expired invite code"
	}
	return 0, ""
}
