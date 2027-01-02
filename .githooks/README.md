# Git Hooks for Meept

This directory contains git hooks for enforcing code quality, security, and documentation standards.

## Installation

### Recommended: Use git config

The hooks are configured to run automatically when you clone the repository. If they're not running:

```bash
# From project root
git config core.hooksPath .githooks
```

### Alternative: Install script

```bash
# Run the installation script
./scripts/install-hooks.sh
```

This configures git and verifies the hooks are working.

### Manual installation (not recommended)

```bash
# Only if .githooks is not available
chmod +x .githooks/*
```

## Available Hooks

### pre-commit (Main Hook)

Entry point that runs 25 checks. Since the gates-speedup change the chain
dispatches INDEPENDENTLY: checks 1-15 and 17-25 run CONCURRENTLY (bash
background jobs, capped at `MEEPT_HOOKS_PARALLEL` slots, default 6), each
writing its own output file, and every gate's full output is replayed in
`[n/25]` numbered order after the join, so the transcript still reads like
the old serial chain. Check 16 (`pre-commit-feature-docs`) is the only
gate that can PROMPT the user (aider y/n) — it runs serially AFTER the
parallel join with the real TTY. Check [0/25] (`pre-commit-worktreecfg`)
stays the serial pre-flight. Any blocking gate failing => exit 1 (gates
14/15 are report-only and never block). Escape hatches unchanged:
`--no-verify`, and `MEEPT_PARALLEL_HOOKS=0` restores the old strictly
serial fail-fast order. `MEEPT_GATE_SNAPSHOT=0` opts the Go gates back to
the dirty working tree (deliberate escape hatch for a commit that intends
to bundle a sibling session's unstaged WIP).

**Snapshot-gated Go gates (prepared-commit tree).** The worktree is shared
with sibling agent sessions, so the Go-toolchain gates 1 (build), 2
(consumer-tests), 4 (mutexio), 5 (u1000), 6 (vet), 8 (selflock), 20
(deadcode) and 25 (mapany) no longer analyze the dirty working tree: the dispatcher
materializes the STAGED index once (`cp` of the index + `git checkout-index
-a` into a temp dir with `.git` symlinked, ~1.5s wall) and runs those
hooks with `cwd` + `GIT_WORK_TREE` + `GIT_INDEX_FILE` pinned inside it.
A gate now sees exactly the bytes the commit will contain — an untracked
sibling package can no longer make a build gate pass (the langcode
incident: HEAD broke for everyone post-merge while the hook was green),
and a sibling editing files mid-hook can no longer false-block a
self-consistent commit. Text/blob gates (3, 7, 9-13, 17-19) read staged
blobs via `git show :path` / the index and need no tree. If the snapshot
cannot be built the dispatcher prints a loud WARN and falls back to
working-tree mode — the mechanism itself never blocks a commit.

The numbers below are the `[n/25]` labels `.githooks/pre-commit` prints:

| # | Hook | Purpose | Mode |
|---|------|---------|------|
| 1 | pre-commit-build | Staged packages + clean downstream importers compile (no stray binaries) | snapshot |
| 2 | pre-commit-consumer-tests | Clean downstream packages' `_test.go` files compile against staged contracts | snapshot |
| 3 | pre-commit-deferred | Findings docs have resolution plans | parallel |
| 4 | pre-commit-mutexio | No I/O under mutex (CLAUDE.md rule) | snapshot |
| 5 | pre-commit-u1000 | Unused code detection (staticcheck) | snapshot |
| 6 | pre-commit-vet | Common Go bugs (built-in) | snapshot |
| 7 | pre-commit-setters | Nil-safe setter methods | parallel |
| 8 | pre-commit-selflock | Self-deadlocking locks (AST analyzer) | snapshot |
| 9 | pre-commit-gosec | Security vulnerabilities | parallel |
| 10 | pre-commit-errors | Error handling anti-patterns | parallel |
| 11 | pre-commit-predictable-ids | Use pkg/id.Generate (not time.Now().UnixNano()) | parallel |
| 12 | pre-commit-sqlite-pragmas | SQLite WAL + busy_timeout required | parallel |
| 13 | pre-commit-channel-nilafterclose | Use sync.Once (not close+nil) | parallel |
| 14 | pre-commit-concurrency | Concurrency annotations (informational — never blocks) | parallel |
| 15 | pre-commit-mutation | Mutation-test coverage (report only — never blocks) | parallel |
| 16 | pre-commit-feature-docs | Documentation updates — **serial after the join; interactive (aider prompt)** | serial |
| 17 | pre-commit-ascii | No CJK/Hangul/fullwidth characters in staged text files | parallel |
| 18 | pre-commit-dart-format | Staged Dart blob (index content) is dart-format clean | parallel |
| 19 | pre-commit-e2e | New-package census ONLY (affected-suite sweep moved to pre-push + CI; opt back in with `MEEPT_E2E_PRECOMMIT_SWEEP=1`) | parallel |
| 20 | pre-commit-deadcode | Blocks NEW unwired functions (deadcode vs committed baseline; result-cached) | snapshot |
| 21 | pre-commit-agents-check | AGENTS.md size, pointer, and package-table ratchet | parallel |
| 22 | pre-commit-mcp-pin-check | Every `npx`/`uvx` command in `config/mcp_servers.json5` pins an exact version | parallel |
| 23 | pre-commit-devbuild-install-pin | `make devbuild`'s voice install line stays pinned | parallel |
| 24 | pre-commit-dart-deadcode | No orphaned public Dart widget/class (source scan; reviewed allowlist) | parallel |
| 25 | pre-commit-mapany | Blocks NEW `map[string]any` in seam packages vs per-owner baseline; refuses staged baseline growth | snapshot |

Steps 14 and 15 are reported but never block the commit. Steps 1-13,
16-18, and 19-25 do.
`pre-commit-staticcheck` is not in this list: it is standalone (run it directly,
or via your editor) and additionally analyzes the tag-gated `magefiles` package
with `-tags mage`.
`pre-commit-dispatch-lib` is the sourced dispatch engine (parallel/serial
join, snapshot env pinning, ordered replay) — not a standalone gate.
Offline regressions for all of this live in `scripts/gates-speedup-selftest.sh`
(and `scripts/e2e-census-selftest.sh` for the census contract).

### pre-commit-worktree-closeout (config-driven via `meept worktree audit`)

Unnumbered, non-blocking-today closeout gate invoked by `pre-commit` once near
the end of the chain (after the feature-docs gate). It is a dumb two-liner:
resolve the meept CLI (`meept` in PATH, else the repo's `./bin/meept` build
artifact), then run exactly one command:

```
meept worktree audit
```

ALL classification lives in the CLI (`merged-present`, `stale`,
`dirty-merged`, `live-merged`); the hook contains zero config parsing and
zero git logic. The audit's default posture is warn: violations print as
lines like `merged-present: /path/to/worktree` and the exit is 0 (the
current observe-only behavior). `meept worktree audit --mode push` exits 1
on merged-present/stale worktrees — posture comes from the CLI side
(future: `hygiene.closeout_gate` in the user's config), never from bash;
when a push posture is active upstream, this hook's propagated exit blocks
the commit.

**Binary-absent degradation:** if neither `meept` nor `./bin/meept` exists,
the hook prints nothing and exits 0 — hooks run on every commit for every
collaborator, and a machine without meept installed must never be bricked.

It is deliberately kept out of the numbered `[n/25]` dispatch batch so the
1-25 verdict replay and numbering stay intact, and it is safe to run
directly:

```bash
.githooks/pre-commit-worktree-closeout
```

Offline regressions for the hook live in `scripts/closeout-hook-selftest.sh`
(temp-repo fixture: warn passes with a violation line, push blocks with exit
1, off is silent, binary-absent degrades to exit 0).


---

### pre-commit-deferred

Validates that findings documents with deferred items have corresponding deferred implementation plans.

**Triggers on:** Changes to `docs/plans/*findings*.md`

**Checks:**
- Counts unresolved deferred items in findings documents
- Verifies deferred implementation plans exist
- Blocks commit if deferred items lack resolution plans

**The workflow this hook enforces (Deferred Item Resolution Protocol):**

After ANY systematic review, audit, or multi-agent analysis run:

1. Catalog every deferred item before ending the session:

   ```bash
   grep -rn "deferred\|DEFERRED\|TODO.*later\|TODO.*future" \
     docs/plans/*findings*.md | grep -v "fixed\|resolved\|closed"
   ```

2. Create or update `docs/plans/<review-name>-deferred-implementation.md`,
   one row per item:

   ```markdown
   # <Review Name> Deferred Implementation

   **Source:** `docs/plans/<review-name>-findings.md`

   ## Deferred Items

   | ID | Severity | File | Description | Resolution |
   |----|----------|------|-------------|------------|
   | S1-1 | High | file.go:123 | Description | Fixed in PR #X /
     Documented as intentional / False positive |
   ```

3. Before session end, re-run the check (the hook runs it automatically
   on any commit touching findings docs).
4. Prefer inline resolution during review: fix it now instead of
   deferring, when the fix is small.

Related: `docs/agents/deferred-integration-wiring.md` covers the
parallel-leaf variant (a leaf defers wiring to a sibling leaf or to "a
later pass" and the gap must be assigned, not absorbed silently).

---

### pre-commit-mutexio

Enforces the CLAUDE.md mutex scope rule: never hold a mutex across I/O operations.

**Triggers on:** Changes to Go source files

**Checks:**
- Detects I/O operations (network, disk, LLM calls, channel sends) while mutex is held
- Flags `defer mu.Unlock()` patterns that span I/O
- Recommends "collect under lock, release, then operate" pattern

**See:** CLAUDE.md "Mutex scope"

---

### pre-commit-u1000

Runs staticcheck U1000 to detect unused code.

**Triggers on:** Changes to Go source files

**Checks:**
- Unused functions, methods, types, variables
- Helps keep codebase clean and maintainable

**Requires:** `staticcheck` (install: `go install honnef.co/go/tools/cmd/staticcheck@latest`)

---

### pre-commit-vet

Runs `go vet` on staged Go packages.

**Triggers on:** Changes to Go source files

**Detects:**
- Unreachable code
- Invalid printf format strings
- Possible nil pointer dereferences
- Shadowed variables
- Invalid struct tags
- Copying mutex values

**Requires:** Go (built-in, no installation needed)

---

### pre-commit-consumer-tests

Test-compiles CLEAN downstream consumer packages against staged
non-test Go changes. Closes the gap that `go build` cannot: `go build`
skips `_test.go` files, so an interface method added in one commit and
missing from a consumer's test fake (e.g. `fakeStore` vs
`session.Store.SaveMessagesWithToolCalls`, commit 65ad62b1) leaves the
production build green while `go vet`/`go test` on the consumer is red.

**Triggers on:** Changes to non-test Go source files

**Checks:**
- Resolves staged packages' import paths via `go list`
- One `go list` pass finds every module package whose TEST imports
  (`.TestImports`/`.XTestImports`) name a staged package
- Excludes staged consumers (gate 6 pre-commit-vet covers them) and
  consumers with unstaged WIP (a foreign session's half-written test must
  not block this commit — same rule as pre-commit-build's downstream pass)
- `go vet`s every remaining consumer — vet type-checks the package
  including its test files

**Known limits (documented in the hook):** tag-gated packages (magefiles,
`//go:build e2e` suites) report no imports to an untagged `go list`, so
their test files are not checked here; the push-boundary gate
`pre-push-vet` covers the whole tree including `-tags e2e ./e2e/...`, and
CI's "Go static analysis" job runs `go vet ./...`.

**Requires:** Go (built-in, no installation needed)

---

### pre-commit-setters

Verifies all Set* methods on tool structs are nil-safe.

**Triggers on:** Changes to `internal/tools/` or `*_test.go` files

**Checks:**
- Runs `TestAllSetters_NilSafe` on staged changes
- Prevents typed-nil interface panics at runtime

**See:** CLAUDE.md "Typed-nil interface guard"

**Example:**
```go
// WRONG: direct assignment allows typed-nil panic
func (t *SomeTool) SetFenceChecker(fc FenceChecker) {
    t.fenceChecker = fc
}

// RIGHT: nil guard prevents panic
func (t *SomeTool) SetFenceChecker(fc FenceChecker) {
    if fc != nil {
        t.fenceChecker = fc
    }
}
```

---

### pre-commit-gosec

Security scanner for staged Go files.

**Triggers on:** Changes to Go source files

**Detects:**
- Hardcoded credentials and API keys (G101)
- SQL injection risks (G201, G202)
- Weak cryptographic functions (G401, G402)
- Command injection (G204)
- Unsafe file operations (G301-G306)
- Binding to all interfaces (G102)

**Requires:** `gosec` (install: `go install github.com/securego/gosec/v2/cmd/gosec@latest`)

**Graceful skip:** If gosec is not installed, the hook skips with a warning.

---

### pre-commit-errors

Checks for common error handling anti-patterns.

**Triggers on:** Changes to Go source files

**Detects:**
- Ignored errors (`_ = someFunc()`)
- `panic(err)` in non-test code
- `fmt.Errorf` without `%w` for wrapping
- Error assigned but not returned
- Unwired placeholder seam calls (nil-seam ratchet): added non-test lines
  calling `Set*Provider/Sink/Source/Relay/Adapter/Handler/Emitter/Publisher`
  with a bare `nil` whole argument — the "wired with a nil provider"
  placeholder instead of real wiring. Suppress with `//nolint:nilseam` plus a
  reason (or `// nilseam: allow`), only for documented fail-closed opt-in
  seams. New-additions-only ratchet; existing legitimate sites unaffected.

**Move-aware (issue #300):** a move-only refactor deletes a line in one file
and re-adds the identical line in another (usually a new file), which made
every moved line read as newly added. The hook collects the staged diff's
DELETIONS (`git diff --cached -U0`, all files, whitespace-normalized) and
skips an added line whose normalized text appears there; multi-line seam
calls are compared after the same logical-line join on both sides. Only
deletions from the same staged diff count — a freshly written `_ = f()`
(nothing removed) still blocks.

**Example:**
```go
// WRONG: ignored error
_ = file.Close()

// RIGHT: handle error
if err := file.Close(); err != nil {
    return fmt.Errorf("close file: %w", err)
}
```

---

### pre-commit-predictable-ids

Flags ID-generation code that uses `time.Now().UnixNano()` (or `Unix()`) instead of the crypto/rand-backed `pkg/id.Generate()` helper. Nanosecond timestamps can collide under concurrency or clock drift, producing duplicate persistent keys.

**Triggers on:** Added lines in staged Go source files (excludes `_test.go`)

**Detects:**
- `fmt.Sprintf("prefix-%d", time.Now().UnixNano())` — most common pattern
- Direct assignment: `id = time.Now().UnixNano()` where the variable name suggests an ID
- Byte/hex manipulation seeded from `time.Now().UnixNano()`

**Example:**
```go
// WRONG: nanosecond timestamps can collide under concurrency
jobID := fmt.Sprintf("dispatch-%d", time.Now().UnixNano())

// RIGHT: crypto/rand-backed, no collisions
import "github.com/bhodgens/meept/pkg/id"
jobID := id.Generate("dispatch-")
```

Suppress false positives (e.g., genuine timestamps that aren't IDs) with:
```go
createdAt = time.Now().UnixNano() //nolint:predictableids // genuine timestamp, not an ID
```

---

### pre-commit-sqlite-pragmas

Ensures all `sql.Open("sqlite3", ...)` calls include WAL mode and busy_timeout in the DSN.

**Triggers on:** Added lines in staged Go source files (excludes `_test.go`)

**Checks:**
- Flags any `sql.Open("sqlite3", <dsn>)` where `<dsn>` doesn't contain `_journal_mode=WAL` and `_busy_timeout`
- Prevents "database is locked" errors under concurrent SQLite access

**Example:**
```go
// WRONG: default journal mode causes lock contention
db, err := sql.Open("sqlite3", path)

// RIGHT: WAL + busy_timeout prevents concurrent-access issues
dsn := path + "?_journal_mode=WAL&_busy_timeout=5000"
db, err := sql.Open("sqlite3", dsn)
```

**Suppress:** `//nolint:sqlitepragmas` when PRAGMAs are managed via `PRAGMA` statements on an already-open connection.

---

### pre-commit-channel-nilafterclose

Detects the `close(ch); ch = nil` pattern on struct fields, which causes data races when the channel is read from the struct field in a `select` statement.

**Triggers on:** Added lines in staged Go source files (excludes `_test.go`)

**Checks:**
- Flags `close(s.field)` followed by `s.field = nil` within 3 lines
- The nil'd field causes `select { case <-s.field: }` to block forever (nil channels never complete)

**Example:**
```go
// WRONG: select reads nil'd field, blocks forever
func (s *Scheduler) Stop() {
    close(s.stopCh)
    s.stopCh = nil  // Start()'s select now sees nil, blocks forever
}

// RIGHT: sync.Once for safe idempotent close
func (s *Scheduler) Stop() {
    s.stopOnce.Do(func() { close(s.stopCh) })
}
```

**Suppress:** `//nolint:channil` when the nil check is a deliberate sentinel (e.g., checked via `!= nil` before entering the select).

---

### pre-commit-feature-docs

Ensures code changes have corresponding documentation updates.

**Triggers on:** Changes to Go source files in `internal/`, `cmd/`, or `pkg/`

**Checks:**
- Detects feature code changes
- Maps changed files to documentation locations
- Verifies documentation exists and was modified
- Offers to generate documentation using aider

**Aider Integration:**

When documentation is missing, the hook offers to:
1. Create a documentation template
2. Run aider with glm-5.2 to analyze code changes
3. Generate draft documentation based on the code

**Non-interactive sessions:** the aider prompt requires a TTY. When stdin
is not a terminal (agent-driven or scripted `git commit`), the hook does
NOT prompt — it prints the missing doc + the exact remedy and fails
immediately (exit 1), because the gate blocks that commit anyway and an
unbounded `read` there hung two commits for 10+ minutes each (2026-11-16).
On a TTY the prompt is unchanged, now with a 120s timeout that answers
"no" if you walk away.

**Manual aider usage:**
```bash
aider --model glm-5.2 \
      --message "Generate feature documentation based on these code changes" \
      docs/workflows/new-feature.md \
      internal/newfeature/file.go
```

**Configuration:**
```bash
# Override model (default: glm-5.2)
export AIDER_MODEL=glm-5.2
```

**Feature Mapping:**

| Code Directory | Documentation |
|----------------|--------------|
| `internal/agent/` | `docs/workflows/agent-orchestration.md` |
| `internal/llm/` | `docs/workflows/llm-management.md` |
| `internal/memory/` | `docs/workflows/memory.md` |
| `internal/security/` | `docs/workflows/security.md` |
| `internal/tools/` | `docs/workflows/tool-routing.md` |
| `internal/skills/` | `docs/workflows/skills.md` |
| `internal/scheduler/` | `docs/workflows/job-scheduling.md` |
| `internal/comm/` | `docs/workflows/external-integrations.md` |
| `internal/stt/` | `docs/workflows/speech-to-text.md` |
| `internal/tts/` | `docs/workflows/tts.md` |
| `internal/runtime/` | `docs/workflows/runtime.md` |
| `internal/pty/` | `docs/workflows/pty-streaming.md` |
| `internal/code/` | `docs/workflows/code-intelligence.md` |
| `internal/selfimprove/` | `docs/workflows/self-improvement.md` |
| `internal/project/` | `docs/workflows/project-context.md` |
| `internal/daemon/` | `docs/concepts/architecture.md` |
| `internal/modelrating/` | `docs/workflows/model-rating.md` |

---

### pre-commit-dart-format

Blocks commits that stage unformatted Dart files under `ui/flutter_ui/`.

**Triggers on:** Staged `ui/flutter_ui/**/*.dart` files (added, copied, modified, renamed)

**Checks:**
- Validates the staged **index blob** (`git show ":$f"` written to a temp file), i.e. exactly the bytes the commit will contain — formatting the working tree after staging no longer hides an unformatted commit
- Runs `dart format --output=none --set-exit-if-changed` on that content only; files outside `ui/flutter_ui/` are ignored
- Lists every staged path that needs formatting and points at `make fmt-gui`
- With Dart files to check and no `dart` binary: **FAILS** (exit 1) instead of skipping — same policy as `make fmt-check-gui`, so the hook and `make lint-ci` cannot disagree about a tree neither can verify
- Passes cleanly (exit 0, explicit message) only when nothing Dart is staged

**Requires:** dart (on PATH, or the dart bundled with the Flutter SDK)

**See:** `make fmt-check-gui`, `make fmt-gui`, docs/workflows/flutter_gui.md

---

### Dart deadcode gate (pre-commit-dart-deadcode, entry 24)

Blocks commits that leave an orphaned public Dart widget/class in
`ui/flutter_ui`.

**Why it exists:** three panels (`branches_panel.dart`, `changes_panel.dart`,
`memory_review_panel.dart`) became fully unreferenced from `lib/` and nothing
failed. The repo's deadcode gate (`pre-commit-deadcode`) is Go-only, and
`dart analyze` does not report an unused public class — a public class is API
surface, so the analyzer stays quiet.

**Triggers on:** any staged path under `ui/flutter_ui/` (a widget is usually
orphaned by *deleting* an import or a call site, not by editing the widget).
`MEEPT_DART_DEADCODE_FULL_TREE=1` runs it with nothing staged (CI, manual).

**Checks:** `ui/flutter_ui/test/qa/dart_deadcode_test.dart` — a source scan
(no build, no codegen, no analyzer, ~3s) that walks `lib/**/*.dart`, parses
public top-level `class`/`enum`/`mixin`/`extension`/`typedef` declarations,
and fails when

- nothing outside the declaring file names the symbol (word-boundary
  identifier match over `lib/` + `test/`, comments and string literals
  excluded), **and**
- nothing in the tree imports the declaring file (so no code path can reach
  it — the deleted-panels shape).

Skipped: `lib/main.dart` (entry point), `*.g.dart` / `*.freezed.dart` /
`*.mocks.dart` / `*.chopper.dart`, generated directories. Reviewed exemptions
live in `ui/flutter_ui/test/qa/dart_deadcode_allowlist.txt` as
`Symbol  # reason`; a reasonless line fails, and so does a stale entry (a
symbol that became reachable again).

**Requires:** flutter (on PATH). With something to check and no flutter
binary the hook **FAILS** (exit 1) — same fail-closed policy as
`pre-commit-dart-format`.

**Escape hatch:** `MEEPT_SKIP_DART_DEADCODE=1` (loud warning, prints the
bypass in the transcript) or `git commit --no-verify`.

**See:** `make flutter-deadcode`, `.github/workflows/code-quality.yml`
(`e2e-gui` job)

---

### pre-commit-e2e

Enforces the e2e testing policy on staged Go changes (the repo's
NO-NEW-UNIT-TESTS policy — see docs/workflows/e2e-testing.md).

**Triggers on:** Staged Go files under `internal/`, `pkg/`, or `cmd/` (and any
new package directory under those trees)

**Checks:**
- **New-package census** (hard gate; STAYS in pre-commit since the
  gates-speedup change): every package directory that gains a new non-test
  `.go` file in the staged additions (`git diff --cached --name-status
  --diff-filter=ACMR` under `internal/`/`pkg/`/`cmd/`, with plain `M` rows
  excluded — A/C/R rows carry the NEW path, so renames into an unmapped
  dir census too) must have a `path_map` entry in
  `e2e/manifest.json` (bidirectional slash-boundary prefix match) or an
  `exempt` entry with a mandatory non-empty reason — exemptions print as
  residual risk every run. Test-only and generated additions are excluded.
  The old escape (staging any `e2e/suites/` file cleared the whole check) is
  GONE; an unparseable manifest or empty `path_map` exits 1 (vacuity floor)
  instead of failing open. Fixture/test seam:
  `MEEPT_E2E_CENSUS_STAGED_FILE` (plus `MEEPT_E2E_MANIFEST_FILE`).
- **Affected-suite sweep** — MOVED OUT of pre-commit (it cost 15-25 min per
  commit touching `internal/queue|agent|task`). The sweep now enforces at
  exactly two sites, unchanged in every other way:
  1. **pre-push-e2e** — FULL fan-out scope, forced here so an ambient
     `MEEPT_E2E_SCOPE=direct` can never thin the push gate;
  2. **CI** — ci.yml job `e2e-fast` (`make e2e-fast`), a required member of
     the `ci-success` aggregate gate.
  Opt back in locally when you want it at commit time:
  `MEEPT_E2E_PRECOMMIT_SWEEP=1 git commit ...` (combine with
  `MEEPT_E2E_SCOPE=direct` for the cheap package-dir-only version).

**Scope env (`scripts/e2e-affected.sh`):** `MEEPT_E2E_SCOPE=full` (default;
transitive fan-out — a nested path inherits ancestor package keys' suites)
or `direct` (only the changed file's own package dir key selects suites; no
smoke fallback — nothing mapped selects nothing). Local dev convenience:
`e2e-direct() { MEEPT_E2E_SCOPE=direct scripts/e2e-affected.sh "$@"; }`.

**Flake retry inside the sweep:** failing suites re-run in PARALLEL (cap
`MEEPT_E2E_RETRY_PARALLEL`, default 2), and a suite that failed with a
BUILD error is not retried at all (`SKIPRETRY(build)`) — a compile error
cannot flake, and the old serial retry cost 2x the suite timeout per
failure.

**Retry isolation (issue #235):** PASS 1 of the sweep is serial and its
`wait` joins every retry job, so the retry never overlaps other suites —
but it still inherited two host-level residues that made "isolated
re-run" false and a load flake fail TWICE. The retry wave therefore gets,
before re-running anything:

1. **Settle delay** — `RETRY_SETTLE_SECS` (default 5, env
   `MEEPT_E2E_RETRY_SETTLE_SECS`): the harness's detached bin-reaper
   watchdog (`e2e/harness/daemon.go`, `binReaperPollInterval` 2s +
   `binReaperGrace` 3s, SIGKILL escalation at 10s) is still mid-kill on the
   failed suite's orphaned scratch daemons when the retry used to start, so
   retry daemons raced a port the reaper was about to free. The delay
   (bounded, > poll+grace) lets the watchdogs finish first.
2. **Fresh isolated TMPDIR** — unless
   `MEEPT_E2E_RETRY_ISOLATED_TMPDIR=0`, the retry wave runs under a newly
   minted empty short `/tmp` dir exported as `TMPDIR`, so retry scratch
   (harness sandbox + Unix socket live under TMPDIR) never lands on the hot
   shared scratch the full sweep accumulates (55+ `meept-e2e-*` dirs /
   ~20G observed). The dir is reaped by the runner's EXIT trap.

**PASS-1 per-suite isolation (issue #235 phase 2):** the same fresh-TMPDIR
mechanism covers the FIRST pass too — unless
`MEEPT_E2E_PASS1_ISOLATED_TMPDIR=0`, every PASS-1 suite mints its own empty
short `/tmp` dir (template kept under ~25 chars resolved: macOS rejects unix
socket binds past ~104 bytes and the voice leg's deepest socket path rides on
TMPDIR), so no suite ever boots against the accumulated scratch of its
siblings. Each dir is announced as a greppable `PASS1(isolation):` line and
reaped by the runner's EXIT trap.

**Per-suite telemetry + victim attribution (issue #235 phase 3):** off by
default (`MEEPT_E2E_TELEMETRY=1` opts in) — the common gate path is
byte-identical. When on, the runner:

1. prints `E2ETELEMETRY(path): <file>` — a per-run JSONL summary, one row per
   suite outcome (`{"ts_epoch",...,"suite","tier":"pass1|retry","verdict":
   "green|red|recovered|dead|buildfail","wall_secs","rc"}`), plus a
   `run_start` row; the file path is overridable via
   `MEEPT_E2E_TELEMETRY_FILE`;
2. prints one greppable `E2ETELEMETRY(...)` line per suite outcome, and —
   when any suite needed the retry wave — one `E2EVICTIM:` line listing the
   retried/recovered/dead sets. Diffing `E2EVICTIM` across runs is the
   victim-rotation detector: a set that ROTATES run-to-run is the host-load
   signature of issue #235; a STABLE set is a real regression;
3. when a suite fails TWICE, prints a one-line
   `E2EATTRIBUTION: suite=<d> failed twice ... recent commits on
   suite+mechanism: <git log>` verdict naming the last commits touching the
   suite dir and `scripts/e2e-affected.sh` (14-day window, HEAD fallback) —
   the data a fixer needs instead of a bare "gate blocks".

Telemetry only appends records around the existing runs; it never changes
scheduling, retries, or verdicts. Pinned by `scripts/gates-speedup-selftest.sh`
cases `telemetry_off_no_output_no_file`, `telemetry_on_jsonl_pass1_rows`,
`telemetry_victim_rotation_recovered`, and
`telemetry_attribution_on_double_failure` (alongside the isolation cases
`flake_retry_recovers`, `retry_isolation_fresh_tmpdir`,
`retry_isolation_optout_ambient_tmpdir`, `pass1_per_suite_fresh_tmpdir`, and
`pass1_tmpdir_optout_ambient`).

**Consumer report (issue #235 follow-up):** to turn consecutive runs'
telemetry into a verdict without eyeballing E2EVICTIM diffs, run
`scripts/e2e-telemetry-report.sh [file.jsonl ...]` (no args = the most
recent 5 JSONLs in the producer's default dir, `${TMPDIR:-/tmp}`; paths
override). It prints per-run victim sets and a verdict:

- **ROTATING** — victim sets differ across >= 3 runs = rolling host load
  (the issue #235 signature). Action: re-push at quiet load; do not file
  a regression.
- **STABLE** — the same suite red in >= 2 runs = real regression suspect;
  the report names the suite and its per-run rows (a retry-dead row =
  failed twice = real red, NOT load-victim, the E2EATTRIBUTION
  equivalent). Action: dispatch a fixer with that attribution line and
  mention #235 yourself — the script is a REPORTER, it never files.
- **CLEAN** / **INCONCLUSIVE** — nothing to act on yet; collect another
  telemetry run and re-run the report.

Exit code is 0 on every report (report-only); 2 on usage errors.
Pinned by `scripts/gates-speedup-selftest.sh` cases
`report_rotating_verdict`, `report_stable_verdict`, and
`report_clean_verdict`.

**Skip (emergencies only — prints a loud warning):**
```bash
MEEPT_SKIP_E2E=1 git commit -m "..."
```

**See:** docs/workflows/e2e-testing.md, scripts/e2e-affected.sh, e2e/manifest.json

---

### pre-commit-deadcode

Blocks newly unwired functions ("implemented but never wired into a call path")
using `golang.org/x/tools/cmd/deadcode`.

**Triggers on:** Staged `.go` files (any path)

**Checks:**
- Runs TWO passes on ALL FIVE production binaries (`./cmd/meept-daemon`,
  `./cmd/meept`, `./cmd/meept-lite`, `./cmd/meept-classifier-test`,
  `./tools/bridges-eval`) and INTERSECTS the per-binary unreachable sets
  (each normalized to `path: func Name`; line numbers stripped, so pure code
  motion never produces churn). A function counts as unwired only if it is
  unreachable from EVERY main — wired-in-one-binary code is never flagged.
- The baseline comparison is PACKAGE-AWARE, not path-keyed (issue #297:
  a same-package file move must not read as new dead code). An analyzed
  entry matches a baseline entry either verbatim or when the same symbol
  name sits in the same package DIRECTORY (`dirname` of the path) at a
  different file, so `internal/config/schema.go -> schema_validate.go` keeps
  `ParseLogLevel` at baseline with no rebaseline. A new symbol name, or the
  same name under a different directory, still blocks. The on-disk format is
  unchanged (`<path> unreachable func: <Name>`), and
  `scripts/deadcode-baseline-growth-check.sh` applies the same rule to a
  re-keyed committed baseline (not growth, not shrink).
- Pass 1 uses `-test` (tests count as roots) against
  `.githooks/deadcode-baseline.txt`; pass 2 runs WITHOUT `-test` against
  `.githooks/deadcode-baseline-notest.txt`, closing the blind spot where a
  function's only caller is its own unit test ("implemented, tested, never
  wired"). A commit fails if a function is new-vs-baseline in EITHER mode.
- CI enforces the whole tree: the `deadcode` job in `.github/workflows/ci.yml`
  (member of `ci-success.needs`) installs the tool pinned to the go.mod
  x/tools version and runs with `MEEPT_DEADCODE_FULL_TREE=1`, which skips the
  "no staged Go files -> exit 0" early-return (a fresh CI checkout has an
  empty staged diff).
- Override the analyzed mains for testing:
  `MEEPT_DEADCODE_MAINS="./cmd/meept-daemon" .githooks/pre-commit-deadcode`.
- **Result cache** (gates-speedup item 5): the 5-main x2-mode analysis
  takes 2-4 minutes and its input is the Go source TREE, so a PASSING
  result is cached under `<git-dir>/meept-cache/deadcode/<digest>/` keyed
  by sha256 of (every `.go` file's content hash in the analyzed tree +
  go.mod/go.sum + both baseline hashes + the mains list + the deadcode
  binary checksum). Identical next run prints `deadcode cache: HIT` and
  reuses the stored intersections (sub-second); ANY Go content change
  prints `MISS` and re-analyzes. Fail-closed by construction: a gate
  FAILURE is never stored (and purges its digest entry, so a failure can
  never replay as a success), a mid-analysis tree change voids the store,
  and `--rebaseline` always does the full analysis then refreshes the
  cache against the new baselines. Disable with `MEEPT_DEADCODE_CACHE=0`,
  relocate with `MEEPT_DEADCODE_CACHE_DIR`, and see the digest decision
  always with `MEEPT_DEADCODE_VERBOSE=1`. When the dispatcher snapshot-
  gates this hook (check 20 runs in the prepared-commit tree), the digest
  covers the STAGED bytes — a sibling's unstaged edit neither false-HITs
  the cache nor needlessly invalidates it, because the analyzed content
  is the staged tree either way.
- Fixture seam for offline tests: `MEEPT_DEADCODE_BIN=/path/to/stub`
  pins the analyzed binary directly (the stub's output format is
  `<path>:<line>:<col>: unreachable func: <Name>`).

**Re-baselining (shrink only):**
```bash
.githooks/pre-commit-deadcode --rebaseline
git add .githooks/deadcode-baseline.txt .githooks/deadcode-baseline-notest.txt
```
Run this only to drop lines for code you wired or deleted. `--rebaseline`
refuses net growth and writes neither file. Do not edit the baseline files
by hand to absorb a new unwired function. Do not use `git commit --no-verify`
to land that function. `.githooks/pre-commit-deadcode` runs
`scripts/deadcode-baseline-growth-check.sh HEAD` before the no-staged-Go
early return, so a baseline-only commit cannot pass locally. CI runs the
same script against the push parent. A zero `github.event.before` is not a
skip (the script exits 2). A direct push that grows either file fails the
`deadcode` job. The only exception is a pull request with the label
`deadcode-baseline-growth`.

**Notes:**
- FAILS CLOSED when `deadcode` is not on PATH or `$HOME/go/bin` — install
  with `go install golang.org/x/tools/cmd/deadcode@latest`. Local skip only
  via `MEEPT_DEADCODE_ALLOW_SKIP=1`, and never on CI (`CI=true` ignores the
  opt-out).
- Uses the GOTOOLCHAIN pin from go.mod (set by the main pre-commit; also
  self-pins when run standalone).
- Over-reporting caveat: deadcode is call-graph-based, so a function reachable
  only through an interface the analyzed binary never exercises shows as dead.
  The both-binaries intersection (`comm -12` of the two raw outputs) is the
  high-confidence dead set.

---

### pre-commit-agents-check

Gate 21. Enforces the root `AGENTS.md` size budget (16 KiB), pointer
freshness, routing-table completeness, and the package-table coverage ratchet.
Pure Python (`scripts/agents-check.py`), no Go toolchain. Baseline:
`scripts/agents-baseline.txt`; `--rebaseline` is a deliberate human step.
Also runs in CI's `code-quality.yml` generated-artifacts job via
`make agents-check`.

---

### pre-commit-mcp-pin-check

Gate 22. Fails any `npx`/`uvx` command in the shipped MCP catalog
(`config/mcp_servers.json5`) that does not pin an exact package version,
matching the runtime refusal in `internal/tools/mcp/version_pin.go`
(issue #166). Pure Python (`scripts/audit-mcp-pins.py`), no Go toolchain,
read-only. Same check available via `make mcp-pin-check` (a `lint-ci`
member) and in the `Code Quality Detection` CI workflow. Point it at a
different catalog with `--catalog <path>`.

### pre-commit-devbuild-install-pin

Guards the `devbuild` voice-child install line in the `Makefile`
(`@install -m 755 $(VOICE) $(BINDIR)/meept-voice`, added by dd69ae3a).
No Go/shell test reads that line, so without this hook its removal would be
silent. Pure grep, read-only, no toolchain. Run it directly for a verdict:
`.githooks/pre-commit-devbuild-install-pin`. Registered as entry 23 in the
main `pre-commit` dispatch chain (blocking, no snapshot).

## Skipping Hooks

For emergency commits (not recommended):

```bash
git commit --no-verify -m "Emergency fix"
```

**Warning:** Skipping hooks bypasses important quality checks. Only use for:
- WIP commits during active development
- Emergency hotfixes
- Resolving hook-related issues

---

## Testing Hooks

To test hooks without committing:

```bash
# Run all hooks manually
.githooks/pre-commit

# Run individual hooks
.githooks/pre-commit-deferred
.githooks/pre-commit-vet
.githooks/pre-commit-gosec
.githooks/pre-commit-errors
.githooks/pre-commit-feature-docs

# Debug mode (verbose output)
bash -x .githooks/pre-commit-feature-docs
```

Note: Hooks check staged changes. If nothing is staged, they'll report "No staged changes to check".

---

## Troubleshooting

### Hook not running

**Cause:** git config not set or hooks not executable

**Solution:**
```bash
# Verify configuration
git config --get core.hooksPath  # Should output: .githooks

# If empty, set it
git config core.hooksPath .githooks

# Ensure hooks are executable
chmod +x .githooks/*
```

### Aider not found

**Cause:** aider is not installed

**Solution:**
```bash
pip install aider-chat
# Or: brew install aider (if available on your system)
```

### gosec not found

**Cause:** gosec is not installed

**Solution:**
```bash
go install github.com/securego/gosec/v2/cmd/gosec@latest
```

The hook will skip gracefully if gosec is not installed.

### staticcheck not found

**Cause:** staticcheck is not installed

**Solution:**
```bash
go install honnef.co/go/tools/cmd/staticcheck@latest
```

### False positives in documentation check

**Cause:** The hook may flag files that are actually documented elsewhere

**Solution:**
1. Update the feature mapping in `pre-commit-feature-docs`
2. Or add the file to the exclusion list in `is_feature_code()`
3. Or stage the documentation file with your code changes

### Bash version issues

**Cause:** A sub-hook needs a newer bash than the one `bash` resolves to on PATH

**Solution:** The hooks are written to be compatible with bash 3.2 (macOS
default), and the sub-hooks start with `#!/usr/bin/env bash` so the same files
run on macOS and on the Linux CI runner. If `bash --version` says 3.2 and a
hook still fails, that is a bug in the hook — report it rather than upgrading
bash as a workaround (grading the interpreter was the old failure mode: a
hard-coded `/opt/homebrew/bin/bash` shebang made the CI hook job unable to
exec the suite at all).

---

## Development

### Adding new feature mappings

Edit `.githooks/pre-commit-feature-docs`:

```bash
extract_feature_name() {
  case "$base_feature" in
    "newfeature") echo "new-feature-doc" ;;
    # ... existing mappings
  esac
}
```

### Adding new hooks

1. Create hook script in `.githooks/`
2. Make executable: `chmod +x .githooks/new-hook`
3. Register in the main `pre-commit` chain. Hooks are NOT auto-discovered —
   `pre-commit` runs an explicit `ENTRIES` list (`idx|name|blocking|snapshot|label`)
   passed to `pre-commit-dispatch-lib`. Add one line to `ENTRIES` (e.g.
   `26|pre-commit-new-hook|1|0|Checking new hook...`) and bump the `[n/25]`
   denominator in `pre-commit` + `pre-commit-dispatch-lib`, plus the
   `blocked at [1/25]` pin in `scripts/gates-speedup-selftest.sh`.
4. Update this README

   `pre-commit-devbuild-install-pin` is registered as entry 23
   (`blocking=1`, `snapshot=0` — it reads the working-tree Makefile).
   `pre-commit-dart-deadcode` is entry 24 (`blocking=1`, `snapshot=0`): it
   runs `flutter test test/qa/dart_deadcode_test.dart` inside
   `ui/flutter_ui` against the working tree, scoped by the staged path list —
   see "Dart deadcode gate" in the Flutter section above.
   `pre-commit-mapany` is entry 25 (`blocking=1`, `snapshot=1`): it runs the
   mapany analyzer on the three seam packages against
   `tools/analyzers/mapany/baseline.txt` and, when the baseline file is
   staged, runs `scripts/mapany-baseline-growth-check.sh --base-ref HEAD`.

---

## Additional Resources

- [Git Hooks Documentation](https://git-scm.com/book/en/v2/Customizing-Git-Git-Hooks)
- [Aider Documentation](https://aider.chat/)
- [gosec Documentation](https://github.com/securego/gosec)
- [staticcheck Documentation](https://staticcheck.dev/)
- [glm-5.2 Model](https://z.ai/) - Z.ai language model
- CLAUDE.md - Project-specific guidelines

## Pre-push chain (pre-push → pre-push-e2e → pre-push-bench)

`git push` runs two gates in `.githooks/pre-push`, in order:

### 1. pre-push-e2e — affected hermetic e2e gate (push boundary)

The pre-commit e2e census can be bypassed at commit time
(`--no-verify`, `MEEPT_SKIP_E2E=1`), and since the gates-speedup change
the affected-SUITE SWEEP is no longer a commit-time check at all: this
gate is its primary local enforcement site (CI `e2e-fast` is the remote
one). For each pushed ref it diffs `remote_sha..local_sha`, feeds the
changed paths to `scripts/e2e-affected.sh` with `MEEPT_E2E_SCOPE=full`
FORCED (an ambient `direct` can never thin the push gate; mapped through
`e2e/manifest.json`), and runs exactly the affected hermetic suites. A
red suite blocks the push.

- **New branch, no tracking ref** → the smoke suite runs instead, so the
  gate stays non-decorative.
- **No changed files** (up-to-date, or deletion) → no-op.
- Runs BEFORE the bench gate because it needs no running daemon and fails
  fast.

```bash
MEEPT_E2E_SKIP=1 git push   # loud skip of this gate only (emergencies)
```

### 2. pre-push-bench — bench regression gate

Runs the meept-bench regression suite (9 tasks, ~2 min) on an isolated
scratch rig against a daemon binary built from THE PUSHED STATE: the hook
parses the new sha from the pre-push stdin lines, checks it out into a
detached git worktree under `~/.git/worktrees/pre-push-bench-<12-char-sha>`,
builds `bin/meept-daemon` from that tree, runs the rig against it, and
removes the worktree on exit. If the worktree checkout fails, the gate
falls back to the working-tree build with a loud warning that it measured
the dirty tree.

The run must pass three checks before the diff gate:

- **Rig exit status** — a non-zero rig exit blocks the push even when
  `results.jsonl` exists (rc != 0 also covers mid-suite crash/timeout;
  un-run tasks are absent from results and the diff scores them REMOVED,
  which never fails).
- **Missing-task gate** — every baseline task not excluded via
  `--ignore-tags known-failure` must have a result row; missing tasks
  block the push by name (hook-side, using the same baseline + results
  files the bench diff consumes).
- **Diff gate** — pass->fail vs the committed baseline blocks.

- **Regressed, errored, or missing tasks** → push blocked, scorecard path
  printed.
- **Skip options**: `git push --no-verify` (all hooks) or
  `MEEPT_BENCH_SKIP=1 git push` (bench gate only).
- **`MEEPT_GATE_MODEL` no longer selects a model** — it is raw extra
  `meept-bench run` args passthrough (e.g.
  `MEEPT_GATE_MODEL="--task file-write"`); a stale model-id value
  (contains `/`) is passed through and corrupts the run, so the hook
  prints a deprecation warning whenever it is set. Unset it to silence.
- **Re-baseline deliberately** after an intended behavior change:
  `cp ~/git/meept-bench/results/gate-pre-push/results.jsonl \
      ~/git/meept-bench/results/baseline/regression.jsonl`

Requires the meept-bench repo (`MEEPT_BENCH_DIR`, default
`~/git/meept-bench`); the rig builds its own daemon from the pushed
worktree, so no live daemon is needed.
