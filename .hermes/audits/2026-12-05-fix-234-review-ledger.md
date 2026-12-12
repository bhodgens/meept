# 2026-12-05 — fix-234 review ledger (issue #234)

## Verdict

**The hypothesized reviewer-lane ledger scoping defect does not exist on current main.**
The revision lane's file-tool executions ARE visible to the reviewer, and the exact
#234 flow (original zero-op → gate rejection → revision writes file → revision approved)
passes through the real completion API. Verified with new permanent pin tests and by
red-proofing the hypothesized mechanism. The bench failures in the issue's evidence
decompose into a bench-suite checker defect and model-output variance, not a daemon
review defect.

## Root-cause investigation (what the code actually does)

The issue hypothesized: (a) ledger keyed by conversation id so the `-rev-1001-…`
conversation is invisible, (b) re-review snapshots the ledger before the revision
executes, or (c) revision events on a topic the reviewer doesn't subscribe.

Actual mechanism, file:line:

1. **The ledger is per-step-row, not per-conversation.** `tool.execution.complete`
   events are accumulated by the daemon's `toolEvidenceCollector` keyed by
   conversation (`internal/daemon/components.go:11324-11374`,
   `internal/daemon/tool_invocations.go`), but the projection onto the step is
   **drained at each step-job completion keyed by THAT job's own conversation**
   (`internal/daemon/components.go:12065-12070` — `drain(conversationID)` where
   `conversationID = "step-<taskID>-<stepID>"`, components.go:11860). The revision
   step has its OWN step id → its own conversation → its own job → the drain at its
   completion collects exactly the revision lane's executions.
2. **The revision row starts with a fresh ledger.** `task.CreateRevision`
   (`internal/task/step.go:360-381`) does NOT copy `Evidence` from the original, so
   the original's zero-file-op ledger cannot suppress the revision's fresh evidence.
3. **The projection lands on the revision row.** `TacticalScheduler.OnJobCompleted`
   resolves the step by the revision's own job id (`internal/agent/tactical.go:1571`
   → `GetByJobID`) and writes `execResult.ToolEvidence` onto that row
   (tactical.go:1751-1759).
4. **The gate reads the reviewed row's own evidence.** `fileEvidenceGate`
   (`internal/agent/review_evidence_gate.go:161-268`) filters `step.Evidence` of the
   step under review; for the revision that is the fresh, successful ledger →
   `hasSuccessfulFileEvidence` true → gate silent (review_evidence_gate.go:173-185)
   → heuristic/policy approval proceeds (review_manager.go:398-425).
5. Hypothesis (c) is also false: both lanes publish the same `tool.execution.complete`
   topic (`internal/agent/executor.go:2698`); the executor's conversation id is
   stamped per turn (`internal/agent/loop.go:10587-10593`).

## Evidence: the pin-1 flow passes on main (real API)

New pins `internal/agent/review_evidence_gate_issue234_test.go`, driven through
`OnJobCompleted` with the exact `tool_evidence` envelope shape the daemon's
step-job processor projects (components.go:12068-12070):

- **Pin 1** `TestIssue234_RevisionLaneWritePassesReview` — original completes with
  zero tool evidence → gate rejects (`StepRejected`), revision created; revision
  completes with `file_exists`/`file_hash` tool evidence → **approved**. PASSES on main.
- **Pin 2** `TestIssue234_ZeroOpsBothLanesStillRejected` — revision lane executes
  zero file tools → **failed terminal** with the production copy "…even after a
  retry". PASSES; the rejection check is not weakened.

## Red-proof (pin 3, non-vacuity)

Mutation applied then fully reverted (`git checkout -- internal/agent/tactical.go`):
dropping the revision lane's tool-issued evidence projection
(`if len(execResult.ToolEvidence) > 0 && !redProofDropRevisionEvidence`, the
hypothesized #234 mechanism "revision-lane executions invisible"). Result:

```
--- FAIL: TestIssue234_RevisionLaneWritePassesReview
    DEFECT #234: revision whose lane successfully wrote the file landed "failed";
    want approved/completed. result=Rejected: no file operation was executed for
    this step, even after a retry. Task: [REVISION] produce the artifact
```

The pin fails with the **exact production rejection text** from the issue's
transcript. Pins are load-bearing.

## What the bench transcripts actually show (issue's evidence re-read)

- `scratch-rig-20261204-190516` session-workdir-bound: the revision DID write
  (`tool.execution.complete … rev-1001 … file_write True, file_exists size=83`) and
  the revision WAS approved (completion card renders step 2 as `[+]` =
  completed/approved; "Completed 1/2 steps" = rejected original + successful
  revision, the sanctioned resolution in
  `internal/task/step.go PromoteReadySteps`). The task resolved correctly.
- The bench `fail` was the suite checker: `file_contains` pattern
  `\.meept-bench/|/tmp/meept-bench/` structurally cannot match the scratch-rig
  worktree root `/private/tmp/meept-scratch-rig.*/worktrees/…` — **a bench-suite
  defect**, fixed in meept-bench `suites/regression.json` (pattern extended with
  `/meept-scratch-rig\.[A-Za-z0-9]+/worktrees/`; the negative guard against the
  bench repo path is untouched).
- The "stale rejection" prose in `final_reply` is the revision step's DESCRIPTION —
  `CreateRevisionWithContext` embeds `"[REVISION] …\n\nFeedback: rejected: …"`
  (internal/task/step.go:365) — rendered verbatim on the completion card by
  `formatTaskCompletedMessage`. Provenance by design; cosmetic, not a verdict defect.
- `scratch-rig-20261204-191156` pending-write-direct: the revision turn ran ~1.5s
  with ZERO `tool.execution.*` events — a genuinely empty ledger — so the terminal
  "even after a retry" rejection is the gate working as designed (pin 2's shape).

## Bench result (acceptance run, post-fix)

`scratch-rig-20261205-134056` (daemon built from this tree,
`bin/meept-daemon` @ the pin commit's tree):

- **session-workdir-bound: PASS** (file_contains + exit_zero, both true)
- **pending-write-direct: PASS**
- 7/9 tasks pass. The two fails (`tool-hint-coder-maps-coder`, `bus-trace-arrives`)
  are model-output variance on the shared 8B rig model: `tool-hint` wrote 8 bytes
  (trailing newline) which the brittle Go-anchored `^hint ok$` cannot match
  (Go `$` is end-of-text without `(?m)`; historically passed only when the model
  wrote 7 bytes), and `bus-trace-arrives` wrote wrong content ("the tool ran, but
  the result came back as raw data"). Both file_write executions SUCCEEDED with
  valid evidence — the review lane approved them correctly; the failures are
  checker-strictness/content, pre-existing and unrelated to #234.

Package gate: `go test -count=1 ./internal/agent/` → ok (107s). gofmt clean, go vet clean.

## Commits

- meept (main): `0ce0a8bcc` — `test(agent): #234 pins — revision-lane file executions pass review; zero-ops across both lanes still rejected`
  (explicit path: `internal/agent/review_evidence_gate_issue234_test.go`; pre-commit gates green)
- meept-bench (main): `118449b` — `fix(suite): session-workdir-bound pattern accepts scratch-rig worktree roots`
  (explicit path: `suites/regression.json`)
- Note: the commit was delayed ~50 minutes by a sibling session's in-progress
  `plan/context-engineering` merge on the shared main (conflict in
  `e2e/manifest.json`, MERGE_HEAD held 13:37→14:2x). The merge concluded
  (`41e2c5060`); my staged file was unstaged out of their merge index during the
  wait and committed cleanly after. No sibling files touched.

## Files

- Added: `internal/agent/review_evidence_gate_issue234_test.go` (pins 1+2, red-proofed)
- Changed (bench repo): `suites/regression.json` (one pattern line)
- No production code changed — none was needed; the ledger scoping the issue
  hypothesized is already correct on main, and the pins lock it.
