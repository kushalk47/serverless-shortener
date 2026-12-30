SHELL := /bin/bash
FUNCTIONS := create redirect stats aggregator
DIST := dist
TF ?= $(shell command -v tofu 2>/dev/null || command -v terraform)
ENV ?= dev
TF_DIR := infra

.PHONY: help fmt lint vet test cover build clean tf-fmt tf-init tf-validate tf-plan tf-apply local-up local-down

help: ## list targets
	@grep -E '^[a-zA-Z_-]+:.*##' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "%-14s %s\n", $$1, $$2}'

fmt: ## gofmt the code
	gofmt -w cmd internal

vet: ## go vet
	go vet ./...

lint: vet ## golangci-lint (falls back to go vet only if not installed)
	@if command -v golangci-lint >/dev/null; then golangci-lint run ./...; else echo "golangci-lint not installed, ran go vet only"; fi

test: ## unit tests with the race detector
	go test -race -count=1 ./...

cover: ## coverage summary
	go test -race -count=1 -coverprofile=coverage.out ./... && go tool cover -func=coverage.out | tail -1

build: ## build linux/arm64 Lambda zips into dist/
	@rm -rf $(DIST) && mkdir -p $(DIST)
	@for fn in $(FUNCTIONS); do \
		echo "building $$fn"; \
		mkdir -p $(DIST)/$$fn && \
		CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags lambda.norpc -trimpath -ldflags="-s -w" \
			-o $(DIST)/$$fn/bootstrap ./cmd/$$fn && \
		(cd $(DIST)/$$fn && zip -q -X ../$$fn.zip bootstrap) || exit 1; \
	done
	@ls -l $(DIST)/*.zip

clean: ## remove build output
	rm -rf $(DIST) coverage.out

tf-fmt: ## terraform fmt check
	$(TF) -chdir=$(TF_DIR) fmt -check -recursive

tf-init: ## init without a backend (use for validate); real runs: see infra/backend.tf.example
	$(TF) -chdir=$(TF_DIR) init -backend=false

tf-validate: tf-init ## validate
	$(TF) -chdir=$(TF_DIR) validate

tf-plan: build ## plan for ENV=dev|prod (needs AWS credentials and a configured backend)
	$(TF) -chdir=$(TF_DIR) init
	$(TF) -chdir=$(TF_DIR) plan -var-file=envs/$(ENV).tfvars -var="dist_dir=$(CURDIR)/$(DIST)" -out=tfplan

tf-apply: ## apply a saved plan (CI only after approval)
	$(TF) -chdir=$(TF_DIR) apply tfplan

local-up: ## start LocalStack and create the table and stream
	docker compose -f local/docker-compose.yml up -d

local-down: ## stop LocalStack
	docker compose -f local/docker-compose.yml down -v
