# Wave 2 — supervisor-lane residuals (2026-12-04 double bughunt, lane A)

- Repo: `/Users/caimlas/git/meept` (branch `main`, SHARED tree — read-only; only this report file written)
- Anchor: `0f56fbaa1` (wave 1's last fix commit). Verified at audit time: `git rev-parse HEAD` = `0f56fbaa181a98fc5a21ff3b54e40b2b11b25b4a`; `git log --oneline -3` matches the wave-1 close state, so `0f56fbaa1..HEAD` is still EMPTY. All findings below cite committed state at that sha.
- Scope: the supervisor-lane residuals carried from `.hermes/audits/2026-12-04-regression-R1-supervisor.md` (R1-2/3/4/5, R3-3, R3-5) plus wave-1 deliberate-not-done items 6-7. Not commit-range auditing.
- Dirty working-tree files (`config/meept.json5`, `internal/config/schema.go`) excluded per instructions; every quote below is committed content.

---

## Findings

### W2-1 (R1-2 residual) — LOW — L6 budget refund keyed on error-message substrings; a third resolve-semantics producer carries NO refund key at all
- **Severity:** LOW
- **File:line:** `internal/agent/supervisor_hook.go:307-314` (matcher), `internal/agent/supervisor_judge.go:296, 284, 371, 375` (producers)
- The matcher still matches error TEXT, not a typed code:
  ```go
  func supervisorJudgeSkipsWithoutDial(judgeErr error) bool {
      ...
      msg := judgeErr.Error()
      return strings.Contains(msg, "("+supJudgeWhyPosture+")") ||
          strings.Contains(msg, "("+supJudgeWhyResolve+")")
  ```
- Producer/substring audit at HEAD (every `runSupervisorJudge` error path):
  | Constructor | Line | Text | Refund key matches? |
  |---|---|---|---|
  posture gate | `supervisor_judge.go:296` | `fmt.Errorf("supervisor judge skipped: posture gate (%s)", supJudgeWhyPosture)` → `...(posture)` | YES — dials nothing, refunded |
  model-resolution failure (why from `supervisorJudgeModelRef`) | `supervisor_judge.go:284` | `fmt.Errorf("supervisor judge skipped: model resolution failed (%s)", why)` → `...(resolve)` | YES — dials nothing, refunded |
  no resolver wired (inside `dialSupervisorJudge`) | `supervisor_judge.go:371` | `fmt.Errorf("supervisor judge: no resolver wired (%s)", supJudgeWhyResolve)` → `...(resolve)` | YES — dials nothing, refunded |
  unresolvable model (inside `dialSupervisorJudge`) | `supervisor_judge.go:375` | `fmt.Errorf("supervisor judge: model %q not resolvable to an endpoint", resolvedRef)` — **NO `(resolve)` suffix** | **NO — silently not refunded** |
  timeout/error | `supervisor_judge.go:332` | `fmt.Errorf("supervisor judge failed: %s", why)` → `(timeout)`/`(error)` | Correctly NOT refunded (these dialed) |
  transport error / empty / parse | `supervisor_judge.go:387, 390, 394` | `...(parse)` etc. | Correctly NOT refunded |
- **New gap found at HEAD:** `supervisor_judge.go:375` dials nothing (it exits before `client.Chat` at line 382) yet carries no `(resolve)` key, so its budget unit is spent and never refunded — semantically identical to the three refunded resolve/posture paths. The budget floor is 1 by default so a single turn cannot starve, and the hook runs once per turn (call site `loop.go:4990`), keeping this LOW — but any rewording of the three keyed literals (or this omission) reverts/skips L6 with no compile-time signal, exactly the fragility R1-2 flagged. The own comment still concedes it: "Harmless today only because the hook runs once per turn" (`supervisor_hook.go:305`).
- Consolidation shape: return the why as a second value from `runSupervisorJudge` (it already threads `why` internally) or attach a typed marker error; both make the matcher refactor-proof and close the `:375` omission for free.

### W2-2 (R1-3 residual) — LOW — served one_hop still logs the stream EPOCH under the `hops_used` key
- **Severity:** LOW
- **File:line:** `internal/agent/supervisor_actions.go:232-237` (bump), `:260-268` (log line)
- At HEAD the served path still does:
  ```go
  l.streamAttemptEpoch.Add(1)
  epoch := l.streamAttemptEpoch.Load()
  ...
  slog.Info("supervisor one_hop: fallback retry served",
      ...
      "hops_used", epoch,
  ```
  `epoch` is the monotonic stream-attempt counter (bumped by every refusal retry and by the sanitize pre-bump), not `refusalFallbackHops` — which is incremented three lines earlier at `supervisor_actions.go:233` and IS what the budget gate at line 183 reads. The same key on the same topic-family means different quantities per path:
  - `internal/agent/loop_refusal.go:139` — `hops_used, hops` (the true hop count, give-up path);
  - `internal/agent/loop_refusal.go:167` — `hops_used, epoch` (epoch, pre-existing);
  - `internal/agent/supervisor_actions.go:187` — `hops_used, hops` (true count, give-up path);
  - `internal/agent/supervisor_actions.go:267` — `hops_used, epoch` (epoch, served path).
- The budget decision itself never reads the log field (`l.refusalFallbackHops` at `supervisor_actions.go:157,183`), so impact is consumer-only — external log consumers keying on `hops_used` get the epoch on served paths and the hop count on give-up paths. Still the same LOW drift R1-3 carried; unchanged since wave 1.

### W2-3 (R1-4 residual) — LOW — served one_hop still arms the pin without staging `pendingModelOverrideConfig`; verified benign at HEAD, divergence from the documented pin shape stands
- **Severity:** LOW
- **File:line:** `internal/agent/supervisor_actions.go:229-237` vs `internal/agent/loop_refusal.go:181-204`
- `supervisorOneHop` on serve does exactly:
  ```go
  applier(resolved)
  l.mu.Lock()
  l.refusalFallbackHops++
  l.streamAttemptEpoch.Add(1)
  epoch := l.streamAttemptEpoch.Load()
  l.refusalFallbackServedModel = resolved
  l.mu.Unlock()
  ```
  No `l.pendingModelOverrideConfig = staged` anywhere in the executor (verified: the only staging writes at HEAD are `loop_refusal.go:202` (handleRefusal) and `loop.go:6675` (user-directive)). The mid-cycle refusal path stages because its retry re-enters `chatWithFailoverRaw`, where the staged config rides `llm.WithModelOverride` ranked above the alias channel (`loop.go:8479-8487`: `if l.pendingModelOverrideConfig != nil { servedModel = l.pendingModelOverrideConfig }` plus the `userOverrideSnap` append at `loop.go:8494-8499`).
- Does the supervisor served-retry path need the same staging? **No, at HEAD**: the executor dials the fallback DIRECTLY on its own client (`supervisorOneHop` line 213-216, `llm.NewClient(supervisorServedRetryClientConfig(mc))` + `client.Chat`), so the pinned model reaches the wire through the dedicated dial regardless of staging — it never flows back through `chatWithFailoverRaw`. After the hook returns, reply assembly (`loop.go:4981` disclosure append, `:4990` hook site) makes no further LLM dial in-turn, and both fresh-turn sweeps clear the armed state before any next-turn consumer: `clearRefusalFreshTurnState` (`loop_refusal.go:302-308`) sees the served marker and calls `ClearRefusalFallback`, which nils the staged config and the persistent override (`loop_refusal.go:277-284`, "the staged config is part of the pin — leaving it armed would re-apply WithModelOverride ... (bughunt F4)").
- The divergence is still a live trap for FUTURE lanes: the doc comment at `supervisor_actions.go:121-123` claims "the executor arms the same pin shape handleRefusal arms (persistent override applier + served-disclosure marker)" — it does NOT arm the staged-config half. If any mid-turn LLM call were added after the hook (e.g. a voice rewrite), the armed override ref would resolve through the alias channel with NO staged concrete config — a different selection than the model that actually served. No live defect traced at HEAD; unchanged since wave 1.

### W2-4 (R1-5 residual) — LOW — sanitize lane still pre-bumps the stream epoch even when it degrades to disclose
- **Severity:** LOW
- **File:line:** `internal/agent/supervisor_hook.go:386-388` (bump site), `internal/agent/supervisor_actions.go:326-372` (degrade sites)
- The hook still gates the pre-bump on the action BEFORE the executor runs:
  ```go
  if action == SupActSanitize {
      l.bumpSupervisorRetryEpoch()
  }
  ...
  return l.applySupervisorAction(ctx, action, v, userPrompt, reply)
  ```
  `bumpSupervisorRetryEpoch` (`supervisor_hook.go:290-297`) unconditionally `streamAttemptEpoch.Add(1)`. The sanitize executor has FIVE degrade-to-disclose exits that fire after that bump with no un-bump: config not armed (`supervisor_actions.go:328-334`), no `sanitize_model` (`:335-341`), budget exhausted (`:346-352`), sanitizer declined/failed (`:354-361`), re-dispatch target unresolvable (`:364-372`). On every one, the live preview was reset (the superseded attempt's streamed prefix dropped) although the original reply ships intact with a disclose suffix. One_hop's executor-owned bump-after-serve remains correctly pinned (`TestSupervisorOneHopDegradedDialSpendsNothing`); the sanitize residue is cosmetic (preview-only), pre-existing, and unchanged at HEAD.

### W2-5 (wave-1 deliberate item 6) — LOW — TUI `isHaruVoiceEventKind` whitelist still drops `haru_said`/`stt_deaf`; CLI + Dart render both
- **Severity:** LOW
- **File:line:** `internal/tui/models/voice.go:139-153` (whitelist), `:374` and `:467` (the two gates); CLI `cmd/meept/voice.go:1650-1668`; Dart `ui/flutter_ui/lib/services/voice_service.dart:641-655`
- The whitelist is exactly the seven name-only engine telemetry kinds:
  ```go
  func isHaruVoiceEventKind(kind string) bool {
      switch kind {
      case tuiHaruKindAttached, tuiHaruKindDuckStart, tuiHaruKindDuckEnd,
          tuiHaruKindInjectDone, tuiHaruKindDuckCapReengaged,
          tuiHaruKindResume, tuiHaruKindPoolUnavailable:
          return true
      }
      return false
  }
  ```
  `haru_said` and `stt_deaf` are a DIFFERENT class — the voiceframe layer documents them as attribution/visibility kinds that carry payload, explicitly "unlike the seven name-only haru telemetry kinds" (`internal/voiceframe/frame.go:200-218`). The TUI drops them at BOTH gates:
  - `voice.go:374` (`PollHaruEvents`): `if !isHaruVoiceEventKind(ev.Kind) { continue }` — the event never becomes a `VoiceHaruEventMsg`;
  - `voice.go:467` (`ApplyHaruEvent`): re-guards before committing model state — so even a forwarded msg is dropped and no haru status row can ever carry them.
- The other two surfaces carry both kinds: CLI renders `[haru] said: <text>` and `STT UNAVAILABLE (deaf call): <reason>` (`cmd/meept/voice.go:1650-1668`); Dart renders the same two lines (`voice_service.dart:641-655`).
- **Exact gap map (TUI vs CLI/Dart at HEAD):**
  | kind | daemon ring producer | CLI | Dart | TUI |
  |---|---|---|---|---|
  | `haru_said` | `internal/voicechild/haru_leg.go:663` via `voiceframe.EventHaruSaid` | rendered (text attributed) | rendered | **DROPPED at both gates** |
  | `stt_deaf` | `internal/voicechild/pipeline.go:765` via `voiceframe.EventSttDeaf` | rendered (deaf-call visibility) | rendered | **DROPPED at both gates** |
- Impact: a deaf call (permanent STT-stream failure) shows NO trace in the TUI voice ring — the operator surface most likely to be watched during a live call silently stays blank while CLI/Dart say "STT UNAVAILABLE". This is a TUI/GUI parity break in the direction GUI>TUI, and it defeats stt_deaf's stated purpose ("surface the reason instead of silence"). The comment at `voice.go:139-143` still says "a rename must land in internal/tui/haru_status.go and the Dart mirror together" — the parity contract is asserted for the seven, but the two payload kinds were added without extending the TUI side. Fix shape: render them in the ring row path (they need text/reason fields the `VoiceHaruEventMsg` struct currently lacks — `Kind/At/Reason` only, `voice.go:130-136`), or explicitly document the TUI exclusion.

### W2-6 (wave-1 deliberate item 7) — VERIFIED CLEAN — zero `recover()` sites in the supervisor files; the recover-logging rule has no exposure there
- **Severity:** none (clean answer)
- **File:line:** `internal/agent/supervisor_actions.go`, `supervisor_hook.go`, `supervisor_judge.go`, `supervisor_judge_policy.go` (all `supervisor_*.go`), `loop_refusal.go`
- `grep -rn "recover()"` over all five files at HEAD returns NOTHING; `grep debug.Stack` likewise nothing. There is no `defer func(){ recover() }()` anywhere in the supervisor lane or `loop_refusal.go` — every failure path is an explicit typed error / fail-open return, not a panic guard. The house rule (recover sites must capture `debug.Stack()`) is therefore vacuously satisfied in the files fixer 1 owned: there are zero recover sites to violate it. For calibration, recover sites DO exist elsewhere in the package (`loop.go` ×8, `handler.go` ×2, `parked_turn.go` ×2, etc.) — outside this audit's scope and not checked for stack capture.

### W2-7 (R3-3 residual) — LOW — still NO direct pin that the sanitize/served-retry client carries APIKey; pin would be non-vacuous
- **Severity:** LOW
- **File:line:** `internal/agent/supervisor_actions.go:298-316` (the builder), `:402` (sanitize dial), `:213, 469, 521` (other dials); only pin `internal/agent/supervisor_metadata_pin_test.go:156-182`
- In-tree? **No.** The only credential-surface pin at HEAD is `TestSupervisorJudgeClientConfig_CarriesCredentialSurface` (`supervisor_metadata_pin_test.go:156`), which asserts `got.APIKey != ""` on `supervisorJudgeClientConfig` — the judge builder ONLY. A repo-wide grep for `supervisorServedRetryClientConfig` across `internal/agent/*_test.go` and `e2e/` returns zero test references: the sanitize builder has no unit pin, and the e2e refusal-supervisor suite (`e2e/suites/refusal-supervisor/suite_test.go`) counts dials and reply text but never asserts auth material on the wire.
- Non-vacuous? **Yes.** `supervisorServedRetryClientConfig` is the credential carrier for FOUR production dials (served one_hop `:213`, sanitizer pass `:402`, sanitize "same" target `:469`, sanitize "fallback" target `:521`), and it is a SEPARATE function from the pinned judge builder. A regression that reverts it to the old 3-field reconstruction (dropping `APIKey`/`OAuthProvider`/`ExtraHeaders`) would 401 every keyed sanitize/fallback provider and silently fail-open to disclose forever — precisely the M3 failure mode the judge pin exists to prevent — while the existing pin stays green. The mirror-image test (same `newJudgeMC` fixture, assert `supervisorServedRetryClientConfig(mc).APIKey == ...`) is a ~20-line copy.

### W2-8 (R3-5 residual) — LOW — `supervisorJudgeClientConfig` vs `supervisorServedRetryClientConfig` still byte-equivalent duplicates
- **Severity:** LOW
- **File:line:** `internal/agent/supervisor_judge.go:348-360` vs `internal/agent/supervisor_actions.go:304-316`
- Confirmed at HEAD: both bodies are line-for-line identical — nil guard, `cfg := *mc`, deep-copy `ExtraHeaders` when non-nil, return `&cfg`. Only the doc comments differ (the judge one narrates the M3 bug history; the actions one the served-retry shape). Six production call sites total: judge ×1 (`supervisor_judge.go:377`), served/sanitize ×4 (`supervisor_actions.go:213, 402, 469, 521`).
- Consolidation shape: one package-private helper, e.g. `supervisorClientConfigCopy(mc *llm.ModelConfig) *llm.ModelConfig` placed beside the judge builder (or in a shared `supervisor_client.go`), with both existing names deleted and all five non-test call sites renamed mechanically (both are package-private, so no API break). Keep ONE doc comment carrying the credential-surface invariant; both pins (`TestSupervisorJudgeClientConfig_*` and the missing W2-7 twin) then guard the single body, which also closes the W2-7 vacuity — one function, one pin, full coverage. No behavior change.

---

## Coverage statement

**Files read (committed state at `0f56fbaa1`):**
- `.hermes/audits/2026-12-04-regression-R1-supervisor.md` (full — the R1 residual definitions)
- `internal/agent/supervisor_hook.go` (full)
- `internal/agent/supervisor_actions.go` (full)
- `internal/agent/supervisor_judge.go` (lines 30-50, 280-472 — judge WHY producers, client builders, dial)
- `internal/agent/loop_refusal.go` (lines 100-320 — handleRefusal arm/stage, clear lifecycle)
- `internal/agent/loop.go` (lines ~6650-6690 user-directive staging, ~8430-8520 chatWithFailoverRaw override consumption; grep-level: resetTurnGuards/ClearRefusalFallback call sites)
- `internal/tui/models/voice.go` (lines 130-160 whitelist, 360-470 poll/apply gates)
- `cmd/meept/voice.go` (lines 1635-1680 CLI ring renderer)
- `ui/flutter_ui/lib/services/voice_service.dart` (lines 620-670 Dart mirror)
- `internal/voiceframe/frame.go` (lines 190-218 — haru_said/stt_deaf kind docs)
- `internal/agent/supervisor_metadata_pin_test.go` (lines 130-198 — the only credential pin)
- grep sweeps: `recover()`/`debug.Stack` over supervisor_*.go + loop_refusal.go; `hops_used` over internal/agent; `supervisorServedRetryClientConfig|supervisorJudgeClientConfig` over the whole tree incl. tests and e2e; `haru_said|stt_deaf` over Go+Dart (worktree copies under `.hermes/worktrees/` ignored — not HEAD state).

**NOT read:** any file under `.hermes/worktrees/*` (stale worktree copies surfaced by grep; excluded deliberately); `internal/agent/supervisor_onehop_served_test.go` and `supervisor_policy_gate_test.go` bodies beyond grep hits (pin claims taken from grep, not line-by-line); `internal/voice/events.go`, `internal/daemon/voice_wiring.go`, `internal/voicechild/*` beyond grep hits (producer side trusted from wave-1 + frame.go docs); `internal/tui/haru_status.go` (render helper — the gate is the whitelist in models/voice.go, verified directly); the rest of `loop.go` (~11k lines, only the staging/consumption regions); no tests executed (read-only audit — all claims verified by code reading at `0f56fbaa1`); dirty uncommitted content (`config/meept.json5`, `internal/config/schema.go`) untouched and not diffed per instructions.
