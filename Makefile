SHELL := /bin/bash
PLATFORM ?= airstrip
.DEFAULT_GOAL := help

.PHONY: help
help:
	@echo "Airstrip — self-hosted deploy platform on ECS"
	@echo ""
	@echo "  make test            Run every test suite (api, infra, web)"
	@echo "  make dev-up          Start Postgres, Jaeger and Flipt (docker compose up -d)"
	@echo "  make dev-down        Stop them; make dev-reset also drops the database volume"
	@echo "  make dev-logs        Follow their logs"
	@echo "  make api             Run the control plane locally on :8080 (STAGE=local)"
	@echo "  make web             Run the UI dev server on :5173"
	@echo "  make demo            Run the UI on an in-memory mock API seeded with every app state (nothing else needed)"
	@echo "  make image           Build the control plane container image"
	@echo "  make synth           Synthesize the core CDK stacks (needs CERT_ARN, AWS creds)"
	@echo "  make deploy-infra    Deploy the core CDK stacks to your AWS account"
	@echo ""
	@echo "See docs/ARCHITECTURE.md for how the pieces fit together."

.PHONY: test
test: test-api test-infra test-web

.PHONY: test-api
test-api:
	cd api && gofmt -l . && test -z "$$(gofmt -l .)" && go vet ./... && go test -race ./...

.PHONY: test-infra
test-infra:
	cd infra && go vet ./... && go build ./...

.PHONY: test-web
test-web:
	cd web && npm run build

.PHONY: dev-up dev-down dev-logs dev-reset
dev-up:
	docker compose up -d

dev-down:
	docker compose down

dev-logs:
	docker compose logs -f

dev-reset:
	docker compose down -v

.PHONY: api
api:
	@test -f api/.env || (echo "api/.env is missing: cp api/.env.example api/.env" && exit 1)
	@lsof -nP -iTCP:8080 -sTCP:LISTEN >/dev/null 2>&1 && { \
		echo "port 8080 is busy (an earlier run?):"; \
		lsof -nP -iTCP:8080 -sTCP:LISTEN | tail -n +2; \
		echo "stop it with: kill $$(lsof -t -nP -iTCP:8080 -sTCP:LISTEN | head -1)"; \
		exit 1; \
	} || true
	cd api && set -a && . ./.env && set +a && go run ./cmd/api

.PHONY: web
web:
	cd web && npm run dev

# The UI on an in-memory mock API seeded with the demo scene (web/mock/demo.ts):
# every app state, both workspaces, no control plane, Postgres, AWS or GitHub.
.PHONY: demo
demo:
	cd web && npm run dev:mock

# One public origin for the UI and the API, which the GitHub App flow needs
# (GitHub rejects localhost webhooks). NGROK_DOMAIN uses a reserved domain so
# the address survives restarts and PUBLIC_URL stays put.
.PHONY: tunnel
tunnel:
	@command -v ngrok >/dev/null || (echo "ngrok is not installed: brew install ngrok" && exit 1)
	@domain="$(NGROK_DOMAIN)"; \
	if [ -z "$$domain" ] && [ -f api/.env ]; then \
		domain=$$(grep -E '^PUBLIC_URL=' api/.env | tail -1 | cut -d= -f2- | sed -e 's#^https\{0,1\}://##' -e 's#/.*##'); \
	fi; \
	case "$$domain" in ""|localhost*|127.0.0.1*) \
		echo "No tunnel domain. Set PUBLIC_URL in api/.env to your reserved address"; \
		echo "(for example https://airstrip.example.ngrok.app), or pass NGROK_DOMAIN=..."; \
		exit 1;; \
	esac; \
	echo "Tunnelling https://$$domain to the UI on :5173 (PUBLIC_URL must match)."; \
	ngrok http 5173 --domain "$$domain"

# Everything a laptop needs: services, env file, web dependencies.
.PHONY: dev-setup
dev-setup:
	@test -f api/.env || (cp api/.env.example api/.env && echo "created api/.env")
	docker compose up -d
	cd web && npm install --silent
	@echo
	@echo "Ready. In two terminals:"
	@echo "  make api        # control plane on http://localhost:8080"
	@echo "  make web        # UI on http://localhost:5173"
	@echo
	@echo "  Flags  http://localhost:8081     Traces http://localhost:16686"

.PHONY: image
image:
	docker build -t $(PLATFORM)/control-plane:dev .

.PHONY: synth
synth:
	$(MAKE) -C infra synth

.PHONY: deploy-infra
deploy-infra:
	$(MAKE) -C infra deploy
