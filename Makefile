# Local development tasks. `make help` lists them.
SHELL := /bin/sh

# .env is optional; when present its variables reach every recipe.
-include .env
export

MIGRATIONS_DIR ?= apps/api/migrations
GOOSE := go run github.com/pressly/goose/v3/cmd/goose@v3.30.2

.DEFAULT_GOAL := help
.PHONY: help env db-up db-down db-reset db-psql migrate migrate-down generate generate-check seed run test test-db test-db-cool check test-timing admin-generate

help: ## List the targets
	@awk 'BEGIN { FS = ":.*## " } /^[a-z-]+:.*## / { printf "  %-14s %s\n", $$1, $$2 }' $(firstword $(MAKEFILE_LIST))

env: ## Create .env from .env.example if it does not exist
	@if [ -f .env ]; then echo ".env already exists"; else cp .env.example .env && echo "created .env"; fi

db-up: ## Start PostgreSQL and wait until it accepts connections
	docker compose up -d --wait db

db-down: ## Stop PostgreSQL and keep its data
	docker compose down

db-reset: ## Delete the local database volume and start a fresh database
	docker compose down -v
	docker compose up -d --wait db

db-psql: ## Open psql in the database container
	docker compose exec db psql -U backroom -d backroom_dev

migrate: ## Apply database migrations
	@test -n "$$DATABASE_URL" || { echo "DATABASE_URL is not set: run 'make env'"; exit 1; }
	@test -d $(MIGRATIONS_DIR) || { echo "no migrations directory at $(MIGRATIONS_DIR) yet (issue #4)"; exit 1; }
	@GOOSE_DRIVER=postgres GOOSE_DBSTRING="$$DATABASE_URL" $(GOOSE) -dir $(MIGRATIONS_DIR) up

migrate-down: ## Roll back the latest database migration (local database only, or FORCE=1)
	@test -n "$$DATABASE_URL" || { echo "DATABASE_URL is not set: run 'make env'"; exit 1; }
	@host=$$(printf '%s' "$$DATABASE_URL" | sed -E 's,^[a-z]+://([^@/]*@)?(\[[^]]*\]|[^:/?]*).*,\2,'); \
	  case "$$host" in 127.0.0.1|localhost) ;; *) test "$(FORCE)" = 1 || { echo "refusing to roll back: database host '$$host' is not 127.0.0.1 or localhost (FORCE=1 overrides)"; exit 1; } ;; esac
	@GOOSE_DRIVER=postgres GOOSE_DBSTRING="$$DATABASE_URL" $(GOOSE) -dir $(MIGRATIONS_DIR) down

generate: ## Generate the sqlc code from migrations and queries
	cd apps/api && sqlc generate

generate-check: ## Fail when the committed sqlc code is out of date
	cd apps/api && sqlc diff

seed: ## Load development data
	@test -n "$$DATABASE_URL" || { echo "DATABASE_URL is not set: run 'make env'"; exit 1; }
	cd apps/api && go run ./cmd/seed

run: ## Run the API
	@test -n "$$DATABASE_URL" || { echo "DATABASE_URL is not set: run 'make env'"; exit 1; }
	cd apps/api && go run ./cmd/api

test: ## Run the API tests
	cd apps/api && go test -race ./...

# Packages tested at once; see test-db-cool.
TEST_P ?= 4

test-db: ## Run the API tests including the database tests (needs make db-up)
	@test -n "$$DATABASE_URL" || { echo "DATABASE_URL is not set: run 'make env'"; exit 1; }
	cd apps/api && TEST_DATABASE_URL="$$DATABASE_URL" REQUIRE_DB=1 go test -race -count=1 -p $(TEST_P) ./...

test-db-cool: ## The same, one package at a time on three cores (a laptop that overheats)
	@$(MAKE) --no-print-directory test-db TEST_P=1 GOMAXPROCS=3

test-timing: ## Run the response-time comparisons alone and serially (needs make db-up)
	@test -n "$$DATABASE_URL" || { echo "DATABASE_URL is not set: run 'make env'"; exit 1; }
	cd apps/api && RUN_TIMING_TESTS=1 TEST_DATABASE_URL="$$DATABASE_URL" REQUIRE_DB=1 go test -p 1 -count=1 -v -run '^(TestForgotTimingDoesNotRevealTheAccount|TestUnknownEmailCostsAsMuchAsAWrongPassword)$$' ./internal/auth/ | tee /dev/stderr | grep -c "^--- PASS" | grep -qx 2

check: ## Format check, vet and tests for the API
	@cd apps/api && unformatted=$$(gofmt -l .) && { test -z "$$unformatted" || { echo "not gofmt-ed:"; echo "$$unformatted"; exit 1; }; }
	cd apps/api && go vet ./...
	@$(MAKE) --no-print-directory generate-check
	cd apps/api && go test -race ./...

admin-install: ## Install the admin app's dependencies from the lockfile
	cd apps/admin && pnpm install --frozen-lockfile

admin-dev: ## Run the admin app's dev server on port 5173
	cd apps/admin && pnpm dev

admin-generate: ## Regenerate the admin app's API types from apps/api/openapi.yaml
	cd apps/admin && pnpm gen:api

admin-check: ## Format check, lint, type check, tests and build for the admin app
	cd apps/admin && pnpm gen:api:check && pnpm format:check && pnpm lint && pnpm typecheck && pnpm test && pnpm build
