# Bughunt 2026-12-08 — Auditor C: comm/http WS auth + voice echo guard

Read-only audit at HEAD = eec3656b2. Window 3fb94a1b9..eec3656b2. Commits fully diffed: eec3656b2, a0d0050bd.

---

## Findings

### 1. HIGH — No pin covers the changed WS auth gate; the security-gate change ships zero tests

Commit `eec3656b2` ships only `internal/comm/http/server.go` + `.gitignore`. No test in the commit, and no later commit added one.

- The changed branch itself (`internal/comm/http/server.go:2989-2995`):
  ```go
  if s.config.RequireAuth {
      _, hasLegacyKey := r.Context().Value(apiKeyContextKey).(string)
      identity, _ := r.Context().Value(ctxIdentityKey{}).(*auth.Identity)
      if !hasLegacyKey && identity == nil {
  ```
  has no direct or indirect test at HEAD.
- The nearest pin, `internal/comm/http/identity_test.go:146-155` ("websocket subprotocol key accepted"), asserts through a **middleware probe handler** (`h := NewStoreAuth(store).Middleware(probe)`, identity_test.go:73), not through `handleWebSocket`. It passes identically whether the gate reads one marker or two — it cannot catch a regression of the changed code (e.g. reverting to the legacy-only check). It also predates the window commit (`git log --follow internal/comm/http/identity_test.go` → only 15e8d3444, leaf 02).
- The e2e suite `e2e/suites/auth-multiuser/auth_multiuser_test.go` has **zero WebSocket coverage** (grep for `websocket|/ws|subprotocol|bearer.` in that file: no matches). Its four tests cover REST chat submit only.
- No test anywhere asserts an unauthenticated WS upgrade → 401 in either mode, or a store-backed upgrade → 101/connected, through the real upgrade path.

A security-gate change with no pin is HIGH per the audit contract.

### 2. HIGH — Post-upgrade WS sessions have no per-user authorization; the fix made the gap live in multi-user mode

Authentication now passes for every store-backed user, but nothing downstream of the gate knows who connected:

- `wsConn` carries no identity (`internal/comm/http/server.go:363-366`): `type wsConn struct { conn *websocket.Conn; mu sync.Mutex }`. The `identity` read at server.go:2991 is used only for the 401 check and then discarded.
- `handleWSSubscribe` (`server.go:3129-3176`) accepts any client-named `session_id` and calls `s.wsHub.SubscribeSession(wc, sessionID, channel)` with no ownership check — `viewerFromContext`/`IdentityFromContext` are never referenced anywhere in the WS path (grep: only `api_handlers.go:876,902` on the REST side).
- Fan-out filters are (channel, session)-scoped only: `ShouldSend` (`server.go:690`) and both relay call sites (`server.go:902, 974`) broadcast every session-less event to all connections (`eventSessionID == "" ||` bypass).
- Consequence: in multi-user mode, user A (valid key) can `subscribe` to user B's `session_id` and receive B's `chat_message`, `agent_progress`, `turn.terminal`, and kanban frames; every session-less event and the whole `metrics` channel are broadcast to every authenticated user.

The REST side scopes sessions via `viewerFromContext` (identity.go:114-120); the WS side diverges from the same server's own authorization model. Pre-window this was not live (every store-backed WS upgrade 401'd — the exact bug the commit fixes), so the commit made this reachable: new-live defect.

### 3. MEDIUM — Barge-in stops never stamp `lastSelfAudioAt`, contradicting the commit message; echo tail after a barge-in loses timing evidence

Commit message (a0d0050bd): "stamped at playback start, at the stream-end deferred clear, **and at barge-in stops**." The code stamps only two sites:

- `internal/voicechild/pipeline.go:2683` (`p.lastSelfAudioAt = time.Now()` at playbackStream start) and `pipeline.go:2693` (deferred clear — **gated on `p.playGen == gen`**, so it is SKIPPED for an aborted stream).
- The barge-in stop sites set `speaking = false` with NO stamp: `noteBargeIn` (pipeline.go:3052), the RMS sustained-loudness trip (pipeline.go:3418-3419), and `clear()` (pipeline.go:3008, which also bumps `playGen`, forcing the deferred stamp skip above).

Consequence: after a barge-in interrupts an answer that had been playing > 2 s, `speaking == false` and `lastSelfAudioAt` still holds the playback START time, so `echoTimingEvidenceLocked` (pipeline.go:2085-2093) returns false — a genuine echo final landing within the 2 s tail after the barge-in stop now DISPATCHES instead of dropping (`echoDropLocked` pipeline.go:2118: `timing && matches` → false). That re-opens the self-answer loop on precisely the barge-in path the commit claims stays closed.

### 4. MEDIUM — No pin for the new timing-gate semantics; the echo_dropped frame/ring/render pipeline is untested

- No test anywhere asserts the headline behavior: a fuzzy echo match WITHOUT playback-timing evidence must DISPATCH (grep `lastSelfAudioAt|echoTimingEvidence|echoPlaybackTail` over `*_test.go`: only the one fixture stamp at `pipeline_endpoint_test.go:181`). Every pre-existing echo pin passes both with the new gate and with the old match-only gate, so none pins the change.
- `emitEchoDropped` (keys.go:520), both emit sites (pipeline.go:1579, omni_leg.go:429), the daemon consumer case (`voice_wiring.go:1393`), and the CLI render (`cmd/meept/voice.go:1665-1673`) have zero test coverage (grep `echo_dropped|EchoDropped` over all `_test.go`: no matches).
- The one fixture change (`pipeline_endpoint_test.go:181`, stamping `lastSelfAudioAt`) strengthens the precondition but keeps assertions unchanged — the echo-drop pin remains vacuous with respect to the new gate.

### 5. LOW — Third consumer of `echoWin.matches` not updated: rmsBargeInCheck still treats provenance as echo evidence

`internal/voicechild/pipeline.go:3328`: `if p.echoWin.matches(p.lastFinalText) { ... rms barge-in suppressed ... }` runs with NO timing gate, directly contradicting the commit's rationale ("Provenance match alone is not echo evidence"). A human final that fuzzy-matches the reply — which the new gate now correctly lets DISPATCH — then silently suppresses subsequent RMS barge-in trips, and this suppression site emits no `echo_dropped` frame (the operator visibility added in this commit covers only the two final-drop sites). Functional reach: the RMS lane loses interrupt authorization on vocabulary-sharing finals; silent (Debug log only).

### 6. LOW — Fixed 2 s wall-clock tail is load-sensitive for the direct-call pins under -p 2 sweep

`echoPlaybackTail = 2 * time.Second` (pipeline.go:2078) is a fixed wall-clock window against `time.Now()`. Production semantics are inherently real-time (correct design), but the C8/215 pins classify through `echoRescueDecisionFor` (`voice_c6_c8_pins_test.go:93-124`) immediately after real fixture playback completes; a scheduler stall > 2 s between playback end and the `echoDropLocked` call flips timing to false and the expected-DROP cases (`TestEchoRescueRequiresAnswerClassMarker` garbled-greeting rows) would fail. Margin is comfortable locally (suite ran 1.37 s), but there is no clock injection seam, so the window cannot be widened or frozen under `-p 2` load. Flake risk, not a production bug.

---

## Verified clean (parent-flagged checks that PASSED)

- **KEY MATCH (eec3656b2 #1): PASS.** Stash site `internal/comm/http/identity.go:95`: `context.WithValue(r.Context(), ctxIdentityKey{}, identity)` where `identity` is the `*auth.Identity` returned by `a.store.Validate` (identity.go:34, 80). Read site server.go:2991: `r.Context().Value(ctxIdentityKey{}).(*auth.Identity)`. Same unexported struct type, composite literal on both sides, same package (`internal/comm/http`), pointer value asserted as pointer. No map-direction-class mismatch; the fix is live, not dead.
- **VALIDATION-ORDER (eec3656b2 #2): PASS.** identity.go stashes the identity only AFTER `a.store.Validate` succeeds (validate at :80, error-return at :81-93, stash at :95) — no pre-validation stash, gate is fail-closed. The hypothetical "RequireAuth set but no auth middleware mounted" state is unreachable through production wiring: `NewServer` backfills `cfg.APIKeys = []string{constants.DevAPIKey()}` when `RequireAuth && len(APIKeys) == 0` (server.go:318), so the legacy middleware is always mounted in legacy mode (server.go:2063-2068). And if it were reachable, the new gate fails CLOSED (identity nil + legacy nil → 401 at server.go:2993).
- **WIRE-CONSUMER (a0d0050bd a): PASS.** Both emit sites sit inside their `if echoDrop` branches (pipeline.go:1579, omni_leg.go:429); the daemon receiver's switch has the real case — `voice_wiring.go:1393`: `case voiceframe.EventHaruSaid, voiceframe.EventSttDeaf, voiceframe.EventEchoDropped:` → `callEvents.Append`. Constant defined `voiceframe/frame.go:227`, emitter `keys.go:520-527`. `go build ./internal/comm/http ./internal/voicechild ./internal/daemon ./cmd/meept` → OK.
- **OPERATOR VISIBILITY (a0d0a0050bd b): PASS.** Real consumer chain: daemon ring event (`voice_wiring.go:1393-1400`) → CLI event poller → `voiceEventRender` case `"echo_dropped"` (`cmd/meept/voice.go:1665-1673`) rendering `heard (dropped as agent-echo guard): <text>`, printed at voice.go:2186/2316. (Untested — that's finding 4 — but wired.)
- Existing pins re-run green at HEAD: `go test ./internal/voicechild -run 'TestEchoRescue|TestEndpointGuards' -count=1` → ok.

---

## Coverage

- **Files read (in full or relevant part):** internal/comm/http/server.go (NewServer, middleware wiring, handleWebSocket, wsConn, handleWSMessage/Subscribe/Unsubscribe, hub ShouldSend/relay sites), internal/comm/http/identity.go (full), internal/comm/http/auth.go (extractKey/ExtractKeyFromRequest/APIKeyFromContext), internal/comm/http/identity_test.go (full), internal/comm/http/server_test.go (grep-level), internal/voicechild/pipeline.go (echo gate sites, playbackStream, clear, noteBargeIn, rms trip, consumeTranscripts echo branch), internal/voicechild/omni_leg.go (omniRealSpeechGate), internal/voicechild/echo_window.go, internal/voicechild/keys.go (emitEchoDropped), internal/voiceframe/frame.go (EventEchoDropped), internal/daemon/voice_wiring.go (routeFrame switch), cmd/meept/voice.go (voiceEventRender, event poller print sites), internal/voicechild/pipeline_endpoint_test.go (TestEndpointGuards), internal/voicechild/voice_c6_c8_pins_test.go (echoRescueDecisionFor), internal/voicechild/pipeline_greeting_echo_215_test.go (grep-level), e2e/suites/auth-multiuser/auth_multiuser_test.go (full), internal/session/owner_store.go (NewViewer).
- **Commits fully diffed:** eec3656b2 (both files of the diff), a0d0050bd (all 8 files of the diff).
- **NOT read:** internal/auth store internals (Validate/AddKey), internal/session viewer scoping internals beyond NewViewer, the full WebSocketHub register/unregister/suppression code paths beyond the relay/ShouldSend sites, e2e harness internals, Flutter/Dart client WS code, voice_wiring.go talk-loop internals beyond routeFrame, remaining voicechild test files not listed above, and any file outside the two commits' seams not needed to verify the flagged checks. Working-tree WIP (docs/generated/bus-topology.*) excluded per instructions; all file content read via working tree at HEAD eec3656b2 with `git show HEAD:` semantics honored (no uncommitted hunks reported — the two seam paths had none).
