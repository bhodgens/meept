DISPATCH INSTRUCTION: orchestrator document. The executing agent (main model,
in-session) dispatches the leaves below, reviews each in-session, and commits.
Worktree: /Users/caimlas/git/meept/.hermes/worktrees/godefcomp (branch plan/20261221-godefcomp).

# 03-components — orchestrator (ACTIVE, owner chose Phase A then Phase B)

Target: internal/daemon/components.go (13,187 lines). Same-package split only.

## Architecture Overview

Two phases, deliberately separated:

- **Phase A (move-only, 4 leaves):** move every TOP-LEVEL declaration out of
  components.go into same-package files. What stays: lines 1-1132 (package,
  imports, Components struct, runtimeWire helpers) and NewComponents itself
  (~5,499 lines, one function — a function cannot be spread across files).
  After Phase A, components.go is ~6,600 lines and every other decl lives in
  its own file.
- **Phase B (stage carve, ~6 leaves):** carve NewComponents into 26 `stageNN`
  functions over one `bootState` struct (13 fields = the locals that cross
  stage boundaries), then move the stage groups into the components_boot_*.go
  files Phase A created. This is the part that removes the 5,499-line function.

## Interface Contracts

- `go doc -all ./internal/daemon` sorted output identical after every commit.
- `go tool nm` symbol pin: no removed symbols at branch close.
- No `_test.go` edits; imports trimmed per file; anchors not line numbers;
  cuts bottom-up.
- `registerBuiltinTools` ordering preserved: it reads a package global set by
  an earlier stage (a reorder degrades the sandbox silently).
- Stages S08/S12/S25 keep their inline failure cleanup; the caller returns
  immediately on stage error (today's partial-construction semantics).

## Child leaves

### Phase A (move-only)
| Leaf | Scope | Status |
|---|---|---|
| A1 | surfaces: 11502-11943 + 11945-13187 (incl. AgentJobProcessor family, adapters) -> components_surfaces.go | PENDING |
| A2 | learning: 10281-11500 (provider configs, LoRA, codeintel, OAuth, calendar, skills, templates) -> components_learning.go | PENDING |
| A3 | factories: 8882-10279 (models load, security orchestrator, tool registration helpers) -> components_factories.go | PENDING |
| A4 | lifecycle: 6625-8880 (registerConfigSyncReloadHooks, Start, Stop, stopComponents) -> components_lifecycle.go | PENDING |

### Phase B (stage carve, dispatched only after A lands)

Owner ruling (2026-12-21): twelve group commits. Shipped grouping:

| Leaf | Stages carved | File | Status |
|---|---|---|---|
| B01 | S00 prologue + S01 models/security | components_boot_stages.go | DONE |
| B02 | S02 LLM stack | components_boot_stages.go | DONE |
| B03 | S03 tools + S04 providers + S05 runtime + S06 learning | components_boot_core.go | DONE |
| B04 | S07 agent loop + S08 hooks/gates | components_boot_agent.go | DONE |
| B05 | S09 shadow/notify + S10 status/memory + S11 cluster | components_boot_services.go | DONE |
| B06 | S12 session store + S13 parks/journal + S14 session handler | components_boot_session.go | DONE |
| B07 | S15 queue + S16 task registry/MCP + S17 changes/runtime/PTY | components_boot_wiring.go | DONE |
| B08 | S18 tool registration + S19+S20 multi-agent block (one conditional, cannot split) | components_boot_multagent.go | DONE |
| B09 | S21 reflection/fences + S22 job processor | components_boot_runtime2.go | DONE |
| B10 | S23 web/Telegram/bots + S24 employees | components_boot_surfaces2.go | DONE |
| B11 | S25 voice/sync tail | components_boot_tail.go | DONE |
| B12 | shell: NewComponents doc block naming the stage order + invariants; ratchet tightened to the measured floor (1,325) | components.go | DONE |

Result: components.go 13,187 -> 1,325 lines (spine + shell), every stage in a
components_boot_*.go sibling, ratchet pinned at 1,325 / shards <= 2,600.

Each B-leaf: carve its stages into `stageNN` funcs taking `*bootState`,
prove body equivalence (whitespace-normalized diff vs the original slice),
then go build/vet + the full daemon suite (109s) + go doc pin. B12 runs last
and is the only leaf that rewrites NewComponents itself.

## Test Gate

Ratchets authored RED-first per phase: Phase A pins `components.go <= 6400`
lines and each `components_*.go <= 2500`; Phase B tightens to
`components.go <= 200` and each shard `<= 2600`. Plus the go doc pin and the
`go tool nm` no-removed-symbols pin at every branch close.

## Dispatch Protocol

1. Phase A leaves strictly serial (same original file), bottom-up (A1 -> A4).
2. Review each in-session: anchors matched, deletion sums, `git diff -w` no
   churn, build/vet/short-subset green, go doc pin empty.
3. Commit per leaf with the leaf id.
4. Phase B: one stage group per leaf, serial; after each stage the full daemon
   suite (green baseline ~109s) plus the per-stage body-equivalence diff.
   Stop rule: two consecutive re-dispatches halt the branch for reassessment.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking tier | Gate exceptions |
|---|---|---|---|---|
| Phase A leaves | 30 min | 80-140 | full | daemon subset test |
| Phase B stage leaves | 40 min | 100-180 | full | full daemon suite (109s) |

## Review Checklist

- [ ] moves verbatim; no reformatting churn
- [ ] registerBuiltinTools ordering intact (Phase B)
- [ ] stage error returns preserve partial-construction semantics (Phase B)
- [ ] go doc + nm pins clean

## Coding Conventions

gofmt/goimports; moved code keeps its //nolint directives.

## Completion Tracking Table

| Phase | Status |
|---|---|
| A | COMPLETE (A1-A4) |
| B | COMPLETE (B01-B12) |

## Open Questions

1. Phase B acceptance: is a ~5.5k-line indentation-heavy diff acceptable in
   ~6 stage-group commits (each proven equivalent)? Owner already chose (b) =
   yes, done carefully; this records it.

## Integration Test Plan

Branch close: full daemon suite (`go test ./internal/daemon -count=1`, ~109s),
go doc pin, `go tool nm` symbol pin, `make analyzers` for the package.
