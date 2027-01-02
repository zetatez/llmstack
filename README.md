# LLMSTACK

A self-hosted, multi-user gateway that puts one OpenAI-compatible API in front of many upstream LLM providers. Shared key pools, transparent failover and a built-in admin console — in a single Go binary.

```mermaid
flowchart LR
    Client["OpenAI SDK · CLI · WebSocket"]

    subgraph Stack["llmstack"]
        direction LR
        Auth["Auth · rate limit"] --> Route["Model route<br/>route + channel priority<br/>weight = route × channel"]
        Route --> Pick["Select channel<br/>lowest priority tier first<br/>weighted random within tier"]
        Pick --> PoolA["Channel A key pool<br/>priority 1 · weight 7<br/>keys K1 · K2 · K3<br/>weighted · healthy-first"]
        Pick -. "next channel" .-> PoolB["Channel B key pool<br/>priority 2 · weight 3<br/>keys K1 · K2<br/>weighted · healthy-first"]
        PoolA --> Guard["Failover & circuit breaker<br/>retry other keys → next channel<br/>cooldown failing channels/keys"]
        PoolB --> Guard
        Route -. "request logs" .-> DB[("SQLite")]
        Console["Admin console"] --> DB
    end

    Client -->|"API key"| Auth
    Guard -->|"upstream API"| A[("Channel A upstream")]
    Guard -. "fallback" .-> B[("Channel B upstream")]

    classDef client fill:#fff7ed,stroke:#ea580c,color:#7c2d12,stroke-width:2px
    classDef core fill:#e0f2fe,stroke:#0284c7,color:#0c4a6e
    classDef channel fill:#f0fdf4,stroke:#16a34a,color:#14532d
    classDef store fill:#f5f3ff,stroke:#7c3aed,color:#4c1d95
    class Client client
    class Auth,Route,Pick,Guard,Console core
    class PoolA,PoolB,A,B channel
    class DB store
```

## Highlights

- **One API, many providers**: OpenAI-compatible endpoints, Anthropic Messages passthrough, audio and realtime WebSocket APIs.
- **Smart routing**: channels are selected by priority and weighted within a tier; each channel rotates through a multi-key pool, retries other keys and fails over to the next channel.
- **Self-healing failover**: cooled-down channels, keys and model denials are re-probed in the background after their cooldown expires (exponential backoff with cap + jitter) and return to routing automatically once healthy.
- **Multi-user**: email verification, invite codes and admin approval; shared channels/routes/key pools with per-user gateway tokens and request logs.
- **Debuggable logs**: request logs keep the full sanitized error detail (upstream response body, HTTP status, network/stream failure reason) up to 64KB, viewable and copyable from the Logs page.
- **Secure and simple**: encrypted upstream keys and tokens, hashed passwords/sessions, SQLite storage and an embedded Vue admin console.

## Quick start

```bash
cp config.example.yaml config.yaml   # fill in secrets and admin account
docker compose up -d --build         # open http://localhost:9876
```

Sign in, add a channel with its upstream keys, configure model routes, and create a gateway token for your clients.

## Docs

- API reference: [docs/api.md](docs/api.md)
- Deployment and configuration: [docs/deploy.md](docs/deploy.md)
- Design notes: [docs/design.md](docs/design.md)

## Backups

- Online SQLite backup with `PRAGMA integrity_check`: [`scripts/backup-db.py`](scripts/backup-db.py)
- Daily systemd timer units: [`scripts/llmstack-backup.service`](scripts/llmstack-backup.service), [`scripts/llmstack-backup.timer`](scripts/llmstack-backup.timer) (see [docs/deploy.md](docs/deploy.md) for install, retention and restore steps)

## Development

Requires Go 1.27+ and Node.js 22+.

```bash
make test
make build
```

## License

[MIT](LICENSE) © 2026 Ma Tianyi