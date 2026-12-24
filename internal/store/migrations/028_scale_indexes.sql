-- 028: 大量渠道 / Key / 路由场景下的复合索引（按 user_id 隔离后仍能走覆盖索引与分页）。
CREATE INDEX IF NOT EXISTS idx_channels_user_priority ON channels(user_id, priority, weight, id);
CREATE INDEX IF NOT EXISTS idx_channel_keys_channel_user_id ON channel_keys(channel_id, user_id, id);
CREATE INDEX IF NOT EXISTS idx_channel_keys_channel_enabled ON channel_keys(channel_id, enabled, id);
CREATE INDEX IF NOT EXISTS idx_channel_keys_user_channel ON channel_keys(user_id, channel_id);
CREATE INDEX IF NOT EXISTS idx_model_routes_user_display ON model_routes(user_id, display_name, enabled, priority, id);
CREATE INDEX IF NOT EXISTS idx_model_routes_user_channel ON model_routes(user_id, channel_id);
CREATE INDEX IF NOT EXISTS idx_request_logs_user_created ON request_logs(user_id, created_at);
CREATE INDEX IF NOT EXISTS idx_request_logs_user_id ON request_logs(user_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_request_logs_user_day ON request_logs(user_id, day_key);
