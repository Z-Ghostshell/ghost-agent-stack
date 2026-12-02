SHELL := /bin/bash

.PHONY: setup build test integration reset-db compose-up compose-down

setup: ## Copy .env.example → .env if missing
	@test -f .env || cp .env.example .env
	@echo "Edit .env (GV_ADMIN_KEY, GV_OPENAI_API_KEY, GV_DATABASE_URL)."

build: ## Build all three binaries to ./bin
	@mkdir -p bin
	@go build -o bin/gvsvd ./cmd/gvsvd
	@go build -o bin/gvmcp ./cmd/gvmcp
	@go build -o bin/gvctl ./cmd/gvctl

test: ## Run unit tests
	go test ./...

integration: ## Run integration tests (Docker required)
	go test -tags=integration ./integration/... -count=1

compose-up: ## Bring up Postgres + ghostvault stack
	docker compose up -d --build

compose-down: ## Stop and remove containers (keeps volume)
	docker compose down

reset-db: ## Wipe Postgres volume and bring up fresh stack
	docker compose down -v
	docker compose up -d --build
