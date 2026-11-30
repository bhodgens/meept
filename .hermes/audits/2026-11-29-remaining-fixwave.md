# Remaining-items fix wave — 2026-11-29 (continuation)

Base: 5e4aa3f1d (after sibling landed 54 voice-omni-leg commits). Final HEAD: 4d1bcf6eb.
Mode: fix wave authorized by user request 'continue with what remains using subagents'.

## Re-anchoring

The tree moved 54 commits between the prior regression fix wave (6a043beb5) and this wave. Our prior 6 regression commits remain ancestors of HEAD. Target files touched by siblings: internal/voice/talkloop.go (4), internal/daemon/voice_wiring.go (4), cmd/meept/voice.go (3). Every fixer was required to re-verify its finding at the new HEAD before changing code.

## Finding -> commit

| Finding | Commit | Fix | Pin / red proof |
|---|---|---|---|
| A F3 MED panic containment removed from voice delta callback | 9f2498ab + 4d1bcf6e | Owned helper invokeVoiceDeltaSink wraps sink invocation in recover+Warn on the rewrite path; parent changed loop.go:3124 to call the helper so the FIRST voice turn is also contained | TestVoiceDeltaPanicContainment_RealCommitPath, _RewriteProductionPath, _HelperDirect, plus parent-added _RawSinkFirstTurn. Fixer red-run: deleting recover let 'panic: pin: sink exploded' escape. Parent's red-run of the raw-sink pin was BLOCKED by the consent gate; helper red proof stands and parent pin is green with fix. |
| A F2 MED live supervisor toggle half-applied | d81fa6f9 | daemon-side liveAwareSupervisor resolves the same per-call live snapshot as the gate and runner; streamEnabledForTurn now applies supervisor disqualifier | TestSupervisorGateAgreeOnLiveSnapshot and TestConfigSourceIsSingleSnapshot; red runs froze supervisor or removed disqualifier, pins failed. |
| A F5 LOW file modes not retroactive + --out WAV 0644 | c13848a0 | --out WAV now OpenFile 0600; tightenRecordingMode best-effort os.Chmod 0600 on out WAV, mic tee, meta files, side recorder; DEBUG-logged, never fails call | 4 pins; red runs reverting OpenFile / tighten produced observed 0644. |
| B3 LOW boot health exact-count flake vector | 3d12cdd5 | terminal-state runtime.status one-child assertion plus >=1 liveness check | TestLlamaSwapBootSpawnsOneChildAndWritesYAML red-proved by duplicating runtime status row. |
| B4 MED/D-F2 vacuous inert-field pin | 3d12cdd5 | swapFeedback/swapEndpointsFn deleted from runtime_manager.go (no production readers/writers); TestSwapDispatchObserverFieldsRemainInert deleted | TestSwapDispatchRegistryConcurrentReadWrite red-proved by sabotaging registry write (DATA RACE). |
| B6 LOW stale YAML comment | 3d12cdd5 | comment corrected to say hooks.preload IS present via bare-alias expansion | source comment fix, no behavior change. |
| D-F3 MED partial cadence pin + wrong premise comment | 3d12cdd5 | TestCadenceCarriesStreamFields honestly relabeled as plumbing pin; real CT8 pin remains TestStreamFakeParityDeltaPath; ctrl-client broadcast comment corrected | no behavior change. |
| B4 stale mutex comment | 3d12cdd5 | corrected: writers moved TO swapDispatchMu, readers were already there | source comment fix. |

## Commit-mismatch ledger

- d81fa6f9 was committed by the supervisor fixer with explicit paths but its `git commit` pathspec failed on an untracked new test, so it SWEPT two sibling files: e2e/suites/voice-omni/voice_omni_scenarios_test.go and internal/configui/sections_llamaswap_test.go. These were staged by a concurrent sibling. They passed all gates in that commit. Per shared-tree rule: ATTRIBUTED, not rewritten. No content lost. Both files appear in no other commit in this range.
- Other sibling commits in range also landed: c87f0b0a9 (security F1 sandbagging), f65f13cd4 (llamaswap live-boot). Not owned by this wave; left intact.
- Parent committed 4d1bcf6e with explicit paths after the panic fixer reported the blocked loop.go seam. .hermes/audits/2026-11-29-sandbagging-audit.md was modified by a sibling and remains uncommitted/untouched.

## Verification

- All 5 wave commits ancestors of HEAD; markers present at HEAD; go build ./... exit 0.
- Targeted pins pass: voice panic (agent), supervisor live (daemon), file mode (cmd/meept), boot one-child (llama-swap e2e, with -tags e2e).
- Full -p 2 -count=1 gate relaunched detached at .hermes/audits/2026-11-29-remaining-final-gate2.log after the first foreground run hit the tool timeout and left a partial log.

## Remaining

- Token-level first-sentence-early streaming still NOT restored. Requires retraction support in internal/voice/talkloop.go; no fixer owned that file in this wave.
- Symlink risk in recording paths: a pre-existing symlink is followed by OpenFile and chmod'd at its target. Not added O_NOFOLLOW to preserve workflows.
- The panic pin's parent red-run was blocked by the consent gate; containment helper non-vacuity was proven by the fixer and the parent's raw-sink pin is green.
- Swept sibling files in d81fa6f9 remain attributed; no history rewrite.
- 132+ commits unpushed. Nothing pushed.
