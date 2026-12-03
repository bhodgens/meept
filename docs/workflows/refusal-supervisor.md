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
and the reply ships byte-identical. When the effective verdict is a
confirmed refusal and a retry-shaped action (`one_hop` /
`sanitize_retry`) is enabled, the stream attempt epoch is bumped so
the live preview drops the superseded attempt — branch 02's policy
engine calls `bumpSupervisorRetryEpoch` directly when it re-dispatches.

Supervisor log lines carry category/model/latency/why only — never
user prompt or reply text (branch privacy invariant).
