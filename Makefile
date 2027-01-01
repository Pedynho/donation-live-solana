# Crypto donation service. Only Docker (with Compose) is needed; Go is optional (test-local).
SHELL := /bin/sh

COMPOSE        := docker compose -p donation-live --profile live
# The sandbox uses fixed, local-only database passwords (its ports are bound to 127.0.0.1).
SANDBOX        := POSTGRES_PASSWORD=sandbox-postgres-local APP_DB_PASSWORD=sandbox-app-local \
                  docker compose -p donation-sandbox -f docker-compose.yml -f docker-compose.sandbox.yml
TESTS          := docker compose -p donation-tests -f docker-compose.test.yml
APP_PORT      ?= 8080
export APP_PORT

# simulate-donation parameters
NAME    ?= Fulano
MESSAGE ?= Salve, manda um abraço!
ASSET   ?= SOL
AMOUNT  ?= 0.5
PAY     ?=

.DEFAULT_GOAL := help
.PHONY: help build up down logs ps sandbox sandbox-down sandbox-logs sandbox-ps simulate-donation \
        simulate-anon test-alert watch e2e test test-unit test-bdd test-integration test-local fmt vet clean

help: ## Show the targets
	@awk 'BEGIN{FS=":.*## "} /^[a-zA-Z_-]+:.*## /{printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## Build the Docker image (pulls newer base images)
	docker build --pull -t donation-live-solana:local .

# ---------- live mode ----------
up: ## Start live mode behind HTTPS (needs .env; real RPC and voices)
	@test -f .env || (echo "Missing .env: cp .env.example .env and fill it in" && exit 1)
	$(COMPOSE) pull --ignore-buildable
	$(COMPOSE) build --pull
	$(COMPOSE) up -d
	@echo "Public address: https://DOMAIN from .env (Caddy, ports 80 and 443)"
	@echo "Local check, this machine only: http://127.0.0.1:$(APP_PORT)/healthz"

down: ## Stop live mode
	$(COMPOSE) down

logs: ## Follow live mode logs
	$(COMPOSE) logs -f app

ps: ## List live mode containers
	$(COMPOSE) ps

# ---------- sandbox ----------
sandbox: ## Start the sandbox (fake Solana node, fake voice, Postgres)
	$(SANDBOX) up -d --build --wait
	@echo ""
	@echo "Sandbox up:"
	@echo "  API ............ http://localhost:$(APP_PORT)"
	@echo "  overlay test ... http://localhost:$(APP_PORT)/overlay/test/ (token sandbox-overlay)"
	@echo "  overlay ws ..... ws://localhost:$(APP_PORT)/overlay/ws (token sandbox-overlay no hello)"
	@echo "  fake RPC ....... http://localhost:8899"
	@echo "Next: make simulate-donation   (or make e2e)"

sandbox-down: ## Stop the sandbox and delete its data
	$(SANDBOX) --profile tools down -v

sandbox-logs: ## Follow sandbox logs
	$(SANDBOX) logs -f app mocksolana

sandbox-ps: ## List sandbox containers
	$(SANDBOX) ps

simulate-donation: ## Create a charge and pay it on the fake chain (NAME, MESSAGE, ASSET, AMOUNT, PAY)
	$(SANDBOX) run --rm sandboxctl donate --name "$(NAME)" --message "$(MESSAGE)" --asset $(ASSET) --amount $(AMOUNT) $(if $(PAY),--pay $(PAY),)

simulate-anon: ## Send a transfer without reference (anonymous donation)
	$(SANDBOX) run --rm sandboxctl anon --asset $(ASSET) --amount $(AMOUNT)

test-alert: ## Fire a test alert through the admin API
	curl -fsS -X POST -H 'Authorization: Bearer sandbox-admin' -H 'Content-Type: application/json' \
	  -d '{"donorName":"$(NAME)","message":"$(MESSAGE)"}' http://localhost:$(APP_PORT)/api/admin/alerts/test; echo

watch: ## Connect to the sandbox as a test overlay and print alerts
	$(SANDBOX) run --rm sandboxctl watch

e2e: sandbox ## Start the sandbox and run the end-to-end check until alert.play
	$(SANDBOX) run --rm sandboxctl e2e

# ---------- tests ----------
test: test-unit test-bdd test-integration ## Run every test in containers

test-unit: ## Unit tests (domain, use cases, adapters)
	$(TESTS) run --rm --no-deps tests go test ./internal/... ./cmd/...

test-bdd: ## BDD scenarios (features/*.feature, godog)
	$(TESTS) run --rm --no-deps tests go test -v ./features/

test-integration: ## Postgres adapter contract tests against a real Postgres
	$(TESTS) run --rm tests go test -count=1 -tags integration ./internal/adapters/postgres/
	$(TESTS) down -v

test-local: ## Run unit + BDD tests with the local Go toolchain (with -race)
	go test -race ./...

fmt: ## gofmt
	gofmt -w cmd internal features

vet: ## go vet
	go vet ./... && go vet -tags integration ./...

clean: sandbox-down ## Remove sandbox, test volumes and local data
	$(TESTS) down -v
	rm -rf data
