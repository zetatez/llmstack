-- 031: Track upstream keys whose quota/balance is exhausted for key pool UI warnings.
ALTER TABLE channel_keys ADD COLUMN quota_exhausted INTEGER NOT NULL DEFAULT 0;
ALTER TABLE channel_keys ADD COLUMN quota_exhausted_at INTEGER NOT NULL DEFAULT 0;
