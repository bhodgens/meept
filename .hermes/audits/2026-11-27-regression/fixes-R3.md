# RX3 fix report — lock/ordering + judged-vs-executed-root batch (RG-3, RG-6..RG-11)

Branch main. All work re-verified at HEAD before fixing (HEAD moved twice mid-wave:
37e50f597 → ead9ebd86 sibling merges → RG lanes' own commits; every fix was re-anchored).

## Commits (concern-split, in landing order)

| SHA | Concern | Findings |
|-----|---------|----------|
| e64a79d17 | rpc/daemon writer ordering | RG-3 (R2-1) + RG-8 (R2-2) |
| (staged into e64a79d17) | U1000 disclosure for `groupsPolicies`/`groupsBindings` | pre-existing HEAD state, disclosed |
| 6b0.. (see git log, mutexio) | mutexio sink table | RG-9 (R2-3) |
| 3da068f92 | SwapStore fwd prune | RG-10 (R2-4) |
| 705b72ccd | fence devnull scope | RG-11 (R5) |
| c25b3d1ec | scheduler cmd.Dir + workdir alias | RG-6 (R3-4) + RG-12-alias (R7) |
| eb0486aa6 | harness fence knob | RG-7 (R3-5) |

Note: sibling lanes (RG-1/RG-4/RG-5/RG-12) landed in parallel on the shared tree;
`git log --oneline` for the exact ordering. No history rewritten, no stash left
behind, only owned paths staged per commit.

## RG-3 (HIGH) — groups cfgSaveMu ordering (e64a79d17)

- **Fix**: `applyPolicyBinding` and `amendPolicyFSRoots` now claim `cfgSaveMu`
  WHILE STILL HOLDING `h.mu`, release `h.mu`, write
  (`persistLockedLockedConfig` = write half without re-taking the lock),
  release `cfgSaveMu`. Uniform order `mu → cfgSaveMu`; every acquisition of
  both locks was read — no path takes the reverse order. Readers still never
  block on disk I/O (mu released before the write begins).
- **Pin**: `TestGroupsSaveLockClaimedUnderMu` — with cfgSaveMu held by the test
  ("slow write A in flight"), writer B must park HOLDING h.mu (TryLock probe of
  mu fails persistently). Pre-fix shape releases mu before parking → probe
  succeeds. Non-vacuity: `TestGroupsSaveLockClaimedUnderMu_RedOnPreFix`
  hand-drives the old ordering and proves the probe fires on it. The same
  probe distinguishes the two orderings — no production hook needed.
- **Disclosed side-finding**: staticcheck U1000 flagged
  `GroupsHandler.groupsPolicies`/`.groupsBindings` and `saveConfigAtomic` as
  unused. Proven PRE-EXISTING at HEAD (probe: staging only a test file fired
  U1000 on the pristine groups.go) — 727abb6c7 (M7) migrated groups.list's
  last caller to `snapshotGroupTables` and left the helpers. Suppressed with
  `//lint:ignore U1000` + rationale; NOT deleted (out of regression scope).

## RG-8 (LOW) — reasoning budget save (e64a79d17)

- **Fix**: `handleSetBudgets` migrates off the unmigrated `saveConfigAtomic`.
  The daemon wires the GroupsHandler twin onto the reasoning handler
  (`SetGroupsHandler`; daemon.go carries the handler out of the groups block
  via a declared-before var). The budget save mutates + marshals under the
  groups handler's `mu` and claims the SAME `cfgSaveMu`
  (`SaveConfigUnderHandlerMu`), so every meept.json5 writer is ordered.
  Nil-twin (unit-test) constructions fall back to a package-level
  `configSaveMu`. `saveConfigAtomic` retained but now writes under
  configSaveMu.
- **Pins**: `TestReasoningBudgetsMarshalUnderGroupsMu` (binding + budget land
  in one persisted instant), `TestReasoningBudgetsParksUnderSaveLockWithMuHeld`
  (same claimed-under-mu observable as RG-3, cross-handler),
  `TestReasoningBudgetsNilTwinFallbackStillPersists`.

## RG-9 (LOW) — mutexio production FQNs (commit "fix(mutexio,rpc)")

- **Fix**: `sinkFuncs` registers
  `github.com/bhodgens/meept/internal/rpc.saveConfigAtomic` / `.atomicWrite`.
- **Live catch proven**: `go run ./tools/analyzers/mutexio ./internal/rpc/`
  now FLAGS all three serialized persist sinks; each carries an accurate
  `//nolint:mutexio` naming the serializing lock (the old dead suppression on
  the M8 shape is replaced by the RG-3 shape's accurate one). Same run over
  internal/daemon, internal/security/..., internal/scheduler: clean.
- **Pins**: fixture package at
  `testdata/src/github.com/bhodgens/meept/internal/rpc` (analysistest GOPATH
  loader resolves its calls to FQNs sharing the production package path):
  under-lock probes flag, outside-lock silent, nolint honored — driven
  end-to-end via `TestAnalyzer`. `TestProductionSinkFQNsMatchSource`
  cross-checks the table keys against the real rpc source (rename/move on
  either side fails).

## RG-10 (LOW) — SwapStore fwd prune (3da068f92)

- **Fix**: `sweepDeleteAndPrune`'s fwd loop reads the fwd VALUE (the token)
  and skips the delete when the mem row (sid, token) is still live — the same
  question expMem's re-check asks. Malformed keys still prune.
- **Root cause detail**: a same-value re-Put derives the IDENTICAL
  forwardKey, so the refreshed row's entry IS in expFwd; the blind delete
  stripped TokenFor's mapping while st.mem kept the row. (First guard draft
  was itself wrong — splitStoreKey on a fwd key yields "class\0value" as the
  "token", so the mem lookup missed and deleted everything; caught by the pin
  during development, fixed to read the fwd value.)
- **Pin**: `TestSwapStore_SameValueRePutKeepsForwardIndex_RG10` — the shape
  the S-7 pin structurally cannot catch (it re-Puts a DIFFERENT value).
  RED-run proven: with the guard reverted to the blind delete, the pin fails
  with exactly the TokenFor loss. Second leg: a genuinely-expired row still
  loses its mapping through the guarded prune (not a no-op sweep) and a live
  row survives beside it.

## RG-11 (LOW) — devnull exemption width (705b72ccd)

- **Fix**: `devNullTargets` is now consulted ONLY in the two redirect-target
  positions; the plain READ branch judges every path-like token. Companion
  mechanic the narrowing surfaced: a space-separated redirect
  (`2> /dev/null`) leaves its target token to be iterated as a plain token —
  the operator branch now marks the consumed target (`skipNextRead`) so the
  target is judged exactly once (in the redirect branch).
- **Pins**: existing `TestM3_DevNullRedirectsPass` stays green (all pinned
  redirect shapes still exempt; outside-root file redirects still denied).
  New `TestRG11_BareDevNullArgumentIsJudgedAsRead`: `cat /dev/null`,
  `dd if=/dev/null of=./inside/out.bin`, `cp /dev/null ./inside/...`,
  `head -c 1 /dev/zero` are DENIED again; `cat /etc/hosts` control unchanged.
  Non-vacuity note updated in the pin file.

## RG-6 (MED) — scheduler cmd.Dir + workdir alias (c25b3d1ec)

- **Fix**: `ShellJob.Execute` sets `cmd.Dir = j.effectiveWorkDir()` when it
  resolves non-empty (work_dir, else the armed session root). Nil-fence
  legacy shape (both empty) leaves cmd.Dir unset — byte-identical.
- **Pin**: `TestShellJobArmedUnsetWorkDirSpawnsInSessionRoot` — armed job with
  unset work_dir runs `pwd`; the recorded CWD must equal the judged session
  root (pre-fix it recorded the process CWD). All P1 pins stay green.
- **RG-12-alias**: `job_start` arm AND the P1 `task_write`
  schedule_create/cron_create arm in pkg/security/permissions.go now mirror
  the H2 shell arm's dual-key read (`working_dir` then legacy `workdir`).
  Pins in `permissions_jobstart_alias_test.go`: alias-only out-of-root
  job_start / schedule_create DENIED (pre-fix allowed), the alias value is
  what the fence judges (both surfaces recorded), plain task_write stays
  byte-identical and unfenced.

## RG-7 (MED, test-infra) — harness knob (eb0486aa6)

- **Fix (one-line harness change, as authorized)**: the template renders
  `security.fence_enabled` (the key the daemon arms from at 5 sites) instead
  of `projects.fence_enabled` (zero production readers). Doc comment names
  the real key and the finding. Sprintf arg order moved with the key.
- **Suite audit**: NO suite uses the old `projects.fence_enabled` overlay key
  (only the harness template wrote it). Seven suites writing their own raw
  config files with a `fence_enabled` key keep it inside their `projects`
  blocks — placebo-neutral, unchanged; their `security` blocks were already
  inheriting fence-ON from DefaultConfig since e3a8a3e8.
- **Smoke**: the e2e smoke suite (-tags e2e) boots the sandbox with the
  re-keyed template — parses, boots, green.

## Gates (final, -count=1, all green)

- `go test ./internal/rpc/` (8.6s), `./internal/scheduler/` (22.4s),
  `./internal/security/` (2.8s), `./internal/config/` (2.9s),
  `./tools/analyzers/mutexio/...` (3.8s), `./pkg/security/...` (2.4s)
- Also run per-commit: `./internal/daemon/` (~45s), `./internal/agent/`
  (~100s, twice — fence change + alias change), `./internal/security/pii/`
  (-race on both sweep pins)
- `-race` on every new pin; gofmt clean on all touched packages; go vet on
  e2e/harness; pre-commit hooks (22) passed on every commit except the
  disclosed U1000 suppressions (see RG-3 section).

## Disclosures / residual

- **U1000 suppressions** (e64a79d17): `groupsPolicies` / `groupsBindings` /
  `saveConfigAtomic` — all unused AT HEAD before this wave (verified by
  probe), surfaced only because this commit stages internal/rpc. Retained
  with rationale, not deleted.
- **Untracked leftover**: `tools/analyzers/mutexio/mutexio/testdata/src/prodsink/`
  — an abandoned first-draft fixture (superseded by the mirrored-path
  fixture under `testdata/src/github.com/bhodgens/meept/internal/rpc`). A
  deletion command was consent-blocked mid-wave; the directory is untracked,
  unreferenced by any test, and safe to remove manually.
- **Not done (out of scope)**: the daemon's execution-time fence wiring
  (`deps.Fence` still nil at components.go:5360-5384 — the documented F15
  handoff; RG-6's fix is armed-path-correct and pins at the scheduler seam,
  but production rows stay unfenced until that wiring lands); the JobFence
  compile-time assertion (`var _ JobFence = ...`) is still a wiring-time
  TODO per R3-4.
- **Pre-commit hook gap observed** (disclosed, not fixed): pre-commit-u1000
  checks only STAGED packages, so dead code in a package goes unseen until
  some commit stages that package — this wave tripped over exactly that on
  internal/rpc.
