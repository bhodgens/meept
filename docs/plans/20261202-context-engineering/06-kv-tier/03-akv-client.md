# AKV Payload Client + Capability Probe — Implementation Leaf

> **For the implementing agent:** implement ALL tasks below using TDD.
> Gate tests exist (akv_test.go: TestAKVProbeFallback,
> TestAKVDisabledNeverSendsFields). Do NOT edit gate tests. Do NOT commit.
> Do NOT use read_file on existing source files — search_files or terminal
> cat. Write once, never read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** C10 — AKV drop_message/reposition optional payload fields,
  capability probe (strict-400 and lenient-silent outcomes), per-session
  capability cache, message-index mapping over the FULL history.
- **Dependencies:** branch 02 COMPLETE (client.go option hunk), 01 (verify
  pattern); branch 04 (prefix blocks — indices include blocks? NO: AKV
  indices are over the SENT messages; blocks are messages too — mapping
  must count them; pin the mapping with blocks present)
- **Estimated Context:** 70K
- **Budget:** wall 25m | calls 100 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C

## Goal

When llm.akv.enabled (config) and the endpoint proves AKV capability, the
client MAY attach OPTIONAL top-level payload fields drop_message /
reposition (zero-based indices into the SENT messages array; drop
executes before reposition at the same boundary) per the AKV protocol.
The probe: first enabled call carries ONE trivial reposition; outcome
(A) response usage.prompt_tokens_details contains drop_skipped_tokens or
repos_tokens keys => capable, fields may flow per policy; outcome (B)
HTTP 400 => not capable, cache, never send again; outcome (C) 200 but no
echo keys => lenient-ignore, cache not-capable, never send again. The
client NEVER removes messages from the request (full history always).
Policy v1: drops only tool-role observations older than the last K
sent-turn boundaries; reposition after drops every 2nd boundary past
turn 4 (AKV README canonical). Every payload decision logged once per
change (not per call).

## Context

- internal/llm/client.go:1803 — ChatOption; chatOptions struct is at
  :1656 (same file). Payload assembly: grep the request-build function
  (buildChatRequest region) — fields attach at the TOP LEVEL of the
  JSON body, beside "messages" (exemplar: prompt_cache_key attach at
  client.go:1012-1016, payload map before marshal).
- Usage echo: internal/llm/models.go:675 — PromptTokensDetails struct
  {CachedTokens}. ADD DropSkippedTokens/ReposTokens as OPTIONAL ints
  (json omitempty, tolerate absent) — parsing must not break non-AKV
  servers.
- Config: [llm.akv] {enabled (false), k (12), reposition_start (4),
  reposition_every (2)} near the context_firewall block (schema.go:1539
  region); loop maps to a small llm.AKVConfig struct (import-cycle rule).
- Capability cache: per (endpoint host, session) — hold on the Client
  (sync.Map or mutex map; no I/O under mutex — set outside lock).
- Serialization: buildChatRequest gains the two fields ONLY when
  capability==proven && policy produced operations. Zero-value config =>
  fields never constructed (gate F19 second test).
- The probe request carries a trivial reposition ONLY when the turn has
  >= reposition_start boundaries; else the first eligible call probes.

## Verified Anchors

- internal/llm/client.go:1803 — type ChatOption func(*chatOptions)
- internal/llm/client.go:1014 — prompt_cache_key payload attach (top-level attach exemplar)
- internal/llm/models.go:675 — PromptTokensDetails{CachedTokens int}
- internal/config/schema.go:1539 — LLMContextFirewallConfig region

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
C10 verbatim (../master.md) + config struct llm.AKVConfig (llm-side,
mapped from config) + Client capability cache.
```

### What This Leaf Consumes

- chatOptions (branch 02 pattern); models.go usage parsing; config.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Config [llm.akv] + llm.AKVConfig + loop->client mapping (ChatOption WithAKV or config-on-client — follow the session-affinity SetSessionAffinityConfig pattern: client-level setter, NOT per-call options; grep SetSessionAffinityConfig for the setter exemplar) | Modify: internal/config/schema.go, internal/llm/client.go (setter + struct), internal/agent/loop.go (mapping hunk) | `go build ./internal/llm/ ./internal/config/ ./internal/agent/` | types undefined (gate) | compiles |
| T2 | Usage parsing: DropSkippedTokens/ReposTokens optional on PromptTokensDetails (all parse sites — grep PromptTokensDetails constructions: client.go :3797-3798 region and any others; streaming + non-streaming) | Modify: internal/llm/models.go, internal/llm/client.go | `go build ./internal/llm/ && go test -p 2 ./internal/llm/ -run TestAKVUsageEcho -count=1` (pin appended) | fields undefined | green |
| T3 | Capability probe + cache: first eligible enabled call sends trivial reposition; classify A/B/C per Goal; cache per (host, session); B/C => never again; A => policy ops flow. Pins appended: strict-400 (FakeLLM HTTPStatusResponse), lenient-silent (200 no echo), capable (echo present) | Modify: internal/llm/client.go (probe logic — new file internal/llm/akv_client.go for logic, wire into buildChatRequest with ONE attach hunk) | `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run TestAKVProbeFallback|TestAKVDisabledNeverSendsFields -count=1` | gate RED | GREEN |
| T4 | Policy ops: observation-drop selection (tool-role messages older than last K sent boundaries; indices over FULL sent array INCLUDING prefix blocks — mapping helper + pin) + reposition schedule; logs once per change | Modify: internal/llm/akv_client.go | `go test -p 2 ./internal/llm/ -run TestAKVIndexMapping|TestAKVPolicySelection -count=1` (pins appended) | pins absent | green |
| T5 | Docs: AKV client section (protocol fields, probe outcomes, policy defaults, the never-remove-messages invariant, requires an AKV-patched SGLang server — link the paper repo; user rule: meept never installs it) | Modify: docs/workflows/<runtime doc>.md, docs/reference/http-api.md if payload docs live there | visual | n/a | docs updated |

## Self-Verification Checklist

- [ ] Gates F19 GREEN; build/vet/gofmt clean; all pins green
- [ ] Disabled => fields never constructed (structural: the map key never
      added — pin greps the recorded body)
- [ ] Full history ALWAYS sent (pin: messages array length identical
      with and without ops)
- [ ] Probe fires at most once per (host, session); B/C cached as
      not-capable
- [ ] Flag-off byte-identical; gate edits absent; deadcode clean

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail; 3. Deviations (esp. setter
pattern chosen and why); 4. The exact payload key shapes.

## Review Checklist (For Review Agent)

- [ ] Attach is top-level beside messages (client.go:1014 exemplar)
- [ ] Parse tolerant: absent echo keys = zero ints, no error
- [ ] No per-call logging spam (once per policy change)
- [ ] Setter nil-guarded; capability map bounded (LRU or per-session map
      with session cleanup — report the bound)

Output: APPROVED or specific gaps with file + line references.

## Notes

- Strict OpenAI-compatible servers REJECT unknown fields (pydantic) —
  outcome B is the common cloud case; the probe must not poison the
  session (a 400 on the probe call = the REAL turn for that iteration
  failed: RETRY the turn once WITHOUT fields before caching not-capable,
  so the user's turn never dies to a probe. Pin this retry.)
- Indices: AKV expects zero-based indices over the CURRENT request's
  messages array — recompute every call (history grows; stale indices
  are wrong by construction).
