SHELL := /bin/bash

APP_DIR := cmd/infra/main.go
PLATFORM ?= airstrip
STAGE ?= sandbox
AWS_REGION ?= us-east-1

AWS_PROFILE ?= default

.PHONY: help
help:
	@echo "Targets:"
	@echo "  make deps                 Install Go and CDK deps"
	@echo "  make test                 Run Go tests"
	@echo "  make fmt                  Format Go code"
	@echo "  make synth                CDK synth"
	@echo "  make diff                 CDK diff --all"
	@echo "  make deploy               CDK deploy --all"
	@echo "  make deploy-network       CDK deploy network stack only"
	@echo "  make deploy-platform      CDK deploy platform stack only"
	@echo "  make deploy-edge          CDK deploy edge stack only"
	@echo "  make deploy-data          CDK deploy data stack only"
	@echo "  make deploy-bastion       CDK deploy bastion stack only"
	@echo "  make bootstrap            CDK bootstrap"
	@echo "  make destroy              CDK destroy --all"
	@echo ""
	@echo "Env vars:"
	@echo "  PLATFORM=airstrip (default: airstrip; PLATFORM_NAME for the stacks)"
	@echo "  STAGE=sandbox (default: sandbox)"
	@echo "  AWS_REGION=us-east-1 (default: us-east-1)"
	@echo "  AWS_PROFILE=your-profile (optional)"

.PHONY: deps
deps:
	@command -v cdk >/dev/null 2>&1 || (echo "CDK not found. Install with: npm i -g aws-cdk" && exit 1)
	@go mod tidy
	@go mod download

.PHONY: fmt
fmt:
	@gofmt -w .

.PHONY: test
test:
	@go test ./...

# Ensures CDK sees the right app entrypoint even if cdk.json is wrong.
.PHONY: synth
synth:
	@PLATFORM_NAME=$(PLATFORM) STAGE=$(STAGE) AWS_REGION=$(AWS_REGION) cdk synth -a "go run ./$(APP_DIR)"

.PHONY: diff
diff:
	@PLATFORM_NAME=$(PLATFORM) STAGE=$(STAGE) AWS_REGION=$(AWS_REGION) cdk diff --all -a "go run ./$(APP_DIR)"

.PHONY: bootstrap
bootstrap:
	@PLATFORM_NAME=$(PLATFORM) STAGE=$(STAGE) AWS_REGION=$(AWS_REGION) cdk bootstrap -a "go run ./$(APP_DIR)"

.PHONY: deploy
deploy:
	@PLATFORM_NAME=$(PLATFORM) STAGE=$(STAGE) AWS_REGION=$(AWS_REGION) cdk deploy --all -a "go run ./$(APP_DIR)"

# Stack-specific deploys. These names match CoreConfig.StackName("<suffix>"):
# $(PLATFORM)-<stage>-network, $(PLATFORM)-<stage>-platform, $(PLATFORM)-<stage>-edge, ...
.PHONY: deploy-network
deploy-network:
	@PLATFORM_NAME=$(PLATFORM) STAGE=$(STAGE) AWS_REGION=$(AWS_REGION) cdk deploy "$(PLATFORM)-$(STAGE)-network" -a "go run ./$(APP_DIR)"

.PHONY: deploy-platform
deploy-platform:
	@PLATFORM_NAME=$(PLATFORM) STAGE=$(STAGE) AWS_REGION=$(AWS_REGION) cdk deploy "$(PLATFORM)-$(STAGE)-platform" -a "go run ./$(APP_DIR)"

.PHONY: deploy-edge
deploy-edge:
	@PLATFORM_NAME=$(PLATFORM) STAGE=$(STAGE) AWS_REGION=$(AWS_REGION) cdk deploy "$(PLATFORM)-$(STAGE)-edge" -a "go run ./$(APP_DIR)"

.PHONY: deploy-data
deploy-data:
	@PLATFORM_NAME=$(PLATFORM) STAGE=$(STAGE) AWS_REGION=$(AWS_REGION) cdk deploy "$(PLATFORM)-$(STAGE)-data" -a "go run ./$(APP_DIR)"

.PHONY: deploy-bastion
deploy-bastion:
	@PLATFORM_NAME=$(PLATFORM) STAGE=$(STAGE) AWS_REGION=$(AWS_REGION) cdk deploy "$(PLATFORM)-$(STAGE)-bastion" -a "go run ./$(APP_DIR)"

.PHONY: destroy
destroy:
	@PLATFORM_NAME=$(PLATFORM) STAGE=$(STAGE) AWS_REGION=$(AWS_REGION) cdk destroy --all -a "go run ./$(APP_DIR)"
