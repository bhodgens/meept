# Cache Hit-Rate Live Surface — Implementation Leaf

> **For the implementing agent:** implement ALL tasks below using TDD.
> Gate tests exist (telemetry_test.go). Do NOT edit gate tests. Do NOT
> commit. Do NOT use read_file on existing source files — search_files or
> terminal cat. After writing a file, do NOT read it back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Expose per-session CacheStats (C1) on the existing metrics
  RPC/HTTP surface, gated by llm.telemetry config? No — read-only
  observability of already-recorded data: no new config key.
- **Dependencies:** 01-cache-stats.md (C1 helpers)
- **Estimated Context:** 40K
- **Budget:** wall 15m | calls 50 | thinking low
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

MECHANICAL LEAF: minimal deliberation; do not re-derive pinned contracts;
implement, verify with the named commands, report. Operators see hit rate
per session without querying SQLite by hand (root M0 gate metric).

## Context

- The metrics live surface: `docs/reference/http-api.md` documents
  `GET /api/v1/metrics/live`; the handler lives in internal/comm/http
  (grep `metrics/live` or the handler name in api_handlers.go). Metrics
  RPC routing follows internal/rpc patterns (proxy rules: a registration
  needs a live responder).
- C1: `func (s *Store) SessionCacheStats(sessionID string) (CacheStats, bool)`.

## Verified Anchors

- internal/metrics/store.go:1036 region — existing SUM aggregation style
- docs/reference/http-api.md:522 — the `GET /api/v1/metrics/live` row in
  the endpoint table (update target; the :537 region is the
  /metrics/firewall section — do NOT anchor there)
- internal/comm/http/api_handlers.go — metrics handlers (grep at dispatch)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- HTTP: `GET /api/v1/metrics/live` response gains a per-session cache
  block only when a `session` query param is supplied:
  `{"cache": {"cached_tokens":N,"uncached_tokens":N,"output_tokens":N,"calls":N,"hit_ratio":F}}`
  (omit the block when ok=false; empty object when metrics store nil).
- No new endpoint, no new RPC method (proxy-without-responder trap).

### What This Leaf Consumes

- C1 SessionCacheStats (01-cache-stats.md).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Locate the metrics/live handler; extend it to accept ?session= and render the C1 block per the shape above | Modify: internal/comm/http/<handler file> | `go build ./internal/comm/http/ && go vet ./internal/comm/http/` | handler lacks the param | builds |
| T2 | Pin behavior with assertions appended to the EXISTING handler test file (query-param parse, ok=false omission, nil-store empty object) | Modify: existing internal/comm/http/*_test.go | `go test -p 2 ./internal/comm/http/ -count=1` | new branch untested | green |
| T3 | Docs: one row/line in docs/reference/http-api.md near :537 documenting the session param + block | Modify: docs/reference/http-api.md | visual grep | n/a | docs updated |

## Self-Verification Checklist

- [ ] `go build ./...` + `go vet ./internal/comm/http/` clean; gofmt empty
- [ ] Existing handler tests green
- [ ] No new endpoint/RPC method; no config key added
- [ ] Docs updated

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail; 3. Deviations.

## Review Checklist (For Review Agent)

- [ ] Response shape exactly as specified; omission rule correct
- [ ] No session-id leakage into logs (never log key material rule parity)
- [ ] Gate tests untouched; no new test files

Output: APPROVED or specific gaps.

## Notes

- HitRatio formats as a float; do not round (consumers may re-format).
- If the live handler aggregates from a different store handle than the
  daemon's single metrics.db, STOP and report — that contradicts the P2
  single-handle invariant.
