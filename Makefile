# metacubexd — one Makefile for the whole repo.
#
# Two halves:
#   * the dashboard (Bun workspace: packages/ui, packages/agent, ...)
#   * mihomo-server/ — the Go control server that serves the built UI
#
# Typical first run on a server:
#   make run        # fetch assets, build the Go server, start it
# Or with a UI built from this source tree instead of the prebuilt one:
#   make ui         # bun build -> mihomo-server/ui
#   make run

BUN ?= bun
GO  ?= go
SERVER_DIR := mihomo-server

.PHONY: help install dev build ui assets server run test check clean distclean

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-14s %s\n", $$1, $$2}'

# ---------------------------------------------------------------- dashboard

install: ## Install workspace dependencies (Bun)
	$(BUN) install

dev: ## Run the dashboard dev server (connect it to an existing mihomo)
	$(BUN) run dev

build: ## Build the dashboard static output (packages/ui/.output/public)
	$(BUN) run build:ui

ui: build ## Build the dashboard and install it as the Go server's UI
	rm -rf $(SERVER_DIR)/ui
	cp -r packages/ui/.output/public $(SERVER_DIR)/ui
	@echo "UI installed into $(SERVER_DIR)/ui"

# -------------------------------------------------------------- Go server

assets: ## Download runtime assets for the Go server (mihomo binary + prebuilt UI)
	cd $(SERVER_DIR) && ./fetch-assets.sh

server: ## Build the Go control server binary
	cd $(SERVER_DIR) && CGO_ENABLED=0 $(GO) build -trimpath -o mxserver-bin .

run: server ## Build and run the Go server (fetches missing assets first)
	@test -f $(SERVER_DIR)/bin/mihomo || $(MAKE) assets
	@test -d $(SERVER_DIR)/ui || $(MAKE) assets
	cd $(SERVER_DIR) && ./mxserver-bin -mihomo ./bin/mihomo

# ------------------------------------------------------------------ checks

test: ## Run the package test suites (config-editor, agent, UI unit)
	$(BUN) run --filter @metacubexd/config-editor test
	$(BUN) run --filter @metacubexd/agent test
	$(BUN) run --filter @metacubexd/ui test:unit

check: ## Typecheck and lint every workspace package
	$(BUN) run typecheck
	$(BUN) run lint

# ------------------------------------------------------------------ cleanup

clean: ## Remove build outputs (keeps dependencies and server assets)
	rm -rf .output packages/ui/.output $(SERVER_DIR)/mxserver-bin $(SERVER_DIR)/data

distclean: clean ## Remove everything generated, incl. node_modules and server assets
	rm -rf node_modules packages/*/node_modules $(SERVER_DIR)/ui $(SERVER_DIR)/bin
