# Regression fix-wave disposition — 2026-11-29

Base: 91585cde6 (regression review HEAD). Final HEAD: 6a043beb5. 6 commits, all verified ancestors of HEAD.
Mode: fix wave authorized by user request ('fix the regressions' then 'work on sibling script conflict').
Source: .hermes/audits/2026-11-29-regression.md.

## Finding → commit

| Regression | Commit | Fix | Pin | Red proof |
|---|---|---|---|---|
| B1 newly-live probe clearing | 7bb5cbf2 | Swap F-D8 gate no longer calls SetProcessAliveProbe(nil); use endpoint-only wait without mutating the registered checker | TestLlamaSwapGateSuccessPreservesProcessProbe, TestLlamaSwapGateWaitErrorPreservesProcessProbe | reintroducing nil probe -> both fail with frozen probe counter |
| V1a guard rewrite drops correction | c3600245 | voiceDeltaRearm() at rewrite entry clears latch/buffer; voiceDeltaCommit discards machine-shaped final text without latching; corrected reply flushes once | TestVoiceDeltaGuardRewriteFeedsCorrectedReplyOnce | reverting to base code -> machine-shaped reply reached sink |
| V1b batching / false comments | c3600245 | One batched commit per authoritative iteration kept; FALSE comments corrected to state no token-level streaming | TestVoiceDeltaSinkBatchesFinalIteration | per-token mutation -> sink calls = 3, want ONE |
| B2 deps fixture only green via uncommitted script | 0fd07c8a | Fixture emits bare-digit version token accepted by both old and v-aware parsers; OK/OLD/REQUIRE+OLD assertions unchanged | 5 deps pins | v-prefixed sabotage against base script -> UNKNOWN verdict, assertions fail |
| sibling script conflict | fa1cd4d2 | Committed the [v^]* parser change; new executable scripts/install-llama-swap_test.sh pins 4 shapes | scripts/install-llama-swap_test.sh | sed reverted -> v-shape got empty release |
| D F1 missing devbuild pin (HIGH gate gap) | 4b65246e + 6a043beb | New .githooks/pre-commit-devbuild-install-pin; parent wired as entry 23 and bumped [n/23] in pre-commit + dispatch lib + README | hook red-run via DEVBUILD_PIN_MAKEFILE | line removed -> hook exit 1; restored -> 0 |

## Parent verification

- All 6 SHAs ancestors of HEAD; no shared-index sweep; `git status --porcelain` tracked tree clean at close.
- go build ./... exit 0.
- Targeted pins at HEAD: TestLlamaSwapGate*, TestVoiceDeltaGuardRewrite*, TestVoiceDeltaSinkBatches* all PASS.
- Real commit ran the full 23-hook pre-commit chain; [23/23] PASS.
- Full -p 2 -count=1 suite at final HEAD: 159 ok, 2 FAIL packages (.hermes/audits/2026-11-29-regression-fix-final-gate.log):
  - internal/configui TestLlamaSwapFieldsRenderExistingConfig: known config-dependent failure (user ~/.meept/models.json5 has llama_swap.enabled=true); reproduced at earlier base via git archive; git diff 91585cde6 HEAD -- internal/configui/ is empty.
  - internal/security/ssrf TestWrapClient_RedirectChainEndToEnd + TestWrapClient_TooManyRedirectsEndToEnd: both fail with 'dial tcp 127.0.0.1:NNNNN: can't assign requested address' under full-sweep load. Passed in 3 isolated runs (1x, 1x, -count=3). git diff 91585cde6 HEAD -- internal/security/ssrf/ is empty. Attributed to macOS ephemeral-port exhaustion, not this wave.
  Effective result: 159 ok / 0 regression FAIL / 2 attributed flakes.

## Remaining (not fixed)

- Token-level first-sentence-early streaming is NOT restored. Authoritative final-text status is only knowable after full response and the sink is append-only; true per-token liveness needs retraction support in internal/voice/talkloop.go. Comments now state this honestly. This is an accepted posture change, not a hidden defect.
- scripts/install-llama-swap_test.sh is executable but not auto-invoked by CI; a future owner can add an explicit `bash scripts/install-llama-swap_test.sh` step. The hook pin is wired into pre-commit entry 23.
- MED/LOW regression-review findings not fixed: live supervisor toggle half-applied (F2/A), panic containment comment mismatch (F3/A), F-D8 double LoadProvidersConfigDefault and false 'same snapshot' comment, vacuous TestSwapDispatchObserverFieldsRemainInert, partial TestCadenceCarriesStreamFields, CLI speaker backlog on local barge-in, non-retroactive 0644 recordings, boot test 250ms/10s health poll flake vector, stale YAML assertion comment.

## Disclosure

Fixer reports: deleg_e04e9705 task 0..4. Regression report: .hermes/audits/2026-11-29-regression.md.
Parent authored commit 6a043beb5 (hook wiring) after fixer 4b65246e reported it did not own .githooks/pre-commit.
Nothing pushed. Unpushed commit count: check `git rev-list --count upstream/main..HEAD`.
