SHELL := /bin/bash
.DEFAULT_GOAL := help
COMPOSE ?= docker compose

.PHONY: help setup up migrate seed-demo rotate-key logs test integration e2e lint down reset-destructive config-check

help:
	@echo "PulseAPI developer commands:"
	@echo "  make setup        Generate .env with local secrets (idempotent)"
	@echo "  make up           Build and start the local stack (migrations + health checks)"
	@echo "  make migrate      Apply pending SQL migrations explicitly"
	@echo "  make seed-demo    Idempotent opt-in seed of synthetic monitors/channels"
	@echo "  make rotate-key   Re-encrypt channel configs with ENCRYPTION_KEY_BASE64 (requires OLD_ENCRYPTION_KEY_BASE64)"
	@echo "  make logs         Follow application logs"
	@echo "  make test         Backend and frontend unit tests"
	@echo "  make integration  PostgreSQL/Redis integration suite"
	@echo "  make e2e          Playwright against an isolated running stack"
	@echo "  make lint         Backend/frontend formatting and static checks"
	@echo "  make down         Stop services, preserve volumes"
	@echo "  make reset-destructive  Remove containers AND volumes (asks for confirmation)"

setup:
	python3 scripts/setup_env.py

up:
	$(COMPOSE) up -d --build
	@echo "PulseAPI web: http://localhost:3000"

migrate:
	$(COMPOSE) run --rm migrate /app/migrate up

seed-demo:
	$(COMPOSE) run --rm migrate /app/migrate seed-demo

rotate-key:
	@test -n "$$OLD_ENCRYPTION_KEY_BASE64" || (echo "Set OLD_ENCRYPTION_KEY_BASE64 (comma-separated previous keys) before rotating."; exit 1)
	$(COMPOSE) run --rm -e OLD_ENCRYPTION_KEY_BASE64 migrate /app/migrate rotate-key

logs:
	$(COMPOSE) logs -f api worker web

test:
	cd apps/backend && go test ./...
	cd apps/web && npm test

integration:
	cd apps/backend && go test -race -tags=integration ./tests/integration/...

e2e:
	cd apps/web && npx playwright test

lint:
	cd apps/backend && test -z "$$(gofmt -l .)" && go vet ./...
	@if command -v golangci-lint >/dev/null 2>&1; then cd apps/backend && golangci-lint run; else echo "golangci-lint not installed; skipped (see docs/implementation-status.md)"; fi
	cd apps/web && npm run lint && npm run typecheck

config-check:
	cd apps/backend && go run ./cmd/api -check-config

down:
	$(COMPOSE) down

reset-destructive:
	@read -r -p "This removes containers AND data volumes. Type RESET to continue: " ans; \
	if [ "$$ans" = "RESET" ]; then $(COMPOSE) down -v; else echo "Aborted."; fi
