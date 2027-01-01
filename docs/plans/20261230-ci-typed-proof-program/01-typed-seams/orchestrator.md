# Typed Seams Program - Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this branch.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 9 documents (00T-gate-tests, 01-decode-helper,
  02-rpc-epistemic-reasoning, 03-rpc-kanban-skills, 04-rpc-surfaces,
  05-comm-http-api-handlers, 06-comm-http-server-config-service,
  07-config-warn-rollout, 08-generated-wire-types)
- **Scope:** Define `internal/strictjson` (master C1) and convert the
  highest-value `map[string]any` / lenient-decode seams in `internal/rpc`,
  `internal/comm/http` and `internal/config` to typed structs with strict decode
  behind a staged compat rollout; generate wire types from the existing OpenAPI
  schema.
- **GitHub child:** #550 (Part of #549).

## Goal

The seams where JSON crosses into meept decode leniently and hand back
`map[string]any`. In `internal/rpc`, handlers already type their params in places
(`internal/rpc/epistemic.go:55` `retainClaimParams`) but return
`map[string]any` dicts (`internal/rpc/epistemic.go:80`). In
`internal/comm/http/api_handlers.go` request bodies decode into
`map[string]any` (`:390`, `:406`, `:422`, `:4487`, `:4495`, `:4503`) with a
single strict handler at `:1055`. Config loading is deliberately tolerant
(`internal/config/config_test.go:473-481`, `internal/config/schema_workflow.go:350-354`).
This branch introduces one decode helper and converts the top files first;
everything unconverted stays baselined for the branch-02 ratchet.

## Architecture

`internal/strictjson` (C1) owns the three modes and the seam policy table (C2).
Each seam leaf replaces local `json.Unmarshal` / `json.NewDecoder` calls with
`strictjson.Decode(..., strictjson.Policy("<seam>"))` and replaces response
`map[string]any` literals with named structs carrying the exact same JSON keys.
Config uses `Warn` only: unknown keys are reported, never rejected. Wire types
are generated from `docs/reference/http-api/openapi.yaml` `components.schemas`
into `internal/wiretypes` by a Go generator under `tools/`.

## Interface Contracts

Master contracts consumed (definitions live in ../master.md): **C1**
`strictjson` API, **C2** seam ids and default `Warn` mode, **C3** mapany scope
(owned by branch 02).

Branch-internal contract:

### B1-1: Gate test convention

```
// Gate test files created by 01/00T carry as their FIRST line:
//go:build gate_pending
// (blank line, then package clause). HEAD compiles because the file is excluded.
// Each implementation leaf's SANCTIONED DIFF deletes EXACTLY the tag line(s) of
// the gate file it makes pass. No other gate-file edit is allowed (additions of
// new pin tests in a NEW file are fine).
// internal/strictjson/doc.go is created by 01/00T as the package scaffold so
// `go build ./...` accepts the directory before strictjson.go exists.
```

### B1-2: Converted-file seam map (Owner: this branch)

```
01/02: rpc.epistemic   internal/rpc/epistemic.go   (17 map sites)
       rpc.reasoning   internal/rpc/reasoning.go   (11 map sites)
01/03: rpc.kanban      internal/rpc/kanban.go      (15)
       rpc.skills      internal/rpc/skills.go      (12)
01/04: rpc.dev         internal/rpc/dev.go         (17)
       rpc.attention   internal/rpc/attention.go   (12)
       rpc.queue       internal/rpc/queue.go       (9)
01/05: http.api        internal/comm/http/api_handlers.go (20 request-body sites)
01/06: http.server     internal/comm/http/server.go  (WS envelope/parse + status sites)
01/07: config.load     internal/config/json5_loader.go (unknown-key Warn report)
DELIBERATE dynamic maps (stay baselined, never converted): internal/comm/http/
config_service.go (JSON5 document editor, hujson deep-merge :245/:629-641),
internal/comm/http/server.go :316 Frontmatter, :1028-1160 transformBusEventToWS,
:143-185 getter func types, :2461 merge-patch (:2452 comment), :3509+ MCP JSON-RPC
bridge; merge-patch bodies; every other unconverted site is baselined too.
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-gate-tests.md | leaf (gate) | none | 55K | A |
| 01 | 01-decode-helper.md | leaf | 00T VALIDATED | 60K | B |
| 02 | 02-rpc-epistemic-reasoning.md | leaf | 01 | 80K | C1 |
| 03 | 03-rpc-kanban-skills.md | leaf | 02 (same pkg serial) | 85K | C2 |
| 04 | 04-rpc-surfaces.md | leaf | 03 (same pkg serial) | 90K | C3 |
| 05 | 05-comm-http-api-handlers.md | leaf | 01 | 95K | D1 |
| 06 | 06-comm-http-server-config-service.md | leaf | 05 (same pkg serial) | 90K | D2 |
| 07 | 07-config-warn-rollout.md | leaf | 01 | 70K | E |
| 08 | 08-generated-wire-types.md | leaf | 01 | 70K | F |

Same-letter children dispatch together; C1->C2->C3 and D1->D2 serialize on one
package. 02, 05, 07, 08 are file-disjoint and dispatch in one wave after 01.

## Dispatch Protocol

Work in the primary checkout on `plan/ci-typed-proof-program` (single-campaign
exemption). Full recipe: skill `hierarchical-plan-execution`.

### Phase 0: Test Gate

Dispatch 00T-gate-tests only: tests + `internal/strictjson/doc.go` scaffold,
gate files tagged `//go:build gate_pending`. Validate in-session: gate tests
that compile NOW must fail RED for missing behavior; tagged tests must be
syntactically valid and reference only C1 symbols. Commit the gate files, set
this branch TESTS_VALIDATED.

### Phase 1: 01-decode-helper

After 00T VALIDATED, dispatch 01. It implements `internal/strictjson` per C1
and deletes the `//go:build gate_pending` line from
`internal/strictjson/strictjson_gate_test.go` (sanctioned diff).

### Phase 2: parallel wave — 02, 05, 07, 08

`delegate_task` with four tasks, context = full leaf text + C1/C2 verbatim +
B1-1/B1-2 + conventions + "Do NOT commit / Do NOT git add". 02 starts the rpc
chain; 05 starts the comm/http chain.

### Phase 3: serial continuations — 03, 06

After 02 REVIEWED+committed: dispatch 03. After 05 REVIEWED+committed: dispatch
06. 03 and 06 run in parallel (different packages).

### Phase 4: 04-rpc-surfaces

After 03 committed: dispatch 04 (last rpc leaf).

### Phase 5: Review and Commit Each Child

Review in-session. Verify: C1/C2 exact, JSON keys unchanged in payloads (diff
the struct tags against the map literal keys), strict mode rejects unknown keys
only where tested, Warn default holds, gate file diff equals exactly the tag
line deletion. Run `go test ./internal/rpc/ ./internal/comm/http/ ./internal/config/ ./internal/strictjson/ -p 2`.
Pass: commit + REVIEWED. Gaps: re-dispatch, max 3 cycles.

### Phase 6: Integration Review

After all children REVIEWED: `go build ./...`, `make lint`, the four-package
test sweep, `go test ./internal/rpc/ -p 2`, grep for line-number corruption and
debug artifacts, record residual `map[string]any` counts per seam package in the
report (commands in 01/00T Notes), then report COMPLETE to root.

## Review Checklist

- [ ] All leaf tasks implemented; C1/C2 signatures exact
- [ ] Converted handlers keep byte-identical success payloads (struct JSON tags
      match the replaced map literal keys; no key dropped or renamed)
- [ ] `Policy` default is `Warn`; `MEEPT_STRICT_DECODE` override honored
- [ ] Config leaf reports unknown keys without error; issue #195 pin untouched
- [ ] Gate-test diff = sanctioned tag-line deletions only
- [ ] No cross-package return-type changes; no out-of-scope files
- [ ] No debug artifacts, no TODOs, no line-number corruption
- [ ] Tests green: `go test ./internal/strictjson/ ./internal/rpc/ ./internal/comm/http/ ./internal/config/ -p 2`

Output: APPROVED or specific gaps with file:line.

## Coding Conventions

- Go, go.mod toolchain; `internal/strictjson` imports stdlib only.
- Typed structs live next to the handler they serve (same file); names
  unexported unless a sibling leaf needs them.
- JSON tags keep existing keys verbatim; new fields `omitempty` only when the
  old map omitted them.
- Errors: `%w` wrapping, `strictjson.UnknownFieldsError` returned as-is for
  Strict; handler error text stays `invalid params: <err>`.
- Tests: table-driven; in-package pin tests for converted files; gate files
  per B1-1. Full sweeps `-p 2`.
- Formatting: gofmt; `make lint` clean before reporting.

## Requirement Traceability

Owns master rows R1 (01/01-01/07), R2 (C1/C2 modes), R3 (01/08).

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gate-tests | TESTS_VALIDATED | 1 | commit 4880e0f01; RED verified in-session (vet undefined Decode; rpc+config pins FAIL); orchestrator delta: +internal/strictjson/doc.go scaffold, AGENTS.md Key Components row, e2e/manifest.json path_map entry, docs/workflows/strictjson.md (feature-doc gate) |
| 01-decode-helper | REVIEWED | 1 | commit c9348dbdd; gate test diff = tag line + blank + unused encoding/json import removed (compile-required, assertions intact); +strictjson_edge_test.go per leaf T3; C1 verified: Warn/Strict modes, top-level-only Warn limitation, Strict Fields=first, v untouched |
| 02-rpc-epistemic-reasoning | REVIEWED | 1 | commit 64963051b; gate TestStrictSeam_RetainClaimUnknownKey PASS; rpc package green; 7 reasoning decode sites converted (incl handleSessionClear beyond leaf anchor list of 6); purgeAutoClaims preview/execute responses stay map[string]any (2 sites; committed purge tests type-assert map) - baselined residual; handleSetBudgets decodes dynamic map[string]int (Lenient path) |
| 03-rpc-kanban-skills | REVIEWED | 1 | commit 766bb1874; rpc.kanban+rpc.skills seams converted (11+12 map sites, 0 json.Unmarshal left); gate tests green; internal/rpc tests green; dev: kanban_test.go callRaw JSON-roundtrip helper for typed results (assertions intact); baseline shrunk 547->536 keys/1097->1066 (f13edda63) |
| 04-rpc-surfaces | REVIEWED | 1 | commit 589ef0004; rpc.dev+rpc.queue+rpc.attention seams converted; AttentionResolve.Params stays map[string]any protocol-shaped exception (9 sites, all <= baseline); 5 existing tests adapted to typed results; surfaces_typed_pin_test.go adds first dev.go coverage; baseline shrunk 536->516 keys/1066->1024 (b4a60ee42) |
| 05-comm-http-api-handlers | REVIEWED | 1 | commit c2f13a0b9; 20/20 request-decode sites via readStrictJSON (http.api); strict_body.go + readOptionalStrictJSON added (orchestrator repair: 3 `_ = s.readStrictJSON` replaced with if !readOptionalStrictJSON{return}; empty optional body no longer writes a 400); full comm/http suite green 109.8s; handleReasoningSetBudgets dynamic map passthrough |
| 06-comm-http-server-config-service | REVIEWED | 1 | commit 8bc59ed5d; server.go typed WS/daemon-status/metrics responses; 25 remaining map[string]any recorded as keep-set/baseline candidates; wsProgressFrame 7-key wire contract preserved (leaf sketch 5 fields stale; existing server_test pins 7); config_service.go + writeLiveMetrics left baseline candidates |
| 07-config-warn-rollout | REVIEWED | 1 | commit daf35e711; gate TestUnknownKeysWarn PASS; unknown_keys.go decodeConfigJSON clamps Strict->Warn (config never rejects; issue #195); json5_loader 2 decode sites converted; config package green |
| 08-generated-wire-types | REVIEWED | 1 | commit a4417ed8d; tools/gen-wiretypes + internal/wiretypes/generated.go (200 schemas) + tests green; leaf malformed-key assertion stale (openapi fixed in 3a84d2679) -> synthetic spec test; registration: AGENTS.md Key Components rows, e2e/manifest.json path_map, docs/workflows/wiretypes.md, hook count 23->25 in AGENTS.md |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until 00T reaches
TESTS_VALIDATED.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-gate-tests | 20m | 70 | low | none |
| 01-decode-helper | 30m | 100 | full | none |
| 02-rpc-epistemic-reasoning | 30m | 110 | full | none |
| 03-rpc-kanban-skills | 30m | 110 | full | none |
| 04-rpc-surfaces | 30m | 120 | full | none |
| 05-comm-http-api-handlers | 45m | 180 | full | none |
| 06-comm-http-server-config-service | 35m | 130 | full | none |
| 07-config-warn-rollout | 25m | 90 | full | none |
| 08-generated-wire-types | 35m | 110 | full | none |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to the cap
over file-disjoint leaves; thinking `low` briefs open with "MECHANICAL LEAF:
minimal deliberation; do not re-derive pinned contracts." Children run under the
no-progress stall watchdog, not a wall-clock cap.

## Integration Test Plan

1. `go build ./...` clean; `make lint` clean.
2. `go test ./internal/strictjson/ ./internal/rpc/ ./internal/comm/http/ ./internal/config/ -p 2` green.
3. `MEEPT_STRICT_DECODE=strict go test ./internal/rpc/ -run 'TestStrictSeam' -p 2`
   — strict mode rejects an unknown field on a converted handler; default env
   passes with an unknown field ignored (Warn).
4. `go test ./internal/config/ -run 'TestProjectsFenceKnobRemoved_Issue195|TestUnknownKeysWarn' -p 2`.
5. `go run -C internal/wiretypes .` or `go generate ./internal/wiretypes/` —
   generator output equals committed `generated.go` (byte-identical).
6. Residual count record: `grep -rn 'map\[string\]any' --include='*.go' --exclude='*_test.go' internal/rpc internal/comm internal/config | wc -l`
   (baseline 210/167/16 branch-start grep lines; record new numbers in the
   completion report, no target enforced in this branch).

## Test Gate

Test leaves: `00T-gate-tests.md` (dispatched in Phase 0, validated by the
control agent in-session).

| # | Feature (from plan) | Source | Unit tests | E2E tests | Status |
|---|---------------------|--------|-----------|-----------|--------|
| F1 | strictjson Lenient/Warn/Strict + Policy env | 01/01 | `internal/strictjson/strictjson_gate_test.go` (TestStrictjson_Modes, TestStrictjson_PolicyEnv) | n/a (library) | PENDING |
| F2 | rpc.epistemic strict decode on unknown param key | 01/02 | `internal/rpc/strict_seam_gate_test.go` (TestStrictSeam_RetainClaimRejectsUnknownWhenStrict) | covered by `go test ./internal/rpc/` | PENDING |
| F3 | http request body strict decode | 01/05-06 | helper-level gate test + leaf T1 handler pin | n/a | DELTA (recorded below) |
| F4 | config unknown keys reported, never rejected | 01/07 | `internal/config/strict_config_gate_test.go` (TestUnknownKeysWarn) | n/a | PENDING |
| F5 | generated wire types regenerate deterministically | 01/08 | `internal/wiretypes/wiretypes_test.go` (leaf T1) | n/a | PENDING |

Statuses: PENDING | DELTA (mismatch, resolution in progress) | VALIDATED

Delta log:
- 2026-12-30, F3, tests-updated (test authored in leaf T1 instead of 00T):
  `internal/comm/http` test servers are per-file helpers; a branch-level HTTP
  gate test cannot compile against a single shared harness. Resolution: 05/06
  each author a RED-first handler pin test as T1; the strictjson helper-level
  gate test guards the decode contract. Control agent validates both at review.

## Open Questions

- Q1 (master Q1): `rpc.*` may promote to `Strict` earlier than the ledger gate
  if branch review finds zero in-repo callers sending extra keys. Default:
  stay `Warn`; decision recorded in 05/02.
- Q2 (01/06 scope): MCP JSON-RPC bridge maps in `server.go` from :3509 stay
  `map[string]any` (protocol-shaped). Review confirms the baseline covers them.
- Q3 (01/08): openapi schema keys like `source,omitempty:` (in
  `components.schemas.PublishRequest`) are skipped by the generator with a
  warning; revisit only if the schema is fixed.

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as dated
addenda. Never edit a dispatched leaf document mid-execution.

## Notes

- Baseline grep lines at branch start (2026-12-30, main @ 6e4853d32):
  internal/rpc 210, internal/comm 167, internal/config 16.
- MCP protocol frames are legitimately dynamic JSON; do not convert them.
- No leaf edits `.github/workflows/` or `docs/plans/20261230-ci-immediate-wins/`.
