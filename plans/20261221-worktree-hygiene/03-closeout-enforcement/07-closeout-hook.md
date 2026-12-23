# Closeout Hook (C5) - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks using TDD where
> applicable (the shell hook gets a selftest script instead of Go unit
> tests). Do NOT commit. Do NOT use read_file on existing sources. Write
> once, never read back.

## Meta

- **Parent:** orchestrator.md (03-closeout-enforcement)
- **Scope:** upgrade .githooks/pre-commit-worktree-closeout to shell out to the audit CLI; selftest script
- **Dependencies:** 05-audit-cli
- **Estimated Context:** 35K
- **Budget:** wall 15m | tool calls 40 | thinking low
- **Budget exceptions:** script selftest (~5m)
- **Concurrency Group:** C (file-disjoint from 06: .githooks vs cmd/Makefile)

## Goal

The hook delegates classification to `meept worktree audit --mode
<gate>` (or the mechanism leaf 05 pinned - read 05's landed help text
first); warn prints, push blocks. The hook itself contains zero config
parsing and zero git logic beyond invoking the CLI.

## Context

- .githooks/pre-commit-worktree-closeout - the file being rewritten
- .githooks/README.md - hook inventory may need the row updated
- The selftest script goes in scripts/ following the existing
  *selftest.sh naming (grep scripts/ for the pattern)

## Verified Anchors

- .githooks/pre-commit-worktree-closeout:1-57 - the whole current hook (grep-confirmed)
- .githooks/pre-commit-worktreecfg - the pre-flight style precedent (grep-confirmed)

## Interface Contracts (From Parent)

- [C4] hook-shells-out clause verbatim. [C5] nothing new in this leaf.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---|---|---|---|---|---|---|
| T1 | Hook rewrite | Modify: .githooks/pre-commit-worktree-closeout | manual review + selftest | - | hook shells out, warn passes, push blocks | Given merged-present worktree + gate=push; Then commit blocked with the audit output. Given gate=warn; Then printed, exit 0 |
| T2 | Selftest script | Create: scripts/closeout-hook-selftest.sh | `bash scripts/closeout-hook-selftest.sh` | script missing | exits 0 with temp-repo fixture | Given temp repo; hook warn; exit 0. hook push + merged-present; exit 1 |
| T3 | README row | Modify: .githooks/README.md | grep closeout .githooks/README.md | - | row reflects new behavior | - |

## Self-Verification Checklist

- [ ] Selftest green: warn passes, push blocks
- [ ] Hook exits 0 when the meept binary is absent (degrade gracefully,
      never break commits on machines without meept installed)
- [ ] No config parsing in bash

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched
2. Selftest output
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Binary-absent degradation present (hook never bricks a machine
      without meept in PATH)
- [ ] Hook passes the mode; does not parse config
- [ ] Selftest covers both postures

## Notes

The binary-absent rule is critical: hooks run on every commit for every
collaborator. If `meept` is not in PATH the hook prints nothing and
exits 0. command -v meept >/dev/null 2>&1 || exit 0 is the guard.
