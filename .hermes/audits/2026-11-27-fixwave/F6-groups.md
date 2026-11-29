# F6 — groups.go lock discipline (M7/M8) + mutexio sink table

**Status: COMPLETE** (2026-11-27, fixwave F6 lane)

## Commits

| Commit | Scope |
|---|---|
| `727abb6c7`* | M7+M8: internal/rpc/groups.go one-lock list snapshot + marshal-under-lock/write-outside persist; pins in groups_race_test.go + groups_persist_lock_test.go |
| `62c4e648d` | mutexio sink-function table (sinkFuncs) + fixtures in tools/analyzers/mutexio |

\* **Message mismatch (important):** the M7/M8 code rides commit `727abb6c7`
whose message reads "fix(daemon,config): messaging skew inherits voice on
negative values (L17)…". Cause: a sibling fixwave session ran `git commit`
concurrently; its path-limited commit (`-- internal/daemon …`) raced my
`git add` + commit window and swept my staged groups.go/groups_race_test.go/
groups_persist_lock_test.go into its index before my hook run completed. The
alternative was a history rewrite on a tree with ~8 live sibling sessions —
rejected. The groups changes are recoverable by content:
`git show 727abb6c7 -- internal/rpc/groups.go`. The commit message does not
describe the M7/M8 half; noted here as the authoritative record.

## M7 (D-1) — groups.list one-lock snapshot

- `snapshotGroupTables()` copies policy + binding tables under ONE `h.mu`
  acquisition (groups.go). `handleList` uses it; `groupsPolicies`/
  `groupsBindings` remain as thin single-table wrappers for any other readers
  (none existed outside groups.go — grep-verified).
- Pin: `TestGroupsListSnapshotAtomic` (groups_race_test.go) — a goroutine
  define+assigns a unique policy per round while the test runs 300 lists;
  every response must have each binding's policy present in the SAME
  response's policy table. Fails under the old per-table-lock shape
  (mixed-instant response), passes under the snapshot.

## M8 (D-2) — marshal under lock, write outside

- `applyPolicyBinding` / `amendPolicyFSRoots`: table mutation AND
  `marshalConfigJSON` (pure-CPU `json.MarshalIndent`) under `h.mu`; file
  write moved OUTSIDE via new `persistConfigAtomic(data)` — which takes the
  NEW `h.cfgSaveMu` so two interleaved mutations can never land writes out
  of order (last-mutation-wins preserved; this replaces the ordering the
  old single-mutex version got accidentally).
- Pins (groups_persist_lock_test.go):
  - `TestGroupsPersistOutsideLock` — file bytes == a marshal of the live
    post-mutation config; 8 concurrent writers lose no binding (writer
    serialization); file equals the post-join live marshal.
  - `TestGroupsPersistDoesNotBlockOnTableLock` — write completes while
    another goroutine holds `h.mu`.
- Evidence shape: structural pins + plain `-race` run of the concurrent
  writer suite (stated per task instructions as acceptable).

## mutexio sink table (M8 analyzer half)

- `sinkFuncs`: FQN-keyed table of receiver-less wrapper functions; checked in
  `checkRange` for BOTH callee shapes — plain idents
  (`saveConfigAtomic(path, cfg)`, the exact internal/rpc spelling) and
  package-qualified selectors (`pkg.SaveConfigAtomic`). Types-resolved;
  `funcHasNoReceiver` gate so a same-named METHOD never matches;
  `clean/sink_funcs.go` pins the wrong-package name-twin negative.
- Fixtures: bad/ bare-callee + deferred-unlock must-flag shapes;
  clean/ wrong-package negative; sinkprobe/pkg GOPATH-style qualified-callee
  fixture. analysistest suite green.
- **Live catch:** with the table armed, `go vet -vettool=bin/mutexio
  ./internal/rpc/` immediately flagged `persistConfigAtomic`'s
  `atomicWrite` under `cfgSaveMu` — suppressed with the documented trailing
  `//nolint:mutexio` + rationale (the lock exists to serialize that exact
  write; `h.mu` never held there). This is the analyzer working as intended,
  demonstrated on the very class it was added for.

## Gates

- `go test -count=1 ./internal/rpc/ ./tools/analyzers/mutexio/...` — green
  (re-verified after both commits; `-race` variant also green earlier).
- pre-commit 22-gate suite — green on `62c4e648d`; green on the groups work's
  content (rode `727abb6c7`'s gate run).
- `make mutexio` baseline: exit 0 on the full tree post-fix (the previous
  silence on internal/rpc is now a real detection capability, not a hole).

## Residuals / not mine

- Shared-tree debris observed and left alone: `437197b6` staging, the
  gh-186 merge (resolved + committed as `3f628d4f7` before my scope began),
  unrelated siblings' WIP in internal/agent, internal/daemon, pkg/security.
- `probe5_test.go` scratch file removed; `/tmp/sinkprobe*` probe trees are
  out-of-tree scratch.
