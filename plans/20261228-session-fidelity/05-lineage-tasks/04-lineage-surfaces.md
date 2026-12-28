# Lineage Surfaces - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-E4: CLI lineage command, GUI session detail lineage section + tasks drawer toggle, TUI lineage summary.
- **Dependencies:** 02, 03 REVIEWED
- **Estimated Context:** 65K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Concurrency Group:** C
- **Audit references:** R8

## Goal

Make lineage visible and usable: `meept session lineage <id>` CLI, GUI session detail Lineage section with clickable parent/children, tasks drawer "include lineage" toggle using the new API param, step provenance rendering, and a TUI lineage summary line.

## Context

- CLI internal session commands: cmd/meept/session.go (list|create|get|delete|attach|detach|messages|trace|needs-attention).
- GUI session detail dialog: ui/flutter_ui/lib/features/home/session_detail_dialog.dart:10-13,81,161-175; drawer tasks tab drawer_tasks_tab.dart:120-160 (queries both keys; keep fallback); api_models.dart:762-787,847-862.
- TUI session detail/trace in internal/tui.

## Verified Anchors

- cmd/meept/session.go:50 dispatch; :153 create; :447 messages; :527 trace.
- ui/flutter_ui/lib/features/home/session_detail_dialog.dart:10-13,81,161-175; drawer_tasks_tab.dart:120-160; lib/services/sdk_client.dart session methods; lib/features/home/session_column.dart.
- internal/tui models/sessions.go; internal/tui/rpc.go session calls.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- CLI `meept session lineage <id> [--json]`.
- GUI lineage section + drawer toggle sending include_lineage=true; TUI summary line.

### What This Leaf Consumes
- C-E2 session.lineage RPC + include_lineage task list param.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | CLI session lineage command (pretty + --json) with tests | Modify: cmd/meept/session.go (+ cmd test file) | `go test ./cmd/meept/ -run 'TestGateLineageCLI' -count=1` | command missing | pass | Given session id; Then prints parent + children; --json emits SessionRef arrays |
| T2 | GUI session detail dialog Lineage section: parent row + children list clickable (switch session), refresh on open; tasks drawer include-lineage toggle wired to API param; step rows show session/conversation provenance | Modify: ui/flutter_ui/lib/features/home/session_detail_dialog.dart, drawer_tasks_tab.dart, provider/service files, tests | `flutter test test/features/home/` | section/toggle missing | pass | Given session with lineage; Then dialog renders parent/children; toggle adds ancestor tasks |
| T3 | TUI lineage summary in session detail/trace header | Modify: internal/tui/** session detail/trace view (+ tests) | `go test ./internal/tui/ -run 'TestGateLineageTUI' -count=1` | summary absent | pass | Given session with parent/children; Then header shows counts/ids |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] flutter analyze/test targeted files clean; palette roles only
- [ ] Docs updated for new CLI command; `make docs-check` green (regenerate llms-readme if hand-written docs edited)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] CLI/RPC shapes match C-E2; GUI toggle actually changes request
- [ ] Existing dual-key task query fallback remains harmless after migration
- [ ] Tests cover click-through navigation

Output: APPROVED or gaps.

## Notes

Children list cap with "+N more" if long; keep widget simple.
