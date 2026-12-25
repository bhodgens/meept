# Gate Tests: Promotion Engine - Test-Gate Leaf

> **For the implementing agent:** You are the test implementer for this
> gate leaf. Write TESTS ONLY — no implementation files, no stubs beyond
> what a compiling test requires. Every test must fail for
> MISSING-IMPLEMENTATION reasons (compile error counts as RED here:
> packages do not exist yet). Do NOT commit — the orchestrator validates
> and commits. Use write_file; never read_file on source files you just
> wrote.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** Unit-test skeletons for the n8n client contract (C1/C2),
  breaker (C3), scanner (C6), registry (C5), and proposal mapping (C8),
  written against the frozen contracts in ../../master.md.
- **Dependencies:** none
- **Estimated Context:** 25K
- **Budget:** wall 25m | tool calls 60 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** E

## Goal

Land the behavioral pins the engine leaves must turn green. Tests encode
the CONTRACT, not implementation: exact wire request shapes per tool,
breaker state math, scanner block/warn decisions, registry schema
round-trip, reflection-type mapping. When a later leaf disagrees with a
gate test, the orchestrator arbitrates against ../../master.md; the
lesser artifact updates to the greater.

## Context

- Contracts C1-C8: `../../master.md` §Interface Contracts — copy
  signatures into test files verbatim; do not improvise names.
- Wire citations: `docs/plans/n8n-spec-refs/mcp-tools-reference.md`
  (line map in C2).
- Test style: grep an existing pure unit test (e.g.
  `internal/tools/mcp/protocol_test.go`) and match its table-driven
  shape. Stdlib testing only.
- Packages do not exist yet — tests in `package n8n` / `package promotion`
  will not compile until the impl leaves land. That is the intended RED.

## Verified Anchors

- `docs/plans/20261224-n8n-promotion/master.md` — C1-C8 text (authoritative)
- `docs/plans/n8n-spec-refs/mcp-tools-reference.md:244-276` — publish_workflow params incl. versionId
- `docs/plans/n8n-spec-refs/mcp-tools-reference.md:118-166` — execute_workflow modes

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Test files (exact paths):
  `internal/integrations/n8n/client_contract_test.go`
  `internal/integrations/n8n/breaker_test.go`
  `internal/integrations/n8n/promotion/scanner_test.go`
  `internal/integrations/n8n/promotion/registry_test.go`
  `internal/integrations/n8n/promotion/stage_test.go`
  `internal/skills/lifecycle/evolver_promote_test.go`
- Helper: `internal/integrations/n8n/testhelper_test.go` — a minimal
  inline JSON-RPC echo server (httptest) used ONLY by client_contract
  tests to assert REQUEST shape; the full fake arrives in leaf 02 and
  must not be depended on here.

### What This Leaf Consumes

- [C1/C2/C3/C4/C5/C6/C7/C8] - all from ../../master.md, verbatim.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | client_contract_test.go | Create: test file | `go vet ./internal/integrations/n8n/ 2>&1` | undefined: NewClient | vet fails ONLY on undefined n8n symbols (no syntax errors) | Given C1 signatures; When written as tests; Then they express: per-tool expected JSON-RPC params object, bearer+MCP headers asserted, result.content[0].text parsed to C1 structs, APIError fields populated on tool error result |
| T2 | breaker_test.go | Create: test file | `go test ./internal/integrations/n8n/ -run Breaker` | compile fail | (later) pass | Given injected clock + probe stub; When 3 consecutive transport failures; Then state=open, zero HTTP calls while open, probe backoff series exactly 30/60/300/900s, success -> halfOpen -> closed |
| T3 | scanner_test.go | Create: test file | `go test ./internal/integrations/n8n/promotion/ -run Scanner` | compile fail | (later) pass | Given fixtures per C6 rule; Then each returns the frozen severity; cron parse: `*/1 * * * *` blocks at MinInterval=300; expression-in-URL `{{` blocks; allowed-host passes |
| T4 | registry_test.go | Create: test file | `go test ./internal/integrations/n8n/promotion/ -run Registry` | compile fail | (later) pass | Given C5 schema; Then Upsert/Get/MarkDrift round-trips; second Upsert same proposal_id updates; WAL pragma active (PRAGMA journal_mode query) |
| T5 | stage_test.go | Create: test file | `go test ./internal/integrations/n8n/promotion/ -run Stage` | compile fail | (later) pass | Given C4 Meta fixtures; Then transition table complete incl. adopt-on-crashed-create (search by name finds wfid) and terminal-vs-transient (C7) routing |
| T6 | evolver_promote_test.go | Create: test file | `go test ./internal/skills/lifecycle/ -run Promote` | mapReflectionType returns ok=false | (later) pass | Given reflection proposal type "n8n_promote"; Then maps to ProposalPromote + verify action "promote_workflow"; existing "skill_create"/"skill_update" mappings unchanged |

Gate rule: no test may assert implementation internals (unexported names)
except where C4 names the Meta keys, which are a wire contract.

## Self-Verification Checklist

- [ ] Only *_test.go files created; zero non-test .go files
- [ ] Every file compiles-clean except undefined refs to C1/C5/C6 symbols
- [ ] No network, no sleeps > 100ms (injectable clock in T2)
- [ ] t.Name list matches the matrix in orchestrator.md Test Gate
**DO NOT COMMIT.** The orchestrator validates and commits gate tests.

## Completion Report Format

1. **Files touched:** every test file path
2. **Verify command + output:** the six verify lines + error excerpts proving RED reason
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] RED reason per task is missing-implementation, not test bug
- [ ] Signatures mirror C1-C8 verbatim (diff against master.md text)
- [ ] No weakened assertions (no `t.Skip`, no empty table)
- [ ] testhelper server asserts headers (Authorization, MCP-Protocol-Version)

## Notes

- T1 is the largest (~15 cases: one per client method + error matrix).
  Keep request-shape assertions in a table: {method, args, wantParamsJSON}.
- If testify is the package-local style (check first!), match it; the
  lifecycle test in T6 MUST copy the style of its neighboring files.
