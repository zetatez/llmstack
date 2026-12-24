# LLMSTACK

A self-hosted, multi-user gateway that puts one OpenAI-compatible API in front of many upstream LLM providers. Shared key pools, transparent failover, circuit breaking and a built-in admin console — in a single Go binary.

```mermaid
flowchart LR
    Client["OpenAI SDK · CLI · WebSocket"]

    subgraph Stack["llmstack"]
        direction LR
        Auth["Auth · rate limit"] --> Router["Smart routing"]
        Router --> Pool["Shared key pools"]
        Pool --> Failover["Failover · circuit breaker"]
        Router -. "request logs" .-> DB[("SQLite")]
        Console["Admin console"] --> DB
    end

    Client -->|"API key"| Auth
    Failover -->|"upstream API"| A[("Channel A")]
    Failover -. "fallback" .-> B[("Channel B")]

    classDef client fill:#fff7ed,stroke:#ea580c,color:#7c2d12,stroke-width:2px
    classDef core fill:#e0f2fe,stroke:#0284c7,color:#0c4a6e
    classDef store fill:#f5f3ff,stroke:#7c3aed,color:#4c1d95
    classDef channel fill:#f0fdf4,stroke:#16a34a,color:#14532d
    class Client client
    class Auth,Router,Pool,Failover,Console core
    class DB store
    class A,B channel
```

## Highlights

- **One API, many providers**: OpenAI-compatible `/v1/*` endpoints, Anthropic Messages pass-through, audio transcription/speech, realtime WebSocket and Deepgram-compatible streaming ASR.
- **Smart routing**: priority/weight channel selection, shared upstream key pools, automatic failover on 429/quota/upstream errors and a circuit breaker with cooldown and probe recovery.
- **Multi-user access**: email verification, rotating invite code and admin approval; shared channels/routes/key pools with per-user gateway tokens and request logs. Admins can manage any user's keys.
- **Secure by default**: AES-256-GCM encryption for upstream keys and tokens, bcrypt passwords, hashed sessions, rate limiting and SQLite WAL storage.
- **Operational-ready**: embedded Vue admin console, request logs with token usage, `/healthz` and `/readyz` probes, one-container deployment.

## Quick start

```bash
cp config.example.yaml config.yaml   # set admin_token, encrypt_seed, admin_email/admin_password and SMTP
docker compose up -d --build         # open http://localhost:9876
```

Sign in to the console, add a channel with its upstream API keys, configure model routes if needed, then create a gateway token under **API Keys**.

```bash
curl http://localhost:9876/v1/chat/completions \
  -H "Authorization: Bearer sk-your-token" -H "Content-Type: application/json" \
  -d '{"model":"deepseek/deepseek-v4-flash","messages":[{"role":"user","content":"hello"}]}'
```

Gateway tokens work with `Authorization: Bearer sk-...` or `Authorization: Token sk-...` (Deepgram-style clients).

## Configuration

Copy [`config.example.yaml`](config.example.yaml) to `config.yaml`; the real file is git-ignored because it contains secrets and must be readable by the container user (uid `10001`). Every key is optional and falls back to its default; unknown keys prevent startup.

| Key | Default | Description |
| --- | --- | --- |
| `http_addr` | `:9876` | HTTP listen address |
| `db_path` | `./data/llmstack.db` | SQLite path (Docker: `/data/llmstack.db`) |
| `admin_token` | auto-generated | Admin access token applied on each start |
| `encrypt_seed` | auto-generated | Key encryption seed (32-byte hex or strong passphrase); never change once data exists |
| `gateway_prefix` | `/` | Public gateway URL prefix |
| `proxy` | empty | Outbound proxy (`socks5://`, `http://`, `https://`); empty for direct |
| `trusted_proxies` | `[]` | Trusted reverse proxy IP/CIDR list; empty trusts no proxy |
| `session_ttl_hours` | `720` | Login session lifetime |
| `session_secret` | auto-generated | HMAC secret for session tokens, persisted to settings when empty |
| `cookie_secure` | `false` | Force `Secure` cookies; otherwise inferred from HTTPS or `X-Forwarded-Proto` |
| `admin_email` / `admin_password` | template: empty | Bootstrap admin account. The example leaves both empty (disables bootstrap); if omitted, built-in fallback values apply — set strong unique values in production |
| `smtp` | empty | Registration email verification (`host`, `port`, `username`, `password`, `from`, `tls`) |
| `shutdown_grace` | `280` | Graceful shutdown wait in seconds (keep container `stop_grace_period` larger) |

Environment overrides: `LLMSTACK_DB_PATH`, `LLMSTACK_SESSION_SECRET`, `LLMSTACK_SESSION_TTL_HOURS`, `LLMSTACK_COOKIE_SECURE`, `LLMSTACK_ADMIN_EMAIL`, `LLMSTACK_ADMIN_PASSWORD`.

Runtime settings such as `public_url`, registration/invite policy, allowed email domains and circuit-breaker thresholds live in the admin **Settings** page. When `public_url` is set, invite links and gateway endpoints use it; otherwise the LAN IP or request host is used.

## API

| Endpoint | Purpose |
| --- | --- |
| `/v1/models`, `/v1/chat/completions`, `/v1/completions`, `/v1/embeddings`, `/v1/responses` | OpenAI-compatible inference (SSE supported) |
| `/v1/messages` | Anthropic Messages-compatible pass-through |
| `/v1/audio/transcriptions`, `/v1/audio/speech` | Speech-to-text and text-to-speech |
| `/v1/realtime`, `/v1/listen` | Realtime WebSocket and Deepgram-compatible streaming ASR |

See [`docs/api.md`](docs/api.md) for request examples, audio details and auth endpoints.

## Users and security

- Registration requires a name, email verification code (SMTP) and a reusable global invite code that rotates every 3 days; new accounts wait for admin approval.
- Channels, model routes and upstream key pools are shared; gateway tokens and request logs are isolated per user. Key metadata is visible to all members, while revealing/testing/editing/deleting a key is limited to its owner or an administrator.
- Administrators manage members in **Users** (approve, disable, delete, reset password, refresh invite code) and can take over any user's upstream keys.
- Never commit `config.yaml`; rotate secrets that were ever exposed.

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

- API reference: [docs/api.md](docs/api.md)
- Deployment and operations: [docs/deploy.md](docs/deploy.md)
- Design notes: [docs/design.md](docs/design.md)

## License

[MIT](LICENSE) © 2026 Ma Tianyi
