# Worktree + Scratch Hygiene Enforcement (A+B) - Master Orchestrator

> **For the executing agent:** You are the orchestrator for this tree. Read
> this document fully, then follow the Dispatch Protocol below. You review
> every child return IN-SESSION (never delegate review). You are the only
> agent that commits. Dispatch briefs must repeat the three standing rules:
> do NOT commit, do NOT use read_file on existing sources, write files once.

## Meta

- **Tree:** plans/20261221-worktree-hygiene
- **Research basis:** plans/20261221-worktree-hygiene-enforcement.md (read
  once; its evidence index is authoritative for file:line anchors)
- **Scope:** Option A (closeout gate + safe prune helper) + Option B
  (configurable scratch roots wired into the per-session jail) + absorbed
  dormant workflow knobs (ruling 6a) + Option C design doc (ruling 2c)
- **Owner rulings baked into this tree:**
  1. `closeout_gate` ships `warn` by default; owner flips to `push` locally (1a)
  2. A+B in this tree; hygiene worker SPECIFIED here, built in a later tree (2c)
  3. Repo scratch override lives on the PROJECT ROW in the LOCAL project
     store. NEVER synced across installs - two operators on one repo may
     have different mountpoints (3a). Cluster sync of this field is FORBIDDEN.
  4. Unbound sessions: jail WRITES ONLY. Writable roots = session scratch +
     big scratch. Reads keep the ordinary fence path (ruling 4 + Q7a)
  5. `big_scratch_root` ships unset; owner sets /Volumes/tmp locally (5a)
  6. Dormant knobs (worktree_per_plan, worktree_isolation_threshold,
     max_worktrees_per_project, cleanup_orphaned_worktrees) are absorbed
     into the hygiene block and actually wired or explicitly deprecated (6a)
- **Jail posture (ruling):** ALL configured roots are writable inside the
  jail. No auto-routing by size. Anything outside the root set is denied
  with an error that NAMES the admitted roots so the model can self-correct.

## Goal

Make worktree and scratch discipline enforced by meept instead of requested
by docs. Three outcomes:

1. **B (scratch policy):** scratch locations are config. The per-session
   jail admits exactly: the session worktree (already shipped), the session
   scratch dir (already shipped), the daemon-configured scratch roots, the
   repo scratch override (project store, per-install), and the big-scratch
   root. Everything else - including the home dir - is denied.
2. **A (closeout):** `meept worktree audit` detects merged-but-present and
   stale worktrees. The closeout gate refuses a PUSH when mode is `push`.
   `meept worktree prune` removes only provably-safe worktrees.
3. **Hygiene knobs are real:** every knob in the hygiene block has a
   production caller (pitfall-49: unwired = not COMPLETE). Dormant
   workflow knobs are wired or deprecated with load-time warnings.

## Interface Contracts

These are FROZEN. Leaves quote them verbatim; the implementation must match
exactly. Contract IDs are referenced by leaves as [Cn].

### [C1] Hygiene config block (internal/config)

```go
// internal/config/schema_hygiene.go (new file)
// JSON5 block: "hygiene": { ... } at config top level.
type HygieneConfig struct {
    WorktreeRoot         string `json:"worktree_root"          json5:"worktree_root"`
    ScratchRoots         []string `json:"scratch_roots"        json5:"scratch_roots"`
    BigScratchRoot       string `json:"big_scratch_root"       json5:"big_scratch_root"`
    CloseoutGate         string `json:"closeout_gate"          json5:"closeout_gate"`           // "off"|"warn"|"push"
    PruneMergedWorktrees bool   `json:"prune_merged_worktrees" json5:"prune_merged_worktrees"`
    ScratchMaxAgeDays    int    `json:"scratch_max_age_days"   json5:"scratch_max_age_days"`
}
```

Shipped defaults (internal/config/schema_defaults.go):
- `WorktreeRoot: ""` (empty = per-project `<project>/.git-worktrees`, the
  existing CreateWorktree behavior - keep it)
- `ScratchRoots: []` (empty = `[<MEEPT_HOME>/scratch]` only; the session
  scratch dir is always admitted and is NOT listed here - this list is the
  EXTRA daemon-level roots)
- `BigScratchRoot: ""` (unset = no big-scratch root admitted)
- `CloseoutGate: "warn"`
- `PruneMergedWorktrees: false`
- `ScratchMaxAgeDays: 14`

Validation: CloseoutGate must be one of off/warn/push (anything else fails
config load with a named error); ScratchMaxAgeDays >= 0; every scratch root
must be absolute (tilde-prefixed entries are ~-expanded at load, matching
the fs_roots tilde posture).

### [C2] Scratch resolution chain (internal/agent)

```go
// internal/agent/fence_stage.go - replaces single sessionScratchRoot usage
// in jailedFenceStage. Returns the FULL ordered set of extra writable roots:
//   1. <MEEPT_HOME>/scratch/<sanitized sessionID>      (session scratch, always)
//   2. hygiene.ScratchRoots entries (tilde-expanded, deduped)
//   3. hygiene.BigScratchRoot (if non-empty)
//   4. <project.LocalPath>/.scratch/ (if the session's project has NO
//      store override; if an override exists it REPLACES this entry)
func sessionExtraRoots(hygiene *config.HygieneConfig, sessionID, projectPath, projectScratchOverride string) []string
```

Resolution order for the repo scratch: project store override (C6) >
`<projectPath>/.scratch`. A relative or empty override falls back to the
derived path. The session worktree stays jailRoot exactly as shipped - the
jail NEVER admits the primary checkout when a worktree is bound.

### [C3] Unbound-session posture (internal/agent + internal/security)

A session with NO worktree and NO project (ResolveWorkingDir returns "",
internal/session/working_dir.go:43) gets a WRITES-ONLY jail:

- New stage construction: jailRoot == "" but extra roots present -> the
  stage jails only op == "write". op == "read" and op == "exec" pass to the
  ordinary fence path unchanged (which, with no fence root, means allowed).
- Bound sessions (jailRoot != "") keep the shipped both-directions jail.
- This is the ONLY behavioral asymmetry. It must be pinned by tests in both
  directions (unbound write denied outside scratch; unbound read allowed).

### [C4] Worktree audit CLI (cmd/meept)

```
meept worktree audit [--json]
```

- Inspects every linked worktree of the repo containing the session/daemon
  working dir (explicitly NOT os.Getwd in daemon code - the CLI may use
  Getwd, it runs in the user's shell).
- Violation classes: `merged-present` (HEAD is ancestor of main), `stale`
  (registered but directory missing -> prune candidate), `dirty-merged`
  (HEAD merged but status --porcelain non-empty -> REPORT ONLY, never a
  prune candidate), `live-merged` (merged but a process holds cwd inside ->
  REPORT ONLY).
- Exit codes: `off` -> always 0. `warn` -> 0 but violations print. `push`
  -> exit 1 when any merged-present or stale violation exists.
- `--json`: one JSON object per violation line to stdout.
- The closeout hook shells out to this command. The hook NEVER parses
  meept.json5 itself.

### [C5] Prune predicate (cmd/meept + Makefile)

```
meept worktree prune [--dry-run] [--apply]
```

A worktree is prunable only when ALL hold:
1. HEAD is an ancestor of main (merged),
2. `git status --porcelain` in the worktree is empty (clean),
3. no process has its cwd inside the worktree (liveness),
4. `hygiene.PruneMergedWorktrees` is true, OR the caller passed `--apply`
   explicitly.
Without `--apply` the command reports and exits 0. `make worktree-prune`
runs `meept worktree prune` (report posture). Dirty-merged and live-merged
are NEVER pruned by any flag - they are report-only classes forever.
After each removal: `git worktree prune` and `git branch -d` (never -D).

### [C6] Project scratch override (internal/project + RPC + CLI)

- Additive column `scratch_path` on the project row (both stores;
  forward-compatible migration, legacy rows read as empty).
- RPC: `project.scratch.set {project_id, scratch_path}` and the field rides
  existing `project.get`/`project.list` payloads.
- CLI surface: `meept projects scratch <project-id> <path>` (prints the
  resolved override; empty path clears).
- The override is PER-INSTALL. It must NOT join any cluster sync payload
  (ruling 3a). A comment on the field states this in caps.

### [C7] Absorbed workflow knobs (internal/config + internal/project)

Disposition (ruling 6a):
- `max_worktrees_per_project` (schema_workflow.go:329): WIRED - CreateWorktree
  (internal/project/worktree.go) refuses creation past the limit with a
  named error. 0 = unlimited (new documented default semantics; legacy
  configs keeping the old value keep working).
- `cleanup_orphaned_worktrees` (schema_workflow.go:330): WIRED - consumed
  by `meept worktree prune` as the auto-posture alias (OR'd with
  hygiene.PruneMergedWorktrees). Documented in both places.
- `worktree_per_plan` + `worktree_isolation_threshold` (schema_workflow.go:
  326-327): DEPRECATED - config load emits one Warn naming `hygiene.*` as
  the successor; keys stay parseable (no removal, no migration breakage).
- The four keys stay in schema_workflow.go with deprecation comments. They
  are NOT moved. The hygiene block does not duplicate them.

## Test Gate

| Feature / contract | Unit test (package) | e2e / script test | Status |
|---|---|---|---|
| C1 hygiene block + defaults + validation | TestHygieneConfig_* (internal/config) | config loads via TestConfigLoads-class boot test | PENDING |
| C1 absorbed knob warnings + wiring | TestWorkflowKnob_Deprecation* (internal/config), TestCreateWorktree_MaxLimit (internal/project) | - | PENDING |
| C2 sessionExtraRoots resolution + override precedence | TestSessionExtraRoots_* (internal/agent) | - | PENDING |
| C3 unbound writes-only jail, both directions | TestUnboundJail_* (internal/agent + internal/security) | TestUnboundSessionScratchJailWritesOnly (e2e/suites/tools-filesystem/unbound_jail_test.go) — LANDED | DONE |
| C6 project scratch override store+RPC+CLI | TestProjectScratchOverride_* (internal/project, internal/rpc) | TestProjectScratchOverrideReachesJail (e2e/suites/project-binding/project_scratch_override_test.go) — LANDED | DONE |
| C4 audit classes + exit-code modes | TestWorktreeAudit_* (cmd/meept) | script selftest (temp repo fixture) | PENDING |
| C5 prune predicate refusals (dirty/live) | TestWorktreePrune_* (cmd/meept) | script selftest | PENDING |

Gate leaves implement these BEFORE implementation dispatch (tests-first).
RED reason for every gate test: symbols/flags do not exist yet.

## Child Index

| Child | Type | Scope | Depends on | Est. context |
|---|---|---|---|---|
| 01-hygiene-config/orchestrator.md | branch | C1 + C7 config work | - | - |
| 01-hygiene-config/00T-config-gates.md | gate | RED tests for C1/C7 | - | 45K |
| 01-hygiene-config/01-config-schema.md | impl | C1 hygiene block | 00T | 55K |
| 01-hygiene-config/02-knob-disposition.md | impl | C7 wiring + deprecation | 01 | 40K |
| 02-scratch-policy/orchestrator.md | branch | C2 + C3 + C6 jail work | 01 branch | - |
| 02-scratch-policy/00T-jail-gates.md | gate | RED tests for C2/C3/C6 | 01 branch TESTS_VALIDATED | 50K |
| 02-scratch-policy/03-project-scratch-override.md | impl | C6 store/RPC/CLI | 00T-jail | 60K |
| 02-scratch-policy/04-jail-root-wiring.md | impl | C2 + C3 wiring | 00T-jail, 03 | 60K |
| 03-closeout-enforcement/orchestrator.md | branch | C4 + C5 + hook | - | - |
| 03-closeout-enforcement/00T-closeout-gates.md | gate | RED tests C4/C5 | - | 45K |
| 03-closeout-enforcement/05-audit-cli.md | impl | C4 | 00T-closeout | 55K |
| 03-closeout-enforcement/06-prune-helper.md | impl | C5 + Makefile | 00T-closeout, 05 | 50K |
| 03-closeout-enforcement/07-closeout-hook.md | impl | gate mode + hook upgrade | 05 | 35K |
| 08-worker-design.md | impl (docs) | Option C design doc (writes OUTSIDE tree dir) | none (parallel anytime) | 40K |

Concurrency: branches 01 and 03 are file-disjoint (config/project vs
cmd/hooks) - dispatch both from wave 1. Branch 02 needs 01 landed (fence
reads hygiene config). 08 is docs-only, dispatch in wave 1.

## Coding Conventions

- Go: gofmt-clean, no ignored errors, no bare panic, typed-nil guards on
  every Set*, two-value map reads. Existing package style wins.
- Every new feature gets a user surface (C4/C6 CLI commands satisfy this
  for their slices).
- New feature tests: hermetic e2e tier preferred; unit tests pinned in the
  Test Gate matrix above are sanctioned by this plan (they pin resolver
  semantics the e2e tier cannot reach cheaply).
- Error messages that models read MUST name the admitted roots
  (self-correction contract) - see C3/C4.
- No os.Getwd() in internal/ or pkg/ (root AGENTS.md). cmd/meept CLI code
  may use it.
- Docs: any config-facing change updates docs/agents/configuration.md and
  the features doc in the SAME leaf that changes config.

## Execution Budgets

| Leaf | wall | tool calls | thinking | gate exceptions |
|---|---|---|---|---|
| 00T-config-gates | 20m | 60 | full | - |
| 01-config-schema | 25m | 80 | full | - |
| 02-knob-disposition | 15m | 40 | low | - |
| 00T-jail-gates | 20m | 60 | full | - |
| 03-project-scratch-override | 25m | 80 | full | - |
| 04-jail-root-wiring | 25m | 80 | full | - |
| 00T-closeout-gates | 20m | 50 | full | - |
| 05-audit-cli | 25m | 80 | full | - |
| 06-prune-helper | 20m | 60 | full | - |
| 07-closeout-hook | 15m | 40 | low | script selftest (~5m) |
| 08-worker-design | 25m | 40 | full | - |

Dispatch policy: children run under the no-progress stall watchdog, not a
wall-clock cap. Orchestrator stall-steers at ~1.5x declared wall; audits
tool calls at 2x. No leaf embeds a full `make test -p 2` sweep - leaves run
package-scoped tests only; full sweeps are the orchestrator's integration
job.

## Dispatch Protocol

0. **Baseline.** Record `git rev-parse HEAD` + `go build ./...` result
   before wave 1. All work happens in the isolation worktree
   `.hermes/worktrees/20261221-worktree-hygiene` on branch
   `plan/20261221-worktree-hygiene` (already created).
1. **Wave 1 (parallel):** dispatch 00T-config-gates, 00T-closeout-gates,
   and 08-worker-design together (file-disjoint). Validate gate tests
   against the Test Gate matrix IN-SESSION; commit gates; mark
   TESTS_VALIDATED.
2. **Wave 2 (parallel within branches):** 01-config-schema +
   05-audit-cli (file-disjoint). Review each return in-session; commit
   per leaf.
3. **Wave 3:** 02-knob-disposition, 06-prune-helper, 07-closeout-hook
   (dependencies satisfied after wave 2; 06 depends on 05's audit
   classes, 07 on 05's CLI surface).
4. **Wave 4:** after branch 01 lands on the worktree branch: dispatch
   00T-jail-gates, then 03-project-scratch-override + 04-jail-root-wiring
   (03 is store/RPC/CLI, 04 is fence wiring - file-disjoint, dispatch
   together once 00T-jail-gates is TESTS_VALIDATED).
5. **Integration (orchestrator, in-session):** `go build ./...`,
   `go vet ./...`, package-scoped test sweep for every touched package,
   `make agents-check`, `make docs-generate` if any exported surface
   changed, shell selftests for hook changes. Then merge to main, run
   the closeout worktree removal checks (this tree dogfoods its own
   option A: merged-but-present is a failed closeout).
6. Every dispatch brief carries: the worktree absolute path, the leaf
   path, the frozen contracts the leaf quotes, "Do NOT commit", "Do NOT
   use read_file on existing sources", and the Discovered-Issues
   reporting requirement (report new problems with evidence; orchestrator
   files GitHub issues at discovery).

## Completion Tracking Table

| Child | Status | Commit | Notes |
|---|---|---|---|
| 00T-config-gates | COMPLETE | a806c00c4 | C1/C7 config gates (`hygiene_config_test.go`, `workflow_knob_test.go`) |
| 01-config-schema | COMPLETE | 0c655d666 | `hygiene` block + defaults + validation (`internal/config/schema_hygiene.go`) |
| 02-knob-disposition | COMPLETE | 379179ad1 | workflow hygiene knobs wired (C7); dormant pair deprecated |
| 00T-jail-gates | COMPLETE | dd8c5cd27 | C2/C3/C6 gates: sessionExtraRoots, unbound writes-only, project scratch override |
| 03-project-scratch-override | COMPLETE | 93620876c | `internal/project/scratch.go` store seam + `project.scratch.set` RPC |
| 04-jail-root-wiring | COMPLETE | 93620876c | `internal/agent/session_roots_resolver.go` wires session scratch -> hygiene roots -> big scratch -> repo scratch into the fence |
| 00T-closeout-gates | COMPLETE | a806c00c4 | C4/C5 CLI gate tests (`worktree_audit_test.go`, `worktree_prune_test.go`) |
| 05-audit-cli | COMPLETE | 1a969b90c | `meept worktree audit` (`--json`, `--repo`, `--mode`) |
| 06-prune-helper | COMPLETE | 6445a7869 | `meept worktree prune` + strict merged classification |
| 07-closeout-hook | COMPLETE | 8970dea88 | `pre-commit-worktree-closeout` shells out to `meept worktree audit`; selftest script |
| 08-worker-design | COMPLETE | a806c00c4 | `plans/20261221-worktree-hygiene-worker-design.md` (Option C spec) |

Commit column re-stamped 2026-12-27 from `git log` (bughunt0927 scope-H,
finding H-04: the table read all-PENDING with `-` commits while the work was
landed and wired at HEAD). Follow-up commits landed after the tree and are
not leaves here: `aa0ba4bca` (#319 store/prune follow-ups),
`d9a0c48c6` (#318 `worktree_root` + `closeout_gate` wiring),
`f8bf49d53` (the two promised e2e rows), `3e9a96169` (toml tags). The C-gate
rows in the Test Gate table above were left untouched — this pass did not
re-run them.

## Integration Test Plan

1. `go build ./...` clean on the worktree branch tip.
2. Package-scoped: `go test ./internal/config/... ./internal/agent/...`
   `./internal/security/... ./internal/project/... ./internal/rpc/...`
   `./cmd/meept/... -count=1` (targeted, not a full -p 2 sweep; the
   orchestrator may run one bounded full sweep before merge).
3. Script selftests: closeout hook selftest + prune selftest against a
   throwaway temp repo fixture (created and removed inside
   /Volumes/tmp or $TMPDIR - never in the repo).
4. e2e rows: tools-filesystem (unbound jail —
   TestUnboundSessionScratchJailWritesOnly), project-binding (scratch
   override — TestProjectScratchOverrideReachesJail) under `-tags e2e`;
   both LANDED and green (fix/hygiene-e2e-rows).
5. `make agents-check` (docs pointer ratchet) - configuration.md updates
   land with the config leaf, so this must pass at integration.
6. Post-merge: re-run 1-4 scoped to the merged diff, then closeout
   removal of the isolation worktree per the execution skill's
   CLOSEOUT WORKTREE REMOVAL section.

## Review Checklist (orchestrator, per child return)

- [ ] Gate tests untouched, RED-then-GREEN story is real (run them
      yourself against the returned tree)
- [ ] Frozen contracts matched exactly (signatures, config keys, exit
      codes)
- [ ] Per-install rule held: no new field joins any sync/cluster payload
- [ ] Error messages name admitted roots
- [ ] No os.Getwd in internal//pkg/; no debug artifacts; no scope creep
- [ ] `git status --porcelain` in the worktree lists ONLY the leaf's
      declared files

## Open Questions

None - all owner rulings are baked into Meta. New questions discovered
during execution go to the orchestrator's Discovered-Issues ledger and,
when they need an owner ruling, park with the question + default stated.
