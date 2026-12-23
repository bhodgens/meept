# Project Scratch Override (C6) - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks using TDD. Gate
> tests exist (committed). Do NOT commit. Do NOT use read_file on
> existing sources. Write once, never read back.

## Meta

- **Parent:** orchestrator.md (02-scratch-policy)
- **Scope:** scratch_path column, store methods, RPC handler, CLI command
- **Dependencies:** 00T-jail-gates TESTS_VALIDATED
- **Estimated Context:** 60K
- **Budget:** wall 25m | tool calls 80 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** E (file-disjoint from 04)

## Goal

A project's scratch override lives on the project row in the LOCAL
project store, settable via RPC and CLI, never synced (ruling 3a).

## Context

- internal/project/ - store(s) + Project model
- internal/rpc/projects.go - handler registration site (:86-87 precedent)
- cmd/meept/ - CLI command tree (locate projects command file)
- Both stores: SQLite + Memory variants per the repo's dual-store convention

## Verified Anchors

- internal/rpc/projects.go:86-87 - RegisterHandler precedent (grep-confirmed)
- internal/project/worktree.go:13-75 - CreateWorktree/ReleaseWorktree store interaction pattern (grep-confirmed)

## Interface Contracts (From Parent)

- [C6] verbatim from master.md. The per-install comment ON THE FIELD in
  caps. `project.scratch.set {project_id, scratch_path}`; field rides
  project.get/list payloads; CLI `meept projects scratch <id> <path>`.
  Empty path clears.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---|---|---|---|---|---|---|
| T1 | Model + both stores | Modify: internal/project/ (model, sqlite store + migration, memory store) | `go test ./internal/project/ -run TestProjectScratchOverrideRoundTrip` | column missing | round-trip green | Given project; Set "p"; Get "p"; Clear; Get "" |
| T2 | RPC handler | Modify: internal/rpc/projects.go | `go test ./internal/rpc/ -run TestProjectScratchSetRPC` | handler missing | RPC green | Given handler; project.scratch.set; store updated |
| T3 | CLI command | Modify: cmd/meept/ projects command file | `go build ./... && go run ./cmd/meept projects scratch --help` | command missing | command registered | Given `meept projects scratch <id> /path`; Then prints resolved override |
| T4 | Sync tripwire test | Modify: internal/project/ (a test asserting scratch_path absent from any sync payload struct) | `go test ./internal/project/ -run TestScratchPathNeverSynced` | - | test green proves absence | Given sync payload structs; grep/reflect for scratch_path; Then absent |

## Self-Verification Checklist

- [ ] Gate tests pass unmodified
- [ ] Migration additive; legacy rows read ""
- [ ] Per-install caps comment on the field
- [ ] go build ./... clean

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched
2. Verify commands + outputs
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Gate tests untouched
- [ ] Sync tripwire test present and green
- [ ] Both stores migrated
- [ ] CLI prints resolved value; empty clears

## Notes

T4 is the ruling 3a tripwire - it is the enforcement that the override
never joins a sync payload. If sync payload structs live in another
package (grep "cluster" + "project" or "sync"), put the tripwire test
there instead and say so in the report.
