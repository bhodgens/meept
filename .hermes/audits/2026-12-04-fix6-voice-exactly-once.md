# Fixer 6 — voice exactly-once + child clips (C-1/C-2/C-6/C-8)

Branch main, committed at HEAD `a56fb19c0` (window head audited at `14f755160`).
All four findings verified at current HEAD before fixing; all four FIXED with
red-proofed pins. Gates green.

## C1 MED — kill-path retraction (FIXED, red-proofed)

**Finding (verified):** the three labelled-guard early returns in
`reasoningCycle` (`internal/agent/loop.go`: budget-exhausted unbacked-claims,
no-iteration-budget annotation, announced-action annotation) bypass
`voiceDeltaCommit`, and `voiceDeltaRearm` silently cleared the
streamed-prefix ledger citing a commit's retraction that never ran.

**Fix (in `internal/agent/loop.go`):**
- New `voiceDeltaRetractIfStreamed`: emits the `voiceDeltaRetractPrefix`
  control-edge frame (marker + exact streamed prefix + NUL) when the ledger
  holds a prefix, then clears the ledger under a re-check (a prefix that
  re-streamed mid-retraction belongs to a live generation and is left alone).
- Called on all three labelled returns immediately before the labelled
  `return` — the labelled reply text is byte-identical; only the control
  edge is added.
- `voiceDeltaRearm` now calls it at the head (replacing the silent
  `voiceDeltaStreamed = ""`), so a rewrite after ANY kill path can never
  drop the ledger without the retraction, and a retraction after the
  commit already ran cannot double-fire (exactly-once: one retraction per
  aired prefix). No blind timeout introduced; the byte-exact prefix
  payload is preserved.

**Red-proof (real path):** `internal/agent/voice_delta_killpath_test.go`
drives the REAL `RunOnce` with a delta-feeding chatter so each burned
iteration's clean first sentence early-flushes (H14c) and the final
iteration hits the budget-exhausted labelled return. Asserts the retract
frame's byte payload (`\x00voice-retract:<prefix>\x00`) appears in the sink
log on all three labelled-return shapes, plus a pin that the rewrite after
a kill path emits NO second retraction and still delivers the corrected
reply. Chat lanes (sink unset) untouched (the helper no-ops on `fn == nil`).

Note: the loop.go portion of the C1 fix landed inside sibling commit
`b2ec596cc` (another fixer committed the shared tree while my hunk was in
the working tree; their commit message documents this). My commit carries
the test file and every other file of this fix.

## C2 MED — adapter guard trip: clear edge + deliver the rewrite (FIXED, red-proofed)

**Finding (verified):** `internal/daemon/voice_employee.go` consumed the
loop's retraction marker log-only; a diverging rewrite then made
`streamRemainder` return "" so the corrected reply was dropped.

**Fix:**
- `internal/voice/pending_clear.go` (new): `PendingClearFrame` — a per-turn
  atomic edge slot (`Latch` idempotent, `TestAndClear` exactly-once) carried
  on the turn context (`WithPendingClearFrame` / `ClearFrameFrom`).
- `voice_employee.go`: the sink callback still never feeds the marker to the
  sink as speakable text, but now latches the edge; the slot lives at TURN
  scope, is reused when the caller wired one (talk loop/tests), and is
  minted fresh otherwise — never leaked across turns or calls.
- `internal/voice/binding.go`: `BindingDeps.SendSay` (optional raw frame
  sender) + `RunTurn` completion-path drain — when the edge is latched and
  the wire is wired, EXACTLY ONE `EventClear` frame goes out ahead of the
  corrected reply (the same shape the talk loop's `wasGuarded` handoff
  produces). Nil `SendSay` = documented log-only degradation, byte-identical
  on lanes without a frame wire. The corrected rewrite is DELIVERED — never
  dropped, never left standing as the stale prefix.

**Red-proof (real path):** `internal/daemon/voice_adapter_guard_test.go`
drives the REAL `loopTurnRunner.Run` with a delta-feeding chatter whose
first sentence is clean prose (early-flushes, airs) while the FULL reply
trips the spoken guard on `tool_call_id` (the adapter-level shape the
per-sentence scan misses); asserts the corrected rewrite is delivered, the
edge was latched (and drains exactly once), and the bounded-retry posture
holds (2 LLM calls). `internal/voice/pending_clear_test.go` pins the wire
half through the REAL `Binding.RunTurn`: exactly one `EventClear` per
latched trip, zero on clean turns, plus the edge primitive's exactly-once
contract.

## C6 LOW — failed-owner waiters re-render outside the flight map (FIXED, red-proven)

**Finding (verified):** `internal/voicechild/clips.go` waiter paths rendered
directly after a failed owner — two concurrent waiters of the same failed
key could both Speak.

**Fix:** both waiter paths (`renderPrewarmClipFlighted` and the pipeline
`renderClip` waiter block) re-claim THROUGH `prewarmFlightFor` in a bounded
loop: the first re-claimant becomes the retry owner (with the same
defer-`prewarmFlightDone` release-on-every-exit discipline), concurrent
re-claimants become its waiters and loop back through the wait + store
check. Each pass is ctx-cancellable; the content-addressed Put keeps every
landed outcome benign; no key leaks (the pin asserts an empty flight map).

**Red-proof:** `internal/voicechild/voice_c6_c8_pins_test.go`
`TestFailedOwnerWaitersSingleFlight` drives owner + 2 concurrent waiters
through the real entries with a gate-held deterministic owner failure and
asserts EXACTLY 2 synths (owner fail + one retry) — RED pre-fix
("synthesized 3 times" = owner fail + 2 out-of-map waiter renders; the
reverted shape was exercised and the pin failed before the fix, noted in
the code comment).

## C8 LOW — greeting echo rescue band on the provenance floor (FIXED, pinned both directions)

**Finding (verified empirically):** the rescue band was exactly `{2}` =
`echoMinContentTokens`; measured against the repo's own
`fuzzy.ContainsRatio` at the 0.6 threshold: "hello live" 0.625, "what help"
0.80, "line here" 0.625 — 2-token garbled greeting echoes qualify for
rescue and would dispatch as user speech.

**Fix:** `echoDropLocked`'s rescue branch additionally requires the
answer-class provenance marker: `containsAnswerClassToken`
(yes/yeah/yep/yup/sure/here/speaking/present as WHOLE tokens, normalized
like `internal/voice/answer_class.go` — lowercase, apostrophes deleted).
The rescue (the NOT-drop branch) now fires only inside the token band AND
with a real affirmative present; greeting-only vocabulary can never rescue,
and the two bounds no longer co-vary. Chose the marker (not widening the
band) because the echo-rescue pin's contract is "the caller ANSWERING the
greeting's own wording" — an answer-class token is exactly that
provenance, and widening to 3 tokens would have broken
`TestGreetingRescueLongEchoStillDrops` (a 3+-token verbatim echo must drop).

**Pins:** `TestEchoRescueRequiresAnswerClassMarker` drives the production
`echoDropLocked` over a REAL fixture pipeline (keys-armed lane, greeting in
the echo window): real answers ("Yeah, I'm here.", "im here", "speaking",
"yes") rescue; garbled 2-token echoes ("hello live", "what help", "line
here what") and the full verbatim echo drop. The four issue-#215 pins
(`pipeline_greeting_echo_215_test.go`: armed rescue, lane-off byte-identity,
long-echo drop, non-greeting-echo drop) all stay green.

## Files

- `internal/agent/loop.go` (voice-delta regions only — landed via sibling
  `b2ec596cc`, content verified identical to my fix)
- `internal/agent/voice_delta_killpath_test.go` (new)
- `internal/daemon/voice_employee.go`
- `internal/daemon/voice_adapter_guard_test.go` (new)
- `internal/voice/binding.go`, `internal/voice/pending_clear.go` (new),
  `internal/voice/pending_clear_test.go` (new)
- `internal/voicechild/clips.go`, `internal/voicechild/pipeline.go`,
  `internal/voicechild/voice_c6_c8_pins_test.go` (new)

Not touched: loop.go non-voice regions, supervisor_*.go, internal/comm/**,
ui/**, config/meept.json5, internal/config/schema.go, docs/generated/*
(both sibling-dirty files left exactly as the sibling left them).

## Gates

`go test -count=1 ./internal/agent/ ./internal/daemon/ ./internal/voicechild/
./internal/voice/` — ALL OK (106s / 105s / 87s / 103s). gofmt clean, go vet
clean. Full 23-gate pre-commit hook run passed (no --no-verify).

## Observations not acted on

- `internal/voice/talkloop.go` `streamRemainder` still returns "" on a
  diverging rewrite by design ("never re-speak text already aired"); the C2
  fix handles the consequence at the adapter/binding layer, which is the
  legal seam (internal/voice cannot import internal/agent). No change made
  there — out of my ownership would have been false anyway (talkloop.go is
  `internal/voice/**`, which I own) — but the divergence case is now moot
  because the clear+delivered-rewrite contract holds end to end.
- C7 (LOW, `recordPromptSections` recover without stack) was NOT in my
  assignment; left to its owner.
