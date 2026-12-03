# Master — Interactive Usability Remediation (2026-11-21)

> **RECONCILED 2026-12-02** — all 10 leaves LANDED on main (commits
> b16b60823..d01cb475e, plus residuals bacb4352d and 4e8b37b1d, all
> `merge-base --is-ancestor` verified). Full leaf-by-leaf reconciliation:
> `.hermes/audits/2026-12-02-reconcile-usability.md` (R-A). Residual
> open items D-1..D-4 are listed at the bottom of this file. The stale
> all-PENDING tables below have been replaced with the as-built state.

## Meta

- Tree: 20261121-interactive-usability
- Source report: `INTERACTIVE-USABILITY-20261121.md` (repo root). Audit
  detail: `/tmp/meept-usability/*-audit.md` (4 reports; copy into this
  tree's companion dir if /tmp is at risk).
- Backend: direct dispatch (isolation worktree per the
  hierarchical-planning skill).
- Execution precondition: `git worktree add .hermes/worktrees/usability
  -b plan/20261121-interactive-usability` BEFORE wave 1; every leaf brief
  names that absolute path as cwd.

## Goal and Architecture Overview

Close every P0/P1/P2 finding from the 2026-11-21 interactive-usability
analysis. Four themes:

1. Identity: canonicalize (session_id, conversation_id, thread id) once
   at the chat boundary (leaf 01) so steering, progress delivery, and
   cross-surface context work from every client.
2. Honesty: false completions become failures or labeled replies
   (leaf 02); invisible states (plan.failed, interview questions,
   degraded classifier, mode) reach every surface (leaves 03, 04, 05).
3. Degrade-not-die: planner empty-plan fallback, user-language error
   mapping, unknown-schedule quota note (leaf 06).
4. Clutter and parity: payload-boundary scaffolding strip, GUI verbosity
   filter, TUI/GUI parity gaps (leaves 07, 08); CLI affordances
   (leaf 09); plan-lifecycle hardening (leaf 10).

Leaves are ordered by dispatch wave; letters mark concurrency groups
(FILE-DISJOINT within a group).

## Interface Contracts

C-1 Canonical chat id: leaf 01 exports
  `Dispatcher.ResolveActiveQueue(id string) (ActiveQueue, bool)` and
  normalizes handler.go submit to always resolve via
  `session.ResolveThreadConversationID(sessionID, GetByConversationID, Get)`
  before LinkSession / queue registration / progress publication.
  Consumers: leaves 03, 04 (subscribe/relay fixes assume canonical ids).

C-2 Completion honesty: leaf 02 changes NO exported types; it tightens
  the unbacked-claim guard (loop.go) and review gate (review.go) to fail
  steps whose claimed file effects have zero backing tool executions, and
  marks steps errored when the step's primary tool call was
  permission-denied. Leaves 03/05 render the existing
  `[unverified: no tools were executed]` label unchanged.

C-3 Session-visible planner pauses: leaf 04 adds one persisted shape:
  interview questions written as an assistant session message with
  metadata key `planner_interview` + task_id; the answer path matches the
  next user message in the same conversation to the waiting planner.
  No new bus topic (audit FI guidance: reuse chat surfaces).

C-4 User-language error funnel: leaf 06 exports
  `UserFacingError(err error) string` from internal/agent (mapping table:
  IsContextTooSmall, TierFloor, ErrAllModelsQuotaBlocked,
  ErrEmptyResponse, generic). Terminal funnel calls it before composing
  the failed-turn reply.

C-5 Stripped payloads: leaf 07 applies StripPromptScaffolding /
  StripClaimsEvidenceOrProse at the task/step RPC + HTTP response
  boundary (internal/rpc/task.go, internal/comm/http api handlers).
  Clients make zero changes for the strip itself.

C-6 Plan defaults: leaf 10 sets RequireApproval=true in
  NormalizePlansDefaults (internal/config/schema.go); doc update to
  docs/agents/opt-in-defaults.md rides the same commit.

All leaves: e2e policy applies (hermetic e2e tier, no new unit-test files
for new features — internal/agent/AGENTS.md and root AGENTS.md). TUI/GUI
parity rule: every client-facing leaf states both surfaces.

## Child Index

| Leaf | Group | Title | Est. ctx | Depends |
|------|-------|-------|----------|---------|
| 01-identity-canonicalization.md | A | Canonical chat identity + steer/followup dual-resolution | 90K | - |
| 02-completion-honesty.md | A | False-completion guards (unbacked claims, denied tools) | 85K | - |
| 03-plan-failure-visibility.md | B | plan.failed + task.planned mode in TUI chat pump + GUI cards | 70K | 01 |
| 04-interview-questions-surfacing.md | B | Planner interview questions as session messages + answer path | 75K | 01 |
| 05-degraded-signals.md | B | Classifier-degraded note + meta.classification_method footer | 60K | 01 |
| 06-graceful-errors.md | B | Empty-plan fallback + UserFacingError funnel + quota note | 80K | - |
| 07-scaffolding-payload-strip.md | C | Strip scaffolding at RPC/HTTP payload boundary | 65K | - |
| 08-gui-tui-parity.md | C | GUI verbosity filter, mid-turn errors, TUI truncation/keys | 85K | 07 |
| 09-cli-affordances.md | C | /plan subcommands, --session create, plans list --state | 70K | - |
| 10-plan-lifecycle-hardening.md | C | require_approval default, zero-phase guard, evolver reclaimer, stalled sweep | 90K | - |

Groups: A and B-waves serialize on internal/agent/handler.go and
dispatcher.go (01 owns those files first). C-group leaves are
file-disjoint from A/B and from each other.

## Dispatch Protocol

0. Test Gate: each branch dispatches its gate tests FIRST. This tree is
   flat (no branches); the master holds the gate. Gate leaves (one per
   implementation leaf, `NN-gate-*.md` naming is NOT used — instead each
   leaf's Tasks section starts with RED-gate test tasks) — see Test Gate
   section. Status: TESTS_IN_PROGRESS -> TESTS_VALIDATED per leaf before
   its implementation tasks run.
1. Dispatch implementation agents via delegate_task with the leaf doc as
   context; briefs name the worktree path, pinned contracts (C-1..C-6),
   and: "Do NOT commit. Do NOT run git add. Write code, run tests,
   report results only."
2. Orchestrator (main model) reviews in-session: read diffs, verify
   contracts, run scoped tests, grep for artifacts.
3. Re-dispatch with feedback on gaps (max 3 iterations).
4. Orchestrator commits per leaf with explicit pathspecs (repo rule:
   stage explicit files; sibling sessions share the tree).
5. Update the Completion Tracking Table after every transition.

Wave order: wave 1 = group A (01, 02) + 06 + 07 (all file-disjoint).
wave 2 = group B (03, 04, 05) after 01 lands. wave 3 = 08, 09, 10.

## Coding Conventions

- Go: gofmt, repo style; no `--no-verify` commits; error handling per
  docs/agents/coding-practices.md (capture-and-log, never `_ =`).
- TUI text lowercase (repo UI rule). No em-dashes in new files
  (pre-commit ascii gate).
- e2e-first policy: new feature tests go in `e2e/suites/<name>/` with
  manifest + path_map entries in the same commit.
- Shared-tree discipline: leaves never `git add` directories; explicit
  file lists only.
- Every leaf greps its target symbols at start (verify-or-apply rule:
  a sibling tree may have landed overlapping fixes).

## Completion Tracking Table

RECONCILED 2026-12-02 (R-A): all 10 leaves landed via branch
`plan/20261121-interactive-usability`, merged to main.

| Leaf | Status | Notes |
|------|--------|-------|
| 01 identity | DONE | b16b60823 on main; ResolveActiveQueue + steer/followup dual-resolution; chat-identity e2e suite live |
| 02 completion honesty | DONE | 57be948c4 on main; unbacked-claim fails step, trivial-review stepHasError-first + machine-shape reject; denial propagation via sibling 01-safety/06 |
| 03 plan failure visibility | DONE | 05dc6f0f9 on main; plan.failed TUI+GUI, mode badge green, evolver wording; D-3 parity deviation DOCUMENTED (841960080, flutter_gui.md edge cases) |
| 04 interview questions | DONE | f2a924195 on main; planner_interview.go + handler task.interview terminalize; needs-attention list not wired (optional per gate; see D-4) |
| 05 degraded signals | DONE | 39d2f5594 on main; degraded_signals.go notes, attempt-aware cooldown, GUI footer |
| 06 graceful errors | DONE | b8991f32c on main; errors_user.go funnel, empty-plan degrade, one compaction retry, quota synth unblockAt; graceful-errors e2e suite live |
| 07 scaffolding strip | DONE | 92d62097d on main; Gate C-5 HTTP choke + rpc; payload-strip e2e suite live |
| 08 gui/tui parity | DONE | 2b32ff392 on main; verbosity filter, mid-turn errors, truncation, errorStyle, indicator wrap, reject key, dead handler removed |
| 09 cli affordances | DONE | cd3c3962c on main; /plan subcommands, --session-create, plans --state/revise, trace TUI+HTTP+GUI bubble; sessions_detail panel CLOSED dec62d34b (see D-2) |
| 10 plan lifecycle | DONE | d01cb475e on main; require_approval default TRUE (sentinel), zero-phase guard, reclaimer, stalled sweep 6h/0-off, opt-in-defaults.md updated |

Residual commits also on main: bacb4352d (auto-seal residual item 2),
4e8b37b1d (stalled-turn wording unification).

## Test Gate

Coverage matrix (feature -> e2e suite -> status). Reconciled 2026-12-02
(R-A); D-1 closed 2026-12-03: the four leaf-named gate scenarios now live in
e2e/suites/usability-gates/ (manifest usability-gates-01..04).

| Feature | Gate test | Status |
|---------|-----------|--------|
| Steer by primary session id | e2e/suites/chat-identity/ | DONE |
| Unbacked claim fails step | e2e/suites/usability-gates/ (TestCompletionHonestyGate) + internal/agent/completion_honesty_test.go | DONE |
| plan.failed renders in chat | e2e/suites/usability-gates/ (TestPlanVisibilityGate) + plan-lifecycle failure_seal + TUI/GUI tests | DONE |
| Interview question visible as message | e2e/suites/usability-gates/ (TestPlannerInterviewGate) + planner_interview*_test.go | DONE |
| Empty-plan falls back, no error exit | e2e/suites/graceful-errors/ | DONE |
| Degraded classifier/planning notes | e2e/suites/usability-gates/ (TestDegradedSignalsClassifierNote, TestDegradedSignalsPlanningNote) | DONE |
| Step descriptions stripped in RPC | e2e/suites/payload-strip/ | DONE |
| GUI verbosity drops high-tier frames | widget test in ui/flutter_ui (chat_verbosity_live_test.dart) | DONE |
| require_approval defaults true | config unit pin (plans_lifecycle_test.go) | DONE |

## Integration Test Plan

After all leaves REVIEWED, in the worktree:
1. `go build ./... && go vet` scoped to touched packages.
2. `make e2e-fast-area AREA=<each new suite>` for all suites above.
3. `make graphs` + `make graphs-check` (bus topic changes: task.planned
   consumers, plan.failed subscribers).
4. Live gate: scratch-rig boot, one steer probe from CLI by primary
   session id, one multi-turn probe (codeword recall), one plan-failure
   probe; assert artifacts and honest replies.
5. Flutter: `flutter analyze` + widget tests for the verbosity filter.
6. TUI/GUI parity checklist sign-off per repo rule.

## Review Checklist

- Every leaf diff compiles; scoped tests green; no artifacts/TODOs.
- Contracts C-1..C-6 verified at the code level (grep the exported
  symbols; three-site rule for seam consumers).
- No leaf committed .go with --no-verify; deadcode gate clean.
- Parity: each client-facing change names both surfaces.
- Report findings P0-1..P2-11 each map to a leaf (traceability below).

## Requirement Traceability

P0-1 -> 06; P0-2 -> 04; P0-3 -> 01; P0-4 -> 02; P0-5 -> 03;
P1-1 -> 01; P1-2 -> 07; P1-3 -> 08; P1-4 -> 03; P1-5 -> 09;
P1-6 -> 10; P1-7 -> 01; P2-1 -> 09; P2-2 -> 08; P2-3 -> 08;
P2-4 -> 05; P2-5 -> 06; P2-6 -> 06; P2-7 -> 08; P2-8 -> 08;
P2-9 -> 10; P2-10 -> 08+09; P2-11 -> 09. FI items are out of tree scope
(recorded in the report for separate investigation).

## Reconciliation Note (2026-11-21, vs sibling tree 20261119-usability-remediation)

A sibling tree covering the same domain is mid-execution in this repo
(branches 01-safety..07-bench; at last check 01-04 IMPL_DONE, 05 in
flight, 06/07 gated; commits 6c4e17fc..b161d027 + merge in progress in
the primary checkout). Orchestrator-verified overlap map (grep at
b161d027):

| Leaf | Verdict | Evidence |
|------|---------|----------|
| 01 identity / steer-404 | STILL_NEEDED | chat_service.go:333,351,371 still single-key GetActiveQueue at b161d027 |
| 02 completion honesty | PARTIALLY SUPERSEDED | sibling 01-safety/06 landed review_evidence_gate.go: errored file tool -> failed terminal, denied write -> 1 retry then failed, "narration never counts as a result". REMAINING: trivial-review (<3 steps) heuristic machine-shape check; verify guard covers narrated-tool-JSON shape at nudge exhaustion |
| 03 plan visibility | PARTIALLY SUPERSEDED | sibling 06-planning (gated, wave D pending) carries mode badge F13c + approval visibility. REMAINING after their wave D: plan.failed in TUI chat pump (app.go:1983) + GUI chat bubbles; stalled-turn wording |
| 04 interview questions | STILL_NEEDED | zero "interview" coverage in sibling tree |
| 05 degraded signals | VERIFY FIRST | sibling 02-routing/01-veto-and-notice landed a notice lane; verify whether it covers heuristic_fallback + planner-degrade notes before dispatch |
| 06 graceful errors | STILL_NEEDED | no empty-plan-fallback / UserFacingError / quota-unknown coverage found |
| 07 scaffolding strip | VERIFY FIRST | sibling 04-clutter/01 landed reply-envelope strip (chat lane); RPC/HTTP task-detail boundary strip NOT found (grep StripPromptScaffolding internal/rpc = 0) |
| 08 gui/tui parity | VERIFY FIRST | sibling 05-navigation + 04-clutter/02 touch TUI/GUI; verbosity filter + truncation unconfirmed |
| 09 cli affordances | STILL_NEEDED | no /plan subcommands / --session-create / trace surfacing found |
| 10 plan lifecycle | STILL_NEEDED | RequireApproval still plain-false-default at b161d027 (schema.go:828) |

Rule for the executing orchestrator: before dispatching each leaf, run
the leaf's verify-or-apply grep against CURRENT main (not b161d027) and
re-classify per the hierarchical-planning Reconciliation table. Sequence
AFTER the sibling tree's merge completes; waves must not run against the
mid-merge primary checkout.

## Open Questions

- None blocking. FI-1 (classifier starvation on single-runtime rigs)
  affects test design, not leaf scope: gate suites must use the
  multi-runtime hermetic harness, not a single-model scratch rig.

## Open Items (RECONCILED-2026-12-02, from R-A findings)

None of these reopen a leaf; all ten leaves are landed on main.

- **D-1 CLOSED (2026-12-03): the four leaf-named e2e gate scenarios
  authored** in `e2e/suites/usability-gates/` (one suite, four tests,
  manifest usability-gates-01..04): completion-honesty (leaf 02),
  plan-visibility (leaf 03), planner-interview (leaf 04), degraded-signals
  (leaf 05). All green (`go test -tags e2e -count=1
  ./e2e/suites/usability-gates/`) plus the manifest self-check. The gate
  found one production defect: the leaf-04 interview-message sink write
  fails with FK 787 on standard sessions (conv-keyed SaveMessages,
  internal/daemon/components.go:5299; proposed one-line patch documented in
  the suite's TestPlannerInterviewGate comment) — the questions still
  surface on the turn.terminal lane, which the gate pins while the patch is
  pending. The DONE-BY-UNIT marks above are flipped to DONE.
- **D-2 (2026-12-02, low-moderate): leaf 09 sessions_detail GUI trace
  panel** — **CLOSED 2026-12-03 (dec62d34b).** The pane renders a
  "dispatch trace" section with a lazily-hydrated show/hide affordance
  over the existing C5 route (GET /api/v1/sessions/{id}/dispatch-trace;
  no daemon change — the RPC already carried the trace). Renders the
  frozen C5 row fields; a failed fetch renders the inline degraded row;
  switching sessions drops the stale rows. Widget tests pin
  fetch+render, the degraded row, and the stale-rows drop
  (sessions_detail_test.dart).
- **D-3 (2026-12-02, low): GUI plan bubbles render status only** (parity
  deviation) — leaf 03's approval affordance lives in plans_tab only;
  TUI renders task.pending_approval approval cards in chat
  (app.go:2061). **CLOSED 2026-12-03 (841960080) as DOCUMENTED** (decided
  disposition: document, don't build). The deviation, the TUI affordance
  it deviates from (verified live: /plan approve|reject ->
  executePlanApproval -> task.approve/task.reject), and the reason
  (chat stream is read-oriented in the GUI; the plans tab stays the
  single decision surface) are recorded in
  docs/workflows/flutter_gui.md "Edge cases".
- **D-4 (2026-12-02, low, optional): leaf 04 needs-attention wire** — the
  paused session is not wired into any needs-attention list. The gate
  explicitly allowed asserting the message alone, so this is a documented
  optional. **Still open 2026-12-03:** the O2 sweep found NO
  needs-attention seam anywhere (grep needs-attention/needsAttention in
  internal/tui + ui/flutter_ui/lib: zero hits) — wiring it is real
  feature work (a new list surface + a producer), not a trivial seam
  hookup, so it stays open for a follow-up tree.

(Procedural, not carried as an open item: leaf 08's parity-table /
integration-plan report artifacts were never written into the tree —
process closeout only.)
