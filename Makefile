.PHONY: sdk-generate sdk-generate-go sdk-generate-dart sdk-clean localcert localcert-check localcert-install help build build-all uninstall-all uninstall-gui build-daemon build-cli build-voice build-gui build-gui-dist test test-verbose test-cover test-race test-record test-efficacy bench bench-all daemon daemon-debug devbuild status clean lint lint-context fmt fmt-check fmt-gui fmt-check-gui vet mod-tidy deps deps-go deps-llama deps-llama-check update-deps install install-cli install-desktop meept-voice-install setup hooks build-linux build-darwin build-cross docs-serve docs-build docs-generate docs-check menubar menubar-clean menubar-install menubar-xcode menubar-install-app gui-deps gui-clean gui-web gui-web-run gui-dev-server webui graphs graphs-check compare-prep config-bootstrap dev-key gui-connect-setup gui-connect-check sync-config
	@echo "  localcert        Generate trusted SSL cert for localhost (requires mkcert)"
	@echo "  localcert-install Install mkcert and local CA (one-time setup)"

help:
	@echo "Usage: make [target]"
	@echo ""
	@echo "Setup:"
	@echo "  setup            Create ~/.meept directory and default config"
	@echo "  hooks            Install git hooks (pre-commit lint)"
	@echo "  deps             Download Go dependencies"
	@echo ""
	@echo "Build:"
	@echo "  build            Build all binaries (daemon + CLI + gendoc + lite)"
	@echo "  build-daemon     Build only the daemon binary"
	@echo "  build-cli        Build only the CLI binary"
	@echo "  build-gendoc     Build only the documentation generator"
	@echo "  build-gui        Build Flutter GUI desktop (keyless; auto-pairs from local dev_key)"
	@echo "  build-gui-dist   Build Flutter GUI with NO embedded dev key (distribution; first-run pairing)"
	@echo "  check-gui-install-hygiene  Guard that install/package paths never embed the dev key"
	@echo "  build-release    Build with version info from git"
	@echo "  menubar          Build macOS menubar app (Swift, binary)"
	@echo "  menubar-xcode    Build macOS menubar app (Xcode, .app bundle)"
	@echo "  menubar          Build menubar app (SPM binary)"
	@echo "  menubar-app      Create .app bundle from menubar binary"
	@echo "  menubar-install  Install menubar binary to ~/Applications"
	@echo "  menubar-install-app-bundle  Install .app bundle to ~/Applications"
	@echo "  menubar-app          Build menubar as .app bundle"
	@echo "  menubar-install-app-bundle  Install menubar .app to ~/Applications"
	@echo "  install          Install everything (build + bin + config + GUI + menubar)"
	@echo "  install-cli      Headless install: binaries + config (no Flutter needed)"
	@echo "  install-desktop  Install GUI + menubar apps (built first)"
	@echo "  install-package  Stage bin + web payload under DESTDIR= for packaging"
	@echo "  meept-voice-install  Install only the meept-voice child binary (no build)"
	@echo ""
	@echo "Install destinations (override on the command line):"
	@echo "  PREFIX=...       Derive BINDIR=$(PREFIX)/bin, WEBDIR=$(PREFIX)/share/meept/web"
	@echo "  BINDIR=...       Binary dir (default: GOPATH/bin, or PREFIX/bin)"
	@echo "  APPSDIR=...      macOS app bundle dir (default: ~/Applications, never PREFIX-derived)"
	@echo "  DESTDIR=...      Staging root for packaging; empty = write destinations directly"
	@echo ""
	@echo "Testing:"
	@echo "  test             Run tests (short mode)"
	@echo "  test-multiuser   Run multiuser cluster-pooling integration tests (race, 10x)"
	@echo "  totem-status     Show totem test-cluster state (users, heartbeats, peers)"
	@echo "  totem-start      Start daemons on totem1/2/3"
	@echo "  totem-stop       Stop daemons on totem1/2/3"
	@echo "  test-verbose     Run tests with verbose output"
	@echo "  test-cover       Run tests with coverage report"
	@echo "  test-race        Run tests with race detector"
	@echo "  bench            Run benchmarks"
	@echo ""
	@echo "Development:"
	@echo "  lint             Run golangci-lint + gosec + the mutexio analyzer"
	@echo "  fmt              Format the Go tree (gofmt -w)"
	@echo "  fmt-check        Verify the Go tree is gofmt-formatted (CI + lint-ci)"
	@echo "  vet              Run go vet"
	@echo "  graphs           Regenerate connectivity graphs (bus/RPC/HTTP/WS)"
	@echo "  graphs-check     Verify connectivity graphs are fresh (CI: code-quality.yml generated-artifacts)"
	@echo "  orphan-check     Ratchet: fail on NEW orphan bus topics vs scripts/orphan-baseline.txt"
	@echo "  compare-prep     Clone competitor repos into TMPDIR/meept-compare"
	@echo "  mod-tidy         Tidy go modules"
	@echo "  clean            Remove build artifacts"
	@echo "  menubar-clean    Remove menubar build artifacts"
	@echo "  gui-deps         Install Flutter/CocoaPods dependencies (macOS)"
	@echo "  gui-web          Build Flutter web app (release)"
	@echo "  gui-web-run      Run Flutter web dev server with hot reload (Chrome)"
	@echo "  webui            Alias for gui-web-run - run Flutter web dev server (Chrome)"
	@echo "  gui-dev-server   Run Flutter web dev server (web-server backend)"
	@echo "  fmt-gui          Format the Flutter/Dart tree (dart format)"
	@echo "  fmt-check-gui    Verify the Flutter/Dart tree is formatted (CI + pre-commit)"
	@echo "  flutter-analyze  Run flutter analyze --no-pub (CI gate: warnings/infos fail)"
	@echo "  localcert        Generate trusted SSL cert for localhost (requires mkcert)"
	@echo "  localcert-install Install mkcert and local CA (one-time setup)"
	@echo ""
	@echo "Comparison:"
	@echo "  compare-prep     Clone competitor repos into TMPDIR/meept-compare"
	@echo ""
	@echo "Dependencies:"
	@echo "  deps             Download Go modules + check the llama.cpp build floor"
	@echo "  deps-llama-check Verify llama.cpp >= b$(LLAMA_CPP_MIN_BUILD) (LFM2.5 tool-call floor)"
	@echo "  deps-llama       Build/install llama.cpp into $(LLAMA_CPP_PREFIX) (idempotent)"
	@echo "  deps-models      Download model weights (prompts: path + basic/full set)"
	@echo "  deps-models-status  Report which catalog models are present/missing"
	@echo "  deps-mlx         Install mlx-lm into $(MEEPT_DEPS)/mlx-venv (Apple Silicon)"
	@echo "  deps-llama-swap-check Verify llama-swap >= v$(LLAMA_SWAP_MIN_RELEASE) (optional; warn-and-skip)"
	@echo ""
	@echo "Daemon:"
	@echo "  daemon           Build and run daemon (foreground)"
	@echo "  daemon-debug     Run daemon with debug logging"
	@echo "  devbuild         Rebuild daemon+CLI+GUI (incremental), install (preserves ~/.meept)"
	@echo "  status           Check daemon status"
	@echo ""
	@echo "Cross-compilation:"
	@echo "  build-linux      Build for Linux (amd64/arm64)"
	@echo "  build-darwin     Build for macOS (amd64/arm64)"
	@echo "  build-cross      Build for all platforms"
	@echo ""
	@echo "Service:"
	@echo "  install-service  Install as a system service (launchd/systemd)"
	@echo "  uninstall        Remove the system service"
	@echo "  uninstall-all    Remove installed binaries and apps (data preserved)"
	@echo "  uninstall-data   Delete $MEEPT_HOME data (explicit confirmation required)"
	@echo ""
	@echo "Documentation:"
	@echo "  docs-serve       Start local docs dev server"
	@echo "  docs-build       Build static docs site (includes llms-readme-full.txt)"
	@echo "  docs-generate    Generate reference docs from Go source"
	@echo "  docs-check       Verify generated reference docs are fresh (needs mage + gomarkdoc)"

MEEPT_HOME ?= $(HOME)/.meept
BIN_DIR := bin
DAEMON := $(BIN_DIR)/meept-daemon
CLI := $(BIN_DIR)/meept
VOICE := $(BIN_DIR)/meept-voice

# Install destinations.
#
#   PREFIX   optional installation prefix (the "path=" from the install docs).
#            When set, BINDIR and WEBDIR derive from it. APPSDIR deliberately
#            does NOT: macOS Finder/Spotlight do not index arbitrary prefix
#            trees, so app bundles stay in ~/Applications unless APPSDIR is
#            set explicitly.
#   DESTDIR  staging root for packaging. Every write in an install target
#            goes to $(DESTDIR)$(BINDIR) / $(DESTDIR)$(APPSDIR) /
#            $(DESTDIR)$(WEBDIR). Empty by default: normal installs write
#            directly. `make install-package DESTDIR=/tmp/pkg` stages a
#            distributable payload without touching the live machine.
#   MEEPT_HOME is per-machine runtime data and is NEVER staged under DESTDIR;
#            see install-config below.
PREFIX ?=
ifeq ($(PREFIX),)
BINDIR ?= $(shell go env GOPATH)/bin
WEBDIR ?= $(MEEPT_HOME)/webui
else
BINDIR ?= $(PREFIX)/bin
WEBDIR ?= $(PREFIX)/share/meept/web
endif
APPSDIR ?= $(HOME)/Applications
DESTDIR ?=

# meept-scoped dependency prefix.
# meept keeps its own copies of runtime dependencies under one prefix so a
# Homebrew/system build can never silently shadow them. The daemon prepends
# $(MEEPT_DEPS)/llama.cpp/bin to PATH (internal/daemon/daemonpath.go
# meeptPrefixPathDirs) so a meept-managed binary wins over /opt/homebrew/bin.
MEEPT_DEPS ?= $(MEEPT_HOME)/deps
# Keep the default layout: the daemon searches $(MEEPT_DEPS)/llama.cpp/bin
# first, then $(MEEPT_DEPS)/llama.cpp/build/bin (in-tree CMake build), before
# any other PATH entry -- overriding LLAMA_CPP_PREFIX moves the build out of
# the daemon's precedence path.
LLAMA_CPP_PREFIX ?= $(MEEPT_DEPS)/llama.cpp
# Minimum llama.cpp build for local tool calling. b9660 is the upstream
# release published 2026-06-15T22:05Z: its release notes contain PR #24667
# ("chat : fix LFM2 tool-call parsing double-escaping"), the last of the
# June-2026 LFM2.5 parser changes (#21242/#24071/#24178/#24234), so it is the
# first build with the complete LFM2.5 native tool-call parser. Older builds
# log "Chat format: Generic" and fall back to a generic JSON grammar whose
# root also allows a "response" branch -- a tool-forcing prompt may then
# legally answer in prose, which is the agent narration failure this floor
# prevents. Enforced by `make deps-llama-check` (wired into deps + install).
LLAMA_CPP_MIN_BUILD ?= 9660
# Release date of the floor build; the fallback evidence for untagged dev
# builds (a --depth 1 clone reports "build 1"), verified against the commit
# date of a llama.cpp checkout at the prefix.
LLAMA_CPP_MIN_DATE ?= 2026-06-15
# llama-swap (github.com/mostlygeek/llama-swap): the local-model router.
# Optional infrastructure like models: `make deps` only checks, it never
# installs, and absence is a warn-and-skip (hard-fail only under
# LLAMA_SWAP_REQUIRE=1). LLAMA_SWAP_MIN_RELEASE is an integer release
# number: upstream tags are v<N> ("version: <N> ..." from --version), so
# 277 == release v277 (2026-11). Enforced by `make deps-llama-swap-check`.
LLAMA_SWAP_PREFIX ?= $(MEEPT_DEPS)/llama-swap
LLAMA_SWAP_MIN_RELEASE ?= 277

# Build flags
GO_LDFLAGS := -s -w

# Version info (if available from git)
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")
BUILD_TIME := $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")

# Inject version info
GO_LDFLAGS_VERSION := -X github.com/bhodgens/meept/internal/version.Version=$(VERSION) -X github.com/bhodgens/meept/internal/version.Commit=$(COMMIT) -X github.com/bhodgens/meept/internal/version.BuildTime=$(BUILD_TIME)

# Build flags (after version info so it can reference GO_LDFLAGS_VERSION)
GO_BUILD_FLAGS := -ldflags "$(GO_LDFLAGS) $(GO_LDFLAGS_VERSION)"

# Test package parallelism bound.
#
# WHY: the full ./internal/... sweep spawns ~98 test binaries; at go's default
# -p (GOMAXPROCS), macOS ephemeral ports (net.inet.ip.portrange, 49152-65535)
# run out mid-run and unrelated packages fail with
#   dial tcp 127.0.0.1:NNNNN: connect: can't assign requested address
# Dose-response: -p 4 cut 17 failures to 1 (one late-run burst in the
# heaviest package); -p 2 ran the sweep clean twice. Keep -p 2. Override
# with `make test TEST_PACKAGE_PARALLELISM=N` (e.g. on Linux/CI, or after
# widening the port range via
#   sudo sysctl -w net.inet.ip.portrange.first=10240
# which is a dev-machine workaround, not a repo fix).
TEST_PACKAGE_PARALLELISM ?= 2
GO_TEST_PACKAGE_FLAGS := -p $(TEST_PACKAGE_PARALLELISM)

# CI shard variables (scripts/ci-shard.py; docs/plans/20261230-ci-immediate-wins
# contract C3). CI_SHARD_INDEX is 1-based; CI_SHARD_TOTAL=0 (the default) makes
# ci-shard.py exit 2, so the *-shard targets below are inert unless a caller
# passes a shard count. Selection runs at recipe time via $$(...), never
# $(shell ...) at parse time, so `make -n` never executes the helper.
CI_SHARD_INDEX   ?= 1
CI_SHARD_TOTAL   ?= 0
CI_SHARD_WEIGHTS ?= scripts/ci-shard-weights.json

# RACE_PACKAGE_PATTERNS is the single source of the go-test-race package
# universe: ci.yml's 14 patterns plus ./internal/cluster/... and
# ./internal/bus/... (previously covered only by code-quality.yml's
# race-detector job) so folding race coverage into shards loses none.
RACE_PACKAGE_PATTERNS := ./internal/agent/... ./internal/llm/... ./internal/memory/... ./internal/comm/http/... ./internal/rpc/... ./internal/queue/... ./internal/task/... ./internal/services/... ./internal/security/... ./internal/scheduler/... ./internal/code/... ./internal/pty/... ./internal/tts/... ./internal/cluster/... ./internal/bus/... ./pkg/...

# Pin every go invocation in every recipe to the toolchain go.mod declares.
# WHY: GOTOOLCHAIN=auto (the default) never downgrades, so a machine with a
# newer local Go (e.g. 1.27) runs the gates itself — and its v5 export data
# is unreadable to the pinned golang.org/x/tools our analyzers (mutexio,
# selflock, fieldguard) link. Every Go-file commit then dies in a wall of
# bogus "undefined: yaml" typecheck errors. go.mod's `toolchain` line is the
# single source of truth; the `go` line is the fallback for modules without
# a toolchain directive. An ambient value of auto resolves to the pin (auto
# always picks the newer ambient Go — the failure this pin prevents);
# any other explicit GOTOOLCHAIN still wins as a deliberate probe.
GOTOOLCHAIN ?= $(shell sed -n 's/^toolchain[[:space:]]//p' go.mod | head -1)
ifeq ($(strip $(GOTOOLCHAIN)),auto)
GOTOOLCHAIN := $(shell sed -n 's/^toolchain[[:space:]]//p' go.mod | head -1)
endif
ifeq ($(strip $(GOTOOLCHAIN)),)
GOTOOLCHAIN := $(shell sed -n 's/^go[[:space:]]//p' go.mod | head -1)
endif
export GOTOOLCHAIN

# Flutter GUI directory and platform (needed by multiple targets)
FLUTTER_UI_DIR := ui/flutter_ui
ifeq ($(shell uname -s),Darwin)
  GUI_PLATFORM := macos
else ifeq ($(shell uname -s),Linux)
  GUI_PLATFORM := linux
else
  GUI_PLATFORM := windows
endif

# Explicit web-dev API key: ONLY the browser-dev targets (gui-web-run /
# gui-dev-server) embed the per-installation key, because a browser cannot read
# $MEEPT_HOME/dev_key. Desktop builds use FLUTTER_DART_DEFINES_NO_KEY and
# auto-pair from the local dev_key file (or the pairing code) instead.
# scripts/ensure-dev-key.sh creates the key file if absent and NEVER
# substitutes a public default — internal/comm/http/server.go refuses to start
# with those.
# Recursive (not :=) so the key is resolved at recipe time, after the file
# exists, instead of being frozen when make parses the file.
MEEPT_DEV_API_KEY = $(shell MEEPT_HOME=$(MEEPT_HOME) bash scripts/ensure-dev-key.sh 2>/dev/null)
# Desktop/dev builds carry NO embedded API key: StorageService reads the local
# $HOME/.meept/dev_key file on desktop (or shows the pairing gate). Only the
# explicit web-dev targets below use FLUTTER_DART_DEFINES with a baked key.
FLUTTER_DART_DEFINES_NO_KEY = --dart-define=MEEPT_DEV_API_KEY= --dart-define=MEEPT_GUI_LAYOUT=$(MEEPT_GUI_LAYOUT) --dart-define=MEEPT_API_HOST=$(MEEPT_API_HOST) --dart-define=MEEPT_API_PORT=$(MEEPT_API_PORT) --dart-define=MEEPT_WS_PATH=$(MEEPT_WS_PATH)
# GUI layout from client.json5 (web can't read the file at runtime)
MEEPT_GUI_LAYOUT := $(shell grep -o '"layout"[[:space:]]*:[[:space:]]*"[^"]*"' $(MEEPT_HOME)/client.json5 2>/dev/null | head -1 | sed 's/.*"\([^"]*\)"$$/\1/')
# Daemon endpoint the GUI must dial. The Flutter client connects to a fixed
# https://<host>:<port><ws_path> (ui/flutter_ui/lib/core/constants.dart) and
# cannot discover the daemon's transport.http.addr, so the installed endpoint
# is compiled in here. scripts/gui-daemon-connect.py reads
# $MEEPT_HOME/meept.json5 and defaults to localhost:8081/ws.
MEEPT_API_HOST = $(shell MEEPT_HOME=$(MEEPT_HOME) python3 scripts/gui-daemon-connect.py endpoint --field host 2>/dev/null || echo localhost)
MEEPT_API_PORT = $(shell MEEPT_HOME=$(MEEPT_HOME) python3 scripts/gui-daemon-connect.py endpoint --field port 2>/dev/null || echo 8081)
MEEPT_WS_PATH = $(shell MEEPT_HOME=$(MEEPT_HOME) python3 scripts/gui-daemon-connect.py endpoint --field ws_path 2>/dev/null || echo /ws)
FLUTTER_DART_DEFINES = --dart-define=MEEPT_DEV_API_KEY=$(MEEPT_DEV_API_KEY) --dart-define=MEEPT_GUI_LAYOUT=$(MEEPT_GUI_LAYOUT) --dart-define=MEEPT_API_HOST=$(MEEPT_API_HOST) --dart-define=MEEPT_API_PORT=$(MEEPT_API_PORT) --dart-define=MEEPT_WS_PATH=$(MEEPT_WS_PATH)
# Distribution dart-defines: NO embedded API key (issue #59). The endpoint
# stays localhost-default so a recipient's GUI dials their own machine and
# pairs through the daemon's first-run handshake instead of shipping the
# builder's secret. MEEPT_GUI_LAYOUT is dropped too: the default layout
# holds until the paired client can read client.json5.
FLUTTER_DART_DEFINES_DIST = --dart-define=MEEPT_DEV_API_KEY= --dart-define=MEEPT_API_HOST=127.0.0.1 --dart-define=MEEPT_API_PORT=8081 --dart-define=MEEPT_WS_PATH=/ws
# =============================================================================
# Setup
# =============================================================================

# Config templates to install
#
# The recipe copies each target (if absent) from config/<basename>. A target
# with no config/ template is skipped ("template ... not found") — so a fresh
# install of tools_intent_map.json5 is the copy-if-absent path, and an
# existing user-edited file is never clobbered (make config-bootstrap).
CONFIG_FILES := \
	$(MEEPT_HOME)/meept.json5 \
	$(MEEPT_HOME)/models.json5 \
	$(MEEPT_HOME)/presets.json5 \
	$(MEEPT_HOME)/client.json5 \
	$(MEEPT_HOME)/mcp_servers.json5 \
	$(MEEPT_HOME)/acp_agents.json5 \
	$(MEEPT_HOME)/q_agent.json5 \
	$(MEEPT_HOME)/menubar.json5 \
	$(MEEPT_HOME)/tools_intent_map.json5

# The env resolver script (config/env -> $(MEEPT_HOME)/env) is NOT in
# CONFIG_FILES: it is an EXECUTABLE (the daemon runs it at config-expansion
# time; see internal/llm/envscript.go), and it is NEVER synced by
# install-sync/config-sync — a synced script would be remote code execution
# at daemon boot. config-bootstrap copies it if absent, mode 0700, and never
# overwrites a user-modified one.
setup:
	@mkdir -p $(MEEPT_HOME)/agents $(MEEPT_HOME)/prompts $(MEEPT_HOME)/plugins $(MEEPT_HOME)/memory $(MEEPT_HOME)/workspaces
	@if [ ! -f $(MEEPT_HOME)/meept.json5 ] && [ ! -f $(MEEPT_HOME)/meept.toml ]; then \
		cp config/meept.json5 $(MEEPT_HOME)/meept.json5; \
		echo "Created $(MEEPT_HOME)/meept.json5"; \
	fi
	@echo "Setup complete."

# config-bootstrap: populate $MEEPT_HOME with the shipped config templates.
# Copy-if-absent — never clobbers an existing (possibly user-edited) config.
# Used by `install` and `gui-connect-setup`.
config-bootstrap:
	@mkdir -p $(MEEPT_HOME)/agents $(MEEPT_HOME)/prompts $(MEEPT_HOME)/plugins $(MEEPT_HOME)/memory $(MEEPT_HOME)/workspaces
	@echo "Copying config templates (if not present)..."
	@for f in $(CONFIG_FILES); do \
		if [ ! -f $$f ]; then \
			src="config/$$(basename $$f)"; \
			if [ -f $$src ]; then \
				cp $$src $$f; \
				echo "  created $$f"; \
			else \
				echo "  template $$src not found (skipping $$f)"; \
			fi; \
		else \
			echo "  skipping $$f (already exists)"; \
		fi; \
	done
	@if [ ! -f $(MEEPT_HOME)/env ]; then \
		if [ -f config/env ]; then \
			cp config/env $(MEEPT_HOME)/env; \
			chmod 700 $(MEEPT_HOME)/env; \
			echo "  created $(MEEPT_HOME)/env (mode 0700)"; \
		else \
			echo "  template config/env not found (skipping $(MEEPT_HOME)/env)"; \
		fi; \
	else \
		echo "  skipping $(MEEPT_HOME)/env (already exists; never overwritten)"; \
	fi

# dev-key: provision the per-installation API key the daemon accepts
# ($MEEPT_HOME/dev_key, 0600). Idempotent; desktop auto-pair reads this
# file; explicit web-dev targets embed it via FLUTTER_DART_DEFINES.
dev-key:
	@MEEPT_HOME=$(MEEPT_HOME) bash scripts/ensure-dev-key.sh >/dev/null
	@chmod 600 $(MEEPT_HOME)/dev_key 2>/dev/null || true
	@echo "    dev key: $(MEEPT_HOME)/dev_key"

# gui-connect-setup: make an installed meept home work with the Flutter GUI.
# The GUI dials a fixed https://host:port/ws endpoint with API-key auth, so the
# daemon must have transport.http enabled with REST + WebSocket. This target
# (a) bootstraps the config templates, (b) turns those keys on in an existing
# config — idempotent, backup kept, addr/TLS/require_auth/api_keys untouched —
# (c) provisions the shared dev key, and (d) prints the endpoint the GUI build
# will embed plus a PASS/FAIL self-check. First prerequisite of `make install`.
gui-connect-setup: config-bootstrap
	@echo "==> Configuring the daemon for the Flutter GUI (transport.http + dev key)..."
	@MEEPT_HOME=$(MEEPT_HOME) python3 scripts/gui-daemon-connect.py ensure-config
	@MEEPT_HOME=$(MEEPT_HOME) bash scripts/ensure-dev-key.sh >/dev/null
	@chmod 600 $(MEEPT_HOME)/dev_key 2>/dev/null || true
	@echo "    dev key:  $(MEEPT_HOME)/dev_key (GUI builds embed this key)"
	@echo "    endpoint: $$(MEEPT_HOME=$(MEEPT_HOME) python3 scripts/gui-daemon-connect.py endpoint)"
	@MEEPT_HOME=$(MEEPT_HOME) python3 scripts/gui-daemon-connect.py check || \
		echo "    ^ resolve the FAIL lines above or the GUI cannot connect"
	@echo "    NOTE: restart the daemon (meept-daemon -f / launchd) to load the transport change."

# gui-connect-check: static self-check of the installed GUI connect path.
gui-connect-check:
	@MEEPT_HOME=$(MEEPT_HOME) python3 scripts/gui-daemon-connect.py check

# gui-connect-probe: LIVE probe against a running daemon — TLS + cert pin,
# /api/v1/health, WebSocket upgrade with the GUI key (expect 101) and with a
# bogus key (expect 418). Use after (re)starting the daemon to prove the
# installed GUI's connect path end to end.
.PHONY: gui-connect-probe
gui-connect-probe:
	@MEEPT_HOME=$(MEEPT_HOME) python3 scripts/gui-daemon-connect.py probe


hooks:
	@echo "Installing git hooks (core.hooksPath -> .githooks)..."
	@git config core.hooksPath .githooks
	@chmod +x .githooks/pre-commit .githooks/pre-commit-* .githooks/pre-push .githooks/pre-push-*
	@echo "Installed 22 pre-commit checks + the pre-push chain (whole-tree vet gate, then e2e-affected gate, then bench gate) via .githooks."
	@echo "Requires bash >= 3.2; sub-hooks run under whatever 'bash' resolves to"
	@echo "on PATH, so the same suite executes on macOS and on a Linux runner."
	@echo "Bypass with --no-verify (or MEEPT_E2E_SKIP=1 / MEEPT_BENCH_SKIP=1 per gate)."

deps: deps-go deps-llama-check deps-llama-swap-check

deps-go:
	@echo "Downloading Go dependencies..."
	@go mod download

# deps-llama-check: enforce the llama.cpp version floor. meept spawns
# `llama-server` from PATH, and a build older than $(LLAMA_CPP_MIN_BUILD)
# predates llama.cpp's LFM2.5 native tool-call parser: it logs
# "Chat format: Generic" and lets a tool-forcing prompt answer in prose
# instead of calling a tool. Fails when the resolved build is too old
# (or missing, with MEEPT_LLAMA_REQUIRE=1).
deps-llama-check:
	@MEEPT_DEPS="$(MEEPT_DEPS)" \
	 LLAMA_CPP_PREFIX="$(LLAMA_CPP_PREFIX)" \
	 LLAMA_CPP_MIN_BUILD="$(LLAMA_CPP_MIN_BUILD)" \
	 LLAMA_CPP_MIN_DATE="$(LLAMA_CPP_MIN_DATE)" \
	 bash scripts/install-llama-cpp.sh check

# deps-llama: build/install llama.cpp into $(LLAMA_CPP_PREFIX) at
# $(LLAMA_CPP_MIN_BUILD) or newer. Idempotent: skips when the installed
# binary is already at or above the floor. Default method is the official
# prebuilt tarball on macOS arm64, CMake source build elsewhere
# (override: LLAMA_CPP_METHOD=source|prebuilt, LLAMA_CPP_REF=b9660).
deps-llama:
	@MEEPT_DEPS="$(MEEPT_DEPS)" \
	 LLAMA_CPP_PREFIX="$(LLAMA_CPP_PREFIX)" \
	 LLAMA_CPP_MIN_BUILD="$(LLAMA_CPP_MIN_BUILD)" \
	 LLAMA_CPP_MIN_DATE="$(LLAMA_CPP_MIN_DATE)" \
	 bash scripts/install-llama-cpp.sh install

# deps-llama-swap-check: enforce the llama-swap release floor. meept uses
# llama-swap as its local-model router (one front door that swaps
# llama.cpp processes per model). Like models, it is OPTIONAL: absence is
# a warn-and-skip (exit 0) so `make deps` never fails on a machine that
# never runs local models; LLAMA_SWAP_REQUIRE=1 makes absence or an
# out-of-floor version a hard failure. Floor = release $(LLAMA_SWAP_MIN_RELEASE),
# i.e. upstream tag v$(LLAMA_SWAP_MIN_RELEASE).
deps-llama-swap-check:
	@MEEPT_DEPS="$(MEEPT_DEPS)" \
	 LLAMA_SWAP_PREFIX="$(LLAMA_SWAP_PREFIX)" \
	 LLAMA_SWAP_MIN_RELEASE="$(LLAMA_SWAP_MIN_RELEASE)" \
	 bash scripts/install-llama-swap.sh check

# deps-llama-swap: install the official static binary release
# v$(LLAMA_SWAP_MIN_RELEASE) of llama-swap (github.com/mostlygeek/llama-swap,
# MIT) into $(LLAMA_SWAP_PREFIX)/bin. Idempotent: skips when the prefix
# binary already reports >= the floor (override: LLAMA_SWAP_REINSTALL=1).
deps-llama-swap:
	@MEEPT_DEPS="$(MEEPT_DEPS)" \
	 LLAMA_SWAP_PREFIX="$(LLAMA_SWAP_PREFIX)" \
	 LLAMA_SWAP_MIN_RELEASE="$(LLAMA_SWAP_MIN_RELEASE)" \
	 bash scripts/install-llama-swap.sh install

# deps-models: download the meept-designed model catalog (LFM models).
# Interactive: prompts for the storage path ($MEEPT_MODELS_DIR, default
# $MEEPT_HOME/models) and the model set (basic = the two GGUFs on any
# platform, full = + the 8B MLX 4-bit on Apple Silicon; non-Metal machines
# get only the GGUFs). config/models.json5 references the same directory
# through ${MEEPT_MODELS_DIR:-$HOME/.meept/models}, so the daemon finds what
# this downloads. Optional (never a hard dependency of `install`): a
# cloud-only machine skips it with choice 3 or MEEPT_MODELS_SKIP=1.
.PHONY: deps-models deps-models-status deps-mlx
deps-models:
	@MEEPT_HOME="$(MEEPT_HOME)" bash scripts/install-models.sh install

deps-models-status:
	@MEEPT_HOME="$(MEEPT_HOME)" bash scripts/install-models.sh status

# deps-mlx: install mlx-lm into a meept-scoped venv ($MEEPT_DEPS/mlx-venv),
# never the system Python. Apple Silicon only; other platforms no-op.
# models.json5 spawn_command uses "mlx_lm"; put the venv bin on PATH where
# the daemon runs for that spawn to resolve.
deps-mlx:
ifeq ($(shell uname -s),Darwin)
	@if [ "$(shell uname -m)" != "arm64" ]; then \
		echo "mlx-lm requires Apple Silicon (arm64); skipping."; \
		exit 0; \
	fi
	@python3 -m venv $(MEEPT_DEPS)/mlx-venv
	@$(MEEPT_DEPS)/mlx-venv/bin/pip install -q --upgrade pip
	@$(MEEPT_DEPS)/mlx-venv/bin/pip install -q mlx-lm
	@echo "mlx-lm installed: $(MEEPT_DEPS)/mlx-venv/bin/mlx_lm.server"
	@echo "Make sure $(MEEPT_DEPS)/mlx-venv/bin is on PATH where the daemon runs."
else
	@echo "mlx-lm is Apple Silicon only; skipping on this platform."
endif

# =============================================================================
# Build
# =============================================================================

build: build-all

build-all: build-daemon build-cli build-voice build-gendoc build-gui build-lite graphs
	@echo ""
	@echo "Build complete:"
	@ls -lh $(BIN_DIR)/

build-daemon:
	@mkdir -p $(BIN_DIR)
	@echo "Building daemon..."
	go build $(GO_BUILD_FLAGS) -o $(DAEMON) ./cmd/meept-daemon
	@echo "Built $(DAEMON) ($$(du -h $(DAEMON) | cut -f1))"

build-cli:
	@mkdir -p $(BIN_DIR)
	@echo "Building CLI..."
	go build $(GO_BUILD_FLAGS) -o $(CLI) ./cmd/meept
	@echo "Built $(CLI) ($$(du -h $(CLI) | cut -f1))"

# build-voice: the jargo voice child (phone sidecar). Headless Go binary —
# installed by install-bin alongside daemon/CLI/lite (and therefore by both
# install-cli and install): the voice child is part of the daemon's runtime
# surface, not a desktop client, so the daemon/CLI-vs-desktop split keeps it
# on the headless side. The local leg (`meept voice local`) also needs the
# daemon (not this child) to own it — the child is spawned by the daemon and
# must exist wherever meept-daemon runs.
build-voice:
	@mkdir -p $(BIN_DIR)
	@echo "Building voice child..."
	go build $(GO_BUILD_FLAGS) -o $(VOICE) ./cmd/meept-voice
	@echo "Built $(VOICE) ($$(du -h $(VOICE) | cut -f1))"

build-gendoc:
	@mkdir -p $(BIN_DIR)
	@echo "Building gendoc tool..."
	go build $(GO_BUILD_FLAGS) -o $(BIN_DIR)/gendoc ./cmd/gendoc
	@echo "Built $(BIN_DIR)/gendoc ($$(du -h $(BIN_DIR)/gendoc | cut -f1))"

build-release: GO_BUILD_FLAGS := -ldflags "$(GO_LDFLAGS) $(GO_LDFLAGS_VERSION)"
build-release: build-all
	@echo "Release build with version $(VERSION)"

# `install-install-order` forces strict sequencing under parallel make: the
# llama floor check and the GUI connect setup (which provisions dev_key)
# MUST complete before any build that consumes them. Recipe steps within one
# target always run in order, even under -j; plain prerequisite lists do not
#
# SEC-4 (UAC 2026-12-28): install/package paths build the GUI with
# `build-gui-dist` (empty MEEPT_DEV_API_KEY) — the installation bundle never
# embeds the per-installation dev key. On first run the distribution GUI
# pairs via the daemon handshake or auto-pairs from the local
# `$MEEPT_HOME/dev_key` file. Desktop `build-gui`/`devbuild` are also keyless;
# explicit web-dev targets are the only ones that embed a key. Guard:
# `make check-gui-install-hygiene`.
#
# `deps-llama-check` gates the whole install (LFM2.5 tool-call floor): an
# install must not quietly land a llama.cpp whose generic JSON grammar lets a
# tool-forcing prompt answer in prose. Override for machines that do not serve
# local models with MEEPT_LLAMA_SKIP_CHECK=1.
#
# Build-before-install: everything `install*` copies is built HERE, so the
# copy targets never recompile and never depend on stale bin/ state.
.PHONY: install-install-order
install-install-order:
	@$(MAKE) deps-llama-check
	@$(MAKE) gui-connect-setup
	@$(MAKE) build-lite
	@$(MAKE) build-voice
	@$(MAKE) build menubar-app build-gui-dist

# -----------------------------------------------------------------------------
# Component install targets. Each copies an already-built component to its
# destination (honoring DESTDIR staging); none of them build.
#
#   install-bin      meept, meept-daemon, meept-lite, meept-voice -> $(DESTDIR)$(BINDIR)
#   meept-voice-install  install-bin scoped to the voice child only (no build)
#   install-config   config templates + sync          -> $(MEEPT_HOME) (never staged)
#   install-gui      Meept Client GUI.app             -> $(DESTDIR)$(APPSDIR)
#   install-menubar  MeeptMenuBar.app                 -> $(DESTDIR)$(APPSDIR)
#   install-package  bin + web payload under DESTDIR  -> packaging payload
#
# Aggregates:
#   install-cli      headless machine: install-bin + install-config (no Flutter)
#   install-desktop  install-gui + install-menubar
#   install          full chain: build + cli + desktop (identical scope to the
#                    pre-refactor `make install`)
# -----------------------------------------------------------------------------
.PHONY: install-bin
# Atomic binary install: copy to a temp file in the DESTINATION directory, then
# rename(2) over the final name. rename is atomic on the same filesystem, so a
# running meept-daemon/meept-voice never has its image mutated mid-exec (macOS
# kills execs of in-place-modified Mach-O binaries), and the daemon/voice-child
# revision pair can never transiently mismatch in the live directory.
# (Meept's voice child refuses to spawn when its vcs.revision differs from the
# daemon's — a non-atomic install is exactly what produces that failure.)
define atomic_install_bin
	tmp="$$(mktemp "$(DESTDIR)$(BINDIR)/.$(basename $(notdir $(2))).XXXXXX")"; \
	cp -f "$(1)" "$$tmp"; \
	chmod 755 "$$tmp"; \
	mv -f "$$tmp" "$(DESTDIR)$(BINDIR)/$(notdir $(2))"; \
	echo "  installed $(DESTDIR)$(BINDIR)/$(notdir $(2))"
endef

install-bin:
	@mkdir -p $(DESTDIR)$(BINDIR)
	@for b in meept meept-daemon meept-lite meept-voice; do \
		if [ -f $(BIN_DIR)/$$b ]; then \
			$(call atomic_install_bin,$(BIN_DIR)/$$b,$(DESTDIR)$(BINDIR)/$$b); \
		else \
			echo "  ERROR: $(BIN_DIR)/$$b not built (run 'make build' first)"; \
			exit 1; \
		fi; \
	done

# meept-voice-install: copy only the voice child to BINDIR (DESTDIR-honored).
# The full install paths (install-cli / install / install-package) already
# carry meept-voice via install-bin; this target exists for hosts that need
# the sidecar alone (e.g. a dedicated voice node) without the daemon/CLI.
# Does NOT build - run `make build-voice` first.
.PHONY: meept-voice-install
meept-voice-install:
	@mkdir -p $(DESTDIR)$(BINDIR)
	@if [ -f $(BIN_DIR)/meept-voice ]; then \
		$(call atomic_install_bin,$(BIN_DIR)/meept-voice,$(DESTDIR)$(BINDIR)/meept-voice); \
	else \
		echo "  ERROR: $(BIN_DIR)/meept-voice not built (run 'make build-voice' first)"; \
		exit 1; \
	fi

.PHONY: install-config
install-config: config-bootstrap
	@echo "Copying agent definitions..."
	@if [ -d config/agents ]; then \
		cp -r config/agents/* $(MEEPT_HOME)/agents/ 2>/dev/null || true; \
		echo "  copied agent definitions"; \
	fi
	@echo "Copying prompts..."
	@if [ -d config/prompts ]; then \
		cp -r config/prompts/* $(MEEPT_HOME)/prompts/ 2>/dev/null || true; \
		echo "  copied prompts"; \
	fi
	@$(MAKE) sync-config
	@echo "Config installed: $(MEEPT_HOME)/meept.json5"

.PHONY: install-gui
install-gui:
	@mkdir -p $(DESTDIR)$(APPSDIR)
	@if [ -d $(BIN_DIR)/meept_gui.app ]; then \
		rm -rf "$(DESTDIR)$(APPSDIR)/Meept Client GUI.app"; \
		cp -r $(BIN_DIR)/meept_gui.app "$(DESTDIR)$(APPSDIR)/Meept Client GUI.app"; \
		touch "$(DESTDIR)$(APPSDIR)/Meept Client GUI.app/.metadata_never_index"; \
		rm -rf $(BIN_DIR)/meept_gui.app; \
		echo "Installed: $(DESTDIR)$(APPSDIR)/Meept Client GUI.app"; \
	else \
		echo "Skipping GUI app (not built — run 'make build-gui-dist' first)"; \
	fi

.PHONY: install-menubar
install-menubar:
ifeq ($(shell uname -s),Darwin)
	@mkdir -p $(DESTDIR)$(APPSDIR)
	@rm -rf "$(DESTDIR)$(APPSDIR)/MeeptMenuBar.app"
	@cp -r $(MENUBAR_APP) "$(DESTDIR)$(APPSDIR)/"
	@touch "$(DESTDIR)$(APPSDIR)/MeeptMenuBar.app/.metadata_never_index"
	@rm -rf $(MENUBAR_DIR)/.build
	@echo "Installed: $(DESTDIR)$(APPSDIR)/MeeptMenuBar.app"
else
	@echo "Skipping menubar app (macOS only)"
endif

# install-web: stage the Flutter web bundle (build-gui's web variant or a
# standalone gui-web build) into WEBDIR. This is the payload a future Linux/
# macOS package ships; the daemon can serve it from WEBDIR (wiring to be
# added with the packaging deliverable, see issue #59 follow-ups).
.PHONY: install-web
install-web:
	@if [ -d $(FLUTTER_UI_DIR)/build/web ]; then \
		mkdir -p $(DESTDIR)$(WEBDIR); \
		cp -r $(FLUTTER_UI_DIR)/build/web/. $(DESTDIR)$(WEBDIR)/; \
		echo "Installed web bundle: $(DESTDIR)$(WEBDIR)"; \
	else \
		echo "ERROR: $(FLUTTER_UI_DIR)/build/web not built (run 'make gui-web' first)"; \
		exit 1; \
	fi

# install-package: the packaging payload. Binaries + web bundle under
# DESTDIR, nothing else. Config/dev-key are per-machine runtime data and are
# deliberately excluded; a packaged GUI pairs on first run (issue #59).
.PHONY: install-package
install-package:
	@$(MAKE) build-lite
	@$(MAKE) build menubar-app build-gui-dist gui-web
	@$(MAKE) install-bin install-web DESTDIR=$(DESTDIR)

install-cli: install-bin install-config

install-desktop: install-gui install-menubar

install: install-install-order
	@$(MAKE) install-desktop
	@$(MAKE) install-cli
	@echo ""
	@echo "Install complete. Config: $(MEEPT_HOME)/meept.json5"
	@echo "  GUI endpoint: https://$$(MEEPT_HOME=$(MEEPT_HOME) python3 scripts/gui-daemon-connect.py endpoint) (TLS, self-signed cert)"
	@echo "  GUI key:      none embedded (distribution build; first-run pairing / local dev_key auto-pair)"
	@echo "  NOTE: the endpoint is HTTPS — a plain http:// URL will not connect."
	@echo "  Restart the daemon to load the transport settings, then launch the GUI."
	@echo "  Verify a running daemon:  make gui-connect-probe"

# sync-config: merge shipped config/{skills,agents,prompts} into the meept
# home ($MEEPT_HOME, default ~/.meept) with no-clobber semantics
# (see scripts/install-sync.py). User-modified files are preserved; new
# defaults land as <file>.new for manual review. Interactive collisions
# prompt when run from a tty. `--drift-test` self-verifies the merge matrix.
# It also reports top-level keys that the shipped models.json5/meept.json5
# declare but the installed copies lack: those flat files are copied only when
# absent (`setup`) or overwritten wholesale (`install`), so a key added to the
# template never propagated on its own. That silence left extract_model and the
# local-extract provider out of an existing install, so json_extract failed
# with "extraction model not configured" on a correctly-configured repo.
# Runs as part of `make install` and standalone.
sync-config:
	@python3 scripts/install-sync.py config
	@python3 scripts/install-sync.py --drift-test

# =============================================================================
# Testing
# =============================================================================

# Canonical suite. Every run is recorded into the test-efficacy history
# (test-history/results.jsonl) as a side effect — no separate target needed.
# Output stays human-readable: -v text streams through tee, then the recorder
# parses the saved copy. Exit code is go test's, via pipefail.
test:
	@mkdir -p test-history
	@echo "Running tests (short mode, package parallelism $(TEST_PACKAGE_PARALLELISM))..."
	@bash -o pipefail -c 'go test $(GO_TEST_PACKAGE_FLAGS) ./... -short -v 2>&1 | tee test-history/last-run.log; rc=$$?; python3 scripts/test-record.py < test-history/last-run.log || true; exit $$rc'

test-verbose:
	@echo "Running tests (verbose, package parallelism $(TEST_PACKAGE_PARALLELISM))..."
	go test $(GO_TEST_PACKAGE_FLAGS) ./... -v

test-cover:
	@echo "Running tests with coverage (package parallelism $(TEST_PACKAGE_PARALLELISM))..."
	@mkdir -p coverage
	go test $(GO_TEST_PACKAGE_FLAGS) ./... -coverprofile=coverage/coverage.out
	go tool cover -html=coverage/coverage.out -o coverage/coverage.html
	@echo "Coverage report: coverage/coverage.html"

test-race:
	@echo "Running tests with race detector (package parallelism $(TEST_PACKAGE_PARALLELISM))..."
	go test $(GO_TEST_PACKAGE_FLAGS) ./... -race

test-multiuser:
	@echo "Running multiuser cluster-pooling integration tests (race, 10x)..."
	go test ./tests/integration/ -run "TestMultiuserUsersSync" -race -count=10 -v

# Wiring pin for provider-registered tool groups (schedule/job/hermes). The
# file carries `//go:build toolprov_gate`, so nothing compiles it unless the
# tag is set; run this target (and the CI step that calls it) so the pin is a
# live gate rather than dead source.
test-toolprov:
	@echo "Running toolprov gate wiring pins (build tag toolprov_gate)..."
	go test -tags toolprov_gate -count=1 -run TestMigratedGroupsViaProviders -v ./internal/daemon/

# Record one run's per-test results into $MEEPT_HOME/test-history/results.jsonl.
# Same suite as `make test`; the recorder parses -json output on stdin.
test-record:
	@echo "Running tests with efficacy recording (short mode, package parallelism $(TEST_PACKAGE_PARALLELISM))..."
	@go test $(GO_TEST_PACKAGE_FLAGS) ./... -short -json 2>&1 | python3 scripts/test-record.py

# Render the per-test efficacy table (flake rate, failure count, avg time).
test-efficacy:
	@python3 scripts/test-efficacy.py $(EFFICACY_ARGS)

# Repopulate the 3-node totem multiuser test cluster (totem1/2/3, root SSH).
# provision = deps + repo + build + config; start/stop/status/sync/teardown
# control it. See scripts/totem-cluster.sh header for topology.
totem-%:
	./scripts/totem-cluster.sh $*

bench:
	@echo "Running benchmarks..."
	go test ./pkg/security/... -bench=. -benchmem
	go test ./internal/rpc/... -bench=. -benchmem
	go test ./internal/bus/... -bench=. -benchmem

bench-all:
	@echo "Running all benchmarks..."
	go test ./... -bench=. -benchmem -run=^$$ | tee bench.txt

# =============================================================================
# Daemon Runtime
# =============================================================================

daemon: build-daemon setup
	@echo "Starting daemon..."
	$(DAEMON) --foreground

daemon-debug: build-daemon setup
	@echo "Starting daemon (debug mode)..."
	$(DAEMON) --foreground --log-level debug

# =============================================================================
# Development: fast iteration build
# =============================================================================

# devbuild: Rebuild only changed Go code (daemon, CLI, voice child) and the
# Flutter GUI (incremental, no dependency re-download), install to
# $(BINDIR) and $(APPSDIR), and create any MISSING config files in the
# meept home. Existing user configs are never overwritten (devbuild used
# to `cp` the repo templates over ~/.meept and destroy the live config).
#
# Speed notes:
#   - Go: uses go build directly (incremental Go build cache)
#   - Flutter: uses flutter build (incremental, skips if no .dart changes)
#   - Does NOT run gui-deps, pod install, or dependency downloads
#   - Does NOT build menubar, gendoc, or meept-lite
#   - Does NOT wipe ~/.meept (preserves config and data)
.PHONY: devbuild
devbuild:
	@echo "==> Building daemon + CLI + voice child (incremental)..."
	@mkdir -p $(BIN_DIR)
	@go build $(GO_BUILD_FLAGS) -o $(DAEMON) ./cmd/meept-daemon
	@go build $(GO_BUILD_FLAGS) -o $(CLI) ./cmd/meept
	@go build $(GO_BUILD_FLAGS) -o $(VOICE) ./cmd/meept-voice
	@echo "==> Installing Go binaries to $(BINDIR)..."
	@$(call atomic_install_bin,$(DAEMON),$(BINDIR)/meept-daemon)
	@$(call atomic_install_bin,$(CLI),$(BINDIR)/meept)
	@$(call atomic_install_bin,$(VOICE),$(BINDIR)/meept-voice)
	@echo "==> Setting up directories and config files..."
	@mkdir -p $(MEEPT_HOME)/agents $(MEEPT_HOME)/prompts $(MEEPT_HOME)/plugins $(MEEPT_HOME)/memory $(MEEPT_HOME)/workspaces
	@for f in $(CONFIG_FILES); do \
		src="config/$$(basename $$f)"; \
		if [ -f $$src ] && [ ! -f $$f ]; then \
			cp $$src $$f; \
			echo "  created $$f"; \
		elif [ -f $$src ]; then \
			echo "  kept $$f (user config; cp -f or make config-reset to overwrite)"; \
		else \
			echo "  skipping $$f (no template)"; \
		fi; \
	done
	@if [ -d config/agents ]; then \
		cp -r config/agents/* $(MEEPT_HOME)/agents/ 2>/dev/null || true; \
		echo "  copied agent definitions"; \
	fi
	@if [ -d config/prompts ]; then \
		cp -r config/prompts/* $(MEEPT_HOME)/prompts/ 2>/dev/null || true; \
		echo "  copied prompts"; \
	fi
ifeq ($(GUI_PLATFORM),macos)
	@echo "==> Building Flutter GUI (incremental, keyless)..."
	@cd $(FLUTTER_UI_DIR) && flutter build $(GUI_PLATFORM) --release $(FLUTTER_DART_DEFINES_NO_KEY) 2>&1 | tail -1
	@echo "==> Installing GUI to $(APPSDIR)..."
	@mkdir -p "$(APPSDIR)"
	@rm -rf "$(APPSDIR)/Meept Client GUI.app"
	@cp -r "$(FLUTTER_UI_DIR)/build/macos/Build/Products/Release/Meept GUI Client.app" \
		"$(APPSDIR)/Meept Client GUI.app"
	@touch "$(APPSDIR)/Meept Client GUI.app/.metadata_never_index"
endif
	@echo "==> Building Flutter web app (incremental)..."
	@cd $(FLUTTER_UI_DIR) && flutter build web --release 2>&1 | tail -1
	@echo "==> devbuild complete."
	@echo "    binaries:  $(BINDIR)/meept{,-daemon,-voice}"
ifeq ($(GUI_PLATFORM),macos)
	@echo "    gui:       $(APPSDIR)/Meept Client GUI.app"
endif
	@echo "    config:    $(MEEPT_HOME)"
	@echo "    start:     meept-daemon -f"

status: build-cli
	@$(CLI) status

# =============================================================================
# Development Tools
# =============================================================================

clean:
	rm -rf $(BIN_DIR)/meept_gui.app $(BIN_DIR)/meept-gui-* coverage/
	rm -rf $(MENUBAR_DIR)/MeeptMenuBar.app $(MENUBAR_DIR)/.build
	@cd $(FLUTTER_UI_DIR) && flutter clean 2>/dev/null || true
	go clean -cache -testcache

# lint = stock golangci-lint + gosec + the repo analyzers that used to be
# registered as golangci MODULE PLUGINS.
#
# A module plugin only exists inside a binary built by `golangci-lint
# custom` (44 MB, gitignored, never built by CI or the pre-commit
# chain), so registering mutexio under settings.custom made this whole
# golangci config UNLOADABLE by any stock golangci-lint: every run died
# with `build linters: plugin(mutexio): plugin "mutexio" not found`
# (exit 3). The old `if [ -x ./custom-gcl ] ... else plain
# golangci-lint` fallback was therefore dead code — the else branch
# could never succeed. Fixed 2026-10-06 (audit H2,
# .hermes/audits/2026-10-05-bughunt-wave.md): the plugin registration is
# gone and the STANDALONE analyzer is the single enforcement point.
# mutexio is a prerequisite here so `make lint` keeps enforcing what the
# plugin claimed to; within one make run it still executes only once even
# though `lint-ci` also pulls it in via `analyzers`.
lint: gosec mutexio
	@echo "Running linter..."
	@which golangci-lint > /dev/null 2>&1 || (echo "Install: go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest (or: brew install golangci-lint)" && exit 1)
	golangci-lint run ./...

# lint-context: per-package contextcheck trial (plan 20261218-review-hardening
# leaf 17, finding O2). contextcheck stays disabled repo-wide in
# .golangci.yml; this scoped config runs it ONLY on the ctx-critical packages
# listed below, where every finding is triaged (real fix or //nolint:contextcheck
# with rationale). Add a package here only after triaging it clean. NOT wired
# into lint/lint-ci — run it deliberately, e.g. when touching these packages.
CONTEXT_CHECK_PACKAGES := ./internal/transport/... ./internal/rpc/... ./internal/queue/... ./internal/mcp/...
lint-context:
	@which golangci-lint > /dev/null 2>&1 || (echo "Install: go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest (or: brew install golangci-lint)" && exit 1)
	golangci-lint run -c .golangci-contextcheck.yml $(CONTEXT_CHECK_PACKAGES)

gosec:
	@echo "Running gosec security scan (G201, G202)..."
	@which gosec > /dev/null 2>&1 || (echo "Install: go install github.com/securego/gosec/v2/cmd/gosec@latest" && exit 1)
	gosec -include=G201,G202 -exclude-dir=.hermes ./...

# lint-ci runs all checks expected to pass in CI. Use this as the canonical
# "is this branch shippable?" target. Includes project-specific analyzers
# (mutexio for I/O-under-mutex, predid for predictable IDs) plus the audit
# scripts that catch UTF-8 corruption bugs and Dart enum-shadowing, and
# fmt-check-gui for Dart formatting in the Flutter tree, and fmt-check for
# gofmt formatting across the Go tree (both are check-only, both fail the
# target when a tree they can see is unformatted).
lint-ci: lint analyzers audit-scripts mcp-pin-check fmt-check fmt-check-gui orphan-check e2e-census-selftest
	@echo "All CI lint checks passed."

# mcp-pin-check fails any unpinned npx/uvx command in the shipped MCP catalog.
# Read-only, stdlib-only Python; mirrors the runtime validator in
# internal/tools/mcp/version_pin.go so the static and launch-time gates agree.
# Wired into lint-ci and the pre-commit hook chain (pre-commit-mcp-pin-check).
.PHONY: mcp-pin-check
mcp-pin-check:
	@python3 scripts/audit-mcp-pins.py

# Doherty Threshold (IBM ~400ms UX latency budget) enforcement lane: p95
# synchronous-RPC dispatch latency under 400ms (T1) and state-toggle acks
# under 100ms (T0). Skipped by -short, so this runs the tests explicitly.
# CI runners: DOHERTY_BUDGET_SCALE=2 make test-doherty
test-doherty:
	@echo "Running Doherty latency-budget tests (p95 < 400ms feedback / 100ms ack)..."
	go test -p 2 ./internal/rpc/ -run TestDoherty -v

# Voice sidecar eval lane (leaf 07 of plan 20261110-uptractor-ports).
# Persistent lane: committed WAV fixtures (testdata/voice-eval/) through
# the real local whisper path (internal/voicechild/providers, vendor
# "whisper"), scored against thresholds + needles ported verbatim from
# uptractor phone/core/sidecar-cloud/eval/{accuracy.py,prompt_leak.py}.
# Weights absent (~/.meept/models/ggml-base.en.bin) => the lane SKIPS
# LOUDLY: WARNING naming the missing path, exit 0. Never a silent pass.
# Deterministic: fixed fixtures, pinned thresholds, no network.
test-voice-eval:
	@go test -p 2 ./internal/voice/eval/ -run 'TestLaneEndToEnd' -v

# worktree-prune runs the report posture of `meept worktree prune` (plan
# 20261221-worktree-hygiene, contract C5): classifies linked worktrees and
# lists prunable ones, but REMOVES NOTHING (no --apply). Same posture as the
# closeout hook's audit step; pass --apply by hand after reviewing the report.
worktree-prune:
	@go run ./cmd/meept worktree prune


# fmt formats the Go tree in place with gofmt (apply-mode companion to the
# fmt-check gate). Walks the same scope as scripts/fmt-check.sh --write, so
# `make fmt` fixes exactly what `make fmt-check` would flag. The Flutter tree
# has its own apply target, fmt-gui.
fmt:
	@echo "Formatting Go tree (gofmt -w, same scope as fmt-check)..."
	@GOFMT="$(GOFMT)" scripts/fmt-check.sh --write
	@echo "Done. Go tree formatted; stage the result and re-commit."

# gofmt resolution for the Go format gate. Overridable:
#   make fmt-check GOFMT=/path/to/gofmt
# scripts/fmt-check.sh hard-fails when it cannot resolve gofmt, so a tree that
# cannot be checked is never reported clean.
GOFMT ?= $(shell command -v gofmt 2>/dev/null)

# fmt-check is the check-only Go formatting gate used by `make lint-ci` and
# CI. Exits non-zero when any Go file outside the excluded paths (archive/,
# third_party/, testdata/, vendor/, .worktrees/ - the same list .golangci.yml
# excludes) is not gofmt-formatted, printing every offending file first so the
# failure is actionable. Never a silent pass: a missing gofmt is a hard error.
fmt-check:
	@echo "Checking Go formatting (gofmt) across the tree..."
	@GOFMT="$(GOFMT)" scripts/fmt-check.sh
	@echo "Go formatting clean."

# Dart binary for the Flutter formatting targets. Overridable:
#   make fmt-check-gui DART=/path/to/dart
# Resolution order: `dart` on PATH, then the dart bundled with the Flutter
# SDK (flutter/bin/cache/dart-sdk/bin/dart). Empty when neither is found;
# fmt-check-gui treats that as a hard error, never a silent pass.
DART ?= $(shell command -v dart 2>/dev/null || { \
	fb=$$(command -v flutter 2>/dev/null); \
	[ -n "$$fb" ] || exit 0; \
	rp=$$(readlink -f "$$fb" 2>/dev/null || python3 -c 'import os,sys; print(os.path.realpath(sys.argv[1]))' "$$fb" 2>/dev/null || echo "$$fb"); \
	root=$$(cd "$$(dirname "$$rp")/.." 2>/dev/null && pwd); \
	cand="$$root/bin/cache/dart-sdk/bin/dart"; \
	[ -x "$$cand" ] && echo "$$cand"; \
	true; })

# fmt-gui formats the Flutter (Dart) tree in place. Run it before staging
# Dart changes; see docs/workflows/flutter_gui.md.
fmt-gui:
	@test -n "$(DART)" || { echo "Error: dart not found. Install Flutter or add dart to PATH, then retry."; exit 1; }
	@echo "Formatting Flutter tree ($(FLUTTER_UI_DIR)) with $(DART)..."
	@$(DART) format $(FLUTTER_UI_DIR)
	@echo "Done. dart format applied to $(FLUTTER_UI_DIR); stage the result and re-commit."

# fmt-check-gui is the check-only variant used by `make lint-ci` and the
# pre-commit hook. Exits non-zero when any Dart file needs formatting.
fmt-check-gui:
	@test -n "$(DART)" || { echo "Error: dart not found. Install Flutter or add dart to PATH, then run 'make fmt-gui'."; exit 1; }
	@echo "Checking Dart formatting in $(FLUTTER_UI_DIR)..."
	@$(DART) format --output=none --set-exit-if-changed $(FLUTTER_UI_DIR) || { \
		echo ""; \
		echo "FAIL: Dart files in $(FLUTTER_UI_DIR) are not formatted."; \
		echo "Run 'make fmt-gui' to format them, then stage the changes."; \
		exit 1; \
	}
	@echo "Dart formatting clean."

vet:
	@echo "Running go vet..."
	go vet ./...

.PHONY: mutexio
mutexio:
	@echo "Running mutexio analyzer..."
	@go run ./tools/analyzers/mutexio/ ./...
	@echo ""
	@echo "Tip: This same check runs automatically as a pre-commit hook"
	@echo "     (.git/hooks/pre-commit-mutexio) on staged Go packages."
	@echo "     To bypass it for a single commit, use: git commit --no-verify"

.PHONY: predid
predid:
	@echo "Running predid analyzer..."
	@go run ./tools/analyzers/predid/ ./...

.PHONY: analyzers
analyzers: mutexio predid
	@echo "All Go analyzers complete."

# graphs regenerates the connectivity graph (bus topology, RPC handlers,
# HTTP routes, WS event map) from source. Runs automatically on every
# `make build`. Use `make graphs-check` in CI to verify freshness.
.PHONY: graphs
graphs:
	@echo "Generating connectivity graphs..."
	@python3 scripts/gen-connectivity-graph.py
	@echo "Connectivity graphs written to docs/generated/"

# graphs-check verifies the generated connectivity artifacts are fresh.
#
# WIRED INTO CI: .github/workflows/code-quality.yml (job
# "generated-artifacts") runs this as a hard gate. The stale comment
# below claimed otherwise (audit M4, 2026-10-05 bughunt) — corrected.
# The generator still embeds absolute line offsets (audit F66), so any
# edit above a publish/subscribe site invalidates the artifact again:
# after editing Go source, run `make graphs` and commit the result in
# the same commit.
.PHONY: graphs-check
graphs-check:
	@python3 scripts/gen-connectivity-graph.py --check

# agents-check is the AGENTS.md size + pointer + package-table ratchet. No Go
# toolchain needed: pure Python, so it runs in CI's generated-artifacts job.
.PHONY: agents-check
agents-check:
	@python3 scripts/agents-check.py

# orphan-check is the ratchet on top of graphs-check: freshness proves the
# topology matches source; this proves no NEW orphan topic (published but
# never subscribed, or subscribed but never published) slipped in without
# its consuming side. Baseline: scripts/orphan-baseline.txt (same new-only
# policy as .githooks/pre-commit-deadcode). Keys are name-only, so line
# offsets in the generated JSON never churn the comparison.
.PHONY: orphan-check
orphan-check: graphs-check
	@python3 scripts/orphan-check.py

# audit-scripts runs the Python-based codebase audits:
#   - dart-enum-name-shadow: flags Dart extensions that shadow Enum.name/index
#     (silent footgun that broke SearchScope.name; see Round 6 findings)
#   - utf8-byte-arithmetic: flags hand-rolled ASCII case-conversion that
#     corrupts multi-byte UTF-8 (e.g., c |= 0x20 on é bytes)
.PHONY: audit-scripts
audit-scripts:
	@echo "Running audit scripts..."
	@if [ -f scripts/audit-dart-enum-name-shadow.py ]; then \
		echo "  dart-enum-name-shadow..."; \
		python3 scripts/audit-dart-enum-name-shadow.py || exit 1; \
	fi
	@if [ -f scripts/audit-utf8-byte-arithmetic.py ]; then \
		echo "  utf8-byte-arithmetic..."; \
		python3 scripts/audit-utf8-byte-arithmetic.py || exit 1; \
	fi
	@if [ -f scripts/audit-secrets-value-callers.py ]; then \
		echo "  secrets-value-callers..."; \
		python3 scripts/audit-secrets-value-callers.py || exit 1; \
	fi
	@if [ -f scripts/audit-sqlite-dsn-pragmas.py ]; then \
		echo "  sqlite-dsn-pragmas..."; \
		python3 scripts/audit-sqlite-dsn-pragmas.py || exit 1; \
	fi
	@if [ -f scripts/research-harness-lit.py ]; then \
		echo "  research-harness-lit..."; \
		python3 scripts/research-harness-lit.py --check || exit 1; \
	fi
	@echo "Audit scripts complete."

.PHONY: research-harness research-harness-check
research-harness:
	@python3 scripts/research-harness-lit.py

research-harness-check:
	@python3 scripts/research-harness-lit.py --check

mod-tidy:
	@echo "Tidying Go modules..."
	go mod tidy

update-deps:
	@echo "Updating Go dependencies..."
	go get -u ./...
	go mod tidy

# =============================================================================
# Cross-compilation
# =============================================================================

build-linux:
	@mkdir -p $(BIN_DIR)
	GOOS=linux GOARCH=amd64 go build $(GO_BUILD_FLAGS) -o $(BIN_DIR)/meept-daemon-linux-amd64 ./cmd/meept-daemon
	GOOS=linux GOARCH=amd64 go build $(GO_BUILD_FLAGS) -o $(BIN_DIR)/meept-linux-amd64 ./cmd/meept
	GOOS=linux GOARCH=arm64 go build $(GO_BUILD_FLAGS) -o $(BIN_DIR)/meept-daemon-linux-arm64 ./cmd/meept-daemon
	GOOS=linux GOARCH=arm64 go build $(GO_BUILD_FLAGS) -o $(BIN_DIR)/meept-linux-arm64 ./cmd/meept
	@echo "Linux builds complete"

build-darwin:
	@mkdir -p $(BIN_DIR)
	GOOS=darwin GOARCH=amd64 go build $(GO_BUILD_FLAGS) -o $(BIN_DIR)/meept-daemon-darwin-amd64 ./cmd/meept-daemon
	GOOS=darwin GOARCH=amd64 go build $(GO_BUILD_FLAGS) -o $(BIN_DIR)/meept-darwin-amd64 ./cmd/meept
	GOOS=darwin GOARCH=arm64 go build $(GO_BUILD_FLAGS) -o $(BIN_DIR)/meept-daemon-darwin-arm64 ./cmd/meept-daemon
	GOOS=darwin GOARCH=arm64 go build $(GO_BUILD_FLAGS) -o $(BIN_DIR)/meept-darwin-arm64 ./cmd/meept
	@echo "macOS builds complete"

build-cross: build-linux build-darwin
	@echo ""
	@echo "Cross-compilation complete:"
	@ls -lh $(BIN_DIR)/

# =============================================================================
# Service Installation
# =============================================================================

install-service:
	@$(MAKE) build
	@echo "Installing meept-daemon as a system service..."
	@./bin/meept-daemon service install && \
		echo "Service installed. Starting..." && \
		./bin/meept-daemon service start && \
		echo "Service started." || echo "Service install failed."

uninstall: uninstall-gui
	@./bin/meept-daemon service stop 2>/dev/null || true
	@./bin/meept-daemon service uninstall
	@echo "Service uninstalled (data preserved at $(MEEPT_HOME))"

uninstall-gui:
	@if [ "$$(uname)" = "Darwin" ]; then \
		echo "Removing GUI apps and Spotlight registrations..."; \
		for app in "$(APPSDIR)/Meept Client GUI.app" \
		           "$(APPSDIR)/meept_gui.app" \
		           "$(APPSDIR)/MeeptMenuBar.app" \
		           $(BIN_DIR)/meept_gui.app; do \
			if [ -d "$$app" ]; then \
				echo "  Removing Spotlight index for $$app"; \
				mdutil -i off "$$app" 2>/dev/null || true; \
				rm -rf "$$app"; \
			fi; \
		done; \
		rm -rf $(MENUBAR_DIR)/MeeptMenuBar.app $(MENUBAR_DIR)/.build; \
		echo "Flushing Spotlight cache..."; \
		mdimport -r /System/Library/Frameworks/CoreServices.framework/Frameworks/Metadata.framework/Versions/A/Support/mdimporter 2>/dev/null || mdimport ~/Applications 2>/dev/null || true; \
		echo "GUI apps removed. Spotlight may take a few minutes to update."; \
	fi

# =============================================================================
# Documentation
# =============================================================================

docs-deps:
	@echo "Checking docs dependencies..."
	@if ! python3 -c "import mkdocs" 2>/dev/null; then \
		echo "Installing docs dependencies (creating venv)..."; \
		if [ -d docs/.venv ]; then \
			. docs/.venv/bin/activate && pip install -q --no-warn-script-location -r docs/requirements.txt 2>&1 | grep -v "notice"; \
		else \
			python3 -m venv docs/.venv && . docs/.venv/bin/activate && pip install -q --no-warn-script-location -r docs/requirements.txt 2>&1 | grep -v "notice"; \
		fi; \
	else \
		echo "Docs dependencies already installed."; \
	fi

docs-serve: docs-deps
	@echo "Starting docs dev server..."
	@if [ -d docs/.venv ]; then \
		. docs/.venv/bin/activate && mkdocs serve; \
	else \
		mkdocs serve; \
	fi

docs-build: docs-deps
	@echo "Building docs..."
	@echo "Generating LLM flat doc..."
	@go run ./cmd/llmdoc -output docs/generated/llms-readme-full.txt
	@if [ -d docs/.venv ]; then \
		. docs/.venv/bin/activate && mkdocs build -d site; \
	else \
		mkdocs build -d site; \
	fi

docs-generate:
	@echo "Generating reference docs from Go source..."
	mage -d magefiles docsGenerate

# docs-check verifies docs/reference/generated/* matches the current source
# (magefiles/docs.go DocsCheck: "Returns an error if any file differs, suitable
# for use in CI") AND that docs/generated/llms-readme-full.txt matches the
# hand-written docs tree (scratch regen via cmd/llmdoc + byte compare).
#
# WIRED: code-quality.yml job "generated-artifacts" runs `make docs-check`, so
# this is a hard gate. It needs mage + gomarkdoc on PATH (the job installs
# both). Run `make docs-generate` and commit the result after changing any
# documented package's exported surface.
.PHONY: docs-check
docs-check:
	@echo "Verifying generated reference docs are fresh..."
	mage -d magefiles docsCheck

# classifier-eval-selftest exercises the eval guards that gate every acceptance
# number: the corpus<->replay disjointness guard (a leaked case refuses to
# score), the empty-ruler and degenerate-embedding refusals, the near-duplicate
# allowlist semantics, and the coverage floor boundary. It is the pin for logic
# that otherwise has none.
#
# It needs NumPy: the guard logic is stdlib, but eval_harness imports numpy at
# module level, so the CI job installs it first rather than assuming the runner
# image ships it.
.PHONY: classifier-eval-selftest
classifier-eval-selftest:
	@echo "Running classifier-eval guard self-test..."
	python3 tools/classifier-eval/m4_gold_acceptance.py --self-test

# jev-gate-eval-selftest runs the jev-command-gate eval harness selftest
# (leaf 03): offline and fixture-driven ONLY - no network, no model. It
# pins the GetRiskLevel floor reimplementation against the recorded gold,
# the teacher gate (sub-floor FAIL + student refusal / above-floor PASS),
# and the threshold freeze (contract status=frozen + manifest sha256
# match via freeze.py --check). CI-eligible (stdlib only).
.PHONY: jev-gate-eval-selftest
jev-gate-eval-selftest:
	@echo "Running jev-command-gate eval self-test..."
	python3 tools/jev-command-gate-eval/eval.py --selftest
	python3 tools/jev-command-gate-eval/freeze.py --check

# adversarial runs the e2e adversarial sweep (tools/e2e-sweep) against a LIVE
# daemon. Requires: daemon up at the endpoint, dev key at <home>/dev_key.
# Override MEEPT_SWEEP_BASE_URL / MEEPT_SWEEP_HOME for a scratch rig. Categories
# can be passed: make adversarial ARGS="INJECTION MISROUTE". Unlike
# classifier-eval-selftest this needs a live daemon, so it is NOT a CI gate.
# Offline tests exercise sweep graders, SQLite completion and local HTTP fixtures.
.PHONY: e2e-sweep-selftest
e2e-sweep-selftest:
	python3 -m unittest discover -s tools/e2e-sweep -p 'test_*.py' -v
	python3 scripts/test_e2e_chat_harness.py -v
	bash -n scripts/e2e-naive-user-chat.sh

# census-selftest pins the pre-commit-e2e Mode 2 (new-package census) gate:
# fixture battery over the MEEPT_E2E_CENSUS_STAGED_FILE / MEEPT_E2E_MANIFEST_FILE
# seams plus a scratch-repo real-index case. Pure bash+python3+git — the seam
# path exits before the affected-suite gate, so no Go toolchain is needed.
# CI member: ci.yml job "census-selftest" runs the script directly.
.PHONY: e2e-census-selftest
e2e-census-selftest:
	bash scripts/e2e-census-selftest.sh

.PHONY: adversarial
adversarial:
	@echo "Running adversarial e2e sweep against $(MEEPT_SWEEP_BASE_URL)..."
	python3 tools/e2e-sweep/run_adversarial.py $(ARGS)

.PHONY: sweep
sweep:
	@echo "Running happy-path agent sweep..."
	python3 tools/e2e-sweep/run_sweep.py $(ARGS)

# classifier-eval-hardening-test pins the two guards that had NO runner: the
# e2e sandbox remapper (a python heredoc inside scripts/e2e-naive-user-chat.sh)
# and the pre-commit-build root-artifact classifier. CI runs
# `.githooks/pre-commit` on a fresh checkout, where `git diff --cached` is
# empty, so the hook's classifier never executes there; the remapper has no
# caller at all outside a live sandbox run. The test EXTRACTS the real code
# (heredoc and bash functions) and drives it on synthetic inputs, so a revert
# of the endpoint/variable patterns, the derived-name fingerprint, or the
# classification rule turns this red. Needs bash + go (the go step asserts the
# derivation returns real `package main` basenames).
.PHONY: classifier-eval-hardening-test
classifier-eval-hardening-test:
	@echo "Running classifier-eval hardening test (remap + hook classification)..."
	python3 tools/classifier-eval/test_hardening.py

# =============================================================================
# Legacy Aliases (for backwards compatibility)
# =============================================================================

go-build: build
go-build-all: build-all
go-build-daemon: build-daemon
go-build-cli: build-cli
go-test: test
go-test-verbose: test-verbose
go-test-cover: test-cover
go-bench: bench
go-daemon: daemon
go-daemon-debug: daemon-debug
go-clean: clean
go-lint: lint
go-install: install

# =============================================================================
# macOS MenuBar App
# =============================================================================

MENUBAR_DIR := menubar
MENUBAR_BIN := $(MENUBAR_DIR)/.build/release/MeeptMenuBar
MENUBAR_APP := $(MENUBAR_DIR)/.build/Release/MeeptMenuBar.app
MENUBAR_XCODEPROJ := $(MENUBAR_DIR)/MeeptMenuBar.xcodeproj

FLUTTER_UI_DIR := ui/flutter_ui
UNAME_S := $(shell uname -s 2>/dev/null || echo Linux)
ifeq ($(UNAME_S),Darwin)
  GUI_BIN := $(BIN_DIR)/meept-gui-darwin-$(shell uname -m)
else ifeq ($(UNAME_S),Linux)
  GUI_BIN := $(BIN_DIR)/meept-gui-linux-$(shell uname -m)
else
  GUI_BIN := $(BIN_DIR)/meept-gui-windows-amd64.exe
endif

# Build using Swift Package Manager (binary output, fast)
menubar:
	@echo "Building menubar app (SPM)..."
	cd $(MENUBAR_DIR) && swift build -c release
	@echo "Built $(MENUBAR_BIN)"

# Create .app bundle structure
menubar-app: menubar
	@echo "Creating .app bundle..."
	rm -rf $(MENUBAR_APP)
	mkdir -p $(MENUBAR_APP)/Contents/MacOS
	mkdir -p $(MENUBAR_APP)/Contents/Resources
	cp $(MENUBAR_BIN) $(MENUBAR_APP)/Contents/MacOS/
	@printf '<?xml version="1.0" encoding="UTF-8"?>\n\
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">\n\
<plist version="1.0">\n\
<dict>\n\
    <key>CFBundleExecutable</key>\n\
    <string>MeeptMenuBar</string>\n\
    <key>CFBundleIdentifier</key>\n\
    <string>com.meept.menubar</string>\n\
    <key>CFBundleName</key>\n\
    <string>Meept MenuBar</string>\n\
    <key>CFBundlePackageType</key>\n\
    <string>APPL</string>\n\
    <key>CFBundleShortVersionString</key>\n\
    <string>1.0</string>\n\
    <key>CFBundleVersion</key>\n\
    <string>1</string>\n\
    <key>LSMinimumSystemVersion</key>\n\
    <string>13.0</string>\n\
    <key>LSUIElement</key>\n\
    <true/>\n\
    <key>NSPrincipalClass</key>\n\
    <string>NSApplication</string>\n\
</dict>\n\
</plist>\n' > $(MENUBAR_APP)/Contents/Info.plist
	@touch $(MENUBAR_APP)/.metadata_never_index
	@echo "Created $(MENUBAR_APP)"

menubar-clean:
	rm -rf $(MENUBAR_DIR)/.build
	rm -rf $(MENUBAR_APP)

menubar-install: menubar
	@echo "Installing menubar binary to $(APPSDIR)..."
	mkdir -p "$(APPSDIR)"
	cp $(MENUBAR_BIN) "$(APPSDIR)/MeeptMenuBar"
	@echo "Installed: $(APPSDIR)/MeeptMenuBar"

menubar-install-app-bundle: menubar-app
	@echo "Installing .app bundle to $(APPSDIR)..."
	rm -rf "$(APPSDIR)/MeeptMenuBar.app"
	cp -r $(MENUBAR_APP) "$(APPSDIR)/"
	@touch "$(APPSDIR)/MeeptMenuBar.app/.metadata_never_index"
	@rm -rf $(MENUBAR_DIR)/.build
	@echo "Installed: $(APPSDIR)/MeeptMenuBar.app"

# =============================================================================
# Flutter GUI (meept-gui)
# =============================================================================

gui-deps:
	@echo "Checking Flutter and CocoaPods dependencies..."
	@if ! command -v flutter >/dev/null 2>&1; then \
		echo "Error: Flutter is not installed. Install from https://flutter.dev"; \
		exit 1; \
	fi
	@if ! flutter --version >/dev/null 2>&1; then \
		echo "Error: Flutter is not working correctly. Run 'flutter doctor'."; \
		exit 1; \
	fi
	@echo "Flutter version: $$(flutter --version --machine 2>/dev/null | head -1 || flutter --version)"
	@echo "Resolving Flutter packages..."
	cd $(FLUTTER_UI_DIR) && flutter pub get
ifeq ($(GUI_PLATFORM),macos)
	@if ! command -v pod >/dev/null 2>&1; then \
		echo "CocoaPods not found. Installing..."; \
		sudo gem install cocoapods; \
	fi
	@echo "Running CocoaPods install for macOS Flutter app..."
	cd $(FLUTTER_UI_DIR)/macos && pod install
	@echo "Applying Swift 6 compatibility patch for flutter_tts..."
	@if [ -f "$(FLUTTER_UI_DIR)/patch-flutter-tts.sh" ]; then \
		$(FLUTTER_UI_DIR)/patch-flutter-tts.sh; \
	else \
		echo "Warning: patch-flutter-tts.sh not found, Swift 6 warnings may appear"; \
	fi
endif
	@echo "Flutter dependencies check complete."

gui-clean:
	rm -rf $(FLUTTER_UI_DIR)/build

build-gui: gui-deps dev-key
	@mkdir -p $(BIN_DIR)
	@echo "Building meept-gui for $(GUI_PLATFORM) (desktop, keyless; auto-pairs from local dev_key)..."
	cd $(FLUTTER_UI_DIR) && flutter build $(GUI_PLATFORM) --release $(FLUTTER_DART_DEFINES_NO_KEY)
ifeq ($(GUI_PLATFORM),macos)
	@echo "Setting version $(VERSION) in macOS Info.plist..."
	@# Inject version into the built app bundle's Info.plist so the
	@# Finder and Spotlight display the correct name.
	@plutil -replace CFBundleName -string "Meept Client GUI" \
	    "$(FLUTTER_UI_DIR)/build/macos/Build/Products/Release/Meept GUI Client.app/Contents/Info.plist"
	@plutil -replace CFBundleDisplayName -string "Meept Client GUI" \
	    "$(FLUTTER_UI_DIR)/build/macos/Build/Products/Release/Meept GUI Client.app/Contents/Info.plist"
	@plutil -replace CFBundleShortVersionString -string "$(VERSION)" \
	    "$(FLUTTER_UI_DIR)/build/macos/Build/Products/Release/Meept GUI Client.app/Contents/Info.plist"
	@mv "$(FLUTTER_UI_DIR)/build/macos/Build/Products/Release/Meept GUI Client.app" \
	    "$(FLUTTER_UI_DIR)/build/macos/Build/Products/Release/Meept Client GUI.app"
	@# Re-sign ad-hoc after modifying Info.plist so macOS Gatekeeper is happy
	@codesign --force --deep --sign - \
	    "$(FLUTTER_UI_DIR)/build/macos/Build/Products/Release/Meept Client GUI.app" >/dev/null 2>&1 || true
	@rm -rf $(BIN_DIR)/meept_gui.app
	@cp -r "$(FLUTTER_UI_DIR)/build/macos/Build/Products/Release/Meept Client GUI.app" $(BIN_DIR)/meept_gui.app
	@echo "Built $(BIN_DIR)/meept_gui.app ($$(du -h $(BIN_DIR)/meept_gui.app | cut -f1))"
	@touch $(BIN_DIR)/meept_gui.app/.metadata_never_index
	@rm -rf $(FLUTTER_UI_DIR)/build/macos/Build/Products/Release
else ifeq ($(GUI_PLATFORM),linux)
	cp $(FLUTTER_UI_DIR)/build/linux/x64/release/bundle/meept_ui $(GUI_BIN)
	@echo "Built $(GUI_BIN) ($$(du -h $(GUI_BIN) | cut -f1))"
else
	cp $(FLUTTER_UI_DIR)/build/windows/x64/runner/Release/meept_ui.exe $(GUI_BIN)
	@echo "Built $(GUI_BIN) ($$(du -h $(GUI_BIN) | cut -f1))"
endif

# build-gui-dist: distribution GUI build with NO embedded dev key (issue
# #59). The recipient's GUI dials localhost and pairs on first run through
# the daemon's one-time handshake (printed on the daemon console); desktop
# clients auto-pair from their own $HOME/.meept/dev_key when readable.
# build-gui/devbuild are also keyless desktop builds (same local auto-pair);
# only the explicit web-dev targets embed a key.
.PHONY: build-gui-dist
build-gui-dist: gui-deps
	@mkdir -p $(BIN_DIR)
	@echo "Building meept-gui (distribution, no embedded key) for $(GUI_PLATFORM)..."
	cd $(FLUTTER_UI_DIR) && flutter build $(GUI_PLATFORM) --release $(FLUTTER_DART_DEFINES_DIST)
ifeq ($(GUI_PLATFORM),macos)
	@plutil -replace CFBundleName -string "Meept Client GUI" \
	    "$(FLUTTER_UI_DIR)/build/macos/Build/Products/Release/Meept GUI Client.app/Contents/Info.plist"
	@plutil -replace CFBundleDisplayName -string "Meept Client GUI" \
	    "$(FLUTTER_UI_DIR)/build/macos/Build/Products/Release/Meept GUI Client.app/Contents/Info.plist"
	@plutil -replace CFBundleShortVersionString -string "$(VERSION)" \
	    "$(FLUTTER_UI_DIR)/build/macos/Build/Products/Release/Meept GUI Client.app/Contents/Info.plist"
	@mv "$(FLUTTER_UI_DIR)/build/macos/Build/Products/Release/Meept GUI Client.app" \
	    "$(FLUTTER_UI_DIR)/build/macos/Build/Products/Release/Meept Client GUI.app"
	@codesign --force --deep --sign - \
	    "$(FLUTTER_UI_DIR)/build/macos/Build/Products/Release/Meept Client GUI.app" >/dev/null 2>&1 || true
	@rm -rf $(BIN_DIR)/meept_gui.app
	@cp -r "$(FLUTTER_UI_DIR)/build/macos/Build/Products/Release/Meept Client GUI.app" $(BIN_DIR)/meept_gui.app
	@echo "Built $(BIN_DIR)/meept_gui.app (distribution, no embedded key)"
	@rm -rf $(FLUTTER_UI_DIR)/build/macos/Build/Products/Release
else ifeq ($(GUI_PLATFORM),linux)
	cp $(FLUTTER_UI_DIR)/build/linux/x64/release/bundle/meept_ui $(BIN_DIR)/meept_gui-dist
	@echo "Built $(BIN_DIR)/meept_gui-dist (distribution, no embedded key)"
else
	cp $(FLUTTER_UI_DIR)/build/windows/x64/runner/Release/meept_ui.exe $(BIN_DIR)/meept_gui-dist.exe
	@echo "Built $(BIN_DIR)/meept_gui-dist.exe (distribution, no embedded key)"
endif

# check-gui-install-hygiene: guard the SEC-4 contract (UAC 2026-12-28).
# Static half: no install/package build line may invoke the key-embedding
# build-gui (it must use build-gui-dist, empty MEEPT_DEV_API_KEY). Artifact
# half: when a built GUI app bundle, installed bundle, or web build and the
# dev key both exist, the key bytes must not appear in any of them. Runs
# without building anything.
.PHONY: check-gui-install-hygiene
check-gui-install-hygiene:
	@mk="$(lastword $(MAKEFILE_LIST))"; \
	if grep -nE '^[[:space:]]*@?\$$\(MAKE\)[[:space:]]+.*build-gui([^-A-Za-z0-9_]|$$)' "$$mk" | grep -q .; then \
		echo "FAIL: install/package build line uses key-embedding build-gui (must be build-gui-dist)"; \
		grep -nE '^[[:space:]]*@?\$$\(MAKE\)[[:space:]]+.*build-gui([^-A-Za-z0-9_]|$$)' "$$mk"; \
		exit 1; \
	fi; \
	if grep -nF '&& flutter build' "$$mk" | grep -F '$$(FLUTTER_DART_DEFINES)' | grep -vF 'grep -nF' | grep -q .; then \
		echo "FAIL: desktop GUI build embeds the dev key (use FLUTTER_DART_DEFINES_NO_KEY or FLUTTER_DART_DEFINES_DIST)"; \
		grep -nF '&& flutter build' "$$mk" | grep -F '$$(FLUTTER_DART_DEFINES)' | grep -vF 'grep -nF'; \
		exit 1; \
	fi; \
	echo "  PASS: desktop/install GUI builds use key-free defines"; \
	if [ ! -r "$(MEEPT_HOME)/dev_key" ]; then \
		echo "  SKIP artifact scan: unreadable $(MEEPT_HOME)/dev_key"; \
		exit 0; \
	fi; \
	key=$$(tr -d '[:space:]' < "$(MEEPT_HOME)/dev_key"); \
	if [ -z "$$key" ]; then \
		echo "  SKIP artifact scan: empty $(MEEPT_HOME)/dev_key"; \
		exit 0; \
	fi; \
	scanned=0; failed=0; \
	for p in "$(BIN_DIR)/meept_gui.app" "$(DESTDIR)$(APPSDIR)/Meept Client GUI.app" "$(FLUTTER_UI_DIR)/build/web"; do \
		if [ -d "$$p" ]; then \
			scanned=$$((scanned + 1)); \
			if LC_ALL=C grep -rqF -- "$$key" "$$p" 2>/dev/null; then \
				echo "FAIL: $$p embeds the installation dev key"; \
				failed=1; \
			else \
				echo "  PASS: $$p carries no embedded dev key"; \
			fi; \
		fi; \
	done; \
	if [ "$$failed" -ne 0 ]; then exit 1; fi; \
	if [ "$$scanned" -eq 0 ]; then \
		echo "  SKIP artifact scan: no GUI app bundle or web build present"; \
	fi

# =============================================================================
# meept-lite (minimalistic TUI client)
# =============================================================================

LITE := $(BIN_DIR)/meept-lite

build-lite:
	@mkdir -p $(BIN_DIR)
	@echo "Building meept-lite..."
	go build $(GO_BUILD_FLAGS) -o $(LITE) ./cmd/meept-lite
	@echo "Built $(LITE) ($$(du -h $(LITE) | cut -f1))"

install-lite: build-lite
	@echo "Installing meept-lite to GOPATH/bin..."
	go install $(GO_BUILD_FLAGS) ./cmd/meept-lite
	@echo "Installed meept-lite to $$(go env GOPATH)/bin/meept-lite"


# Flutter Web Development
gui-web:
	@echo "Building Flutter web app..."
	cd $(FLUTTER_UI_DIR) && flutter build web --release
	@echo "Built $(FLUTTER_UI_DIR)/build/web"

gui-web-run:
	@echo "Starting Flutter web dev server with hot reload..."
	@echo ""
	@echo "============================================"
	@echo "  Meept Flutter Web Dev Server"
	@echo "============================================"
	@echo ""
	@echo "  Dev URL: http://localhost:59714"
	@echo "  API:     https://localhost:8081/api/v1"
	@echo ""
	@echo "  Hot reload: press 'r'  (in THIS terminal, not the browser)"
	@echo "  Hot restart: press 'R'  (in THIS terminal, not the browser)"
	@echo "  Quit: press 'q'"
	@echo ""
	@echo "  Chrome opens with renderer throttling disabled so 'R'"
	@echo "  keeps working while the tab is in the background."
	@echo ""
	@if ! curl -sk https://localhost:8081/health > /dev/null 2>&1; then \
		echo "  [!] WARNING: Daemon not detected on port 8081"; \
		echo "  The app will not work without the daemon running."; \
		echo ""; \
		echo "  Fix: Run 'make daemon' in another terminal"; \
		echo "       Or enable HTTP in ~/.meept/meept.json5:"; \
		echo ""; \
		echo "       transport: {"; \
		echo "         http: { enabled: true, addr: \"127.0.0.1:8081\" }"; \
		echo "       }"; \
		echo ""; \
		echo "       Loopback only (127.0.0.1, not \":8081\"). The GUI"; \
		echo "       endpoint must equal transport.http.addr exactly."; \
		echo ""; \
		echo "  Continuing anyway..."; \
		echo ""; \
	else \
		echo "  [OK] Daemon detected on port 8081"; \
		echo ""; \
	fi
	cd $(FLUTTER_UI_DIR) && flutter run -d chrome --web-port=59714 $(FLUTTER_DART_DEFINES) \
		--web-browser-flag=--disable-renderer-backgrounding \
		--web-browser-flag=--disable-backgrounding-occluded-windows \
		--web-browser-flag=--disable-background-timer-throttling

gui-dev-server:
	@echo "  localcert        Generate trusted SSL cert for localhost (requires mkcert)"
	@echo "  localcert-install Install mkcert and local CA (one-time setup)"
	@echo "Starting Flutter web dev server (web-server target)..."
	@echo "Open http://localhost:59714 in your browser"
	cd $(FLUTTER_UI_DIR) && flutter run -d web-server --web-port=59714 $(FLUTTER_DART_DEFINES)

# webui: Alias for gui-web-run - Flutter web development with hot reload
# Opens Chrome at http://localhost:59714 for fast UI iteration without recompilation.
.PHONY: webui
webui: gui-web-run 

# =============================================================================
# Full Uninstall - Remove installed binaries and apps (data is preserved)
# =============================================================================

uninstall-all: uninstall uninstall-gui
	@echo "Uninstalling all Meept components..."
	@echo ""
	@echo "Removing Go binaries from $(BINDIR)..."
	rm -f $(BINDIR)/meept
	rm -f $(BINDIR)/meept-daemon
	rm -f $(BINDIR)/meept-lite
	rm -f $(BINDIR)/meept-gui
	@echo "Removing local build artifacts..."
	rm -rf $(BIN_DIR)/meept
	rm -rf $(BIN_DIR)/meept-daemon
	rm -rf $(BIN_DIR)/meept-lite
	rm -rf $(BIN_DIR)/meept_gui.app
	rm -rf $(BIN_DIR)/meept_ui.app
	@echo ""
	@echo "Uninstall complete. Configuration and data were PRESERVED at $(MEEPT_HOME)."
	@echo "To delete that data, run: make uninstall-data CONFIRM_DELETE_HOME=1"
	@echo "Note: Flutter build cache not removed. Run 'cd ui/flutter_ui && flutter clean' if needed."

# -----------------------------------------------------------------------------
# uninstall-data: destructive, explicit opt-in. Refuses an empty, root, home,
# or otherwise suspicious MEEPT_HOME value and requires CONFIRM_DELETE_HOME=1.
# -----------------------------------------------------------------------------
.PHONY: uninstall-data
uninstall-data:
	@home="$(MEEPT_HOME)"; \
	case "$$home" in \
		""|"/"|"$$HOME"|"$$HOME/"|"."|".."|"/tmp"|"/var"|"/usr"|"/etc") \
			echo "WARNING: refusing to delete MEEPT_HOME='$$home'; it is empty or a protected path." >&2; \
			exit 1;; \
	esac; \
	case "$$home" in */) home="$${home%/}";; esac; \
	case "$$home" in \
		*"/.meept"|*"/meept-home"|*"/meept-e2e") ;; \
		*) echo "WARNING: MEEPT_HOME='$$home' does not look like a Meept data directory; refusing." >&2; \
		   exit 1;; \
	esac; \
	if [ "$(CONFIRM_DELETE_HOME)" != "1" ]; then \
		echo "WARNING: this command PERMANENTLY DELETES $$home — sessions, tasks, queue, plans, metrics, projects, memory, skills, plugins, and workspaces." >&2; \
		echo "Re-run with CONFIRM_DELETE_HOME=1 after backing up any data you need." >&2; \
		exit 1; \
	fi; \
	echo "WARNING: DELETING $$home and ALL Meept data in it. This cannot be undone." >&2; \
	rm -rf -- "$$home"; \
	echo "Deleted $$home."

# =============================================================================
# OpenAPI SDK Generation
# =============================================================================

SDK_DIR := sdk

.PHONY: sdk-generate sdk-generate-go sdk-generate-dart sdk-clean sdk-test check-java-17

# Generate all SDKs from OpenAPI spec
sdk-generate: sdk-generate-go sdk-generate-dart
	@echo ""
	@echo "SDK generation complete."
	@echo "  Go SDK:  $(SDK_DIR)/go/"
	@echo "  Dart SDK: $(SDK_DIR)/dart/"

# Verify Java 17+ is available (required by openapi-generator-cli)
check-java-17:
	@command -v java >/dev/null 2>&1 || { \
		echo "Error: Java 17+ required by openapi-generator-cli but 'java' not found."; \
		echo "Install with 'brew install openjdk@17' (macOS) or your system package manager."; \
		exit 1; }
	@JAVA_VERSION=$$(java -version 2>&1 | awk -F[\".] -v RS='\n' '/version/ { \
		v=$$2; \
		if (v == "1") { print $$3; exit } \
		else { print v; exit } }'); \
	if [ -z "$$JAVA_VERSION" ] || [ "$$JAVA_VERSION" -lt 17 ]; then \
		echo "Error: Java 17+ required, found major version $$JAVA_VERSION."; \
		echo "Upgrade with 'brew install openjdk@17' (macOS) or your system package manager."; \
		exit 1; fi
	@echo "Java version OK (major version $$JAVA_VERSION)"

# Generate Go SDK
sdk-generate-go: check-java-17
	@echo "Generating Go SDK..."
	@mkdir -p $(SDK_DIR)/go
	@openapi-generator-cli generate \
		-i docs/reference/http-api/openapi.yaml \
		-g go \
		-o $(SDK_DIR)/go \
		--skip-validate-spec \
		--additional-properties=packageName=meeptclient,packageVersion=0.2.0,generateInterfaces=true,interfaceMode=deferentially
	@echo "Go SDK generated at $(SDK_DIR)/go/"

# Generate Dart SDK (dart-dio: package:dio based, typed responses)
# Automatically runs build_runner to regenerate built_value serializers.
sdk-generate-dart: check-java-17
	@echo "Generating Dart SDK (dart-dio)..."
	@mkdir -p $(SDK_DIR)/dart
	@openapi-generator-cli generate \
		-i docs/reference/http-api/openapi.yaml \
		-g dart-dio \
		-o $(SDK_DIR)/dart \
		--skip-validate-spec \
		--additional-properties=packageName=meept_client,pubspecVersion=0.3.0,pubName=meept_client,useNullSafety=true,clientName=MeeptClient
	@cd $(SDK_DIR)/dart && dart pub get
	@cd $(SDK_DIR)/dart && dart run build_runner build --delete-conflicting-outputs
	@echo "Dart SDK generated at $(SDK_DIR)/dart/"

# Clean generated SDKs
sdk-clean:
	@echo "Cleaning generated SDKs..."
	rm -rf $(SDK_DIR)/go $(SDK_DIR)/dart
	@echo "SDKs cleaned."

# Test SDKs compile
sdk-test: sdk-test-go sdk-test-dart

sdk-test-go:
	@echo "Testing Go SDK compiles..."
	cd $(SDK_DIR)/go && go build ./...
	@echo "Go SDK compiles OK"

sdk-test-dart:
	@echo "Testing Dart SDK compiles..."
	cd $(SDK_DIR)/dart && flutter pub get && dart analyze
	@echo "Dart SDK compiles OK"

# Slash Commands:
#  install-commands  Install pre-built slash command templates
#  commands-clean    Remove installed command templates

.PHONY: install-commands commands-clean

install-commands:
	@echo "Installing slash command templates..."
	@mkdir -p $(MEEPT_HOME)/commands
	@cp config/commands/*.md $(MEEPT_HOME)/commands/ 2>/dev/null || true
	@echo "Commands installed to $(MEEPT_HOME)/commands/"
	@echo "Available commands: research, qa-docker, playwright-test"

commands-clean:
	@echo "Removing installed command templates..."
	@rm -rf $(MEEPT_HOME)/commands
	@echo "Commands removed. To reinstall: make install-commands"

# =============================================================================
# Local SSL Certificates (mkcert)
# =============================================================================

.PHONY: localcert localcert-check localcert-install

localcert-check:
	@echo "Checking for mkcert..."
	@command -v mkcert >/dev/null 2>&1 || { \
		echo "mkcert not found. Install with: brew install mkcert nss"; \
		exit 1; \
	}
	@echo "mkcert found: $$(mkcert --version)"

localcert-install:
	@echo "Installing mkcert local CA..."
	@command -v mkcert >/dev/null 2>&1 || { \
		echo "Installing mkcert..."; \
		brew install mkcert nss; \
	}
	@mkcert -install
	@echo "Local CA installed. You can now generate trusted certs."

# localcert: Generate locally-trusted SSL certificate for localhost
# This eliminates browser certificate warnings when running the Flutter web UI.
# Requires mkcert: brew install mkcert nss
localcert: localcert-check
	@echo "Generating trusted SSL certificate for localhost..."
	@mkdir -p $(MEEPT_HOME)/tls
	@mkcert -cert-file $(MEEPT_HOME)/tls/cert.pem \
		-key-file $(MEEPT_HOME)/tls/key.pem \
		localhost 127.0.0.1 ::1
	@echo ""
	@echo "Certificate generated:"
	@echo "  Cert: $(MEEPT_HOME)/tls/cert.pem"
	@echo "  Key:  $(MEEPT_HOME)/tls/key.pem"
	@echo ""
	@echo "Restart the daemon to use the new certificate:"
	@echo "  meept-daemon -f"
	@echo ""
	@echo "Your browser will now trust the certificate without warnings."

.PHONY: selflock
selflock:
	@echo "Running selflock analyzer (detects self-deadlock patterns)..."
	@go run ./tools/analyzers/selflock/ ./... || (echo "" && \
		echo "SELF-DEADLOCK PATTERN DETECTED" && \
		echo "This usually means:" && \
		echo "  1. obj.Lock() followed by obj.MethodWithInternalLock()" && \
		echo "  2. obj.Lock() followed by store.Update(obj) with callback" && \
		echo "" && \
		echo "See: .claude/skills/go-mutex-self-deadlock-store-callback/SKILL.md" && \
		echo "     https://go.dev/doc/effective_go#concurrency" && \
		exit 1)

analyzers: selflock

# =============================================================================
# Classifier Benchmark
# =============================================================================

# Model-vs-model classification benchmark on the labeled corpus.
#   make classifier-test MODELS="--model-a /path/A --model-b /path/B" BASE_URL=http://127.0.0.1:18081
.PHONY: classifier-test
classifier-test:
	@mkdir -p $(BIN_DIR)
	@go build -o $(BIN_DIR)/meept-classifier-test ./cmd/meept-classifier-test
	@./$(BIN_DIR)/meept-classifier-test $(MODELS) --base-url $(BASE_URL) --name classifier-eval-$(shell date +%Y%m%d-%H%M)

# =============================================================================
# Comparison Prep
# =============================================================================

compare-prep:
	@CLEAN="$(CLEAN)" bash scripts/compare-prep.sh

# =============================================================================
# E2E Regression
# =============================================================================

# Naive-user chat regression: boots a scratch daemon (temp state dir, temp
# socket, probed port — never the live daemon), replays the 4-turn transcript,
# asserts reply honesty/continuity/artifact contracts (A1-A6).
#   make e2e-chat              # run once
#   make e2e-chat E2E_ARGS="--keep"   # keep the scratch workdir for forensics
#   MEEPT_E2E_TURN_TIMEOUT=540 make e2e-chat  # raise per-turn timeout
.PHONY: e2e-chat
e2e-chat:
	@bash scripts/e2e-naive-user-chat.sh $(E2E_ARGS)

# Hermetic Go e2e suites (e2e/): fresh binaries, sandboxed HOME/MEEPT_HOME,
# fake LLM — never touches ~/.meept or the live daemon.
#   make e2e-fast                  # all suites
#   make e2e-fast-area AREA=smoke  # one suite dir (e2e/suites/<AREA>)
#   make e2e-affected              # only suites affected by the working diff
#                                  # (scripts/e2e-affected.sh --from-diff)
#
# e2e-clean-tmp removes $TMPDIR/meept* scratch dirs older than 1 day
# (crash leftovers; live harness dirs have fresh mtimes and survive). It
# covers every known scratch prefix: meept-e2e-*, meept-build-*,
# meept-branch-*, meept-bench-*, meept-scratch-rig.*. The refcounted harness
# (e2e/harness/daemon.go) cleans up after itself; this is the belt-and-braces
# sweep, run automatically before each e2e target and standalone when needed.
.PHONY: e2e-clean-tmp
e2e-clean-tmp:
	@if [ -n "$${TMPDIR:-}" ] && [ -d "$$TMPDIR" ]; then \
		found=$$(find "$$TMPDIR" -maxdepth 1 \( -name 'meept-e2e-*' -o -name 'meept-build-*' -o -name 'meept-branch-*' -o -name 'meept-bench-*' -o -name 'meept-scratch-rig.*' \) -type d -mtime +1 2>/dev/null); \
		if [ -n "$$found" ]; then \
			echo "WARNING: e2e-clean-tmp removes every $$TMPDIR/meept* scratch dir older than 1 day (meept-e2e-*, meept-build-*, meept-branch-*, meept-bench-*, meept-scratch-rig.*); this DELETES stale scratch builds and their sqlite dbs."; \
			echo "e2e-clean-tmp: removing stale scratch dirs:"; \
			echo "$$found" | head -5; \
			printf '%s\n' "$$found" | xargs rm -rf; \
		else \
			echo "e2e-clean-tmp: no stale meept* scratch dirs"; \
		fi; \
	fi

# tmp-status is read-only: it prints a table of every /tmp/meept* entry with
# its human-readable size, age in days, and whether a live process references
# it — nothing is deleted. tmp-clean is interactive: the helper prints the
# list, asks for confirmation in its own UI, and deletes only approved entries
# (guarded by age and live-process checks).
.PHONY: tmp-status tmp-clean
tmp-status:
	@python3 scripts/meept-tmp-audit.py --status

tmp-clean:
	@python3 scripts/meept-tmp-audit.py --clean

.PHONY: e2e-fast e2e-fast-area e2e-affected e2e-affected-area
# -count=1 on both Go targets: the tier is hermetic and cheap to re-run, so
# a cached test result (go's test binary cache) is never what CI or a
# release gate should trust. e2e-affected gets the same flag from
# scripts/e2e-affected.sh.
e2e-fast: e2e-clean-tmp
	go test -tags e2e -count=1 ./e2e/... -p 2

# CI shard targets (scripts/ci-shard.py; docs/plans/20261230-ci-immediate-wins).
# CI_SHARD_TOTAL=0 (default) makes ci-shard.py exit 2 - inert unless the
# caller passes a shard count. The unsharded local targets above are unchanged.
.PHONY: e2e-fast-shard go-test-shard go-test-race-shard test-affected
# PR affected-selection file seams (scripts/go-affected.py,
# scripts/e2e-affected-packages.py): when GO_TEST_PACKAGES_FILE /
# E2E_PACKAGES_FILE is set AND the file exists, the shard partitions THAT
# newline-separated package list instead of the full `go list` universe. An
# EMPTY file is a valid "nothing affected" selection (the shard exits 0
# without running go test). Unset variable or missing file (selector failed,
# or a push to main) falls back to the full universe - fail-open by
# construction. ci-shard.py exit 4 (empty shard after partitioning) is a
# no-op success, not a failure.
e2e-fast-shard: e2e-clean-tmp
	@src="$(E2E_PACKAGES_FILE)"; \
	if [ -n "$$src" ] && [ -f "$$src" ]; then :; else \
		src="$${TMPDIR:-/tmp}/meept-e2e-pkgs-$$$$.txt"; \
		go list -tags e2e ./e2e/... > "$$src" || exit $$?; \
	fi; \
	rc=0; \
	pkgs=$$(python3 scripts/ci-shard.py select --total $(CI_SHARD_TOTAL) --index $(CI_SHARD_INDEX) --weights $(CI_SHARD_WEIGHTS) --packages "$$src") || rc=$$?; \
	if [ "$$rc" -eq 4 ]; then \
		echo "e2e-fast-shard: shard $(CI_SHARD_INDEX)/$(CI_SHARD_TOTAL) has no selected suites"; \
		exit 0; \
	fi; \
	if [ "$$rc" -ne 0 ]; then exit "$$rc"; fi; \
	go test -tags e2e -count=1 -p 2 $$pkgs

go-test-shard:
	@src="$(GO_TEST_PACKAGES_FILE)"; \
	if [ -n "$$src" ] && [ -f "$$src" ]; then :; else \
		src="$${TMPDIR:-/tmp}/meept-go-pkgs-$$$$.txt"; \
		go list ./... > "$$src" || exit $$?; \
	fi; \
	rc=0; \
	pkgs=$$(python3 scripts/ci-shard.py select --total $(CI_SHARD_TOTAL) --index $(CI_SHARD_INDEX) --weights $(CI_SHARD_WEIGHTS) --packages "$$src") || rc=$$?; \
	if [ "$$rc" -eq 4 ]; then \
		echo "go-test-shard: shard $(CI_SHARD_INDEX)/$(CI_SHARD_TOTAL) has no selected packages"; \
		exit 0; \
	fi; \
	if [ "$$rc" -ne 0 ]; then exit "$$rc"; fi; \
	go test -short -count=1 $(GO_TEST_PACKAGE_FLAGS) $$pkgs

# Local PR-style inner loop: run only the Go packages the WORKING diff can
# affect (scripts/go-affected.py --from-diff). CI uses the same selector on
# pull_request and stays on the full universe for pushes to main.
test-affected:
	@pkgs=$$(python3 scripts/go-affected.py --from-diff | tr '\n' ' '); \
	if [ -z "$$pkgs" ]; then echo "test-affected: no Go package affected by the working diff"; exit 0; fi; \
	go test -short -count=1 $(GO_TEST_PACKAGE_FLAGS) $$pkgs

go-test-race-shard:
	@pkgs=$$(go list $(RACE_PACKAGE_PATTERNS) | python3 scripts/ci-shard.py select --total $(CI_SHARD_TOTAL) --index $(CI_SHARD_INDEX) --weights $(CI_SHARD_WEIGHTS) --packages -) && \
	[ -n "$$pkgs" ] && go test -race -count=1 $(GO_TEST_PACKAGE_FLAGS) $$pkgs

e2e-fast-area: e2e-clean-tmp
	@if [ -z "$(AREA)" ]; then \
		echo "usage: make e2e-fast-area AREA=<suite dir under e2e/suites>"; \
		exit 2; \
	fi
	go test -tags e2e -count=1 ./e2e/suites/$(AREA)/... -p 2

e2e-affected: e2e-clean-tmp
	bash scripts/e2e-affected.sh --from-diff

# One affected tier by NAME, regardless of the diff — the way to run a
# suite CI runs. AREA=gui-flows dispatches to the Dart tier (flutter test)
# via the manifest's suites[].runner/command/workdir; any other name runs
# its Go dir under e2e/suites/. This is the entry point the CI e2e-gui job
# calls, so the Flutter suite is reachable without a local diff.
e2e-affected-area:
	@if [ -z "$(AREA)" ]; then \
		echo "usage: make e2e-affected-area AREA=<suite name from e2e/manifest.json>"; \
		exit 2; \
	fi
	@python3 -c "import json,sys; m=json.load(open('e2e/manifest.json')); \
	sys.exit(0 if any(s['name']=='$(AREA)' for s in m['suites']) else \
	print('unknown suite: $(AREA) (see e2e/manifest.json suites[])') or 1)"
	@runner="$$(python3 -c "import json; m=json.load(open('e2e/manifest.json')); \
	print(next(s.get('runner','go') for s in m['suites'] if s['name']=='$(AREA)'))")"; \
	if [ "$$runner" = "dart" ]; then \
		cmd=$$(python3 -c "import json,shlex; m=json.load(open('e2e/manifest.json')); \
	s=next(s for s in m['suites'] if s['name']=='$(AREA)'); \
	print(' '.join(shlex.quote(c) for c in (s.get('command') or ['flutter','test'])))"); \
		dir=$$(python3 -c "import json; m=json.load(open('e2e/manifest.json')); \
	print(next(s for s in m['suites'] if s['name']=='$(AREA)').get('workdir','.'))"); \
		echo "make e2e-affected-area: dart tier — $$cmd (in $$dir)"; \
		cd "$$dir" && $$cmd; \
	else \
		go test -tags e2e -count=1 -p 2 ./e2e/suites/$(AREA)/...; \
	fi

# Flutter feature/widget unit tests (the non-e2e Dart tier). The gui-flows
# suite above runs only test/e2e, so test/features/** gated nothing in CI
# (audit G-1: 1,174 pin lines from 7f04797bf + b5b68e76c). This target is
# what the CI e2e-gui job runs to make them live (its last step in
# .github/workflows/code-quality.yml). `pairing` and `settings` stay outside
# this directory list — widening it is a coverage change owned by those
# suites, not this target (both dirs are green locally: 68 tests). Every
# listed directory, including test/features/home/drawer_tasks_tree_test.dart,
# is green here.
FLUTTER_FEATURE_DIRS := activity agents calendar changes chat home intake \
	memory metrics plans prompts queue reflection search skills tasks tools voice
test-flutter-features:
	cd ui/flutter_ui && flutter test $(addprefix test/features/,$(FLUTTER_FEATURE_DIRS))

# Flutter static analysis gate (#529 / #538): `flutter analyze --no-pub`
# exits non-zero on analyzer errors, warnings AND infos, so a warning/info
# cannot land silently. Wired into the CI e2e-gui job before the Dart tests.
.PHONY: flutter-analyze
flutter-analyze:
	cd $(FLUTTER_UI_DIR) && flutter analyze --no-pub

# Dart deadcode gate: fails on a public widget/class that nothing outside its
# declaring file can name while nothing in the tree imports that file - the
# branches_panel/changes_panel/memory_review_panel shape (three panels went
# fully unreferenced and nothing failed: the deadcode gate was Go-only and
# `dart analyze` does not report an unused public class). Source scan only, no
# build, ~3s. Reviewed exemptions: ui/flutter_ui/test/qa/dart_deadcode_allowlist.txt
# (`Symbol  # reason`; a reasonless or stale line fails). Wired into
# .githooks/pre-commit-dart-deadcode (pre-commit entry 24) and the CI e2e-gui
# job. Runs with --no-pub like flutter-analyze, so it relies on the package
# config CI has already resolved by the time it runs.
.PHONY: flutter-deadcode
flutter-deadcode:
	cd $(FLUTTER_UI_DIR) && flutter test --no-pub test/qa/dart_deadcode_test.dart

# Golden fixture regeneration (investigate-then-regenerate; docs/plans/
# 20261031-trajectory-golden-ci). The helper runs the owning
# trajectory-golden suite FIRST and refuses to overwrite the fixture when
# the suite cannot run or fails - a golden diff is investigated, never
# blind-regenerated. FORCE=1 skips only the investigation print, never
# the suite gate.
#
#   make golden-regenerate SCENARIO=trajectory-golden-basic
#   make golden-regenerate-all
.PHONY: golden-regenerate golden-regenerate-all
golden-regenerate:
	if [ -z "$(SCENARIO)" ]; then \
		echo "usage: make golden-regenerate SCENARIO=<fixture stem under e2e/fixtures/golden>"; \
		exit 2; \
	fi
	if [ ! -f "e2e/fixtures/golden/$(SCENARIO).golden.json" ]; then \
		echo "golden-regenerate: no fixture e2e/fixtures/golden/$(SCENARIO).golden.json (known scenarios: e2e/fixtures/golden/*.golden.json)"; \
		exit 2; \
	fi
	MEEPT_GOLDEN_REGEN_SCENARIO="$(SCENARIO)" \
	MEEPT_GOLDEN_REGEN_GOLDEN_DIR="e2e/fixtures/golden" \
	MEEPT_GOLDEN_REGEN_SUITE_DIR="e2e/suites/trajectory-golden" \
	$(if $(FORCE),MEEPT_GOLDEN_REGEN_FORCE=1,) \
	go test -tags e2e -count=1 -p 2 ./e2e/harness/ -run '^TestGoldenRegenDispatch$$' -v

golden-regenerate-all:
	@fixtures=$$(find e2e/fixtures/golden -name '*.golden.json' -type f 2>/dev/null); \
	if [ -z "$$fixtures" ]; then \
		echo "golden-regenerate-all: no *.golden.json fixtures in e2e/fixtures/golden"; \
		exit 2; \
	fi; \
	for f in $$fixtures; do \
		s=$$(basename "$$f" .golden.json); \
		$(MAKE) --no-print-directory golden-regenerate SCENARIO="$$s" || exit 1; \
	done
