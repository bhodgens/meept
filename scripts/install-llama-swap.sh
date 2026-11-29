#!/usr/bin/env bash
#
# install-llama-swap.sh -- meept-scoped llama-swap dependency (install + version gate).
#
# meept uses `llama-swap` (github.com/mostlygeek/llama-swap, MIT) as the local
# model router: one HTTP front door that starts, stops, and swaps llama.cpp
# server processes on demand per requested model. It is OPTIONAL local-model
# infrastructure -- like models, unlike Go modules: a machine that never runs
# local models must not fail `make deps` just because the binary is absent.
#
# This script keeps meept's own copy under its dependency prefix:
#
#   $MEEPT_DEPS/llama-swap/bin/llama-swap   installed layout (this script)
#
# Subcommands:
#   check     resolve llama-swap, print its version, FAIL below the floor
#             only under LLAMA_SWAP_REQUIRE=1; absence alone is advisory
#   install   idempotently install llama-swap >= the floor into the prefix
#   path      print the meept prefix bin dir
#   version   print the resolved binary's release number (empty if unresolved)
#   help
#
# Environment:
#   MEEPT_HOME                default: $HOME/.meept
#   MEEPT_DEPS                default: $MEEPT_HOME/deps
#   LLAMA_SWAP_PREFIX         default: $MEEPT_DEPS/llama-swap
#   LLAMA_SWAP_MIN_RELEASE    default: 277 (upstream release v277, 2026-11)
#   LLAMA_SWAP_REPO           default: https://github.com/mostlygeek/llama-swap
#   LLAMA_SWAP_REINSTALL=1    force install even when the prefix is current
#   LLAMA_SWAP_REQUIRE=1      `check` fails when no llama-swap is found at all
#   LLAMA_SWAP_VERBOSE=1      also print the raw `llama-swap --version` output
#
# Upstream ships a single static binary per OS/arch as a tarball, named
# llama-swap_<release>_<os>_<arch>.tar.gz (darwin amd64/arm64, linux
# amd64/arm64). `llama-swap --version` prints:
#
#   version: 126 (591a9cdf...), built at 2025-06-16T23:53:50Z
#
# The leading integer after "version: " is the release number compared
# against LLAMA_SWAP_MIN_RELEASE.
#
# check mode makes NO network requests: it only looks on PATH and inside
# the prefix. Only `install` touches the network.
#
# ASCII only. bash >= 3.2 (macOS system bash).
set -euo pipefail

MEEPT_HOME="${MEEPT_HOME:-$HOME/.meept}"
MEEPT_DEPS="${MEEPT_DEPS:-$MEEPT_HOME/deps}"
LLAMA_SWAP_PREFIX="${LLAMA_SWAP_PREFIX:-$MEEPT_DEPS/llama-swap}"
LLAMA_SWAP_MIN_RELEASE="${LLAMA_SWAP_MIN_RELEASE:-277}"
LLAMA_SWAP_REPO="${LLAMA_SWAP_REPO:-https://github.com/mostlygeek/llama-swap}"

BIN_NAME="llama-swap"

# prefix_bin is the canonical installed-binary directory.
prefix_bin() { printf '%s/bin\n' "$LLAMA_SWAP_PREFIX"; }

# resolved_bin prints the path of the first usable llama-swap binary:
# the meept prefix first, then PATH. No network access.
resolved_bin() {
	local candidate
	candidate="$(prefix_bin)/$BIN_NAME"
	if [ -x "$candidate" ]; then
		printf '%s\n' "$candidate"
		return 0
	fi
	if command -v "$BIN_NAME" >/dev/null 2>&1; then
		command -v "$BIN_NAME"
		return 0
	fi
	return 1
}

# release_number extracts the integer release number from `llama-swap
# --version` output. Two observed shapes: "version: 126 (...)" (older) and
# "version: v277 (1112737), built at ..." (v277+, the tag rides in the
# version token). Both -> 126 / 277. Empty on no match.
release_number() {
	local out
	out="$("$1" --version 2>/dev/null || true)"
	# GNU/bsd grep -o difference-safe: use sed on the whole output.
	# Optional leading v (or ^) before the digits: [v^]*.
	printf '%s\n' "$out" | sed -n 's/^version:[[:space:]]*[v^]*\([0-9][0-9]*\).*$/\1/p' | head -n 1
}

cmd_check() {
	local bin release
	if ! bin="$(resolved_bin)"; then
		if [ "${LLAMA_SWAP_REQUIRE:-0}" = "1" ]; then
			echo "MISSING: no llama-swap found (looked in $(prefix_bin) and on PATH); LLAMA_SWAP_REQUIRE=1 is set, failing." >&2
			exit 1
		fi
		echo "MISSING: no llama-swap found (looked in $(prefix_bin) and on PATH)."
		echo "llama-swap is OPTIONAL for meept (local-model routing only); skipping."
		echo "Install it with: make deps-llama-swap"
		return 0
	fi

	release="$(release_number "$bin")"
	if [ -z "$release" ]; then
		if [ "${LLAMA_SWAP_REQUIRE:-0}" = "1" ]; then
			echo "UNKNOWN: $bin --version output did not include a release number; LLAMA_SWAP_REQUIRE=1 is set, failing." >&2
			exit 1
		fi
		echo "UNKNOWN: $bin did not report a parseable release number; treating as advisory (set LLAMA_SWAP_REQUIRE=1 to hard-fail)."
		if [ "${LLAMA_SWAP_VERBOSE:-0}" = "1" ]; then
			"$bin" --version || true
		fi
		return 0
	fi

	if [ "$release" -lt "$LLAMA_SWAP_MIN_RELEASE" ]; then
		echo "OLD: $bin reports release $release, below the floor $LLAMA_SWAP_MIN_RELEASE (v$LLAMA_SWAP_MIN_RELEASE)."
		if [ "${LLAMA_SWAP_REQUIRE:-0}" = "1" ]; then
			echo "LLAMA_SWAP_REQUIRE=1 is set, failing." >&2
			exit 1
		fi
		echo "llama-swap is OPTIONAL for meept; set LLAMA_SWAP_REQUIRE=1 to make this a hard failure."
		echo "Update it with: make deps-llama-swap LLAMA_SWAP_REINSTALL=1"
		return 0
	fi

	echo "OK: $bin release $release >= floor $LLAMA_SWAP_MIN_RELEASE"
	if [ "${LLAMA_SWAP_VERBOSE:-0}" = "1" ]; then
		"$bin" --version || true
	fi
}

cmd_install() {
	local bin release os arch asset url tmpdir tarball
	local os_name arch_name

	# Idempotency: a prefix binary already at/above the floor is kept.
	if bin="$(resolved_bin)"; then
		release="$(release_number "$bin")"
		if [ -n "$release" ] && [ "$release" -ge "$LLAMA_SWAP_MIN_RELEASE" ] \
			&& [ "${LLAMA_SWAP_REINSTALL:-0}" != "1" ] \
			&& [ "$bin" = "$(prefix_bin)/$BIN_NAME" ]; then
			echo "OK: $(prefix_bin)/$BIN_NAME release $release >= floor $LLAMA_SWAP_MIN_RELEASE; nothing to do (LLAMA_SWAP_REINSTALL=1 to force)."
			return 0
		fi
	fi

	os_name="$(uname -s)"
	case "$os_name" in
		Darwin) os="darwin" ;;
		Linux) os="linux" ;;
		*)
			echo "install: unsupported OS '$os_name' (darwin/linux only)" >&2
			exit 1
			;;
	esac

	arch_name="$(uname -m)"
	case "$arch_name" in
		x86_64|amd64) arch="amd64" ;;
		aarch64|arm64) arch="arm64" ;;
		*)
			echo "install: unsupported arch '$arch_name' (amd64/arm64 only)" >&2
			exit 1
			;;
	esac

	asset="llama-swap_${LLAMA_SWAP_MIN_RELEASE}_${os}_${arch}.tar.gz"
	url="$LLAMA_SWAP_REPO/releases/download/v$LLAMA_SWAP_MIN_RELEASE/$asset"

	mkdir -p "$(prefix_bin)"
	tmpdir="$(mktemp -d)"
	trap 'rm -rf "$tmpdir"' EXIT
	tarball="$tmpdir/$asset"

	echo "Downloading $url"
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 3 -o "$tarball" "$url"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$tarball" "$url"
	else
		echo "install: need curl or wget on PATH" >&2
		exit 1
	fi

	# Upstream tarballs contain the binary at their root; extract into the
	# temp dir, then install only the binary into the prefix bin.
	tar -xzf "$tarball" -C "$tmpdir"
	if [ ! -f "$tmpdir/$BIN_NAME" ]; then
		echo "install: $asset did not contain a $BIN_NAME binary at its root" >&2
		exit 1
	fi
	mv "$tmpdir/$BIN_NAME" "$(prefix_bin)/$BIN_NAME"
	chmod 0755 "$(prefix_bin)/$BIN_NAME"

	# Post-install verify: the binary must run and report >= the floor.
	bin="$(prefix_bin)/$BIN_NAME"
	release="$(release_number "$bin")"
	if [ -z "$release" ]; then
		echo "install: $bin installed but did not report a parseable release number" >&2
		exit 1
	fi
	if [ "$release" -lt "$LLAMA_SWAP_MIN_RELEASE" ]; then
		echo "install: $bin reports release $release, below the floor $LLAMA_SWAP_MIN_RELEASE" >&2
		exit 1
	fi
	echo "OK: installed $bin release $release"
}

cmd_path() { prefix_bin; }

cmd_version() {
	local bin release
	if ! bin="$(resolved_bin)"; then
		return 1
	fi
	release="$(release_number "$bin")"
	if [ -n "$release" ]; then
		printf '%s\n' "$release"
	fi
}

case "${1:-help}" in
	check) cmd_check ;;
	install) cmd_install ;;
	path) cmd_path ;;
	version) cmd_version ;;
	help|*)
		sed -n '2,60p' "$0" | sed 's/^# \{0,1\}//'
		;;
esac
