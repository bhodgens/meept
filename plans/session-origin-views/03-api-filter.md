# API Filter Surface: session.list origin_any + HTTP origin - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD against
> pinned C2/C3. Gate tests exist — make SO-03/SO-04 pass; do NOT edit them.
> Do NOT commit. Explore with search_files/terminal cat; write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Filter plumbing from the bus handler through the RPC proxy and HTTP query into the store's ListFiltered.
- **Dependencies:** 01 (ListFiltered signature from its report)
- **Estimated Context:** 55K
- **Budget:** wall 20m | tool calls 80 | thinking full
- **Concurrency Group:** B

## Goal

Both list surfaces accept origin filters and default to unfiltered — the
legacy byte-identity rule (absent params = today's exact output).

## Context

- `internal/session/session.go:1712-1744` handler registry, :2131 handleList
- `internal/rpc/proxy.go:217-238` session.* proxy registrations (verify whether session.list needs a param-shape change there — it passes params through)
- `internal/comm/http/api_handlers.go:854 handleSessionList`, :4159 parseSessionListQuery, `sessionFilterOptions`
- `internal/services/session_service.go:249 ListSessionsRequest`, :295 List
- Viewer scoping must compose with the filter (filter AND viewer, never replace).

## Verified Anchors

As Context above (all survey-confirmed 2026-12-07).

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
session.list params: {"origin_any": ["tui","cli",...], "limit": N}  // absent = ALL
GET /api/v1/sessions?origin=tui,cli,gui                            // absent = ALL
ListSessionsRequest gains OriginAny []string `json:"origin_any,omitempty"`
```

### What This Leaf Consumes

- 01: `Store.ListFiltered(originAny []string)`; C1 values
- C2/C3 exact shapes

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | handleList origin_any param | Modify: `internal/session/session.go` handleList | `go test -tags e2e ./e2e/suites/session-origin/ -run TestSessionOrigin -count=1` | SO-03: filter ignored | filtered result set | Given a bus session.list with origin_any; Then ListFiltered called, rows match |
| T2 | HTTP query + service | Modify: `internal/comm/http/api_handlers.go` (parseSessionListQuery), `internal/services/session_service.go` (List, ListSessionsRequest) | same | SO-04 | ?origin works, absent = all | Given GET ?origin=voice; Then only voice rows |
| T3 | Legacy-identity pins | part of T1/T2 tests (assert absent-param list == pre-change List output incl. order) | gate suite | — | SO-03/04 legacy case green | Given no params; Then identical to List() |

## Self-Verification Checklist

- [ ] Proxy passthrough verified (no param loss through internal/rpc/proxy)
- [ ] Viewer scoping still applied with filters on
- [ ] No new exported symbol without a live consumer (deadcode gate)
- [ ] Gate tests untouched

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched 2. Verify + output 3. Deviations

## Review Checklist (For Review Agent)

- [ ] C2 verbatim; absent-param = byte-identical legacy behavior
- [ ] Filter ANDs with designation/limit/viewer, never overrides

Output: APPROVED or gaps with file:line.

## Notes

Worktree path per master.
