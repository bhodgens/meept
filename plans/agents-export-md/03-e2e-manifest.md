# Leaf 03: e2e export + round-trip tests and manifest update

> DISPATCH INSTRUCTION: implement every task below in the assigned worktree,
> run the verify commands, report results. Do NOT run git commit. Do NOT run
> git add. The orchestrator handles all git operations.

- Parent: plans/agents-export-md/master.md
- Scope: new file `e2e/suites/employee-markdown/employee_export_test.go`
  + edits to `e2e/manifest.json` (suite entry + two scenario entries)
- Dependencies: contracts C-1/C-2 pinned below (code not needed to author;
  GREEN run happens after leaves 01+02 land)
- Estimated context: ~40K
- **Budget:** wall 25 min | tool calls 40-90 | thinking full
  (gate exception: `go test -tags e2e ./e2e/suites/employee-markdown/ -p 2`
  boots a harness daemon, expect 2-4 min)

## Interface Contract (asserts — frozen)

Per master.md C-2: CLI `meept agents export <id> <path>` writes an
EMPLOYEE.md for a hired employee. Per C-1 the file re-parses through the
existing create path. Fixture facts (from
`e2e/suites/employee-markdown/fixtures/companion.md` + suite helpers in
`employee_markdown_test.go`):

- `companionPurpose = "Keep the operator company and report on recent work"`
- constitution autonomy_tier wire string: `tier_2_propose`
- constraints.risk_ceiling: `low`

## Tasks

1. Read `e2e/suites/employee-markdown/employee_markdown_test.go` fully —
   reuse `harness.Start`, `s.RunCLI`, `harness.DialRPC`, `getEmployee`,
   `createFromMarkdown`, `fixturePath` idioms. New file, package
   `employee_markdown`, build tag `//go:build e2e`.
2. `TestExportHiredEmployeeMarkdown` (employee-markdown-05):
   - start stack; create companion via markdown fixture; wait visible in
     agents list.
   - `s.RunCLI(t, 60s, false, "agents", "export", "companion", tmpfile)`
     into t.TempDir().
   - assert file exists, contains `id: companion`, `purpose: ` +
     companionPurpose, `tier_2_propose`, `risk_ceiling: low`, and the
     fixture prompt text somewhere in the body.
3. `TestExportImportRoundTrip` (employee-markdown-06):
   - export companion -> read bytes -> rewrite the frontmatter id line
     `id: companion` -> `id: companion-clone` (string replace on the exact
     line; keep everything else).
   - `agents create <clone.md>`; then `agents.get` both ids and assert
     constitution.purpose, autonomy_tier, constraints.risk_ceiling, and
     prompt body strings are equal between the two employees.
4. Update `e2e/manifest.json`:
   - append to the employee-markdown suite `scenarios` array:
     "employee-markdown-05 agents export <id> <file> writes an EMPLOYEE.md
     whose frontmatter carries id, purpose, autonomy_tier, risk_ceiling and
     the prompt body" and
     "employee-markdown-06 the exported .md re-imports (agents create) into
     an equal employee (constitution purpose/tier/risk_ceiling + prompt via
     agents.get)".
   - add two matching `scenarios[]` objects mirroring the existing
     employee-markdown-01..04 shape: id, suite "employee-markdown",
     diff "M", title (same wording), paths: 05 ->
     ["cmd/meept/agents_export.go", "internal/employeemd/export.go"], 06 ->
     ["cmd/meept/agents_export.go", "internal/employeemd/export.go"].
   - JSON validity: `python3 -m json.tool e2e/manifest.json` must pass.
5. RED-first check BEFORE implementation lands is expected to fail with the
   missing-implementation reason only (unknown command / file not written):
   `go vet -tags e2e ./e2e/...` clean; running the suite now must fail on
   the export CLI absence, never on rig/assertion bugs.
6. Do NOT run the full suite (orchestrator runs it after 01+02 land).

## Self-Verification Checklist

- [ ] Both tests compile: `go vet -tags e2e ./e2e/suites/employee-markdown/`.
- [ ] Assertions use exact pinned strings above (no paraphrase).
- [ ] manifest.json valid JSON; scenario ids 05/06 appear in BOTH the suite
      scenarios array and the scenarios[] list.
- [ ] No edits to the existing employee_markdown_test.go or fixtures.
- [ ] No git add / git commit run.

## Review Checklist (orchestrator)

- [ ] No implementation imports in the e2e file (live surfaces only).
- [ ] Clone-id rewrite is line-anchored (`id: companion` exact), not a
      substring that also hits `companion_updated.md`-style text.
- [ ] Manifest entries match the file's actual command surface.
