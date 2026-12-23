# Nova developer commands. Targets may no-op until the phase that implements them.

# Load local environment (if present) and export it to recipes.
ifneq (,$(wildcard .env))
include .env
export
endif

# Used by `make migrate-*` when no .env is present.
NOVA_DB_URL ?= postgres://nova:nova_dev@localhost:5432/nova?sslmode=disable
export NOVA_DB_URL

# Serialize Go package builds: parallel compilation thrashes some dev hosts.
GOFLAGS ?= -p=1
export GOFLAGS

# Test cleanup terminates containers explicitly; Ryuk has hung on some hosts.
TESTCONTAINERS_RYUK_DISABLED ?= true
export TESTCONTAINERS_RYUK_DISABLED

GOPATH_DIR := $(subst \,/,$(shell go env GOPATH))
GOLANGCI_LINT := $(firstword $(wildcard $(GOPATH_DIR)/bin/golangci-lint.exe $(GOPATH_DIR)/bin/golangci-lint))
ifeq ($(GOLANGCI_LINT),)
GOLANGCI_LINT := golangci-lint
endif

MIGRATE := cd apps/api && go run ./cmd/migrate
COMPOSE := docker compose -f deploy/docker-compose.yml

.DEFAULT_GOAL := help

.PHONY: help up down migrate-up migrate-down migrate-force seed seed-admin dev-api dev-worker dev-web dev-admin dev-mobile lint test test-payload-privacy test-integration e2e openapi-check check-crypto-guard tidy

help: ## List available targets
	@echo "Nova targets:"
	@echo "  make up             Start local services (postgres, redis, minio, mailpit)"
	@echo "  make down           Stop local services"
	@echo "  make migrate-up     Apply database migrations"
	@echo "  make migrate-down   Roll back the last migration"
	@echo "  make migrate-force  Force migration version (VERSION=n)"
	@echo "  make seed           Seed development data"
	@echo "  make seed-admin     Seed an admin account"
	@echo "  make dev-api        Run the API"
	@echo "  make dev-worker     Run the background worker"
	@echo "  make dev-web        Run the web app"
	@echo "  make dev-admin      Run the admin app"
	@echo "  make dev-mobile     Run the mobile app"
	@echo "  make lint           golangci-lint + ESLint + Prettier + tsc --noEmit"
	@echo "  make test           Unit + integration tests"
	@echo "  make test-payload-privacy  Section 8.8 push payload guard"
	@echo "  make test-integration  Docker-backed integration tests"
	@echo "  make e2e            Playwright end-to-end tests"
	@echo "  make openapi-check  Validate the OpenAPI contract"
	@echo "  make check-crypto-guard  P12-T3: block dev-static-ecdh in production configs"
	@echo "  make tidy           go mod tidy + pnpm install"

up: ## Start local services
	$(COMPOSE) up -d --wait

down: ## Stop local services
	$(COMPOSE) down

migrate-up: ## Apply all up migrations
	$(MIGRATE) up

migrate-down: ## Roll back the most recent migration
	$(MIGRATE) down 1

migrate-force: ## Force the migration version (used to recover a dirty database)
	$(MIGRATE) force $(VERSION)

seed: ## Seed development data (P8)
	@echo "seed: not implemented yet"

seed-admin: ## Seed a development admin account (P11-T1)
	cd apps/api && go run ./cmd/seed-admin

dev-api: ## Run the API server
	cd apps/api && go run ./cmd/api

dev-worker: ## Run the worker process
	cd apps/api && go run ./cmd/worker

dev-web: ## Run the web app (P5)
	pnpm --filter web dev

dev-admin: ## Run the admin app (P11)
	pnpm --filter nova-admin dev

dev-mobile: ## Run the mobile app (P6)
	pnpm --filter nova-mobile start

lint: ## Lint Go and TypeScript, format check, typecheck
	cd apps/api && $(GOLANGCI_LINT) run --concurrency=1 --timeout=15m ./...
	pnpm lint
	pnpm typecheck

test: ## Run all unit and integration tests
	cd apps/api && go test ./...
	pnpm test

test-payload-privacy: ## Verify every push payload matches an allowed generic shape
	cd apps/api && go test ./internal/notifications -run TestPushPayloadPrivacy -count=1 && go test ./internal/platform -run TestAdaptersSendOnlyGenericContent -count=1

test-integration: ## Run Docker-backed Go integration tests
	cd apps/api && go test -tags=integration ./... -count=1

e2e: ## Run Playwright end-to-end tests (P5)
	pnpm --filter web e2e

openapi-check: ## Validate the OpenAPI document
	cd apps/api && go run ./cmd/openapi-validate openapi/openapi.yaml

tidy: ## Sync Go modules and Node dependencies
	cd apps/api && go mod tidy
	pnpm install
