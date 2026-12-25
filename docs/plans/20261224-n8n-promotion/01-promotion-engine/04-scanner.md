# Structural Policy Scanner - Implementation Leaf

> **For the implementing agent:** Implement against scanner_test.go gate.
> Do NOT commit.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** `internal/integrations/n8n/promotion/scanner.go` (contract C6).
- **Dependencies:** 00T (gate committed); types from C2 workflow shape
- **Estimated Context:** 30K
- **Budget:** wall 20m | tool calls 50 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C

## Goal

Deterministic publish gate: parse a workflow graph, emit Findings per C6.
Used by leaf 07 before publishing. Pure function, no I/O.

## Context

- C6 rules table is the spec; workflow JSON shape: mcp-tools-reference
  get_workflow_details output + workflows-api create payload (nodes[]
  with type/parameters; schedule trigger cron lives in node.parameters.
  rules or similar — read the doc section for Schedule Trigger node
  shape before asserting the cron path; if unclear from docs, mark the
  rule best-effort: only block when a cron field is confidently parsed,
  else warn).
- Daemon callback pattern: AllowedHosts matching supports one special
  token `meept-daemon` expanded by the caller config to the daemon's own
  host — scanner stays host-name dumb (string match only).

## Verified Anchors

- ../../master.md C6 (defaults for BlockedNodes/MinInterval/MaxNodes)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
package promotion
type Finding struct { Rule, Severity, NodeName, Detail string }
type ScanConfig struct { AllowedHosts, BlockedNodes []string; MinInterval time.Duration; MaxNodes int }
func Scan(wf *n8n.Workflow, cfg ScanConfig) []Findings... []Finding
func (f []Finding) Blocks() bool
```

### What This Leaf Consumes

- [C1] types.Workflow; [C6] rule semantics.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | node/host extraction | Create: scanner.go | `go test ./internal/integrations/n8n/promotion/ -run Scanner` | undefined Scan | extraction cases green | Given httpRequest node; Then url host parsed (url.Parse, error -> dynamic/unparse -> block per rule) |
| T2 | all six rules | Modify: scanner.go | same | missing | every C6 fixture green | incl. blocked_node exact-type match; warn vs block severities |
| T3 | Blocks() + determinism | Modify: scanner.go | same | missing | stable output (sort findings by rule+node) | Given same input twice; Then identical slices |

## Self-Verification Checklist

- [ ] No I/O, no time.Now in Scan
- [ ] Gate fixtures all green; zero skipped
**DO NOT COMMIT.**

## Completion Report Format

1. Files touched 2. Verify output 3. Deviations

## Review Checklist (For Review Agent)

- [ ] cron rule cannot false-BLOCK on unparsable expressions
- [ ] expression-in-URL blocked BEFORE host allowlist check
- [ ] findings render-ready (strings, no nested structs) for plan text

## Notes

- Future rule ideas (sub-workflow depth, errorWorkflow presence) go to
  the GitHub follow-up issue, not scope creep here.
