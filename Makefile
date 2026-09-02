SHELL := /bin/bash
.DEFAULT_GOAL := help

.PHONY: help
help:
	@echo "Runway — self-hosted deploy platform on ECS"
	@echo ""
	@echo "  make test            Run every test suite (api, infra, web)"
	@echo "  make api             Run the control plane locally on :8080 (STAGE=local)"
	@echo "  make web             Run the UI dev server on :5173"
	@echo "  make image           Build the control plane container image"
	@echo "  make synth           Synthesize the core CDK stacks (needs CERT_ARN, AWS creds)"
	@echo "  make deploy-infra    Deploy the core CDK stacks to the sandbox account"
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

.PHONY: api
api:
	cd api && STAGE=local go run ./cmd/api

.PHONY: web
web:
	cd web && npm run dev

.PHONY: image
image:
	docker build -t runway/control-plane:dev .

.PHONY: synth
synth:
	$(MAKE) -C infra synth

.PHONY: deploy-infra
deploy-infra:
	$(MAKE) -C infra deploy
