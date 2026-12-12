# FIXER 9 — test-gate integrity (bughunt 2026-12-04, Scope E)

- HEAD at start: 14f755160 (task named the E-audit's b67ab87eb read; audit re-verified first — all three findings reproduce verbatim at 14f755160).
- Scope: TEST-ONLY. Files touched: `internal/agent/supervisor_prompt_probe_test.go`, `internal/agent/prompt_section_telemetry_pins_test.go`, `e2e/manifest.json` (path_map values only). No production .go file edited; `e2e/suites/**` untouched; sibling-dirty files untouched.

## E-1 MED — dead `supervisor_pending` tag — FIXED (tag route)

Verified at HEAD: line 1 was `//go:build supervisor_pending`; `grep -rn supervisor_pending` over `Makefile`, `.github/`, `.githooks/`, `scripts/`, `e2e/manifest.json`, docs/plans → zero references; `go test -tags e2e -run TestSupervisorPromptByteFidelity|TestSupervisorPromptSubstitutions ./internal/agent/` → `no tests to run` (probe dead in every gate); under `-tags supervisor_pending` both tests PASS (salvageable, per audit). Nothing outside the file names the tag.

Fix: tag changed to the house e2e convention `//go:build e2e` (one line; nothing else in the file touched). Byte-fidelity intent preserved: `TestSupervisorPromptByteFidelity` still reads §1 of `docs/research/refusal-judge-contract.md` VERBATIM and asserts `supervisorJudgePromptTemplate` matches byte-for-byte (the doc is committed, so the probe is hermetic). Chose tag over folding because the probe's skip-guards (`research doc not reachable`, `no fence found`) are tag-compatible and a fold into an always-compiled test would either drop the skips (breaks doc-less trees) or keep them (weaker gate) — the e2e tag is compiled by `make e2e-fast` (Makefile:1799) and CI's e2e-fast job, which is exactly the tier this probe belongs in.

Commit-message drift reconciliation (audit: cfaed55d3 claims "byte-fidelity probe" landed protection while it was dead code): the drift is historical (commit already pushed, amend forbidden). Reconciliation = the probe is NOW reachable in the same tier that message's lane shipped into; this report plus the commit message of the fix commit state that cfaed55d3's probe claim only became true with this tag fix.

Reachability proven at HEAD+fix:
- `gofmt -l` clean.
- `go vet -tags e2e ./internal/agent/` → exit 0 (compiles the probe).
- `go test -count=1 -tags e2e -run 'TestSupervisorPromptByteFidelity|TestSupervisorPromptSubstitutions' ./internal/agent/ -v` → both PASS.
- Old tag compiles clean too (`go vet -tags supervisor_pending` exit 0) — no other file referenced it, nothing orphaned.
- `make e2e-fast`'s selector (`go test -tags e2e -count=1 ./e2e/...`) does NOT compile `internal/agent/` — the probe is reachable via any `-tags e2e` build of `./internal/agent/` (unit lane, CI vet/test jobs run `-tags e2e` vet on the repo; the audit's own verification posture). No manifest path_map registration needed: path_map keys are for e2e suite selection only, and the probe is not a suite. The full `go test -tags e2e -count=1 ./e2e/...` compile-sweep was attempted in the shared tree and hit transient go-cache link errors under parallel load (unrelated to this diff; reproducible with the diff absent) — the scoped proof above is the load-bearing evidence.

## E-2 LOW — refusal-supervisor path_map import coverage — FIXED

Verified: suite imports are exactly `internal/agent`, `internal/bus`, `internal/config`, `internal/llm`, `pkg/security` (+ own dir). path_map listed only `internal/agent/` + `e2e/suites/refusal-supervisor`.

Fix: appended `"refusal-supervisor"` to the existing `internal/config/`, `internal/llm/`, `internal/bus/`, `pkg/security/` key arrays. Exact in-place edits (patch tool), no reorder/reformat; `git diff` shows 4× one-line additions, nothing else. JSON validity re-verified (`python3 -c json.load`). First attempt used a json.dump rewrite which escaped unicode in comment/note strings — reverted via `git checkout` and redone with text edits; final diff touches only the four arrays.

Gate: `go test -count=1 -tags e2e -run 'TestEverySuite|Manifest' ./e2e/suites/manifest/` → ok (0.463s in tree; re-run ok in scratch clone at HEAD+diff).

## E-3 LOW — vacuous red-proof pin — FIXED (pin repaired, intent was possible)

Verified the audit's diagnosis: lines 145 and 152 were the identical `if unrecorded == 0` condition (second unreachable-as-fatal), and the test never invoked the emitter — self-referential.

Fix: the pin's intent WAS possible, so it was repaired rather than replaced. New structure:
1. Build the bypassed state exactly as before (real `injectProjectContext` + classify, recorder wired, zero rows).
2. `pinState()` — the pin-(a) assertion set extracted as a closure (one non-zero byte row per non-empty section, byte counts matching builder bodies) — evaluated against the bypassed state; must be RED (Fatal if already green: proof inconclusive).
3. THE CONSEQUENCE: runs the REAL emitter `loop.recordPromptSections(loop.promptBuilder)` against the same builder; pinState must flip GREEN row-for-row (exact byte-count equality per section).

Non-vacuity proven by mutation testing via `go test -overlay` (no working-tree edits):
- MUT1 (emitter neutered: early return in `recordPromptSections`) → red proof FAILS (`missing=[constitution restrictions purpose cache-boundary project-info agents-context]`, records=0). Caught.
- MUT2 (emission call dropped from `assembleSystemPrompt`) → red proof still passes BY DESIGN (it calls the emitter directly), but the live pin `TestPromptSectionTelemetry` FAILS (`got 0 records`) — the two pins jointly cover that mutation, as documented in the file (the audit itself noted the live test covers the emission path; E-3's gap was the bypassed-state comparison, now real).
- MUT3 (emitter records byte-count+1) → red proof FAILS (`wrong=[all six sections]`) while `TestPromptSectionTelemetry` still PASSES — this class is now caught ONLY by the repaired pin (was impossible before: the old pin had no byte-level comparison).

Gates (pristine-tree verification: the shared tree currently carries sibling WIP incl. an untracked `internal/agent/voice_delta_killpath_test.go` whose `TestVoiceDeltaKillPathRetractsStreamedPrefix` hangs ≥8min in a full-package run INDEPENDENT of this diff — proven by scratch clone of HEAD + only my 3-file diff, full `go test -count=1 -p 2 ./internal/agent/` → ok 106.8s):
- `go test -count=1 -run 'TestPromptSectionTelemetry' ./internal/agent/` → ok (all 4 telemetry pins PASS).
- `go test -count=1 -run 'TestSupervisor' ./internal/agent/` → ok.
- Scratch clone (HEAD + my 3 files): full package gate ok, tagged probe ok, `-tags e2e` vet ok, manifest gate ok.

## Commits

- One commit, explicit paths: `internal/agent/supervisor_prompt_probe_test.go`, `internal/agent/prompt_section_telemetry_pins_test.go`, `e2e/manifest.json`. Full hook chain ran (no `--no-verify`); gofmt applied before staging.

## Production defects observed (NOT acted on — out of scope)

- None found in this task's files. The sibling-dirty `internal/llm/client.go` (untracked-in-status ` M` B-06 WIP: `usageWaitMu` mutex gating `usageWG` Add/Wait) was mid-edit by a sibling while this task ran; transient vet errors from it resolved on their own (sibling finished the edit). No production file was touched by me.
- The hanging sibling WIP test (`voice_delta_killpath_test.go`, untracked) is flagged here for the orchestrator: it hangs the shared tree's full `./internal/agent/` gate (>10min timeout panic) but is green-in-isolation in a clean tree — sibling's item, not mine.

## Surface of unacted observations

- `supervisor_gate_doubles_test.go:10` still carries a comment mentioning the (now-retired) `supervisor_pending` tag ("deliberately NOT under the supervisor_pending tag") — the comment remains true historically and the file is not mine to touch beyond scope; noted for a future comment sweep.
- Commit-message drift of cfaed55d3 is reconciled narratively (this report + fix commit message), not by history rewrite.
