#!/usr/bin/env bash
# install-llama-swap_test.sh -- pin for release_number() in install-llama-swap.sh.
#
# Self-contained: creates a fake `llama-swap` in a temp dir, sources the
# installer (with a `help` arg so its CLI dispatch only reprints usage to
# /dev/null -- no install/check/network path runs), then calls release_number()
# against four --version shapes:
#
#   "version: 126 (...)"   -> 126   (older bare-digit token)
#   "version: v277 (...)"  -> 277   (v-prefixed tag token, the sibling fix)
#   "version: ^277 (...)"  -> 277   (caret prefix, also allowed by the sed)
#   "version: garbage (...)" -> empty (malformed tokens must be rejected)
#
# Run directly:  bash scripts/install-llama-swap_test.sh
# CI/hook: any runner that executes scripts/*.sh test pins. ASCII only.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
INSTALLER="$SCRIPT_DIR/install-llama-swap.sh"

fail() { echo "FAIL: $*" >&2; exit 1; }

# Sourcing runs the installer's `case` dispatch; `help` selects the no-op
# branch. release_number is defined before the dispatch and survives source.
# shellcheck disable=SC1090
source "$INSTALLER" help >/dev/null

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
fake="$work/llama-swap"

expect_release() {
	local shape="$1" want="$2" got
	# Write a fake executable whose --version emits the exact test shape.
	# The shape is single-quoted for the shell script; escape any single
	# quotes in it (none of the pinned shapes contain them).
	printf '#!/bin/sh\nprintf %s\n' "'$shape'" > "$fake"
	chmod 0755 "$fake"
	got="$(release_number "$fake")"
	if [ "$got" != "$want" ]; then
		fail "shape '$shape': got release '$got', want '$want'"
	fi
	printf 'ok: %-44s -> %s\n' "$shape" "${want:-<empty>}"
}

expect_release 'version: 126 (591a9cdf), built at 2025-06-16T23:53:50Z' '126'
expect_release 'version: v277 (1112737), built at 2026-11-01T00:00:00Z' '277'
expect_release 'version: ^277 (1112737), built at 2026-11-01T00:00:00Z' '277'
expect_release 'version: garbage (1112737), built at 2026-11-01T00:00:00Z' ''

echo "PASS: release_number pin (4 shapes)"
