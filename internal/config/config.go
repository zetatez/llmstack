// Package config 从 YAML 配置文件加载 llmstack 的全部配置。
// 配置以 YAML 文件为主；仅会话/管理员 bootstrap/数据库路径等少量部署键支持 LLMSTACK_* 环境变量覆盖。
package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// DefaultPath 是未传 -config 时使用的默认配置文件路径。
const DefaultPath = "config.yaml"

// 默认值（与旧环境变量默认值保持一致；http_addr 默认 :9876）。
const (
	DefaultHTTPAddr        = ":9876"
	DefaultDBPath          = "./data/llmstack.db"
	DefaultGatewayPrefix   = "/"
	DefaultLogLevel        = "release"
	DefaultTZ              = "Asia/Shanghai"
	DefaultSessionTTLHours = 720
	DefaultShutdownGrace   = 280
	DefaultSessionSecret   = ""
	// 默认管理员登录标识与初始密码（首次启动创建管理员并归属遗留数据；生产环境请修改）。
	DefaultAdminEmail    = "admin"
	DefaultAdminPassword = "AAaa00__"
)

// SMTPConfig 是邮箱验证码发信配置。Host/From 留空时禁用邮件发送。
type SMTPConfig struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	From     string `yaml:"from"`
	// TLS 为 true 时在非 465 端口强制 STARTTLS（默认 true）；465 端口始终隐式 TLS。
	TLS *bool `yaml:"tls"`
}

// TLSEnabled 返回是否启用 STARTTLS（未显式配置时默认开启）。
func (s SMTPConfig) TLSEnabled() bool {
	if s.TLS == nil {
		return true
	}
	return *s.TLS
}

// Config 是 llmstack 的全局配置，字段与 config.yaml 键一一对应。
type Config struct {
	// HTTPAddr 监听地址，默认 ":9876"
	HTTPAddr string `yaml:"http_addr"`
	// DBPath SQLite 数据库文件路径
	DBPath string `yaml:"db_path"`
	// AdminToken 管理端访问令牌（每次启动生效；留空则首次启动自动生成）
	AdminToken string `yaml:"admin_token"`
	// EncryptSeed API Key 加密种子（32 字节 hex 或任意口令，留空则首次启动自动生成）
	EncryptSeed string `yaml:"encrypt_seed"`
	// GatewayPrefix OpenAPI 网关前缀，默认 "/"
	GatewayPrefix string `yaml:"gateway_prefix"`
	// LogLevel gin 日志级别：debug / release
	LogLevel string `yaml:"log_level"`
	// TZ 应用时区，默认 Asia/Shanghai
	TZ string `yaml:"tz"`
	// Proxy 上游出站代理，如 socks5://127.0.0.1:7891 或 http://host:port；空=直连
	Proxy string `yaml:"proxy"`
	// TrustedProxies 受信反向代理（CIDR/IP 列表）。留空=不信任任何代理。
	TrustedProxies []string `yaml:"trusted_proxies"`
	// SessionTTLHours 会话有效期（小时），默认 720（30 天）。
	SessionTTLHours int `yaml:"session_ttl_hours"`
	// SessionSecret 会话令牌 HMAC 密钥；留空则首次启动自动生成并持久化到 settings。
	SessionSecret string `yaml:"session_secret"`
	// CookieSecure 强制会话 Cookie 带 Secure；未配置时按 HTTPS/反代头自动判断。
	CookieSecure bool `yaml:"cookie_secure"`
	// AdminEmail / AdminPassword 管理员 bootstrap（legacy 数据归属目标）。只创建、不覆盖密码。
	AdminEmail    string `yaml:"admin_email"`
	AdminPassword string `yaml:"admin_password"`
	// ShutdownGrace 优雅停机等待秒数，默认 280。
	ShutdownGrace int `yaml:"shutdown_grace"`
	// SMTP 邮箱验证码发信配置（注册时发送验证码）。
	SMTP SMTPConfig `yaml:"smtp"`
}

// Default 返回带默认值的配置。
func Default() *Config {
	return &Config{
		HTTPAddr:        DefaultHTTPAddr,
		DBPath:          DefaultDBPath,
		GatewayPrefix:   DefaultGatewayPrefix,
		LogLevel:        DefaultLogLevel,
		TZ:              DefaultTZ,
		SessionTTLHours: DefaultSessionTTLHours,
		ShutdownGrace:   DefaultShutdownGrace,
		SessionSecret:   DefaultSessionSecret,
		AdminEmail:      DefaultAdminEmail,
		AdminPassword:   DefaultAdminPassword,
	}
}

// Load 从 path 读取并校验 YAML 配置；path 为空时使用 DefaultPath。
// 未知键会被拒绝（KnownFields），文件缺失的错误信息包含路径。
func Load(path string) (*Config, error) {
	if path == "" {
		path = DefaultPath
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open config %q: %w", path, err)
	}
	defer f.Close()

	cfg := Default()
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if err := dec.Decode(cfg); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parse config %q: %w", path, err)
	}
	if err := cfg.normalize(); err != nil {
		return nil, fmt.Errorf("invalid config %q: %w", path, err)
	}
	cfg.applyEnv()
	if err := cfg.normalize(); err != nil {
		return nil, fmt.Errorf("invalid config %q: %w", path, err)
	}
	return cfg, nil
}

// applyEnv 覆盖少量部署必需的配置项（环境变量优先于 YAML）。
// 保留既有 YAML 配置方式；仅下列键支持环境变量，便于容器注入密钥。
func (c *Config) applyEnv() {
	if v := strings.TrimSpace(os.Getenv("LLMSTACK_DB_PATH")); v != "" {
		c.DBPath = v
	}
	if v := strings.TrimSpace(os.Getenv("LLMSTACK_SESSION_SECRET")); v != "" {
		c.SessionSecret = v
	}
	if v := strings.TrimSpace(os.Getenv("LLMSTACK_SESSION_TTL_HOURS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.SessionTTLHours = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("LLMSTACK_COOKIE_SECURE")); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			c.CookieSecure = b
		}
	}
	if v := strings.TrimSpace(os.Getenv("LLMSTACK_ADMIN_EMAIL")); v != "" {
		c.AdminEmail = v
	}
	if v := strings.TrimSpace(os.Getenv("LLMSTACK_ADMIN_PASSWORD")); v != "" {
		c.AdminPassword = v
	}
}

// normalize 归一化空值/非正值并校验，语义与旧环境变量版本一致。
func (c *Config) normalize() error {
	if c.HTTPAddr == "" {
		c.HTTPAddr = DefaultHTTPAddr
	}
	if c.DBPath == "" {
		c.DBPath = DefaultDBPath
	}
	if c.GatewayPrefix == "" {
		c.GatewayPrefix = DefaultGatewayPrefix
	}
	if c.LogLevel == "" {
		c.LogLevel = DefaultLogLevel
	}
	if c.TZ == "" {
		c.TZ = DefaultTZ
	}
	if c.SessionTTLHours <= 0 {
		c.SessionTTLHours = DefaultSessionTTLHours
	}
	if c.ShutdownGrace <= 0 {
		c.ShutdownGrace = DefaultShutdownGrace
	}
	if len(c.TrustedProxies) > 0 {
		cleaned := make([]string, 0, len(c.TrustedProxies))
		for _, p := range c.TrustedProxies {
			if p = strings.TrimSpace(p); p != "" {
				cleaned = append(cleaned, p)
			}
		}
		c.TrustedProxies = cleaned
	}
	if c.GatewayPrefix != "/" && c.GatewayPrefix[0] != '/' {
		return errors.New("gateway_prefix must start with /")
	}
	if c.SMTP.Host != "" {
		c.SMTP.Host = strings.TrimSpace(c.SMTP.Host)
		c.SMTP.From = strings.TrimSpace(c.SMTP.From)
		c.SMTP.Username = strings.TrimSpace(c.SMTP.Username)
		if c.SMTP.Port <= 0 {
			c.SMTP.Port = 587
		}
	}
	c.AdminEmail = strings.ToLower(strings.TrimSpace(c.AdminEmail))
	// 管理员 bootstrap 必须成对提供；只给邮箱或只给密码时都不创建。
	if c.AdminEmail == "" || c.AdminPassword == "" {
		c.AdminEmail = ""
		c.AdminPassword = ""
	}
	return nil
}
