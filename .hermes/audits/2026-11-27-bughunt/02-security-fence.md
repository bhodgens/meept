# 02 — Security fence / session jail / permission rule-engine audit

**Window:** `944b0f48..70c79cff` (HEAD = 70c79cff). Read-only; nothing in the tree was modified.
**Scope:** internal/security, pkg/security, the executor fence stage (internal/agent/executor.go), fence arming (internal/agent/fence_stage.go, handler.go, dispatcher.go), the step-job lane (internal/daemon/components.go AgentJobProcessor), the scheduler shell guard (M18), the config duration preprocessing.

Commits fully diffed (non-test files): 9f17e855, f27d54aa, b94e65fe, 20a12192, 016a8ca8, 745cd5e9, 8829dccc, 16360c0a, e3a8a3e8, 9d9eaa1b (handler.go half). HEAD reads: internal/security/fence.go (full), internal/agent/fence_stage.go (full), pkg/security/permissions.go 200-836, internal/security/pii/store.go (full), internal/security/engine.go 740-850, pkg/security/groups_backstop.go (protected/resolve), internal/rpc/groups.go 340-840, internal/config/json5_loader.go 100-260, internal/tools/builtin/{filesystem,shell,git_*,remember,resolve,office_docx}.go (relevant funcs), internal/daemon/components.go fence sites.

Severity key: **HIGH** = live jail bypass or prod-breaking over-block on the default posture; **MED** = live but needs a specific shape/operator knob; **LOW** = latent / hardening.

---

## Findings

### S-1 — HIGH — Shell tool is denied for EVERY session under the default-on fence (`workdir` vs `working_dir` key mismatch + `"."` jailed against daemon CWD)

**File:line (HEAD):**
- `pkg/security/permissions.go:718-730` — the `shell_execute` fence arm reads `details["workdir"]` and maps empty to `"."`.
- `internal/tools/builtin/shell.go:221` — the tool's actual arg key is `args["working_dir"]`.
- `internal/security/fence.go:350` — `CheckCommand` calls `fc.CheckPath(workDir, "exec")` first; `checkPath` (`fence.go:267`, `280-291`) Abs-resolves `"."` against the **daemon process CWD** and then applies the jail test.

**Evidence:**
```go
// permissions.go:718
workDir := details["workdir"]        // shell tool never sets this key (it uses "working_dir")
if workDir == "" { workDir = "." }
if err := fence.CheckPath(workDir, "exec"); err != nil { fenceErr = err } else { fenceErr = fence.CheckCommand(details["command"], workDir) }
```
```go
// shell.go:221
if wd, ok := args["working_dir"].(string); ok && strings.TrimSpace(wd) != "" {
```
No code anywhere sets `details["workdir"]` (grep `\[\"workdir\"\]\s*=` → zero non-test hits; only `executor.go:2462` reads the name for a log attr). So the fence always evaluates `"."`.

**Why bug:** Two independent defects compose:
1. **Over-block (regression made live by e3a8a3e8).** `fence_enabled` defaulted `false` until e3a8a3e8 flipped it to `true` in `DefaultConfig()` and `config/meept.json5:634,841`. With the jail live, `CheckPath(".", "exec")` → `filepath.Abs(".")` = daemon CWD (e.g. `/Users/caimlas/git/meept` when launched via `make && ./bin/meept-daemon -f`) → `pathWithin(daemonCwd, jailRoot)` is false for any session rooted elsewhere → `ErrOutsideSessionRoot`. **Every `shell` call on every session is refused at the permission stage**, regardless of command or the tool's own correctly-resolved working dir. The e2e harness boots with `fence_enabled: false` (`e2e/harness/daemon.go:303`) and no e2e suite sets it true (grep `"fence_enabled": *true` in `e2e/` → 0 hits), so no gate exercises the shell arm under the jail. The in-window pins (`fence_jail_test.go`, `stepjob_dir_test.go:199`) only probe `file_write`.
2. **Bypass when the model supplies `working_dir`.** Because the arm reads the wrong key, a call `shell{command:"cat /etc/hosts", working_dir:"/etc"}` is fenced with `workDir="."` → (with defect 1 fixed or daemon CWD inside the jail) the **workdir boundary is never checked**. The command-token scan still runs on `command`, but the tool runs in `/etc` (shell.go:221-226 resolves and returns it; no per-tool fence in the daemon since leaf 01 T3). Relative command paths then resolve under the attacker-chosen dir.

**Introducing commit:** key mismatch is pre-window (7897037b, 2026-10-31), but it was inert because the fence stage was never armed; **e3a8a3e8 made it live** by flipping the default. Not reported as a pre-window issue — the window commit is what put it on every production session.

**Fix shape:** (a) `permissions.go` shell arm: read `details["working_dir"]` with `workdir` as legacy fallback (or have the executor inject the resolved `tools.WorkingDirFromContext(ctx)` into `details["workdir"]` when the arg is absent, mirroring the e3a8a3e8 path normalization); (b) `jailedFenceStage.CheckPath` / `FenceChecker.checkPath` must treat `"."`/`""` as "effective cwd = jail root" the way `GroupFenceStage.isEffectiveWorkDir` does (`fence_stage.go:288`), or the permissions arm must substitute the session dir before calling the fence. Add a pin: jailed stage + `shell{command:"true"}` with no `working_dir` must be ALLOWED; `shell{..., working_dir:"/etc"}` must be DENIED.

---

### S-2 — HIGH — `~`-prefixed paths are judged inside the jail but resolved to `$HOME` by the tool (e3a8a3e8 normalization bug)

**File:line (HEAD):**
- `internal/agent/executor.go:2238-2245` — e3a8a3e8 normalization: `!filepath.IsAbs(raw)` → `details[key] = filepath.Join(wd, raw)`.
- `internal/security/fence.go:267` — `filepath.Abs(path)`; no `~` expansion anywhere in `fence.go`.
- `internal/tools/builtin/filesystem.go:1153-1160` (`resolvePath`) and `1183-1210` (`resolvePathSecure`) — expand `~` to `os.UserHomeDir()`.

**Evidence:** `filepath.IsAbs("~/x")` is false, so the executor rewrites `details["path"] = filepath.Join(wd, "~/x")` = `<jail>/~/x`. `checkPath` resolves that literally: it sits under `jailRoot` → `pathWithin` true → **allowed** (`fence.go:288-290`, and the glob check at `permissions.go:684` sees the same joined form so the `~/.ssh/*` blocked-glob no longer matches either — `expandPathAll` only expands a *leading* `~`). The tool then calls `resolvePathSecure(ctx, "~/x")` → `/Users/caimlas/x` and reads/writes there. Verified the Join/Abs behaviour with a scratch program (not in-tree): `Join("/jail","~/x") = /jail/~/x`, `IsAbs("~/x") = false`.

**Why bug:** This is the exact #138 shape the window claims closed — the checker judges one directory, the tool touches another — and it is strictly worse than pre-fix: before e3a8a3e8 the raw `~/x` reached `filepath.Abs` (daemon CWD) which at least did not land *inside* the jail. Affects `file_read`, `file_write`, `file_delete`, `list_directory`, `file_grep`, `file_find`, `file_edit`, `pdf_read`, `spreadsheet_write`, `office_*`, `ast_*`, `lsp_*` (every `path`/`file_path` consumer). The blocked-path globs (`~/.ssh/*`, `~/.gnupg/*`) are also defeated for the same reason (they expand `~` on the pattern side but receive `<jail>/~/.ssh/id_rsa` on the path side).

**Introducing commit:** e3a8a3e8 (the normalization). The fence's lack of `~` handling is pre-window but was unreachable in production before the same commit flipped the default.

**Fix shape:** In `executor.checkPermission`, expand a leading `~` (via `os.UserHomeDir()`) BEFORE the `IsAbs` test, matching `resolvePath`; alternatively teach `FenceChecker.checkPath` and `expandPathAll` to expand `~` on the path side. Pin: jailed stage, `file_read{path:"~/outside.txt"}` must be DENIED and `file_write{path:"~/.ssh/x"}` must hit the blocked glob.

---

### S-3 — HIGH — Voice and employee-adapter lanes never arm any fence (e3a8a3e8 "every lane" claim is incomplete)

**File:line (HEAD):**
- `internal/agent/manager.go:99-160` — `GetOrCreateWired` builds loops via `NewAgentLoop(sessionID, workingDir, opts...)` from `template.ConfigSnapshot()`; no `SetFence`/`composeLoopFence`.
- `internal/daemon/voice_employee.go:458-483` — `employeeTurnClone` does the same for the employee adapter (`employee_service_adapter.go:419` runs `clone.RunOnce`).
- `internal/daemon/voice_employee.go:635` — the voice `loopTurnRunner.Run` uses `GetOrCreateWired`.
- `grep '\.SetFence('` → exactly three callers, all in `internal/agent/fence_stage.go:122,159,445`, reached only from `handler.go:4197`, `dispatcher.go:4033/4096/4197`, and the step-job site `components.go:5267`. Neither `e3a8a3e8` nor `9f17e855` mentions voice/employee lanes (grep -ci voice → 0 and 0).

**Why bug:** Those clones carry the **template's** security checker (base `PermissionChecker`, no fence). Their turns run with the glob-only `allowed_paths` boundary — the same posture the #137 transcripts ran under. Any voice employee or employee-adapter turn that holds `file_write`/`shell` can write outside its worktree; the e3a8a3e8 commit message ("engage the per-session worktree jail on every lane") overstates coverage. Note the voice template *is* session-rooted (`GetOrCreateWired(sess.ID, r.workingDir, …)`), so the jail root is available at the clone site.

**Introducing commit:** e3a8a3e8 (claims all lanes; wires a fourth site but misses these two). The underlying gap is pre-window but the commit's closeout is the regression surface.

**Fix shape:** Give `agent.Manager` the same `sessionFenceFactory` seam (`SetSessionFenceFactory` + `composeLoopFence` inside `GetOrCreateWired` after `NewAgentLoop`) and have `employeeTurnClone` accept/apply a composed checker. Pin with a `GetOrCreateWired` test asserting `loop.Security() != template.Security()` and an out-of-root write denied.

---

### S-4 — MED — `git_*` tools run in the daemon CWD when `working_dir` is absent; the central `git_` fence arm skips that case

**File:line (HEAD):**
- `pkg/security/permissions.go:759-767` — the `git_` arm fires only `if dir := details["working_dir"]; dir != ""`.
- Comment at `permissions.go:757-758`: "an absent working_dir means the tool runs in its own session-bound cwd (nothing central to police)".
- `internal/daemon/components.go:9056-9058` — `NewGitOverviewTool("")`, `NewGitSplitTool("")`, `NewGitCommitTool("")`.
- `internal/tools/builtin/git_commit.go:115-118, 374-376` — `workingDir := t.workingDir` (empty) → `cmd.Dir = dir` (`""` = **process CWD**); `grep WorkingDirFromContext internal/tools/builtin/git_*.go` → no matches.

**Why bug:** The comment's premise is false: these tools never consult `tools.WorkingDirFromContext`. A `git_commit{message:"x"}` with no `working_dir` runs `git add -A && git commit` in whatever directory the daemon was started from — the meept checkout itself under `make && ./bin/meept-daemon -f` — with the fence stage skipping the check entirely. The in-window commit b94e65fe wrote this arm and documented the absent-key case as safe; the pre-existing blind spot remains live now that the fence is on.

**Fix shape:** Either make the git tools fall back to `tools.WorkingDirFromContext(ctx)` (preferred — matches shell.go), or have the executor inject the session dir into `details["working_dir"]` for `git_*` calls before the check. Pin: `git_commit` with no `working_dir` must be fenced to the session root.

---

### S-5 — MED — `2>/dev/null`, `--format=%h..%s`, `'X=Y..Z'` and similar non-path tokens are denied by the command scan (over-block, live under default-on fence)

**File:line (HEAD):** `internal/security/fence.go:388-397` (inline-redirect branch), `461-499` (`extractPathFromToken`: `strings.Contains(value, "..")` → path-like), `403-405` (each path-like token → `CheckPath(path,"read")`).

**Evidence (scratch reproduction of the tokenizer + extractor at HEAD, not in-tree):**
```
"cmd 2>/dev/null"                 -> paths=["/dev/null"]
"git log --format=%h..%s"         -> paths=["%h..%s"]      abs -> <cwd>/%h..%s
"curl -H 'X=Y..Z' url"            -> paths=["Y..Z"]
"echo a..b"                       -> paths=["a..b"]
"URL=http://a/../b"               -> paths=["http://a/../b"]
```
`/dev/null` is outside every jail → `CheckCommand` returns "redirect target outside project root". `%h..%s` / `Y..Z` / `a..b` are relative, so they Abs against the **daemon CWD** → outside the jail → denied. `export PATH=$PATH:/usr/local/bin` is fine (`$PATH…` is not path-like), and `--out=/etc/shadow`, `BASH_ENV=/tmp/evil.sh`, `FOO='/etc/passwd'` are correctly caught (#179 works).

**Why bug:** Under the pre-window default (`fence_enabled=false`) none of this was reachable. e3a8a3e8 turns the stage on for every session; any shell command with a stderr redirect or a `..` inside a format string is refused with a misleading "outside project root" reason. The #179 commit (f27d54aa) also widened the surface: previously every `-flag` and `KEY=VALUE` token was skipped, so `--format=%h..%s` and `-H X=Y..Z` were invisible; now they are classified and denied. Pre-window the `a..b`/`2>/dev/null` shapes were already extractable, but only on an armed fence.

**Fix shape:** (a) exempt `/dev/null`, `/dev/stdout`, `/dev/stderr`, `/dev/zero`, `/dev/tty` from the redirect check (or resolve redirect targets against the command workdir and treat device files as allowed); (b) tighten the path-like rule: require `..` to be a full path component (`value == ".."` or `strings.HasPrefix(value, "../")` or `"/../"` inside) instead of `Contains(value, "..")`; (c) Abs-anchor relative command tokens against the **command's workdir** (the `CheckCommand` `workDir` parameter), not the process CWD — `CheckCommand` already receives `workDir` but passes nothing to `CheckPath`.

---

### S-6 — MED — `UnionFence.CheckPath` lets the group stage admit out-of-jail paths for `.`/`""` but `CheckCommand` cannot, so managed vs unmanaged agents get inconsistent shell verdicts

**File:line (HEAD):** `internal/agent/fence_stage.go:481-500` (union), `296-306` (`GroupFenceStage.CheckPath` admits `""`/`"."`), `318-335` (`GroupFenceStage.CheckCommand` admits `""`/`"."` workdir and only scans substitutions).

**Why bug:** For a managed agent the union's `CheckPath(".", "exec")` passes via the group stage, so the permissions arm proceeds to `CheckCommand(cmd, ".")` where `unionFence.CheckCommand` requires BOTH stages to pass — and the session stage's `CheckCommand` → `fc.CheckPath(".", "exec")` denies (S-1). So managed agents fail one call later with a different error, and unmanaged agents fail at `CheckPath`. Neither posture is what D1 intends, and the asymmetry means a future "fix" that special-cases `.` only in the group stage would silently give managed agents shell in the daemon CWD while unmanaged agents stay denied. Not a separate root cause from S-1 — recorded because the fix must land in the session stage, not the group stage.

**Introducing commit:** 20a12192 (UnionFence semantics) + e3a8a3e8 (live).

---

### S-7 — LOW — `SwapStore.Put` expired-row sweep races a concurrent re-Put of the same key (TOCTOU between unlock and the second lock)

**File:line (HEAD):** `internal/security/pii/store.go:222-242` (collect expired `expMem`/`expFwd`/`expDisk` under lock, then **unlock**), `252-256` (disk `DELETE … WHERE session_id=? AND token=?` outside the lock), `257-266` (re-lock and `delete(st.mem, k)` / `delete(st.fwd, k)` for the keys collected earlier).

**Why bug:** Between line 242 and 258 another goroutine can `Put` the same `(session, token)` with a fresh expiry (its own INSERT runs after its unlock). The first Put's disk DELETE then removes the fresh row (same PK), and the second lock deletes the fresh mirror entry — the second Put returned `nil` but its mapping is gone from both disk and memory. The mirror-prune gate `if len(expDisk) > 0` also skips pruning when `splitStoreKey` fails, leaving orphan `fwd` entries (benign). Dormant today: `RestoreWindow` defaults to 0 (`schema.go:3173-3175`), so `ttlSec == 0` and the sweep never runs; live for any operator who sets `security.pii.restore_window`.

Lock discipline otherwise verified clean: `db` captured under the lock (line 217), `Close` nils `db`/`ins` under the same lock (369-371), I/O runs outside the lock, `Resolve`/`TokenFor`/`ResolveForRestore` read under RLock.

**Introducing commit:** 016a8ca8.

**Fix shape:** Under the second lock, re-check `expiredLocked(st.mem[k], now)` before deleting; run the disk DELETE with `AND expiry > 0 AND expiry <= ?` so a refreshed row is never removed; drop the `len(expDisk) > 0` gate around the mirror prune.

---

### S-8 — LOW — `extractPathFromToken` quote-residue trim is one-sided; `KEY="a b"` splits into two tokens

**File:line (HEAD):** `internal/security/fence.go:474` (`strings.TrimLeft(tok[idx+1:], "\"'")`), `428-439` (tokenizer strips quotes only at token boundaries).

**Evidence:** `KEY="a b"` → tokens `KEY=a`, `b` → no path seen. `FOO="/etc/pass wd"` → `FOO=/etc/pass` + `wd` → `/etc/pass` is checked (harmless) but the real target `/etc/pass wd` is never reconstructed. `--o=>/x` → value `>/x` → not path-like (the inline-redirect branch only runs when the **token** starts with `>`).

**Why bug:** Under-blocking shapes for the command scan. Low because the command scan is a best-effort lexical layer and the tool's own workdir/path resolution is the hard boundary; but the f27d54aa commit claims quoted values are handled ("`FOO='/etc/passwd'` still exposes the path") — true only for single-token values. **Introducing commit:** f27d54aa (the claim); the tokenizer limit is pre-window.

---

### S-9 — LOW — Duration tripwire cannot see `map[string]Struct` sections and matches on a fixed name list

**File:line (HEAD):** `internal/config/bughunt_a311_pin_test.go:107-136` (`walkStringDurationFields` recurses only through `Ptr`/`Slice`/`Struct`), `durShapeKey` regex `(?i)(interval|duration|window|_ttl|^ttl|timeout|expiry|margin|retention)`.

**Why bug:** The tripwire does fire on a regression for the shapes it knows: adding a `string` field tagged `*_interval`/`*_window`/… fails `TestStringDurationKeys_A311_FullSchemaCoverage` (verified the walk + the `!stringDurationKeys[key]` assertion). It does NOT fire for (a) a duration-string nested in a map value (`lsp.servers.*`, `providers.*`, `agents.backoff.per_operation.*` — `AgentBackoffConfig` holds `time.Duration`, fine today, but a future `string` field there is invisible), or (b) names outside the list (`period`, `every`, `cooldown`, `backoff`, `stale_after`, `max_age`, `grace`, `delay`, `wait`). Swept the schema today: the only `ParseDuration(cfg.*string)` consumers are the seven registered keys plus `otlp` `Duration` (matches the regex) — no live miss. **Introducing commit:** 16360c0a.

---

## Verified CLEAN (evidence)

1. **A2-2 executor race fix is complete.** `e.security` has exactly three references at HEAD — the writer `SetSecurityChecker` (`executor.go:1279-1281`, under `e.mu.Lock`) and two readers, both under `e.mu.RLock` (`executor.go:1457-1461` snapshot; `2199-2201` nil-fallback in `checkPermission`). `e.cache` has one write (`1185`) and one read (`1459`, same snapshot). No bare reads remain (`grep -n "e\.security\b\|e\.cache\b"`).
2. **A2-5 cache-after-gates.** The cache `Get` sits at `executor.go:1596`, after the exposure-plan gate (1474), registry lookup (1491), and the fail-closed/`checkPermission` block (1532-1590). A cache hit can no longer bypass authorization.
3. **All four production fence mint sites route through `NewSessionFenceStage`** (`components.go:5234, 5255, 5267`; `fence_stage.go:55`), and the four compose sites (`handler.go:4197`, `dispatcher.go:4033, 4096, 4197`, step-job `components.go:11601, 11654`) all use `composeLoopFence`. The chat-lane `else if` dead branch (H6) is gone at HEAD.
4. **`jailedFenceStage.CheckPath` symlink handling** (`fence.go:271-291`): both the candidate and the jail root are `resolveSymlinks`'d before `pathWithin`; a link inside the root that lands outside is refused (pinned by `TestSessionFenceStage_SymlinkEscapeRefused`). `GroupFenceStage.pathInRoot` (`fence_stage.go:351-369`) mirrors it fail-hard.
5. **`filePathArg` precedence** (`permissions.go:392-397`): `path` wins when non-empty, so every legacy `path`-carrying call is byte-identical; `file_path` is consulted at all three seams (glob 684, fence 707, backstop 793). Enumerated every `ToolActionMap` `file_*` entry and grepped its tool: `file_read/write/delete/list_directory/grep/find/edit`, `pdf_read`, `spreadsheet_write`, `office_*`, `ast_*`, `lsp_*` all use `path`/`file_path`. The two that do not are covered above: `remember` uses `target` but only **queues** a proposal (no fs write at Execute — `remember.go:79-100`), and `git_*` use `working_dir` (S-4).
6. **Scheduler M18 Env classification** (`jobs.go:166-196, 498`): `shellGuardSourceWithEnv` appends sorted `KEY=VALUE`; no-Env source is byte-identical; `BASH_ENV=/tmp/evil.sh` now reaches the fence extractor. Over-block risk is bounded to the S-5 shapes.
7. **745cd5e9 fail-closed flips do not touch production tool flow.** `intsecurity.Engine.Check`/`CheckForAgent` have zero non-test callers outside `internal/eval/hitl` (`metrics.go:406-408`, a bench harness); the daemon's `securityEngine` (`components.go:3480`) is passed to `registerBuiltinTools` only for the permission table. No production caller passes an erroring store to `checkOverrides`. The test change (`github.create_issue` allowed→denied) is harness-only.
8. **`groups.assign` fs_roots widening is admin-gated.** `internal/rpc/groups.go:520-534` runs after `resolveCaller` (admin agent or admin user, lines 380-410); unknown policy is an error (`812`); audit emitted (`533`). It can widen roots to anything an admin types (`/`, `~`) — by design under D1, but note `mergeFSRoots` does no shape validation (observation, not a window defect).
9. **Office `resolveFenced`** (`office_docx.go` at HEAD, same in pptx/workbook): checks the symlink-resolved form against the symlink-normalized session root; returns the legacy unresolved path (TOCTOU between check and open is the generic fs race, not specific to this change).

## Observations not acted on (pre-window, not made live by the window)

- `internal/rpc/groups.go:797-840` `amendPolicyFSRoots` and the pre-existing `applyPolicyBinding` both hold `h.mu` across `saveConfigAtomic` (disk I/O under mutex). Follows the file's existing pattern; outside this audit's window.
- `resolve{action:accept}` / journal revert apply journaled writes with NO fence: `resolve` maps to `task_write` (never reaches the fence stage), and `resolveTool.FenceChecker()`/`fenceConsult` are nil in the daemon (no `SetFenceConsult` caller; `changes_rpc.go:165`, `changes_handlers.go:201` pass nil). Bounded by the fact that the journal entries were fenced at `file_edit` staging time. Pre-window (leaf 01 T3).
- `file_grep`/`file_find` use `resolvePath` (no symlink resolution) and `WalkDir` the tree; a symlink inside the session root is followed for reads. Pre-window.

## Not read

- Test files beyond the pins cited (`fence_jail_test.go`, `fence_union_test.go`, `fence_kv179_pins_test.go`, `permissions_filepath_test.go`, `groups_backstop_symlink_test.go`, `stepjob_dir_test.go` were skimmed for shape, not executed).
- `internal/security/shell_guard.go`, `internal/security/orchestrator.go` bodies (only call-graph greps).
- `internal/services/terminal_service.go` (the one lane that still wires a per-tool checker).
- `pkg/security/groups_backstop.go` `checkCommand` body.
- Merge commits in the window (no independent diffs).
- No `go test`/`go build` was run against the tree; the only execution was a scratch reproduction of `extractPathFromToken`/`tokenizeCommand`/`filepath.Join|Abs` copied to `/tmp` (an in-tree `go test -overlay` probe was abandoned after a user-denied command).
