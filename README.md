# LLMSTACK

LLMSTACK is a multi-user, OpenAI-compatible LLM gateway written in Go. It routes requests through shared pools of upstream API keys, supports failover and circuit breaking, and ships with an embedded admin console.

```mermaid
flowchart LR
    CLI(["Client"])

    subgraph GW["llmstack"]
        direction LR
        A(["auth"]) --> R(["routing"]) --> F(["failover"])
    end

    CLI -- "OpenAI · SSE" --> A
    R -- "shared key pool" --> P1[("channel A")]
    F -. "fallback" .-> P2[("channel B")]

    style CLI fill:#fff7ed,stroke:#ea580c,stroke-width:2px
    style A fill:#e0f2fe,stroke:#0284c7
    style R fill:#e0f2fe,stroke:#0284c7
    style F fill:#e0f2fe,stroke:#0284c7
    style P1 fill:#f0fdf4,stroke:#16a34a
    style P2 fill:#f0fdf4,stroke:#16a34a
```

## Features

- **Multi-user access**: channels, model routes and upstream key pools are shared by all members; gateway API keys and request logs are isolated per user. Key metadata is visible to everyone, while revealing/testing/editing/deleting a key is restricted to its owner or an administrator.
- **Email signup with admin approval**: users register with an email verification code and password, then wait for an administrator to approve the account. Pending users can sign in but cannot use business APIs.
- **Invite codes**: a global random invite code is required by default for registration. It can be reused by multiple users, rotates automatically every 3 days, and can be refreshed manually by an administrator. Invite enforcement can be disabled in Settings.
- **Shared upstream key pools**: record upstream API keys as plain `sk-...` values (legacy `AK:SK` values remain readable for compatibility); owners and administrators can copy the full API key.
- **Smart routing**: priority/weight routing with failover on rate limits, quota exhaustion and upstream errors.
- **Circuit breaker**: keyed by consecutive failures, with exponential backoff and automatic recovery after a successful probe.
- **Secure storage**: channel keys, API keys and gateway tokens are encrypted with AES-256-GCM; passwords use bcrypt and sessions are stored as HMAC hashes.
- **Admin console**: manage channels, routes, API keys, request logs, users, invite codes and settings. Logs retain per-request token usage for observability only (no billing).

## Quick start

```bash
cp config.example.yaml config.yaml   # set admin_token, encrypt_seed, admin_email/admin_password (strong) and SMTP
docker compose up -d --build         # open http://localhost:9876
```

Then sign in to the console, create a channel with its upstream API keys, configure routes if needed, and create a gateway token under **API Keys** for your clients.

```bash
curl http://localhost:9876/v1/chat/completions \
  -H "Authorization: Bearer sk-your-token" -H "Content-Type: application/json" \
  -d '{"model":"deepseek/deepseek-v4-flash","messages":[{"role":"user","content":"hello"}]}'
```

Gateway tokens are accepted as either `Authorization: Bearer sk-...` or `Authorization: Token sk-...` (for Deepgram-style clients).

## Audio endpoints

The gateway proxies OpenAI-compatible and Deepgram-compatible audio APIs.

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

## Configuration

All configuration lives in `config.yaml` at the repository root. In Docker it is mounted read-only at `/app/config.yaml` and read by the binary via `-config /app/config.yaml` (default `config.yaml`). Copy [`config.example.yaml`](config.example.yaml) to `config.yaml`; the real file is git-ignored because it contains secrets and must be readable by the container user (uid `10001`, e.g. `chmod 644 config.yaml`).

Every key is optional and falls back to its default; unknown keys prevent startup. Main keys:

| Key | Default | Description |
| --- | --- | --- |
| `http_addr` | `:9876` | HTTP listen address |
| `db_path` | `./data/llmstack.db` | SQLite database path (Docker: `/data/llmstack.db`) |
| `admin_token` | auto-generated | Admin access token applied on each start; generate with `openssl rand -hex 24` |
| `encrypt_seed` | auto-generated | API key encryption seed (32-byte hex or strong passphrase). Never change it once data exists |
| `gateway_prefix` | `/` | Public gateway URL prefix |
| `log_level` | `release` | Gin log mode: `debug` or `release` |
| `tz` | `Asia/Shanghai` | Application timezone (dashboard stats + SQLite `localtime`) |
| `proxy` | empty | Upstream outbound proxy (`socks5://`, `socks5h://`, `http://`, `https://`); empty for direct |
| `trusted_proxies` | `[]` | Trusted reverse proxy IP/CIDR list; empty trusts no proxy |
| `session_ttl_hours` | `720` | Login session lifetime in hours |
| `session_secret` | auto-generated | HMAC secret for session tokens; persisted to the settings table when empty |
| `cookie_secure` | `false` | Force `Secure` on session cookies; otherwise inferred from HTTPS or `X-Forwarded-Proto` |
| `admin_email` / `admin_password` | `admin` / `AAaa00__` (if omitted from YAML) | Bootstrap admin account; set a strong unique password in production. The example template leaves both empty, which disables bootstrap until configured |
| `shutdown_grace` | `280` | Graceful shutdown wait in seconds; keep container `stop_grace_period` larger |
| `smtp` | empty | Registration email verification SMTP settings (`host`, `port`, `username`, `password`, `from`, `tls`) |

Additional environment overrides: `LLMSTACK_DB_PATH`, `LLMSTACK_SESSION_SECRET`, `LLMSTACK_SESSION_TTL_HOURS`, `LLMSTACK_COOKIE_SECURE`, `LLMSTACK_ADMIN_EMAIL`, `LLMSTACK_ADMIN_PASSWORD`.

Runtime settings such as `public_url`, `registration_enabled`, `registration_invite_required`, allowed email domains and circuit-breaker thresholds can be changed in the admin **Settings** page. When `public_url` is set (for example `https://gateway.example.com`), invite links and Gateway endpoints use it; otherwise the LAN IP or current host is used.

### Authentication API

- `POST /api/auth/send-code` `{"email","invite_code"}` → `200` sends a 6-digit verification code (10 min TTL, 60s resend cooldown). Requires SMTP and a valid invite code when enabled; duplicate email `409`.
- `POST /api/auth/register` `{"name","email","password","code","invite_code"}` → `201 {"user":...}` + session cookie (`name` required, max 80 chars). New accounts start as pending until approved by an admin.
- `POST /api/auth/login` `{"email","password"}` → `200 {"user":...}` + session cookie. Pending users can sign in but business APIs return `403`.
- `POST /api/auth/logout` → `204`, revokes the session and clears the cookie.
- `GET /api/auth/me` → `200 {"user":...}`; unauthenticated `401`.

All business APIs under `/api/admin/*` require a valid active user session (data scoped to that user) or an admin token/session. Cross-user resource access returns `404`; settings management is admin-only.

### Users and legacy data

Administrators manage members in **Users**: approve pending registrations, enable/disable or delete accounts, reset passwords, and copy or refresh the current invite code. Administrators can also reveal, test, edit and delete any user's upstream keys (for example to disable a leaked key after a member leaves).

Set `admin_email` and `admin_password` (or matching environment variables) to bootstrap the admin account. Startup creates it with a bcrypt password (never overwriting an existing password) and assigns legacy rows with `user_id = 0` to it. With both empty, legacy rows stay at `user_id = 0` and are hidden from newly registered users. Never commit `config.yaml` (it contains real secrets); rotate secrets that were ever exposed.

## Development

Requirements: Go 1.27+, Node.js 22+.

```bash
make dev-backend   # backend on :9876 using ./config.yaml
make dev-web       # Vite dev server proxying /api and /v1 to :9876
make test          # Go tests
make build         # build embedded frontend and bin/llmstack
```

Frontend tests and production build:

```bash
cd web
npm test -- --run
npm run build
```

## Docs

- Deployment and operations: [docs/deploy.md](docs/deploy.md)
- Design notes: [docs/design.md](docs/design.md)

## License

[MIT](LICENSE) © 2026 Ma Tianyi
