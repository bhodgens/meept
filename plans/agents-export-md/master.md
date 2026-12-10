# Master: agents export/import (phase A — shareable EMPLOYEE.md, DB stays source of truth)

## Goal and architecture

Add `meept agents export <id> [path]` so a hired employee (definition +
constitution in the sqlite store) renders back to an EMPLOYEE.md file that
`meept agents create <file>.md` re-imports unchanged. Employees become
shareable as files. The database remains the runtime source of truth (owner
ruling 2026-12-09); this tree adds no file-watcher, no discovery tier, no
storage flip.

Architecture:
- Renderer lives in `internal/employeemd` as the exact inverse of `Parse`
  (`internal/employeemd/md.go:35`). Input = the `agents.get` RPC result map
  (json encoding of `employee.Employee`: embedded `bot.BotDefinition` +
  `constitution`), which the CLI already holds after `client.Call("agents.get", ...)`.
- CLI leaf registers `newAgentsExportCmd()` in `cmd/meept/agents_cmd.go`
  `newAgentsCmd()` (line ~60-85) and extends the `agentsLong` examples.
- Tests are hermetic e2e only (repo hard rule): extend suite
  `employee-markdown` with export + round-trip scenarios; update
  `e2e/manifest.json` (suite scenario strings + scenario entries; path_map
  already maps `cmd/meept/` and `internal/employee/` to employee-markdown).
- Docs: `docs/workflows/employees.md` gains an export/share section.

## Interface Contracts

Frozen. Both leaves pin these exact values; the e2e leaf asserts them.

C-1 Renderer API (package `employeemd`, file `internal/employeemd/export.go`):

```go
// Render produces an EMPLOYEE.md (YAML frontmatter + markdown body) from an
// employee definition map shaped like the agents.get RPC result (json of
// employee.Employee). Byte-compatible inverse of Parse: employeemd.Parse(
// Render(def)) reproduces the definition map for every Parse-supported key.
func Render(def map[string]any) ([]byte, error)
```

- Input map keys (all optional except `id`): `id`, `name`, `description`,
  `model`, `memory_scope`, `tools`, `constraints` (map with JSON keys
  `max_iterations`, `timeout` (integer nanoseconds), `max_tokens_per_turn`,
  `daily_budget_cents`, `max_invocations_per_day`), `triggers`, `enabled`,
  `executor_agent`, `constitution`, `goals`, `prompt` (string → body).
- Output: `---\n<yaml>\n---\n\n<prompt>\n`. Frontmatter: `id`, then
  present scalar keys, then `tools`, `constraints`, `triggers`, `enabled`,
  `executor_agent`, `constitution`, `goals` as YAML.
- Constraint folding: emit `constraints.timeout` (int ns) back as frontmatter
  `constraints.timeout_seconds` = nanoseconds / 1e9 (integer seconds). Drop
  zero-valued constraint keys. Never emit a bare top-level `prompt` key.
- `constitution` passes through as the nested JSON-decoded map verbatim
  (its `autonomy_tier` arrives as the wire string from
  `AutonomyTier.MarshalJSON`, internal/employee/constitution.go:78).
- Error cases: nil/empty map, missing/blank `id` → error (no output).

C-2 CLI surface (`cmd/meept/agents_export.go`, new file):

```go
func newAgentsExportCmd() *cobra.Command
```

- `Use: "export <id> [path]"`, `Args: cobra.RangeArgs(1, 2)`.
- Calls `connectDaemon()` → `client.Call("agents.get", {"id": id})` →
  error-check with `rpcError(resultMap)` → `employeemd.Render(resultMap)`.
- `[path]` omitted or `-` → write markdown to stdout (no trailing extra
  output). Otherwise write the file and print
  `exported agent <id> -> <path>` (lowercase, repo UI rule).
- Register in `newAgentsCmd()`: `cmd.AddCommand(newAgentsExportCmd())`.

C-3 E2E scenarios (suite `employee-markdown`, new file
`e2e/suites/employee-markdown/employee_export_test.go`):

- `employee-markdown-05`: `agents export <id> <tmp.md>` on a hired employee
  (created from fixtures/companion.md) writes a file whose frontmatter
  contains `id: companion`, purpose, and `autonomy_tier: tier_2_propose`.
- `employee-markdown-06`: round-trip — import the exported file as a second
  employee (id swapped in the fixture or via a rewritten copy), then
  `agents.get` both and assert constitution.purpose, autonomy_tier,
  constraints.risk_ceiling, and prompt body match.
- Manifest: append these two scenario strings to the employee-markdown
  suite entry and add two `scenarios[]` entries mirroring the existing
  employee-markdown-01..04 shape (diff "M", paths
  cmd/meept/agents_cmd.go + internal/employeemd/ for 05;
  e2e/suites/employee-markdown for 06 is not required — follow the existing
  entries' path style).

## Child Index

| Leaf | Scope | Est. context | Depends on | Group |
|------|-------|--------------|------------|-------|
| 01-export-renderer.md | internal/employeemd/export.go (C-1) | ~45K | none | A |
| 02-cli-export.md | cmd/meept/agents_export.go + registration (C-2) | ~35K | none (C-1 pinned) | B |
| 03-e2e-manifest.md | e2e suite test file + manifest.json (C-3) | ~40K | none (C-1/C-2 pinned) | C |
| 04-docs.md | docs/workflows/employees.md section | ~20K | none | C |

Wave 1: 01, 03, 04 in parallel (file-disjoint; 03 is test-only, its
`go vet -tags e2e` check compiles without the renderer). Wave 2: 02 after
01 passes review (02 imports employeemd.Render — build breaks without it).
Leaf 03's GREEN execution happens after 01+02 land (Integration Test Plan).

## Dispatch Protocol

1. Read the child document; dispatch via delegate_task with the full brief.
   Working dir: /Users/caimlas/git/meept/.hermes/worktrees/agents-export-md
   (branch plan/agents-export-md).
2. Every brief includes: "Do NOT run git commit. Do NOT run git add. Write
   code, run tests, report results." + the pinned contract block + exact
   verify commands.
3. Orchestrator reviews in-session (main model): read changed files, verify
   the contract, run the leaf's verify commands.
4. On gaps: re-dispatch with specific feedback (max 3 iterations).
5. Orchestrator stages the leaf's exact files and commits after review.
6. Update the Completion Tracking Table after every transition.

## Coding Conventions

- Go, gofmt-clean, package doc comments on every new file (repo style).
- Two-value map assertions; no ignored errors; no bare panic.
- UI text lowercase; no emoji. IDs via existing helpers, never rand/nanotime.
- Tests: hermetic e2e tier only; harness.Stack pattern per
  e2e/suites/employee-markdown/employee_markdown_test.go (build tag e2e).
- YAML via gopkg.in/yaml.v3 (already a Parse dependency); no new deps.
- Frontmatter must re-parse through `Parse`: after Render, run Parse on the
  bytes and diff the semantic result against the input map (this is the
  round-trip invariant, asserted in unit-free form by the e2e suite).

## Test Gate

Coverage matrix (feature → e2e → status):

| Feature | E2E test | Status |
|---------|----------|--------|
| agents export writes EMPLOYEE.md from a hired employee | employee-markdown-05 | PENDING |
| exported file re-imports with identical constitution/prompt | employee-markdown-06 | PENDING |
| regression: existing validate/create/update .md path unaffected | employee-markdown-01..04 (already GREEN) | VALIDATED (landed suite) |

Leaf 03 is the gate for leaves 01/02 acceptance: it is authored in wave 1
and executed (must go GREEN) after 01+02 land. RED-first discipline: 03's
tests fail before 01/02 exist for the missing-implementation reason only.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking tier | Gate exceptions |
|------|------|-----------|---------------|-----------------|
| 01-export-renderer | 25 min | 40-80 | full | none |
| 02-cli-export | 20 min | 30-60 | low | none |
| 03-e2e-manifest | 25 min | 40-90 | full | named: `go test -tags e2e ./e2e/suites/employee-markdown/ -run ... -p 2` boot ~2-4 min |
| 04-docs | 10 min | 10-25 | low | none |

Dispatch policy: children run under the no-progress stall watchdog, not a
wall-clock cap; steer at 1.5x, re-dispatch a subset past 2x.

## Review Checklist (per leaf)

- [ ] Contract values (C-1/C-2/C-3) implemented byte-exact, no paraphrase.
- [ ] `go build ./...` and `go vet ./...` clean in the worktree.
- [ ] Leaf verify commands pass.
- [ ] No debug artifacts, no TODOs, no placeholder values.
- [ ] No new deps in go.mod.
- [ ] No commit made by the leaf agent.

## Integration Test Plan

After all leaves REVIEWED:
1. `make build` in the worktree.
2. Full employee-markdown suite: `go test -tags e2e -p 2 ./e2e/suites/employee-markdown/`.
3. Scratch-home smoke: export companion from the harness daemon, re-import
   into a fresh scratch MEEPT_HOME, `agents list` shows it, `agents get`
   constitution equals the original (extends the
   scratch-daemon-e2e-gates skill pattern).
4. Merge plan/agents-export-md to main per the shared-tree push protocol.

## Completion Tracking Table

| Leaf | Status | Notes |
|------|--------|-------|
| 01-export-renderer | COMPLETE | commit 670aa46f8; independent round-trip proof re-run in-session (Parse(Render(example))==orig, reflect.DeepEqual) |
| 02-cli-export | COMPLETE | commit 163909357; live-daemon stdout/file byte-identity proof |
| 03-e2e-manifest | COMPLETE | commit db34aa567 (+path_map fix in 670aa46f8); suite GREEN: TestExportHiredEmployeeMarkdown 47.9s, TestExportImportRoundTrip 0.4s |
| 04-docs | COMPLETE | commit 8b5fa4b1e; make agents-check passed |

## Open Questions

- Import convenience alias (`agents import <file.md>` = create + refuse-if-exists
  hint): deliberately OUT of phase A scope; `agents create file.md` already
  imports. Revisit if owners ask.
