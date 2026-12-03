# Post-Completion Hook + Prefilter — Implementation Leaf

> **For the implementing agent:** Make the committed gate tests' T1, T5,
> T6 rows pass. Do NOT weaken gate tests. Do NOT commit. Write once.
> HOT FILE: internal/agent/loop.go — you are the SOLO writer this wave.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** C-RS4: the regex prefilter over completed replies + the
  post-completion hook in the RunOnceWithParts reply-assembly seam:
  budget (1 judge call/turn), skip-when-signal-fired, turn-scoped
  verdict storage, and the streamAttemptEpoch reset on any armed retry.
- **Dependencies:** 01 + 02 REVIEWED
- **Estimated Context:** 80K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B-seq (solo; after 02)

## Goal

With the feature ON, a prefilter-flagged soft-decline reply triggers
exactly one judge call and stores the verdict turn-scoped for branch
02's policy engine. Everything else — no prefilter hit, signal already
fired, feature off — completes byte-identically.

## Context

- [internal/agent/loop.go:3994] - RunOnceWithParts: the hook entry
  (post-completion, AFTER the provider-signal refusal branch has had
  its chance)
- [internal/agent/loop_refusal.go:31] - maxRefusalFallbackHops: D1
  assumption = the supervisor budget is SEPARATE (1/turn), never spent
  from this counter
- [internal/agent/loop_refusal.go:345-376] - streamAccumulator +
  streamAttemptEpoch: the retry-armed reset to reuse verbatim
- [internal/agent/loop_refusal.go:177] - refusalFallbackServedModel:
  the turn-scoped storage pattern for the verdict slot
- [docs/research/refusal-judge-contract.md §4] - FROZEN prefilter
  phrase list + false-positive notes

## Verified Anchors

- [internal/agent/loop.go:3994] - RunOnceWithParts signature
- [internal/agent/loop_refusal.go:31] - hop budget (untouched)
- [internal/agent/loop_refusal.go:362] - newStreamAccumulator epoch
  snapshot

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/agent (new file supervisor_hook.go):
// func (l *AgentLoop) supervisorPrefilter(reply string) bool — FROZEN
//   phrase list from the research doc, compiled once at wiring.
// func (l *AgentLoop) runSupervisorHook(ctx, userPrompt, reply string) string
//   — returns the (possibly action-modified) reply; internally enforces
//   budget 1/turn, skip-if-signal-fired, stores verdict turn-scoped.
// Turn-scoped accessors (gate T6): supervisorVerdict() (SupervisorVerdict, bool).
```

### What This Leaf Consumes

- [C-RS1] Enabled/TimeoutMs fields (01)
- [02-judge-lane] runSupervisorJudge
- [C-RS4] hook ordering + budget + epoch-reset rules (master)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Prefilter: compile the FROZEN phrase list once; table-driven over gate corpus shapes (hit / miss / partial_boundary bait) | Create: internal/agent/supervisor_hook.go; Test via gate | `go test ./internal/agent/ -run TestSupervisorBudget -count=1` | hook absent | gate T5 GREEN | Given research-doc phrases; Then a soft-decline reply hits, a normal reply misses |
| T2 | Hook entry in RunOnceWithParts reply assembly: only when Enabled AND prefilter hit AND no provider-signal RefusalError fired this turn AND budget unspent | Modify: internal/agent/loop.go (one call site + guard) | `go test ./internal/agent/ -run TestSupervisorInert -count=1` | hook absent | gate T1 stays GREEN (off) + T5 exact counts | Given all four guards; Then judge called once; Given any guard false; Then zero calls |
| T3 | Verdict storage: turn-scoped slot (refusalFallbackServedModel pattern); cleared at fresh-turn state reset alongside clearRefusalFreshTurnState | Modify: supervisor_hook.go + loop_refusal.go fresh-turn reset | `go test ./internal/agent/ -run TestSupervisorVerdictAccess -count=1` | slot absent | gate T6 GREEN | Given stored verdict; Then accessor returns it; Given next fresh turn; Then slot empty |
| T4 | Retry-armed epoch reset: if the action path (branch 02) arms a retry, bump streamAttemptEpoch so the live preview resets — export the bump the policy engine calls | Modify: supervisor_hook.go | `go test ./internal/agent/ -run TestSupervisorEpoch -count=1` (gate may fold into T5) | reset absent | epoch moves on armed retry | Given armed retry; Then accumulator text resets (streamAccumulator.observe sees new epoch) |
| T5 | D1 budget: separate supervisorBudget counter (default 1/turn), NEVER touching refusalFallbackHops; consumed per judge call | Modify: supervisor_hook.go | `go test ./internal/agent/ -run TestSupervisorBudget -count=1` | counter absent | gate T5 exact counts; refusalFallbackHops unchanged | Given two prefilter hits in one turn window; Then exactly one judge call; hop counter untouched |

## Self-Verification Checklist

- [ ] Early-exit ordering untouched (hook strictly AFTER the refusal branch)
- [ ] Feature-off path adds ZERO work to the reply assembly (single
      Enabled check first)
- [ ] Fresh-turn reset clears the verdict slot; park/resume keeps it
      (mirror the hop-budget lifecycle comment)
- [ ] No user/reply text in logs

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. gate run tail; 3. deviations (esp. exact hook
   line placement in RunOnceWithParts).

## Review Checklist (For Review Agent)

- [ ] Hook call site is AFTER the existing refusal error branch in
      RunOnceWithParts (grep the ordering)
- [ ] Budget counter is a NEW field, not a reuse of refusalFallbackHops
- [ ] Prefilter compiles once (not per-call regex compilation)
- [ ] loop.go diff is minimal: one guard + one call (+ any accessor
      plumbing 02 needs)

## Notes

- Branch 02's policy engine calls INTO these accessors; do not
  pre-implement any action here beyond the exported epoch bump.
- If the reply-assembly seam in RunOnceWithParts has moved since
  authoring (line drift), re-anchor by symbol search, never by stale
  line number, and record the new anchor in the report.
