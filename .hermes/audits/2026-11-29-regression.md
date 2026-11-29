# Regression review — 2026-11-29 fix wave (b8cab6512..91585cde6)

Wave: 10 fix commits at HEAD 91585cde6. All 10 verified ancestors with `git merge-base --is-ancestor`, and `git diff <sha> HEAD -- <owned paths>` empty for every commit.
Mode: READ ONLY. No repo file changed by this review.

VERDICT: NOT PUSH-READY. 4 parent-verified HIGH regressions. 3 of the 4 come from the fix wave itself; 1 (B2) is a pre-existing sibling change that makes a committed e2e fixture fail against committed code. Fix these before any push.

## Parent-verified HIGH findings

| ID | Commit | Finding | HEAD evidence |
|---|---|---|---|
| B1 | f292f8e9 | Newly-live: swap-mode boot now CALLS gateClassifierRuntimeHealthLlamaSwap, which permanently nils the live swap endpoint's process-alive probe. A dead proxy with a foreign listener reads healthy for the daemon's lifetime; violates internal/daemon/AGENTS.md 'a dead child is unhealthy whatever the endpoint returns'. | internal/daemon/classifier_gate_llamaswap.go:383 `hc.SetProcessAliveProbe(nil)` with no defer/restore anywhere; daemon.go:2568 calls runClassifierBootGate -> selector returns swap gate (classifier_gate_llamaswap.go:274). health_checker.go:384-388 stores the probe; verdict path skips procDead when nil. |
| V1a | 91585cde | Guard-rewrite retry re-enters reasoningCycle but the one-flush latch is already consumed, so the machine-shaped first reply has been streamed to TTS and the corrected reply's deltas are discarded. Caller hears the bad reply and never the correction. | internal/agent/loop.go:1107 `voiceDeltaFlushed bool // latch: one flush per turn`; :3066-3076 voiceDeltaFlush returns early when latch set; :7475 single flush site; voice_spoken_guard.go:128 RunVoiceSpokenRewriteRetry -> runTurnProducer re-entry; voice_employee.go:981 calls retry. Comment at loop.go:7473 claims the retry 'commits only its own clean text' — false at HEAD. |
| V1b | 91585cde | The V1 'final-reply-only' fix buffers all deltas of the authoritative iteration and calls voiceDeltaSink ONCE at iteration completion (loop.go:7475), killing token-level first-sentence-early streaming. Comments still claim 'first-sentence streaming preserved' (loop.go:1101-1102, :3061). The e2e pin feeds StreamSink directly, so it passes with the production bridge detached. | internal/agent/loop.go:3069-3076 buffer+single flush; :7475 call after stream completes. Fixer A and C independently confirmed via pins. The fix closed intermediate-text speech but exchanged it for batch delivery. |
| B2 | 658bc479 (fixture) + uncommitted sibling script | deps_check_test.go now emits `version: v277 (...)` (v-prefixed), but the COMMITTED scripts/install-llama-swap.sh:81 sed accepts only bare digits. On committed code the fixture takes UNKNOWN and the new OK/OLD assertions fail. The batch passed only because a sibling's UNCOMMITTED script edit added `[v^]*` to the regex. | `git show HEAD:scripts/install-llama-swap.sh | sed -n '81p'` shows `s/^version:[[:space:]]*\([0-9][0-9]*\)...`; piping `version: v277` through it yields empty. `git status --short scripts/install-llama-swap.sh` = M. |

Note: A/C both flag the V1 flush problem; I list the correction-drop (V1a) and the batching regression (V1b) separately because they need different fixes.

## MED findings (not push blockers, but fix in same wave if cheap)

- F2 (A): live supervisor toggle half-applied — runner streamReply and talkloop gate read different snapshots on the same call; P1 matrix can be defeated by reload.
- F3/A3: panic containment removed from the LLM delta publish path while the contract comment still claims error swallowing (loop.go:1095-1096).
- C2/B5: F-D8 selector does a second LoadProvidersConfigDefault, so 'SAME loaded snapshot' claim in daemon.go:2557-2560 is false; config race can mis-select the gate.
- D F2: TestSwapDispatchObserverFieldsRemainInert asserts inert fields stay nil — vacuous.
- D F3: TestCadenceCarriesStreamFields still asserts values the test injected into a hand-enqueued frame — partial.

## LOW findings

- V2 clear retires child TTS but not the CLI live-speaker backlog on local calls (A F4).
- 9666aceb modes are not retroactive; --out WAV remains 0644 (A F5).
- wrong premise comment in new e2e fixture, safe in practice (A F6).
- boot test 'exactly one GET /health' polls 250 ms against a 10 s health interval — flake vector (B3).
- stale YAML byte assertion comment (B6).

## Gate integrity summary (auditor D, 21 pins)

HIGH: devbuild fix dd69ae3a has NO committed pin. Grep of .githooks/e2e/internal/cmd found no reader of the devbuild install line. Reverting Makefile:767 would be silent. The fixer's 'make -n assertion' existed only in its report.
All other pins assert consequences through real production APIs except the two MED vacuous/partial pins above. No pin asserts old buggy behavior.

## Cross-cutting (auditor C)

- 8f02f576 SMS predicate: PASS. Opt-out state write stays unconditional, nil Contacts posture preserved.
- dd69ae3a Makefile: code change correct, only the pin missing.
- 1fdcf6e5 RG-1 pin: PASS. components.go restored byte-identically after transient red-run.
- No shared-index sweep, no new exported dead seam, no ignored error, no I/O under mutex, no false commit claim beyond the comments noted above.

## Recommendation (ranked)

1. Restore the process-alive probe in the swap gate: save `hc` probe state and defer-restore after WaitForHealthy, or use an endpoint-only wait that never mutates the registered checker. Pin with a dead-probe + foreign-listener case.
2. Re-arm voiceDeltaFlushed in RunVoiceSpokenRewriteRetry (or split latch per reply generation) and stream the rewrite's deltas token-by-token. Pin with a real guard-trip through RunOnce + rewrite and assert audible text = correction once.
3. Restore token-level streaming in voiceDeltaFlush (forward deltas immediately from the final iteration while gating tool iterations by discarding, not buffering), or document the batching as an accepted posture flip and re-rate first-sentence-early pins.
4. Reconcile the deps script and fixture in ONE committed change: land the sibling's `[v^]*` parser fix (with its own pin) or make the fixture emit bare digits. Do not rely on an uncommitted sibling edit for a green e2e gate.
5. Add a committed pin for the devbuild install line (a tiny shell/analyzer check in .githooks or a script test).
6. Fix the two vacuous/partial pins and the two false comments (loop.go:7473, daemon.go:2557-2560).

## Disclosure ledger

Auditor reports: /tmp/meept-reg-1129-{A,B,C,D}.md. Fix-wave disposition: .hermes/audits/2026-11-29-fixwave.md.
No live daemon boot, no live llama-swap proxy, no full -race sweep by parent. V1a/V1b/B1/B2/D-F1 were parent-verified by direct HEAD source reads and the archived-script check; MED/LOW items are child-sourced and not all parent-verified.
Nothing pushed. HEAD unchanged at 91585cde6. Only sibling file scripts/install-llama-swap.sh remains modified in the tracked tree.
