# End Reason Taxonomy - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-G1: sessions.end_reason column + enum writers + wire.
- **Dependencies:** 00T validated
- **Estimated Context:** 65K
- **Budget:** wall 30m | tool calls 110 | thinking full
- **Concurrency Group:** A
- **Audit references:** R9

## Goal

Add `sessions.end_reason` with a fixed enum and write it on every session close path, exposed on the session wire. Enables scheduler hygiene (dangling scheduled sessions), metrics, and auto-resume diagnostics.

## Context

- sessions DDL/additive columns store_sqlite.go:128-165; Session struct store.go:144-257; Archive() :1736-1762; Delete() :1080-1101.
- Close paths: agent loop close (handler), CLI close (cmd/meept), session_new rotation (RPC/CLI new session), archive, idle reaper (internal/daemon lifecycle.go IdleReaper), cron completion (internal/cron/session path), compression replacement (compression child creation session.go:1508 area), error terminations, lease takeover (branch leaf 02 calls SetEndReason), import (branch 06 sets "import" only if appropriate - import creates a fresh session, so no end_reason).

## Verified Anchors

- internal/session/store_sqlite.go:128-165, :1736-1762, :1080-1101.
- internal/session/session.go:1508 compression child; internal/daemon lifecycle.go; internal/cron (session close); cmd/meept/session.go; internal/agent/handler.go close.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- sessions.end_reason TEXT NOT NULL DEFAULT ''; Session.EndReason string `json:"end_reason,omitempty"`.
- Store method SetEndReason(ctx, sessionID, reason string) error (validates enum).
- Enum: agent_close|cli_close|session_new|archive|idle_reap|cron_complete|compression_replaced|error|lease_expired|import.

### What This Leaf Consumes
- master GC9; master GC1 (timestamps).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add column + Session field + SetEndReason with enum validation + list filter param end_reason (optional) | Modify: internal/session/store_sqlite.go, store.go, session.go | `go test ./internal/session/ -run 'TestGateEndReason' -count=1` | column/method missing | pass | Given SetEndReason valid/invalid; Then stored / error; list filter works |
| T2 | Wire writers at all close paths: agent_close, cli_close, session_new, archive (Archive()), idle_reap (IdleReaper), cron_complete, compression_replaced, error; ensure existing close operations set it in same transaction or immediately adjacent | Modify: internal/agent/handler.go, internal/daemon/lifecycle.go, internal/cron/*session*.go, internal/session/session.go (compression child), cmd/meept/session.go/chat.go, internal/session/store_sqlite.go (Archive) | `go test ./internal/session/ ./internal/daemon/ -run 'TestGateEndReason|TestEndReason' -count=1` && `go build ./...` | writers absent | pass | Given each close path exercised in unit test; Then end_reason equals expected enum value |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] `go test ./internal/session/... -count=1`; `go build ./...` clean
- [ ] Every enum value has at least one production writer (grep proves)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-G1 exact; all enum values reachable; wire includes end_reason
- [ ] No unwired enum value

Output: APPROVED or gaps.

## Notes

Archive() setting end_reason=archive must not overwrite an existing non-empty reason when the session was already closed for another reason; set only if empty.
