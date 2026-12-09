# Session-Origin Gate Tests - Implementation Leaf (TEST GATE) — AS-IMPLEMENTED

> **Status note (2026-12-09 doc-truth pass, fixwave 2026-12-08 F4):** this
> leaf is COMPLETE and VALIDATED (master tracking table; gate commit
> 57cb7aaba). The text below was rewritten to describe the suite that
> actually landed in `e2e/suites/session-origin/` — the original draft's
> voice-flavored examples (`origin_any=["voice"]`, the T3 voice backfill
> scenario) were written against the full C1 origin set before leaf 02's
> harness-reachability ruling narrowed the e2e surface to cli/gui. The
> divergence was disclosed in the suite package comment and the master
> delta log; this doc now matches the tree.

## Meta

- **Parent:** ../master.md
- **Scope:** New hermetic e2e suite `e2e/suites/session-origin/` + manifest registration covering the harness-reachable slice of contracts C1-C3.
- **Status:** COMPLETE (implemented 57cb7aaba; leaf 02/03 turned it GREEN; suite runs ~23s)
- **Concurrency Group:** T

## What the implemented suite pins

Five scenarios, all over a hermetic `harness.Start(t)` scratch daemon
(`e2e/suites/session-origin/session_origin_test.go`, `//go:build e2e`):

| Scenario | Test | Surface | Assertion |
|----------|------|---------|-----------|
| session-origin-01 | `TestSessionOrigin01OriginColumnPresent` | RPC `session.list` (rows created via CLI + `session.create` RPC) | every row carries `origin` as a string (C3; `""` = legacy bucket) |
| session-origin-02 | `TestSessionOrigin02CreationStamps` | CLI `session create` -> `"cli"`; `POST /api/v1/sessions` -> `"gui"` (leaf 02 ruling T2) | creation-site stamps exact per surface (C1) |
| session-origin-03 | `TestSessionOrigin03OriginAnyFilterRPC` | `session.list {"origin_any":[...]}` | filter keeps exactly matching rows; absent param = ALL superset (C2) |
| session-origin-04 | `TestSessionOrigin04OriginFilterHTTP` | `GET /api/v1/sessions?origin=a,b` | same filter semantics over HTTP; absent param = unfiltered identity (C2) |
| session-origin-05 | `TestSessionOrigin05AgentsArray` | `session.create` + `session.messages.save` with distinct `agent_id`s | row projects DISTINCT agents array; every row carries the key, empty allowed (C3) |

## Not implemented at the e2e tier (by documented ruling, not omission)

The original draft anticipated voice-flavored scenarios; those creation
surfaces are NOT reachable from a hermetic e2e boot, per leaf 02's ruling
and the suite package comment:

- **voice / employee / mcp / telegram creation stamps** — the voice child
  needs telephony credentials, the employee ensure path fires only inside
  an ACP dispatch executor, the harness config disables the MCP transport,
  and telegram needs the network. Covered UNIT-side by leaf 02's
  existing-file test extensions (`internal/voice/binding_test.go`
  `TestBindingOriginStamp`, comm/http + telegram handler tests, daemon
  employee stamp pins) — master F1/F2 matrix rows.
- **T3 name-prefix backfill scenario** — the harness has no pre-migration
  seed path, so the doc's own fallback clause applied: backfill dropped to
  a store unit assertion (`internal/session/store_sqlite_test.go`, leaf 01
  T2) instead of an e2e scenario. Recorded in the master delta log
  (2026-12-07).
- **`origin_any=["voice"]` filter example** — the implemented filter tests
  use `"cli"`/`"gui"` rows only; the origin VALUE SET itself (including
  `voice`, `employee`, `agent`, `daemon`) is pinned unit-side in the store
  (`validOrigins`, `internal/session/session.go`) and by the daemon/agent
  stamps that landed later (8140c1c58 OriginDaemon mint stamp, 1e40d2e6c
  delegate-child OriginAgent rows).

## Manifest registration (landed)

- `suites[]` row `session-origin` (status `implemented`).
- `path_map` keys: `internal/rpc/`, `internal/session/`, `cmd/meept/`,
  `internal/comm/http/`, self-key `e2e/suites/session-origin`.

## Verify command

```
go test -tags e2e -count=1 ./e2e/suites/session-origin/
```

## Historical note

The original draft's Tasks/Contracts sections (T1 suite authoring, T2
manifest registration, T3 backfill scenario; C1-C4 contract text) are
preserved in git history at the pre-implementation revision of this file.
The implemented tree kept every pinned CONTRACT (C1 value set, C2 filter
semantics, C3 row keys) — only the e2e-reachable SURFACE narrowed, with
the unreachable slices re-homed to unit tests exactly as this file's
fallback clause anticipated.
