# Qwen Adapter: Session Lifecycle, Auth, Reconnect — Implementation Leaf

> **For the implementing agent:** Make the committed gate tests pass
> (T2/T5). Do NOT delete, skip, weaken, or rewrite gate tests or fixture
> scenarios. Do NOT commit. Do NOT read_file existing sources; write once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** The qwen adapter's constructor + WS dial, session.update
  handshake, auth-header transport, ready signal, bounded reconnect,
  Close/closed semantics, Error semantics — per the 00b frozen contract.
- **Dependencies:** 00T TESTS_VALIDATED; CONTRACT_FROZEN_QWEN
- **Estimated Context:** 60K
- **Concurrency Group:** A-seq (first of 3 in this package)

## Goal

The qwen adapter registers as an omni.Adapter whose Session speaks the
frozen DashScope realtime protocol well enough to pass lifecycle tests
against the fake; audio/VAD/injection land in leaves 02/03.

## Context

- Frozen pin table INLINED IN YOUR BRIEF (dispatch context) — endpoint
  format (workspace-specific domain for qwen3.8, region variants),
  `Authorization: Bearer <DASHSCOPE_API_KEY>` handshake header,
  session.update/session.created/session.updated flow, error/close event
  shapes, reconnect guidance from docs/research/qwen-omni-realtime-wire.md.
  Never invent a field name the table doesn't have.
- PLACEMENT DECISION (A2): this leaf FINALIZES where adapter
  implementations live — candidates: `internal/voicechild/providers/`
  (STT/TTS factory precedent, cmd/meept-voice/main.go:91-103 construction)
  vs a core-side subpackage. The pin: adapters are CHILD-SIDE (the PCM
  lanes + resampler seam + clear/gen playback machinery live in the
  child; a daemon-side adapter would need a new audio IPC lane — master
  A2 rationale). If leaf 01-omni-core's placement note (same amendment)
  chose providers/, follow it; if it chose cmd/meept-voice factories,
  register from there. State the choice + an import-cycle check
  (providers → voicechild one-way; omni core stdlib-only) in the report.
- [internal/voicechild/providers/stt_deepgram.go] - coder/websocket usage,
  conn hygiene tests precedent (tts_conn_hygiene_test.go).
- Key/base-URL arrive via `omni.SessionConfig{Vendor,Model,BaseURL,APIKey}`
  — resolution from config/models.json5 provider rows is branch 03/04's
  job (the adapter never reads config).

## Verified Anchors

- [docs/research/qwen-omni-realtime-wire.md §Endpoint+auth, §Session configuration, §Lifecycle] - frozen shapes
- [internal/voice/omni/omni.go] - C-O1 interfaces to implement
- [internal/voicechild/providers/providers.go:50] - vendor-const naming precedent for placement option A

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
package providers // or the placement decided above — SAME package shape as branch 02's gemini adapter per root arbitration
func init()                      // omni.Register(&Adapter{}), frozen vendor name
// Session method bodies for SendAudio/AppendTurn/Interrupt may be stubs
// returning omni.ErrNotImplemented until leaves 02/03 — the type must
// satisfy omni.Session from day one (amended C-O1).
```

### What This Leaf Consumes

- [C-O1] omni.Session, omni.SessionConfig, EventKind set (amended,
  protocol-agnostic), omni.Register, omni.ErrUnsupported
- [C-O6] input framing 16k s16le 640B (frozen Qwen default — verify)
- [C-O8] lifecycle mapping: Q-O5 answer (no native goAway/resume
  equivalent per pre-research → the adapter's reconnect is a FRESH
  session; the C-O1 GoAway event fires on the adapter's OWN budget
  warning; state the mapping in doc comments)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Adapter + Session struct, dial via coder/websocket with the frozen handshake header, send session.update from SessionConfig (modalities/voice/turn_detection), await session.updated ⇒ ready event | Create: the adapter file per placement | `go test <pkg> -run TestQwenLifecycle -count=1` | T2 cases undefined-fail | PASS | Given fake scenario setup_ok; When Start; Then ready once |
| T2 | Error path: fake error event/close ⇒ EventError (wrapped, cause in Err); Close() idempotent; read pump exits on ctx cancel (no goroutine leak) | Modify: adapter file | same + `-race` | — | PASS | Given fake error_close scenario; Then EventError then channel drained |
| T3 | Bounded reconnect per frozen doc guidance (n attempts, backoff; attempt count in EventError text); region/workspace endpoint comes from BaseURL verbatim, never rebuilt | Modify: adapter file | `go test <pkg> -run TestQwenReconnect -count=1` (gate) | — | PASS | Given fake drops setup twice then ok; Then ready after ≤budget retries; given budget fails ⇒ closed |

## Self-Verification Checklist

- [ ] `go test <adapter pkg> -count=1` all GREEN incl. core registry
- [ ] `git diff --stat`: only the adapter file (+ maybe gate fixture hook pre-approved by orchestrator)
- [ ] No config/llm imports (adapter is dumb; resolution is external)
- [ ] Key never logged (slog lines print model/baseURL only; Bearer header built via url/http header API, never string-concat into a logged URL)
- [ ] ZERO Gemini field names in this file (grep setupComplete/server_content — A1 boundary proof)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched + placement decision with import-cycle check; 2. test
output; 3. Discovered issues (any doc-vs-fake contradiction — STOP and
report rather than bending either).

## Review Checklist (For Review Agent)

- [ ] Every wire literal greps to the 00b research doc
- [ ] Reconnect can't double-fire ready (once-guard)
- [ ] Stubs for 02/03 methods return the sentinel error, not panics
- [ ] Placement matches (or root recorded a deliberate divergence from) branch 02's adapter location

## Notes

- qwen3.8 requires the workspace-specific domain (frozen doc); an operator
  putting the legacy dashscope.aliyuncs.com URL in omni_base_url with a
  3.8 model gets the vendor's handshake error surfaced as EventError —
  the adapter does NOT auto-rewrite endpoints.
