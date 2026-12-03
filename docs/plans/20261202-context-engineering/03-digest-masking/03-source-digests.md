# Source Digests + Spill Recall — Implementation Leaf

> **For the implementing agent:** implement ALL tasks below using TDD.
> Gate tests exist (digest_test.go: TestSourceDigestAtEntry,
> TestSpillRecallPointer). Do NOT edit gate tests. Do NOT commit. Do NOT
> use read_file on existing source files — search_files or terminal cat.
> Write once, never read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** M5 — deterministic digest of oversized tool outputs at
  result-entry time; original stored to spill; digest + recall pointer
  rendered into the conversation.
- **Dependencies:** none (parallel with leaf 01)
- **Estimated Context:** 70K
- **Budget:** wall 25m | calls 100 | thinking full
- **Budget exceptions:** `go test -p 2 ./internal/agent/` ~130s
- **Concurrency Group:** A

## Goal

Tool outputs above a threshold are digested deterministically when they
ENTER the conversation (not at compaction time): definition lines, grep
hits, test outcomes, head+tail preserved; outputs under 300 chars kept
verbatim (paper rule); the full original goes to the existing SpillService
and the conversation keeps a digest + a recall pointer. Zero model calls.
Opt-in [agent.tool_digest] {enabled, threshold_tokens, verbatim_max_chars};
flag-off byte-identical (today's ToolResultMaxTokens truncation path stays
the default).

## Context

- Entry path: internal/agent/loop.go:6981-7001 — per-result budget
  (ToolResultMaxTokens 3000, dynamic budget decay, ToCompressedJSON)
  feeding both the compression pipeline and storage. The digest hook sits
  AFTER the existing budget decision: outputs that would be truncated by
  the 3000 ceiling are digested instead when enabled.
- Fence wrapping: AddToolResult (conversation.go:512) wraps with
  `<<<TOOL_OUTPUT:<id>>>...<<<END_TOOL_OUTPUT>>>`. The digest must live
  INSIDE the fence (the fence marks untrusted content; the digest is
  derived from it) — fence identity rule holds byte-for-byte.
- Spill: internal/llm/spill.go:67 NewSpillService, :98 Spill(ctx,
  sessionID, content) — already writes sha256-named files under
  $MEEPT_HOME/spill/<sanitized-id>/ and returns a pointer line. Add ONE
  exported recall helper: ReadSpilled(ctx, meeptHome, sessionID, ref) -
  reads a spilled file by its pointer reference (grep the pointer-line
  format in spill.go and parse it).
- Determinism: digest text must be a pure function of content — no
  timestamps, no durations, no map iteration order (sort lines).
- Digest content rules (paper MX): kept definition lines (grep for
  func/class/def patterns), search-hit lines (grep -n output shape),
  test outcome lines (PASS/FAIL/ok), first 1400 + last 400 chars,
  dedup consecutive blank lines, cap digest at ~600 tokens
  (1800 chars) — beyond that, head/tail only.

## Verified Anchors

- internal/agent/loop.go:5669 — ToolResultMaxTokens = 3000
- internal/agent/loop.go:6981-7001 — dynamic tool budget region
- internal/agent/conversation.go:512 — AddToolResult
- internal/llm/spill.go:67/:98 — NewSpillService / Spill
- internal/llm/tool_output_markers.go:27 — ToolOutputMarkerEnd
- internal/config/schema.go:2818 — schema region for [agent.tool_digest]

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
package llm
// On SpillService:
func (s *SpillService) ReadSpilled(ctx context.Context, sessionID, ref string) (string, error)
// ref = the pointer-line reference Spill() returned; error on missing file.
```
Plus internal/config ToolDigestConfig and an internal/agent digest helper
(package-internal, no new exported agent symbols).

### What This Leaf Consumes

- SpillService (exists); AddToolResult (exists); loop budget region.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Config ToolDigestConfig {Enabled, ThresholdTokens (default 3000), VerbatimMaxChars (default 300)} + defaults + loop wiring | Modify: internal/config/schema.go, internal/agent/loop.go | `go build ./internal/config/ ./internal/agent/` | fields undefined | compiles |
| T2 | Digest helper (package-internal agent): classify lines, head+tail, deterministic ordering (sorted stable), cap; pure function + table-driven pin appended to an EXISTING internal/agent test file (same input -> same digest, -count=10; under-300-char passthrough verbatim) | Create: internal/agent/tool_digest.go; Modify: existing internal/agent/*_test.go (append) | `go test -p 2 ./internal/agent/ -run TestToolDigestDeterministic -count=10` | helper undefined | green x10 |
| T3 | Entry hook: enabled + over-threshold => spill original + render `<<<TOOL_OUTPUT:id>>>digest + pointer line<<<END_TOOL_OUTPUT>>>` through the SAME AddToolResult path (fence identity); disabled/under-threshold => today's path unchanged | Modify: internal/agent/loop.go (budget region) | `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run TestSourceDigestAtEntry|TestSpillRecallPointer -count=1` | gate RED | GREEN |
| T4 | ReadSpilled on SpillService + recall tool plumbing: the pointer line must be machine-actionable — verify the file_read tool path can follow it (the pointer format from spill.go names the file; test reads it back byte-identical to the original) | Modify: internal/llm/spill.go (+ ReadSpilled) | `go test -p 2 ./internal/llm/ -run TestReadSpilled -count=1` (pin appended to existing spill test file if present, else internal/llm existing test file) | method undefined | green |
| T5 | Docs: digest section (thresholds, digest rules, recall) in the loop workflow doc + config template comment block in config/meept.json5 [agent] region (comment-only addition matching template style) | Modify: docs/workflows/<loop doc>.md, config/meept.json5 | visual | n/a | docs updated |

## Self-Verification Checklist

- [ ] Gate F8 GREEN; package sweep green; build/vet/gofmt clean
- [ ] Digest deterministic (-count=10); under-threshold verbatim
- [ ] Fence bytes identical (pin proves it); pointer line parseable
- [ ] Flag-off byte-identical; no gate edits; spilled files under
      $MEEPT_HOME/spill/ reuse the existing retention sweep (no new
      retention code)

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail; 3. Deviations; 4. Pointer-line
format (exact bytes).

## Review Checklist (For Review Agent)

- [ ] Digest rules per Goal (definitions/hits/outcomes/head/tail/cap)
- [ ] No timestamps/durations/map-order in digest text
- [ ] Recall round-trips byte-identical (gate)
- [ ] Spill retention sweep untouched (30-day default still applies)
- [ ] No new exported agent symbols (deadcode)

Output: APPROVED or specific gaps with file + line references.

## Notes

- The existing `file_read` tool re-reads spilled files for free once the
  pointer line names a path — T4 verifies, does not modify the tool.
- Digest placement INSIDE the fence matters: security fencing treats
  fence content as untrusted; the digest is untrusted-derived text and
  must not escape the fence.
- Threshold is TOKENS (3000 default = today's ceiling) to align with the
  budget region; the verbatim rule is CHARS (300) per the paper.
