# ObsDrop vLLM Runtime Profile — Implementation Leaf

> **For the implementing agent:** implement ALL tasks below using TDD.
> Gate tests exist (kv_tier_test.go: TestObsDropProfileFlagOff). Do NOT
> edit gate tests. Do NOT commit. Do NOT use read_file on existing source
> files — search_files or terminal cat. Write once, never read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Opt-in runtime profile declaring the ObsDrop plugin contract
  for a vLLM endpoint (models.json5 provider field + launch/docs), plus
  tool-output fence convention docs for marker-based KV dropping.
- **Dependencies:** 01-slot-rewarm.md
- **Estimated Context:** 40K
- **Budget:** wall 15m | calls 60 | thinking low
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

MECHANICAL LEAF: minimal deliberation; implement to the pinned contract;
verify with the named commands; report. Meept cannot install the ObsDrop
plugin (user's NEVER-install rule) — this leaf ships the CONTRACT side:
a per-provider `obsdrop` profile block in models.json5/schema that (a)
documents the required server (vLLM 0.27.1 + plugin, OBS_K window,
--disable-cascade-attn), (b) makes meept send stable observation
delimiters the plugin can find (role:"tool" message-level delimiting —
the robust fallback from the ObsDrop report; no token-id markers), and
(c) verifies drops INDIRECTLY via TTFT + cached_tokens telemetry
(branch-01 surface) — ObsDrop defines no usage echoes (that is AKV);
a WARN at first call when TTFT does not improve, no per-call spam.

## Context

- models.json5 per-model schema: internal/llm/providers.go `type ModelDef`
  (struct at :74); ModelConfig mapping region (grep-verify exact lines
  at dispatch — the :737 area is inside the mapping, not a stable
  anchor). Profile block: `obsdrop: {enabled: false, k: 8}`
  on ModelDef; ModelConfig gains ObsDropEnabled/ObsDropK mapped at the
  construction site.
- Fence convention: tool results already carry
  `<<<TOOL_OUTPUT:<id>>>...<<<END_TOOL_OUTPUT>>>` at the message level
  (conversation.go:512) — role:"tool" messages are the droppable unit;
  the profile docs tell the operator the plugin config (markers OR
  message-level per ObsDrop README's SGLANG_OBS_MARKERS alternative).
- Verification echo: ObsDrop does not define usage echoes (that is AKV) —
  the profile's check is indirect: TTFT drop + cached_tokens behavior.
  Keep verification = TTFT (branch-01 telemetry), WARN when
  obsdrop.enabled && TTFT does not improve across the first 5 calls of a
  session (log once).
- Config template: config/meept.json5 models section comments (grep the
  models template region; models.json5 itself may be generated — check
  config/models.json5 for the documented schema and add the field docs
  there).

## Verified Anchors

- internal/llm/providers.go — ModelDef struct at :74; ModelConfig
  construction mapping region (grep-verify exact lines at dispatch;
  the :737 area is inside the mapping function, not a stable anchor)
- config/models.json5 — documented model schema (grep at dispatch)
- internal/agent/conversation.go:512 — fence convention (reference)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
internal/llm: ModelDef.ObsDrop *ObsDropProfile {Enabled bool; K int}
ModelConfig.ObsDropEnabled bool, ObsDropK int (mapped)
Validation: K in [1,64] when enabled; else config error at load.
```

### What This Leaf Consumes

- Existing ModelDef/ModelConfig mapping; TTFT metrics (branch 01).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|---------|----------------|------------|------------|
| T1 | ModelDef.ObsDrop + ModelConfig fields + mapping + validation (K bounds; enabled requires k>0) | Modify: internal/llm/providers.go, internal/llm/models.go | `go build ./internal/llm/` | fields undefined (gate) | compiles |
| T2 | Validation pin + flag-off pin appended to an existing internal/llm test file: disabled (nil) = zero behavior change; K=0+enabled = load error; K=65 = load error | Modify: existing internal/llm/*_test.go (append) | `go test -p 2 ./internal/llm/ -run TestObsDropProfileValidation -count=1` | pin absent | green |
| T3 | Docs: models.json5 schema docs (config/models.json5 comment block or docs/reference/models.md — grep where provider fields are documented) + a short docs/workflows section: what the plugin is, what the operator runs on the SERVER side (pip install line, OBS_K, --disable-cascade-attn), what meept does (role:tool delimiting already in place; TTFT verification), user rule: meept never installs server software | Modify: config/models.json5 (comments), docs/reference/models.md, docs/workflows/<runtime doc>.md | visual | n/a | docs updated |

## Self-Verification Checklist

- [ ] Gate F18 GREEN; build/vet/gofmt clean
- [ ] nil profile = byte-identical payload + behavior (pin)
- [ ] No server-side install code, no subprocess, no download (user rule)
- [ ] Docs state vLLM 0.27.1 pin + plugin source (github.com/musacim/ObsDrop)

**DO NOT COMMIT.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Files touched; 2. Verify output tail; 3. Deviations.

## Review Checklist (For Review Agent)

- [ ] Profile is contract/docs only (no engine calls, no plugin interaction)
- [ ] Validation errors are config-load errors (surfaced at boot), not
      runtime panics
- [ ] Docs carry the NEVER-install framing (operator runs the server side)

Output: APPROVED or specific gaps.

## Notes

- If ModelDef mapping is generated from a schema tool, follow that
  pipeline (grep for a generator) instead of hand-editing — report which.
- The K value flows NOWHERE in this leaf (the server owns the window);
  it exists so meept can compute consistent observation counts for FUTURE
  marker alignment — document that honestly (do not imply meept drops KV).
