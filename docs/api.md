# API Reference

All gateway endpoints live under the configured `gateway_prefix` (default `/`) and use `/v1/*`. Gateway tokens are accepted as `Authorization: Bearer sk-...` or `Authorization: Token sk-...` (Deepgram-style clients).

## Authentication API

- `POST /api/auth/send-code` `{"email","invite_code"}` → `200` sends a 6-digit verification code (10 min TTL, 60s resend cooldown). Requires SMTP and a valid invite code when enabled; duplicate email returns `409`.
- `POST /api/auth/register` `{"name","email","password","code","invite_code"}` → `201 {"user":...}` + session cookie (`name` required, max 80 chars). New accounts start as pending until approved by an admin.
- `POST /api/auth/login` `{"email","password"}` → `200 {"user":...}` + session cookie. Pending users can sign in but business APIs return `403`.
- `POST /api/auth/logout` → `204`, revokes the session and clears the cookie.
- `GET /api/auth/me` → `200 {"user":...}`; unauthenticated returns `401`.

Authentication endpoints are rate limited in memory (single-instance) with a fixed window and return `429 {"error":"too many requests"}` plus `Retry-After` (seconds) when exceeded: `login` by client IP (default 20/min) and by email failures (default 10/min, cleared on successful login); `send-code` by IP (default 10/15min), by email (default 3/15min) and by email per day (default 10/day) in addition to the 60s resend cooldown; `register` by IP (default 10/15min). Thresholds are configurable through `/api/admin/settings` (`auth_login_ip_per_min`, `auth_login_email_per_min`, `auth_send_code_ip_per_15min`, `auth_send_code_email_per_15min`, `auth_send_code_email_per_day`, `auth_register_ip_per_15min`; `0` disables a dimension).

All business APIs under `/api/admin/*` require a valid active user session (data scoped to that user) or an admin token/session. Cross-user resource access returns `404`; settings management is admin-only.

Request logs (`GET /api/admin/logs`, `GET /api/admin/logs/count`): admin tokens/sessions and the bootstrap admin account see every user's logs (including unowned legacy rows with `user_id=0`), each row carrying `user_id` and `user_email`; admins may filter with `user_id` or `email`. Normal users are always scoped to their own logs and any `user_id`/`email` filter is ignored. Usage endpoints (`/logs/usage/*`) follow the same admin-global / user-own scope.

Each log row includes `error_code` (short failure code or summary), `upstream_status` (HTTP status when available), and `error_detail` (sanitized full failure context, including the upstream non-2xx response body or network/stream-interruption reason). `error_detail` is capped at the configured `log_error_detail_max_bytes` limit (default 64KB, range 256–65536); larger payloads keep a UTF-8-safe prefix and append `... [truncated: original N bytes, limit N bytes]`. Sensitive values (Authorization/Cookie/API keys/tokens/passwords) are redacted as `[REDACTED]`, and binary bodies are recorded as a size placeholder. Old rows are pruned by clearing only `error_detail` after `log_error_detail_retain_days` (default 7 days), while the log row, `error_code` and `upstream_status` remain; old log rows are deleted after `log_retain_days` (default 30 days). Existing rows without these columns read as empty/0.

## Audio and realtime

```bash
# File transcription (multipart/form-data)
curl http://localhost:9876/v1/audio/transcriptions \
  -H "Authorization: Bearer sk-your-token" \
  -F model="qwen/qwen3-asr-flash" \
  -F file=@sample.wav

# Text-to-speech (JSON -> audio bytes)
curl http://localhost:9876/v1/audio/speech \
  -H "Authorization: Bearer sk-your-token" -H "Content-Type: application/json" \
  -d '{"model":"google/gemini-3.8-flash-tts","input":"hello","voice":"alloy"}' \
  -o out.mp3

# Realtime (WebSocket); pass model as a query parameter
# ws://localhost:9876/v1/realtime?model=openai/gpt-realtime

# Deepgram-compatible streaming ASR (WebSocket)
# ws://localhost:9876/v1/listen?model=nova-3&language=en
# add &aggregate=1 to receive gateway_transcript/gateway_final on every message

# Deepgram-compatible pre-recorded transcription (raw audio body)
curl "http://localhost:9876/v1/listen?model=nova-3&language=en" \
  -H "Authorization: Token sk-your-token" -H "Content-Type: audio/wav" \
  --data-binary @sample.wav

# Realtime session creation (issued locally, no upstream call)
curl http://localhost:9876/v1/realtime/transcription_sessions \
  -H "Authorization: Bearer sk-your-token" -H "Content-Type: application/json" \
  -d '{"model":"gpt-4o-transcribe","input_audio_format":"pcm16"}'
```

Notes:

- Transcription first forwards to the upstream `/v1/audio/transcriptions`; if unavailable, it falls back to `/v1/chat/completions` with `input_audio` (works with chat-audio ASR models such as `qwen3-asr-flash`). The chat fallback is one-shot and cannot emit partials; use `/v1/realtime` or `/v1/listen` for streaming.
- Deepgram channels use `Adapter: deepgram` and authenticate upstream with `Authorization: Token <key>`. Deepgram has no `/v1/models`; channel sync uses a built-in catalog (`nova-3`, `nova-2`, `enhanced`, ...) instead.
- Realtime session endpoints (`/v1/realtime/sessions`, `/v1/realtime/transcription_sessions`) are issued locally and return `id`, `expires_at` (10 minutes) and `client_secret.value` (`ek_...`). Browsers can connect to `/v1/realtime?api_key=ek_...` or `/v1/listen?api_key=ek_...` without custom headers. Session tokens are model-bound and rejected on non-WebSocket requests.
- `/v1/listen?aggregate=1` keeps Deepgram's native partial/final messages and adds `gateway_transcript` (accumulated text with word-level overlap dedup) plus `gateway_final`. Without `aggregate=1`, the gateway is a pure pass-through.
- For TTS upstreams returning PCM inside JSON (qwen/grok style), the gateway wraps PCM as WAV; pass `"response_format":"pcm"` to receive raw PCM.
- Token usage in logs is observability-only: transcription uses upstream usage tokens or WAV duration × 1000 tokens/s; Deepgram pre-recorded uses `metadata.duration` or WAV header duration × 1000 tokens/s; speech uses upstream tokens or input characters ÷ 4; realtime/streaming uses connection seconds × 1000 tokens/s.
