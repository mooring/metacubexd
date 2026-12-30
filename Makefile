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

.PHONY: help check-node install dev build ui assets server run test check clean distclean install-server uninstall-server

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' Makefile | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-14s %s\n", $$1, $$2}'

# ---------------------------------------------------------------- dashboard

# @vite-pwa/nuxt's postinstall (`nuxt prepare`) imports findPackageJSON
# from node:module: Bun does not implement it (oven-sh/bun#23898),
# Node >= 22.14 does. Without Node on PATH, bun install runs the
# postinstall under Bun and fails with a cryptic SyntaxError, so
# check up front and say what to install instead.
check-node:
	@node -e "process.exit(typeof require('node:module').findPackageJSON === 'function' ? 0 : 1)" 2>/dev/null || { \
		echo "error: Node >= 22.14 (24 recommended, see .node-version) is required on PATH." >&2; \
		echo "Bun alone cannot run the UI postinstall (nuxt prepare): it needs" >&2; \
		echo "node:module findPackageJSON, which Bun does not implement." >&2; \
		echo "Fix: run 'mise install' in this repo (pins node + bun + go)," >&2; \
		echo "or install Node 24, then retry." >&2; \
		exit 1; }

install: check-node ## Install workspace dependencies (Bun)
	$(BUN) install

dev: check-node ## Run the dashboard dev server (connect it to an existing mihomo)
	$(BUN) run dev

build: check-node ## Build the dashboard static output (packages/ui/.output/public)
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
	@test -x $(SERVER_DIR)/bin/mihomo && $(SERVER_DIR)/bin/mihomo -v >/dev/null 2>&1 || $(MAKE) assets
	@test -d $(SERVER_DIR)/ui || $(MAKE) assets
	cd $(SERVER_DIR) && ./mxserver-bin -mihomo ./bin/mihomo

# ------------------------------------------------------- system install

PREFIX    ?= /usr/local
STATE_DIR ?= /var/lib/mihomo-server
DESTDIR   ?=
# BSD make (FreeBSD base `make`) and GNU make both parse this:
# shell assignments via !=, no ifeq/$(shell)/$(if) anywhere.
UNAME_S     != uname -s
TARGET_USER != echo "$${SUDO_USER:-$$(id -un)}"
TARGET_UID  != id -u $(TARGET_USER)
TARGET_HOME != eval echo ~$(TARGET_USER)
AGENT_DIR   := $(TARGET_HOME)/Library/LaunchAgents
GRANT_USER  := $(TARGET_USER)
SUDOERS_DIR != if [ "$(UNAME_S)" = "FreeBSD" ]; then echo /usr/local/etc/sudoers.d; else echo /etc/sudoers.d; fi
SUDO        != if [ "$(UNAME_S)" = "Darwin" ] && [ "$$(id -u)" -ne 0 ]; then echo sudo; fi

install-server: server ## Install mxserver system-wide (binaries to $(PREFIX)/bin, UI + geodata + state to $(STATE_DIR), init service)
	@test -n "$(DESTDIR)" || [ "$(UNAME_S)" = "Darwin" ] || [ "$$(id -u)" = "0" ] || { echo "install-server: needs root — run: sudo make install-server (or stage with DESTDIR=<dir>)"; exit 1; }
	@test -x $(SERVER_DIR)/bin/mihomo && $(SERVER_DIR)/bin/mihomo -v >/dev/null 2>&1 || $(MAKE) assets
	@if command -v $(BUN) >/dev/null 2>&1 && [ -d node_modules ]; then $(MAKE) ui; \
	elif [ -f $(SERVER_DIR)/ui/ui-version.txt ]; then echo "ui: bun/deps not ready, keeping existing fork UI"; \
	else echo "ui: bun/deps not ready, fetching prebuilt UI"; $(MAKE) assets; fi
	@if [ -z "$(DESTDIR)" ] && [ "$(UNAME_S)" = "Darwin" ]; then \
		if launchctl print gui/$(TARGET_UID)/com.metacubexd.mxserver >/dev/null 2>&1; then \
			launchctl bootout gui/$(TARGET_UID)/com.metacubexd.mxserver || exit $$?; \
			echo "service: stopped and unloaded the existing launchd agent"; \
		fi; \
	fi
	$(SUDO) install -d $(DESTDIR)$(PREFIX)/bin
	$(SUDO) install -d $(DESTDIR)$(STATE_DIR)/data $(DESTDIR)$(STATE_DIR)/profiles
	@if [ "$(UNAME_S)" = "Darwin" ]; then $(SUDO) chown -R $(TARGET_USER) $(DESTDIR)$(STATE_DIR); fi
	$(SUDO) install -m 0755 $(SERVER_DIR)/mxserver-bin $(DESTDIR)$(PREFIX)/bin/mxserver
	$(SUDO) install -m 0755 $(SERVER_DIR)/bin/mihomo $(DESTDIR)$(PREFIX)/bin/mihomo
	@if [ "$(UNAME_S)" = "Darwin" ]; then \
		$(SUDO) install -m 0755 $(SERVER_DIR)/mxserver-kernel-helper.sh $(DESTDIR)$(PREFIX)/bin/mxserver-kernel-helper; \
		$(SUDO) install -d $(DESTDIR)/Library/PrivilegedHelperTools $(DESTDIR)/etc/sudoers.d; \
		$(SUDO) install -o root -m 0555 $(SERVER_DIR)/mxserver-kernel-helper.sh $(DESTDIR)/Library/PrivilegedHelperTools/mxserver-kernel-helper; \
		sudoers_tmp=$$(mktemp); \
		printf '%s\n' "$(TARGET_USER) ALL=(root) NOPASSWD: /Library/PrivilegedHelperTools/mxserver-kernel-helper start, /Library/PrivilegedHelperTools/mxserver-kernel-helper stop, /Library/PrivilegedHelperTools/mxserver-kernel-helper status, /Library/PrivilegedHelperTools/mxserver-kernel-helper install-kernel v*, /Library/PrivilegedHelperTools/mxserver-kernel-helper rollback-kernel" > $$sudoers_tmp; \
		if command -v visudo >/dev/null 2>&1; then visudo -cf $$sudoers_tmp >/dev/null || { rm -f $$sudoers_tmp; echo "install-server: the sudoers spec failed the visudo check - not installed"; exit 1; }; fi; \
		$(SUDO) install -o root -m 0440 $$sudoers_tmp $(DESTDIR)/etc/sudoers.d/mxserver; \
		rm -f $$sudoers_tmp; \
		echo "root helper: installed /Library/PrivilegedHelperTools/mxserver-kernel-helper and /etc/sudoers.d/mxserver"; \
		echo "             (passwordless sudo for user $(TARGET_USER), exactly: mxserver-kernel-helper start|stop|status|install-kernel|rollback-kernel - nothing else)"; \
	fi
	@if [ "$(UNAME_S)" = "Linux" ] || [ "$(UNAME_S)" = "FreeBSD" ]; then \
		$(SUDO) install -m 0755 $(SERVER_DIR)/mxserver-kernel-helper.sh $(DESTDIR)$(PREFIX)/bin/mxserver-kernel-helper; \
		$(SUDO) install -d $(DESTDIR)/usr/local/libexec $(DESTDIR)$(SUDOERS_DIR); \
		$(SUDO) install -o root -m 0555 $(SERVER_DIR)/mxserver-kernel-helper.sh $(DESTDIR)/usr/local/libexec/mxserver-kernel-helper; \
		sudoers_tmp=$$(mktemp); \
		printf '%s\n' "$(GRANT_USER) ALL=(root) NOPASSWD: /usr/local/libexec/mxserver-kernel-helper start, /usr/local/libexec/mxserver-kernel-helper stop, /usr/local/libexec/mxserver-kernel-helper status, /usr/local/libexec/mxserver-kernel-helper install-kernel v*, /usr/local/libexec/mxserver-kernel-helper rollback-kernel" > $$sudoers_tmp; \
		if command -v visudo >/dev/null 2>&1; then visudo -cf $$sudoers_tmp >/dev/null || { rm -f $$sudoers_tmp; echo "install-server: the sudoers spec failed the visudo check - not installed"; exit 1; }; fi; \
		$(SUDO) install -o root -m 0440 $$sudoers_tmp $(DESTDIR)$(SUDOERS_DIR)/mxserver; \
		rm -f $$sudoers_tmp; \
		echo "root helper: installed /usr/local/libexec/mxserver-kernel-helper and $(SUDOERS_DIR)/mxserver"; \
		echo "             (passwordless sudo for user $(GRANT_USER), exactly: mxserver-kernel-helper start|stop|status|install-kernel|rollback-kernel - nothing else; for user-level --user services)"; \
	fi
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
		install -d $(DESTDIR)$(AGENT_DIR); \
		sed -e "s|__PREFIX__|$(PREFIX)|g" -e "s|__STATE_DIR__|$(STATE_DIR)|g" -e "s|__MX_ADDR__|$$mx_addr|g" -e "s|__CONTROL_TOKEN__|$$ctl_token|g" -e "s|__CLASH_SECRET__|$$clash_secret|g" $(SERVER_DIR)/mxserver.plist > $(DESTDIR)$(AGENT_DIR)/com.metacubexd.mxserver.plist; \
		chmod 0600 $(DESTDIR)$(AGENT_DIR)/com.metacubexd.mxserver.plist; \
		if [ "$$(id -u)" = "0" ]; then chown $(TARGET_USER) $(DESTDIR)$(AGENT_DIR)/com.metacubexd.mxserver.plist; fi; \
		$(SUDO) chown -R $(TARGET_USER) $(DESTDIR)$(STATE_DIR); \
		if [ -n "$(DESTDIR)" ]; then echo "service: staged launchd agent plist under $(DESTDIR)$(AGENT_DIR) (DESTDIR set, nothing loaded)"; \
		else launchctl bootstrap gui/$(TARGET_UID) "$(AGENT_DIR)/com.metacubexd.mxserver.plist" || exit $$?; \
		echo "service: launchd agent installed and loaded for user $(TARGET_USER)"; \
		echo "         restart: launchctl kickstart -k gui/$(TARGET_UID)/com.metacubexd.mxserver | stop: launchctl bootout gui/$(TARGET_UID)/com.metacubexd.mxserver"; fi; \
	elif [ -n "$(DESTDIR)" ]; then \
		install -d $(DESTDIR)/etc/systemd/system $(DESTDIR)/etc/init.d $(DESTDIR)/usr/local/etc/rc.d; \
		install -m 0644 $(SERVER_DIR)/mxserver.service $(DESTDIR)/etc/systemd/system/mxserver.service; \
		install -m 0755 $(SERVER_DIR)/mxserver.openrc $(DESTDIR)/etc/init.d/mxserver; \
		install -m 0755 $(SERVER_DIR)/mxserver.rc $(DESTDIR)/usr/local/etc/rc.d/mxserver; \
		echo "service: staged systemd + OpenRC units under $(DESTDIR)/etc (DESTDIR set, nothing enabled)"; \
	elif [ -d /run/systemd/system ]; then \
		install -m 0644 $(SERVER_DIR)/mxserver.service /etc/systemd/system/mxserver.service; \
		systemctl daemon-reload || true; \
		echo "service: systemd unit installed - enable with: systemctl enable --now mxserver"; \
	elif [ "$(UNAME_S)" = "FreeBSD" ]; then \
		install -d /usr/local/etc/rc.d; \
		install -m 0755 $(SERVER_DIR)/mxserver.rc /usr/local/etc/rc.d/mxserver; \
		echo "service: rc.d script installed - enable with: sysrc mxserver_enable=YES && service mxserver start"; \
	elif [ -x /sbin/openrc-run ]; then \
		install -m 0755 $(SERVER_DIR)/mxserver.openrc /etc/init.d/mxserver; \
		echo "service: OpenRC script installed - enable with: rc-update add mxserver default && rc-service mxserver start"; \
	else \
		echo "service: no systemd/OpenRC detected - unit files are in $(SERVER_DIR)/ (mxserver.service, mxserver.openrc)"; \
	fi
	@echo "installed: $(PREFIX)/bin/mxserver, $(PREFIX)/bin/mihomo, UI + state under $(STATE_DIR)"

uninstall-server: ## Remove the system install (binaries, UI, service; keeps $(STATE_DIR) data, profiles and env)
	@test -n "$(DESTDIR)" || [ "$(UNAME_S)" = "Darwin" ] || [ "$$(id -u)" = "0" ] || { echo "uninstall-server: needs root — run: sudo make uninstall-server (or stage with DESTDIR=<dir>)"; exit 1; }
	@if [ -z "$(DESTDIR)" ] && [ "$(UNAME_S)" = "Darwin" ]; then launchctl bootout gui/$(TARGET_UID)/com.metacubexd.mxserver 2>/dev/null || true; fi
	@if [ -z "$(DESTDIR)" ] && [ -d /run/systemd/system ]; then systemctl disable --now mxserver 2>/dev/null || true; fi
	@if [ -z "$(DESTDIR)" ] && [ -x /sbin/openrc-run ]; then rc-service mxserver stop 2>/dev/null || true; rc-update del mxserver default 2>/dev/null || true; fi
	$(SUDO) rm -f $(DESTDIR)$(PREFIX)/bin/mxserver $(DESTDIR)$(PREFIX)/bin/mihomo
	@if [ "$(UNAME_S)" = "Darwin" ]; then $(SUDO) rm -f $(DESTDIR)/Library/PrivilegedHelperTools/mxserver-kernel-helper $(DESTDIR)$(SUDOERS_DIR)/mxserver $(DESTDIR)$(PREFIX)/bin/mxserver-kernel-helper; fi
	@if [ "$(UNAME_S)" = "Linux" ] || [ "$(UNAME_S)" = "FreeBSD" ]; then $(SUDO) rm -f $(DESTDIR)/usr/local/libexec/mxserver-kernel-helper $(DESTDIR)$(SUDOERS_DIR)/mxserver $(DESTDIR)$(PREFIX)/bin/mxserver-kernel-helper; fi
	rm -rf $(DESTDIR)$(STATE_DIR)/ui
	rm -f $(DESTDIR)/etc/systemd/system/mxserver.service $(DESTDIR)/etc/init.d/mxserver $(DESTDIR)$(AGENT_DIR)/com.metacubexd.mxserver.plist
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
