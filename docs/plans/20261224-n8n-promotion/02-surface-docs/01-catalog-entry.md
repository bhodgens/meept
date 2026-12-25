# n8n MCP Catalog Entry - Implementation Leaf

> **For the implementing agent:** Follow the catalog pattern exactly.
> Do NOT commit.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** config/mcp_servers.json5 entry + contract test + doc-count
  sweep + docs-build regen + integration-doc section.
- **Dependencies:** none
- **Estimated Context:** 35K
- **Budget:** wall 25m | tool calls 70 | thinking low
- **Budget exceptions:** `make docs-build` (~100s, declared bounded)
- **Concurrency Group:** G

## Goal

Register the n8n instance MCP server so meept agents can search/read/
execute workflows. Ships disabled (instance not up yet — installed-
binary rule analog). Name-uniqueness assertion added while in there
(pattern reference: obscura fix).

## Context

- Pattern: skill meept-development references/mcp-catalog-native-binary-
  2026-09-05.md Parts 1-5 + Part 4 (bare-name rule — N/A here, this is an
  http entry; url is machine-specific -> placeholder + enablement note).
- READ internal/tools/mcp ServerConfig + LoadMCPConfig first: exact field
  names for type http entries (url? transport.headers? env expansion?).
  C9 sketch defers to the struct (Q1). If headers unsupported: entry
  lands with url only, issue filed, token documented as instance-side
  requirement in the integration section.
- URL value: `http://REPLACE-N8N-HOST:5678/mcp-server/http` placeholder —
  live-acceptance leaf replaces in user tier.

## Verified Anchors

- config/mcp_servers.json5 - current enabled/disabled counts (grep count
  before editing; do not trust this leaf's memory of "21/6")
- internal/config/catalog_test.go - mirror the closest http-type entry test

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Catalog entry name `n8n`; tool namespace `n8n.<tool>` for the
  execute-family tools (search_workflows, get_workflow_details,
  execute_workflow, get_workflow_execution — the documented recommended
  agent allowlist).

### What This Leaf Consumes

- [C9]

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | entry | Modify: config/mcp_servers.json5 | `go test ./internal/config/ -run TestCatalogN8n` | no entry | enabled:false, category, description (lowercase, notes n8n instance required) | |
| T2 | contract test | Modify: internal/config/catalog_test.go | `go test ./internal/config/ -run TestCatalog` | missing | TestCatalogN8nEntry mirrors pattern + name-count assertion | |
| T3 | doc-count sweep | Modify: AGENTS.md, docs/workflows/tool-routing.md, docs/configuration/llm-lifecycle.md, docs/feature-comparison-matrix.md, docs/research/harness-techniques.md+.json | `make research-harness-check` | drift | counts consistent in md+json | |
| T4 | regen | Modify: docs/generated/llms-readme-full.txt | `make docs-check` | stale | green | |
| T5 | integration doc section | Modify: docs/workflows/external-integrations.md | docs-check | missing | what it is, enable path (3 surfaces), tool namespacing, SECURITY NOTE: builder tools must stay off agent allowlists; promotion actuator uses a separate connection | |

## Self-Verification Checklist

- [ ] counts verified by grep, not memory; both research files updated
- [ ] entry parses via Go loader (catalog tests are the authority)
**DO NOT COMMIT.**

## Completion Report Format

1. Files touched 2. Verify outputs 3. Deviations (esp. ServerConfig field
   reality vs C9 sketch)

## Review Checklist (For Review Agent)

- [ ] disabled by default; enablement steps correct for http type
- [ ] no token value anywhere in repo files
- [ ] doc security note matches master's split-surface rule verbatim in
      substance

## Notes

- Live-tier copy (~/.meept/mcp_servers.json5) happens at owner-gated
  integration, NOT here (repo copy is source of truth).
