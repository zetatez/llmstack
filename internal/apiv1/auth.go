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

	"llmstack/internal/app"
	"llmstack/internal/auth"
	"llmstack/internal/models"
	"llmstack/internal/store"
)

// userSessionCookie 用户端 httpOnly 会话 Cookie 名。
const userSessionCookie = "llmstack_user_session"

const ctxUserKey = "llmstack.user"

const (
	registerCodePurpose = "register"
	registerCodeTTL     = 10 * time.Minute
	registerCodeResend  = 60 * time.Second
	registerCodeMaxTry  = 5
)

// dummyPasswordHash 用于不存在的邮箱登录时执行一次等成本 bcrypt 比对，避免枚举邮箱。
const dummyPasswordHash = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"

type userView struct {
	ID     int64  `json:"id"`
	Email  string `json:"email"`
	Name   string `json:"name"`
	Role   string `json:"role"`
	Status int    `json:"status"`
}

// userViewFor 构造对外用户视图；bootstrap 管理员账号返回 role=admin。
func userViewFor(a *app.App, u *models.User) userView {
	role := "user"
	if a.AdminUserID > 0 && u.ID == a.AdminUserID {
		role = "admin"
	}
	return userView{ID: u.ID, Email: u.Email, Name: u.Name, Role: role, Status: u.Status}
}

// RegisterAuth 挂载邮箱注册/登录 API（/api/auth）。
func RegisterAuth(g *gin.RouterGroup, a *app.App) {
	ensureAuthRateSweeper()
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

const ctxOwnerID = "llmstack.owner_id"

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

// lookupUserSession 校验用户会话 Cookie 并返回用户（不过滤状态）。
func lookupUserSession(a *app.App, c *gin.Context) (*models.User, error) {
	sess, _ := c.Cookie(userSessionCookie)
	if sess == "" {
		return nil, nil
	}
	uid, err := store.UserSessionUserID(a.DB, a.HashSession(sess))
	if err != nil {
		return nil, err
	}
	if uid == 0 {
		return nil, nil
	}
	return store.GetUser(a.DB, uid)
}

// tryUserSession 校验用户会话 Cookie，仅返回可正常使用的用户；无有效会话返回 nil。
func tryUserSession(a *app.App, c *gin.Context) *models.User {
	u, err := lookupUserSession(a, c)
	if err != nil || u == nil || u.Status != models.UserStatusActive {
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
		if u == nil || u.Status == models.UserStatusDisabled {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		if u.Status != models.UserStatusActive {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "account pending administrator approval"})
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
		if status, msg := validateRegistrationInvite(a, b.InviteCode); status != 0 {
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
		// 认证接口限流（按 IP 与邮箱双维度）；状态桶按规范化邮箱计数，不泄露账号是否存在。
		rl := getAuthRateLimiter()
		ipKey := authLimitKey("send-code", "ip", remoteKey(c))
		emailKey := authLimitKey("send-code", "email", email)
		dayKey := authLimitKey("send-code", "day", email)
		if ok, retry := rl.Add(ipKey, authLimit(a, settingAuthSendCodeIP, defaultAuthSendCodeIP), authRateSendCodeWindow); !ok {
			writeRateLimited(c, retry)
			return
		}
		if ok, retry := rl.Add(emailKey, authLimit(a, settingAuthSendCodeEmail, defaultAuthSendCodeEm), authRateSendCodeWindow); !ok {
			writeRateLimited(c, retry)
			return
		}
		if ok, retry := rl.Add(dayKey, authLimit(a, settingAuthSendCodeEmailDay, defaultAuthSendCodeDay), authRateSendCodeDay); !ok {
			writeRateLimited(c, retry)
			return
		}
		if u, err := store.GetUserByEmail(a.DB, email); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		} else if u != nil {
			c.JSON(http.StatusConflict, gin.H{"error": "email already registered"})
			return
		}
		if last, err := store.LatestEmailCodeCreatedAt(a.DB, email); err == nil && last > 0 &&
			models.Now()-last < int64(registerCodeResend/time.Second) {
			c.Header("Retry-After", fmt.Sprintf("%d", int(registerCodeResend.Seconds())))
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
		// 注册接口按 IP 限流，防止批量刷号/验证码撞库。
		if ok, retry := getAuthRateLimiter().Add(
			authLimitKey("register", "ip", remoteKey(c)),
			authLimit(a, settingAuthRegisterIP, defaultAuthRegisterIP),
			authRateRegisterWindow,
		); !ok {
			writeRateLimited(c, retry)
			return
		}
		var b struct {
			Name       string `json:"name"`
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
		if status, msg := validateRegistrationInvite(a, b.InviteCode); status != 0 {
			c.JSON(status, gin.H{"error": msg})
			return
		}
		name := strings.TrimSpace(b.Name)
		if name == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "name is required"})
			return
		}
		if len([]rune(name)) > 80 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "name must be at most 80 characters"})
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
		u := &models.User{Email: email, Name: name, PasswordHash: hash, Status: models.UserStatusPending, CreatedAt: models.Now()}
		expires := models.Now() + sessionTTL
		_, regErr := store.RegisterUser(a.DB, u, a.HashSession(token), expires)
		if regErr != nil {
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
		// IP 维度限制总尝试次数（覆盖成功/失败，防止脚本遍历口令）。
		if ok, retry := getAuthRateLimiter().Add(
			authLimitKey("login", "ip", remoteKey(c)),
			authLimit(a, settingAuthLoginIPPerMin, defaultAuthLoginIP),
			authRateLoginWindow,
		); !ok {
			writeRateLimited(c, retry)
			return
		}
		var b credentials
		if !decode(c, &b) {
			return
		}
		email := auth.NormalizeEmail(b.Email)
		// 邮箱维度限制失败次数（成功登录后清除）；只按规范化邮箱计数，不暴露是否存在。
		emailFailKey := authLimitKey("login", "email", email)
		emailMax := authLimit(a, settingAuthLoginEmailPerMin, defaultAuthLoginEmail)
		if ok, retry := getAuthRateLimiter().Allow(emailFailKey, emailMax, authRateLoginWindow); !ok {
			writeRateLimited(c, retry)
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
			getAuthRateLimiter().Add(emailFailKey, emailMax, authRateLoginWindow)
			c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid email or password"})
			return
		}
		if u.Status == models.UserStatusDisabled || !auth.CheckPassword(u.PasswordHash, b.Password) {
			getAuthRateLimiter().Add(emailFailKey, emailMax, authRateLoginWindow)
			c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid email or password"})
			return
		}
		getAuthRateLimiter().Reset(emailFailKey)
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
		u, err := lookupUserSession(a, c)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		if u == nil || u.Status == models.UserStatusDisabled {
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
