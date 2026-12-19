# Leaf 10: First-Class Local Providers - Implementation Leaf

> **For the implementing agent:** Implement with TDD against gate G-RTS F8.
> Do NOT commit. No read_file — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Finding J — vLLM and llama-server as named CanonicalProviders
  (today only reachable via generic OpenAI-compat base_url).
- **Dependencies:** G-RTS (TESTS_VALIDATED)
- **Estimated Context:** 45K
- **Budget:** wall 20m | tool calls 80 | thinking low — catalog entries per HI
- **Concurrency Group:** E

## Goal

MECHANICAL LEAF: minimal deliberation; do not re-derive pinned contracts.
internal/llm/provider_registry.go: add ProviderIDVLLM ("vllm",
http://localhost:8000/v1) and ProviderIDLlamaServer ("llama-server",
http://localhost:8080/v1) entries mirroring the ollama/lmstudio shape
(:116-132: transport openai_chat, AuthEnvVar-with-no-APIKey local idiom,
DocURL, Capabilities incl. CapToolConstraint=vllm/llama.cpp modes —
ToolConstraint constants live in models.go:253-257/gbnf.go:14-20).
Context discovery: vLLM exposes /v1/models (generic path already works —
confirm the discovery client handles these without a new fetcher; llama.cpp
/props already covered by context_discovery.go — wire its provider id).
Health: reuse existing local-provider probe path (grep lmstudio health
handling and mirror). No new transport.

## Verified Anchors

- provider_registry.go:17-18 (ids), :116-132 (ollama entry shape)
- context_discovery.go:288-341 (llama.cpp /props fetch exists)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- ProviderIDs `vllm`, `llama-server` + catalog entries

### What This Leaf Consumes

- existing generic openai-compat client + discovery

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | entries + caps + defaults | internal/llm/provider_registry.go (+discovery wiring if needed) | `go test ./internal/llm -run 'TestVLLMLlamaFirstClass|TestCanonicalProviders' -count=1` | was RED | GREEN | |

## Self-Verification Checklist

- [ ] Existing provider tests green; no behavior change for generic
      base_url users
- [ ] fmt/lint

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** tail
3. **Deviations:** [none / discovery reuse notes]

## Review Checklist (For Review Agent)

- [ ] Entries match the local-provider idiom exactly
- [ ] APPROVED or gaps
