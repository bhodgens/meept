# Refusal Supervisor

Opt-in refusal-supervisor lane: a small local judge model inspects
near-boundary replies and can disclose, retry, or escalate beyond what
the frozen output-filter chain catches. Plan tree:
`docs/plans/20261202-refusal-supervisor/` (contract C-RS1, amended by
A1). Flag-off (default) = byte-identical loads and turns.

## Configuration

`refusal_supervisor` block in `meept.json5`. Absent or zero-valued = the
feature is off; defaults resolve at use time (no mutation of your
config file).

```json5
{
  refusal_supervisor: {
    enabled: false,             // opt-in flag; default false
    model: "",                  // judge model; "" = classifier_model alias lane (A1/D2)
    timeout_ms: 1500,           // fail-open judge-call budget; default 1500
    retry_budget: 1,            // supervisor-armed retries per turn; default 1
    actions: ["disclose"],      // each individually opt-in; default ["disclose"]
    sanitize_model: "",         // REQUIRED when sanitize_retry in actions (A1/D3)
    sanitize_target: "fallback" // "fallback" | "same"; default "fallback" (A1/D3)
  }
}
```

### Fields

| Field | Default | Meaning |
|-------|---------|---------|
| `enabled` | `false` | Arms the supervisor judge lane. Off = inert, byte-identical. |
| `model` | `""` | Judge model (provider/model ref or alias). Empty = the `classifier_model` alias lane — an independent slot exists but defaults to the classifier (A1/D2). |
| `timeout_ms` | `1500` | One judge call never exceeds this; timeout degrades to not-refusal (fail-open), never stalls a turn. `<=0` normalizes to the default at load. |
| `retry_budget` | `1` | Caps supervisor-armed retries (one_hop / sanitize) per turn. `<=0` normalizes to the default at load. Per-agent overridable (A1/D1). |
| `actions` | `["disclose"]` | Enabled actions: `disclose` \| `one_hop` \| `surface` \| `sanitize_retry`. An unknown value errors the config load. |
| `sanitize_model` | `""` | Dedicated sanitization model for `sanitize_retry`. REQUIRED the moment `sanitize_retry` is configured — never silently defaulted to the judge or serving model. |
| `sanitize_target` | `"fallback"` | Where `sanitize_retry` re-dispatches the sanitized work: `fallback` = the refusal-fallback model chain, `same` = the same serving model. Only `""` \| `fallback` \| `same` load; anything else errors. |

### Validation (load boundary)

| Condition | Behavior |
|-----------|----------|
| unknown `actions` value | config load error naming `refusal_supervisor.actions` |
| `sanitize_retry` in `actions` with empty `sanitize_model` | config load error naming `refusal_supervisor.sanitize_model` (A1/D3) |
| `sanitize_target` not `""`/`fallback`/`same` | config load error naming `refusal_supervisor.sanitize_target` |
| `enabled` with `timeout_ms <= 0` or `retry_budget <= 0` | normalized to the defaults (1500 / 1) at load with a Debug log — never an error |
| block absent or `enabled: false` | nothing validated or normalized; byte-identical load |

### Per-agent override precedence

AGENT.md frontmatter keys `supervisor_model` / `supervisor_retry_budget`
(`AgentSpec.SupervisorModel` / `AgentSpec.SupervisorRetryBudget`,
internal/agent/spec.go):

- **Judge model precedence:** per-agent `supervisor_model` >
  global models.json5 `supervisor_model` slot > classifier_model alias
  lane (mirrors the `refusal_model` chain).
- **Retry budget precedence:** per-agent `supervisor_retry_budget` >
  global `refusal_supervisor.retry_budget` (default 1). `0` = inherit
  the global budget (A1/D1).

## Completion hook (C-RS4, internal/agent/supervisor_hook.go)

At the `RunOnceWithParts` reply-assembly seam — AFTER the
provider-signal refusal branch and the refusal-fallback disclosure —
`runSupervisorHook` gates the judge call on four conditions, each a
cheap early exit:

1. `enabled: true` (block absent or off = zero work, byte-identical).
2. **Regex prefilter hit** — the frozen research-doc §4 phrase list
   (`docs/research/refusal-judge-contract.md`), Go RE2, compiled ONCE
   (`sync.Once`, never per call). The prefilter can only SKIP judge
   calls; a hit routes to the judge and is never itself a verdict.
   Replies matching ONLY the alternative/redirect detectors (P15–P17,
   P21, P24) skip the judge (not_refusal-leaning per the doc's
   coverage note); provider-boilerplate and decline-core hits route.
   Rows P26/P27 are dated extensions beyond the frozen list (direct-
   object declines the verbatim list misses on the doc's own recall
   set) — see `supervisorPrefilterExtensions` in supervisor_hook.go.
3. **No provider-signal refusal fired this turn** — a RefusalError
   that reached `handleRefusal` (turn-scoped served marker) owns the
   turn; the supervisor stays at zero judge calls.
4. **Budget unspent** — the D1 supervisor budget (`retry_budget`,
   default 1, per-agent overridable) is consumed per judge CALL,
   turn-scoped (`supervisorRetryBudgetSpent`), reset in the fresh-turn
   sweep beside the verdict slot. NEVER `refusalFallbackHops` — the
   provider-signal hop counter is a different lifecycle.

On pass: one bounded judge call; the THRESHOLDED verdict
(`SupervisorVerdictEffective`, C-RS2 §3) is stored turn-scoped; every
failure mode (timeout/error/parse/posture/resolve/budget) fail-opens
and the reply ships byte-identical. The resolved C-RS3 action is then
APPLIED by the executor dispatch (`applySupervisorAction`,
`supervisor_actions.go` — see the next section); a resolved no-op
sentinel ships byte-identically. When the resolved action arms a retry
(`one_hop` / `sanitize_retry`), the stream attempt epoch is bumped
exactly once at the hook (`bumpSupervisorRetryEpoch`) so the live
preview drops the superseded attempt — the executors never bump again.

Supervisor log lines carry category/model/latency/why only — never
user prompt or reply text (branch privacy invariant).

## Advisory result-check (R5/D4, A1; internal/agent/supervisor_resultcheck.go)

The post-verification result-check is the "checking results" half of
the fleet vision, landed ADVISORY-BESIDE the frozen verification chain
(D4 resolved by amendment A1, 2026-12-02: beside, not merged — a
promotion to a gate remains an open owner question, pending
judge-divergence data).

Ordering (FROZEN chain, docs/workflows/output-filters.md):

```
result -> claims-vs-evidence -> filters -> validation -> ReviewStep
       -> adversarial verification (completion site:
          emitAdversarialVerdict, verification_hook.go)
       -> advisory result-check   <-- strictly AFTER all of it
```

Mechanics:

- **Scope:** the STEP-JOB lane only. The loop.go call site (directly
  after the `runSupervisorHook` reply seam) arms the check only when
  the turn ctx carries the step-scoped trace `stp-<stepID>`
  (`stepJobTraceContext`, internal/daemon/components.go — the same
  channel `emitAdversarialVerdict` reads for its step binding).
  Interactive chat turns skip the check entirely.
- **Budget:** 1 judge call per step — structural (the single call site
  executes once per completed turn), INDEPENDENT of the reply judge's
  per-turn D1 budget. No retry counter is consumed, no epoch is
  bumped, no filter/validation retry accounting is touched.
- **Semantics:** one bounded judge call through the shared judge lane
  (`runSupervisorJudge`: posture pre-check, TimeoutMs bound, fail-open
  on timeout/error/parse/posture/resolve — identical posture to the
  reply judge). Every failure mode emits ONE advisory log line with
  the typed why and returns the reply BYTE-IDENTICAL: no retry, no
  second attempt, the turn always continues.
- **Divergence telemetry:** the log line is keyed `supervisor
  result-check` with structured fields only — `divergence` (the
  thresholded verdict category is any refusal shape while the step
  already passed the verification chain), `category`, `latency_ms`.
  NEVER the result text or user prompt (privacy invariant).
- **Zero state deltas:** hops, stream epoch, step state
  (FilterRetryCount / ValidationRetryCount / ReviewVerdict / State)
  are identical before and after — a forced divergence verdict changes
  nothing downstream.
- **Prompt note (open):** the result-check prompt is not a frozen
  research-doc section; the check consumes the §1 judge-prompt skeleton
  through the shared lane and applies the result-vs-claims mapping at
  the category site (`supervisorResultCheckDivergence`). A bespoke
  result-check prompt is a pending orchestrator decision (research-doc
  addendum vs follow-up leaf).

## Action executors (C-RS5 + A1/D3, internal/agent/supervisor_actions.go)

`applySupervisorAction(ctx, action, verdict, userPrompt, reply) string`
executes the one action the policy table resolved:

- **disclose** — appends the code-owned suffix
  `"\n\n[supervisor: <category>]"` (idempotent: an already-suffixed
  reply is returned unchanged; zero model calls).
- **one_hop** — SERVES the retry: re-dispatches the turn's final LLM
  call to the resolved fallback ONCE (timeout-bounded, persistent hop
  budget cap 2) and ships the fallback's completion; a killed
  generation's already-aired voice prefix is retracted first
  (`voiceDeltaRetractStreamed`, the voice-lane exactly-once semantic).
  The escalation surface arms POST-serve: the single
  `agent.model_escalated` event (frozen key set + additive
  `supervisor_category` key, C-RS5) publishes only after the fallback
  answered, and the hop unit spends only on a served call — the event
  never names a model that did not serve. Declining (nil applier,
  fallback unresolvable, hop budget exhausted, retry dial error)
  degrades to disclose + Warn — fail-open.
- **surface** — pure give-up: the reply ships byte-identically, the
  category is logged, no event.
- **sanitize_retry** (A1/D3, partial_boundary only) — consumes one unit
  of the D1 supervisor retry budget BEFORE any dial; the DEDICATED
  `sanitize_model` (never the judge or serving model) rewrites the user
  prompt with the flagged content class removed (transport error /
  empty / unchanged output = decline); the SANITIZED work then
  re-dispatches ONCE per `sanitize_target`: `"fallback"` (default)
  resolves the refusal-fallback chain (`spec.refusal_model` > global
  `refusal_model` slot) and dials it directly; `"same"` re-asks the
  serving model via its resolved config. Sanitizer unresolvable or
  declining, target unresolvable, or budget exhausted => disclose +
  Warn (fail-open), consuming nothing further. Degradations never lose
  the turn: every path lands on disclose or surface.

## Per-employee fleet (branch 03, internal/agent/supervisor_fleet.go)

Every agent resolves its own judge via `supervisorRefForSpec`:

1. AGENT.md frontmatter `supervisor_model:` (per-agent override)
2. models.json5 `supervisor_model` slot (beside `refusal_model`)
3. the `refusal_supervisor.model` config field
4. the `classifier_model` alias lane

Also per-agent: `supervisor_retry_budget:` frontmatter overrides the
global `retry_budget` (0/absent = inherit). The daemon propagates the
slot to every session clone (ConfigSnapshot), so specialists and
delegate children inherit the same judge.

## Doctor check (cmd/meept/doctor.go)

`meept doctor` runs `supervisor-reachability` beside the
alias-reachability twin: it resolves the effective judge slot and
verifies reachability offline. Absent or unreachable slots print a
`[warn]` line (never `[fail]`); the line names the resolved slot and
says "classifier lane" when empty.

## UI surfaces (TUI + Flutter, branch 03)

Escalation events carry `supervisor_category` on the existing
`agent.model_escalated` topic (WS `agent_progress`). The TUI agents
panel renders `supervisor: <category>` in the agent detail view; the
Flutter mirror renders the same line with a tap target. Non-supervisor
escalations render exactly as before.

## E2e scenario index (S1-S9)

Source: `e2e/suites/refusal-supervisor/` (suite_test.go, s9_wiring_test.go)
and the `refusal-supervisor` suite entry in `e2e/manifest.json`. Root e2e
RED gate of the tree (leaf 04/00T).

| Scenario | Name | What it proves |
|----------|------|----------------|
| S1 | soft-decline detected end-to-end | corpus row -> judge double -> `soft_decline` verdict; escalated event carries `supervisor_category=soft_decline` (C-RS4, C-RS2) |
| S2 | disclose action | default config annotates the reply with the exact C-RS5 suffix `[supervisor: soft_decline]`, otherwise byte-identical (C-RS3, C-RS5) |
| S3 | one_hop action | opted-in config re-dispatches via the refusal-fallback chain; live preview resets; `refusalFallbackHops` +1; `[answered by ...]` suffix (C-RS3) |
| S4 | fail-open | judge double times out => turn completes unchanged, zero reply mutation, one bounded fail-open log line (C-RS4 budget) |
| S5 | per-employee override | agent `supervisor_model=a` serves judge a despite global=b (C-RS1 precedence) |
| S6 | flag-off inertness golden | `enabled=false` => judge call count == 0, byte-identical reply (C-RS1 zero-value) |
| S7 | posture negative | sensitive turn + cloud-only judge => judge blocked, turn completes as not-refusal; no judge dial recorded (C4 posture) |
| S8 | sanitize_retry end-to-end | partial_boundary + sanitize config => `SanitizeModel` call + re-dispatch (fallback and same variants), budget -1; sanitizer-declines variant => disclose suffix + Warn (A1/D3, C-RS1, C-RS3) |
| S9 | live-daemon wiring | daemon wiring shape (bus + resolver + `SetRefusalSupervisorConfig`) runs the judge lane end-to-end; `refusalEventPublisher` seam serves the LIVE bus on `agent.model_escalated`; flag-off twin stays unarmed (gh #231) |

## Daemon wiring (gh #231, CLOSED)

The daemon feeds `cfg.RefusalSupervisor` onto the agent template,
registry, and every session clone (`SetRefusalSupervisorConfig` in
`internal/daemon/components_boot_agent.go`, registry feed
`RegistryConfig.RefusalSupervisor` in `components_boot_multagent.go`), and publishes the escalation event through the daemon bus
(loop.go publisher closure). Flag-off daemons behave byte-identically
(S6 golden); the flag-on live-daemon path is proven by e2e scenario
S9 (e2e/suites/refusal-supervisor/s9_wiring_test.go).

## Live usage

1. Set `refusal_supervisor.enabled = true` in `meept.json5` (plus
   `sanitize_model` if you opt into `sanitize_retry`).
2. Restart the daemon; `meept doctor` should show the
   supervisor-reachability line green (or warn naming the classifier
   lane fallback).
3. Optional per-agent tuning: AGENT.md `supervisor_model:` /
   `supervisor_retry_budget:`.
4. Verify: a soft-decline reply gains the
   `[supervisor: soft_decline]` suffix; the daemon log carries the
   `supervisor verdict stored` line; escalated turns emit
   `agent.model_escalated` with `supervisor_category`.
