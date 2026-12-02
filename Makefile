.PHONY: help build test lint fmt up up-ghost up-vault down logs
.DEFAULT_GOAL := help

GO_MODULES := go-libs/cloudlog go-libs/vaultcrypto go-projects/ghost go-projects/ghostvault go-projects/ghost-artifact
DC := docker compose

help: ## Show targets
	@grep -hE '^[a-zA-Z0-9_-]+:.*?##' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}'

build: ## go build every module
	@set -e; for m in $(GO_MODULES); do echo "== $$m"; (cd $$m && go build ./...); done

test: ## go test every module (race detector)
	@set -e; for m in $(GO_MODULES); do echo "== $$m"; (cd $$m && go test -race -count=1 ./...); done

lint: ## golangci-lint every module
	@set -e; for m in $(GO_MODULES); do echo "== $$m"; (cd $$m && golangci-lint run ./...); done

fmt: ## gofmt + goimports every module
	@set -e; for m in $(GO_MODULES); do (cd $$m && go fmt ./... && goimports -w .); done

up: ## Start the whole stack
	$(DC) --profile ghost --profile vault up --build

up-ghost: ## Start Ghost, toolbox, and the Ghost dashboard
	$(DC) --profile ghost up --build

up-vault: ## Start GhostVault and its dashboard
	$(DC) --profile vault up --build

down: ## Stop the stack
	$(DC) --profile ghost --profile vault --profile mcp down

logs: ## Tail logs
	$(DC) --profile ghost --profile vault logs -f
