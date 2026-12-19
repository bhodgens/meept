# Leaf 09: Injection Enforcement Tier - Implementation Leaf

> **For the implementing agent:** Implement with TDD against gate G-SEC F7.
> Do NOT commit. No read_file — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Finding G — move orchestrator injection detection from
  warn-only to a two-tier warn/quarantine policy.
- **Dependencies:** G-SEC (TESTS_VALIDATED)
- **Estimated Context:** 55K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Concurrency Group:** D

## Goal

Boundary markers (prompt_guard WrapToolOutput) stay the primary defense —
unchanged. Add the enforcement tier where findings are graded:
1. Locate DetectInjection call sites in internal/agent (orchestrator.go
   region audit cites :188-199; verify live positions).
2. Config `security.injection_mode` = warn (default — no behavior change)
   | quarantine. NEVER default-on: false-positive quarantine bricks
   sessions (owner-visible risk; documented in master Open Qs).
3. quarantine: high-confidence findings -> content REPLACED in context by
   the existing sanitizer notice + audit log record (auditlog append,
   type injection_quarantined) + the turn is flagged so the gate/attention
   surface can show it; medium/low -> warn path (today).
4. Confidence source: prompt_guard/DetectInjection's existing severity
   output — do not invent scoring; map its tiers.

## Verified Anchors

- internal/security/prompt_guard.go (DetectInjection return shape — read
  its signature before wiring)
- internal/agent/orchestrator.go (warn site)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `security.injection_mode` config; audit record type string

### What This Leaf Consumes

- existing severity output + auditlog append

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | mode config + quarantine branch | internal/agent (+internal/security if severity mapping lives there), schema.go | `go test ./internal/agent ./internal/security -run 'TestInjectionQuarantine|TestPromptGuard' -count=1` | was RED | GREEN | warn pin stays green |

## Self-Verification Checklist

- [ ] warn default byte-identical behavior; bypass test suite green
      (prompt_guard_bypass_test.go untouched)
- [ ] fmt/lint

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** tail
3. **Severity mapping used:** [tiers chosen]

## Review Checklist (For Review Agent)

- [ ] Quarantine cannot trigger on benign markdown/JSON edge cases the
      bypass suite covers
- [ ] APPROVED or gaps
