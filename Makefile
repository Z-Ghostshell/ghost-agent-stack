.PHONY: help build run test test-cover test-e2e test-tool skill-test loop-test clean up up-devtools build-devtools-bizs up-dashboard down logs lint fmt shell _gcp-token _gcp-token-file
.DEFAULT_GOAL := help

BINARY_NAME=ghost
GHOSTCTL_NAME=ghostctl
TOOLCLI_NAME=tool-cli
SKILLCLI_NAME=skill-cli
LOOPCLI_NAME=loop-cli
ARTIFACTCLI_NAME=artifact-cli
ARTIFACTSRV_NAME=artifact-server
BUILD_DIR=bin
GO=go
GOFLAGS=-trimpath

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
LDFLAGS=-ldflags "-s -w -X main.version=$(VERSION)"

# Docker Compose: when WORLD is unset, use WORLD_COMPOSE_DEFAULT (docker-compose.<name>.yml).
WORLD_COMPOSE_DEFAULT ?= world9
# Stack whose compose file builds devtools-bizs (needs gcloud token for docker --secret). Override if you add another GCP stack.
WORLD_COMPOSE_GCP ?= world9
WORLD_EFFECTIVE := $(or $(WORLD),$(WORLD_COMPOSE_DEFAULT))
DC = docker compose -f docker/docker-compose.$(WORLD_EFFECTIVE).yml

# Vite dev (`make up-dashboard`). Docker dashboard container publishes :5173; avoid clashing.
DASHBOARD_DEV_PORT ?= 5174

help: ## Show available targets
	@grep -E '^[a-zA-Z_-]+:.*?##' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}'

build: ## Build all binaries (ghost, ghostctl, tool-cli, skill-cli, loop-cli, artifact-cli, artifact-server)
	$(GO) build $(GOFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(BINARY_NAME) ./cmd/ghost
	$(GO) build $(GOFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(GHOSTCTL_NAME) ./cmd/ghostctl
	$(GO) build $(GOFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(TOOLCLI_NAME) ./cmd/tool-cli
	$(GO) build $(GOFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(SKILLCLI_NAME) ./cmd/skill-cli
	$(GO) build $(GOFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(LOOPCLI_NAME) ./cmd/loop-cli
	$(GO) build $(GOFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(ARTIFACTCLI_NAME) ./cmd/artifact-cli
	$(GO) build $(GOFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(ARTIFACTSRV_NAME) ./cmd/artifact-server

run: build ## Build and run ghost
	$(BUILD_DIR)/$(BINARY_NAME)

test: ## Run tests with race detector
	$(GO) test ./... -v -race -count=1

test-cover: ## Run tests with coverage report
	$(GO) test ./... -race -coverprofile=coverage.out -covermode=atomic
	$(GO) tool cover -func=coverage.out

test-e2e: ## Run E2E toolbox tests (TOOLBOX_MANIFEST=path, TOOLBOX_REMOTE_URL=url)
	$(GO) test -tags=e2e ./internal/toolbox/ -v -count=1 -timeout=300s

DC_CI = docker compose -p gis-ci -f docker/ci-tool-test.yml

test-tool: build ## Run integration tests locally (smoke + toolchain + cursor-agent + repo-git)
	$(DC_CI) up --build -d
	@echo "Waiting for services to be healthy…"
	@for i in $$(seq 1 60); do \
		curl -sf http://localhost:9091/healthz >/dev/null 2>&1 && \
		curl -sf http://localhost:2370/healthz >/dev/null 2>&1 && \
		echo "Services healthy after $${i}s" && exit 0; \
		sleep 1; \
	done; echo "Timed out waiting for healthcheck"; $(DC_CI) logs; $(DC_CI) down -v; exit 1
	@$(BUILD_DIR)/$(TOOLCLI_NAME) test \
		--manifest $(or $(MANIFEST),toolbox/devtools/toolbox.yaml) \
		--remote http://localhost:9091 --verbose && \
	./scripts/tests/test-toolchain.sh --remote http://localhost:9091 && \
	./scripts/tests/test-cursor-agent.sh --remote http://localhost:9091 && \
	./scripts/tests/test-repo-reseed.sh && \
	./scripts/tests/test-repo-git.sh \
		--remote http://localhost:9091 \
		--repo test-business \
		--artifact-api http://localhost:2370; \
	EXIT=$$?; [ $$EXIT -ne 0 ] && $(DC_CI) logs; $(DC_CI) down -v; exit $$EXIT

skill-test: build ## Smoke-test skills via LLM (SKILLS_DIR=path, PROVIDER=gemini|openai|anthropic)
	$(BUILD_DIR)/$(SKILLCLI_NAME) test --skills-dir $(or $(SKILLS_DIR),architect/skills) --provider $(or $(PROVIDER),gemini)

LOOP_WORLD ?= architect/worlds/world9-bizs
LOOP_ARCHETYPE ?= architect/worlds/world9-bizs/archetype/business-manager
LOOP_SNAPSHOT ?= tests-data/loop/snapshot-todo.json

loop-test: build ## Test Ghost Whisper on a snapshot (LOOP_WORLD, LOOP_ARCHETYPE, LOOP_SNAPSHOT, PROVIDER)
	$(BUILD_DIR)/$(LOOPCLI_NAME) whisper \
		--world $(LOOP_WORLD) \
		--archetype $(LOOP_ARCHETYPE) \
		--snapshot $(LOOP_SNAPSHOT) \
		--provider $(or $(PROVIDER),gemini) \
		--verbose

lint: ## Run golangci-lint
	golangci-lint run ./...

fmt: ## Format code (go fmt + goimports)
	$(GO) fmt ./...
	goimports -w .

clean: ## Remove build artifacts
	rm -rf $(BUILD_DIR)

# WORLD_COMPOSE_GCP stack uses devtools-bizs (gis-devtools-base + GCP token for pip). Other stacks use plain devtools only.
ifeq ($(filter $(WORLD_EFFECTIVE),$(WORLD_COMPOSE_GCP)),$(WORLD_COMPOSE_GCP))
up: _gcp-token ## Start stack (GCP stack: ghost + artifact + toolbox-devtools-bizs; dashboard: make up-dashboard). Other WORLD= includes dashboard in compose where defined.
	$(DC) build devtools-base && $(DC) up --build

up-devtools: _gcp-token ## Start only the devtools toolbox container
	$(DC) build devtools-base && $(DC) up --build -d toolbox-devtools
else
up: ## Start stack (WORLD not WORLD_COMPOSE_GCP): ghost + postgres + dashboard (:5173) + devtools where defined.
	$(DC) up --build

up-devtools: ## Start only the devtools toolbox container
	$(DC) up --build -d toolbox-devtools
endif

up-dashboard: ## Run GIS dashboard (Vite dev on :5174; Docker dashboard uses :5173). DASHBOARD_DEV_PORT=…
	cd dashboard && npm run dev -- --port $(DASHBOARD_DEV_PORT)

# Only the GCP compose stack needs /tmp/gcp_token before compose build; no-op otherwise.
ifeq ($(filter $(WORLD_EFFECTIVE),$(WORLD_COMPOSE_GCP)),$(WORLD_COMPOSE_GCP))
_gcp-token: _gcp-token-file
else
_gcp-token:
	@:
endif

_gcp-token-file:
	@gcloud auth print-access-token > /tmp/gcp_token

down: ## Stop containers (use same WORLD= as up)
	$(DC) down

logs: ## Tail container logs
	$(DC) logs -f

shell: ## Exec into a running container (SVC=ghost|toolbox-devtools; WORLD= same as up)
	$(DC) exec $(or $(SVC),ghost) bash
