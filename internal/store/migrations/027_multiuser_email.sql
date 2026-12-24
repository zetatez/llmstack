-- 027: 多用户邮箱验证码注册 + 邮箱密码登录
--
--   * users 重建为邮箱账号（邮箱唯一、密码哈希、启用状态）
--   * user_sessions 保存用户端登录会话（仅存 token 哈希）
--   * email_verification_codes 保存邮箱验证码（哈希、过期、尝试次数）
--   * gateway_tokens 增加 user_id（0 = 管理员全局令牌，>0 = 用户私有令牌）
--   * request_logs 增加 user_id（记录发起请求的令牌归属用户）

CREATE TABLE IF NOT EXISTS users (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    email         TEXT    NOT NULL UNIQUE,
    name          TEXT    NOT NULL DEFAULT '',
    password_hash TEXT    NOT NULL,
    status        INTEGER NOT NULL DEFAULT 1,
    created_at    INTEGER NOT NULL DEFAULT 0,
    updated_at    INTEGER NOT NULL DEFAULT 0,
    last_login_at INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_email ON users(email);
CREATE INDEX IF NOT EXISTS idx_users_status ON users(status);

CREATE TABLE IF NOT EXISTS user_sessions (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash TEXT    NOT NULL UNIQUE,
    created_at INTEGER NOT NULL DEFAULT 0,
    expires_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_user_sessions_user ON user_sessions(user_id);

CREATE TABLE IF NOT EXISTS email_verification_codes (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    email      TEXT    NOT NULL,
    purpose    TEXT    NOT NULL DEFAULT 'register',
    code_hash  TEXT    NOT NULL,
    expires_at INTEGER NOT NULL DEFAULT 0,
    attempts   INTEGER NOT NULL DEFAULT 0,
    used       INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_email_codes_email ON email_verification_codes(email, purpose, created_at);

ALTER TABLE gateway_tokens ADD COLUMN user_id INTEGER NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_gateway_tokens_user ON gateway_tokens(user_id);

ALTER TABLE request_logs ADD COLUMN user_id INTEGER NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_request_logs_user ON request_logs(user_id);

-- 资源归属：0 = 遗留/未归属（迁移后仅管理员可见），>0 = 具体用户。
ALTER TABLE channels ADD COLUMN user_id INTEGER NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_channels_user ON channels(user_id);

ALTER TABLE channel_keys ADD COLUMN user_id INTEGER NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_channel_keys_user ON channel_keys(user_id);

ALTER TABLE model_routes ADD COLUMN user_id INTEGER NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_model_routes_user ON model_routes(user_id);

-- user_sessions 增加撤销标记与最近使用时间。
ALTER TABLE user_sessions ADD COLUMN revoked INTEGER NOT NULL DEFAULT 0;
ALTER TABLE user_sessions ADD COLUMN last_seen_at INTEGER NOT NULL DEFAULT 0;

-- 遗留数据默认 user_id=0，不自动归属任何新注册用户。
-- 管理员 bootstrap 与显式归属回填由 store.MigrateLegacyData 完成（可配置）。
