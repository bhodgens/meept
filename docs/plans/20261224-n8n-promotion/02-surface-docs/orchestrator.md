# Agent Surface + Docs - Branch Orchestrator

> **For the executing agent:** Branch orchestrator. Same protocol as
> ../01-promotion-engine/orchestrator.md: delegate, review in-session,
> commit per leaf, update tracking. Leaves never commit.

## Meta

- **Parent:** ../master.md
- **Role:** Branch
- **Children:** 3 leaves
- **Scope:** n8n MCP catalog entry (execute-only agent surface),
  shipped skills (usage + promotion-reading), callback conformance test.

## Goal

Expose n8n to meept agents the SAFE way (search/read/execute only),
teach agents the surface (tool-family rule: catalog entry + usage skill
ship together), and pin the n8n->meept callback behavior with a test so
the round-trip contract C10 is proven, not assumed.

## Context

- Catalog pattern (5 files + 2 regens + live-tier traps): skill
  `meept-development` references/mcp-catalog-native-binary-2026-09-05.md
  Parts 1-5. Follow it exactly: entry, catalog_test mirror, doc-count
  sweep, docs-build regen, integration doc section.
- ServerConfig field names: READ internal/tools/mcp manager/transport
  first; the entry shape in master C9 is a sketch (Q1 open question).
- The daemon-side actuator client is Go code (branch 01); the catalog
  entry here is for AGENT tool traffic only and MUST exclude builder
  tools via the documented allowlist convention (per-agent
  additional_tools; no engine enforcement — feature doc states the rule).

## Interface Contracts

Consumes C9 (catalog shape) and C10 (callback envelope) from
../master.md. Exposes: the live tool-name list (`n8n.<tool>` strings)
that the skills leaf cites verbatim.

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 1 | 01-catalog-entry.md | leaf | none | 35K | G |
| 2 | 02-skills-and-feature-doc.md | leaf | 01 + branch 01 merged | 30K | H |
| 3 | 03-callback-conformance.md | leaf | none | 25K | G |

Wave 1: 01 + 03 (disjoint: config/mcp + test file). Wave 2: 02 (cites
final names + CLI verbs from 09).

## Dispatch Protocol

Per-leaf protocol identical to ../01-promotion-engine/orchestrator.md:
delegate_task brief = goal + leaf doc + master contracts verbatim +
worktree path + "Do NOT commit / Do NOT run git add" + exact verify
commands; orchestrator reviews in-session (read diff, run verify cmds,
check contracts), commits the leaf's exact files
(`feat(n8n-surface): <leaf>` / `test: ...`), updates the tracking table,
files GitHub issues for leaf-reported Discovered issues.

Waves: 1 = 01-catalog-entry + 03-callback-conformance (file-disjoint);
2 = 02-skills-and-feature-doc (needs merged catalog names + CLI verbs).

## Coding Conventions

- JSON5 trailing commas: leave them; Go loader is the parse authority.
- Skills ship under `config/skills/` (repo truth) — deployment to
  `~/.meept/skills/` is the orchestrator's post-merge action, recorded in
  tracking notes (never a leaf's job; live daemon restarts are owner-
  gated -> root orchestrator runs them at integration).

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 01-catalog-entry | PENDING | 0 | |
| 02-skills-and-feature-doc | PENDING | 0 | |
| 03-callback-conformance | PENDING | 0 | |

## Integration Test Plan

1. `go test ./internal/config/ -run TestCatalog` green.
2. `make docs-build && make docs-check` green (counts + llms-readme).
3. Skill parse test green (ParseSkillMetadataOnly + ParseSkillFile pattern
   from mcp-catalog reference Part 5).
4. `go test ./e2e/suites/<chosen>/ -run WebhookCallback` green (leaf 03).

## Test Gate

| Feature | Unit test | Behavior test | Status |
|---------|-----------|---------------|--------|
| Catalog entry shape | catalog_test mirror | - | PENDING |
| Callback envelope (C10) | - | 03-callback conformance e2e | PENDING |
| Skills parse | parse test | daemon boot count-delta (owner-gated, integration time) | PENDING |

## Execution Budgets

../master.md §Execution Budgets rows 02/01-03 are authoritative. Dispatch
policy: same as master.

## Review Checklist

- [ ] catalog entry enabled:false; description says n8n install required
- [ ] every doc-count bumped (grep preconfigured / catalog servers, both
      research md+json) — CI research-harness-check green
- [ ] skills frontmatter: examples field present (capability index feeds
      on it); risk_level set (execution family = medium? justify in report)
- [ ] NO builder tool names appear in any agent-facing allowlist text
- [ ] leaf 03 test asserts current raw-body-as-prompt behavior explicitly
      (it is a security-relevant pin, label it as such with a dated comment)

## Notes

- If ServerConfig lacks header/env support (Q1), leaf 01 files the
  GitHub issue, lands the entry disabled-with-placeholder-url, and the
  live-acceptance leaf carries the config fix-forward cell.
