# Corpoethics. `make help` lists the targets.
#
# The database lives on the home server; source .envrc.local for DATABASE_URL.
# Integration tests need CE_TEST_DATABASE_URL pointing at a server they may create
# and drop throwaway databases on.

GO      ?= go
BIN     ?= bin
PKGS    := ./...
LDFLAGS := -s -w

.DEFAULT_GOAL := help

.PHONY: help
help: ## List the targets
	@grep -hE '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) \
	  | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'

.PHONY: build
build: ## Build api, worker and ce into bin/
	@mkdir -p $(BIN)
	$(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $(BIN)/api ./cmd/api
	$(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $(BIN)/worker ./cmd/worker
	$(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $(BIN)/ce ./cmd/ce

.PHONY: test
test: ## Run every test (integration tests skip without CE_TEST_DATABASE_URL)
	$(GO) test $(PKGS)

.PHONY: test-unit
test-unit: ## Run only the tests that need no database
	$(GO) test -short $(PKGS) 2>/dev/null || $(GO) test \
	  ./internal/resolve/ ./internal/score/ ./internal/seed/ \
	  ./internal/sources/... ./cmd/worker/ ./cmd/api/

.PHONY: test-live
test-live: ## Probe the live source endpoints (hits the network)
	CE_LIVE_SOURCES=1 $(GO) test -count=1 -timeout 20m ./internal/sources/... -run Live -v

.PHONY: cover
cover: ## Run the tests with a coverage profile
	$(GO) test -coverprofile=coverage.out $(PKGS)
	$(GO) tool cover -func=coverage.out | tail -1

.PHONY: vet
vet: ## go vet
	$(GO) vet $(PKGS)

.PHONY: fmt
fmt: ## Format every file
	gofmt -l -w .

.PHONY: check
check: fmt vet test ## Format, vet and test

.PHONY: migrate
migrate: ## Bring the schema up to date
	$(GO) run ./cmd/ce migrate

.PHONY: seed
seed: ## Load seed/*.yaml
	$(GO) run ./cmd/ce seed

.PHONY: bootstrap
bootstrap: ## Run the whole pipeline and print a coverage report
	$(GO) run ./cmd/ce bootstrap

.PHONY: eval
eval: ## Run the evaluation sets; non-zero below the bar
	$(GO) run ./cmd/ce eval

.PHONY: coverage-report
coverage-report: ## Print what the system knows
	$(GO) run ./cmd/ce coverage

.PHONY: review
review: ## Work the review queue
	$(GO) run ./cmd/ce review

.PHONY: api
api: ## Run the API locally
	$(GO) run ./cmd/api

.PHONY: worker
worker: ## Run the worker locally
	$(GO) run ./cmd/worker

.PHONY: up
up: ## docker compose up (db, api, worker)
	docker compose up -d --build

.PHONY: down
down: ## docker compose down
	docker compose down

.PHONY: logs
logs: ## Follow the compose logs
	docker compose logs -f --tail=100

.PHONY: psql
psql: ## Open psql against DATABASE_URL
	psql "$(DATABASE_URL)"

.PHONY: api-types
api-types: ## Regenerate web/ TypeScript API types from api/openapi.yaml
	npm --prefix web run gen:api

.PHONY: web-dev
web-dev: ## Run the SvelteKit frontend dev server on :3000
	npm --prefix web run dev

.PHONY: web-check
web-check: ## Verify OpenAPI types drift, svelte-check, and production build
	npm --prefix web run check:api
	npm --prefix web run check
	npm --prefix web run build
