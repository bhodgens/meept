# F3 — Fence lanes (H4) + skill-context default flip (H5)

Fix wave 2026-11-27, scope F3. Base at dispatch: HEAD ~43719b6 (tree mid-merge);
both commits landed on post-merge main. Branch: main. No pushes made.

## Disposition

| Finding | Verdict | Commit |
|---|---|---|
| H4 / S-3 (voice+employee lanes unfenced) | FIXED | 9d4d24eef |
| H5 / A-3 (index-only default vs jail) | FIXED | 94ac288e9 |

## Commit (a) — 9d4d24eef (H4)

The audit's preferred Manager seam was authorized (grep of `git log --all
--since=2026-11-26 -- internal/agent/manager.go` showed no other owner).

- `internal/agent/manager.go`: `Manager.SetSessionFenceFactory` +
  arm in `GetOrCreateWired` via `composeLoopFence`. Fail-closed posture:
  unwired store / unknown session id -> fence ON; nil-base template gets a
  fresh empty base before compose (composeLoopFence refuses nil, which
  would have silently left the loop unfenced).
- `internal/daemon/components.go`: manager factory wired (fifth arm site);
  same mint passed to `WireVoiceDeps.FenceFactory`.
- `internal/daemon/voice_wiring.go`: `WireVoiceDeps.FenceFactory` ->
  `VoiceEmployeeDeps` -> `loopTurnRunner.fenceFactory`.
- `internal/daemon/voice_employee.go`: belt-and-suspenders arm in
  `loopTurnRunner.Run` (manager-without-factory case, gated by
  `FenceStageSet`); `employeeTurnClone` takes the fence seam (nil = legacy).
  No `--nofence` lookup on the clone path (no session store in the runner;
  fence stays ON).
- `internal/daemon/employee_service_adapter.go`: adapter carries the seam
  (`WithEmployeeFenceFactory`), forwards to the clone.
- `pkg/security/permissions.go`: `FenceStageSet()` (nil-safe, respects the
  typed-nil SetFence guard).

NOTE: a sibling commit (ac3888802, lane L17/L18) absorbed the
`WireVoiceDeps.FenceFactory` field + security import when its pathspec
swept `voice_wiring.go` during the index race it disclosed in its own
message. The pass-through (`FenceFactory: deps.FenceFactory` in
WireVoiceEmployee) is mine in 9d4d24eef. Attribute accordingly; no hunks
re-committed.

Pins (probe-verified: disabling the arm/flip makes each FAIL, restore
byte-identical via diff):
- `TestManager_GetOrCreateWired_ArmsSessionFence` (in-root write passes,
  out-of-root denied, stage present), `_NoFactoryLegacy`, `_NoFenceOverride`,
  `_CachedLoopUnchanged` — internal/agent/manager_fence_arming_test.go (new).
- `TestEmployeeTurnClone_ArmsFence` (jail armed on the throwaway clone,
  template untouched), `_NilFenceLegacy`,
  `TestVoiceLoopTurnRunner_ArmsFence` (real Manager + GetOrCreateWired
  resolution denies out-of-root writes) — internal/daemon/
  voice_employee_fence_test.go (new).
- `TestFenceStageSet_NilSafeAndTracksSetFence` — pkg/security/
  fence_stage_set_test.go (new).
- Existing callers updated for the new signature:
  employee_toolfilter_nonvoice_test.go, voice_employee_clone_test.go.

mutexio gate: the NoFence lookup had to move BEFORE `m.mu.Lock()` in
GetOrCreateWired (no store I/O under the manager mutex) — a `//nolint`
suppression was rejected in favor of the real fix.

## Commit (b) — 94ac288e9 (H5)

Smallest-diff inversion: `SkillContextEagerBodies` replaced by
`SkillContextIndexOnly` (zero value false = eager bodies default). Only
in-tree references were the field itself + loop.go's branch + the old pin;
no config plumbed the old flag (grep-verified), so nothing else flips.

- `internal/agent/loop.go`: branch inverted, comment block restated (new
  posture + fence coupling warning).
- `internal/agent/prompt_ambient_context_test.go`:
  `TestSkillContextEagerBodiesDefault` (default reads bodies, Loads>0) +
  `TestSkillContextIndexOnlyOptOut` (flag set = index entries, Loads==0,
  telemetry half carried).
- `internal/agent/skill_context_jail_coupling_test.go` (new): required pin
  — default-config FENCED loop refuses out-of-root file_read through the
  central pipeline (RuleSource=fence), in-jail reads stay open.
- `config/meept.json5`: additive comment above [skills] only.
- `docs/workflows/context-firewall.md`: posture bullet restated
  (feature-docs gate requirement).

## Gates (re-run by this lane at final HEAD, not trusted from earlier runs)

- `go build ./...` green.
- `go test -count=1 ./internal/agent/` green (2 runs; two transient reds
  mid-session were sibling WIP: planner_interview scangate + M3
  command-scan pins — both green at final HEAD, owners landed them).
- `go test -count=1 ./internal/daemon/` green (2 runs).
- `go test -count=1 ./pkg/security/` green.
- Pre-commit hooks: all 22 passed on both commits (mutexio required one
  real fix, above; no --no-verify used).

## Disclosure ledger

1. BEHAVIOR FLIPS the owner should veto-check: (a) voice/employee turns
   are now jailed to their session root (revert lever: don't wire
   `Manager.SetSessionFenceFactory` in components.go, or
   `security.fence_enabled=false`); (b) skill bodies ride prompts by
   default again (~token cost: up to MaxSkillContextTokens=4000/turn;
   revert lever: `SkillContextIndexOnly=true` on the agent config, or
   re-invert the loop.go branch). Both are product-default changes made
   under fix-wave authorization (H4/H5 fix directions prescribed the
   flips).
2. Ac3888802 absorbed my `WireVoiceDeps.FenceFactory` field hunk (see
   NOTE above) — disclosed, not re-committed.
3. The voice belt-and-suspenders arm runs `composeLoopFence` once per
   turn when the runner holds a factory but the loop lacks a stage. On
   the production wiring (manager factory wired) it's a no-op
   (`FenceStageSet` short-circuits); cost only exists on mis-wired/test
   managers, by design.
4. `employeeTurnClone` fence has no `--nofence` path (no session store on
   the runner). If an operator wants `--nofence` to cover employee
   adapter turns, the seam needs a store — left as a named follow-up,
   not a silent gap: the fence fails CLOSED today.
5. Untouched by scope (verified): `internal/agent/executor.go`,
   `pkg/security` beyond the additive FenceStageSet, dispatcher.go,
   internal/plan/*, internal/employee/*.
