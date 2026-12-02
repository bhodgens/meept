# Reconciliation R-A — docs/plans/20261121-interactive-usability (2026-12-02)

Repo: /Users/caimlas/git/meept, branch `main` @ fec4d53a7.

## Headline verdict

**The tree is done and stale, not pending.** All 10 leaves landed via the
`plan/20261121-interactive-usability` branch, merged to main. The 10
`feat(usability):` leaf commits (b16b60823, 57be948c4, 05dc6f0f9, f2a924195,
39d2f5594, b8991f32c, 92d62097d, 2b32ff392, cd3c3962c, d01cb475e) plus two
residual commits (bacb4352d auto-seal residual item 2; 4e8b37b1d stalled-turn
wording unification) are all ancestors of main (`git merge-base --is-ancestor`
verified per commit). Every named seam from contracts C-1..C-6 exists in the
current tree. The gh-183..197 / gh-186 bughunt waves were SEPARATE work
(bughunt_1126_* files) that did not implement these leaves — the usability
campaign ran in parallel on its own branch and merged.

Residual gaps are small and enumerated in section D. None reopen a leaf.

## A. Leaf-by-leaf table

| Leaf | Verdict | Landed counterpart (commit + code) | Remaining |
|------|---------|-------------------------------------|-----------|
| 01 identity canonicalization | **LANDED** | b16b60823. `Dispatcher.ResolveActiveQueue` (internal/agent/dispatcher.go:5546, queue_resolve.go:56-114 w/ ResolveThreadConversationID); Steer/FollowUpActiveAgent route through it (dispatcher.go:5508-5533); ChatService.Steer/FollowUp via resolveActiveQueue (chat_service.go:334,352,372,415); handler.go:990-1001 canonical submit identity. e2e/suites/chat-identity/ in manifest. | none |
| 02 completion honesty | **LANDED** | 57be948c4. Unbacked-claim guard fails the step honestly when deliverable claims file effects w/ zero tools (loop.go:7456-7482); trivial-review heuristic checks stepHasError FIRST then rejects machine-shaped tool JSON (review_manager.go:476-510, :1770); `[unverified: no tools were executed this turn]` label kept (loop.go:7458). Denial propagation (task 4) satisfied by sibling tree 01-safety/06 per commit message. completion_honesty_test.go (7 mutation-verified tests). | named e2e suite `completion-honesty/` absent (see D-1) |
| 03 plan failure visibility | **LANDED** | 05dc6f0f9. plan.failed in TUI chat pump (app.go:2145,2197; chat.go:3758 "plan failed" card; plan_failed_card_test.go); GUI plan_notification_bubble.dart handles all 5 states + widget test (test/widgets/plan_notification_bubble_test.dart); evolver "document proposal" wording (bubble countLine); mode badge green (mode_badge_test.go, 4 tests, run: ok); stalled wording unified (4e8b37b1d, chat_provider.dart:1210). plan.failed bus coverage in e2e/suites/plan-lifecycle/failure_seal_gate_test.go. | GUI approval affordance inside the chat bubble not present (approval stays in plans_tab) — see D-3 |
| 04 interview questions | **LANDED** | f2a924195. internal/agent/planner_interview.go (PlannerInterviewMetaKey, persisted assistant msg, answer path, duplicate protection); handler.go:451-541 task.interview subscription terminalizes the submitted turn so one-shot CLI exits 0 with the questions; 12 unit tests across planner_interview_test.go, planner_interview_l8_test.go, interview_answer_scope_test.go (run: 7+ PASS). | needs-attention list inclusion not wired (optional per gate wording) — D-4 |
| 05 degraded signals | **LANDED** | 39d2f5594. internal/agent/degraded_signals.go (`[routed by keyword fallback - classification degraded]`, `[planning degraded: single direct step]`); attempt-aware cooldown w/ 15s start + exponential regrow (llm_classifier.go:41,331,482,866); GUI footer `routed by <method>` (chat_message_bubble.dart:320-344, null for llm). degraded_signals_test.go green. | named e2e suite absent (see D-1) |
| 06 graceful errors | **LANDED** | b8991f32c. internal/agent/errors_user.go UserFacingError mapping (7 unit pins, errors_user_test.go, wired handler.go:1661,2555-2560); empty-plan degrade to deterministic single step (strategic.go:1638); ONE compaction/trim-and-retry (loop.go:7942-7947,8467); quota unknown-schedule synthesizes now+3*DefaultQuotaResumePollInterval (handler.go:1608-1623). e2e/suites/graceful-errors/ 3 gate tests (Graceful01/02/03) in manifest. | none |
| 07 scaffolding strip | **LANDED** | 92d62097d. HTTP choke point Gate C-5 (comm/http/server.go:2246-2251, StripTaskResponseSteps); agent render paths already stripped (handler.go:2701,2976,3002; tactical.go:762,2574,3019,3554); store rows untouched (TestPayloadStrip_StoreRowsUntouched). e2e/suites/payload-strip/ 3 tests (RPC + HTTP + store). Zero "## Session context" render paths remain in tui/rpc/comm. | none |
| 08 gui/tui parity | **LANDED** | 2b32ff392. GUI verbosity tier filter (chat_verbosity_live_test.dart, providers/chat_provider.dart); mid-turn task.error/review frames as progress (comm/AGENTS.md-pinned classification + chat_task_events_test.dart, ChatNotifier._handleTaskEventFrame); TUI truncation unbounded (chat.go:1717-1722 "daemon caps at ~12k; client renders what arrived"); distinct errorStyle (chat.go:274,486,2147); progress indicator wrap (agent_progress_indicator.dart:68); plans tab reject key + reason input (plans.go:46-49); plan-card hint uses real binding (plan_card_hint_test.go); dead TaskEventHandler deleted (internal/tui/handlers/task_events.go gone, zero refs). | parity-table doc artifact not evidenced — D-5 |
| 09 cli affordances | **LANDED** | cd3c3962c (1333 insertions). /plan approve/reject/confirm (command_handler.go:431,1636); `--session-create` flag + typo-suggesting error (chat.go:46,57,412-416 + chat_session_create_test.go); plans --state filter + plans revise (plans.go:168,174-193 + plans_state_revise_test.go); dispatch trace: TUI key `t` (models/sessions.go:235-239, sessions_trace_test.go), HTTP bridge GET /api/v1/sessions/{id}/trace + /dispatch-trace alias (server.go:1808-1812, session_trace.go), GUI via chat-bubble trace popover (chat_message_bubble.dart:112,453; sdk_client.dart:964) + cli-surface e2e cli_affordances_test.go. | sessions_detail GUI trace panel specifically absent (bubble popover + route exist) — D-2 |
| 10 plan lifecycle | **LANDED** | d01cb475e. require_approval defaults TRUE via explicit-key sentinel (schema.go:808-844 NormalizePlansDefaults; plans_lifecycle_test.go:8 pin); zero-phase guard completes honestly (plan/manager.go zero-phase guard; TestSynthesizeZeroPhasesCompletesHonestly, lifecycle_sweep_test.go:72); evolver reclaimer on the evolver manager (components_wiki.go:193); SweepStalledExecuting (manager.go:1146-1161; TestSweepStalledExecutingPlans:185) + plans.stalled_executing_sweep knob default 6h / 0=off (schema.go:797, plans_lifecycle_test.go:111-137); opt-in-defaults.md rows added (:91, :107); evolver plans keep unconditional override. | none |

## B. master.md Completion Tracking Table — draft replacement (DO NOT APPLY; for the orchestrator)

```
| Leaf | Status | Notes |
|------|--------|-------|
| 01 identity | DONE | b16b60823 on main; ResolveActiveQueue + steer/followup dual-resolution; chat-identity e2e suite live |
| 02 completion honesty | DONE | 57be948c4 on main; unbacked-claim fails step, trivial-review stepHasError-first + machine-shape reject; denial propagation via sibling 01-safety/06 |
| 03 plan failure visibility | DONE | 05dc6f0f9 on main; plan.failed TUI+GUI, mode badge green, evolver wording; residual: GUI chat-bubble approval affordance lives in plans tab (deviation undocumented) |
| 04 interview questions | DONE | f2a924195 on main; planner_interview.go + handler task.interview terminalize; needs-attention list not wired (optional per gate) |
| 05 degraded signals | DONE | 39d2f5594 on main; degraded_signals.go notes, attempt-aware cooldown, GUI footer |
| 06 graceful errors | DONE | b8991f32c on main; errors_user.go funnel, empty-plan degrade, one compaction retry, quota synth unblockAt; graceful-errors e2e suite live |
| 07 scaffolding strip | DONE | 92d62097d on main; Gate C-5 HTTP choke + rpc; payload-strip e2e suite live |
| 08 gui/tui parity | DONE | 2b32ff392 on main; verbosity filter, mid-turn errors, truncation, errorStyle, indicator wrap, reject key, dead handler removed; parity-table writeup missing |
| 09 cli affordances | DONE | cd3c3962c on main; /plan subcommands, --session-create, plans --state/revise, trace TUI+HTTP+GUI bubble; sessions_detail panel not built |
| 10 plan lifecycle | DONE | d01cb475e on main; require_approval default TRUE (sentinel), zero-phase guard, reclaimer, stalled sweep 6h/0-off, opt-in-defaults.md updated |
```

Test Gate table draft:

```
| Feature | Gate test | Status |
|---------|-----------|--------|
| Steer by primary session id | e2e/suites/chat-identity/ | DONE |
| Unbacked claim fails step | internal/agent/completion_honesty_test.go (7 mutation-verified; named e2e suite NOT created) | DONE-BY-UNIT |
| plan.failed renders in chat | e2e/suites/plan-lifecycle/failure_seal_gate_test.go + TUI/GUI widget+unit tests (named suite plan-visibility NOT created) | DONE-BY-UNIT |
| Interview question visible as message | internal/agent planner_interview*_test.go (named suite planner-interview NOT created) | DONE-BY-UNIT |
| Empty-plan falls back, no error exit | e2e/suites/graceful-errors/ | DONE |
| Step descriptions stripped in RPC | e2e/suites/payload-strip/ | DONE |
| GUI verbosity drops high-tier frames | ui/flutter_ui/test/providers/chat_verbosity_live_test.dart | DONE |
| require_approval defaults true | internal/config/plans_lifecycle_test.go | DONE |
```

## C. Verification run (cheap gates, this session, current main)

- `go build ./...` — OK.
- `go vet ./internal/agent ./internal/rpc` — clean.
- `go test -run 'TestUserFacingError|DegradedSignals|CompletionHonesty|Unbacked'` (internal/agent) — ok.
- `go test -run 'TestPlannerInterview|Interview' -v` — 7+ PASS, package ok.
- `go test -run 'TestResolve|TestSteer|TestFollowUp'` (internal/agent) — ok.
- `go test -run 'ModeBadge'` (internal/tui) — ok.
- `go test ./internal/tui/models` — ok (24s full package).
- `go test -run 'TestPlansConfig|TestStalledExecuting'` (internal/config) — ok.
- `go test -run 'TestSynthesizeZeroPhases|TestSweepStalledExecuting'` (internal/plan) — ok.
- e2e suites over 2 min skipped per task scope; the three named suites
  (chat-identity, graceful-errors, payload-strip) exist and are registered in
  e2e/manifest.json.

## D. Genuinely-missing items, ranked by value

1. **D-1 (moderate): the four leaf-named e2e gate suites were never created**
   — `e2e/suites/completion-honesty/`, `plan-visibility/`,
   `planner-interview/`, and the degraded-signals scenarios (leaf 05 allowed
   "extend chat-identity or new suite"; neither happened). Behavior coverage
   exists via mutation-verified unit/integration pins, but the repo policy is
   "all new feature tests go in the hermetic e2e tier" — these four are
   policy debt, not functional gaps. Master Test Gate rows for them say
   PENDING and are honest: update to DONE-BY-UNIT or author the suites.
2. **D-2 (low-moderate): leaf 09 task 6 GUI slice partially landed** — the
   HTTP bridge route and a GUI trace surface (chat-bubble popover,
   chat_message_bubble.dart:112/453 + sdk_client.dart:964) exist, but the
   planned panel in `sessions_detail.dart` was not built; sessions_detail has
   zero trace references. Value: trace visibility from the sessions view.
3. **D-3 (low): leaf 03 approval affordance in the GUI chat stream** — the
   plan bubble renders status only; approval actions live in plans_tab only.
   TUI renders task.pending_approval approval cards in chat (app.go:2061).
   This is an undocumented TUI/GUI parity deviation (repo rule requires
   documenting deviations).
4. **D-4 (low): leaf 04 needs-attention/designation list inclusion** — the
   paused session is not wired into any needs-attention list. The gate
   explicitly allowed asserting the message alone, so this is a documented
   optional, but the question "what is waiting on me" has no surface.
5. **D-5 (procedural): leaf 08 parity table + integration-plan artifacts** —
   the leaf report artifacts (parity table, dispatch-site choice notes for
   leaf 01) were never written into the tree; the master Integration Test
   Plan (live scratch-rig probes, flutter analyze sign-off, parity
   checklist) has no recorded execution. Process closeout only.

## E. Recommended master.md disposition

Mark the tree DONE/RECONCILED (2026-12-02): all 10 leaves landed on main;
leave D-1..D-5 as a short residual list (optionally a follow-up tree for
D-1/D-2). Do not carry the 18 PENDING rows forward — they are false.
