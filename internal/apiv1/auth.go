package apiv1

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"llmgate/internal/app"
	"llmgate/internal/auth"
	"llmgate/internal/models"
	"llmgate/internal/store"
)

// userSessionCookie 用户端 httpOnly 会话 Cookie 名。
const userSessionCookie = "llmgate_user_session"

const ctxUserKey = "llmgate.user"

const (
	registerCodePurpose = "register"
	registerCodeTTL     = 10 * time.Minute
	registerCodeResend  = 60 * time.Second
	registerCodeMaxTry  = 5
)

// dummyPasswordHash 用于不存在的邮箱登录时执行一次等成本 bcrypt 比对，避免枚举邮箱。
const dummyPasswordHash = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"

type userView struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

// userViewFor 构造对外用户视图；bootstrap 管理员账号返回 role=admin。
func userViewFor(a *app.App, u *models.User) userView {
	role := "user"
	if a.AdminUserID > 0 && u.ID == a.AdminUserID {
		role = "admin"
	}
	return userView{ID: u.ID, Email: u.Email, Role: role}
}

// RegisterAuth 挂载邮箱注册/登录 API（/api/auth）。
func RegisterAuth(g *gin.RouterGroup, a *app.App) {
	g.Use(csrfOriginCheck())
	g.POST("/send-code", sendRegisterCodeHandler(a))
	g.POST("/register", registerHandler(a))
	g.POST("/login", userLoginHandler(a))
	g.POST("/logout", authLogoutHandler(a))
	g.GET("/me", authMeHandler(a))
}

func currentUser(c *gin.Context) *models.User {
	v, ok := c.Get(ctxUserKey)
	if !ok {
		return nil
	}
	u, _ := v.(*models.User)
	return u
}

const ctxOwnerID = "llmgate.owner_id"

// currentOwnerID 返回当前请求的数据归属用户 id；管理员令牌/会话使用 AdminUserID（0=遗留范围）。
func currentOwnerID(c *gin.Context) int64 {
	if u := currentUser(c); u != nil {
		return u.ID
	}
	if v, ok := c.Get(ctxOwnerID); ok {
		if id, ok := v.(int64); ok {
			return id
		}
	}
	return 0
}

// isAdmin 判断当前请求是否为管理员（管理员令牌/会话，或配置的管理员账号）。
func isAdmin(c *gin.Context, a *app.App) bool {
	u := currentUser(c)
	if u == nil {
		return true
	}
	return a.AdminUserID > 0 && u.ID == a.AdminUserID
}

// tryUserSession 校验用户会话 Cookie；无有效会话返回 nil。
func tryUserSession(a *app.App, c *gin.Context) *models.User {
	sess, _ := c.Cookie(userSessionCookie)
	if sess == "" {
		return nil
	}
	uid, err := store.UserSessionUserID(a.DB, a.HashSession(sess))
	if err != nil || uid == 0 {
		return nil
	}
	u, err := store.GetUser(a.DB, uid)
	if err != nil || u == nil || u.Status != 1 {
		return nil
	}
	return u
}

// RequireUser 业务 API 鉴权中间件：要求有效的用户会话 Cookie。
func RequireUser(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		sess, _ := c.Cookie(userSessionCookie)
		if sess == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		uid, err := store.UserSessionUserID(a.DB, a.HashSession(sess))
		if err != nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		if uid == 0 {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		u, err := store.GetUser(a.DB, uid)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		if u == nil || u.Status != 1 {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		c.Set(ctxUserKey, u)
		c.Next()
	}
}

func setUserSessionCookie(c *gin.Context, a *app.App, token string, maxAge int) {
	secure := a.Cfg.CookieSecure || isSecureRequest(c)
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(userSessionCookie, token, maxAge, "/", "", secure, true)
}

func newSessionToken(a *app.App, uid int64) (string, error) {
	sess, err := app.GenSecret(32)
	if err != nil {
		return "", err
	}
	expires := models.Now() + sessionTTL
	if err := store.CreateUserSessionAndRotate(a.DB, uid, a.HashSession(sess), expires); err != nil {
		return "", err
	}
	return sess, nil
}

type credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func newVerificationCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func verificationCodeHash(a *app.App, email, purpose, code string) string {
	return a.HashSession(email + "|" + purpose + "|" + code)
}

// sendRegisterCodeHandler 校验邮箱并发送 6 位注册验证码（有效期 10 分钟）。
func sendRegisterCodeHandler(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		var b struct {
			Email      string `json:"email"`
			InviteCode string `json:"invite_code"`
		}
		if !decode(c, &b) {
			return
		}
		if !registrationEnabled(a) {
			c.JSON(http.StatusForbidden, gin.H{"error": "registration is disabled"})
			return
		}
		if _, status, msg := validateRegistrationInvite(a, b.InviteCode); status != 0 {
			c.JSON(status, gin.H{"error": msg})
			return
		}
		email := auth.NormalizeEmail(b.Email)
		if !auth.ValidEmail(email) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid email"})
			return
		}
		if !registrationEmailAllowed(a, email) {
			c.JSON(http.StatusForbidden, gin.H{"error": "email domain is not allowed for registration"})
			return
		}
		if u, err := store.GetUserByEmail(a.DB, email); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		} else if u != nil {
			c.JSON(http.StatusConflict, gin.H{"error": "email already registered"})
			return
		}
		if !opLimit.allow("sendcode|"+remoteKey(c), 10, 15*time.Minute) {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many verification code requests, please retry later"})
			return
		}
		if last, err := store.LatestEmailCodeCreatedAt(a.DB, email); err == nil && last > 0 &&
			models.Now()-last < int64(registerCodeResend/time.Second) {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "please wait before requesting another code"})
			return
		}
		code, err := newVerificationCode()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		if err := store.CreateEmailCode(a.DB, email, registerCodePurpose,
			verificationCodeHash(a, email, registerCodePurpose, code),
			models.Now()+int64(registerCodeTTL/time.Second)); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		if a.Mailer == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "email delivery is not configured"})
			return
		}
		if err := a.Mailer.SendVerificationCode(email, code, registerCodeTTL); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "failed to send verification email"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"message": "verification code sent", "expires_in": int(registerCodeTTL / time.Second)}})
	}
}

func consumeRegisterCode(a *app.App, email, code string) (bool, error) {
	rec, err := store.LatestEmailCode(a.DB, email, registerCodePurpose)
	if err != nil || rec == nil {
		return false, err
	}
	if rec.Used != 0 || rec.Attempts >= registerCodeMaxTry ||
		(rec.ExpiresAt > 0 && rec.ExpiresAt <= models.Now()) {
		return false, nil
	}
	want := verificationCodeHash(a, email, registerCodePurpose, code)
	if subtle.ConstantTimeCompare([]byte(rec.CodeHash), []byte(want)) != 1 {
		_ = store.IncrementEmailCodeAttempts(a.DB, rec.ID)
		return false, nil
	}
	if err := store.MarkEmailCodeUsed(a.DB, rec.ID); err != nil {
		return false, err
	}
	return true, nil
}

func registerHandler(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		var b struct {
			Email      string `json:"email"`
			Password   string `json:"password"`
			Code       string `json:"code"`
			InviteCode string `json:"invite_code"`
		}
		if !decode(c, &b) {
			return
		}
		if !registrationEnabled(a) {
			c.JSON(http.StatusForbidden, gin.H{"error": "registration is disabled"})
			return
		}
		invite, status, msg := validateRegistrationInvite(a, b.InviteCode)
		if status != 0 {
			c.JSON(status, gin.H{"error": msg})
			return
		}
		email := auth.NormalizeEmail(b.Email)
		if !auth.ValidEmail(email) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid email"})
			return
		}
		if !registrationEmailAllowed(a, email) {
			c.JSON(http.StatusForbidden, gin.H{"error": "email domain is not allowed for registration"})
			return
		}
		if len([]rune(b.Password)) < 8 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "password must be at least 8 characters"})
			return
		}
		code := strings.TrimSpace(b.Code)
		if code == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "verification code is required"})
			return
		}
		if existing, err := store.GetUserByEmail(a.DB, email); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		} else if existing != nil {
			c.JSON(http.StatusConflict, gin.H{"error": "email already registered"})
			return
		}
		okCode, err := consumeRegisterCode(a, email, code)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		if !okCode {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid or expired verification code"})
			return
		}
		hash, err := auth.HashPassword(b.Password)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		token, err := app.GenSecret(32)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		u := &models.User{Email: email, PasswordHash: hash, Status: 1, CreatedAt: models.Now()}
		expires := models.Now() + sessionTTL
		var regErr error
		if invite != nil {
			_, regErr = store.RegisterUserWithInvite(a.DB, u, a.HashSession(token), expires, invite.ID)
		} else {
			_, regErr = store.RegisterUser(a.DB, u, a.HashSession(token), expires)
		}
		if regErr != nil {
			if errors.Is(regErr, store.ErrInviteUnavailable) {
				c.JSON(http.StatusForbidden, gin.H{"error": "invalid or expired invite code"})
				return
			}
			if errors.Is(regErr, store.ErrEmailExists) {
				c.JSON(http.StatusConflict, gin.H{"error": "email already registered"})
				return
			}
			if isUniqueErr(regErr) {
				c.JSON(http.StatusConflict, gin.H{"error": "email already registered"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		setUserSessionCookie(c, a, token, int(sessionTTL))
		c.JSON(http.StatusCreated, gin.H{"user": userViewFor(a, u)})
	}
}

func userLoginHandler(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		var b credentials
		if !decode(c, &b) {
			return
		}
		email := auth.NormalizeEmail(b.Email)
		key := "user|" + remoteKey(c)
		if !authLimiter.allow(key) {
			tooManyLogins(c)
			return
		}
		u, err := store.GetUserByEmail(a.DB, email)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		if u == nil {
			// 统一耗时与错误信息，不暴露邮箱是否存在。
			auth.CheckPassword(dummyPasswordHash, b.Password)
			authLimiter.fail(key)
			c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid email or password"})
			return
		}
		if u.Status != 1 || !auth.CheckPassword(u.PasswordHash, b.Password) {
			authLimiter.fail(key)
			c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid email or password"})
			return
		}
		authLimiter.reset(key)
		token, err := app.GenSecret(32)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		if err := store.CreateUserSessionAndRotate(a.DB, u.ID, a.HashSession(token), models.Now()+sessionTTL); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		_ = store.TouchUserLogin(a.DB, u.ID)
		setUserSessionCookie(c, a, token, int(sessionTTL))
		c.JSON(http.StatusOK, gin.H{"user": userViewFor(a, u)})
	}
}

func authLogoutHandler(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		if sess, err := c.Cookie(userSessionCookie); err == nil && sess != "" {
			_ = store.RevokeUserSession(a.DB, a.HashSession(sess))
		}
		setUserSessionCookie(c, a, "", -1)
		c.Status(http.StatusNoContent)
	}
}

func authMeHandler(a *app.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		sess, _ := c.Cookie(userSessionCookie)
		if sess == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		uid, err := store.UserSessionUserID(a.DB, a.HashSession(sess))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		if uid == 0 {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		u, err := store.GetUser(a.DB, uid)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		if u == nil || u.Status != 1 {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"user": userViewFor(a, u)})
	}
}

func isUniqueErr(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "unique")
}
