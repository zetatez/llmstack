# llmstack common commands (`make` or `make help` lists all targets)
SHELL := /bin/sh
.DEFAULT_GOAL := help

.PHONY: help dev-backend dev-web build-web build test fmt lint up down restart logs ps docker clean clean-data

help: ## List available targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

dev-backend: ## Local dev: start backend (no embedded frontend, reads ./config.yaml)
	go run ./cmd/server

dev-web: ## Local dev: start frontend (Vite proxies /api and /v1 to :9876)
	cd web && npm run dev

build-web: ## Build frontend assets into internal/web/dist (for go:embed)
	sh scripts/build-web.sh

build: build-web ## Full local build (embedded frontend), output bin/llmstack
	go build -tags embedweb -trimpath -ldflags="-s -w" -o bin/llmstack ./cmd/server

test: ## Run Go tests
	go test ./...

fmt: ## Format Go code
	gofmt -w internal cmd

lint: ## Static checks (go vet + optional golangci-lint)
	go vet ./...
	@command -v golangci-lint >/dev/null 2>&1 && golangci-lint run || echo "golangci-lint not installed, skipped"

up: ## Start container (build image)
	docker compose up -d --build

docker: up ## Alias for up (compatible with make docker in docs/deploy.md)

down: ## Stop and remove container
	docker compose down

restart: ## Recreate container (down + up --build)
	docker compose down
	docker compose up -d --build

logs: ## Follow container logs
	docker compose logs -f --tail=100

ps: ## Show container status
	docker compose ps

clean: ## Remove build artifacts (keeps data)
	rm -rf bin internal/web/dist web/dist

clean-data: ## Delete local data directory data/ (SQLite database, irreversible)
	rm -rf data
