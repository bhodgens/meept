# Scope G — package invariants + docs-truth audit (wave 6cf106c7b..HEAD)

**Audited HEAD:** `b67ab87eb` (task brief named `fb83d990b`; HEAD advanced by one
docs(generated) refresh commit `b67ab87eb` before the audit began — all
verification below is against `b67ab87eb`). Branch `main`. Read-only audit; no
source files modified, no make/stash/checkout/commit run (task rule honored).

Wave commit count: 56 commits in `6cf106c7b..b67ab87eb`.

---

## Findings

### 1. [MED] docs/workflows/index.md missing row for refusal-supervisor.md

- **File:** `docs/workflows/index.md` (whole index table, lines 9–43 audited)
- **Evidence:** `docs/workflows/refusal-supervisor.md` exists (committed at
  `2d2bc9651`, 62-line config section; present at HEAD per
  `git log --oneline -5 -- docs/workflows/refusal-supervisor.md`), but the
  index has no row for it. `grep -n 'refusal-supervisor\|Refusal Supervisor'
  docs/workflows/index.md` → no match (exit 1). The sibling feature
  `LLM Refusal Fallback` IS indexed (line 18:
  `| [LLM Refusal Fallback](llm-refusal-fallback.md) | One-hop re-dispatch...`).
- **Impact:** user-surface doc exists but is unreachable from the docs index —
  the rule "feature code changes need a doc update in docs/workflows/<pkg>.md"
  is satisfied in file terms but the user cannot discover it from the index.
  (Precedent: `llm-advisory-budget.md` is likewise unindexed — same defect
  class, older wave, noted here only as evidence the index is drifting.)

### 2. [MED] shipped config/meept.json5 documents no refusal_supervisor block

- **File:** `config/meept.json5` (committed tree at HEAD)
- **Evidence:** `git show HEAD:config/meept.json5 | grep -c refusal_supervisor`
  → 0. The generated reference (`docs/reference/generated/config.md` HEAD
  lines 5434–5467) fully documents `RefusalSupervisorConfig`, and the feature
  doc `docs/workflows/refusal-supervisor.md:11-33` shows the json5 block, but
  the shipped template the AGENTS.md config rule calls "the single source of
  truth" for shipped knobs carries zero mention — contrast the delegate-budget
  wave, where `config/meept.json5:464-477` carries a commented
  `agent.watchdog.llm_stall_seconds` block (commit `8892bde23` touched
  `config/meept.json5`). `internal/config/schema.go:141` confirms the knob is
  live (`RefusalSupervisor RefusalSupervisorConfig`). An operator grepping the
  shipped template for the feature finds nothing.
- **Impact:** opt-in feature invisible to template readers; drift between the
  shipped template and the generated config reference.

### 3. [LOW] models.json5 supervisor_model slot absent from shipped template

- **File:** `config/models.json5` (committed tree at HEAD)
- **Evidence:** commit `2d2bc9651` message: "models.json5 supervisor_model slot
  beside refusal_model (A1/D2, empty = classifier lane)" — but the commit's
  file list contains NO `config/models.json5` (only
  docs/workflows/refusal-supervisor.md, internal/agent/{registry,spec}.go,
  internal/config/{config,schema}.go, gate test). At HEAD,
  `git show HEAD:config/models.json5 | grep -c supervisor` → 0, while
  `refusal_model` IS present (HEAD config/models.json5 ~line 41). The slot
  exists in code (`internal/config/config.go:617-619`, `SupervisorModel`
  field) and is documented in the workflow doc and generated reference
  (config.md:4527-4533), but the shipped models.json5 template never gained
  the documented row.
- **Impact:** LOW — the slot defaults to the classifier lane so absence is
  functionally inert, but the doc, the commit message, and the shipped
  template disagree.

### 4. [LOW] Flutter voice page status row never renders the haru leg name

- **File:** `ui/flutter_ui/lib/features/voice/voice_page.dart:755,776`
- **Evidence:** a06b4cd4f taught the TUI to flip the status leg column to
  "local haru" on `haru_leg_attached`
  (`internal/tui/models/voice.go:512-524`: `leg = "local haru"` when
  `m.haruLegAttached`; `HaruStatusToken`,
  `internal/tui/haru_status.go:113-123`). The GUI voice page renders the leg
  verbatim from the status snapshot — `row.leg == 'local' ? Icons.graphic_eq :
  Icons.phone` (line 755) and `'$row.leg - since ...'` (line 776) — with no
  haru special-case anywhere in `ui/flutter_ui/lib/features/voice/`
  (`grep -rn "local haru" ui/flutter_ui/lib` → no match). The telemetry feed
  lines themselves ARE mirrored (`voice_service.dart:621-648`, all seven haru
  kinds + `haru_said` + gap row), and `docs/workflows/haru-leg.md:66-71`
  names "the Flutter voice page's per-call telemetry feed" as the third feed —
  accurate — but the GUI has no counterpart to the TUI's haru status-token
  leg-name flip, and no deviation for it is documented (flutter_gui.md
  "Edge cases" documents only D-3 plan-gate approval, line 260).
- **Impact:** LOW — the per-call telemetry ring itself IS at GUI parity (the
  feed rows render identically via the parity-pinned strings); only the
  status-token leg rename is TUI-only and undocumented as a deviation, which
  the repo's "TUI and Flutter GUI stay at parity... Document deviations with a
  reason" rule technically requires.

### 5. [LOW] supervisor status widget defined but not mounted on any GUI surface

- **File:** `ui/flutter_ui/lib/features/agents/supervisor_status.dart:79`
  (`class SupervisorStatusWidget`), mirror of `internal/tui/supervisor_status.go`
- **Evidence:** `grep -rn 'SupervisorStatusWidget' ui/flutter_ui/lib --include='*.dart'`
  matches ONLY its own defining file (and
  `ui/flutter_ui/test/supervisor_gate_test.dart`); no agents-tab/chat page
  imports or mounts it
  (`grep -rn "import.*agents/supervisor_status" ui/flutter_ui/lib` → no
  match outside the file itself). The TUI side IS live-wired:
  `internal/tui/app.go:2303-2320` routes `agent.model_escalated` frames into
  `supervisorStateMsg` and `internal/tui/agents_panel.go:1859-1864` renders
  `supervisorStatusLine`. So the element-text parity is proven at unit level
  (the Dart gate test pins the same fixture), but the GUI operator currently
  has no surface where the element actually appears — the parity commitment
  "same status elements" (root AGENTS.md) holds only in test code, not in the
  running GUI.
- **Impact:** LOW — this is a wiring gap on a flag-off feature
  (`refusal_supervisor.enabled` default false), not a data-integrity break,
  but it means 90acdf996's "Flutter mirror" is not yet a user surface, and
  the repo hard rule says "Every feature needs at least one user surface."

### 6. [LOW] stale comment claims the daemon ring does not carry haru kinds

- **File:** `ui/flutter_ui/lib/services/voice_service.dart:618-620`
- **Evidence:** the comment above the haru case block says "these ride the
  child process log today (C4...) and **the daemon's ring does not append
  them yet**... so a future ring row renders identically". That future
  arrived in-range: `8263706ab` (fix(haru): the telemetry kinds ride C1
  frames to the daemon ring) and the daemon now appends haru kinds to
  `voice.local.events` (`internal/daemon/voice_wiring.go:1356-1367`). The
  Dart comment is stale docs-truth inside shipped code. Behavior is correct
  (the cases fire and render), only the rationale text lies.
- **Impact:** LOW — comment-only, but it is exactly the docs-truth class this
  scope audits.

---

## Verified-clean items (no finding)

**Task 1 — AGENTS.md package table.** No NEW package dir was created in the
range: the `git diff --diff-filter=A` list lands in 17 existing dirs
(cmd/meept, e2e/suites, internal/{agent,config,daemon,employee,gatecapture,
llm,metrics,project,security,session,sms,tools,tui,voice,voicechild}), each
of which had pre-existing .go files at 6cf106c7b (verified via
`git ls-tree` counts, e.g. internal/gatecapture pre=8 → post=9). New rows in
the root table are therefore not mechanically required; `make agents-check`
was NOT run (per task rule). The gatecapture e2e pins (`*_nano_pad_pin_test.go`)
land inside an existing documented package.

**Task 2 — per-package invariant docs vs new code.**
- `internal/agent/AGENTS.md` (errored steps never pass review; session_id ≠
  conversation_id; frozen output-filter order): the supervisor hook sits
  AFTER the frozen chain by explicit contract
  (`docs/reference/generated/agent.md:97`: "this hook runs AFTER the FROZEN
  output-filter chain completes a step... log-only, no gating, no retries");
  `supervisor_resultcheck.go:24` states "no filter/validation retry
  accounting". No errored-step/review bypass found in supervisor_*.go; no
  new session_id minting (grep for SessionID/ConversationID in
  supervisor_hook.go/actions.go/judge.go returned none beyond the event
  payload keys).
- `internal/llm/AGENTS.md` (quota/refusal never an alias failure):
  `internal/agent/supervisor_judge.go:193` states verbatim "No alias-health
  writes, no RecordAliasFailure anywhere"; grep for
  `RecordAliasFailure` across internal/agent supervisor files returns only
  that comment. The judge lane is bounded/fail-open (agent.md:78).
- `internal/comm/AGENTS.md` (only chat_message topics emit chat_message):
  the supervisor/refusal events ride `agent.model_escalated`, classified
  `agent_progress` at `internal/comm/http/server.go:1056-1060` and pinned
  `internal/comm/http/server_wsclass_test.go:50` +
  `ws_classification_refusal_test.go:59` ("classified as chat_message; ...
  must never render as chat bubbles"). No new topic emits chat_message.
- `internal/voice/AGENTS.md` (H14c mid-generation streaming): the delta
  forwarder keeps text-only discipline — reasoning/tool-args never enter the
  callback (`internal/agent/loop.go` voiceDeltaForwarder doc block,
  ~line 3289-3306), the spoken-guard retraction path preserves the
  SpokenReplyViolation contract (`loop.go` voiceDeltaCommit ~3191-3260),
  history-strip invariant re-affirmed at
  `internal/daemon/voice_employee.go:352-353,877`. `docs/workflows/
  voice-sidecar.md` was updated in the same commit (50b5c5542 touches it).

**Task 3 — workflow docs exist.** refusal-supervisor:
`docs/workflows/refusal-supervisor.md` (full config/validation/precedence
sections). delegate-budget: `docs/workflows/delegation.md:193` "Per-child
execution budgets and the stall watchdog (2026-12-02)" — complete lanes,
clamps, settlement; updated in the same commit 8892bde23. Generated agent
reference documents both (`docs/reference/generated/agent.md:46-97`,
`agent.md:7734`, `agent.md:7806`, `agent.md:8951`).

**Task 4 — telemetry ring GUI counterpart.** The GUI per-call feed consumes
`voice.local.events` (`voice_service.dart:409-417` RPC, `:465-540`
VoiceEventsSubscription poller) and renders all seven haru kinds through the
parity-pinned strings (voice_service.dart:621-648, cross-referenced to
`internal/tui/haru_status.go`). The feed parity is real; only the status-token
leg rename (finding 4) and the widget mount (finding 5) lag. D-2 dispatch-trace
GUI panel (dec62d34b) is plan-tracked CLOSED with widget tests
(`docs/plans/20261121-interactive-usability/master.md:254-261`); D-3 deviation
is documented (`docs/workflows/flutter_gui.md:260`).

**Task 5 — generated config docs at HEAD.** COMMITTED
`docs/reference/generated/config.md` documents the full
`refusal_supervisor` surface: `NormalizeRefusalSupervisorDefaults` (:950),
`ValidateRefusalSupervisor` (:1071), the Config field (:2212-2216),
`SupervisorModel` slot (:4527-4533), and the complete `RefusalSupervisorConfig`
struct (:5434-5467) — all present in `git show HEAD:`. The delegate-budget
`agent.watchdog.llm_stall_seconds` field is likewise committed (:7391-7401,
`LLMStallSeconds`), and `ec5d563ce` + `498c5333c` refreshed the generated
docs in-range. The working tree's dirty `docs/generated/*` is sibling regen
work, per the brief not a finding. The last docs(generated) refresh
(b67ab87eb) predates none of the audited features. Note: HEAD
`config/meept.json5` DOES document the watchdog knob (:464-477) but NOT
refusal_supervisor (finding 2).

---

## Files read (evidence sources)

- Git: `git log/show` over 6cf106c7b..b67ab87eb (56 commits), per-file
  ancestry checks (8892bde23, dec62d34b, 841960080, a06b4cd4f, 2d2bc9651,
  90acdf996, 50b5c5542, 8263706ab, ec5d563ce, 51f9d9e7c, 498c5333c — all
  in-range ancestors), `git ls-tree` pre/post package counts,
  `git diff --diff-filter=A` new-file listing.
- Root `AGENTS.md` routing table (lines 68, 75).
- Invariant docs: `internal/agent/AGENTS.md`, `internal/llm/AGENTS.md`,
  `internal/comm/AGENTS.md`, `internal/voice/AGENTS.md` (via subdirectory
  context auto-load; llm/voice read truncated at 22400+6400 chars of
  33041/94785), `internal/session/AGENTS.md`, `internal/daemon/AGENTS.md`.
- Workflow docs: `docs/workflows/index.md`,
  `docs/workflows/refusal-supervisor.md`,
  `docs/workflows/delegation.md:193-246`,
  `docs/workflows/llm-advisory-budget.md`,
  `docs/workflows/flutter_gui.md:256-260`,
  `docs/workflows/tui.md:15-21`, `docs/workflows/haru-leg.md:62-71,261`,
  `docs/workflows/voice-sidecar.md` (via 50b5c5542 diff),
  `docs/configuration/llm.md`, `docs/configuration/llm-lifecycle.md`,
  `docs/configuration/agents.md` (AGENTS.md auto-load).
- Generated refs (committed state via `git show HEAD:`): config.md,
  agent.md; working-tree greps of tools.md, llms-readme-full.txt, features.md.
- Code: internal/agent/supervisor_{judge,hook,actions,resultcheck,fleet,
  policy}_*.go (targeted greps), internal/agent/loop.go
  (voice-delta/voiceDeltaCommit/streamOnDelta/watchdog sites),
  internal/comm/http/server.go:1045-1075, internal/tui/{supervisor_status,
  haru_status,agents_panel,app}.go, internal/tui/models/voice.go,
  internal/daemon/{voice_wiring,voice_local_rpc,voice_haru,voice_employee,
  supervisor_wiring_test}.go, internal/config/{schema,config}.go,
  e2e/suites/refusal-supervisor/s9_wiring_test.go.
- Flutter: ui/flutter_ui/lib/features/agents/supervisor_status.dart,
  ui/flutter_ui/lib/features/voice/voice_page.dart,
  ui/flutter_ui/lib/services/voice_service.dart,
  ui/flutter_ui/test/supervisor_gate_test.dart.
- Plans: docs/plans/20261121-interactive-usability/master.md (D-2/D-3),
  docs/plans/20261202-refusal-supervisor/ (tree listing via grep).
- Shipped config: config/meept.json5, config/models.json5 (committed state).

## What was NOT read

- Full untruncated bodies of `internal/llm/AGENTS.md` (33k chars) and
  `internal/voice/AGENTS.md` (94k chars) — read via the truncated
  subdirectory-context load; the omitted middles (quota lanes detail, splice
  internals) were not re-read, so invariant checks against those specific
  bullets relied on the loaded portions plus targeted code greps.
- The 56 wave commits' full diffs (only the named feature commits and their
  stats were inspected; unrelated waves — #224 IsoTime writers, #226 llm_calls
  drain, #227 amend — were not audited).
- `internal/gatecapture`, `internal/metrics`, `internal/sms`,
  `internal/project`, `internal/security` new pin-test contents (names
  verified only).
- The Flutter widget-test suite run (no test execution — read-only audit;
  parity claims rest on source inspection of both sides).
- `docs/reference/generated/*` working-tree dirty state (excluded per brief).
