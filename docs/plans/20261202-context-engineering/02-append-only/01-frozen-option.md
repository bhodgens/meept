# Frozen-Prompt Firewall Bypass — Implementation Leaf

> **For the implementing agent:** implement ALL tasks below using TDD.
> Gate tests exist (append_only_test.go: TestFirewallFrozenBypass). Do NOT
> edit gate tests. Do NOT commit. Do NOT use read_file on existing source
> files — search_files or terminal cat. Write once, never read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** C2 — WithFrozenPrompt ChatOption + processMessages bypass.
- **Dependencies:** none
- **Estimated Context:** 40K
- **Budget:** wall 10m | calls 40 | thinking low
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

MECHANICAL LEAF: minimal deliberation; do not re-derive pinned contracts;
implement, verify with the named commands, report. Give the loop a way to
tell the firewall "this message list is a frozen snapshot; do not reduce,
rewrite, or chunk it." The firewall keeps exactly one safety bound.

## Context

- internal/llm/client.go:1803 — `type ChatOption func(*chatOptions)`;
  chatOptions struct is in this file (grep `type chatOptions struct`).
- internal/llm/context_firewall.go:495/514/533 — the three Chat
  entrypoints, all calling processMessages (:599). The bypass is ONE
  check at the top of processMessages, not three (single choke point).
- boundOversizedSystemMessages (context_firewall.go:600-622) runs even
  when the firewall is disabled — it is the safety bound that MUST
  survive the bypass (it prevents oversized system messages from 400ing
  the request).

## Verified Anchors

- internal/llm/client.go:1803 — type ChatOption func(*chatOptions)
  (struct itself :1656)
- internal/llm/context_firewall.go:599 — func (f *ContextFirewall) processMessages(ctx context.Context, messages []ChatMessage) []ChatMessage
- internal/llm/context_firewall.go:615 — boundOversizedSystemMessages call site inside processMessages
- internal/llm/context_firewall.go:623-625 — the existing disabled early-return (bypass check sits beside it, same return shape)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
C2 verbatim:
package llm
func WithFrozenPrompt(enabled bool) ChatOption
// chatOptions gains: frozenPrompt bool (default false)
// processMessages: when chatOpts.frozenPrompt is true, return the input
// messages after boundOversizedSystemMessages ONLY.
```

### What This Leaf Consumes

- Existing chatOptions plumbing (how options reach processMessages: the
  three entrypoints thread opts; if processMessages cannot see chatOptions
  today, thread a bool through as a new parameter — signature change is
  package-internal, all callers are in this file + tests).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Add frozenPrompt to chatOptions + WithFrozenPrompt in a new file internal/llm/frozen_prompt.go | Create: internal/llm/frozen_prompt.go; Modify: internal/llm/client.go (chatOptions struct field only) | `go build ./internal/llm/` | WithFrozenPrompt undefined (gate) | compiles |
| T2 | Bypass in processMessages: thread the flag (parameter or field on ContextFirewall set per-call via opts) so frozen=true returns messages after the oversized-system bound, skipping compactor/compressor/overflow/chunking | Modify: internal/llm/context_firewall.go (top of processMessages + threading) | `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run TestFirewallFrozenBypass -count=1` | gate RED | GREEN |
| T3 | Package-internal pin appended to an EXISTING internal/llm test file: frozen bypass skips the compactor even when compactor+trigger are set (direct ContextFirewall unit via existing test rig patterns in context_firewall_test.go) | Modify: existing internal/llm/context_firewall_test.go (append test) | `go test -p 2 ./internal/llm/ -run TestFrozenPromptBypassSkipsCompactor -count=1` | test absent | green |

## Self-Verification Checklist

- [ ] Gate test GREEN; `go build ./...`; `go vet ./internal/llm/`; gofmt clean
- [ ] Default frozenPrompt=false => byte-identical (flagoff stays GREEN)
- [ ] boundOversizedSystemMessages runs under bypass
- [ ] No gate-test edits; no new unit test files (T3 appends)

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail; 3. Deviations (report exactly how
   you threaded the flag if processMessages needed a new parameter).

## Review Checklist (For Review Agent)

- [ ] C2 exact: name, signature, default false
- [ ] Bypass skips ALL reducers (compactor :643 region, compressor :669-682,
      overflow :684-725, chunking :738-763) but NOT the system bound (:615)
- [ ] The three Chat entrypoints all honor the flag (one choke point)
- [ ] No debug artifacts; gofmt clean

Output: APPROVED or specific gaps with file + line references.

## Notes

- ValidateContextSize (per root C3) runs in the LOOP, not the firewall —
  do not add it here.
- Codex/Anthropic clients never see the flag (firewall wraps all clients;
  the bypass is upstream of client dispatch).
