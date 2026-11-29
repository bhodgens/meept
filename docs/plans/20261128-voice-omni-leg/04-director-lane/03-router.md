# Director Lane: The C-O7 Router — Native/Director/Auto Per Turn-Final — Implementation Leaf

> **For the implementing agent:** Make the committed gate tests' T6 router
> table pass (additive rows per amendment A3; 04/00T carries them). Do
> NOT weaken gate tests; do NOT modify loopTurnRunner semantics. Do NOT
> commit. Write once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Amendment A3 (2026-11-28, owner: "make the recommended
  architecture amendments, including the router"): daemon-side per
  hosted-turn-final OUTCOME decision — NATIVE (default; hosted model
  already answered; NO employee-loop run; bookkeeping rows only) vs
  DIRECTOR (run the existing loop with the hosted user text, then inject
  per R3). Config `voice.omni_router` ("native"|"director"|"auto",
  DEFAULT "auto") + `voice.omni_router_timeout_ms` (default 400). Auto =
  cheap classifier-first, FAIL-OPEN to NATIVE on timeout/error. Plus the
  vendor-native ToolCall route (EventToolCall ⇒ existing tool lane +
  toolResponse back to the hosted session; no loop run).
- **Dependencies:** 04/01 REVIEWED (dispatch happens ONLY on DIRECTOR
  verdicts — 04/01's flow rewrite); 01 branch committed (C-O1 tool events)
- **Estimated Context:** 80K
- **Concurrency Group:** C-seq (after 01; before 05)

## Goal

Stop the double-answer: today EVERY hosted final would run the loop and
inject, so the hosted model's own native reply AND the director's reply
both speak. The router makes NATIVE the default — the hosted model keeps
the floor it already earned — and reserves the loop for turns that
actually need tools/memory/facts. The conversation must NEVER stall on
the router: timeout or classifier error falls open to NATIVE (mirror the
supervisor fail-open posture documented at internal/daemon/
voice_keys.go:24 — "degrade, never teardown; supervisor fail-open").

## Context — FROZEN ANCHORS (grep-verified 2026-11-28)

- Router input: the C-O4 last:true prompt frame on an omni-leg call
  (hosted finals ride the existing frame so echo guards + transcripts +
  this router all see them — A3).
- Loop seam (DIRECTOR only): `loopTurnRunner.Run`
  (internal/daemon/voice_employee.go:703) / `binding.RunTurn`
  (internal/voice/binding.go:275) — unchanged machinery.
- Classifier lane (auto): the existing agent classifier alias lane —
  `ClassifierModel` config (internal/config/schema.go:3012
  `classifier_model`, "Model for intent classification (defaults to
  small_model)"), rotation/fail-fast semantics per :3989 region. Prompt
  (pin verbatim in the leaf's helper):
  `"does answering this turn require tools, memory, or facts the voice
  model cannot answer?"` — verdict DIRECTOR iff yes.
- Config home: VoiceConfig (internal/config/schema.go:5988 — verified
  struct line) gains `omni_router string` + `omni_router_timeout_ms int`
  in the ~6030 field region (turn_confirm_ms comment style, dense
  why-comments); defaults block at :5440 region (`TurnConfirmMs: 900`
  anchor :5446); validation mirror schema.go:6367 (unknown value ⇒
  config error at load). EmployeeLegConfig (:6497) pointer overrides
  follow the `TurnConfirmMs *int` precedent (:6292 region).
- Bookkeeping for BOTH outcomes (C-O9): user transcript row from the
  hosted final via the existing prompt-frame→AppendTranscript path
  (internal/voice/binding.go:313); NATIVE assistant rows from the
  adapter's AssistantTranscript feed (03/03 marker path) with
  source="omni-native"; DIRECTOR assistant rows source="omni-injected".
- ToolCall route: C-O1 EventToolCall from the child (rides the existing
  frame lane; tool execution = the daemon's existing tool lane; result
  returns via the inject-frame analog `tool_response` C1 frame OR the
  adapter-facing seam established by 03 — pin at dispatch; the round-
  trip wire shapes are per-vendor frozen (Gemini functionResponse / Qwen
  conversation.item.create + response.create, C-O7).
- Posture (R10/A5): the DIRECTOR model selection passes the SAME
  data_posture chain as today's text lane (posture → quality → admission,
  docs/workflows/llm-routing-quality.md) — a non-cleared director model
  on a sensitive-leg... note: sensitivity is evaluated at LEG SELECTION
  (01/02), so a live omni call already passed; the director model choice
  re-applies the chain per turn as the text lane always has.

## Verified Anchors

- [internal/config/schema.go:3012] - ClassifierModel `classifier_model` - the alias-lane reuse
- [internal/config/schema.go:5988,5447,6292,6367] - VoiceConfig home, defaults, ptr-override + validation precedents
- [internal/daemon/voice_keys.go:24] - "supervisor fail-open posture" - the fail-open precedent
- [internal/voice/binding.go:275,313] - RunTurn + AppendTranscript (bookkeeping stays)
- [internal/daemon/voice_employee.go:703] - loopTurnRunner.Run (DIRECTOR path, DO NOT modify)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `voice.omni_router` + `voice.omni_router_timeout_ms` config fields
  (additive; zero/absent = "auto"/400 defaults — an old config file
  behaves identically once an omni leg exists, which itself needs new
  config, so legacy is byte-safe by construction).
- Router decision fn (name may differ; gate pins BEHAVIOR):
  `func routeHostedTurn(cfg config.VoiceConfig, employeeID, userText string) omniOutcome`
  with a bounded classifier call (context timeout =
  omni_router_timeout_ms) and slog INFO `omni route outcome=<native|
  director> why=<policy|classifier|fail_open_timeout|fail_open_error>`
  (no user text in logs — privacy).
- ToolCall handling: one INFO line + tool-lane dispatch + result frame
  back (C-O7 second route).

### What This Leaf Consumes

- [C-O7] outcome contract; [C-O4] prompt-frame input; [C-O1] EventToolCall;
  [R3/C-O3] inject frames on DIRECTOR; existing classifier lane

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Config fields + defaults + validation (router enum {native,director,auto} default auto; timeout default 400; mirror :6367 validation style) — schema.go task COORDINATED with 04/02 (same hot file): if 02 is unlanded, this leaf adds ONLY the two router fields (≤1 hunks) and root serializes | Modify: internal/config/schema.go (5988 region + 5440 defaults region) | `go test ./internal/config/ -run OmniRouter -count=1` | fields undefined | PASS | Given JSON5 omni_router:"director"; Then round-trips; unknown value errors at load |
| T2 | Router core: policy read (row > global via the 04/02 resolution helper shape); auto ⇒ classifier call under timeout ctx; timeout/error ⇒ NATIVE + fail_open INFO; classifier verdict table | Create: internal/daemon/voice_omni_router.go | `go test ./internal/daemon/ -run OmniRouter -count=1` | symbols undefined | PASS | Given classifier down; Then NATIVE, call never stalls; Given verdict yes; Then DIRECTOR |
| T3 | Wire into the omni-leg prompt path: NATIVE ⇒ NO binding.Run, bookkeeping only (user row + echo/AudioActive stay fed via the 03/03 marker — R9; audio NOT awaited on any loop reply); DIRECTOR ⇒ the existing dispatch-to-loop path (04/01) unchanged downstream | Modify: internal/daemon voice wiring (the file 04/01 touched — serialized after it) | gate T6 table + `-run 'OmniRoute|TalkLoop'` | no fork | PASS | Given auto+no-tool-needed turn; Then zero loopTurnRunner calls, user row present; Given tool-needed; Then loop ran + inject frame |
| T4 | ToolCall second route: EventToolCall (child-relayed) ⇒ existing tool lane execute ⇒ toolResponse back to hosted session per vendor-frozen round-trip; INFO `omni tool_call name=<n> ms=<k>` | Modify: same wiring file (+ voiceframe tool_response frame kind IF 04/01's frame file open — else additive const here, one line) | `go test ./internal/voiceframe/ -count=1` + router table case | route absent | PASS | Given fake functionCall scenario; Then tool executed once, response frame back, NO loop run |
| T5 | Transcript bookkeeping BOTH outcomes (C-O9 source values) + telemetry rows on the event ring (heard/prompt_dispatch stay; add kind=omni_route) | Modify: same hunks | `-run TestOmniTranscripts` | source absent | PASS | Given NATIVE turn; Then user row source=omni-native, ring has omni_route line |

## Self-Verification Checklist

- [ ] Fail-open proven: classifier timeout/error ⇒ NATIVE within timeout_ms + slack (gate table case)
- [ ] Cascade legs byte-identical: router code unreachable when omni_vendor=="" (grep: router calls sit behind the leg flag)
- [ ] loopTurnRunner/binding.Run UNMODIFIED (R2 litmus still holds — router is a PRE-gate, not a new director)
- [ ] No user text or tool args in logs; ≤3 files; gate diffs additive only

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. outputs; 3. router decision table as implemented;
4. Discovered issues.

## Review Checklist (For Review Agent)

- [ ] "director" mode == pre-amendment tree-3 behavior exactly (every turn runs the loop) — reviewer diffs the flow vs 04/01's original brief
- [ ] NATIVE turn releases audio bookkeeping WITHOUT any say/inject dependency (R9)
- [ ] Classifier prompt matches the pinned string verbatim
- [ ] ToolCall route never double-executes (one dispatch per call id)

## Notes

- The router's classifier call budget runs CONCURRENT with the hosted
  model's own reply (the caller keeps talking while the router thinks —
  the 400 ms window exists so a DIRECTOR inject can still land before
  the native reply finishes; if it doesn't, the inject rides the NEXT
  turn boundary; record the behavior in the doc comment, it is
  deliberate).
- Mid-call posture escalation is NOT this leaf's problem (A5 owner-
  open-question); the router selects the DIRECTOR MODEL through the
  existing chain only.
