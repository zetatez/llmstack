-- 029: 邀请码注册
--
--   注册邀请码仅保存哈希；一次性/多次使用、可设置过期时间、可由管理员撤销。

CREATE TABLE IF NOT EXISTS registration_invites (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    code_hash     TEXT    NOT NULL UNIQUE,
    note          TEXT    NOT NULL DEFAULT '',
    max_uses      INTEGER NOT NULL DEFAULT 1,
    used_count    INTEGER NOT NULL DEFAULT 0,
    expires_at    INTEGER NOT NULL DEFAULT 0,
    revoked       INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL DEFAULT 0,
    last_used_at  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_registration_invites_created ON registration_invites(created_at);