DISPATCH INSTRUCTION: BLOCKED branch — do not dispatch leaves until the owner
answers the Phase B question and sibling worktrees touching components.go merge.

# 03-components — orchestrator (BLOCKED)

Target: internal/daemon/components.go (13,187 lines).

## Architecture Overview

Move-only split into 9 same-package files; optionally carve NewComponents() into
staged functions. See phases below.

## Interface Contracts

`go doc -all ./internal/daemon` identical; symbol pin via `go tool nm` shows no
removed symbols; full daemon suite green (baseline ok 108.6s today).

## Child leaves

| Leaf | Scope | Status |
|---|---|---|
| A0 | Phase A: 9-file move-only split | BLOCKED |
| B0 | Phase B: stage carve of NewComponents (26 stages, bootState) | BLOCKED |

## Child Index

The leaves table above is the child index; every leaf document lives beside this
orchestrator (03-components/NN-*.md) and is dispatched by filename in numeric order.

## Test Gate

The branch's 00T ratchet leaf is authored and committed BEFORE any
implementation leaf. It must fail today only on the line-count / size
assertions, never on undefined symbols. Implementation leaves may not dispatch
until the gate is committed and TESTS_VALIDATED.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking tier | Gate exceptions |
|---|---|---|---|---|
| 00T | 15 min | 30-60 | low | none |
| impl leaves | 25 min | 60-120 | full | package test suite 60-110s per leaf |

Children run under the no-progress stall watchdog, not a wall-clock cap.

## Dispatch Protocol

Blocked: no dispatch until (1) owner accepts Phase B, (2) gui-fixes-2 and
gui-layout-explore worktrees are landed (they hold divergent copies of this
file), (3) the 442 stale line references are dispositioned (sweep or note).

## Review Checklist

- [ ] go doc pin + symbol pin; no removed symbols
- [ ] registerBuiltinTools ordering preserved (reads a package global set earlier)
- [ ] S08/S12/S25 inline failure cleanup stays inside its stage

## Coding Conventions

gofmt/goimports; moved code keeps its //nolint directives.

## Completion Tracking Table

| Phase | Status | Commit |
|---|---|---|
| A | BLOCKED | |
| B | BLOCKED | |

## Open Questions

1. Does the owner accept Phase B (stage carve of NewComponents, ~5.5k-line diff)? Default: A only.
2. Land after gui-fixes-2 / gui-layout-explore worktrees merge? Default: yes.

## Integration Test Plan

Full daemon suite uncached + analyzers + symbol pin; merge only when siblings'
components.go work is merged.
