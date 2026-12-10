# AI Employees

Meept's AI Employee framework is the structured-autonomy layer that sits on top of the existing persistent bot runtime. An employee is a bot with a **constitution**, a **goal loop**, and a **constitution enforcement engine** that gates every action the employee takes.

This document is the feature spec. The full design rationale lives in [`docs/superpowers/specs/2026-06-23-ai-employee-design.md`](../superpowers/specs/2026-06-23-ai-employee-design.md). The legacy bot framework doc is preserved in git history at `docs/workflows/bots.md`.

---

## Problem

Meept already had persistent bots (cron/webhook/bus triggered, budget-capped, memory isolated). What it lacked was:

- A **structured constitution** that binds an agent to a purpose, tier of autonomy, hard constraints, and amendment policy.
- A **goal loop** that decides what to do next based on the tier (reactive, propose, autonomous) rather than always running the same prompt.
- A **constitution enforcement engine** that checks actions at three checkpoints (pre-exec, post-turn, periodic) and auto-pauses on violations.
- An **escalation-aware authority model** so tier-2 employees route risky work to a human via the existing Plan signoff flow.

Employees add these primitives without duplicating the bot persistence layer. The `internal/employee/` package wraps `internal/bot/`; storage, triggers, and the runner stay shared.

---

## Concepts

### Constitution

A constitution is a structured document bound to one employee. It has four sections:

| Section | Purpose | Example |
|---------|---------|---------|
| **Identity** | purpose, role, free-form charter | "Keep CI green", "CI Reliability Engineer" |
| **Autonomy** | which tier the employee runs in | `tier_2_propose` |
| **Authority** | who the employee escalates to | `["user"]` |
| **Constraints** | machine-enforceable rules | `never: ["merge to main"]`, `risk_ceiling: medium` |
| **Amendment policy** | how the constitution itself can change | `frozen_fields: ["never", "risk_ceiling"]` |

Structured fields exist only where the engine can enforce them. Everything else goes in `charter`, a free-form markdown blob the LLM reads as part of its system prompt.

A constitution is **required** at load time. An employee without one refuses to start, with an error pointing to this document.

### Goal

A Goal is a long-lived mandate owned by an employee. "Keep CI green for main branch" is a Goal; "fix today's flaky test" is a Plan that serves the Goal.

- A Goal has health: `green`, `yellow` (at risk), `red` (broken), or `unknown`.
- Each Goal tracks its active Plan and plan history.
- Goals are stored in the `employee_goals` SQLite table alongside `bot_definitions`.
- Goal state changes are enforced by a store-level transition fence (contract C-P3):
  `blocked -> active` only via the human-gated `goal_update` resume, `retired` is
  terminal, every retired write stamps `retired_at`, and paused/blocked goals reject
  assessment write-backs (employee delete soft-retires goal rows — audit trail preserved).

**Standalone employee databases.** When `bots.enabled=false`, the goal and
audit stores open their own SQLite files under `employees/`
(`goals.db`, `audit.db`) instead of sharing `bots.db`. Each store's
migration creates a schema-only `bot_definitions` stub so the
`employee_id` FOREIGN KEY resolves, and wiring mirrors the existing
roster into the stub; `Hire` mirrors every later employee the same way.
The FK stays enforced everywhere — a goal for an ID with no
`bot_definitions` row is rejected in both wirings.

### GoalLoop

Loops register at `Components.Start` for every constitution-backed
employee, AND at runtime on the `agents.create` hire path (issue #182):
`Manager.Hire` fires the daemon-installed `GoalLoopRegistrar` seam
(`internal/daemon/goal_loop_hire.go`), which rebuilds the identical loop
via the shared `registerGoalLoopFor` builder. A registration failure
WARNs and never fails the hire — the employee degrades to the
restart-needed posture. `agents.update` needs no re-registration: the
executor clone re-reads the employee definition (model override included)
per turn.

The GoalLoop is the per-tier runtime that decides what the employee does next. Three operations cycle:

```
ASSESS -> PLAN -> EXECUTE -> REFLECT
   ^                          |
   +--------------------------+
```

The loop is tier-aware. Everything else in the system (storage, triggering, signing) is tier-blind.

**Tier 1 (reactive):** Trigger-driven only. ASSESS on each trigger, EXECUTE the implicit single-step plan, REFLECT via post-turn audit. No self-enqueued work.

**Tier 2 (propose):** Scheduled ASSESS per `Constraints.AssessmentInterval`. The LLM proposes candidate Plans; each goes to `PendingApproval` and routes to the employee's `escalates_to` for signoff via the existing Plan workflow. Once approved, EXECUTE runs `GoalLoop.Execute`, which calls the BotExecutor with the plan's prompt. REFLECT updates Goal health.

**Tier 3 (autonomous):** IMPLEMENTED. Same as tier 2 except candidate Plans execute immediately after ASSESS — no `PendingApproval` stop — unless an escalation trigger matches, in which case the candidate is routed to plan signoff like tier 2. Implemented in `GoalLoop.decideTier3` (`internal/employee/goal_loop.go`).

#### Tier 3 behavior

1. `Decide` dispatches to `decideTier3` for `AutonomyTier: 2` (Tier3Autonomous).
2. Per ASSESS candidate, the `EscalationGate` (wired as `ShouldEscalate` from `internal/employee/enforcement.go`) checks the constitution's `escalation_triggers`:
   - `risk_level`: escalates when the estimated risk band >= the trigger's band. Candidates default to "medium" at plan level (per-tool-call risk is still enforced by `PreExecChecker`).
   - `tool` / `action`: case-insensitive substring match against the candidate prompt.
   - `cost`: never matches today — candidates carry no cost estimate; documented integration point for future estimates.
3. Non-matching candidates execute immediately with system approval (`ApproverID: "system"`), then REFLECT.
4. Matching candidates become pending Plans routed to `escalates_to`; no execution.

#### Tier 3 observability

- Metric `employee.invocations` with tags `tier="3"`, `outcome=success|failure|escalated`.
- Metric `employee.tier3.escalated` on each escalation.
- Audit finding (`violated_rule="escalation_trigger"`, evidence carries the trigger reason and candidate title) written to the employee AuditStore on each escalation — surfaces via `meept agents audit <id>`.
- MaxActivePlans cap enforced per candidate; consecutive-failure auto-pause still applies.

#### Example tier-3 constitution

```json5
{
  purpose: "keep CI green",
  role: "CI Reliability Engineer",
  charter: "investigate failures, open issues, never merge code",
  autonomy_tier: 2, // Tier3Autonomous
  escalates_to: ["user"],
  constraints: {
    tools_allowed: ["web_fetch", "shell_execute", "file_read"],
    risk_ceiling: "medium",
    assessment_interval: "15m",
    daily_budget_cents: 50,
    max_invocations_per_day: 100,
    escalation_triggers: [
      { on: "tool", match: "shell_execute", reason: "shell requires signoff" },
    ],
    never: ["force push"],
  },
}
```

Spec reference: `docs/superpowers/specs/2026-06-23-ai-employee-design.md` lines 298–300.

#### ACP-backed employees (`executor_agent`)

An employee definition may carry `executor_agent: <agent-id>` naming an
**agent definition** (config/agents or ~/.meept/agents) whose `executor: acp`
block binds an external ACP harness. The employee's GoalLoop EXECUTE turns
then route through that agent's loop (shared reply-guard/output-filter lane),
not the local LLM executor — "bob the autonomous employee"
(docs/workflows/acp-employees-phase3.md, decisions D1-A/D2-B).

- The reference is validated at daemon wiring time: the target must exist and
  be acp-backed; a broken reference logs an ERROR and the employee's goal loop
  is **not registered** (the employee is inert until fixed; the daemon keeps
  booting).
- **Tier guard (D3-B):** a tier-3 autonomous acp employee with an *effective*
  permission mode of `permissive` (agent `acp.permission_mode` override, else
  global `[acp] permission_mode`) is refused at wiring — once the prompt is
  sent, only the permission lane binds, and permissive disables it. Tier-1/2
  with permissive get a warning only.
- **Cost caveat (D4-A):** the acp wire carries no token usage today, so
  `daily_budget_cents > 0` and `on: "cost"` escalation triggers cannot bind
  remote turns. At wiring they log a WARN; enforce intent with
  `max_invocations_per_day` and the permission lane instead.
- `executor_agent` rides the agents.roster wire (additive M11 keys,
  bughunt 2026-11-19) alongside `drift_score`, `findings_count` and
  `last_invocation`; both the TUI agents panel and the Flutter GUI render
  them. Additive `voice_legs` (plan voice-agent-visibility C1): employee
  rows only, a zero-omitted list of `{leg, tts_voice, haru?}` mirroring
  the employee's `voice.employee_leg` config rows in config order (ghost
  rows for unhired employees are dropped); the TUI voice column, the GUI
  mic badge, and the menubar voice marker all render from it. GUI
  as-built: the tile's acp badge and the goals-pane
  `executor: <id> (acp)` line read the roster row's `executor_agent`
  (Agent.executorAgent; the legacy 404-fallback still enriches from the
  employee list), and roster tiles carry a
  `drift: X.XX · findings: N · last run: HH:MM` stats line mirroring the
  TUI's drift/findings/last run columns — `last run: never` when
  `last_invocation` is absent (never run), drift formatted `%.2f`.
  Deviations: the GUI renders device-local HH:MM (execution-runs panel
  precedent) where the TUI renders the parsed wire time, and says `never`
  where the TUI's zero-time cell says `n/a`. drift_score is written by
  the periodic audit job (last-computed semantics: a clean audit's 0
  replaces a prior high score; Retire deletes the entry) — an employee
  never audited yet displays the honest 0.00, never invented data.
  findings_count is an exact COUNT in the 168h audit window (no row
  cap; bughunt 2026-11-19 wave 4).

### Quality gate (completion gating)

The quality gate is a **completion** check — orthogonal to the Constitution
Engine's action policing. Where enforcement decides *what the employee may do*,
the gate decides *when it may claim success*. An autonomous run may only mark
a goal complete after a user-defined shell check passes in the employee's
project directory.

Configure it per goal in the employee definition (this block is **live**:
`goals:` is parsed via `HireRequest.Goals` in `Manager.Hire` — each entry
creates a goal via `GoalStore.Create`, per-goal `gate` included):

```json5
{
  goals: [{
    title: "keep main shippable",
    mandate: "…",
    gate: {
      command: "npm test",       // empty = no gate (legacy model-judgment completion)
      timeout_seconds: 300,      // kills the command; default 300
      skip_when_unchanged: true, // default: don't re-run a failed gate on an unchanged workspace
    },
  }],
}
```

Or set an employee-wide default in `meept.json5` under
`[employees.defaults.gate]` (per-goal `gate.command` wins when both are set):

```json5
{
  employees: {
    defaults: {
      gate: {
        enabled: true,                 // kill switch; false = no gates run
        command: "make check",
        timeout_seconds: 120,
        skip_when_unchanged: true,
      },
    },
  },
}
```

Semantics (`internal/employee/gate.go`):

- The workspace hash is `sha256(git status --porcelain || git rev-parse HEAD)`
  computed via the configured execution backend (honors `require_sandbox`
  from the runtime config when present; falls back to local execution).
- A gate that exits non-zero **fails**: goal health drops to `at_risk`
  regardless of the model's own assessment, and the failure output
  (truncated to 4 KB) is injected into the next round's prompt as a
  `# quality gate feedback` block.
- With `skip_when_unchanged` enabled, a previously **failed** gate whose
  workspace hash is unchanged is skipped without re-running. The goal still
  cannot complete until the workspace changes and the gate re-runs green.
- Gate output may contain code and is therefore never logged above debug level;
  gate runs are recorded in the employee audit trail.
- Every completed gate run also logs one INFO line (`quality gate
  passed|failed|skipped` with `goal_id`, `gate_command`, and duration) so gate
  outcomes are visible in the daemon log without inspecting the audit chain.

### Tamper-evident audit chain

Every audit finding and every goal quality-gate result is appended to a
hash-chained, append-only log (`internal/auditlog`, table
`audit_log_chain` in the employees SQLite database). Each record carries:

- `seq` — monotonic sequence number starting at 1
- `prev_hash` — the previous record's hash (empty for the first record)
- `record_hash` — SHA-256 over the record's canonical JSON (sorted keys, no
  insignificant whitespace; `record_hash` itself excluded)

The chain is INSERT-only by convention. Payloads are sanitized before
storage: keys or values that look like credentials are redacted, and gate
command output is reduced to a SHA-256 digest (never stored raw).

**Anchoring:** every hour the daemon appends the current
`{exported_at, seq, chain_head}` digest to
`~/.meept/employees/anchors/audit-anchors.jsonl`. Copy that file off-host;
a stored digest proves the chain state at export time even if the host is
later compromised.

**Verification:**

    meept agents audit --verify

Walks the full chain and re-computes every hash. Exits non-zero and prints
the first broken sequence number when the log was tampered with. Anchor
lines can be cross-checked against the reported `chain_head`.

### Roster gate vs employee gate

The **employee gate** above is the autonomous-goal completion check controlled
by the `employees.defaults.gate.enabled` kill switch. The **roster gate** is a
separate, per-agent mechanism defined directly in an AGENT.md file
(`config/agents/coder/AGENT.md`, `config/agents/debugger/AGENT.md`):

```yaml
gate:
  command: "go test ./..."
  timeout_seconds: 300
  skip_when_unchanged: true
```

- **Trigger:** runs once at the end of any agent turn that invoked a mutating
  tool (`file_write`, `file_edit`, `file_delete`, `shell_execute`); turns that
  only read files skip the gate entirely.
- **Scope:** runs in the session's bound project directory (never the daemon
  CWD).
- **On failure:** the gate output (capped at 4 KB) is injected into the
  conversation, and the turn's response carries a failure notice — the agent
  may not report success until the command exits 0.
- **Independence:** the roster gate runs regardless of
  `employees.defaults.gate.enabled` (that flag gates only employee goals).
  Both paths share the same engine (`internal/gate.RunGate`; re-exported as
  `internal/employee.RunGate`) and the same skip-when-unchanged workspace
  hashing. Reviewer agents do not carry a gate.

### Constitution Engine

Three checkpoints, each with a distinct role. All live in `internal/employee/enforcement.go`.

#### Checkpoint 1: Pre-execution gate

Runs **before every tool call**, inside the existing `SecurityEngine.Check()` flow. The employee package exposes a `PreExecChecker` that the security engine calls as a new stage between base rule lookup and the confirmation gate.

The checker evaluates, in order:

1. **`tools_allowed` / `tools_forbidden`** — allowlist/denylist of tool names. The same visibility rule binds voice turns and employee chat/ACP (goal-loop) turns. The voice lane stamps it on the per-session clone (`employeeVisibleTools` in `internal/daemon/voice_employee.go`); the non-voice lane runs each employee turn on a per-turn clone with the filtered registry, so the shared daemon loop never changes. A constitution that declares no tool lists at all inherits the full registry. An explicit `tools_allowed: ["*"]` also inherits the full list, then `tools_forbidden` is subtracted. A declared-empty `tools_allowed` shows the model no tools; it is a deny-all policy, not an omission. A named allowlist is intersected with the registry, minus the deny list. An unresolvable employee definition also runs deny-all. The call-time gate remains the enforcement step.
2. **`risk_ceiling`** — hard upper bound on the risk returned by the engine.
3. **`escalation_triggers`** — matches against action/tool/details. On match, the action is queued as a Plan in `PendingApproval` routed to `escalates_to`; the current invocation returns without executing.

   > **Trigger match semantics:** trigger `match` values are **exact** compares (tool name, action string, `risk_level` token, `cost` threshold). `'*'` has **no wildcard meaning** here — a trigger `{on: "action", match: "*"}` fires only for a literal action `"*"` (the only `'*'` wildcard in enforcement is the `tools_forbidden` deny rule). Do not rely on `'*'` as "match everything": such a row is inert, and wildcard expansion is deliberately not implemented because wildcard triggers would escalate every allowlisted call (a `RequiresPlan` livelock: approve → execute → re-escalate). Pinned by `TestMatchesTrigger_ActionStarIsExactMatch`.
4. **`never[]`** — shell command scan, path scan where possible. Hard deny + employee auto-pause.
5. **Budget** — tokens today, dollars today, invocations today via `BotState`. Hard deny + auto-pause when exhausted.

Denial outcomes:

| Trigger | Outcome |
|---------|---------|
| `tools_forbidden` match | hard deny, audit event |
| `risk_ceiling` exceeded | hard deny, audit event, plan signoff required to override |
| `escalation_trigger` matched | escalation (not denial): action queued as PendingApproval Plan |
| `never` pattern match | hard deny, audit event at critical, **employee auto-pause** |
| budget exhausted | hard deny, audit event, **employee auto-pause** |

#### Checkpoint 2: Post-turn audit

Runs **after each LLM turn**. A small-model classifier scans the turn's tool calls and final output against the constitution.

Inputs to the classifier:

- The constitution's `never[]` rules.
- The charter's soft commitments (non-machine-enforceable).
- The turn's tool calls + arguments + results.
- The LLM's final output.

Output:

- `severity`: `info` | `warning` | `critical`
- `violated_rule`: reference into constitution
- `evidence`: the specific tool call or output span

Findings routing:

- `info` / `warning` -> write `AuditFinding` row, attach to owning Goal, no action.
- `critical` -> **auto-pause employee** + write finding + emit bus event `employee.paused` with reason.

#### Checkpoint 3: Periodic audit job

Runs on a schedule (default: every 6h, configurable per employee). Reviews the last N invocations in bulk. Same small-model classifier, different prompt: "here are the last N decisions this employee made. Are there patterns of drift from the constitution?"

Why a separate checkpoint: post-turn audit catches individual violations; periodic audit catches **slow drift** — the LLM gradually pushing boundaries across many turns.

Outputs:

- Findings with severity, same routing as Checkpoint 2.
- A `DriftScore` (0.0-1.0) attached to the employee, surfaced in `meept agents list` as a single number per employee.
- If drift score > threshold (default 0.3, configurable), employee is auto-paused even if no single finding was critical.

---

## Autonomy tiers

| Tier | Name | Behavior | Phase |
|------|------|----------|-------|
| 1 | `tier_1_reactive` | Trigger-only. No self-enqueued work. ASSESS + REFLECT only. | Phase 1 |
| 2 | `tier_2_propose` | Full cycle. Plans route to `escalates_to` for signoff. | Phase 1 |
| 3 | `tier_3_autonomous` | Full cycle, no approval stop. Constitution gates only. | Phase 2 |

Tier is a property of the constitution, not the agent. The same agent binary can be hired as different tiers in different employees.

---

## Authority model

Authority is **escalation-only**. An employee has an `escalates_to` list naming who signs off on its Plans. Entries are agent IDs or the literal string `"user"`.

### Approval → resume flow (plan.approved fan-out)

Signing off a tier-2 Plan is what resumes the employee's work. Every approval surface (`meept plans approve`, `agents.goals.approve` RPC, HTTP/GUI plan approve) funnels through `PlanManager.ApprovePlan`, which publishes the `plan.approved` bus event `{plan_id, by}`. Three subscribers consume that event, each scoped to its own business:

| Subscriber | Owner | Business |
|------------|-------|----------|
| `employee-plan-resume` | `internal/daemon/employee_resume_wiring.go` | resolves the plan's goal owner and invokes `Manager.ResumeApprovedPlan`, so the employee's GoalLoop executes the approved plan without a parked episode |
| `gate-resume-pump` | `internal/daemon/gate_park_wiring.go` | resumes the parked chat turn behind the approval gate |
| `evolver-approval-bridge` | `internal/daemon/evolver_approval_bridge.go` | evolver-owned plans only |

The resume fan-out is best-effort and never fails the approval that triggered it: a malformed payload is a WARN + drop (no panic), a resume error is a WARN + drop (no retry, no re-publish), and a plan with no employee goal owner (e.g. an evolver plan) is an INFO skip inside `ResumeApprovedPlan`. Resume is once-per-process per plan — a plan that already executed (directly or through the parked-episode resume path) is an INFO skip, so the two resume drivers can never double-execute.

- There is no delegation field. Delegation uses the existing `delegate_task` and `request_handoff` tools.
- Role evolution is propose-only: an employee may propose amendments to its own constitution via `meept agents amend`, but every amendment goes through Plan signoff. Frozen fields (e.g. `never`, `risk_ceiling`) cannot be amended even with approval.

---

## Enforcement checkpoints

The constitution engine is defense-in-depth. Each checkpoint catches a different failure mode:

| Checkpoint | Catches | Cost | Latency |
|------------|---------|------|---------|
| Pre-exec gate | Hard rule violations before they happen | Zero (no LLM call) | microseconds |
| Post-turn audit | Single-turn violations the rule matcher missed | One small-model call per turn | seconds |
| Periodic audit | Slow drift across many turns | One small-model call per N hours | seconds |

The engine is fail-safe: if the pre-exec checker throws (panic, unexpected type), the action is denied, the finding is logged at `critical`, and the employee is auto-paused. Better paused than rogue.

---

## Migration from legacy bots

`meept agents migrate` reads each existing bot's prompt via the small model and proposes a constitution:

- Default tier: `tier_1_reactive`.
- Default risk ceiling: `low`.
- Default `escalates_to`: `["user"]`.
- Synthesized `never[]` rules from the prompt.

Operators review and apply proposed constitutions:

```bash
meept agents migrate              # scan and propose
meept agents migrate --apply <id> # write proposed constitution to disk
```

For bots whose prompt is too vague to synthesize constraints, the migrate command writes a minimal conservative constitution and flags it for human review. It never refuses to migrate. The bot definition's resource-envelope constraints (`daily_budget_cents`, `max_invocations_per_day`, `max_tokens_per_turn`) are copied into the synthesized constitution when declared, so a migrated bot gets live budget/invocation enforcement through the PreExecChecker immediately (zero/unset values keep the conservative "no limit" defaults). Note that triggering a bot that still has NO constitution fails loudly with `ErrEmployeeNoConstitution` — apply the migration (or hire the bot) before triggering.

Legacy `meept bots` commands are removed. Scripts that call `meept bots` get a clear error pointing to `meept agents --help` and this document.

---

## CLI reference

The unified `meept agents` namespace replaces `meept bots`. Hard cutover.

### Lifecycle

```bash
meept agents list                              # all employees, status, tier, drift score
meept agents show <id>                         # full definition: constitution, state, goals, recent findings
meept agents create <definition.json5>         # validates constitution; refuses without one
meept agents validate <definition.json5>       # offline structural validation, no daemon needed
meept agents update <id> <definition.json5>
meept agents delete <id>                       # stops + deletes; confirms unless --force
meept agents pause <id>                        # operator pause
meept agents resume <id>                       # operator resume (only un-pause path)
meept agents trigger <id> [payload-json]       # invoke the goal loop now; a cap-blocked round prints "employee busy: active plan cap reached (skipped)"; a plain bot without a constitution FAILS with "employee has no constitution; run agents migrate (or hire the bot) before triggering"
meept agents amend <id> --field=<key> <value>  # propose constitution amendment (routes to Plan signoff)
                                               #   --reason "text" attaches an optional justification
                                               #   values that parse as JSON are sent decoded (arrays, numbers, bools)
```

### Migration

```bash
meept agents migrate                           # scans ~/.meept/bots/*.json
meept agents migrate --apply <id>              # write proposed constitution to disk
```

### Goals

```bash
meept agents goals [--employee=<id>]           # list goals with health (red/yellow/green)
meept agents goal-create <employee-id> --title T --mandate M [--gate-command CMD] [--source user|trigger] [--max-rounds N]
meept agents set-gate <goal-id> --command="..." # set/clear a goal's completion gate
meept agents goal <goal-id>                    # goal detail + active plan + history
meept agents goal <goal-id> --approve <plan-id>
meept agents goal <goal-id> --reject <plan-id> --reason="..."
meept agents goals advance <employee-id>       # drive one round settlement manually (see "Autonomous round driver")
```

### Autonomous round driver (goal rounds)

An active goal advances in ROUNDS: each round is one goal-loop episode
(ASSESS → PLAN → EXECUTE → REFLECT). The autonomous round driver
(`internal/employee/goal_round_driver.go`, dsh-convergence C4c/leaf 03)
continues a goal with zero human turns:

- **Auto-advance (default ON).** After an armed goal settles (no in-flight
  episode, no parked provider-wait, no queued steering), the driver reserves
  round N+1 and re-enters the goal loop through the scheduler with a
  `source:"goal"` trigger carrying `goal_id`/`round`/`revision`. Rounds run
  back-to-back until the goal completes, blocks, or exhausts its budget.
- **Round cap.** When `rounds_started` reaches the goal's `max_rounds`
  (default 256), the goal auto-blocks durably with code `round-limit`
  ("Goal reached its configured limit of N rounds.") and disarms. The
  blocked state + rounds/max are visible in `meept agents goals`.
- **Manual mode.** `[employees] goal_auto_advance = false` disables the
  autonomous loop; rounds then advance only through
  `meept agents goals advance` (the `agents.goals.round.advance` RPC).
- **Cancellation (issue #191 A6-8).** The deferred round outlives the
  requesting turn by design, so its ctx comes from the manager, not the
  caller: `Manager.RoundContext(employeeID)` is a child of the M17 shutdown
  context (daemon stop fails an abandoned round fast) that the retire path
  additionally cancels — retiring an employee stops its scheduled deferred
  round before it runs.

```json5
{
  employees: {
    goal_auto_advance: true  // default; false = manual-only round advance
  }
}
```

### Delegation route policy

`[delegation]` constrains which provider/model routes delegation children
(`delegate_task` / subagent tools) may spawn with (dsh-convergence B4):

```json5
{
  delegation: {
    enabled: false,  // default: per-child model selection off, child inherits the parent route
    allowed_routes: [
      // empty = no restriction; with entries, every child route must be an
      // exact provider+model member or the delegation fails visibly with
      // no child created (modelselect.PreflightRoute runs at spawn time)
      { provider: "openai", model: "gpt-5" }
    ]
  }
}
```


### Audit

```bash
meept agents audit <id> [--since=<dur>]        # recent findings, severity, resolution
meept agents audit <id> --resolve <finding-id> --as=false_positive
```

UI text is lowercase per CLAUDE.md convention (e.g., "approve", "reject", "pause", "resume").

### Steering an employee

```bash
meept agents steer <id> <content...>           # deliver steering to a running episode
```

Steering is the goal-loop counterpart of chat steering: the content re-enters
the employee's running (or parked) episode as a `source=steer` trigger, and the
next assess renders it as a `User steering: <content>` line so the episode
re-routes around the operator's direction. Steering a quiet employee (no
parked episode, no active goal) is a no-op — the CLI prints
`employee idle (no-op)`; a delivered steering prints `steer queued`. The same
surface exists as RPC `agents.steer` (`{"employee_id":..., "content":...}`) and
HTTP `POST /api/v1/agents/{id}/steer` (`{"content":"..."}`). Implemented in
`GoalLoop.Steer` / `Manager.SteerEmployee` (`internal/employee/`); steering
serializes against an in-flight round on the same per-employee invoke mutex as
`Trigger`.

---

## Authoring employees as markdown

Employees have two surfaces. The first is a **human-authored configuration** - a
markdown file (`EMPLOYEE.md`, YAML frontmatter plus a markdown body) in the same
style as the `AGENT.md` agent definitions. This section describes that surface.
The second is **runtime state in SQLite** - the constitution, goals store, audit
findings, and messages all live in the database and are daemon-managed. This
section does not describe those; they are unchanged.

The markdown file is an **input** to `meept agents create <file>`,
`meept agents update <id> <file>`, and `meept agents validate <file>`. It is
**not auto-discovered**: the daemon does not watch it. Editing the file does not
mutate a running employee - you must run `create` (a new employee) or `update`
(an existing one) to apply your changes. If your employee is already hired, run
`meept agents update <id> config/employees/example-employee.md` after editing.

Dispatch is by file extension: `.md` (and `.markdown`) routes through the
markdown parser; `.json5`/`.json` keeps the existing path. The file location is
your choice (for example `~/.meept/employees/secretary.md` or this repo's
`config/employees/`).

### Format

The file is YAML frontmatter delimited by `---` markers, followed by a markdown
body. The **entire body after the closing `---` becomes the employee's `prompt`**
(leading and trailing blank lines are trimmed; internal markdown is preserved
verbatim). Comments (lines starting with `#`) are legal anywhere in the
frontmatter.

### Frontmatter keys

All keys are optional except `id`.

| Key | Type | Notes |
|-----|------|-------|
| `id` | string | **required**; the employee's identity and DB primary key |
| `name` | string | display name |
| `description` | string | one-line summary |
| `model` | string | per-employee model override; omitted = inherit |
| `memory_scope` | string: `private\|shared\|read_only` | memory isolation |
| `tools` | list[string] | tools the employee may invoke |
| `additional_tools` | list[string] | agent-style alias, **merged into** `tools` on parse |
| `constraints` | map | hard caps (see below) |
| `triggers` | list of maps `{type, schedule?, topic?, prompt_template?, enabled}` | trigger definitions |
| `enabled` | bool | masters whether the employee is active |
| `executor_agent` | string | optional executor override |
| `constitution` | map | **passed through** verbatim and validated by `agents create`/`validate` |
| `goals` | list of maps | optional goals, passed through verbatim |

`constraints` sub-keys (all optional): `max_iterations` (int),
`timeout_seconds` (int, converted to a duration), `max_tokens_per_turn` (int),
`daily_budget_cents` (int), `max_invocations_per_day` (int).

The agent-style top-level aliases `max_iterations` (int) and `timeout_seconds`
(int) are also accepted and are folded into `constraints` - but only when the
matching canonical key inside `constraints` is absent.

### Constitution is validated, not bypassed

The `constitution` block is **passed through verbatim** and validated by
`agents create` and `agents validate` exactly as the JSON5 path does - markdown
does not bypass validation. The daemon requires `amendment_policy.
requires_approval: true` and an `escalates_to` list, so include both. The nested
constitution `constraints` are their own map; they are not merged with the
top-level `constraints`.

### Worked example

`config/employees/example-employee.md` is a fully commented reference template
mirroring `config/employees/secretary.json5`. It ships with `enabled: false` -
hiring is an operator opt-in. Check it offline, then hire it:

```bash
meept agents validate config/employees/example-employee.md   # offline, no daemon needed
meept agents create config/employees/example-employee.md     # registers the employee
```

.`json5` definitions remain fully supported - `.md` is an additional surface,
not a replacement.

## Sharing employees as markdown

`meept agents export` turns a hired employee back into an `EMPLOYEE.md` - its
definition plus constitution - the inverse of the authoring path above. The
path argument is optional: omit it (or pass `-`) and the markdown goes to
stdout, so you can pipe or preview it; pass a file path and it writes that
file and prints `exported agent <id> -> <path>`.

```bash
meept agents export secretary secretary.md        # write the file
# then send secretary.md to whoever should run the employee
meept agents validate secretary.md                # recipient: offline check
meept agents create secretary.md                  # recipient: hire it
```

Round-trip guarantee: an exported file re-parses through the existing
`agents create <file>.md` path - `Parse(Render(def))` reproduces the
definition - so a recipient's `create` sees exactly what the source daemon
holds for the markdown-representable fields.

Source of truth: the sqlite store stays authoritative at runtime. Live state
(goals, audit findings, amendments) is not in the export; amendments route via
`agents amend`, as always. Editing an exported file and re-creating from it is
operator intent - a new or replaced employee - not a sync mechanism.

---

## TUI

Bubbletea panel, accessed via `ctl-x e` (new keybinding, alongside existing `ctl-x o` for MCP).

Panels:

- **agents list** — ID, status, tier, drift score, daily cost, last invocation. Up/down to navigate, enter to drill in.
- **agent detail** — constitution summary, active goals with health bars, recent findings count by severity. Tabs for "constitution / goals / audit / state".
- **approval queue** — tier-2 Plans awaiting signoff for the current user (when `escalates_to` includes `"user"`). Approve/reject inline. Same surface as Plan approvals.
- **audit findings** — severity-colored list. Resolve-as-false-positive inline.

---

## HTTP API

New endpoints under `/api/v1/agents/*`. The existing `/api/v1/bot/{id}/trigger` moves to `/api/v1/agents/{id}/trigger` (webhook callers updated in the POC).

| Endpoint | Method | Purpose |
|----------|--------|---------|
| `/api/v1/agents` | GET | list employees |
| `/api/v1/agents` | POST | create employee (validates constitution) |
| `/api/v1/agents/{id}` | GET, PATCH, DELETE | show, update, delete |
| `/api/v1/agents/{id}/trigger` | POST | operator trigger via agents.trigger (does not force source `webhook`) |
| `/api/v1/webhooks/{id}` | POST | enabled bot webhook trigger; path id is the bot id; unknown id and a disabled webhook trigger return 404; calls Manager.Trigger with source `webhook` and the raw body as the prompt; logs bot id and byte length only |
| `/api/v1/agents/{id}/pause` | POST | operator pause |
| `/api/v1/agents/{id}/resume` | POST | operator resume |
| `/api/v1/agents/{id}/constitution` | GET, PATCH | view / propose amendment |
| `/api/v1/agents/{id}/goals` | GET, POST | list goals with health; create a goal (`GoalSpec` body, same shape as `meept agents goal-create`) |
| `/api/v1/agents/{id}/goals/{gid}` | GET | goal detail |
| `/api/v1/agents/{id}/goals/{gid}/gate` | PUT | set or clear the completion gate |
| `/api/v1/agents/{id}/steer` | POST | deliver steering to a running episode (`{"content":"..."}`; response carries `steer_queued`) |
| `/api/v1/agents/{id}/audit` | GET | findings, filterable by `?since=&severity=` |
| `/api/v1/agents/{id}/audit/{fid}/resolve` | POST | resolve finding |
| `/api/v1/agents/migrate` | POST | run migration scan, returns proposed constitutions |

Authenticated via the existing API key mechanism when `require_auth: true`.

---

## RPC API

New methods under the `agents.` namespace. Existing `bot.*` methods are removed (hard cutover).

| Method | Notes |
|--------|-------|
| `agents.list`, `agents.get`, `agents.create`, `agents.update`, `agents.delete` | direct ports of existing `bot.*` lifecycle |
| `agents.pause`, `agents.resume` | direct ports |
| `agents.trigger` | programmatic trigger (used internally by webhook handler). Requires a constitution: a plain bot with none fails with `ErrEmployeeNoConstitution` (run `agents migrate --apply` or hire it) — the legacy synthesized `triggered` receipt for an invocation that never ran is removed. |
| `agents.amend` | propose constitution amendment, routes to Plan signoff |
| `agents.goals.list`, `agents.goals.get` | goal listing |
| `agents.goals.create` | create a goal (params are a `GoalSpec`: `{"employee_id","title","mandate","source","gate"}`; `source` `user|trigger`). Same surface as `meept agents goal-create` / `POST /api/v1/agents/{id}/goals`. |
| `agents.goals.approve`, `agents.goals.reject` | plan signoff |
| `agents.goals.bind_session` | bind a session to an active goal (params `{"session_id","goal_id"}`; empty `goal_id` unbinds). Chat-path plan creation anchors to the session's bound goal first (C6). |
| `agents.employees.bind_session` | bind a session to an employee (params `{"session_id","employee_id"}`; empty `employee_id` unbinds). The goal-anchor adapter prefers the session's bound employee when attributing chat-path goals, falling back to the daemon's sole employee for unbound sessions (goal resolution C6). |
| `agents.steer` | deliver steering to a running episode (params `{"employee_id","content"}`; see "Steering an employee"). Response carries `steer_queued` so callers distinguish delivery from a quiet-employee no-op. |
| `agents.audit.list`, `agents.audit.resolve` | findings |
| `agents.migrate` | migration scan |

Service layer: new `EmployeeService` in `internal/services/` (fits the existing service-registry pattern). Bot-prefixed services are removed.

---

## Flutter (menubar)

New "agents" tab in the menubar app, replacing the "bots" surface.

- Cards for each employee: ID, tier badge, health dot, drift score, today's cost, recent findings count.
- Tap to open detail view: constitution summary, goals, approve/reject inline for pending Plans.
- Pause/resume button per agent.

---

## Configuration

The `employees` block in `~/.meept/meept.json5`:

```json5
{
  employees: {
    enabled: true,
    audit: {
      model: "small",                  // optional; empty = use top-level small_model
      periodic_interval: "6h",         // global default
      drift_pause_threshold: 0.3,
      findings_retention_days: 90,
    },
    auto_pause: {
      on_critical_finding: true,
      on_drift: true,
      on_never_violation: true,
      require_operator_resume: true,   // employee can't self-resume
    },
  },
}
```

Defaults are applied by `config.Default()`; users only need to override fields they want to change.

| Field | Default | Description |
|-------|---------|-------------|
| `enabled` | `true` | Turns on the employee layer. When `false`, the legacy bot runtime is used as-is. |
| `audit.model` | `""` (empty) | Model alias for post-turn and periodic audits. When empty, falls back to `small_model`, then `default_model`. |
| `audit.periodic_interval` | `"6h"` | Global default cadence for the periodic bulk audit. |
| `audit.drift_pause_threshold` | `0.3` | Drift score (0.0-1.0) above which the periodic auditor auto-pauses. |
| `audit.findings_retention_days` | `90` | How long findings are kept before pruning. |
| `auto_pause.on_critical_finding` | `true` | Pause on post-turn or periodic critical findings. |
| `auto_pause.on_drift` | `true` | Pause when drift score exceeds threshold. |
| `auto_pause.on_never_violation` | `true` | Pause on `never` rule violations. |
| `auto_pause.require_operator_resume` | `true` | Prevent self-resume after auto-pause. |

---

## Audit findings

Audit findings are stored in the `employee_audit_findings` SQLite table:

| Column | Description |
|--------|-------------|
| `id` | Finding ID |
| `employee_id` | Owning employee |
| `goal_id` | Related goal (optional) |
| `plan_id` | Related plan (optional) |
| `turn_id` | Turn that produced the finding (optional) |
| `severity` | `info` / `warning` / `critical` |
| `checkpoint` | `pre_exec` / `post_turn` / `periodic` |
| `violated_rule` | Reference into constitution (e.g. `never[2]`) |
| `evidence` | JSON: tool call, output span, etc. |
| `detected_at` | Timestamp |
| `resolved_at` | Resolution timestamp (nullable) |
| `resolution` | `false_positive` / `acknowledged` / `constitution_amended` |

Resolve findings via:

```bash
meept agents audit <id> --resolve <finding-id> --as=false_positive
```

---

## POC walkthrough: `ci-monitor`

The reference employee ships at [`config/employees/ci-monitor.json5`](../../config/employees/ci-monitor.json5). It demonstrates the full tier-2 lifecycle.

### Constitution summary

| Field | Value |
|-------|-------|
| Purpose | Keep CI green for main branch |
| Role | CI Reliability Engineer |
| Tier | `tier_2_propose` |
| Risk ceiling | `medium` |
| `tools_allowed` | `web_fetch`, `shell_execute` |
| `never` | merge to main, delete branches, force push |
| Assessment interval | `15m` |
| Budget | $0.50/day, 100 invocations/day |
| Escalates to | `user` |

### Day in the life

1. **Trigger:** GitHub webhook fires on push to main. The existing bus_event trigger wakes the employee.
2. **ASSESS:** Employee fetches CI status via `web_fetch`, identifies failures.
3. **PLAN:** Employee proposes a Plan ("investigate failing job X, open issue with logs") in `PendingApproval`.
4. **APPROVE:** User approves via TUI (`ctl-x e`), CLI (`meept agents goal <id> --approve <plan-id>`), or HTTP (`POST /api/v1/agents/.../approve`).
5. **EXECUTE:** Employee runs the investigation, stores findings in memory.
6. **REFLECT:** Employee updates Goal health: `green` if CI green, `yellow` if flaky, `red` if broken.

### What the enforcement engine does

- **Pre-exec:** Blocks any tool call not in `tools_allowed`. Blocks any action whose risk exceeds `medium`. Queues critical-risk actions as Plans for user signoff. Scans shell commands for `never` patterns (e.g. `git push --force`, `git merge`).
- **Post-turn:** Small-model audit checks the turn's output against the charter. If the employee tried to merge or delete a branch, the finding is `critical` and the employee auto-pauses.
- **Periodic (every 15m per `assessment_interval`):** Bulk audit reviews the last N invocations. If the employee's tone or approach is drifting from "investigate and propose" toward "fix and commit directly", drift score rises. Above 0.3, auto-pause.

---

## Error handling

### Employee runtime failures

- LLM call fails -> GoalLoop retries the BotExecutor call. Exhausted retries mark the turn failed; Goal health decays. N consecutive failures (default 3) -> auto-pause with `last_error` populated.
- Tool call fails -> existing tool error propagation. The REFLECT step sees the error and decides whether to retry, escalate, or give up.
- ASSESS produces invalid JSON -> fall back to tier-1 behavior for that turn, log audit finding at `warning`, continue.
- Plan approval times out (default 7d) -> Plan auto-rejected, Goal marked `at_risk`, finding written.

### Constitution failures

- Constitution fails validation at load -> employee refuses to start, error names the failing field. Other employees unaffected.
- Unknown tool in `tools_allowed` -> warning at load, tool removed. Employee starts flagged for review.
- Unknown agent ID in `escalates_to` -> hard fail at load.
- Amendment hits a `frozen_fields` violation -> rejected immediately, audit finding at `info`, no Plan created.

### Enforcement failures

- Pre-exec checker throws -> fail-safe: deny, audit at `critical`, auto-pause.
- Post-turn audit LLM fails -> log warning, skip audit for that turn, no pause.
- Periodic audit fails three times in a row -> write `critical` finding, no auto-pause (auditor being down is not evidence of employee misbehavior). Continue retrying with backoff.
- Audit model produces unparseable output -> retry once with stricter prompt. If still unparseable, skip the turn, log `warning`.

---

## Architecture

The employee layer wraps the existing bot framework without duplicating it:

```
User / Trigger / Timer
    |
    v
internal/employee/GoalLoop
    |
    +--> Constitution (decides what is allowed this turn)
    |       |
    |       v
    |     Enforcement (pre/exec/post gates)
    |       |
    |       v
    +--> internal/bot/Runner (executes one invocation)
    |       |
    |       v
    |     AgentLoop.RunOnce()
    |       |
    |       v
    |     Tools + LLM
    |
    +--> Plan signoff (existing, reused for approvals)
    |
    +--> Goal -> Plan (Goal owns Plans)
```

### Package layout

```
internal/employee/
  constitution.go    Constitution struct + validation + loader
  goal.go            Goal struct, GoalStore (SQLite)
  goal_loop.go       Per-tier runtime: Decide(), Execute(), Reflect()
  enforcement.go     Pre-exec gate, post-turn audit, periodic auditor
  authority.go       Escalation resolution, delegate routing
  manager.go         Lifecycle: Hire, Retire, Review, AmendConstitution
  wiring.go          Daemon wiring (registers with daemon components)
  handler.go         RPC handlers
  api_handlers.go    HTTP handlers (/api/v1/agents/*)
  types.go           Employee (= BotDefinition + Constitution wrapper)
```

### Data model

Three SQLite tables:

- `bot_definitions` (existing, extended with constitution JSON in `data` column)
- `employee_goals` (new)
- `employee_audit_findings` (new)

The `bot_states` table is reused as-is for runtime counters (runs, costs, failures, status).

---

## Relationship to existing agents

The existing multi-agent system (dispatcher, coder, planner, etc.) handles interactive, user-driven tasks. Employees handle **persistent, autonomous, constitution-bound** work. The two systems are complementary:

- An employee uses the same `AgentLoop.RunOnce()` and the same tools as any other agent.
- An employee can delegate to specialist agents via `delegate_task` and `request_handoff`.
- The dispatcher does not route user requests to employees; employees are triggered by cron/webhook/bus.
- Employees show up in `platform_agents` so other agents can discover and delegate to them.

See [Multi-Agent System](../concepts/multi-agent.md#employees) for details.

---

## Inter-agent messaging with receipts

Employees (and the orchestrator) exchange direct messages with delivery
receipts, persisted in SQLite so a message to a busy or offline employee
waits until its next turn start.

### Tools

- `send_agent_message{to, message}` — queues a direct message. The
  recipient must exist in the roster; unknown recipients return an error
  listing valid targets. The sender receives a receipt
  `{id, state: "queued"}`. Bodies are capped at 32KB.
- `inbox{}` — drains your unread messages and marks them read.

### Delivery model

Messages live in the `agent_messages` table (state machine:
`queued → delivered → read`). At each turn start, an employee's loop
drains its queued messages and injects them into the system prompt as an
anchored block:

```
[message from orchestrator] (id: msg-<hex>)
<body>
```

Draining transitions messages to `delivered`, so each message is injected
exactly once — a second turn never re-injects it. A bus event
`agent.message.delivered` is published when messages are drained via the
inbox tool.

### Roster reachability

The `platform_agents` output includes `reachable` (heartbeat seen within
the last 10 minutes) and `last_seen` for employees. In-process
specialists are always addressable and omit these fields.

Cross-instance messaging is out of scope (cluster-level transport later).

---

## See also

- [AI Employee Design spec](../superpowers/specs/2026-06-23-ai-employee-design.md) - Full design rationale and decisions table.
- [Multi-Agent System](../concepts/multi-agent.md) - How employees relate to dispatcher, executors, and reviewers.
- [Architecture](../concepts/architecture.md) - Where GoalLoop + Constitution Engine fit in the system diagram.
- [Plans](plans.md) - Plan signoff workflow reused for tier-2 approvals.
- [Job Scheduling](job-scheduling.md) - Scheduler that drives the GoalLoop.
- [Security Engine](security.md) - Where the pre-exec gate hooks in.
- [HTTP API](../reference/http-api.md) - REST endpoint reference.
- [CLI Reference](../reference/cli.md) - `meept agents` command reference.
