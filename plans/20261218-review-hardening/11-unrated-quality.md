# Leaf 11: Unrated Model Policy - Implementation Leaf

> **For the implementing agent:** Implement with TDD against gate G-RTS F9.
> Do NOT commit. No read_file — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Finding K — zero-Quality silent degradation in routing.
- **Dependencies:** G-RTS (TESTS_VALIDATED)
- **Estimated Context:** 40K
- **Budget:** wall 20m | tool calls 70 | thinking full
- **Concurrency Group:** E

## Goal

internal/llm/quality.go: zero Quality currently passes silently, so
complexity-aware routing falls to cost/health ordering. Add config
`llm.unrated_policy` = warn (default) | floor | exclude, applied in
runSelectionFilters (resolver.go:807/1076 region) AFTER the quality
filter: warn -> slog.Info once per model (rate-limited) + serve; floor ->
treated as lowest quality tier (cannot satisfy a difficulty-derived
QualityFloorFor :78 bar above floor level); exclude -> dropped from
candidates UNLESS it is the only viable option (then serve + warn, never
hard-fail selection). Derive the "quality-critical lane" definition from
the existing difficulty path (difficulty.go:19), not a new concept.

## Verified Anchors

- quality.go:10 ("zero Quality" doc), :78 QualityFloorFor
- selection.go:11-22 frozen 3-filter chain (posture->quality->admission)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `llm.unrated_policy` config + behavior

### What This Leaf Consumes

- existing filter chain (add a step INSIDE admission or after quality —
  do not reorder the frozen chain semantics)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | policy branches | internal/llm/quality.go, selection/resolver site, schema.go | `go test ./internal/llm -run 'TestUnrated|TestTier|TestResolver' -count=1` | was RED | GREEN | three table cases |

## Self-Verification Checklist

- [ ] warn default keeps today's outcomes (pin assertion)
- [ ] no cascade into spillway/tier-policy suites (they stay green)
- [ ] fmt/lint

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** tail
3. **Insertion point chosen:** [where in the chain + why]

## Review Checklist (For Review Agent)

- [ ] exclude mode can never starve a request (last-resort rule live)
- [ ] APPROVED or gaps
