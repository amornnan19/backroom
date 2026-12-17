# Local development tasks. `make help` lists them.
SHELL := /bin/sh

# .env is optional; when present its variables reach every recipe.
-include .env
export

MIGRATIONS_DIR ?= apps/api/migrations
GOOSE := go run github.com/pressly/goose/v3/cmd/goose@v3.30.2

.DEFAULT_GOAL := help
.PHONY: help env db-up db-down db-reset db-psql migrate seed run test check

help: ## List the targets
	@awk 'BEGIN { FS = ":.*## " } /^[a-z-]+:.*## / { printf "  %-10s %s\n", $$1, $$2 }' $(firstword $(MAKEFILE_LIST))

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

seed: ## Load development data
	@echo "seed data does not exist yet (issue #5)"; exit 1

run: ## Run the API
	@test -n "$$DATABASE_URL" || { echo "DATABASE_URL is not set: run 'make env'"; exit 1; }
	cd apps/api && go run ./cmd/api

test: ## Run the API tests
	cd apps/api && go test -race ./...

check: ## Format check, vet and tests for the API
	@cd apps/api && unformatted=$$(gofmt -l .) && { test -z "$$unformatted" || { echo "not gofmt-ed:"; echo "$$unformatted"; exit 1; }; }
	cd apps/api && go vet ./...
	cd apps/api && go test -race ./...
