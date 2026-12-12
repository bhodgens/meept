# Regression Review R1 — supervisor + agent-lane fix commits (bughunt 2026-12-04)

- Repo: `/Users/caimlas/git/meept` (branch `main`, SHARED tree — read-only review; only this report file written)
- Range: `8fa18cda3..HEAD` (`eadee33ef`)
- Commits in scope: `cf5d4de97`, `f255e59c0`, `c54edca3c`, `43146f44d`, `b2ec596cc`, `1a1c2eefa`, `659e56986`, `4becde0fa`
- Every finding below re-verified at current HEAD.

---

## Findings

### R1-1 — MED — global `retry_budget` tier silently ignored (H2 chain incomplete)
- **File:line:** `internal/agent/supervisor_hook.go:227-234` (reader), `internal/agent/supervisor_hook.go:390` (zero-value default), vs `docs/workflows/refusal-supervisor.md:60-62`, `internal/config/config.go:693-696`
- The H2 fix (43146f44d) wires the per-agent chain end-to-end, but the "inherit the global budget" tier it claims is still broken at HEAD:
  ```go
  func (l *AgentLoop) supervisorRetryBudgetLimit() int {
      ...
      if spec != nil && spec.SupervisorRetryBudget > 0 {
          return spec.SupervisorRetryBudget
      }
      return supervisorCfgDefault.ResolvedRetryBudget()
  ```
  with `var supervisorCfgDefault = config.RefusalSupervisorConfig{}` — the package-level ZERO value, never the loaded meept.json5 block. `ResolvedRetryBudget()` on the zero value is always `DefaultSupervisorRetryBudget` (1). The loop already holds the loaded config in `l.supervisor.cfg` (wired at `internal/daemon/components.go:2856` and `internal/agent/registry.go:1060-1064`), and `supervisorConfigTimeout()` (`supervisor_actions.go:534-539`) proves the correct pattern (it reads `l.supervisorConfig()`).
- **Impact:** a user setting `refusal_supervisor.retry_budget: 5` globally with no per-agent `supervisor_retry_budget` key gets a budget of 1 on every agent. Docs promise the opposite: "per-agent `supervisor_retry_budget` > global `refusal_supervisor.retry_budget` (default 1). `0` = inherit the global budget (A1/D1)". Note `supervisorRetryBudgetLimit()` predates the wave (introduced in `9c0280ff0`), but 43146f44d's commit message claims the budget chain is "fixed end-to-end" and no test in `supervisor_metadata_pin_test.go` covers the global tier, so the drift ships silently. Not a wedged operation (budget 1 is the safe direction), hence MED not HIGH.

### R1-2 — LOW — L6 budget refund keyed on error-message substrings
- **File:line:** `internal/agent/supervisor_hook.go:298-305` (matcher), `supervisor_judge.go:296`, `supervisor_judge.go:332`, `supervisor_judge.go:371` (producers)
- `supervisorJudgeSkipsWithoutDial` decides the refund by `strings.Contains(msg, "(posture)") || strings.Contains(msg, "(resolve)")` against `fmt.Errorf` text. Any rewording of these three error literals silently reverts L6 (posture/resolve turns start spending budget units again on non-dials) with no compile-time signal. The own comment concedes the fragility: "Harmless today only because the hook runs once per turn". A typed WHY (error value carrying a code, or returning the why as a second value from `runSupervisorJudge`) would be refactor-proof. Behavior at HEAD is correct for the current strings (verified: `"(posture)"` produced at `supervisor_judge.go:296`; `"(resolve)"` at `:225-228` via the why field and `:371`).

### R1-3 — LOW — served one_hop logs the stream EPOCH under the `hops_used` key
- **File:line:** `internal/agent/supervisor_actions.go:234-235, 267`
- ```go
  l.streamAttemptEpoch.Add(1)
  epoch := l.streamAttemptEpoch.Load()
  ...
  "hops_used", epoch,
  ```
  The value is the monotonically increasing stream-attempt epoch (any refusal retry bumps it), not `refusalFallbackHops`. External log consumers keying on `hops_used` (the same key `loop_refusal.go:167` uses) read a different quantity depending on which path served the hop. Mirrors a pre-existing convention in `handleRefusal`, so it is consistency-consistent but semantically wrong in both places; downgrade to LOW because the budget decision itself reads `l.refusalFallbackHops` (line 157/183), never the log field.

### R1-4 — LOW — served one_hop arms the pin without staging `pendingModelOverrideConfig`
- **File:line:** `internal/agent/supervisor_actions.go:231-237` vs `internal/agent/loop_refusal.go:193-204`
- `handleRefusal`'s pin is two parts: `applier(resolved)` AND `l.pendingModelOverrideConfig = staged` ("the staged config is part of the pin", `loop_refusal.go:274`). `supervisorOneHop` sets only the applier + served marker. Today this is benign — the retry dialed the fallback directly (line 213-216), the turn is over at reply assembly, and both `resetTurnGuards` (`loop.go:6152-6154`) and `clearRefusalFreshTurnState` (`loop_refusal.go:302-308`) clear the pin via the served marker before anything could consume the override ref. But it is a divergence from the "same pin shape handleRefusal arms" claim in the function's own doc comment (line 121): if a future lane makes a mid-turn LLM call after the hook (e.g. a voice rewrite), the armed override ref resolves through the alias channel with NO staged concrete config — a different selection than the model that actually served. Informational-leaning; no live defect traced at HEAD.

### R1-5 — LOW — sanitize lane pre-bumps the stream epoch even when it degrades to disclose
- **File:line:** `internal/agent/supervisor_hook.go:377-379` with `internal/agent/supervisor_actions.go:344-421`
- The hook bumps the epoch for `SupActSanitize` BEFORE the executor runs; a sanitizer-decline degrade ships the original reply + disclose suffix, but the live preview was already reset (streamed prefix dropped). M1's claim ("degrade paths move the epoch zero times") is scoped to one_hop and holds there (pinned by `TestSupervisorOneHopDegradedDialSpendsNothing`, `supervisor_onehop_served_test.go:242-243`); this residue is pre-existing and unclaimed. Cosmetic (preview-only; the shipped reply is intact).

### Verified-clean answers to the posed questions

**(a) Served one_hop re-dispatch (cf5d4de97) — verified at HEAD (`supervisor_actions.go:131-279`, `supervisor_hook.go:323-385`):**
- *Refusing retry loops correctly (one hop only):* the executor makes exactly ONE dial (`client.Chat`, line 216). If the fallback refuses/errors/returns empty (line 217-227), the executor degrades to disclose and returns — there is no retry loop anywhere in the path; the hook runs once per turn (single call site `loop.go:4990`).
- *Double-publish:* impossible at HEAD. `publisher` is snapshotted once under `l.mu.RLock()` (line 152) and `publisher(TopicAgentModelEscalated, ...)` fires exactly once, only after a served completion (line 244-254). `runSupervisorHook` has one production call site. Pin `TestSupervisorOneHopServesRetry` asserts `require.Len(topics, 1)` (`supervisor_onehop_served_test.go:188-189`).
- *Hop budget double-spend:* one unit per served dial (line 233), zero on every give-up/failure path (pinned ==0 at `supervisor_onehop_served_test.go:238, 288`). The provider-signal path and the hook cannot both fire in one turn (`supervisorSignalFired` guard, `supervisor_hook.go:334-336`, reads the served marker the provider path sets). The D1 judge budget and the persistent hop budget are separate counters.
- *Retraction ordering:* `l.voiceDeltaRetractStreamed()` (line 240) runs AFTER the serve, BEFORE the served text is returned/shipped — it retracts only the declined generation's early-flushed prefix (`voiceDeltaStreamed` ledger; no-op when empty). The AUTHORITATIVE reply cannot be retracted: the retraction fires before the return, and the served text ships as the return value afterwards; `voiceDeltaRetractStreamed` clears the ledger so no later path re-retracts the served generation.
- Disclosure is not doubled: `refusalFallbackDisclosure()` appends at `loop.go:4981` BEFORE the hook runs (served marker still ""), and the executor appends its own suffix once (line 278).

**(b) Publisher arming (b2ec596cc) — verified at HEAD:**
- *Path bypassing NewAgentLoop:* none. All construction sites funnel through `NewAgentLoop` (`handler.go:4316`, `dispatcher.go:4204`, `verification_hook.go:613`, `registry.go:1127`, `plan_critic_child.go:87`, `manager.go:74,206`, `voice_employee.go:567`, `components.go:2801,11764`). The only `bus:` struct-literal hits (`ralph_loop.go:87`, `handler.go:395`) are different types (RalphLoop / ChatHandler), not AgentLoops. `armRefusalEventPublisher` is called post-options at `loop.go:3726` inside `NewAgentLoop` — no bypass path found.
- *Arm-when-nil vs test setters:* `loop.go:1737` returns early when the publisher is non-nil; the explicit-setter pin (`TestRefusalEventPublisherExplicitWinner`, identity-compared, `refusal_publisher_arming_test.go:163-184`) holds. `ConfigSnapshot` does NOT carry the publisher field (verified: absent from the snapshot body), so clones cannot inherit a stale template closure — each loop re-arms against its OWN bus.
- *Double-arming / two buses:* impossible — the WithResolver-body arming is deleted (loop.go:1712-1723 comment only), `armRefusalEventPublisher` is the sole arming site and is nil-guarded.

**(c) Metadata chain (43146f44d) — verified at HEAD, one gap (R1-1):**
- `mergeSpec` (`registry.go:1846-1855`): `SupervisorModel` non-empty wins else base; `SupervisorRetryBudget > 0` wins else base — composes exactly as claimed: spec 0 + global set ⇒ consumer falls through; spec >0 ⇒ override. The consumer (`supervisor_hook.go:231-232`) reads `spec.SupervisorRetryBudget > 0` — consistent. Parser→`definitionToSpec` (`registry.go:1993-1995`) maps both fields. Gap: the "inherit global" tier reads the zero-value default, not the loaded global config (R1-1).
- Discovery shadowing (`internal/agents/discovery.go:201-208`): the additive union list is exactly `{AdditionalTools, AvailableSkills, PromptComponents, Intents}`; `SupervisorModel`/`SupervisorRetryBudget` are absent from it, so a higher-priority tier replaces them outright (scalar) — as claimed, identical to the `Groups`/`model_alias` precedent.

**(d) UserFacingError refusal branch (1a1c2eefa) — verified at HEAD (`errors_user.go:69-78`):**
- *errors.As through RelayError:* yes. `relayCause` (`relay_error_1126.go:151-162`) mints `&llm.RefusalError{}` from text containing `"model refusal: provider="`; `RelayError.Unwrap` exposes `Cause` (`relay_error_1126.go:46-52`); `errors.As(err, &re)` reaches it. The production relay path builds exactly the pinned shape (`handler.go:2563` and `relay_error_1126.go:176-185`). The regexes parse Source/FinishReason back (`relay_error_1126.go:80-81`), matching `llm.RefusalError.Error()`'s rendering (`internal/llm/errors_refusal.go:56`). Branch placement is correct: after the more specific `IsContextTooSmall`/`IsTierFloorError`/quota/empty sentinels, before the raw-sanitize fallthrough.
- *User language:* `ErrSentenceRefusal = "the model declined this request; rephrase the ask or try a different model"` — no provider=/model=/source=/reason= vocabulary; pinned by the leak grep in `errors_user_test.go` (TestUserFacingError_Refusal).

**(e) Combined supervisor-subsystem trace (cf5d4de97 + 659e56986 + 43146f44d) — no wedged legitimate operation found:**
- The three commits' touched surfaces compose cleanly: judge dial carries full credentials (`supervisorJudgeClientConfig`, `supervisor_judge.go:348`), sanitize-model dial likewise (`supervisor_actions.go:402`), served-retry and both sanitize dispatch targets use `supervisorServedRetryClientConfig` (`supervisor_actions.go:213, 469, 521`). A legitimate soft-decline turn: prefilter → budget consume → judge dial (bounded, keyed) → verdict → one_hop → bounded fallback dial (keyed) → serve → arm+hop+event+disclosure → next fresh turn clears pin/marker/budget (`loop.go:4416-4433`) and resets the hop budget on genuinely fresh turns only. Failure paths all fail open to disclose/surface; no state is left armed that the fresh-turn sweep misses. The only residual honesty gap is R1-1 (budget magnitude), which cannot wedge a turn — it only widens/narrows how many judge calls a turn may make.

**f255e59c0 / 4becde0fa (test-only):** verified present and consistent at HEAD — `TestS03OneHopServesRetry` + rewritten S1 asserts the served shape with `newWireServerEnqueue` (`helpers_test.go:221`); the byte-fidelity probe carries `//go:build e2e` (`supervisor_prompt_probe_test.go:1`); manifest `path_map` gains `refusal-supervisor` under `internal/bus`, `internal/config`, `internal/llm`, `pkg/security` (verified via JSON parse); `TestPromptSectionTelemetryRedProof` repaired at `prompt_section_telemetry_pins_test.go:103`.

---

## Coverage statement

**Commits fully diffed (8):** `cf5d4de97`, `f255e59c0`, `c54edca3c`, `43146f44d`, `b2ec596cc`, `1a1c2eefa`, `659e56986`, `4becde0fa` (all via full `git show`; `cf5d4de97`'s and `b2ec596cc`'s test files read at HEAD in full; all non-test hunks read in full).

**HEAD re-verification performed:** `supervisor_actions.go` (one_hop/sanitize/retry-config, full), `supervisor_hook.go` (hook guards/budget/refund, full), `supervisor_judge.go` (judge dial/client-config/WHY literals), `loop_refusal.go` (handleRefusal/hop budget/fresh-turn lifecycle, full), `loop.go` (NewAgentLoop arming, WithMessageBus/WithResolver, ConfigSnapshot, reply-assembly seam, fresh-turn sweeps, voice retraction), `registry.go` (mergeSpec/definitionToSpec/createLoop wiring), `discovery.go` (shadowing union list), `errors_user.go` + `relay_error_1126.go` + `internal/llm/errors_refusal.go` (refusal funnel chain), `internal/agents/models.go`, `internal/employee/manager.go` + `internal/daemon/goal_loop_hire.go` + `internal/daemon/components.go` (register-if-absent + all call sites), `e2e/manifest.json` (parsed), e2e suite helpers, arming + onehop-served + metadata pins (test files), `docs/workflows/refusal-supervisor.md`, `internal/config/config.go`.

**NOT read:** the remaining ~15 fix commits in `8fa18cda3..HEAD` outside R1 scope (voice kill-path a56fb19c0, GUI/TUI halves, session/queue/security timestamp fixes, #226 usage-store drain, flake fixes — R2/R3 territory); `TestSupervisorOneHop` policy-gate subtests bodies (`supervisor_policy_gate_test.go` diff not read line-by-line; the new pin file was read instead); `goal_loop_register_if_absent_test.go` bodies (pin claims accepted from commit diff, file not opened); `parser_supervisor_test.go` bodies; `internal/agents/parser*.go` (parse mechanics trusted via pin file claims); no tests were executed (read-only review — all claims above verified by code reading at HEAD, not by running go test); `git log -L` history of files other than `supervisor_hook.go`; untracked/dirty working-tree content (`config/meept.json5`, `internal/config/schema.go` modified by others — untouched, not diffed).
