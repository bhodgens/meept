# Promoted-Workflow Registry - Implementation Leaf

> **For the implementing agent:** Implement against registry_test.go gate.
> Do NOT commit.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** `internal/integrations/n8n/promotion/registry.go` (C5) +
  the drift-check loop function (scheduling wiring lands in 09).
- **Dependencies:** 00T
- **Estimated Context:** 30K
- **Budget:** wall 20m | tool calls 50 | thinking low
- **Budget exceptions:** none
- **Concurrency Group:** C

## Goal

SQLite record of every published promotion: the kill switch list, the
drift detector's input, and the audit ledger. Pattern to copy:
`internal/plan/store_sqlite.go` DSN discipline (WAL pragma form —
mandatory) and the claims-store style for time fields (RFC3339 TEXT).

## Context

- C5 schema verbatim. Statuses: published|drift|revoked|abandoned|not_found.
- `CheckDrift(ctx, client)` iterates ListActive, calls
  GetWorkflowDetails(id, "execution"), compares activeVersionId to
  approved_version_id; missing workflow (unknown-id error) -> not_found;
  mismatch -> MarkDrift once + one slog.Warn (skip if already drift).
- Never auto-remediates (owner rule).

## Verified Anchors

- internal/plan/store_sqlite.go - DSN form to mirror (grep journal_mode)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
func OpenRegistry(path string) (*Registry, error)  // creates schema
func (r *Registry) Upsert(rec Promotion) error
func (r *Registry) Get(proposalID string) (Promotion, bool, error)
func (r *Registry) ListActive() ([]Promotion, error)
func (r *Registry) MarkStatus(proposalID, status, detail string) error
func (r *Registry) CheckDrift(ctx context.Context, c DriftClient) (int, error) // count newly-drifted
type DriftClient interface { GetWorkflowDetails(ctx, id, detail string) (*n8n.Workflow, error) }
```

### What This Leaf Consumes

- [C5], [C1] interface only (DriftClient seam keeps the fake out of tests).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | store | Create: registry.go | `go test ./internal/integrations/n8n/promotion/ -run Registry -count=1` | undefined | gate green | CRUD + WAL asserted |
| T2 | drift check | Modify: registry.go | `... -run Drift` | missing | stub client table: match->no-op, mismatch->drift once, error-unknown->not_found, transport err->skip no mark | per rules |
| T3 | close/lock hygiene | Modify: registry.go | `go test -race` | - | concurrent upsert safe | |

## Self-Verification Checklist

- [ ] DSN uses ?_pragma= form (grep)
- [ ] drift never marks twice for the same liveVersionId value
**DO NOT COMMIT.**

## Completion Report Format

1. Files touched 2. Verify output 3. Deviations

## Review Checklist (For Review Agent)

- [ ] schema columns byte-match C5 (names + status enum)
- [ ] no busy_timeout swallow: second open on same file works in tests

## Notes

- revoke-all CLI in 09 consumes ListActive + client.Unpublish +
  ArchiveWorkflow and MarkStatus(revoked) — pure composition, no new
  registry logic.
