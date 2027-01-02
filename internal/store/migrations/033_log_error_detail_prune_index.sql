-- Partial index for pruning old non-empty error_detail rows in batches.
CREATE INDEX IF NOT EXISTS idx_request_logs_detail_prune ON request_logs(created_at) WHERE error_detail <> '';
