# Session-Fork E2E Suite - Test Gate Leaf

> **For the implementing agent:** You are the test-gate implementer for this leaf.
> Write tests ONLY - no implementation code. Tests must fail RED for
> missing-implementation reasons (or pass for already-landed 01-fork-core
> contracts and fail RED on the remaining surface gaps). Do NOT commit -
> the orchestrator handles git operations after validation. Do NOT use
> read_file on existing source files to copy line-numbered content.
> After writing a file, do NOT read it back.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Author `e2e/suites/session-fork/` and register it in `e2e/manifest.json`.
- **Dependencies:** 01-fork-core or orchestrator reads its results; write against contracts C1/C2.
- **Estimated Context:** 60K
- **Budget:** wall 25m | tool calls 110 | thinking full
- **Budget exceptions:** `go test -tags e2e ./e2e/suites/session-fork/` (~5m) - bounded sweep.
- **Concurrency Group:** A
- **Audit references:** 2026-12-29 fork audit gap G6 (no e2e coverage)

## Goal

Add a hermetic e2e suite that pins the fork contract over the live harness:
parts preserved, bindings inherited, auth refusal, lineage fields, and the
fork message path. Register the suite in e2e/manifest.json so the pre-commit
e2e hook and `scripts/e2e-affected.sh` select it.

## Context

- Reference suite shape: e2e/suites/session-import/session_import_test.go (harness.RPCClient, CallResult, //go:build e2e).
- Harness API: `harness.RPCClient` with `Call` / `CallResult`; daemon rig helpers (see sibling suites for start/stop).
- RPC methods available: session.create, session.messages.save, session.messages.get, session.get, session.fork, session.lineage.
- Manifest format: docs/workflows/e2e-testing.md ("Manifest format"). Update in the same commit as the suite.

## Verified Anchors

- [e2e/suites/session-import/session_import_test.go:1-57] - suite header + RPC helpers pattern
- [e2e/manifest.json] - path_map (~line 61+), suites entries (~line 2184), scenarios entries (~line 8820)
- [docs/workflows/e2e-testing.md] - manifest format rules; path_map entry required for staged additions
- [internal/comm/http/api_handlers.go:2366-2399] - POST /api/v1/sessions/{id}/fork contract
- [internal/session/store_sqlite.go:3059-3348] - ForkSession behavior

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// e2e/suites/session-fork/session_fork_test.go   package sessionfork, //go:build e2e
TestForkParts      // message with Parts forked -> fork message Parts match
TestForkBindings   // 8 bindings copied to the fork session
TestForkAuth       // viewer refusal (HTTP 404 path or RPC as wired by 01-fork-core)
TestForkLineage    // parent_session_id, parent_kind=fork, parent_message_id
TestForkPrefix     // fork at message N copies root..N only, leaf = fork message
// manifest: path_map["e2e/suites/session-fork"] = ["session-fork"]; suites entry; scenarios entries
```

### What This Leaf Consumes

- C1 ForkSession store semantics (01-fork-core)
- C2 Fork authorization (01-fork-core)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Write suite scaffold + helpers | Create e2e/suites/session-fork/session_fork_test.go | `go test -tags e2e ./e2e/suites/session-fork/ -run TestForkPrefix -count=1` | compile/run RED against pre-fix tree (until 01 lands) | passes green on fixed tree | Given a live daemon rig; When a session with 3 messages is forked at message 2; Then the fork has 2 messages and leaf_message_id = fork message id |
| T2 | TestForkParts | Modify same file | same command -run TestForkParts | parts missing on fork (pre-01) | passes green | Given message with parts [text]; When forked; Then fork message parts equal source parts |
| T3 | TestForkBindings | Modify same file | same command -run TestForkBindings | bindings zero (pre-01) | passes green | Given source with project_id/project_path/worktree/owner/employee/goal/no_fence; When forked; Then fork carries all 8 |
| T4 | TestForkAuth | Modify same file | same command -run TestForkAuth | foreign fork succeeds (pre-02) | passes green | Given multiuser viewer B for A's session; Then fork refused |
| T5 | TestForkLineage | Modify same file | same command -run TestForkLineage | lineage missing (unlikely) | passes green | Given fork; Then parent_session_id/parent_kind/parent_message_id set |
| T6 | Register suite in manifest | Modify e2e/manifest.json (path_map, suites, scenarios) | `python3 -c "import json;json.load(open('e2e/manifest.json'))"` | manifest invalid / suite unselectable | valid JSON with session-fork entries | Given staged suite path; Then path_map and suites entries exist |

## Self-Verification Checklist

- [ ] Suite compiles with `-tags e2e`
- [ ] Each test name exists and asserts the contract
- [ ] Manifest valid JSON with all three entry kinds
- [ ] No implementation code added; no deviations (or documented)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** e2e/suites/session-fork/session_fork_test.go, e2e/manifest.json
2. **Verify command + output:** RED/GREEN state per test
3. **Deviations:** none / list

## Review Checklist (For Review Agent)

- [ ] Tests assert the contract, not current buggy behavior
- [ ] Manifest entries match sibling suite shape exactly
- [ ] Suite is hermetic (own temp home/rig; no external network)

Output: APPROVED or specific gaps.

## Notes

- If the harness cannot start a multiuser daemon for TestForkAuth, pin the refusal at the HTTP/service level in 01-fork-core unit tests and keep TestForkAuth as an RPC-level viewer check (document the deviation in the report).
- Tests will be RED until 01-fork-core lands; the branch orchestrator validates the gate against the matrix rather than requiring GREEN before implementation.
