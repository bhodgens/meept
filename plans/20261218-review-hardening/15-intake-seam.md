# Leaf 15: Intake Poller Seam + Webhook Source - Implementation Leaf

> **For the implementing agent:** Implement with TDD against gate G-INTK.
> Do NOT commit. No read_file — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** HI-6 — exported Poller interface, intake.sources config,
  webhook intake source.
- **Dependencies:** G-INTK (TESTS_VALIDATED)
- **Estimated Context:** 60K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Concurrency Group:** G

## Goal

1. internal/intake/poller.go: promote the de-facto interface (github.go:3
   calls GitHubPoller "the first Poller implementation") to an exported
   named interface; make GitHubPoller satisfy it explicitly.
2. config `intake.sources`: list of {kind, ...params}; kind "github"
   carries repo+filter (today's construction moves into the registry
   loop at the daemon wiring site — grep where NewGitHubPoller is built);
   kind "webhook" new.
3. Webhook source: POST /api/v1/intake/events (auth = existing HTTP
   middleware; payload {source_id, event_id, title, body, labels?}) ->
   same Projector.EnsureProjectionWithSteps path (projector.go:144) that
   GitHub tickets use -> plan phase tree. event_id idempotency: dedupe
   key (reuse the queue/idempotency pattern already in intake writeback —
   grep), re-post = no-op 200.
4. Watermarks: webhook needs no poll loop; register as poller w/
   Poll() returning empty (or split the seam: sources without polling —
   pick the cleaner shape, document).

## Verified Anchors

- internal/intake/github.go:3-66, projector.go:107/144
- internal/rpc/intake_status.go (status surface to extend minimally)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- [HI-6] Poller interface, intake.sources shape, route + payload

### What This Leaf Consumes

- existing projector + githubsvc filter types

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | seam + config + registry | internal/intake/{poller.go new, github.go, projector.go}, daemon wiring, schema.go | `go test ./internal/intake -run 'TestPollerSeam|TestProject' -count=1` | was RED | GREEN | github path unchanged |
| T2 | webhook source + route + dedupe | intake + internal/comm/http, docs row | same | was RED | GREEN | dup event single projection |

## Self-Verification Checklist

- [ ] Existing intake tests (poller_test, writeback_test, bughunt pin) green
- [ ] Route registered behind existing auth middleware (verify, don't assume)
- [ ] fmt/lint

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** tail
3. **Seam shape decision:** [poll-loop vs push adapter]

## Review Checklist (For Review Agent)

- [ ] One projection path for both sources (no parallel copy)
- [ ] APPROVED or gaps
