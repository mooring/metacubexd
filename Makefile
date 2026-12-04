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

.PHONY: help install dev build ui assets server run test check clean distclean install-server uninstall-server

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
	cd $(SERVER_DIR) && CGO_ENABLED=0 $(GO) build -ldflags "-s -w" -buildvcs=false -trimpath -o mxserver-bin .

run: server ## Build and run the Go server (fetches missing assets first)
	@test -f $(SERVER_DIR)/bin/mihomo || $(MAKE) assets
	@test -d $(SERVER_DIR)/ui || $(MAKE) assets
	cd $(SERVER_DIR) && ./mxserver-bin -mihomo ./bin/mihomo

# ------------------------------------------------------- system install

PREFIX    ?= /usr/local
STATE_DIR ?= /var/lib/mihomo-server
DESTDIR   ?=
UNAME_S   := $(shell uname -s)

install-server: server ## Install mxserver system-wide (binaries to $(PREFIX)/bin, UI + geodata + state to $(STATE_DIR), init service)
	@test -f $(SERVER_DIR)/bin/mihomo || $(MAKE) assets
	$(MAKE) ui
	install -d $(DESTDIR)$(PREFIX)/bin $(DESTDIR)$(STATE_DIR)/data $(DESTDIR)$(STATE_DIR)/profiles
	install -m 0755 $(SERVER_DIR)/mxserver-bin $(DESTDIR)$(PREFIX)/bin/mxserver
	install -m 0755 $(SERVER_DIR)/bin/mihomo $(DESTDIR)$(PREFIX)/bin/mihomo
	rm -rf $(DESTDIR)$(STATE_DIR)/ui
	cp -r $(SERVER_DIR)/ui $(DESTDIR)$(STATE_DIR)/ui
	@for f in geoip.metadb geosite.dat; do \
		dst=$(DESTDIR)$(STATE_DIR)/data/$$f; \
		if [ -f "$$dst" ]; then echo "geo: keeping existing $$f"; \
		elif [ -f $(SERVER_DIR)/data/$$f ]; then cp $(SERVER_DIR)/data/$$f "$$dst"; echo "geo: copied $$f from $(SERVER_DIR)/data"; \
		else curl -fsSL "https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@release/$$f" -o "$$dst" && echo "geo: downloaded $$f"; fi; \
	done
	@if [ ! -f $(DESTDIR)$(STATE_DIR)/mxserver.env ]; then \
		umask 077; \
		{ echo "MX_ADDR=:8081"; \
		  echo "CONTROL_TOKEN=$$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n')"; \
		  echo "CLASH_SECRET=$$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n')"; \
		} > $(DESTDIR)$(STATE_DIR)/mxserver.env; \
		echo "env: created $(STATE_DIR)/mxserver.env (0600) - CLASH_SECRET in it is the dashboard password"; \
	else echo "env: keeping existing $(STATE_DIR)/mxserver.env"; fi
	@if [ "$(UNAME_S)" = "Darwin" ]; then \
		env_file=$(DESTDIR)$(STATE_DIR)/mxserver.env; \
		mx_addr=$$(grep '^MX_ADDR=' $$env_file | cut -d= -f2-); \
		ctl_token=$$(grep '^CONTROL_TOKEN=' $$env_file | cut -d= -f2-); \
		clash_secret=$$(grep '^CLASH_SECRET=' $$env_file | cut -d= -f2-); \
		install -d $(DESTDIR)/Library/LaunchDaemons; \
		sed -e "s|__PREFIX__|$(PREFIX)|g" -e "s|__STATE_DIR__|$(STATE_DIR)|g" -e "s|__MX_ADDR__|$$mx_addr|g" -e "s|__CONTROL_TOKEN__|$$ctl_token|g" -e "s|__CLASH_SECRET__|$$clash_secret|g" $(SERVER_DIR)/mxserver.plist > $(DESTDIR)/Library/LaunchDaemons/com.metacubexd.mxserver.plist; \
		chmod 0600 $(DESTDIR)/Library/LaunchDaemons/com.metacubexd.mxserver.plist; \
		if [ -n "$(DESTDIR)" ]; then echo "service: staged launchd plist under $(DESTDIR)/Library/LaunchDaemons (DESTDIR set, nothing loaded)"; \
		else echo "service: launchd plist installed - start with: sudo launchctl bootstrap system /Library/LaunchDaemons/com.metacubexd.mxserver.plist"; \
		echo "         restart: sudo launchctl kickstart -k system/com.metacubexd.mxserver | stop: sudo launchctl bootout system/com.metacubexd.mxserver"; fi; \
	elif [ -n "$(DESTDIR)" ]; then \
		install -d $(DESTDIR)/etc/systemd/system $(DESTDIR)/etc/init.d; \
		install -m 0644 $(SERVER_DIR)/mxserver.service $(DESTDIR)/etc/systemd/system/mxserver.service; \
		install -m 0755 $(SERVER_DIR)/mxserver.openrc $(DESTDIR)/etc/init.d/mxserver; \
		echo "service: staged systemd + OpenRC units under $(DESTDIR)/etc (DESTDIR set, nothing enabled)"; \
	elif [ -d /run/systemd/system ]; then \
		install -m 0644 $(SERVER_DIR)/mxserver.service /etc/systemd/system/mxserver.service; \
		systemctl daemon-reload || true; \
		echo "service: systemd unit installed - enable with: systemctl enable --now mxserver"; \
	elif [ -x /sbin/openrc-run ]; then \
		install -m 0755 $(SERVER_DIR)/mxserver.openrc /etc/init.d/mxserver; \
		echo "service: OpenRC script installed - enable with: rc-update add mxserver default && rc-service mxserver start"; \
	else \
		echo "service: no systemd/OpenRC detected - unit files are in $(SERVER_DIR)/ (mxserver.service, mxserver.openrc)"; \
	fi
	@echo "installed: $(PREFIX)/bin/mxserver, $(PREFIX)/bin/mihomo, UI + state under $(STATE_DIR)"

uninstall-server: ## Remove the system install (binaries, UI, service; keeps $(STATE_DIR) data, profiles and env)
	@if [ -z "$(DESTDIR)" ] && [ "$(UNAME_S)" = "Darwin" ]; then launchctl bootout system/com.metacubexd.mxserver 2>/dev/null || true; fi
	@if [ -z "$(DESTDIR)" ] && [ -d /run/systemd/system ]; then systemctl disable --now mxserver 2>/dev/null || true; fi
	@if [ -z "$(DESTDIR)" ] && [ -x /sbin/openrc-run ]; then rc-service mxserver stop 2>/dev/null || true; rc-update del mxserver default 2>/dev/null || true; fi
	rm -f $(DESTDIR)$(PREFIX)/bin/mxserver $(DESTDIR)$(PREFIX)/bin/mihomo
	rm -rf $(DESTDIR)$(STATE_DIR)/ui
	rm -f $(DESTDIR)/etc/systemd/system/mxserver.service $(DESTDIR)/etc/init.d/mxserver $(DESTDIR)/Library/LaunchDaemons/com.metacubexd.mxserver.plist
	@if [ -z "$(DESTDIR)" ] && [ -d /run/systemd/system ]; then systemctl daemon-reload || true; fi
	@echo "removed binaries, UI and service files; kept $(STATE_DIR)/data, $(STATE_DIR)/profiles and mxserver.env"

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
