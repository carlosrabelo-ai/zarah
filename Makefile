MAKEFLAGS += --no-print-directory

.DEFAULT_GOAL := help

.PHONY: build build-linux clean deploy fmt help install install-system lint package quality test uninstall uninstall-system

BINARY_NAME := zarah

export BINARY_NAME

help: ## Show available targets
	@echo "zarah - Available targets"
	@echo ""
	@grep -hE '^[a-zA-Z_-]+:.*## ' $(MAKEFILE_LIST) \
		| sort \
		| awk 'BEGIN {FS = ":.*## "} {printf "  %-18s %s\n", $$1, $$2}'

build: ## Debug build into target/debug/
	@./.make/build.sh

build-linux: ## Release build for Linux into target/release/
	@./.make/build-linux.sh

test: ## Run tests
	@./.make/test.sh

lint: ## Run linter
	@go vet ./...

fmt: ## Format code
	@go fmt ./...

quality: fmt lint test ## Run all quality checks

clean: ## Remove build artifacts
	@./.make/clean.sh

deploy: ## Deploy or upgrade zarah-server .deb to HOST=<ip>
	@HOST="$(HOST)" SSH_USER="$(SSH_USER)" SSH_PORT="$(SSH_PORT)" SSH_OPTS="$(SSH_OPTS)" BUILD="$(BUILD)" DEB="$(DEB)" LISTEN="$(LISTEN)" WEB="$(WEB)" DRY_RUN="$(DRY_RUN)" ./.make/deploy.sh

install: ## Install to ~/.local/bin (requires prior make build-linux)
	@./.make/install.sh

uninstall: ## Remove from ~/.local/bin (sudo only if needed)
	@./.make/uninstall.sh

package: ## Build .deb packages (zarah and zarah-server) into dist/ (requires prior make build-linux)
	@./.make/package.sh

install-system: ## Install the .deb system-wide (requires prior make package)
	@./.make/install-system.sh

uninstall-system: ## Remove the system-wide .deb package
	@./.make/uninstall-system.sh
