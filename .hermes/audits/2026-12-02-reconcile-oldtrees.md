# Reconciliation R-B — tamper-evident-audit-log leaf 03 + old-era stale-tracking class

Date: 2026-12-02 · Repo: /Users/caimlas/git/meept · Method: code-presence greps at HEAD (`internal/`, `cmd/`, `pkg/`, `docs/workflows/`, root + per-package AGENTS.md), leaf-doc artifact names checked exactly.

**Headline: the premise "leaf 03 is the one genuine gap" is wrong — leaf 03 is LANDED at HEAD. master.md's tracking table (still all-PENDING) is stale. Of the 27 trees in the old-era stale-tracking class, 26 reconcile CLOSED-AS-LANDED and 1 is REAL-DEBT (2026-09-29-coverage-completion, branch-01 lint/gosec zero-gate).**

---

## PART 1 — tamper-evident-audit-log leaf 03: LANDED (table stale)

`docs/plans/tamper-evident-audit-log/master.md` rows 298–300 and the Completion Tracking Table (361–364) all say PENDING for leaves 01/02/03. Reality at HEAD:

| Leaf-03 item | Present at HEAD? | Evidence |
|---|---|---|
| AnchorJob digest export (`anchor.go`) | ✅ | `internal/auditlog/anchor.go` — `Store.ExportDigest` :24, `DefaultAnchorInterval` :66, `AnchorJob` :71, `NewAnchorJob` :81, `Run` :97; started with shutdown-safe child ctx in `internal/employee/wiring.go:278–286` (`StopAnchor` cancel handed back — bughunt D4 fix) |
| RPC `agents.audit.verify` | ✅ | registered `internal/employee/handler.go:186`; impl `handleAuditVerify` handler.go:927 (broken chain is data, not RPC error); wiring via `mgr.SetAuditChain` wiring.go:264; tests `handler_verify_test.go` |
| CLI `--verify` | ✅ | `cmd/meept/agents_cmd.go:1668` (`verify` flag), :1828 flag def, :1684 relaxed Args, :1705 RunE verify branch first, help text :1679 |
| Docs page | ✅ | `docs/workflows/employees.md` — "### Tamper-evident audit chain" :224, `meept agents audit --verify` :247, anchoring guidance :250 |
| AGENTS.md row | ✅ | root `AGENTS.md:60` — `\| Audit chain \| internal/auditlog \| — \|` |

Supporting: `go test -p 2 ./internal/auditlog/... -count=1` → **ok (0.676s)**. Landed in commit `271b613ce` "feat(auditlog): anchoring + agents.audit.verify RPC + CLI verify", hardened later by `8fdd47086` ("empty hash chain no longer verifies OK") and `91e20d898`/`7ea05edd9` lint passes. Leaf-02 artifacts also present (`emit.go`, `redact.go`, `SetChainEmitter`, `wiring_chain_test.go`). Leaves 01+02 confirmed live as the task brief stated.

### Concrete not-done list

**Code/doc surface: empty.** Every leaf-03 deliverable exists and tests pass. The only not-done items are bookkeeping:

1. `docs/plans/tamper-evident-audit-log/master.md` — Child Index rows 298–300, Completion Tracking Table 361–364, and Test Gate rows 405+ still say PENDING.
2. `docs/plans/tamper-evident-audit-log/OPEN-QUESTIONS.md` — "6 decisions awaiting user" row also still PENDING (user decisions, not code debt; note the UPDATE/DELETE-blocking trigger of Q1 remains convention-only — an accepted risk, not a gap).

### Mini-plan (one leaf: doc-close, no code)

Not an implementation leaf anymore — a **bookkeeping leaf**, no code pins required:

1. Master.md Child Index + Completion Tracking Table: 01/02/03 → COMPLETE (pin: the file itself; cite commits `271b613ce`, `8fdd47086`). Test Gate table: mark tree-level VALIDATED per the 2026-10-25 survey note already in the doc.
2. OPEN-QUESTIONS.md: either get the 6 user decisions answered or annotate each with the as-shipped resolution (Q1's trigger-less design shipped; deviations are self-consistent-hashing only, per C2's pinned RFC 8785 note).
3. No edits to `internal/`, `cmd/`, docs/workflows, or AGENTS.md — they already match the frozen C1–C8 contracts (verified against master.md contracts text; e.g. RPC result keys ok/records/head/broken_at/reason, anchor JSONL 3-key format, `--verify` exit semantics).

---

## PART 2 — old-era stale-tracking class (27 trees)

Verdicts; every claim is a grep hit at HEAD (file:line). Package AGENTS.md / docs/workflows citations treated as as-built landing evidence.

| Tree | Verdict | Distinctive artifact checked | Missing piece (if REAL-DEBT) |
|---|---|---|---|
| tamper-evident-audit-log | CLOSED-AS-LANDED | all of leaf 01–03: `internal/auditlog` pkg, chain hook, AnchorJob, RPC+CLI verify, docs, AGENTS.md row (Part 1) | — (doc tracking rows only) |
| 20260916-async-turn-migration | CLOSED-AS-LANDED | `chat.submit` → internal/rpc/chat_submit.go; `TurnRegistry` → internal/agent/turn_registry.go:49 reaper; `sync_chat_enabled` default false → internal/config/schema.go:4064; cited internal/agent/AGENTS.md:14–16 | — (bench leaf migrated to meept-bench repo; master table stale) |
| 20260921-output-filters | CLOSED-AS-LANDED | `OutputFilter` → internal/validator/filter.go:89; `NewFilterChain` :139; `FilterRetryCount` → internal/agent/tactical_filter_retry_test.go:64; internal/agent/AGENTS.md frozen pipeline-order section | — |
| 20260723-panic-replacement | CLOSED-AS-LANDED | zero `panic(` in the 5 targeted files (bus.go, agent/loop.go, mcp/server.go, hashline_parser.go, session.go); remaining internal/ panics are deliberate init-time guards | — |
| effect-idempotency | CLOSED-AS-LANDED | `internal/effects` pkg (`EffectKey` key.go:20, `ReconcilePending` ledger_sqlite.go:289); `effects_ledger` wired internal/daemon/components.go:3519; CLI `effects list/reconcile` cmd/meept/effects.go; root AGENTS.md Effects row | — |
| quota-reset-resilience | CLOSED-AS-LANDED | `QuotaResetError` internal/llm/errors_quota.go:18; `StateQuotaWait` internal/agent/agent_state.go:79; `QuotaResumeWatcher` quota_resume.go:181; internal/llm/AGENTS.md "Quota errors are not failures" section | — |
| quickplan-mode | CLOSED-AS-LANDED | `IntentQuickPlan` internal/agent/intent.go:24; `"quick_plan"` dispatcher.go:2210; `QuickPlanCuePattern` quickplan_cue.go:17; docs/workflows/classification-architecture.md:21–40 | — |
| classifier-outcome-loop | CLOSED-AS-LANDED | dispatch_log schema internal/metrics/store.go:502–518; salted hash internal/metrics/hash.go; margin capture embedding_prefilter.go:46; harvest tools/classifier-eval/harvest_outcomes.py ("leaf 04") | — |
| chat-dispatch-ux | CLOSED-AS-LANDED | `resolveStepWorkingDir` internal/daemon/components.go:11581; `applyReplyGuardWithFallback` internal/agent/handler.go:1736; `StripPromptScaffolding` scaffolding_strip.go:18; internal/agent/AGENTS.md opening section cites the plan | — |
| 20261008-goal-completion | CLOSED-AS-LANDED | `GoalSpec` internal/employee/goal_spec.go:18; `CreateGoal` manager.go:2692; 4 surfaces (CLI agents_cmd.go:1571, RPC handler.go:161, HTTP api_handlers.go:398, hire `goals:` handler.go:350); e2e/suites/goal-completion | — (master F1–F3 rows stale; follow-ups aabaf853d et al. landed) |
| 20261004-agent-routing | CLOSED-AS-LANDED | `WakeWaiter`/`WakeNotifier` internal/queue+worker; `AgentParkedOrCooling` tactical.go:417; `RoutingTelemetry` routing_telemetry.go:16; topics in docs/generated/bus-topology.md:156–158 | — |
| plan-compiler | CLOSED-AS-LANDED | `CompileSealed`/`CompiledPlan` internal/plan/compiler.go:23,71; `plan.seal` RPC internal/rpc/plan_seal.go:93; `plans.plan_compiler_enabled` default false → config test + AGENTS.md:93 | — |
| claim-temporal-validity | CLOSED-AS-LANDED | `Claim.ObservedAt/ValidFrom/ValidTo` internal/memory/epistemic.go:96–105; `claimInForce` :158; tool `list_expired_claims` retain_typed.go:170; CLI `meept memory expired` cmd/meept/memory.go:600 | — |
| phase-frontier-parallel | CLOSED-AS-LANDED (flag resolved) | `computePhaseFrontier` phase_frontier.go:43; `advancePhasesFrontier` orchestrator_frontier.go:32; `plans.parallel_phases` default false schema.go:742 + AGENTS.md:92 | — **flag**: `plan.phase_completed` is CONFIRMED ABSENT from internal/, cmd/, pkg/, and bus-topology.md — but deliberately: removed as a dead event (zero subscribers) by the 20261109-statemachine-remediation tree (docs/workflows/agent-orchestration.md:93); live topic is `plan.phase_state` (internal/plan/manager.go:2065…). The plan doc's reference to it is a stale citation, not missing work. |
| 20260829-harness-eval | CLOSED-AS-LANDED | `internal/eval` pkg: `PassK` passk.go:9, `NewRun` record_new.go:7, `HarnessHash` harnesshash.go:12; `eval.run/show/list` internal/daemon/eval_rpc.go:26; `ErrTrustedRoot` selfimprove/applier.go:29 | — |
| 20260824-unified-theming | CLOSED-AS-LANDED | `theme/tokens.json5` go:embed theme/embed.go:10; Go `Palette`/`SetPalette` internal/tui/palette.go:18,142; Flutter `AppPalette` ui/flutter_ui/lib/theme/app_palette.dart:10; docs/configuration/theming.md | — |
| 20260723-memorystore-compaction | CLOSED-AS-LANDED | `NavigateToBranch` session.go:1152; `InsertCompaction` :1304; `ReparentAfterCompaction` :1351 (+ SQLiteStore parity) | — |
| 20260723-dispatcher-stop-wiring | CLOSED-AS-LANDED | `c.Dispatcher.Stop()` in daemon shutdown internal/daemon/components.go:8164 | — |
| 20260723-config-extraction | CLOSED-AS-LANDED | `SessionConfig.SQLiteBusyTimeoutMs/SummaryPromptTruncationLimit` schema.go:1043,1048 (wired components.go:3355, summarizer.go:29); `EmbeddingConfig` schema.go:2351; `WithTLSMinVersion` transport/http_client.go:70 | — |
| 2026-08-26-multiuser-access | CLOSED-AS-LANDED | `MergeForeign` internal/auth/store.go; `IdentityFromContext` comm/http/acp_status.go:133; `MultiUserConfig` schema.go:124; CLI `meept users` users_cmd.go:99; `make test-multiuser` target; internal/kanban/AGENTS.md:64 cites it | — |
| 2026-08-25-oauth-providers | CLOSED-AS-LANDED | `FlowDeviceCodex`/`FlowPKCEPaste` auth/providers.go:19–24; `StartCodexDeviceFlow` codex_flow.go:61; `NewCodexClient` llm/codex.go:250; CLI oauth.go:103; docs/workflows/auth.md:39–59 | — |
| 20260906-tokscale-ingest | CLOSED-AS-LANDED | `ReasoningTokens`/`CacheCreationTokens` llm/models.go:173–174; `llm_calls` columns metrics/store.go:268–273 (+migration :471); exempt from purge store.go:51; internal/llm/AGENTS.md:139 cites ledger | — |
| 20260905-dependency-visibility | CLOSED-AS-LANDED | `InstallHint` tools/mcp/manager.go:41; `DaemonPath` daemonpath.go:77; `requires-tools` skill_parser.go:115; `--install-missing` doctor; docs/agents/configuration.md:20–23 | — |
| 20260905-research-audit-tools | CLOSED-AS-LANDED | `NewPDFReadTool` builtin/pdf_read.go:63 (registered components.go:9283); `NewSpreadsheetWriteTool` spreadsheet_write.go:31 (:9292); obscura entry config/mcp_servers.json5:331 | — |
| 2026-09-23-tiered-iteration | CLOSED-AS-LANDED | `EvaluatePlanComplexity` plan_complexity.go:58; tier routing strategic.go:955,1029; `PlanCritiqueFlow` plan_critique_loop.go:500; config schema.go:755,764; docs/workflows/agent-orchestration.md:376–391 | — |
| 2026-08-30-model-alias-enhancements | CLOSED-AS-LANDED | `DefaultModel`/`BalancedStickyRequests` providers.go:208–209; `StickyPins` models.go:522 + `RevertAt` :526; resolution resolver.go:735, default reversion :825 | — |
| **2026-09-29-coverage-completion** | **REAL-DEBT** | Landed: `SetEvolverSink` fallback plan_service.go:17–31; TUI e2e phases 1–3 e2e/suites/tui-flows/; the 7 originally-named gosec findings verified clean | **Branch 01 "lint-zero/gosec-zero" gate is NOT met at HEAD**: live `golangci-lint run ./...` = 146 issues; `gosec -include=G115,G123 ./internal/...` = 85 findings (post-2026-09-29 code in internal/voice, internal/voicechild, internal/signalleg). Branch 01 leaves 01+03 tracking still `pending` in 01-lint-and-sink-fallback/orchestrator.md. Debt = re-baseline or close out the zero-finding gate against later-landed code. |
| 2026-08-29-wikiskill-skill-state | CLOSED-AS-LANDED | `SkillStateRuntime` agent/skill_state.go:423 (GBNF grammar :337); RunWithSkill hook loop.go:4938; `NewWikiStore` selfimprove/wiki.go:56; wiring components_wiki.go:108–111; AGENTS.md:92 `skills.state` default false | — |

**Tally: 26 CLOSED-AS-LANDED, 1 REAL-DEBT** (2026-09-29-coverage-completion, branch-01 lint/gosec gate). Two sub-findings worth noting: (a) the `plan.phase_completed` suspicion was correct — the event is absent — but it was deliberate dead-event removal with `plan.phase_state` as the replacement, so phase-frontier-parallel is not debt; (b) async-turn and goal-completion masters keep PENDING rows while their artifacts are AGENTS.md-cited — pure doc staleness.

---

## Recommended follow-ups

1. Update `docs/plans/tamper-evident-audit-log/master.md` tracking rows → COMPLETE (bookkeeping leaf above).
2. Sweep stale PENDING rows in the async-turn-migration and goal-completion masters (same bookkeeping class).
3. Open a re-baseline leaf (or explicit waiver) for coverage-completion branch 01: either close out the 146 golangci / 85 gosec findings in voice/voicechild/signalleg, or re-baseline the gate to a per-package allowlist with a ratchet — the current master rows can never go green without one.
