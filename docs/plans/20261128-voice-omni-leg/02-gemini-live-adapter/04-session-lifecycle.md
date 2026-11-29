# Gemini Adapter: Session Lifecycle — goAway / Resumption / Compression — Implementation Leaf

> **For the implementing agent:** Make the committed gate tests' lifecycle
> rows (T6 series, added by 00T per this amendment) pass. Do NOT delete,
> skip, weaken, or rewrite gate tests or fixture scenarios. Do NOT commit.
> Do NOT read_file existing sources; write once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** C-O8 (amendment A4, 2026-11-28): setup-time context
  compression, GoAway handling → EventGoAway, session-resumption token
  retention + transparent auto-reconnect, fresh-session fallback seeded
  via clientContent history replay.
- **Dependencies:** 02/01–03 REVIEWED (same files, last in branch sequence)
- **Estimated Context:** 65K
- **Concurrency Group:** A-seq (fourth)

## Goal

An omni call survives the vendor's wall WITHOUT the user noticing:
Gemini Live terminates connections on hard limits — the adapter must
pre-empt the drop and resume transparently.

## Context — FROZEN VENDOR FACTS (verified 2026-11-28 against official docs;
re-quote in the 00 research doc before coding — the research doc is the
source, this brief is the amendment's baseline):

- https://firebase.google.com/docs/ai-logic/live-api/limits-and-specs:
  "Session context window is limited to 128k tokens."; "Audio-only input
  sessions are limited to 15 minutes."; "Connection length is limited to
  about 10 minutes."; "You'll receive a going away notification about 60
  seconds before the connection ends."; mitigations: "Compress the
  session context window so that the server automatically maintains the
  context size within the limit." / "Resume a session to prevent losing
  conversation context during brief network disconnects or after
  receiving a going away notification."
- https://aistudio.google.com/docs/live-api/best-practices: "Audio
  tokens accumulate at approximately 25 tokens per second."; "Enable
  context window compression ... to extend sessions to an unlimited
  duration."; "Retain the latest resumption token from
  `SessionResumptionUpdate` messages and pass it as the handle when
  reconnecting. Resumption tokens are valid for 2 hours after the last
  session terminates."; "The server sends a GoAway message before
  terminating a connection. Listen for this message and use the
  `timeLeft` field to gracefully wrap up or reconnect before the
  connection closes."
- Compression side effects (vendor-documented): automatic at the
  configured trigger (default 80% of window — pin exact name/value in the
  00 doc), changes verbatim recall of older content, causes a latency
  spike at the compression point. Resumption server-side state persists
  ~10 min after a drop (00 doc confirms).
- https://aistudio.google.com/docs/live-api/capabilities: "`send_client_content`
  is supported throughout the entire session lifecycle with explicit
  roles (`user` or `model`)" — the fallback-history mechanism for 3.x tiers.
- REPO COLLISION (pin it): `voice.max_call_minutes` defaults to 15
  (internal/config/schema.go:5431 `MaxCallMinutes: 15`) — an omni call
  hits the vendor wall at the SAME minute. The adapter does NOT change
  the config; it makes the vendor limit survivable so the call's own
  budget governs.

## Verified Anchors

- [docs/research/gemini-live-wire.md §Session lifecycle] - frozen goAway/resumption field names (this leaf's facts land HERE first — 00 amends, then code)
- [internal/voice/omni/omni.go] - C-O1 EventGoAway + ReconnectBy
- [internal/config/schema.go:5431] - MaxCallMinutes: 15 default - the collision

## Interface Contracts (From Parent)

### What This Leaf Exposes

C-O8 behavior on the gemini Session: setup sends the compression config;
GoAway → `EventGoAway(ReconnectBy = now+timeLeft)`; auto-resume
transparent (mic audio never stops flowing; EventAudioChunk/turn events
continue on the new connection; NO EventClosed on a successful resume);
resume-fail → bounded fresh-session replay of the recent window via
clientContent turns, THEN EventClosed with Err if replay also fails.

### What This Leaf Consumes

- [C-O1] EventGoAway/EventClosed semantics; [C-O8] contract text
- [00 doc] the exact resumption-update message name + reconnect handle
  transport (amended pin table)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Compression ON in setup (frozen field names/trigger from 00 doc) | Modify: gemini adapter file | `go test <gemini pkg> -run TestLifecycle/compression -count=1` | fake asserts absent field | PASS | Given Start; Then fake receives compression config verbatim |
| T2 | GoAway: parse timeLeft ⇒ EventGoAway(ReconnectBy) once; keep streaming until the swap | Modify: gemini adapter file | `-run TestGoAwayResume` (fake clock) | event absent | PASS | Given fake goAway at T with 60s; Then EventGoAway at T, single fire |
| T3 | Auto-resume: on goAway (or drop) dial new WS with retained LATEST resumption token (updated on every SessionResumptionUpdate); child sees no event gap (audio chunks continue); token never logged | Modify: gemini adapter file | same | no resume | PASS | Given goAway then fake accepts handle; Then ready fires again WITHOUT EventClosed, chunks resume |
| T4 | Resume-impossible fallback: invalid/expired token ⇒ fresh session seeded with recent-turn history via clientContent turns (roles per doc; oldest-first), compress-vs-reconnect choice per 00 doc guidance; only then EventClosed if rebuild fails | Modify: gemini adapter file | `-run TestGoAwayResume/fallback` | no replay | PASS | Given resume rejected; Then fake sees history turns then audio resumes; given total failure; Then EventClosed with wrapped cause |
| T5 | Reconnect budget interaction: lifecycle-resume attempts are SEPARATE from (do not exhaust) the 01 bounded-reconnect counter; doc'd | Modify: gemini adapter file | `-run TestReconnect` still green | — | PASS | Given budget 3; Then goAway-resume does not consume setup-reconnect budget |

## Self-Verification Checklist

- [ ] Gate T6-series GREEN unmodified; 01/02/03 tests still green
- [ ] Fake-clock test (no real 60 s sleeps) — scenarios advance time deterministically
- [ ] Zero goroutine leaks across a resume cycle (race)
- [ ] Resumption token + history replay text NEVER logged (privacy posture)
- [ ] ≤3 files touched

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. test output; 3. which vendor doc line governed each
frozen value; 4. Discovered issues (any doc-vs-fake contradiction — STOP
and report).

## Review Checklist (For Review Agent)

- [ ] Every lifecycle field greps to gemini-live-wire.md (A4 facts
      re-verified there; this brief's quotes are the baseline, not the source)
- [ ] EventGoAway fires EXACTLY once per goAway; EventClosed NOT fired on successful resume
- [ ] Fresh-session replay preserves turn ORDER and roles (user/model per frozen doc)
- [ ] max_call_minutes collision recorded in the adapter doc comment (why 15-min calls now survive)

## Notes

- The 00T gate leaf gains T6-series rows + fake scenario `goaway_resume`
  and `resume_reject` (additive; delta protocol if the committed gate
  predates this amendment — root folds them in when branch 02 gates
  validate).
- Qwen-side equivalents land in 05/01's C-O8 mapping note (A1): qwen
  realtime has NO documented goAway/resumption mechanism in the
  WebSocket-access doc (verified 2026-11-28) — its adapter synthesizes
  EventGoAway from its OWN reconnect budget and uses fresh-session
  replay; the asymmetry is contract-legal because C-O1 is semantic
  (A1's point).
