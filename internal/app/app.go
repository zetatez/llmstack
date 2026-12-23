// Package app 持有跨模块共享的运行时上下文（配置 + 数据库）。
package app

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"

	"llmgate/internal/config"
	"llmgate/internal/mailer"
	"llmgate/internal/secret"
	"llmgate/internal/store"
)

// App 是各 handler 共享的依赖容器。
type App struct {
	Cfg    *config.Config
	DB     *sql.DB
	Secret *secret.Manager
	// SessionSecret 是用户会话令牌的 HMAC 密钥（启动时确保存在）。
	SessionSecret string
	// AdminUserID 是 bootstrap/遗留数据归属的管理员用户 id（0 表示未配置管理员）。
	AdminUserID int64
	// Mailer 发送注册邮箱验证码（SMTP 未配置时为 disabledMailer）。
	Mailer mailer.Mailer

	// tokenCache 缓存网关令牌鉴权结果，避免每个转发请求都查库。
	tokenCache gatewayTokenCache
	// routeCache 缓存模型候选与渠道 Key，避免每个转发请求都查库。
	routeCache ttlCache
}

// New 创建 App。管理令牌策略：
//   - 配置文件 admin_token 始终优先，每次启动都会覆盖库内 admin_token_hash；
//   - 未配置 admin_token 时，首次启动自动生成并打印一次。
//
// 同时初始化 API Key 加密器（种子来自配置文件 encrypt_seed 或自动生成）。
func New(cfg *config.Config, db *sql.DB) (*App, error) {
	a := &App{Cfg: cfg, DB: db, Mailer: mailer.New(cfg.SMTP)}

	sessionSecret := cfg.SessionSecret
	if sessionSecret == "" {
		v, serr := a.GetSetting("session_secret")
		if serr != nil {
			return nil, fmt.Errorf("read session_secret: %w", serr)
		}
		sessionSecret = v
	}
	if sessionSecret == "" {
		gen, gerr := GenSecret(32)
		if gerr != nil {
			return nil, gerr
		}
		sessionSecret = gen
		if err := a.SetSetting("session_secret", sessionSecret); err != nil {
			return nil, fmt.Errorf("persist session_secret: %w", err)
		}
	}
	a.SessionSecret = sessionSecret

	hash, err := a.GetSetting("admin_token_hash")
	if err != nil {
		return nil, fmt.Errorf("read admin_token_hash: %w", err)
	}
	token := cfg.AdminToken
	if token == "" {
		// 未配置 admin_token：仅当库内无令牌时才生成（保持既有登录）
		if hash == "" {
			token, err = GenSecret(24)
			if err != nil {
				return nil, err
			}
			fmt.Print(adminTokenNotice(token))
		}
	}
	if token != "" {
		newHash := HashToken(token)
		if hash != "" && hash != newHash {
			// 管理令牌被轮换：吊销全部既有管理员会话，避免旧令牌泄露后旧会话仍继续可用
			if err := store.DeleteAllAdminSessions(db); err != nil {
				return nil, fmt.Errorf("revoke admin sessions: %w", err)
			}
		}
		if err := a.SetSetting("admin_token_hash", newHash); err != nil {
			return nil, err
		}
	}

	// 加密种子：优先配置文件，其次兼容读取旧库遗留值（不再写入数据库）。
	// 若两者都没有，则自动生成一次并打印（请立即写入 config.yaml 的 encrypt_seed，
	// 否则重启后会生成新种子，既有加密数据将无法解密）。
	legacySeed, err := a.GetSetting("encrypt_seed")
	if err != nil {
		return nil, fmt.Errorf("read encrypt_seed: %w", err)
	}
	master := cfg.EncryptSeed
	if master == "" {
		if legacySeed != "" {
			master = legacySeed
			fmt.Println("[encrypt seed] 沿用数据库遗留的加密种子（新版本不再落库）；建议将 encrypt_seed 写入 config.yaml，并从 settings 清除 encrypt_seed")
		} else {
			gen, gerr := GenSecret(32)
			if gerr != nil {
				return nil, gerr
			}
			master = gen
			fmt.Print(encryptSeedNotice(master))
		}
	}
	mgr, _, err := secret.New(master)
	if err != nil {
		return nil, fmt.Errorf("init secret: %w", err)
	}
	a.Secret = mgr
	a.backfillChannelKeySecretsLog()
	adminID, berr := a.bootstrapAdminAndLegacy()
	if berr != nil {
		return nil, fmt.Errorf("bootstrap admin/legacy data: %w", berr)
	}
	a.AdminUserID = adminID
	return a, nil
}

const firstRunBanner = "=================================================="

// adminTokenNotice 返回首次生成管理员令牌时的提示文案。
// 仅输出长度作为脱敏信息，不输出令牌明文，避免进入启动日志。
func adminTokenNotice(token string) string {
	return fmt.Sprintf("%s\n  首次启动：已生成管理员令牌并写入数据库（已打码，长度 %d 字符）\n  请立即将 admin_token 写入 config.yaml（本日志不再输出明文）\n%s\n",
		firstRunBanner, len(token), firstRunBanner)
}

// encryptSeedNotice 返回首次生成加密种子时的提示文案。
// 仅输出长度作为脱敏信息，不输出种子明文，避免进入启动日志。
func encryptSeedNotice(seed string) string {
	return fmt.Sprintf("%s\n  首次启动：已生成 API Key 加密种子（已打码，长度 %d 字符）\n  不再落库；请立即写入 config.yaml 的 encrypt_seed（本日志不再输出明文）\n%s\n",
		firstRunBanner, len(seed), firstRunBanner)
}

// HashToken 以 sha256 哈希令牌用于存储与比对。
func HmacToken(secret, token string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(token))
	return hex.EncodeToString(m.Sum(nil))
}

// HashToken 以 sha256 哈希令牌用于存储与比对。
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// VerifyToken 常量时间比对令牌哈希。
func (a *App) VerifyToken(token string, hash string) bool {
	return subtleCompare(HashToken(token), hash)
}

// HashSession 使用会话密钥计算用户会话令牌哈希（库内只存哈希）。
func (a *App) HashSession(sess string) string {
	return HmacToken(a.SessionSecret, sess)
}

func subtleCompare(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := range a {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

// GetSetting 读取设置，不存在返回空串。
func (a *App) GetSetting(key string) (string, error) {
	var v string
	err := a.DB.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

// FirstEnabledKey 返回渠道第一个启用 Key 的明文（连通性测试/拉取模型/探活共用）。
func (a *App) FirstEnabledKey(channelID int64) (string, error) {
	keys, err := store.ListChannelKeys(a.DB, channelID)
	if err != nil {
		return "", err
	}
	for _, k := range keys {
		if k.Enabled != 1 {
			continue
		}
		plain, err := a.Secret.Decrypt(k.APIKeyEnc)
		if err == nil && plain != "" {
			return plain, nil
		}
	}
	return "", errors.New("channel has no enabled key")
}

// NewGatewayToken 生成一个新的网关消费令牌：返回明文（sk-xxx，仅一次性展示）与加密串。
func (a *App) NewGatewayToken() (plain, encrypted string, err error) {
	token, err := GenSecret(24) // 48 hex chars
	if err != nil {
		return "", "", err
	}
	plain = "sk-" + token
	enc, err := a.Secret.Encrypt(plain)
	if err != nil {
		return "", "", err
	}
	return plain, enc, nil
}

// KeyTail 返回密钥明文末 4 位（用于界面辨认该密钥），解密失败返回空串。
func (a *App) KeyTail(enc string) string {
	plain, err := a.Secret.Decrypt(enc)
	if err != nil || plain == "" {
		return ""
	}
	if len(plain) <= 4 {
		return "****"
	}
	return plain[len(plain)-4:]
}

// TokenTail 返回用户令牌明文末 4 位（界面临辨认），无密文返回空串。
func (a *App) TokenTail(enc string) string {
	if enc == "" {
		return ""
	}
	plain, err := a.Secret.Decrypt(enc)
	if err != nil || plain == "" {
		return ""
	}
	if len(plain) <= 4 {
		return "****"
	}
	return plain[len(plain)-4:]
}

// SetSetting 写入或更新设置。
func (a *App) SetSetting(key, value string) error {
	_, err := a.DB.Exec(`
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// GenSecret 生成 n 字节随机 hex（用于加密种子等）。
func GenSecret(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
