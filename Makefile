.PHONY: help build run dev test test-webui test-dev-lifecycle clean docker up down

BIN_DIR       := bin
APP_NAME      := wrongproxy
GO            := go
WEBUI_DIR     := webui
DIST_DIR      := $(WEBUI_DIR)/dist
PORT          ?= 8000

help: ## list targets
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

$(BIN_DIR)/$(APP_NAME): $(shell find cmd internal -name "*.go" 2>/dev/null) go.mod
	$(GO) build -trimpath -ldflags="-s -w" -o $@ ./cmd/$(APP_NAME)

$(DIST_DIR): $(shell find $(WEBUI_DIR)/src -name "*.ts" -o -name "*.tsx" 2>/dev/null) $(WEBUI_DIR)/package.json
	cd $(WEBUI_DIR) && npm install && npm run build

build: $(BIN_DIR)/$(APP_NAME) $(DIST_DIR) ## build backend + frontend

run: build ## build then run
	./$(BIN_DIR)/$(APP_NAME)

dev: ## parallel dev mode (go run + vite)
	@trap 'kill 0' EXIT; \
	( cd $(WEBUI_DIR) && npm run dev ) & \
	$(GO) run ./cmd/$(APP_NAME)

test: ## go tests + webui full build (typecheck via tsc -b inside npm run build)
	$(GO) test ./...
	cd $(WEBUI_DIR) && npm run build

test-webui: ## webui vitest unit suite (33 tests covering extractToolCalls, detectCacheSource, tokenizeJson)
	cd $(WEBUI_DIR) && npm run test -- --run

test-dev-lifecycle: ## real dev.sh lifecycle integration test (Darwin/Linux; binds :8000 + :5173)
	./scripts/test-dev-lifecycle.sh

docker: ## build docker image
	docker build -t wrongproxy:latest .

up: ## docker compose up
	docker compose up -d --build

down: ## docker compose down
	docker compose down

clean: ## remove build artifacts
	rm -rf $(BIN_DIR) $(DIST_DIR)