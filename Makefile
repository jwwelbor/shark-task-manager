.PHONY: help build run test test-bench test-sqld clean install dev lint lint-sqld lint-bench fmt vet test-e2e test-viewer-e2e audit-viewer-vendor shark install-shark check-file-length

# Default target
help:
	@echo "Shark Task Manager - Available commands:"
	@echo "  make install    - Install project dependencies"
	@echo "  make build      - Build the application"
	@echo "  make shark         - Build the Shark CLI tool"
	@echo "  make install-shark - Install Shark CLI (detects existing location or ~/go/bin)"
	@echo "  make run        - Run the application"
	@echo "  make dev        - Run in development mode with auto-reload"
	@echo "  make test       - Run tests"
	@echo "  make test-bench - Run offline E40 benchmark schema contract tests"
	@echo "  make test-sqld  - Run live dual-backend sqld 0.24.32 verification tests"
	@echo "  make lint       - Run linter"
	@echo "  make check-file-length BASELINE=<commit> - Check changed files against the 500-line limit"
	@echo "  make fmt        - Format code"
	@echo "  make vet        - Run go vet"
	@echo "  make clean      - Clean build artifacts"

# Install dependencies
install:
	@echo "Installing dependencies..."
	@export PATH=$$PATH:$$HOME/go/bin && go mod download
	@export PATH=$$PATH:$$HOME/go/bin && go mod tidy

# Build-time variables
BUILD_DATE := $(shell date -u '+%Y-%m-%d')
GIT_COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")
LDFLAGS := -X main.BuildDate=$(BUILD_DATE) -X main.GitCommit=$(GIT_COMMIT)

# Build the application
build:
	@echo "Building application..."
	@export PATH=$$PATH:$$HOME/go/bin && go build -o bin/shark-task-manager ./cmd/server/
	@export PATH=$$PATH:$$HOME/go/bin && go build -ldflags "$(LDFLAGS)" -o bin/shark cmd/shark/main.go

# Build Shark CLI tool
shark:
	@echo "Building Shark CLI..."
	@export PATH=$$PATH:$$HOME/go/bin && go build -ldflags "$(LDFLAGS)" -o bin/shark cmd/shark/main.go
	@echo "Shark CLI built: ./bin/shark"

# Install Shark CLI (finds and updates all installed copies, or defaults to ~/go/bin)
install-shark: shark
	@FOUND=0; \
	for LOC in $$(which -a shark 2>/dev/null | sort -u); do \
		INSTALL_DIR=$$(dirname "$$LOC"); \
		FOUND=1; \
		echo "Updating $$LOC..."; \
		if [ -w "$$INSTALL_DIR" ]; then \
			cp bin/shark "$$LOC"; \
		else \
			echo "Error: Insufficient permissions to write to $$INSTALL_DIR. Please run 'sudo make install-shark' to update '$$LOC'."; \
			exit 1; \
		fi; \
		echo "  Updated."; \
	done; \
	if [ "$$FOUND" = "0" ]; then \
		echo "No existing shark found, installing to ~/go/bin..."; \
		mkdir -p ~/go/bin; \
		cp bin/shark ~/go/bin/shark; \
		echo "Shark CLI installed to ~/go/bin/shark"; \
	fi

# Run the application
run: build
	@echo "Starting Shark Task Manager..."
	@./bin/shark-task-manager

# Development mode (requires air for hot reload)
dev:
	@if ! command -v air > /dev/null; then \
		echo "Installing air for hot reload..."; \
		export PATH=$$PATH:$$HOME/go/bin && go install github.com/air-verse/air@latest; \
	fi
	@export PATH=$$PATH:$$HOME/go/bin && air

CLEAR_DB_ENV := env -u SHARK_DB_BACKEND -u SHARK_DB_URL -u SHARK_DB_AUTH_TOKEN -u SHARK_AUTH_TOKEN -u SHARK_AUTH_TOKEN_FILE -u TURSO_DATABASE_URL -u TURSO_AUTH_TOKEN -u LIBSQL_URL -u LIBSQL_AUTH_TOKEN

# Run tests
# Packages run in parallel by default (Go's default -p=GOMAXPROCS).
# Tests within each package that call t.Parallel() also run concurrently.
# Repository tests that need DB isolation should use test.NewIsolatedTestDB(t)
# instead of the shared test.GetTestDB() singleton.
test:
	@echo "Cleaning test database..."
	@rm -f internal/repository/test-shark-tasks.db*
	@rm -f /tmp/shark-test-tasks.db*
	@echo "Running tests..."
	@export PATH=$$PATH:$$HOME/go/bin && $(CLEAR_DB_ENV) go test -v ./...

# Run offline E40 benchmark schema contract tests (gated behind benchcontracts tag)
test-bench:
	@echo "Running E40 benchmark schema contract tests..."
	@export PATH=$$PATH:$$HOME/go/bin && $(CLEAR_DB_ENV) go test -v -tags=benchcontracts ./tests/contracts/...

# Run live dual-backend sqld 0.24.32 verification tests (no skip fallback)
test-sqld:
	@echo "Resolving sqld binary..."
	@BIN=""; \
	if [ -n "$$SHARK_SQLD_BIN" ]; then \
		if [ -f "$$SHARK_SQLD_BIN" ] && [ -x "$$SHARK_SQLD_BIN" ]; then \
			BIN="$$SHARK_SQLD_BIN"; \
		else \
			echo "Error: SHARK_SQLD_BIN='$$SHARK_SQLD_BIN' is not executable (checked: SHARK_SQLD_BIN, $$HOME/.turso/sqld, PATH)" >&2; \
			exit 1; \
		fi; \
	elif [ -f "$$HOME/.turso/sqld" ] && [ -x "$$HOME/.turso/sqld" ]; then \
		BIN="$$HOME/.turso/sqld"; \
	elif command -v sqld >/dev/null 2>&1; then \
		BIN="$$(command -v sqld)"; \
	else \
		echo "Error: sqld 0.24.32 binary not found (checked: SHARK_SQLD_BIN, $$HOME/.turso/sqld, PATH)" >&2; \
		exit 1; \
	fi; \
	echo "Using sqld: $$BIN"; \
	export PATH=$$PATH:$$HOME/go/bin && \
	$(CLEAR_DB_ENV) SHARK_SQLD_BIN="$$BIN" \
		go test -tags=sqld -v ./internal/db ./tests/contracts -run '^TestSQLD_' -count=1

# Run tests with coverage
test-coverage:
	@echo "Cleaning test database..."
	@rm -f internal/repository/test-shark-tasks.db*
	@rm -f /tmp/shark-test-tasks.db*
	@echo "Running tests with coverage..."
	@export PATH=$$PATH:$$HOME/go/bin && $(CLEAR_DB_ENV) go test -v -coverprofile=coverage.out ./...
	@export PATH=$$PATH:$$HOME/go/bin && go tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report generated: coverage.html"

# Lint code
lint:
	@./scripts/lint-positional-selection.sh
	@if ! command -v golangci-lint > /dev/null; then \
		echo "Installing golangci-lint..."; \
		curl -sSfL https://raw.githubusercontent.com/golangci/golangci-lint/master/install.sh | sh -s -- -b $$(go env GOPATH)/bin v2.9.0; \
	fi
	@export PATH=$$PATH:$$HOME/go/bin && golangci-lint run
	@export PATH=$$PATH:$$HOME/go/bin && golangci-lint run --config=.golangci-limits.yml --whole-files
	@$(MAKE) lint-sqld
	@$(MAKE) lint-bench

lint-sqld:
	@export PATH=$$PATH:$$HOME/go/bin && golangci-lint run --build-tags=sqld ./internal/db/... ./tests/contracts/...
	@export PATH=$$PATH:$$HOME/go/bin && golangci-lint run --build-tags=sqld --config=.golangci-limits.yml --whole-files ./internal/db/... ./tests/contracts/...

lint-bench:
	@export PATH=$$PATH:$$HOME/go/bin && golangci-lint run --build-tags=benchcontracts ./tests/contracts/...
	@export PATH=$$PATH:$$HOME/go/bin && golangci-lint run --build-tags=benchcontracts --config=.golangci-limits.yml --whole-files ./tests/contracts/...

# Format code
fmt:
	@echo "Formatting code..."
	@export PATH=$$PATH:$$HOME/go/bin && go fmt ./...

# Baseline-relative check stays out of lint because it needs an explicit base.
check-file-length:
	@test -n "$(BASELINE)" || (echo "BASELINE is required: make check-file-length BASELINE=<commit>" >&2; exit 2)
	@BASELINE="$(BASELINE)" CANDIDATE="$(if $(CANDIDATE),$(CANDIDATE),WORKTREE)" go run ./scripts/check_file_length.go

# Run go vet
vet:
	@echo "Running go vet..."
	@export PATH=$$PATH:$$HOME/go/bin && go vet ./...

# Run E2E shell tests
test-e2e: shark
	@echo "Running E2E shell tests..."
	@bash test/e2e/test_enhanced_status.sh

# Run Playwright Chromium viewer E2E regression tests (dev-only npm package)
test-viewer-e2e:
	@echo "Building temporary shark and server binaries for viewer E2E..."
	@E2E_BIN_DIR=$$(mktemp -d); \
	trap 'rm -rf "$$E2E_BIN_DIR"' EXIT; \
	export PATH=$$PATH:$$HOME/go/bin; \
	go build -o "$$E2E_BIN_DIR/shark" ./cmd/shark/main.go && \
	go build -o "$$E2E_BIN_DIR/server" ./cmd/server && \
	$(CLEAR_DB_ENV) SHARK_E2E_SHARK_BIN="$$E2E_BIN_DIR/shark" SHARK_E2E_SERVER_BIN="$$E2E_BIN_DIR/server" \
		npx playwright test

# Check JavaScript vendored into the viewer against npm security advisories (needs Node.js and network)
audit-viewer-vendor:
	@node scripts/audit-viewer-vendor.js

# Clean build artifacts
clean:
	@echo "Cleaning..."
	@rm -rf bin/
	@rm -f *.db *.db-shm *.db-wal
	@rm -f internal/repository/*.db internal/repository/*.db-shm internal/repository/*.db-wal
	@rm -f coverage.out coverage.html
	@echo "Clean complete"

# Initialize database
db-init:
	@echo "Database will be initialized on first run"

# Database migrations (placeholder for future use)
db-migrate:
	@echo "Database migrations will be implemented here"
