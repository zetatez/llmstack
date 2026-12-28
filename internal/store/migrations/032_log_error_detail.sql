-- Full error details for request logs (bounded/sanitized in application code; legacy rows default empty).
ALTER TABLE request_logs ADD COLUMN error_detail TEXT NOT NULL DEFAULT '';
ALTER TABLE request_logs ADD COLUMN upstream_status INTEGER NOT NULL DEFAULT 0;
