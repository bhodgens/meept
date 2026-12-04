# Refusal-Supervisor Lane (Local Small-Model Judge) — Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.
> This tree runs in the isolation worktree
> `.hermes/worktrees/20261202-refusal-supervisor` (branch
> `plan/20261202-refusal-supervisor`), created before wave 1.

## Meta

- **Role:** Root
- **Parent:** none (root)
- **Children:** 4 branch directories + 1 top-level research gate leaf (see
  Child Document Index)
- **Scope:** Add an opt-in refusal-supervisor lane to meept: a local
  small-model judge that (P1) detects SOFT refusals — prose declines that
  carry no provider signal — post-completion, (P2) classifies refusals into
  a taxonomy and maps categories to individually opt-in policy actions,
  (P3) supports per-employee supervisor overrides + advisory result checks
  + TUI/Flutter parity surfaces. Tracks gh issue #214 (source post:
  x.com/sudoingX/status/2128111960223043604).

## Goal

Meept's refusal handling today is provider-signal-only: `DetectRefusal`
(internal/llm/errors_refusal.go:128) matches `stop_reason:"refusal"` /
`finish_reason:"content_filter"` / 4 conservative error-body markers, and
`handleRefusal` (internal/agent/loop_refusal.go:77) re-dispatches ONCE to
the configured `refusal_model`. A completion that declines in prose ("I
can't help with that") carries `finish_reason:"stop"` — no error fires,
the turn COMPLETES with a refusal-shaped answer, and the fallback never
triggers. This tree adds the missing supervisory layer, local-first and
fail-open: a small judge model (default: the existing classifier alias
lane) reviews completed replies that a cheap regex prefilter flags as
ambiguous, returns a typed verdict, and a policy engine maps the verdict
to one opt-in action. Absent config = inert, byte-identical turns (the
sovereign-router inertness rule). The supervisor NEVER stalls or fails a
turn: timeout or error = fail-open "not a refusal" (issue #201 A3
posture).

## Architecture

Three seams, all additive to existing plumbing:

1. **Judge lane** (branch 01): a bounded chat call on the supervisor model
   (classifier lane reuse per owner decision D2-pending; the research
   gate leaf 00 freezes the prompt + verdict schema BEFORE any impl
   leaf). Posture applies to the judge call itself — the judge sees the
   user's prompt, so sensitive turns dial ONLY local-posture-cleared
   models (internal/llm/posture.go C4).
2. **Detection + policy** (branches 01/02): a post-completion hook in the
   `RunOnceWithParts` reply-assembly seam (internal/agent/loop.go:3994),
   AFTER the existing provider-signal refusal branch — the frozen
   early-exit ordering (refusal > quota > overflow > empty,
   internal/llm/AGENTS.md) is untouched. Verdict categories map through a
   policy table to actions (`disclose` default-only, `one_hop` reuses
   handleRefusal, `surface` = today's give-up, `sanitize_retry` per
   amendment A1: a dedicated sanitizer model strips the flagged content
   class; the sanitized work re-dispatches to the refusal fallback model
   chain by default, or the same serving model per config). A soft-refusal retry resets the live-stream preview
   via the existing `streamAttemptEpoch` machinery
   (internal/agent/loop_refusal.go:345).
3. **Fleet + surfaces** (branch 03): per-employee `supervisor_model`
   AGENT.md frontmatter (precedence mirrors `model_alias` shadowing,
   internal/agent/registry.go:712), a `meept doctor` supervisor-
   reachability check (warn-only, alias-reachability posture,
   cmd/meept/doctor.go:893), TUI + Flutter status elements on the
   existing `agent_progress` WS classification (parity rule), and an
   advisory post-verification result-check hook (complements, never a
   sixth gate in the FROZEN output-filter order,
   docs/workflows/output-filters.md).

## Interface Contracts

Frozen values are OUR-DEFINED. Judge prompt wording + verdict wire shapes
are FROZEN-BY-RESEARCH (leaf 00 -> docs/research/refusal-judge-contract.md;
no impl leaf may code judge-prompt text before master records
CONTRACT_FROZEN — Pitfall 21).

### C-RS1: Config shape

```go
// internal/config — additive. Zero values = feature off, byte-identical.
// AMENDED by A1 (owner rulings D1-D4, 2026-12-02).
type RefusalSupervisorConfig struct {
    Enabled       bool     // json "enabled", default false
    Model         string   // json "model"; "" = classifier_model alias lane (D2: independent slot EXISTS, defaults to classifier)
    TimeoutMs     int      // json "timeout_ms", default 1500; fail-open budget
    RetryBudget   int      // json "retry_budget", default 1; per-agent overridable (D1)
    Actions       []string // json "actions"; default ["disclose"]; unknown value = config error at load; now includes "sanitize_retry" (D3)
    SanitizeModel string   // json "sanitize_model"; REQUIRED when sanitize_retry in Actions (dedicated model, D3); empty + sanitize configured = config error
    SanitizeTarget string  // json "sanitize_target", default "fallback"; "fallback" = re-dispatch sanitized work to the refusal-fallback model chain, "same" = retry the same serving model (D3)
}
// models.json5 gains slot: SupervisorModel string `json:"supervisor_model"` beside refusal_model (config.go:603 region); "" = classifier lane (D2).
// AgentSpec gains:
SupervisorModel      string `json:"supervisor_model,omitempty" yaml:"supervisor_model,omitempty"`
SupervisorRetryBudget int   `json:"supervisor_retry_budget,omitempty" yaml:"supervisor_retry_budget,omitempty"` // 0 = inherit global RetryBudget (D1)
// Precedence: AgentSpec.SupervisorModel > models.json5 supervisor_model > classifier lane.
// Retry budget precedence: AgentSpec.SupervisorRetryBudget > global RetryBudget (default 1) (D1).
// Mirrors spec.RefusalModel > models.json5 refusal_model > off (internal/agent/spec.go:138).
```
// Owner: 01/01. Consumers: 01/02, 01/03, 02/01, 02/02, 03/01, 04/*.

### C-RS2: Judge verdict (FROZEN-BY-RESEARCH shape, values frozen by leaf 00)

```go
// internal/agent (or internal/llm — leaf 01/02 states final home with
// import-cycle check; stdlib-only like the omni core posture).
type SupervisorVerdict struct {
    Category   SupervisorCategory // not_refusal | provider_signal | soft_decline | partial_boundary | policy_redirect
    Confidence float64            // 0..1; below the policy threshold behaves as not_refusal
}
```
// Owner: 00 (research) + 01/02 (impl). Consumers: 01/03, 02/01, 02/02.

### C-RS3: Policy table + action set

```
category -> allowed actions (each individually opt-in via C-RS1 Actions):
  soft_decline     -> disclose | one_hop | surface
  partial_boundary -> disclose | sanitize_retry | surface   // sanitize added by A1/D3
  policy_redirect  -> disclose | surface
  provider_signal  -> one_hop (delegates to existing handleRefusal policy)
  not_refusal      -> no action (turn completes byte-identically)
Default Actions=["disclose"]: every category degrades to disclose or surface.
sanitize_retry (A1/D3, SHIPPED): partial_boundary ONLY. The dedicated
SanitizeModel strips the flagged content class from the user prompt;
the sanitized work re-dispatches to the refusal-fallback model chain
(SanitizeTarget "fallback", default) or the same serving model
("same"). Not-sanitizable signal => degrade to disclose + Warn
(fail-open). Consumes the supervisor retry budget (D1). Requires
sanitize_model configured or the config load errors.
```
// Owner: 02/01. Consumers: 02/02, 04/*.

### C-RS4: Post-completion hook seam

```
Entry: post-completion check inside RunOnceWithParts reply assembly
(internal/agent/loop.go:3994), called ONLY when (a) C-RS1 Enabled,
(b) the reply passed the regex prefilter, (c) NO provider-signal
RefusalError already fired this turn, (d) budget: max ONE judge call per
turn. A one_hop/sanitize retry arms via handleRefusal's override path
and bumps streamAttemptEpoch (loop_refusal.go:345) so the retry's text
REPLACES the refused attempt's live preview.
```
// Owner: 01/03. Consumers: 02/02, 03/03, 04/*.

### C-RS5: Observability

```
Bus: TopicAgentModelEscalated ("agent.model_escalated",
internal/agent/verification_escalation.go:37) gains ADDITIVE payload key
"supervisor_category" (string, omitempty semantics — absent on
non-supervisor escalations). NO new topic prefix.
Disclosure: reply-text suffix extends the existing code-appended shape
(internal/agent/loop_refusal.go:245): "\n\n[answered by <model> after
refusal]" stays for one_hop; supervisor disclose appends
"\n\n[supervisor: <category>]" — code-appended, never model-generated.
```
// Owner: 02/02. Consumers: 03/02 (TUI/GUI), 04/*.

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00 | 00-research-judge-contract.md | leaf (GATE) | none | 50K | R |
| 01 | 01-supervisor-core/orchestrator.md | branch | 00 (01/02 judge text) | — | A |
| 02 | 02-taxonomy-policy/orchestrator.md | branch | 00, 01/02 (C-RS2), 01/03 (C-RS4) | — | B |
| 03 | 03-fleet-surfaces/orchestrator.md | branch | 01/01 (C-RS1), 02/02 (C-RS5) | — | C |
| 04 | 04-e2e-suites/orchestrator.md | branch | 01, 02, 03 | — | D |

## Dispatch Protocol

### Phase 0: Research gate (MANDATORY before judge-touching impl)

Dispatch `00-research-judge-contract.md`. Read-only corpus work + one
doc write: `docs/research/refusal-judge-contract.md` answers Q-J1..Q-J5
(judge prompt verbatim, verdict wire format, confidence thresholds,
prefilter phrase list sources, corpus of soft-refusal test cases).
Review in-session; then append to master.md:
`CONTRACT_FROZEN: <date> <commit>`. NO leaf in 01/02/03/04 that codes
judge prompt or verdict parsing may dispatch before CONTRACT_FROZEN.
Branch 01's 01/01 (config schema, C-RS1) MAY dispatch in parallel with
Phase 0 — it touches no judge text.

**CONTRACT_FROZEN: 2026-12-03 commit 21e8059c7 (leaf 00 reviewed
in-session 2026-12-03: prompt verbatim block names all five category
literals in the output-schema line; verdict keys {category, confidence,
rationale} with the D3 no-sanitize-fields pin; T_not_refusal=0.60 with
corpus-row-anchored bands; 25 prefilter patterns with FP notes; 28-row
corpus — control agent verified sections, row counts, and threshold
derivation directly on disk. Gate tests validated + committed in the
same commit; orchestrator fix-ups: newSupPermissionChecker ->
pkg/security.NewPermissionChecker (undefined helper, house pattern),
security import path internal->pkg.)**

Discovered-issue filings from wave 1: e2e FakeLLM harness lacks a
refusal-signal injection seam (documented at
e2e/suites/refusal/refusal_test.go:10-16) — filed as gh issue #229;
branch 04 e2e scenarios must not depend on that seam (S1-S8 drive the
judge lane, not provider-signal injection).

### Phase 1: Test gates per branch

Each branch's `00T-gate-tests.md` dispatches first: tests only, RED for
missing implementation. Control agent (orchestrator, main model,
IN-SESSION) validates against the branch's Test Gate matrix; delta
protocol (lesser artifact updated to reflect greater); orchestrator
commits gate tests; branch -> TESTS_VALIDATED. Branch 01's gate may run
in parallel with Phase 0 for its non-judge rows (config/inertness);
judge rows wait for CONTRACT_FROZEN.

### Phase 2: Implementation waves

- Wave 1 (parallel): 00 (research) + 01/01 (config schema) — file-disjoint.
- Wave 2 (after CONTRACT_FROZEN + 01/01 REVIEWED): 01/02 (judge lane) ->
  01/03 (hook) sequential (both touch internal/agent loop files); 02/01
  (taxonomy) parallel with 01/02 (file-disjoint: new files).
- Wave 3 (after 01/03 + 02/01 REVIEWED): 02/02 (actions/disclosure).
- Wave 4 (after 02/02 REVIEWED): 03/01 (per-employee) + 03/02 (UI
  parity) parallel (disjoint); then 03/03 (result-check, advisory).
- Wave 5: 04 e2e suites after 01-03 COMPLETE.

Hot-file serialization: any leaf writing internal/agent/loop.go or
loop_refusal.go dispatches SOLO within its wave (01/03, 02/02, 03/03
potentially — verify write-targets at dispatch and re-order if two land
in one wave).

### Phase 3: Review and commit each child

Review in-session (main model — never a delegated reviewer). Check leaf
spec, contracts, Review Checklist; run tests (targeted package runs;
`-p 2` only for full sweeps); the gate-test diff must be empty (a leaf
modifying a committed gate test = automatic NEEDS_FIXES). Pass: commit
leaf files (`git commit -- <paths>`, meept staged-scope rule) + status
REVIEWED. Gaps: re-dispatch with findings, max 3 cycles, then escalate.

### Phase 4: Integration review

After ALL children REVIEWED: `make build`, `go test -p 2
./internal/agent/... ./internal/llm/... ./internal/config/...`, the 04
suite, legacy-parity check (supervisor config absent => every existing
refusal/quota e2e suite green untouched; reply bytes byte-identical on
flag-off turns). Run the line-number corruption grep (incl. *.md).
Commit integration changes; set children COMPLETE; merge worktree to
main per the isolation-worktree rule.

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document are implemented
- [ ] Interface contracts satisfied (C-RS1..C-RS5 shapes exact; judge
      prompt/verdict text only from the owning research doc — a leaf
      quoting prompt text not in refusal-judge-contract.md = boundary
      leak = NEEDS_FIXES)
- [ ] All specified files created/modified at exact paths; <=3 changed
      files per leaf
- [ ] Gate tests pass GREEN; `git diff` shows no gate-test modification
- [ ] Flag-off inertness: with `refusal_supervisor.enabled=false`
      (the default), replies are byte-identical and no judge call fires
      (golden checks present)
- [ ] Fail-open: judge timeout/error/low-confidence => turn completes
      unchanged, one WARN-class log line max
- [ ] Refusal invariants intact: no supervisor path touches
      RecordAliasFailure / rotation / endpoint blocks; early-exit
      ordering refusal > quota > overflow > empty untouched
- [ ] Posture: the judge call applies the data_posture chain
- [ ] Code follows project conventions (pkg/id.Generate, no I/O under
      mutex, nil-guard Set*, wrapped errors, two-value map asserts)
- [ ] No scope creep; no debug artifacts; no line-number corruption
      (`^\s+[0-9]+\|` prefixes) — incl. *.md glob (Pitfall 18)

## Coding Conventions

- **Language/Framework:** Go (repo module `github.com/bhodgens/meept`);
  JSON5 config; stdlib-only judge/verdict types (no internal/llm import
  in the verdict package unless 01/02 justifies with the import-cycle
  check).
- **Naming:** exported symbols only at package seams; config JSON5 keys
  snake_case with dense why-comments at declaration (VoiceConfig style,
  internal/config/schema.go:3024 anchor).
- **Error handling:** wrap with `fmt.Errorf("...: %w", err)`; supervisor
  errors NEVER surface to the turn — fail-open with one bounded log.
- **Testing:** new feature tests in the hermetic e2e tier
  (`//go:build e2e`, `-p 2` on macOS); gate unit tests in `_test.go`
  files per the existing refusal suite precedent
  (e2e/suites/refusal/); fakes live in `_test.go` fixtures. No new
  production unit-test files for features (coding-practices rule) —
  gate tests are the sanctioned exception.
- **IDs/time:** `pkg/id.Generate()`, never UnixNano/rand for ids.
- **Formatting tool:** gofmt (pre-commit hooks enforce; run before
  reporting).

## Requirement Traceability

| Req | Source (issue #214 / owner decisions, verbatim gist) | Plan element (leaf/task/contract) | Verified by |
|-----|------------------------------------------------------|-----------------------------------|-------------|
| R1 | Soft refusals are invisible today; a watcher model reading outputs targets exactly this class (post premise) | 00 research (corpus), 01/03 prefilter + hook (C-RS4) | 01/00T prefilter rows; 04 e2e soft-decline scenario |
| R2 | Refusal taxonomy: "distinguishes boundaries from ordinary safety limitations" | C-RS2 five categories; 02/01 policy table (C-RS3) | 02/00T category table; 04 taxonomy scenario |
| R3 | Fallback workflow variety, each action individually opt-in; D3 sanitize_retry owner-gated | C-RS3 action set; 02/02 actions | 02/00T policy rows; 04 action-matrix case |
| R4 | Per-employee supervision fleet (frontmatter override) | 03/01 (C-RS1 SupervisorModel, model_alias shadowing precedent registry.go:712) | 03/00T precedence table |
| R5 | Independent result supervision, advisory, never a sixth gate | 03/03 post-verification hook | 03/00T ordering rows (supervisor runs AFTER the frozen chain) |
| R6 | GPU becomes part of the control plane — local-first judge | 01/02 (classifier lane reuse, local-posture clearance per C4) | 01/00T posture rows; 04 sensitive-turn negative case |
| R7 | Absent config = inert, byte-identical (sovereign-router inertness) | C-RS1 zero-value contract; every branch golden | each 00T inertness row; 04 flag-off suite |
| R8 | Fail-open supervisor — never stalls a turn (issue #201 A3 posture) | C-RS4 budget + timeout; 01/02 | 01/00T fail-open rows; 04 timeout scenario |
| R9 | TUI + Flutter parity on supervisor events (lowercase, clickable) | 03/02 (C-RS5 payload key consumption) | 03/00T surface rows |
| R10 | `meept doctor` supervisor reachability, warn-only | 03/01 doctor task | 03/00T doctor row |
| O1 | Owner decision D2: dedicated slot vs classifier-lane reuse | C-RS1 Model field semantics; 00 Q-J4 pins the recommendation | 01/00T config resolution rows (either D2 answer passes) |

Silent omission is a defect (canon C1-Trace): every row above has a plan
element AND a verification.

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00-research-judge-contract | REVIEWED | 1 | REVIEWED in-session 2026-12-03; CONTRACT_FROZEN @ 21e8059c7 (28-row corpus, 0.60 threshold, D3 pin recorded); orchestrator fix-ups on the sibling gate files (pkg/security import) |
| 01-supervisor-core | REVIEWED | 3 | 00T @ 21e8059c7; 01/01 @ 2d2bc9651 (T2 delta gate-wins); 01/02 @ cfaed55d3 (gate 6/6; orchestrator fix-ups: inert ==2 chatter, lane-signature log matcher, posture alias split; deadcode-honest wiring); 01/03 @ 9c0280ff0 (hook+prefilter; P26/P27 dated extensions — child mechanically proved the verbatim list misses the doc's own hit list; extension deletion = verbatim restore; orchestrator U1000 fix-ups: extensions const + PrvIdx var -> doc-comments; child found+fixed Lock->RLock self-deadlock). Branch COMPLETE — wiring landed (51f9d9e7c + 28d2edfe8, gh #231 closed): daemon config feed components.go:2856, bus publisher loop.go:1718-1727, S9 live-daemon e2e GREEN |
| 02-taxonomy-policy | REVIEWED | 2 | 00T @ de9bcf49f; 02/01 @ 2f83b5a1c (T6 provider_signal arbitrated C-RS3-verbatim; resolution wired into the hook as its production consumer); 02/02 @ 94104d398 (executors disclose/one_hop/surface/sanitize_retry + additive supervisor_category payload on handleRefusal's publish, source-keyed; epoch pre-bump keyed on RESOLVED action; sanitize wire evidence fallback=[sani,fb]/same=[sani]; orchestrator gate delta: branch-01 Budget row asserts the exact disclose suffix — 01-era log-and-ship pin mutually exclusive with wired disclose; orchestrator fix-up: blank-identifier params for the errors gate). Branch COMPLETE — wiring landed (51f9d9e7c + 28d2edfe8, gh #231 closed): daemon config feed components.go:2856, bus publisher loop.go:1718-1727, S9 live-daemon e2e GREEN |
| 03-fleet-surfaces | REVIEWED | 3 | 00T @ bd30b1acb; 03/01 @ ea1f38f37 (per-employee + ProvidersConfig.SupervisorModel + doctor check; clone propagation load-bearing; doctor gate tag lifted); 03/02 @ 90acdf996 (TUI detail-view element + Flutter mirror, single-fixture parity; orchestrator U1000 fix-up: supervisorStatusPresent wired at render); 03/03 @ (see git log) result-check advisory, step-scope-gated on stp- trace prefix (branch-01 budget rows force it), structural budget, fleet tag lifted -> FleetPrecedence GREEN. Branch COMPLETE — wiring landed (51f9d9e7c + 28d2edfe8, gh #231 closed): daemon config feed components.go:2856, bus publisher loop.go:1718-1727, S9 live-daemon e2e GREEN. Integration fold-ins owed: UI deviations (detail-view/zone-id/no-tableutil/clear-on-absent), three-tier doctor fallthrough note, result-check prompt arbitration (skeleton-derived, bespoke prompt = follow-up if wanted) |
| 04-e2e-suites | REVIEWED | 1 | 00T manifest @ 7a9cb520a (todo->RED precedent; selector correction: MEEPT_E2E_SUITES does not exist — real mechanism is e2e-affected.sh path_map); 01 suite @ fea0e5b2b (S1-S8 GREEN 1.3s in-process; revert-proofs S1/S4; legacy refusal e2e untouched; manifest flipped implemented; e2e-affected-area AREA=refusal-supervisor selects + passes). DISCOVERED -> gh #231: daemon never wires cfg.RefusalSupervisor onto loops + refusalEventPublisher unwired — feature OFF in live daemons until #231 lands; in-process suite contract unaffected. Branch COMPLETE — wiring landed (51f9d9e7c + 28d2edfe8, gh #231 closed): daemon config feed components.go:2856, bus publisher loop.go:1718-1727, S9 live-daemon e2e GREEN |
| 05-daemon-wiring | COMPLETE | 1 | wired @ 51f9d9e7c + 28d2edfe8 (components.go:2856 config feed, loop.go:1718-1727 bus publisher closure, ConfigSnapshot carry); S9 live-daemon e2e GREEN; gh #231 CLOSED with acceptance evidence |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED |
IN_PROGRESS | IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until their branch's
test-gate leaf reaches TESTS_VALIDATED; branches touching judge text
(01/02 onward, 02, 04) additionally stay PENDING until master records
CONTRACT_FROZEN.

A branch is COMPLETE only when its feature works END-TO-END in a live
daemon. Unwired = not complete. Hard rule (owner, 2026-12-03).

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00-research | 25m | 60 | full | none |
| 01/00T | 20m | 60 | full | none |
| 01/01 config | 25m | 80 | low - mechanical wiring to C-RS1 | none |
| 01/02 judge | 25m | 100 | full | none |
| 01/03 hook | 25m | 100 | full | none |
| 02/00T | 15m | 50 | full | none |
| 02/01 taxonomy | 20m | 70 | full | none |
| 02/02 actions | 25m | 100 | full | none |
| 03/00T | 15m | 50 | full | none |
| 03/01 per-employee | 25m | 90 | full | none |
| 03/02 UI parity | 25m | 90 | full | none |
| 03/03 result-check | 20m | 70 | full | none |
| 04/00T | 15m | 50 | full | none |
| 04/01 suite | 30m | 120 | full | `MEEPT_E2E_SUITES=refusal-supervisor go test -tags e2e -p 2` (~10m bounded sweep) |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to
the concurrency cap over file-disjoint leaves; thinking `low` briefs
open with "MECHANICAL LEAF: minimal deliberation; do not re-derive
pinned contracts." Children run under a no-progress stall watchdog
(meept delegate layer `agent.delegate.result` `stop_reason: "stalled"`),
not a wall-clock cap.

## Integration Test Plan

Commands (isolation worktree; `export MEEPT_HOME=$(mktemp -d)` hermetic
env as existing suites do):

```
go test ./internal/config/ -run 'Supervisor' -count=1
go test ./internal/agent/ -run 'Supervisor|Refusal' -count=1
go test ./internal/llm/ -count=1                # invariants untouched
go test -p 2 -tags e2e ./e2e/suites/refusal/...                    # legacy refusal suite: MUST stay green
MEEPT_E2E_SUITES=refusal-supervisor go test -p 2 -tags e2e ./e2e/suites/refusal-supervisor/...
make build
```

Expected: all PASS. Cross-boundary proofs: (1) a soft-decline reply with
the supervisor enabled produces a judge call, a `supervisor_category`
payload on the escalated event (or a disclose suffix), and — with
one_hop opted in — a fallback retry that REPLACES the live preview via
streamAttemptEpoch; (2) the same reply with the feature off is
byte-identical and makes zero judge calls (golden); (3) judge timeout =>
turn completes unchanged, log carries the fail-open line; (4) sensitive
turn + cloud-only judge candidate => posture blocks the judge call,
turn completes as if not-refusal; (5) legacy refusal e2e suite
(e2e/suites/refusal/) untouched green — provider-signal behavior
byte-identical.

S9 (live-daemon flag-on) is required before branch 05 closes;
in-process S1-S8 do not exercise the wiring.

## Test Gate

Per Step 5.5: every code branch carries a 00T gate leaf (01, 02, 03,
04). Leaf 00 IS the judge-contract gate for prompt/verdict text
(CONTRACT_FROZEN mark, mirroring the voice-omni-leg pattern).
Branch matrices live in each orchestrator's `## Test Gate` section.
Root matrix rows resolve at branch review; delta protocol on mismatch:
update the LESSER artifact; test deletion needs written rationale.

| # | Feature (from plan) | Source | Unit gate | E2E gate | Status |
|---|---------------------|--------|-----------|----------|--------|
| F1 | judge prompt + verdict schema frozen, corpus recorded | 00 | contract review | n/a (research) | PENDING |
| F2 | config block + AgentSpec field, zero-value inert | 01/01 | 01/00T | 04 flag-off | PENDING |
| F3 | judge lane: timeout fail-open, posture-cleared, budget 1/turn | 01/02 | 01/00T | 04 timeout + posture | PENDING |
| F4 | post-completion hook + prefilter, epoch replace on retry | 01/03 | 01/00T | 04 soft-decline | PENDING |
| F5 | verdict categories + policy table | 02/01 | 02/00T | 04 taxonomy | PENDING |
| F6 | actions: disclose default, one_hop reuse, surface, sanitize_retry (A1); additive event key | 02/02 | 02/00T | 04 action matrix | PENDING |
| F7 | per-employee supervisor_model precedence + doctor check | 03/01 | 03/00T | 04 per-employee case | PENDING |
| F8 | TUI + Flutter supervisor status parity | 03/02 | 03/00T | 04 surface case | PENDING |
| F9 | advisory result-check after frozen filter chain | 03/03 | 03/00T | n/a (advisory log asserted in unit) | PENDING |

Delta log: (empty — entries added at branch review).

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda. Never edit a dispatched leaf document mid-execution —
EXCEPT this master, which is amended at CONTRACT_FROZEN time to pin the
judge prompt/verdict values from the research doc (and any
confidence-threshold corrections), mirroring the voice-omni-leg
CONTRACT_FROZEN pattern.

## Open Questions

RESOLVED by owner rulings D1-D4 (2026-12-02), applied as amendment A1
to C-RS1/C-RS3 and the affected leaves — no open questions remain.

- **D1 RESOLVED (A1):** retry budget is per-agent CONFIGURABLE, default
  1. Global `refusal_supervisor.retry_budget` (default 1) + per-agent
  AGENT.md `supervisor_retry_budget` (0/absent = inherit global).
  Separate from `maxRefusalFallbackHops` (provider-signal budget stays
  untouched). 01/01 owns the fields; 01/03 owns the counter.
- **D2 RESOLVED (A1):** judge model is independently configurable via
  the models.json5 `supervisor_model` slot (beside `refusal_model`,
  config.go:603 region) + per-agent `supervisor_model` frontmatter;
  EMPTY = the classifier_model alias lane. 01/01 owns the slot; 03/01
  doctor check names `supervisor_model`.
- **D3 RESOLVED (A1):** sanitize_retry SHIPS. partial_boundary-only
  action. Dedicated `sanitize_model` (REQUIRED when sanitize configured
  — config error otherwise, never a silent default). `sanitize_target`:
  "fallback" (default — sanitized work re-dispatches to the
  refusal-fallback model chain) | "same" (retry the same serving
  model). Not-sanitizable => disclose + Warn. Consumes the D1 budget.
- **D4 RESOLVED (A1):** result-check stays ADVISORY-BESIDE the frozen
  verification chain (the recommended option). Promotion to a gating
  role requires a future amendment with judge-divergence data.

## Branch 05 — Daemon Wiring (LANDED, gh #231 CLOSED)

**Status: LANDED — wiring complete, gh #231 CLOSED (2026-12-03).**

Branches 01–04 carried COMPLETE-PENDING-WIRING: the
supervisor shipped production-inert because the daemon never wired
`cfg.RefusalSupervisor` onto the agent template + registry (mirror
`SetGlobalRefusalModel` at components.go:2832/:4408) and the
`refusalEventPublisher` is unwired from the daemon bus publisher.

- Tracking issue: gh #231 (BLOCKING). A wiring failure is a HARD FAILURE
  of this tree — flag-off byte-identical greens do not close it.
- Gate: S9 (live-daemon flag-on) must pass before Branch 05 closes;
  in-process S1-S8 do not exercise the wiring.
- The completion report's "campaign complete" claim is superseded by
  this section.

## Notes

- Source post (2026-12-02, sudoingX): a tiny local open-weight model
  continuously monitoring a frontier model's refusals, distinguishing
  boundaries from ordinary safety limitations, triggering fallback
  workflows; "your GPU becomes part of the control plane". Meept lands
  the detect/classify/fallback core; continuous per-token streaming
  supervision is explicitly OUT of scope (the hook is
  post-completion).
- The judge is a 128K-context-safe call: prompt + the flagged reply
  only, never full conversation history (privacy + token cost).
- Companion docs (findings, audits) live OUTSIDE the tree dir as
  siblings (`docs/plans/20261202-refusal-supervisor-findings.md`
  shape) — check_plan_tree.py treats every .md inside the tree as a
  leaf.
