# syntax=docker/dockerfile:1

# ---- 1. Frontend build (assets are embedded into the Go binary) ----
FROM node:22-alpine AS web
WORKDIR /src/web
# Copy manifests first: unchanged dependencies hit the cache for fast npm ci
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY web/ ./
RUN npm run build

# ---- 2. Backend build (static binary + embedded frontend) ----
FROM golang:1.27-alpine AS gobuild
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
# Place at the location expected by go:embed: internal/web/web_static.go -> //go:embed all:dist
COPY --from=web /src/web/dist internal/web/dist
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -tags embedweb -trimpath -ldflags="-s -w" -o /out/llmstack ./cmd/server

# ---- 3. Runtime image: alpine + ca-certificates, non-root ----
FROM alpine:3.20
# tzdata is not installed: cmd/server imports _ "time/tzdata", so timezone data is embedded in the binary
RUN apk add --no-cache ca-certificates su-exec \
    && adduser -D -u 10001 llmstack \
    && mkdir -p /app /data /app/data \
    && chown llmstack:llmstack /data /app/data
WORKDIR /app
COPY --from=gobuild /out/llmstack /app/llmstack
COPY docker-entrypoint.sh /docker-entrypoint.sh
RUN chmod 755 /docker-entrypoint.sh /app/llmstack
EXPOSE 9876
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:9876/healthz >/dev/null || exit 1
ENTRYPOINT ["/docker-entrypoint.sh"]
CMD ["-config", "/app/config.yaml"]
