BINARY_HUB = bin/hub
BINARY_WAITER = bin/waiter
BINARY_SEED = bin/seed

GIT_BRANCH = $(shell git symbolic-ref --short HEAD 2>/dev/null || echo unknown)
GIT_COMMIT = $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_DATE = $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")

LDFLAGS = -ldflags "-s -w \
	-X iamhero.dev/pkg/version.GitBranch=$(GIT_BRANCH) \
	-X iamhero.dev/pkg/version.GitCommit=$(GIT_COMMIT) \
	-X iamhero.dev/pkg/version.BuildDate=$(BUILD_DATE)"

__dummy := $(shell touch .env)
include .env
export

DOCKER_COMPOSE = docker compose
HUB_PORT ?= 3000
LOG_DIR := log_files
HUB_LOG_FILE := $(LOG_DIR)/hub-server-$(shell date +%Y-%m-%d).log
HUB_PID_FILE := $(LOG_DIR)/hub-server.pid

.PHONY: build build-hub build-waiter build-seed run \
	test test-unit test-integration coverage lint lint-all fmt mocks clean \
	css css-check css-watch \
	docker-up docker-down docker-logs docker-restart docker-build \
	server-hub-up server-hub-down server-hub-bg server-hub-logs server-hub-logs-errors server-hub-logs-clean \
	seed seed-agent unseed-agent \
	e2e e2e-test

# ==================== CSS ====================

CSS_INPUT = internal/apps/assets/css/app.css
CSS_OUTPUT = static/css/app.css

# One tailwind for everyone: the official standalone binary, pinned by version
# and checksum — the same one the runner's verify image uses
# (deploy/runner-images/verify-go). Homebrew's tailwindcss builds a different
# preflight, so the two kept rewriting app.css (HERO-282).
TAILWIND_VERSION = v4.3.5
TAILWIND = bin/tailwindcss-$(TAILWIND_VERSION)
TAILWIND_SHA256_macos-arm64 = f3f4f5d1727e2b693b8f1c9a1492b5dd87008c86ea286bee1589cb458e6235fc
TAILWIND_SHA256_macos-x64 = a63702686a3ed048b3135d84a73be49ea9d47f880c9b20e54b3ef60934ad8cdf
TAILWIND_SHA256_linux-arm64 = 564dad3028c029b0c69042c66a7a79873ed7289b73fcb7b37973fbf79cb9a32f
TAILWIND_SHA256_linux-x64 = bb050edd13f15006d872a9bb1772b908618a8df6806d30bf095cba26a09e640b
TAILWIND_OS = $(shell uname -s | sed 's/Darwin/macos/;s/Linux/linux/')
TAILWIND_ARCH = $(shell uname -m | sed 's/aarch64/arm64/;s/x86_64/x64/')
TAILWIND_ASSET = tailwindcss-$(TAILWIND_OS)-$(TAILWIND_ARCH)$(if $(filter linux,$(TAILWIND_OS)),-musl,)

$(TAILWIND):
	@mkdir -p bin
	@curl -fsSL -o $@.tmp https://github.com/tailwindlabs/tailwindcss/releases/download/$(TAILWIND_VERSION)/$(TAILWIND_ASSET)
	@echo "$(TAILWIND_SHA256_$(TAILWIND_OS)-$(TAILWIND_ARCH))  $@.tmp" | shasum -a 256 -c - >/dev/null
	@chmod +x $@.tmp && mv $@.tmp $@

css: $(TAILWIND) ## Compile Tailwind CSS with the pinned standalone tailwind
	@mkdir -p static/css
	$(TAILWIND) -i $(CSS_INPUT) -o $(CSS_OUTPUT) --minify

css-check: $(TAILWIND) ## Fail when static/css/app.css is not rebuilt from the sources (HERO-279: a CSS fix never reached prod)
	@$(TAILWIND) -i $(CSS_INPUT) -o $(CSS_OUTPUT) --minify >/dev/null 2>&1
	@git diff --quiet -- $(CSS_OUTPUT) || { echo "==> static/css/app.css was stale: rebuilt it, commit it and deploy again"; exit 1; }

css-watch: $(TAILWIND) ## Watch and recompile Tailwind CSS on changes
	@mkdir -p static/css
	$(TAILWIND) -i $(CSS_INPUT) -o $(CSS_OUTPUT) --watch

# ==================== Build ====================

build: build-hub build-waiter build-seed

build-hub:
	CGO_ENABLED=0 go build $(LDFLAGS) -o $(BINARY_HUB) ./cmd/hub

build-waiter:
	CGO_ENABLED=0 go build $(LDFLAGS) -o $(BINARY_WAITER) ./cmd/waiter

build-iamhero: ## Build the machine CLI (iamhero runner …) into bin/iamhero, signed when the "iamhero runner" identity exists
	CGO_ENABLED=0 go build $(LDFLAGS) -o bin/iamhero ./cmd/iamhero
	@# A stable signature keeps macOS disk-access grants across rebuilds
	@# (an ad-hoc binary is a new app to TCC every build; HERO-180).
	@if [ "$$(uname)" = Darwin ] && security find-identity -p codesigning 2>/dev/null | grep -q '"iamhero runner"'; then \
		codesign -f -s "iamhero runner" --identifier dev.iamhero.runner bin/iamhero && echo "signed bin/iamhero (iamhero runner)"; \
	fi

build-seed:
	CGO_ENABLED=0 go build $(LDFLAGS) -o $(BINARY_SEED) ./cmd/seed

build-embed-worker: ## gpu0 embedding worker, linux/amd64 (HERO-104/105)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build $(LDFLAGS) -o bin/iamhero-embed-worker-linux-amd64 ./cmd/embed-worker

build-files-proxy: ## files-proxy for vault machines (HERO-118): linux amd64/arm64, darwin arm64
	for t in linux/amd64 linux/arm64 darwin/arm64; do \
		CGO_ENABLED=0 GOOS=$${t%/*} GOARCH=$${t#*/} go build $(LDFLAGS) -o bin/files-proxy-$${t%/*}-$${t#*/} ./cmd/files-proxy || exit 1; \
	done

run:
	go run $(LDFLAGS) ./cmd/hub

run-waiter:
	CGO_ENABLED=0 go run $(LDFLAGS) ./cmd/waiter

seed: build-seed ## Seed database
	./$(BINARY_SEED)

seed-agent: ## Fake agent session on a LOCAL dev task, for UI checks: make seed-agent TASK=HERO-1
	go run ./cmd/seedagent -task $(TASK)

unseed-agent: ## Remove what seed-agent inserted: make unseed-agent TASK=HERO-1
	go run ./cmd/seedagent -task $(TASK) -remove

# ==================== Docker ====================

docker-up: ## Start development services (MongoDB, Redis, Temporal)
	$(DOCKER_COMPOSE) up -d
	@echo "Development services started"
	@echo "  MongoDB:     mongodb://localhost:27117"
	@echo "  Redis:       redis://localhost:6389"
	@echo "  Temporal:    localhost:7243"
	@echo "  Temporal UI: http://localhost:8090"

docker-down: ## Stop development services
	$(DOCKER_COMPOSE) down

docker-logs: ## View logs from development services
	$(DOCKER_COMPOSE) logs -f

docker-restart: docker-down docker-up ## Restart development services

docker-build: ## Build Docker images
	$(DOCKER_COMPOSE) build

# ==================== Hub Server Management ====================

$(LOG_DIR):
	@mkdir -p $(LOG_DIR)

server-hub-down: ## Stop hub server
	@echo "Stopping hub server on port $(HUB_PORT)..."
	@-lsof -ti:$(HUB_PORT) | xargs kill -9 2>/dev/null || true
	@-[ -f $(HUB_PID_FILE) ] && kill -9 $$(cat $(HUB_PID_FILE)) 2>/dev/null || true
	@-rm -f $(HUB_PID_FILE)
	@echo "Hub server stopped"

server-hub-up: server-hub-down $(LOG_DIR) build-hub ## Start hub server (foreground)
	@echo "Starting hub server on port $(HUB_PORT)..."
ifndef SKIP_DOCKER
	@docker info > /dev/null 2>&1 || (echo "Docker is not running. Use: make server-hub-up SKIP_DOCKER=1" && exit 1)
	@$(MAKE) docker-up
	@sleep 2
endif
	@echo "Logs: $(HUB_LOG_FILE)"
	@APP_PORT=$(HUB_PORT) ./$(BINARY_HUB) 2>&1 | tee $(HUB_LOG_FILE)

server-hub-bg: server-hub-down $(LOG_DIR) build-hub ## Start hub server (background)
	@echo "Starting hub server in background on port $(HUB_PORT)..."
ifndef SKIP_DOCKER
	@docker info > /dev/null 2>&1 || (echo "Docker is not running. Use: make server-hub-bg SKIP_DOCKER=1" && exit 1)
	@$(MAKE) docker-up
	@sleep 2
endif
	@echo "Logs: $(HUB_LOG_FILE)"
	@APP_PORT=$(HUB_PORT) ./$(BINARY_HUB) > $(HUB_LOG_FILE) 2>&1 & echo $$! > $(HUB_PID_FILE)
	@echo "PID: $$(cat $(HUB_PID_FILE))"
	@echo "Use 'make server-hub-down' to stop"
	@echo "Use 'make server-hub-logs' to tail logs"

server-hub-logs: ## View hub server logs
	@tail -f $(HUB_LOG_FILE)

server-hub-logs-errors: ## Show errors from hub server logs
	@grep -i "error\|fatal\|panic" $(HUB_LOG_FILE) | tail -50

server-hub-logs-clean: ## Clean old hub server logs (7+ days)
	@find $(LOG_DIR) -name "hub-server-*.log" -mtime +7 -delete
	@echo "Done"

# ==================== Test ====================

test: test-hook
	CGO_ENABLED=1 go test ./... -race -count=1

test-hook: ## Tests of the Claude Code hook scripts (python3, standard library)
	python3 -m unittest discover -s scripts/claude-hook

test-unit:
	CGO_ENABLED=1 go test -short ./... -race -count=1

test-integration:
	CGO_ENABLED=1 go test -tags=integration ./... -race -count=1

E2E_DIR := tests/playwright
E2E_READY_TIMEOUT := 15

e2e: ## Run Playwright tests (server must be running). Usage: make e2e [SPEC=tasks.spec.ts] [OPTS="--headed"]
	cd $(E2E_DIR) && npx playwright test $(if $(SPEC),tests/$(SPEC),) $(OPTS)

e2e-test: server-hub-bg ## Start server, run Playwright tests, stop server. Usage: make e2e-test [SPEC=tasks.spec.ts] [OPTS="--headed"]
	@echo "==> Waiting for hub (max $(E2E_READY_TIMEOUT)s)..."
	@for i in $$(seq 1 $(E2E_READY_TIMEOUT)); do \
		curl -sf http://localhost:$(HUB_PORT)/healthz > /dev/null 2>&1 && break; \
		[ $$i -eq $(E2E_READY_TIMEOUT) ] && echo "Hub failed to start" && $(MAKE) server-hub-down && exit 1; \
		sleep 1; \
	done
	@echo "==> Hub ready, running Playwright..."
	@cd $(E2E_DIR) && npx playwright test $(if $(SPEC),tests/$(SPEC),) $(OPTS); \
		E2E_EXIT=$$?; \
		cd $(CURDIR) && $(MAKE) server-hub-down; \
		exit $$E2E_EXIT

coverage: ## Show per-package code coverage (excludes views, migrations, and infra-only packages)
	@go test -tags=integration ./internal/... ./pkg/... -cover -count=1 2>&1 | \
		grep -E "coverage:" | \
		grep -v -E '/views|/migrations|dockertool|fiberzap|/assets|/layouts' | \
		awk '{pkg=$$2; sub(/iamhero\.dev\//, "", pkg); \
		pct="0.0%"; for(i=1;i<=NF;i++){if($$i ~ /%/){pct=$$i; break}}; \
		gsub(/%/, "", pct); if(pct+0==0) next; \
		mark=(pct+0>=85)?"✅":"⚠️ "; \
		printf "%s %-55s %s%%\n", mark, pkg, pct}' | \
		sort -k1,1r

# ==================== Lint & Format ====================

lint:
	golangci-lint run ./...

lint-all:
	golangci-lint run --enable-all ./...

fmt:
	gofumpt -l -w .

mocks:
	mockery

# ==================== Cleanup ====================

clean:
	rm -rf bin/ log_files/

# Optional machine-local targets, kept out of this file.
-include Makefile.local
