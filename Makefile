# WhatTheClue — developer tasks. Run "make help" for the list.

SHELL := /bin/bash
.DEFAULT_GOAL := help

-include .env
export

VERSION ?= dev
COMMIT  ?= $(shell git rev-parse --short=12 HEAD 2>/dev/null || echo unknown)
BUILT   ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.built=$(BUILT)
GO_PKGS := ./cmd/... ./internal/... ./tools/...
IMAGE   ?= whattheclue
TAG     ?= sha-$(COMMIT)

# Local defaults; a .env file or the environment overrides them.
APP_ENV      ?= development
AI_PROVIDER  ?= mock
DATABASE_URL ?= postgres://whattheclue:whattheclue@127.0.0.1:5432/whattheclue?sslmode=disable

.PHONY: help
help: ## Show this help
	@grep -E '^[a-zA-Z0-9_-]+:.*## ' $(MAKEFILE_LIST) | awk -F ':.*## ' '{printf "  %-16s %s\n", $$1, $$2}'

.PHONY: deps
deps: ## Install Go and Node dependencies
	go mod download
	cd web && npm ci
	cd e2e && npm ci

.PHONY: web
web: ## Build the frontend into internal/webui/dist (embedded in the binary)
	cd web && npm run build

.PHONY: build
build: web ## Build the single binary into bin/whattheclue
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/whattheclue ./cmd/whattheclue

.PHONY: run
run: build ## Build and run locally (mock AI provider unless .env says otherwise)
	./bin/whattheclue serve

.PHONY: dev-web
dev-web: ## Frontend dev server with hot reload (proxies /api to :8080)
	cd web && npm run dev

.PHONY: migrate
migrate: ## Apply database migrations
	go run ./cmd/whattheclue migrate up

.PHONY: fmt
fmt: ## Format Go code
	gofmt -w cmd internal tools

.PHONY: lint
lint: ## Go vet, gofmt check, golangci-lint (when installed) and frontend lint
	@test -z "$$(gofmt -l cmd internal tools)" || (echo "gofmt needed:"; gofmt -l cmd internal tools; exit 1)
	go vet $(GO_PKGS)
	@if command -v golangci-lint >/dev/null; then golangci-lint run $(GO_PKGS); else echo "golangci-lint not installed; skipped"; fi
	cd web && npm run lint && npm run check

.PHONY: test
test: ## Go unit and database integration tests (needs PostgreSQL; see README)
	REQUIRE_DB=1 go test $(GO_PKGS)

.PHONY: test-short
test-short: ## Go tests without a database (database tests are skipped)
	go test $(GO_PKGS)

.PHONY: e2e
e2e: web ## Browser end-to-end tests (Playwright, mock AI provider)
	cd e2e && npx playwright test --trace off

.PHONY: screenshots
screenshots: web ## Regenerate docs/screenshots
	cd e2e && npm run screenshots

.PHONY: bench
bench: ## Run the evaluation benchmark with the current AI configuration
	go run ./cmd/whattheclue bench

.PHONY: loadtest
loadtest: ## Basic load test against a running local server (mock provider)
	go run ./tools/loadtest

.PHONY: check
check: lint test e2e ## Lint, tests and browser tests

.PHONY: docker
docker: ## Build the production image as $(IMAGE):$(TAG)
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg BUILT=$(BUILT) -t $(IMAGE):$(TAG) .

.PHONY: docker-push
docker-push: docker ## Push $(IMAGE):$(TAG) (IMAGE must include the registry)
	docker push $(IMAGE):$(TAG)

# The templates leave the passwords and keys empty; placeholders stand in here.
STACK_CONFIG_PLACEHOLDERS = POSTGRES_PASSWORD=placeholder SESSION_SECRET=placeholder ANTHROPIC_API_KEY=placeholder

.PHONY: stack-config
stack-config: ## Render both Swarm stacks to check their syntax
	@set -a; . deploy/production.env.example; $(STACK_CONFIG_PLACEHOLDERS); set +a; docker stack config -c deploy/stack.production.yml >/dev/null && echo "production stack OK"
	@set -a; . deploy/staging.env.example; $(STACK_CONFIG_PLACEHOLDERS); set +a; docker stack config -c deploy/stack.staging.yml >/dev/null && echo "staging stack OK"

.PHONY: clean
clean: ## Remove build output
	rm -rf bin web/.svelte-kit e2e/.tmp e2e/test-results e2e/playwright-report
	find internal/webui/dist -mindepth 1 ! -name .gitkeep -delete
