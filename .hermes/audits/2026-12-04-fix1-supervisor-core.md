# FIXER 1 — supervisor core (bughunt 2026-12-04, agent/employee)

Branch: **main** (shared tree, sibling sessions live). Head at finish: f255e59c0.

## Findings → commits

| Finding | Disposition | Commit | Key files |
|---|---|---|---|
| H1 one_hop arms a fallback pin no retry consumes | **FIXED — preferred branch (served retry)** | cf5d4de97 + f255e59c0 | supervisor_actions.go, supervisor_hook.go, supervisor_policy_gate_test.go, supervisor_onehop_served_test.go, e2e S1/S3 |
| M1 hook pre-bumps stream epoch before acceptance | **FIXED** | cf5d4de97 | supervisor_hook.go (pre-bump now sanitize-only; executor bumps post-serve) |
| M2 sanitize "same" escapes timeout budget | **FIXED** | cf5d4de97 | supervisor_actions.go (both "same" dials bounded by timeout_ms) |
| L2 runSupervisorJudge nil deref | **REFUTED at HEAD** (see below) | — | — |
| L5 boot-pass vs runtime-hire TOCTOU | **FIXED** | c54edca3c | employee/manager.go, daemon/goal_loop_hire.go |
| L6 budget spends unit before no-dial skips | **FIXED** | cf5d4de97 | supervisor_hook.go (refund on posture/resolve) |

## H1 — branch decision: PREFERRED (served retry), not conservative

Re-dispatch from the completion hook was verified structurally safe:

- **No re-entry needed.** `runSupervisorHook` sits at reply assembly (loop.go ~4916) BEFORE history append (`conv.AddAssistantMessage`, ~5102), reflection, learning capture, persistence, and the caller's response. A single bounded `client.Chat` inside the executor replaces the reply value in-place — no reasoning-cycle re-entry required.
- **Faithful final-call shape.** The per-turn conversation handle (`turnConversationHandle()`, armed at loop.go ~4602 for every turn) supplies the same windowed messages the turn's final call used (`GetWindowedMessages`); bare-prompt fallback only for direct gate callers.
- **Bounded.** The dial carries `context.WithTimeout(ctx, supervisorConfigTimeout())` — the same fail-open ceiling as judge/sanitize.
- **Voice semantics preserved.** One `streamAttemptEpoch.Add(1)` post-serve (accumulator/preview reset) plus `voiceDeltaRetractStreamed()` (the H14c retraction shape).
- **Escalation honesty.** `agent.model_escalated` (frozen key set + additive `supervisor_category`) publishes only AFTER the dial returned a non-empty completion; the persistent hop unit (`refusalFallbackHops`, cap 2) is consumed only on a served call. The pin + served-disclosure marker arm post-serve and ride the existing fresh-turn teardown (`clearRefusalFreshTurnState` / loop.go:6081 / 4336-4342) — which is now CORRECT behavior (the pin's turn is over), not a defect.
- One-hop give-up rules (override==resolved, serving==resolved, hops>=2) mirror handleRefusal and degrade to disclose without touching armed state.

## Pins + red-proof evidence (all run at HEAD, -count=1)

| Pin | Red proof (disable the fix → observed) |
|---|---|
| TestSupervisorOneHopServesRetry (full hook path: served text + disclosure + 1 event + 1 hop + epoch==+1) | Revert supervisor_actions.go to HEAD → FAIL (reply byte-identical, event lied, no dial) |
| TestSupervisorOneHopDegradedDialSpendsNothing (dead endpoint: hop==0, override=="", epoch unmoved, 0 events) | Same revert → FAIL (old shape armed pin + hop +1 before any dial) |
| TestSupervisorOneHopDialBoundedByTimeout (stalled fallback loses at 80ms ceiling) | Same revert → FAIL |
| TestSupervisorSanitizeSameTargetBoundedByTimeout (fast sanitizer + stalled serving target) | Surgical revert of the two "same"-target dials to raw ctx → FAIL with `5.005s is not less than 1.2s` AND the stalled endpoint's late text SHIPPED (`"served-after-stall" does not contain "[supervisor: partial_boundary]"`) — the exact defect, twice over |
| TestSupervisorBudgetPostureSkipRefunds + TestSupervisorBudgetRefundShape (L6) | Remove refund call → `L6: ... must spend NO budget unit (exact ==0; the pre-fix shape spent 1)` FAIL |
| M1 (composed epoch path) | Restore hook pre-bump for one_hop → TestSupervisorOneHopServesRetry FAIL (epoch +2) |
| TestRegisterGoalLoopIfAbsent_LoserDoesNotStomp + _ConcurrentSingleWinner (8 racers, exactly 1 winner, registered==winner's struct) | Overwrite-on-conflict revert → both FAIL (`must LOSE, not overwrite`; `FIRST-registered loop stays live`) |

Green side: `go test -count=1 ./internal/agent/ ./internal/employee/ ./internal/daemon/` all ok (106s/36s/105s, -p default); `go test -tags e2e ./e2e/suites/refusal-supervisor/` ok (1.8s, all S1–S9); gofmt clean; `go vet` clean. Full agent suite excludes sibling-owned untracked `voice_delta_killpath_test.go` (its two tests hang/FAIL at HEAD independent of this wave — see below).

## Refuted findings

**L2 — runSupervisorJudge derefs l.supervisor without nil check: REFUTED at HEAD.**
- `l.supervisor` can never be nil when `runSupervisorJudge` reads it: both production callers guard first — `runSupervisorHook` (supervisor_hook.go:305) and `runSupervisorResultCheck` (supervisor_resultcheck.go:110) both call `supervisorConfig()` and return on `!armed`; `supervisorConfig()` (supervisor_judge.go:134-141) nil-checks the slot. No test calls `runSupervisorJudge` directly (grep). The slot is also never set back to nil (`grep "supervisor = nil"` → 0 production hits), and the daemon now arms unconditionally (loop.go:11390 area, gh #231).
- The deref at supervisor_judge.go:277-279 is therefore unreachable today. The audit's own text says as much ("currently unreachable because both callers guard"). A one-line `if l.supervisor == nil` would be defense-in-depth, but per the fix-wave rules a refuted finding gets no edit. Note: `supervisor_judge.go` also carried a sibling's staged M3 work during this wave, so any edit there needed extra coordination anyway.

## Proposed-but-not-applied loop.go patches (loop.go held by two other fixers)

None required — H1/M1/M2/L6 closed entirely inside supervisor-owned files. Two observations recorded for the loop.go holders:

1. **`TestVoiceDeltaKillPathRetractsStreamedPrefix` / `TestVoiceDeltaRearmAfterKillPathEmitsNoSecondRetract` (untracked sibling files)** hang (7m39s → package timeout) and fail respectively at HEAD+fixes with no supervisor/loop.go change from this wave. They are red-first pins for unlanded voice/loop.go work; whoever owns `voiceDeltaRetractStreamed` wiring should land the production half. My `supervisorOneHop` calls `voiceDeltaRetractStreamed()` (nil-safe, no-op when nothing streamed) — safe under both the landed and unlanded shapes.
2. If the loop.go owners want the one_hop served-retry to also update the persisted **history** assistant message, none is needed: the executor returns the served text through the normal `finalResponse` flow, so history, learning capture, and trace all see the served reply.

## Doc contract

`docs/workflows/refusal-supervisor.md` needed **no edit**: line 164-174 already describes one_hop as delegating to handleRefusal owning the pin/event — under the served semantics the delegation surface changed, so I flagged it here instead: **the doc's one_hop paragraph (lines 164-174) should be updated to say the executor dials the resolved fallback directly, serves its completion with the leaf-04 disclosure line, and publishes the event post-serve.** The conservative-branch doc edit authorization was not needed; the wording update is left to the docs holder since docs/workflows/refusal-supervisor.md was edit-restricted for me except in the conservative branch.

## Incidents

- Mid-wave, a sibling commit advanced HEAD while I held a working `supervisor_actions.go`; my periodic `git show HEAD:file > file` revert for red-proofs then clobbered it. Recovered by re-applying the authored diff (the change text was fully specified in-session); verified post-restore build + all TestSupervisor* green. No foreign work was touched at any point.
- GOWORK: hooks passed without needing `env -u GOWORK`; no --no-verify used on any .go commit.

## Commit list

- cf5d4de97 — fix(supervisor): one_hop SERVES the fallback retry; epoch/hop budget honesty (H1+M1+M2+L6)
- c54edca3c — fix(employee): atomic GoalLoop register-if-absent closes the boot-pass/hire TOCTOU (L5)
- f255e59c0 — test(e2e): refusal-supervisor S1/S3 pin the SERVED one_hop shape (H1)
