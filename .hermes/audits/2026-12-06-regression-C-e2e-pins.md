# Regression audit — Subsystem C (e2e suites/harness/docs-gates) + campaign-wide PIN-INTEGRITY audit

Date: 2026-12-06 · Auditor: regression-C (read-only) · Tree: /Users/caimlas/git/meept @ main `3fb94a1b9`
Scope: Part 1 = full diffs of 7 commits; Part 2 = pin-integrity ledger over the whole fixer campaign.
Rules honored: nothing fixed, no tree writes (all scratch output under /tmp).

---

## Part 1 — Commit-by-commit regression findings

### ed6a92bad — #221 retire the agents.create daemon-restart dance

Verified: helpers (`stopDaemon`/`bootDaemon`/`restartDaemon`, `restartResumeDaemon`/`bootResumeDaemon`) and all call sites deleted from goals-plans, goal-completion (+helpers_test.go), escalation-resume; replacement pin `e2e/suites/goal-round-restart-pin/restart_dance_pin_test.go` present and **green at HEAD (run: 0.251s)**. The product claim checks out: hire-time registration is real and wired — `internal/daemon/goal_loop_hire.go` `wireGoalLoopHireRegistration` is called from `internal/daemon/components.go:7678`, `EmployeeManager.SetGoalLoopRegistrar` fires `registerGoalLoopBestEffort` at the hire-commit point (`internal/employee/manager.go:1784`), so a runtime hire reaches the GoalLoop path on the original boot process.

**(a) Hidden-ordering findings:**

- **LOW** — No goal-round suite relies on restart-established state: the removed restarts existed solely for GoalLoop registration (pre-#182). The one ordering change is goal-completion-04, which previously *pre-hired before boot* ("both employees must exist before boot"); it now hires at runtime. Deferred rounds that previously ran in a fresh process now run in-process against the scripted LLM queues — the commit claims `-count=1` green re-runs for all three suites (78.7s / 63.7s / 64.2s); I did not re-run the full suites (long e2e), `go vet -tags e2e` passes on all four files.
- **LOW** — Out-of-scope restarts are correctly retained and all have documented non-registration reasons (task-queue: completed-task persistence, `task_queue_test.go:336`; execution-observability, scheduler, state-restart as named in the commit). `task-queue` still carries its own `restartDaemon/bootDaemon/stopDaemon` copy — fine per the pin's scope list, but see next.
- **MED** — **The pin is a name-grep with an alias blind spot.** `TestGoalRoundSuites_CarryNoRegistrationRestartDance` greps exactly five helper names (`restartDaemon, bootDaemon, stopDaemon, restartResumeDaemon, bootResumeDaemon`) in exactly four files. A reintroduced dance under any other name (e.g. `rebootDaemon`, or a harness-level restart API) escapes it, and so does a restart placed in a *fifth* file not in the watched list. Failure mode of a regression is mechanical (a restart-for-registration reappearing would most likely reuse the known names), so acceptable — but the ledger records it as name-keyed, not semantics-keyed.

### 576174899 — #229 e2e refusal suite cases + WithModelsHook

**(c) WithModelsHook composition — verified, claim holds.**

- `WithModelsHook` (e2e/harness/daemon.go:163) only sets `startConfig.modelsHook`; its sole consumer is `writeConfigs` (daemon.go:440-442): the models.json5 template is built by `fmt.Sprintf`, then `if sc.modelsHook != nil { models = sc.modelsHook(models) }`, then written. With a nil hook the write input is untouched — **byte-identical by construction (code-read verified)**. No existing StartOption touches the models template, so there is nothing to compose against; `WithConfigOverlay`/`WithPreBootHook`/`WithExtraEnv` operate on meept.json5/env only. refusal-03 composes `WithConfigOverlay` + `WithModelsHook` in one `Start` — compiles (`go vet -tags e2e` green).
- Caveat (LOW): "nil = byte-identical" is verified by inspection only; no test pins the un-hooked template bytes. Trivial branch; acceptable.
- `TestFakeLLMDefaultScriptShapeUnchanged` is a genuine consequence pin (wire-byte envelope identity for unscripted chat + executor shapes, plus scripted-shape-does-not-leak) — **green at HEAD (run)**.

### d1e98e21d — #232 normalizeView clock freeze

**(b) Does the freeze catch non-volatile fields?**

- The two frozen shapes are `uptime:[^\n]*` (whole-line) and a digit-bounded `HH:MM(:SS)` scanner. At HEAD the volatile producers are exactly: sidebar uptime line (`internal/tui/sidebar.go:1248-1251`, label+value only — consuming the whole line is exact) and `command_handler.go:721`'s `%dh %dm %ds` status line.
- **LOW** — The clock pattern and the uptime rule also fire inside *transcript* content (chat timestamps, any "uptime:"-prefixed user/agent text). A state leak whose delta lives inside an uptime-shaped or clock-shaped line in the transcript would be masked. This is structurally indistinguishable from genuine volatile fields at the string level; the anti-overreach pin covers content and non-volatile numeric diffs but cannot cover a leak *shaped like a clock*. Accepted risk; documented here so the ledger says so.
- **LOW** — `TestNormalizeViewCannotMaskRealLeaks` proves content-diff and `tokens: 42/43` numeric-diff survival; it does not (and cannot) prove survival of a clock-shaped leak. The weakening is bounded to the two volatile shapes.
- All three pins exist and are **green at HEAD (run with `-tags e2e`)**.

### e11f92d42 — #233 barge-in condition wait

Correct standing-class fix: fixed 150ms sleep → deadline-bounded `awaitCallEvent` on the `voice_play` telemetry row (the say choke, emitted only on successful send); post-clear count-then-assert → poll-until-non-zero (15s bound). Assertions unchanged, no production code. The `//lint:ignore U1000` pins on the unused helper pair are present. **LOW**: none — this is the correct pattern; `go vet -tags e2e` green on the suite.

### 8cd26dbe0 — #233 relay notification wait

`waitForRequested` polls `len(requested)` under the stub mutex, deadline-bounded — closes the documented emit-then-notify ordering (relay.go emits the session event before Notify fanout). Cap assertion untouched. Test-only. **LOW**: none. `TestSession_HumanRelayOptionsCapped` green at HEAD (run).

### aaef02f6f — #220 app.go cmd scheduling

**(d) All a.chat.Update sites scheduled-or-commented — verified at HEAD.**

- Grep at HEAD: 26 `a.chat.Update(` sites in app.go. Every one is `cmd := …`, `return a, a.chat.Update(…)`, or `if cmd := …; cmd != nil { schedule }`. **Zero bare discards.** The three fixed sites (llm.tokens.used:1766, conversation.reset:1778, ThreadListChangedMsg:2810) each carry the `#220:` rationale comment; the ThreadListChangedMsg site's comment accurately reflects chat.go's current bare-`return nil` branch.
- `a.chat.UpdateQueueStatus(status)` (app.go:2050) is a different method and correctly outside the pin: the pin's scanner requires the literal `a.chat.Update(`, which `UpdateQueueStatus(` does not match — no false positive, and the pin ran green.
- **The grep pin runs in CI twice over**: `internal/tui/chat_update_cmd_discard_pin_test.go` is a plain (non-tagged) package test → executed by `go test -short -count=1 -p 2 ./...` (ci.yml:214) and by any `make test`. It also self-guards blindness (`len(sites)==0 → Fatal`).
- The #221 restart pin is `//go:build e2e` → compiled/run by `make e2e-fast` (`go test -tags e2e ./e2e/... -p 2`), which **is** a CI step (ci.yml:314 and code-quality.yml:321). Answer to "(which target compiles it)": `make e2e-fast` / `ci.yml` "e2e-fast" job.

### 47dc8f3d5 + 412f79a61 — #219 docs gate + deterministic regen

The gate code path is real and wired end to end: `make docs-check` → `magefiles/docs.go DocsCheck` → gomarkdoc `--check` over docs/reference/generated/* **plus** `checkLLMReadmeFull` (scratch regen via `go run ./cmd/llmdoc` + `bytes.Equal` against the committed artifact, artifact never rewritten); Makefile docs-check target; `.github/workflows/code-quality.yml` "generated-artifacts" job runs `make docs-check` (line 114). The timestamp removal in 412f79a61 makes the byte-compare possible (verified: `cmd/llmdoc` regen is now deterministic — output has no wall-clock line).

**HIGH — the #219 gate is RED at HEAD.** Commit `4975cb34a` (#230) added `docs/configuration/ml-dsa-cert-tracking.md` but did **not** regenerate `docs/generated/llms-readme-full.txt` (nor the gomarkdoc pages). Verified live: a fresh `go run ./cmd/llmdoc -docs docs -output /tmp/llmregen.txt` differs from the committed artifact by the entire missing ML-DSA section (line 60 TOC entry + lines 14082-14124), and `make docs-check` at HEAD **fails** (currently at the gomarkdoc stage: "output does not match current files … generated docs are stale"). Consequences:

- The tree's own hard gate is broken at HEAD — the next CI `generated-artifacts` run goes red, and every subsequent docs-touching commit lands on a red baseline.
- Silver lining: this is live proof the gate has teeth (the #219 "gate-failure demo" is no longer described-only — I reproduced an actual failure, on unrelated drift). The gate code path is confirmed present, wired, and failing closed.
- Fix (for a fixer, not this audit): regenerate `docs/generated/llms-readme-full.txt` + gomarkdoc pages (`make docs-generate`) and commit.

### Part 1 severity summary

| Sev | Finding |
|-----|---------|
| HIGH | #219 docs-check gate RED at HEAD: #230's new doc never regenerated `llms-readme-full.txt`/gomarkdoc pages; `make docs-check` fails live |
| MED | #221 restart pin is name-keyed over 4 files; a renamed/ relocated dance escapes it |
| LOW | normalizeView freeze also masks leaks shaped as uptime/clock lines (structurally indistinguishable; pins document the boundary) |
| LOW | #221 removal changes goal-completion-04 ordering from pre-boot hires to runtime hires (product path proven wired; suites claim green re-runs, not re-run here) |
| LOW | WithModelsHook "nil = byte-identical" verified by inspection only, no template-byte pin |

---

## Part 2 — Campaign-wide PIN-INTEGRITY ledger

Verification method: every named pin grepped at HEAD, its **assertions read** (not just its existence), and — where the suite is fast and hermetic — **executed locally** (all green). "Non-vacuity" distinguishes: RUN (I executed it at HEAD), RUN-GREEN (executed, passed; red-shape argued in comment/audit doc), DESCRIBED-ONLY (non-vacuity argued in comments/audit docs, failure mode mechanical; not re-executed here), or e2e (compile/vet only; suite too long for this audit).

| Issue | Pin | Exists | Asserts the consequence | Evidence |
|-------|-----|--------|------------------------|----------|
| #227 | `TestAmendDeliversConstitutionToLiveLoop` (+ `TestApprovePlanDeliversConstitutionToLiveLoop`, nil-safety pin) internal/employee/amend_live_loop_pins_test.go | YES | YES — live loop version 1→2 + amended charter after AmendConstitution AND after plan approval; pre-amend state asserted first | RUN-GREEN (employee pkg, 0.8s). Red-proof (disabling delivery fails it) DESCRIBED-ONLY in comment — acceptable: consequence is a direct state read of the live loop, cannot pass if delivery is dead |
| #226 | `TestDrainUsageStores_LandsInFlightRow` + `RespectsCeiling` (client_usage_drain_test.go); daemon twins `TestShutdown_DrainRunsBeforeMetricsStoreClose` etc.; counter pins `TestRecordLLMCall_InsertFailureCounter` / `_SuccessDoesNotBump` (metrics) | YES (all) | YES — deterministic stall harness (held SQLite conn): drain must WAIT while insert stalled, row must land after release; ceiling respected; swallowed-insert bumps expvar counter, success doesn't | RUN-GREEN (llm 3.4s, daemon 1.2s, metrics 0.5s). Red-shape (revert WaitGroup → fails at wait assertion) argued mechanically; the stall fixture makes vacuity structurally impossible |
| #225 | `TestSQLiteThreadStore_RecencySubSecondListOrder` (+ `TestSQLiteStore_RecencyCrossFormatOrdering`) internal/session/thread_store_recency_test.go | YES | YES — two threads inside one wall second in REVERSE desired order must list newest-first via real writer; UpdateThread bump reorders; raw column must be fixed-width (30 chars); sub-second precision preserved on parse | RUN-GREEN (1.0s) |
| #224 | Seven store pin files: park (agent), audit + message (employee), gatecapture, change-journal (tools/builtin), callstore (voice), decision_log (security, DDL variant) — each with FixedWidth + SameSecondCollision + LegacyPadding tests; plus goal_timeformat_pin_test.go (employee_goals, later D-03 finding) | YES (7/7 + goal pin) | YES — every file asserts collision ordering through the REAL store open/list path, legacy-row padding idempotency, and fixed-width writer shape. Goal pin explicitly notes the pre-fix "#224 no-lexical-consumer" justification was wrong for employee_goals | RUN-GREEN (all six packages; 0.3–1.5s each) |
| #223 | issue223_notification_relay_test.go (4 pins) | YES | YES — card must carry the actionable user sentence AND must NOT leak the raw machine verdict (`est_input=90000`, `resets_at=`); sentinel verdict survives truncation byte-intact; ordinary prose still truncates at 400 | RUN-GREEN (agent pkg). These are consequence pins through the real handler funnel, not mirror-guards |
| #222 | token_cache_l2_metadata_test.go (6 pins incl. L2 mid-second expiry + legacy padding) | YES | YES — Put→Get round-trip restores ToolCalls AND tier Metadata (equality asserted), coordinator L1-eviction hit restores, public Response JSON omits metadata (shape unchanged), wire carries it | RUN-GREEN (0.5s) |
| #216 | runtime_manager_216_orfold_test.go (OR-fold 4-row table + WARN), runtime_manager_216_attribution_internal_test.go (owner-provider attribution, anti-sorted-order), b04 restart-fold + f2 sweep-fold pins | YES (all) | YES — table covers both conflict directions, both-false (no stop/no warn), both-true; attribution pin constructs zzz-owner-first vs aaa-later so sorted order WOULD fail | RUN-GREEN (3.4s batch) |
| #212 | stt_rumble_dialhang_test.go `TestRumbleHungDialCannotDeafenSilently`; file_mode_transcript_212_test.go pins A/B | YES | YES — blocking dialer never completes; transcript stream must close within attempts×timeout bound with EXACTLY N dial attempts; file-mode transcript flows through mid-feed attach, identical cascade control | RUN-GREEN (providers 1.2s, voicechild 2.6s). Red shape (wedged run goroutine) mechanically argued |
| #236 | `TestMaskRewriteFiresOncePerFence` + `TestMaskIdempotentNoNesting` + `TestMaskLegacyCarryRestoresMaskedBytes` | YES | YES — decision-count discriminator (decisions ≤ distinct fences; byte-stability alone would be vacuous under deterministic rewrite, and the pin says so); no-nesting under differing estimates; legacy carry restores by fence start key | RUN-GREEN (1.6s). The non-vacuity witness (decision counter) is IN the test, not described-only |
| #237 | ambient_noise_test.go (e2e negative-noise pin + fake-serves-parseable-array), fakellm_ambient_pin_test.go, ambient_fake_reply_pin_test.go, distill_noarray_pin_test.go (2) | YES (all) | YES — daemon log must NOT contain pre-fix noise strings; fake ambient reply parses through the REAL production parser; no-array path logs DEBUG-only, no retry, marker advances | Harness pin RUN-GREEN; distill/memory pins RUN-GREEN (0.6s); e2e suite compile/vet only (DESCRIBED-ONLY non-vacuity: negative log assertion is mechanical) |
| #172 | handler_issue172_relay_idempotency_test.go (4 pins) | YES | YES — duplicate task.completed and completed/failed race each publish EXACTLY ONE turn.terminal; acked parked terminal does not block the real relay; different turns relay independently | RUN-GREEN (agent pkg batch) |
| #234 | review_evidence_gate_issue234_test.go (2 pins) | YES | YES — revision lane with successful file_write passes review with its OWN evidence ledger (original stays rejected); zero-ops-in-both-lanes revision still terminally rejected with production copy ("even after a retry") — over-weakening guard | RUN-GREEN (agent pkg). Red-proof cites .hermes/audits/2026-12-05-fix-234-review-ledger.md — DESCRIBED-ONLY but the pins' two-sided assertions are self-protecting |
| #230 | tls_floor_pin_test.go (floor at TLS1.3 both directions, MLKEM-first, default server config), cache_migration_wiring_test.go (boot-wired + failure-doesn't-fail-boot), dataverse_sha256_pin_test.go (SHA-256 checksums, legacy MD5 loads but is no longer produced) | YES (all) | YES — Min/MaxVersion asserted against 5 configured inputs incl. explicit TLS1.2; MD5 production asserted absent | RUN-GREEN (comm/http 0.7s, daemon 1.2s, learning 0.3s) |
| #229 | refusal_detection_test.go refusal-03/04 + `TestFakeLLMDefaultScriptShapeUnchanged` + refusal_test.go seam docs; daemon/llm unit twins (client/anthropic streaming refusal-body tests, registry_refusal_slot_wiring_test.go) | YES (all) | YES — refusal-03 asserts disclosure string + fallback-hop log + llm_calls error row (ledger, F12); refusal-04 asserts `source=error_body` classification in daemon log; default-shape pin asserts wire-byte envelope + no script leakage | Default-shape pin RUN-GREEN; refusal-03/04 are daemon e2e — vet/compile only here (DESCRIBED-ONLY: commit reports -count=1 green; failure modes mechanical). Unit twins present |
| #221 | restart_dance_pin_test.go | YES | PARTIAL — asserts absence of the five dance helper names in four files; name-keyed, four-file scope (see MED above) | RUN-GREEN (0.25s) |
| #219 | Gate-failure pin: manual demo, no test | n/a (by design) | Gate code path CONFIRMED: magefiles/docs.go checkLLMReadmeFull (scratch regen + bytes.Equal), Makefile docs-check, code-quality.yml:114 CI step | **Gate verified failing live at HEAD** (HIGH above) — the strongest non-vacuity evidence in the campaign, obtained incidentally |
| #232 | normalize_view_test.go (3 pins) | YES | YES for anti-leak power (`CannotMaskRealLeaks`: content + non-volatile numeric diffs survive); the two normalize-equal pins assert the decided volatile semantics | RUN-GREEN (-tags e2e, 0.8s). Residual: clock-shaped leak unprovable (LOW above) |
| #233 | wait helpers: `awaitCallEvent` (voice-bargein), `waitForRequested` (acp) | YES | YES — both wait FOR the condition under a deadline instead of count-then-assert; surrounding byte-exact assertions untouched | acp twin RUN-GREEN (1.2s); voice-bargein vet/compile only (e2e daemon rig) |

### Flagged items (required by the task)

- **Absent pins:** NONE. Every pin named in the fixer reports exists at HEAD.
- **Mirror-guards (pins asserting only the fix's own artifact):** NONE found. Closest calls, cleared on read: #232's two normalize-equal pins assert decided semantics, and the third pin asserts the *consequence* (leak power preserved); #224's FixedWidth tests assert writer shape but every store file ALSO asserts end-to-end collision ordering + legacy repair through the real store path.
- **DESCRIBED-ONLY non-vacuity** (acceptable per the brief; recorded here so the ledger says so):
  - #227 red-proof (comment-argued; consequence is a direct live-loop state read, mechanically non-vacuous)
  - #234 red-proof (cites a prior audit run; two-sided pins self-protect)
  - #212 dial-hang red shape (blocking-dialer shape makes the pre-fix wedge structural)
  - refusal-03/04, ambient-noise e2e, voice-bargein (daemon-rig e2e suites not re-run in this audit; compile/vet clean; commit-reported green)
  - #221 pin vs renamed-helper regression (alias blind spot, MED)
- **Bonus:** the #219 gate's own failure demo was reproduced for real at HEAD (on #230's drift), upgrading it from described-only to observed.

---

## Files read (primary evidence)

- Commits (full diffs): ed6a92bad, 576174899, d1e98e21d, e11f92d42, 8cd26dbe0, aaef02f6f, 47dc8f3d5, 412f79a61; stat/inspect of 4975cb34a (#230, for the HIGH finding)
- e2e/harness/daemon.go (StartOption seam, writeConfigs), fakellm_default_shape_pin_test.go, fakellm_ambient_pin_test.go
- e2e/suites/: goal-round-restart-pin/restart_dance_pin_test.go, goals-plans, goal-completion (+helpers), escalation-resume (via diff), refusal/refusal_detection_test.go + refusal_test.go, tui-flows/normalize_view_test.go + tui_flows_test.go (diff + HEAD), voice-bargein/partial_bargein_test.go (diff), context-engineering/ambient_noise_test.go, task-queue/task_queue_test.go (restart-reason spot check)
- internal/tui/app.go (26 Update sites), chat_update_cmd_discard_pin_test.go, models/chat.go (ThreadListChangedMsg), sidebar.go (uptime producer), command_handler.go
- internal/employee/amend_live_loop_pins_test.go, manager.go (delivery + registrar seams), audit/message/goal pin files
- internal/llm/client_usage_drain_test.go, token_cache_l2_metadata_test.go, runtime_manager_216_* tests, AGENTS.md (context)
- internal/agent/issue223_notification_relay_test.go, relay_error_1126.go, loop_masking_236_test.go, handler_issue172_relay_idempotency_test.go, review_evidence_gate_issue234_test.go, AGENTS.md (context)
- internal/session/thread_store_recency_test.go + AGENTS.md; internal/voicechild/providers/stt_rumble_dialhang_test.go, file_mode_transcript_212_test.go; internal/memory/distill_noarray_pin_test.go; internal/acp/session_test.go (diff); internal/comm/http/tls_floor_pin_test.go + security.go; internal/daemon/{cache_migration_wiring,registry_refusal_slot_wiring,daemon_usage_drain,goal_loop_hire}.go + components.go:7678; internal/metrics/llm_call_insert_failure_counter_test.go; internal/learning/dataverse_sha256_pin_test.go; internal/gatecapture, internal/voice, internal/security, internal/tools/builtin, internal/project pin files (headers + assertions)
- magefiles/docs.go, Makefile (docs-check/e2e-fast targets), cmd/llmdoc/main.go (diff), .github/workflows/{ci,code-quality}.yml, docs/generated/llms-readme-full.txt (+ live regen compare)

## Commits diffed

ed6a92bad, 576174899, d1e98e21d, e11f92d42, 8cd26dbe0, aaef02f6f, 47dc8f3d5, 412f79a61 (all in full), 4975cb34a (stat + doc-file inspection, HIGH root cause).

## Not read / not executed

- Full goal-round e2e suite re-runs (goals-plans, goal-completion, escalation-resume: ~70s each) — relied on commit-reported `-count=1` green + `go vet -tags e2e`
- refusal-03/04, ambient-noise, voice-bargein daemon-rig e2e bodies executed (vet/compile only)
- internal/llm/AGENTS.md and internal/voice/AGENTS.md full bodies (context-loaded, middle truncated by tooling); refusal per-agent precedence comment in refusal_test.go only skimmed
- runtime-hang, session-affinity, dynamic-tools and other suites carrying exec/restart primitives (out of #221 scope; listed only via grep)
