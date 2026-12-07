# Session-Origin Gate Tests - Implementation Leaf (TEST GATE)

> **For the implementing agent:** You are the TEST-GATE implementer for this
> leaf. Write tests ONLY — no implementation code. Tests must fail RED for
> missing-implementation reasons (unknown JSON keys are absent-safe, so RED
> must come from asserting `origin`/filter behavior, not from compile errors
> in production code). Do NOT commit — the orchestrator commits gate tests
> after validation. Do NOT use read_file on existing source files — explore
> with search_files or terminal cat; write once and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** New hermetic e2e suite `e2e/suites/session-origin/` + manifest registration covering contracts C1-C4.
- **Dependencies:** none (authored against the pinned contracts)
- **Estimated Context:** 45K
- **Budget:** wall 20m | tool calls 70 | thinking full
- **Concurrency Group:** T

## Goal

Pin the entire feature before implementation: every row carries `origin`;
`session.list {"origin_any":[...]}` filters; `GET /api/v1/sessions?origin=a,b`
filters; absent params list everything (legacy byte-identity); rows carry
`agents`; creation sites stamp (voice/employee/mcp/telegram/tui/cli/gui).

## Context

- `e2e/suites/session-storage/` - closest existing suite; copy its harness usage (`harness.Start(t)`, RPC over the daemon).
- `e2e/manifest.json` - suite registration: indent-2 JSON, needs >=1 `path_map` value naming the suite AND >=1 `scenarios[]` entry (or a scenariolessSuites allowlist) or the manifest self-check blocks every later commit.
- `e2e/harness/clients.go` - DialRPC helper for bus-RPC calls from suites.

## Verified Anchors

- `e2e/suites/session-storage/` - suite shape + manifest ids precedent
- `e2e/manifest.json` - registration file (indent 2 + trailing newline)
- `internal/session/session.go:2131` - handleList (target of the RPC filter test)
- `internal/comm/http/api_handlers.go:854` - handleSessionList (HTTP filter test)

## Interface Contracts (From Parent)

### What This Leaf Exposes

Test names the implementation leaves must turn GREEN (referenced in the
master Test Gate matrix F1-F4):

```
session-origin-01 origin column + backfill
session-origin-02 creation stamps
session-origin-03 origin_any filter (bus RPC)
session-origin-04 origin filter (HTTP) + legacy absent-param identity
session-origin-05 agents array in list rows
```

### What This Leaf Consumes

- C1 origin values: `"tui"|"cli"|"gui"|"voice"|"employee"|"agent"|"mcp"|"telegram"|""`
- C2 params: `session.list {"origin_any":[...],"limit":N}`; `?origin=a,b`
- C3 row keys: `origin` (string), `agents` (string array)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | Create suite dir with scenario tests | Create: `e2e/suites/session-origin/session_origin_test.go` (+ files per scenario id as the suite style demands) | `go test -tags e2e ./e2e/suites/session-origin/ -run TestSessionOrigin -count=1` | FAIL: no `origin` key on rows / filter ignored | PASS after 01+03 | Given a daemon with mixed-origin sessions; When listing with origin_any=["voice"]; Then only voice rows return |
| T2 | Register suite in manifest | Modify: `e2e/manifest.json` | `python3 -c "import json;json.load(open('e2e/manifest.json'))"` + commit-time self-check | n/a (registration) | suite listed, scenarioless or scenarios entry present | Given the manifest; When self-check runs; Then session-origin is mapped |
| T3 | Backfill scenario | part of T1 file | same | FAIL: legacy rows have no origin | PASS after 01 | Given a session named `voice companion x` created pre-column... (simulate by direct store insert); When migrate runs; Then origin='voice' |

Scenario shapes:
- SO-01: create via RPC (name "default") → row.origin=="tui" when param origin sent... NOTE: tests target the PINNED contracts only: rows carry origin; filters work; legacy absent-param returns superset. Name-based backfill is store-internal — cover it via a fresh boot with a pre-seeded DB only if the harness supports seeding; otherwise drop T3 to a unit assertion in leaf 01's scope and keep the gate on the contract surface (report the choice to the orchestrator).

## Self-Verification Checklist

- [ ] Tests compile (`go vet -tags e2e ./e2e/...`) and fail RED with the named reasons
- [ ] No production code touched
- [ ] Manifest JSON indent-2 preserved, self-check passes
- [ ] Gate test files FROZEN after report: implementers may not edit them

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [every created/modified path]
2. **Verify command + output:** [RED run output, last 20 lines]
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] RED failures match the pinned contract IDs
- [ ] No weakening: absent-param tests assert SUPERSET equality vs legacy list
- [ ] No line-number corruption; manifest diff is format-preserving

Output: APPROVED or specific gaps with file + line references.

## Notes

Worktree: /Users/caimlas/git/meept/.hermes/worktrees/session-origin-views
