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

__dummy := $(shell [ -e .env ] || touch .env)
include .env
export

# Every go command and golangci-lint of this file builds with -trimpath. Without
# it the build cache keys hold the path of the checkout, so each worktree compiles
# everything again and the shared cache grows by gigabytes per worktree.
# -buildvcs=false: the commit that Go writes into each main package makes all of
# them new for every commit, 50 MB each time, although no code changed.
# Your own GOFLAGS (environment, command line, go env -w) are kept in front.
override GOFLAGS := $(strip $(filter-out -trimpath -buildvcs=%,$(or $(GOFLAGS),$(shell go env GOFLAGS))) -trimpath -buildvcs=false)

DOCKER_COMPOSE = docker compose
HUB_PORT ?= 3000
LOG_DIR := log_files
HUB_LOG_FILE := $(LOG_DIR)/hub-server-$(shell date +%Y-%m-%d).log
HUB_PID_FILE := $(LOG_DIR)/hub-server.pid

.PHONY: test-changed docker-sweep smoke-sessions build build-hub build-waiter build-seed run \
	test test-unit test-integration test-fresh record-histories tool-list pr-rules rules-checker coverage lint lint-linux lint-all lint-install-ci fmt mocks clean \
	css css-watch tailwind \
	docker-up docker-down docker-logs docker-restart docker-build \
	server-hub-up server-hub-down server-hub-bg server-hub-logs server-hub-logs-errors server-hub-logs-clean \
	seed seed-agent unseed-agent \
	e2e e2e-test e2e-fresh e2e-changed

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
TAILWIND_SHA256_linux-arm64 = ffcd0d21dbd7c605dc12743ff0c0b47debc963c86b399674084c1c8f2c96ecad
TAILWIND_SHA256_linux-x64 = e47695cee3f0d90623a91f3939b08bdee610eb5ad99340adff9d4145b284d6cc
TAILWIND_SHA256_linux-arm64-musl = 564dad3028c029b0c69042c66a7a79873ed7289b73fcb7b37973fbf79cb9a32f
TAILWIND_SHA256_linux-x64-musl = bb050edd13f15006d872a9bb1772b908618a8df6806d30bf095cba26a09e640b
TAILWIND_OS = $(shell uname -s | sed 's/Darwin/macos/;s/Linux/linux/')
TAILWIND_ARCH = $(shell uname -m | sed 's/aarch64/arm64/;s/x86_64/x64/')
# Alpine, such as the verify image, has musl; the machine of the CI runners glibc.
TAILWIND_LIBC = $(if $(wildcard /lib/ld-musl-*),-musl,)
TAILWIND_BUILD = $(TAILWIND_OS)-$(TAILWIND_ARCH)$(TAILWIND_LIBC)
TAILWIND_ASSET = tailwindcss-$(TAILWIND_BUILD)

$(TAILWIND):
	@mkdir -p bin
	@curl -fsSL -o $@.tmp https://github.com/tailwindlabs/tailwindcss/releases/download/$(TAILWIND_VERSION)/$(TAILWIND_ASSET)
	@echo "$(TAILWIND_SHA256_$(TAILWIND_BUILD))  $@.tmp" | shasum -a 256 -c - >/dev/null
	@chmod +x $@.tmp && mv $@.tmp $@

tailwind: $(TAILWIND) ## Download the pinned tailwind into bin/

# The result is not in git: as one generated line it conflicted between any two
# branches that change the UI. Every build of the hub makes it again.
css: $(TAILWIND) ## Compile static/css/app.css with the pinned standalone tailwind
	@mkdir -p static/css
	$(TAILWIND) -i $(CSS_INPUT) -o $(CSS_OUTPUT) --minify

css-watch: $(TAILWIND) ## Watch and recompile Tailwind CSS on changes
	@mkdir -p static/css
	$(TAILWIND) -i $(CSS_INPUT) -o $(CSS_OUTPUT) --watch

# ==================== Build ====================

build: build-hub build-waiter build-seed

build-hub: css
	CGO_ENABLED=0 go build $(LDFLAGS) -o $(BINARY_HUB) ./cmd/hub

build-waiter:
	CGO_ENABLED=0 go build $(LDFLAGS) -o $(BINARY_WAITER) ./cmd/waiter

build-iamhero: ## Build the machine CLI (iamhero …) into bin/iamhero, signed when the "iamhero runner" identity exists
	CGO_ENABLED=0 go build -buildvcs=auto $(LDFLAGS) -o bin/iamhero ./cmd/iamhero # its self-update reads the time of the commit
	@# A stable signature keeps macOS disk-access grants across rebuilds
	@# (an ad-hoc binary is a new app to TCC every build; HERO-180).
	@if [ "$$(uname)" = Darwin ] && security find-identity -p codesigning 2>/dev/null | grep -q '"iamhero runner"'; then \
		codesign -f -s "iamhero runner" --identifier dev.iamhero.runner bin/iamhero && echo "signed bin/iamhero (iamhero runner)"; \
	fi

build-seed:
	CGO_ENABLED=0 go build $(LDFLAGS) -o $(BINARY_SEED) ./cmd/seed

build-embed-worker: ## gpu-box embedding worker, linux/amd64 (HERO-104/105)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build $(LDFLAGS) -o bin/iamhero-embed-worker-linux-amd64 ./cmd/embed-worker

build-files-proxy: ## files-proxy for vault machines (HERO-118): linux amd64/arm64, darwin arm64
	for t in linux/amd64 linux/arm64 darwin/arm64; do \
		CGO_ENABLED=0 GOOS=$${t%/*} GOARCH=$${t#*/} go build $(LDFLAGS) -o bin/files-proxy-$${t%/*}-$${t#*/} ./cmd/files-proxy || exit 1; \
	done

run: css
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

# Test containers that were made but never started (the test binary was killed
# in between) are not removed by Docker itself; each one costs its memory.
docker-sweep: ## Remove what killed tests of ours left in Docker
	@scripts/docker-sweep.sh

# Go keeps the result of a package's tests and runs them again only when its
# code, or a file or variable they read, changed. -trimpath (GOFLAGS) lets
# another worktree with the same code use that result too. Go does not see Docker, so
# its version and the test images are passed in a variable the container tests
# read: results from a time without Docker (tests skipped) are not used when
# it is back. pkg/dockertool also reads it as "Docker answered when make began":
# container tests then fail instead of being skipped when it dies on the way.
# TEST_PROGRAMS does the same for the installed programs that tests run, such as git.
# Without -race here: a build with it shares nothing with a plain `go test`, so
# every change would be compiled and kept twice. test-integration has it, and CI
# runs that on main, not on a pull request. By hand:
# make test-changed TESTFLAGS=-race
# testslot lets only a few sessions of one machine test at once (TEST_SLOTS=n, by
# default a quarter of the cores); the others say that they wait. CI does not wait.
# TEST_WITH is a command to run the tests with: by default one MongoDB and one Redis for all
# sessions of the machine, in CI one of each for the run. It begins when Docker was asked:
# a daemon that starts servers answers slowly.
TEST_WITH = scripts/with-test-servers.sh machine
# TEST_CGO is not taken from the environment: -race needs cgo, also when that says 0.
TEST_CGO = 1
TEST_SLOT = go build -o bin/testslot ./scripts/testslot && exec env
GO_TEST = $(TEST_SLOT) TEST_DOCKER="$$(docker version --format '{{.Server.Version}}' 2>/dev/null) $$(docker image ls --no-trunc --format '{{.Repository}}:{{.Tag}}={{.ID}}' 2>/dev/null | grep -E '^(mongo:7|redis:7-alpine|iamhero/verify-browser:|iamhero/agent-go:)' | sort | tr '\n' ' ')" \
	TEST_PROGRAMS="$$(scripts/test-programs.sh)" CGO_ENABLED=$(TEST_CGO) $(TEST_WITH) bin/testslot go test $(TESTFLAGS)

test: docker-sweep
	$(GO_TEST) ./...

test-unit:
	$(GO_TEST) -short ./...

# The length of files, task keys in new comments, a changed MCP tool without its skill. What
# changed is compared with BASE, origin/main when it is empty. It takes seconds.
CODE_RULES := go run ./internal/codelimits/check

rules-checker: ## Build the code-rules checker into OUT, to check another tree: cd <tree> && OUT <base>
	@test -n "$(OUT)" || { echo "rules-checker: OUT=<path> is required"; exit 2; }
	@go build -ldflags '-X main.built=yes' -o "$(OUT)" ./internal/codelimits/check

# The step "Code rules" of ci.yml. That file can be older than the main it tests, this one is not.
pr-rules: ## The quick checks of a pull request that are no tests, against BASE; add a new one here
	@$(CODE_RULES) $(BASE)
	@go vet -tags=integration,night $(NIGHT_PKGS) # they do not run here, but they have to compile

tool-list: ## Write what agents see of each MCP tool to internal/mcpserver/testdata/tools, after a change of a tool
	WRITE_TOOL_LIST=1 go test -count=1 -run '^TestToolList' ./internal/mcpserver

test-changed: ## Check the code rules and run the unit tests of the packages you changed and of those that import them, and the quick tests that read the whole repository; all of them after a change of go.mod that is more than a dependency; internal/runnercli is left to CI when it only imports what changed. The tests with the tag night run when the change touches their folder or a file they name; a change of the task model also runs the two storage tests that fill every field of it
	@$(CODE_RULES) $(BASE)
	@tree="$$(go run ./scripts/testchanged -tree)" && pkgs="$$(go run ./scripts/testchanged $(BASE))" && night="$$(go run ./scripts/testchanged -night $(BASE))" && fields="$$(go run ./scripts/testchanged -fields $(BASE))" || exit 1; \
	status=0; ( $(TEST_SLOT) CGO_ENABLED=$(TEST_CGO) bin/testslot go test $(TESTFLAGS) -short $$tree ) || status=$$?; \
	if [ -n "$$pkgs" ]; then ( $(GO_TEST) -short $$pkgs ) || status=$$?; fi; \
	if [ -n "$$night" ]; then ( $(GO_TEST) -tags=integration,night $$night ) || status=$$?; fi; \
	if [ -n "$$fields" ]; then ( $(GO_TEST) -tags=integration $$fields ) || status=$$?; fi; exit $$status

# The check of a pull request (ci.yml). Without -race: that is a second build of
# everything, and took 25 to 30 minutes. test-integration has it. -ldflags=-w leaves out
# what only a debugger reads: a test program is then a fifth smaller.
# Without cgo, as production is built and as the upgrade check builds; with it when
# TESTFLAGS asks for -race.
test-pr: TEST_CGO = $(if $(filter -race,$(TESTFLAGS)),1,0)
test-pr: docker-sweep ## Run all tests, the integration tests too, of the packages that differ from BASE and of those that import them, and the tests that walk the whole repository; then the browser specs of its changed pages
	@pkgs="$$(go run ./scripts/testchanged -ci $(BASE))" || exit 1; \
	status=0; ( $(GO_TEST) -p 5 -tags=integration -ldflags=-w -debug-actiongraph=bin/test-steps.json $$pkgs ) || status=$$?; \
	go run ./scripts/teststeps bin/test-steps.json || true; exit $$status
	@E2E_WORKERS=$${E2E_WORKERS:-4} BROWSER_TESTS_LIMIT_MIN=$${BROWSER_TESTS_LIMIT_MIN:-15} $(MAKE) --no-print-directory e2e-changed BASE=$(BASE)

# Go's own limit of 10 minutes for a package is too short here: internal/runnercli takes 4 of
# them with -race, and each container it starts takes up to a minute while the disks are busy.
test-integration: docker-sweep
	$(GO_TEST) -race -timeout=20m -tags=integration,night ./...

# Tests of the test servers, of Docker and of whole scripts have the tag night: they run in
# main-tests and not in the check of a pull request, whose packages have 10 s each.
# test-changed runs them when the change touches their folder or a file they name. By hand:
# make test-night PKGS=./scripts
NIGHT_PKGS = $$(grep -rl --include='*_test.go' '^//go:build night' cmd internal pkg scripts | xargs -n1 dirname | sort -u | sed 's|^|./|')
PKGS = $(NIGHT_PKGS)
test-night: docker-sweep ## Run all tests of the packages that have some with the tag night, or of PKGS
	$(GO_TEST) -tags=integration,night $(PKGS)

# Their packages one after another and without -race: the race detector makes a page
# several times slower, so in test-integration its time says nothing.
test-budgets: ## Run the tests with a time budget for a page, in a normal build
	@pkgs="$$(grep -rl --include='*_test.go' 'dockertool\.WithinBudget' cmd internal pkg | xargs -n1 dirname | sort -u | sed 's|^|./|')"; \
	if [ -z "$$pkgs" ]; then echo "no test with a time budget found" >&2; exit 1; fi; \
	$(GO_TEST) -count=1 -p 1 -tags=integration $$pkgs

test-fresh: ## Run every test, nothing from the cache: flaky tests, CI, before a release
	$(MAKE) test-integration TESTFLAGS=-count=1

record-histories: ## Record the missing workflow histories for the replay tests (needs the temporal CLI, takes 2 minutes)
	$(TEST_SLOT) RECORD_HISTORIES=1 bin/testslot go test -count=1 -timeout 10m -run '^TestRecordHistories$$' ./cmd/waiter ./pkg/temporaltest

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

e2e-fresh: ## Browser tests on a clean hub built from this tree, all in Docker. Usage: make e2e-fresh [OPTS="tasks.spec.ts"]
	scripts/browser-tests.sh $(OPTS)

e2e-changed: ## Browser tests of the views and scripts you changed (the "covers" line of each spec), on a clean hub. Usage: make e2e-changed [BASE=origin/main]
	@specs="$$(go run ./scripts/testchanged -specs $(BASE))" || exit 1; \
	if [ -n "$$specs" ]; then scripts/browser-tests.sh $$specs; fi

smoke-sessions: ## Check a hosted Claude session in a browser as a test user (docs/smoke-sessions.md). Usage: make smoke-sessions [HUB=https://iamhero.dev] [OPTS="--headed"]
	@cd $(E2E_DIR) && node smoke/main.mts $(if $(HUB),--hub $(HUB),) $(OPTS)

coverage: ## Show per-package code coverage (excludes views, migrations, and infra-only packages)
	@$(TEST_SLOT) $(TEST_WITH) bin/testslot go test -tags=integration ./internal/... ./pkg/... -cover -count=1 | \
		grep -E "coverage:" | \
		grep -v -E '/views|/migrations|dockertool|fiberzap|/assets|/layouts' | \
		awk '{pkg=$$2; sub(/iamhero\.dev\//, "", pkg); \
		pct="0.0%"; for(i=1;i<=NF;i++){if($$i ~ /%/){pct=$$i; break}}; \
		gsub(/%/, "", pct); if(pct+0==0) next; \
		mark=(pct+0>=85)?"✅":"⚠️ "; \
		printf "%s %-55s %s%%\n", mark, pkg, pct}' | \
		sort -k1,1r

# ==================== Lint & Format ====================

# Each part runs also when one before it found something: a report names everything.
lint:
	@bad=0; \
	$(CODE_RULES) || bad=1; \
	golangci-lint run ./... || bad=1; \
	if [ "$$(go env GOOS)" != linux ]; then $(MAKE) --no-print-directory lint-linux || bad=1; fi; \
	exit $$bad

# The packages with *_linux.go files, as CI sees them: on a Mac the linter skips
# those files, and what is wrong in them came up only on main.
lint-linux:
	GOOS=linux golangci-lint run $$(git ls-files '*_linux.go' '*_linux_test.go' | xargs -n1 dirname | sort -u | sed 's|^|./|')

# The linter of the CI runners (linux/amd64): the release binary, checked by its
# sum and kept in the runner's home, so only the first run after a new version
# downloads it. A new version changes both lines. RUNNER_TEMP is emptied by the
# runner itself.
LINT_VERSION := 2.14.0
LINT_SHA256 := ab90aeb7b066f92a33415b638a50fe5344bbb75a0d32ad30cc248d88f81032ab
LINT_NAME := golangci-lint-$(LINT_VERSION)-linux-amd64
LINT_DIR := $(HOME)/.cache/golangci-lint-bin/$(LINT_VERSION)-$(LINT_SHA256)

lint-install-ci: $(LINT_DIR)/golangci-lint ## CI: keep golangci-lint in a lasting folder and print that folder
	@echo "$(LINT_DIR)"

$(LINT_DIR)/golangci-lint:
	@test -n "$(RUNNER_TEMP)" || { echo "lint-install-ci is for a CI runner: RUNNER_TEMP is not set" >&2; exit 1; }
	@curl -fsSL --retry 3 -o "$(RUNNER_TEMP)/$(LINT_NAME).tar.gz" "https://github.com/golangci/golangci-lint/releases/download/v$(LINT_VERSION)/$(LINT_NAME).tar.gz"
	@echo "$(LINT_SHA256)  $(RUNNER_TEMP)/$(LINT_NAME).tar.gz" | sha256sum -c - >&2
	@tar -xzf "$(RUNNER_TEMP)/$(LINT_NAME).tar.gz" -C "$(RUNNER_TEMP)" "$(LINT_NAME)/golangci-lint"
	@mkdir -p "$(LINT_DIR)"
	@mv "$(RUNNER_TEMP)/$(LINT_NAME)/golangci-lint" "$@"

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
