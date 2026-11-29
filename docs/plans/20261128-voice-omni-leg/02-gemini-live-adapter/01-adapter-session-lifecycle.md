# Gemini Adapter: Session Lifecycle, Auth, Reconnect — Implementation Leaf

> **For the implementing agent:** Make the committed gate tests pass
> (T2/T5). Do NOT delete, skip, weaken, or rewrite gate tests or fixture
> scenarios. Do NOT commit. Do NOT read_file existing sources; write once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** `internal/voice/omni/gemini` — Adapter + Session struct, WS
  connect, setup turn, auth-key resolution inputs, setupComplete,
  bounded reconnect, Close/EventClosed, EventError semantics.
- **Dependencies:** 00T TESTS_VALIDATED; CONTRACT_FROZEN
- **Estimated Context:** 60K
- **Concurrency Group:** A-seq (first of 3 in this package)

## Goal

gemini.New() returns an omni.Adapter whose Session talks the frozen Live
protocol well enough to pass lifecycle tests against the fake; audio/VAD/
injection land in leaves 02/03.

## Context

- Frozen pin table INLINED IN YOUR BRIEF (dispatch context) — WS URL
  format, setup message shape, API-key transport, error/close codes,
  reconnect guidance from docs/research/gemini-live-wire.md. Never invent
  a field name the table doesn't have.
- [internal/voicechild/providers/stt_deepgram.go] - coder/websocket usage,
  conn hygiene tests precedent (tts_conn_hygiene_test.go).
- Key/base-URL arrive via `omni.SessionConfig{Vendor,Model,BaseURL,APIKey}`
  — resolution from the provider registry is branch 03's job (the adapter
  never reads config).

## Verified Anchors

- [docs/research/gemini-live-wire.md §Endpoint+auth, §Setup, §Lifecycle] - frozen shapes
- [internal/voice/omni/omni.go] - C-O1 interfaces to implement

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
package gemini
func init()                      // omni.Register(&Adapter{}), name "gemini"
func New() omni.Adapter          // exported constructor for direct use in tests
// (Session method bodies for SendAudio/InjectText/Interrupt may be
//  stubs returning omni.ErrNotImplemented until leaves 02/03 — the type
//  must satisfy omni.Session from day one)
```

### What This Leaf Consumes

- [C-O1] omni.Session, omni.SessionConfig, omni.Event{Kind: EventReady/
  EventError/EventClosed}, omni.Register
- [C-O6] input framing 16k s16le 640B

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Adapter + Session struct, dial via coder/websocket, send frozen setup msg from SessionConfig, await setupComplete ⇒ EventReady | Create: internal/voice/omni/gemini/gemini.go | `go test ./internal/voice/omni/gemini/ -run TestLifecycle -count=1` | T2 cases undefined-fail | PASS | Given fake scenario setup_ok; When Start; Then EventReady once |
| T2 | Error path: fake error frame/close ⇒ EventError (wrapped, cause in Err field); Close() idempotent, second Close no-op; read pump exits on ctx cancel (no goroutine leak) | Modify: gemini.go | same + `-race` | — | PASS | Given fake error_close scenario; When Start; Then EventError then channel drained |
| T3 | Bounded reconnect per frozen doc guidance (n attempts, backoff from doc or repo default; surface attempt count in EventError text) | Modify: gemini.go | `go test ./internal/voice/omni/gemini/ -run TestReconnect -count=1` (gate) | — | PASS | Given fake drops setup twice then ok; Then Ready after ≤budget retries; given 4 fails ⇒ EventClosed |

## Self-Verification Checklist

- [ ] `go test ./internal/voice/omni/... -count=1` all GREEN incl. core registry
- [ ] `git diff --stat`: only gemini.go (+ maybe gemini_test.go ADDITIVE scenario glue if the fixture needs a hook — orchestrator pre-approves)
- [ ] No config/llm imports (adapter is dumb; resolution is external)
- [ ] Key never logged (slog lines print model/baseURL only)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. test output; 3. Discovered issues (any doc-vs-fake
contradiction found — STOP and report rather than bending either).

## Review Checklist (For Review Agent)

- [ ] Every wire literal greps to the research doc
- [ ] Reconnect can't double-fire EventReady (once-guard)
- [ ] Stubs for 02/03 methods return the sentinel error, not panics

## Notes

- If the frozen doc shows auth via query param, URL-build with
  url.Values — never string-concat the key (log-leak + escaping bug class).
