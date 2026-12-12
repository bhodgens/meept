# Bughunt 2026-12-04 — Scope C: internal/voice, internal/voicechild, internal/tui, ui/ (Go+Dart), cmd/meept

Window: `6cf106c7b..HEAD`. **HEAD audited: `14f755160`** (the task named fb83d990b, but two docs-only commits
landed after it; every finding below was re-verified against `14f755160` via `git show HEAD:<path>` /
working-tree reads of clean files; the sibling-dirty files `config/meept.json5` and
`internal/config/schema.go` were read via `git show HEAD:` only).

Severity totals: **0 HIGH / 3 MED / 5 LOW**.

---

## Findings

### C1. MED — `voiceDeltaRearm` drops the streamed-prefix ledger WITHOUT emitting the retraction when the labelled-guard early returns skipped `voiceDeltaCommit`

**File:** `internal/agent/loop.go:3187` (rearm), `internal/agent/loop.go:7780, 7804, 7835` (early returns), `internal/agent/loop.go:7853` (commit site)

```go
// loop.go:3187
l.voiceDeltaStreamed = "" // the prior generation's ledger is closed by the commit's retraction
```

```go
// loop.go:7804 (also 7780 and 7835) — these returns precede the commit at 7853
return "[unverified: no tools were executed this turn] " + response.Content, nil
```

**Mechanism.** The H14c contract ("every path that kills a non-authoritative generation emits a
control-edge retraction of the spoken prefix") is enforced at `voiceDeltaCommit`'s spoken-guard branch
(loop.go:3224-3239), which sends `voiceDeltaRetractPrefix(streamed)` before clearing the ledger. But
three earlier final-text guards — unbacked side-effect claims budget-exhausted (7780/7804) and
announced-action budget-exhausted (7835) — `return` a labelled reply **before** `voiceDeltaCommit` runs,
while the mid-stream early flush has already delivered sentence 1 to the daemon's `StreamSink`. On the
voice lane the adapter then trips `SpokenReplyViolation` on the label token, calls
`RunVoiceSpokenRewriteRetry` → `voiceDeltaRearm` — which silently clears `voiceDeltaStreamed` citing a
"commit's retraction" that never happened. The follow-up `voiceDeltaBeginIteration` retract
(loop.go:3127) is then also skipped because the field is already `""`. Net: a non-authoritative
generation is killed with **no retraction delta emitted** — exactly the double-speak window the ledger
exists to close (the aired prefix sentence stays live in the sink; the interaction with the remainder
match is C2). Reachable on the voice lane whenever a tools-less persona's reply claims file effects and
the nudge budget is spent. Verified at HEAD `14f755160`.

---

### C2. MED — adapter-level spoken-guard trip: the marker retraction is consumed LOG-ONLY (no `EventClear` reaches the child), and a diverging rewrite drops the corrected reply, leaving the caller with only the stale aired prefix

**Files:** `internal/daemon/voice_employee.go:963-972`, `internal/voice/talkloop.go:2406-2441` (remainder reconciliation), `internal/voice/talkloop.go:3077-3084` (`streamRemainder`)

```go
// voice_employee.go:964-970 — the control edge is a Warn and a return
if strings.HasPrefix(delta, agent.VoiceDeltaRetractMarker) {
    r.logger.Warn("voice turn: retracting the mid-generation streamed prefix (spoken guard trip)",
        "session_id", sess.ID,
        "conversation_id", sess.ConversationID,
    )
    return
}
```

```go
// talkloop.go:3077-3083 — divergence yields "", "never re-speak text already aired"
func streamRemainder(reply, spoken string) string {
    r, s := strings.Fields(reply), strings.Fields(spoken)
    if len(s) >= len(r) {
        return ""
    }
    for i := range s {
        if s[i] != r[i] {
            return ""
        }
    }
    return strings.Join(r[len(s):], " ")
}
```

**Mechanism.** The loop's field comment (loop.go:952-962) and `voiceDeltaCommit` claim the retraction
"retire[s] the aired prefix audio" via "the adapter's clear/gen machinery". The only `EventClear`
sender for a guard trip is the talk loop's `wasGuarded` handoff (talkloop.go:2407-2438), which fires
only when the per-sentence `CheckSpokenText` pre-check trips mid-stream. When the guard trips at the
**adapter** instead (label prepended by the labelled returns of C1, or a multi-sentence shared-guard
shape the per-sentence scan misses), the marker delta is consumed log-only: no clear frame, no child
retirement. The rewritten reply then goes back to the talk loop's completion path, where
`streamRemainder(corrected, spoken)` returns `""` on any divergence, and the non-guarded branch
(talkloop.go:2450-2461) feeds nothing — `close(p.checks)` and the turn ends. The caller heard sentence 1
of the machine-shaped reply and never hears the correction. Exactly-once holds textually, but
"retract-then-respeak" degrades to "stale prefix only". Verified at HEAD.

---

### C3. MED — GUI dispatch-trace panel: an in-flight fetch for session A populates session B's pane after the session switch reset (no generation guard), defeating the panel's own leak guarantee

**File:** `ui/flutter_ui/lib/features/sessions/sessions_detail.dart` (HEAD: `didUpdateWidget` ~51-73, `_loadTrace` ~104-131)

```dart
// didUpdateWidget, on session change:
  setState(() {
    _traceRows = null;
    _traceError = null;
    _traceLoading = false;
    _traceExpanded = false;
  });
```
```dart
// _loadTrace: sessionId captured at call start, no staleness check after await
    final sessionId = widget.sessionId ?? widget.session.id;
    ...
    final raw = await client.getDispatchTrace(sessionId);
    ...
      setState(() {
        _traceLoading = false;
        _traceRows = rows;      // lands even if the session switched mid-fetch
      });
```

**Mechanism.** Commit `dec62d34b` states "switching sessions drops the stale rows so routing evidence
never leaks across the selection". The reset runs synchronously in `didUpdateWidget`, but a fetch
already in flight for the OLD session resolves afterwards and its `setState` writes the old session's
rows into the (now new-session) pane; the only guard is `if (!mounted)`, which does not cover session
changes. Same shape as the pre-existing chat-bubble popover, but the detail pane explicitly claims the
guarantee. Fix shape: capture the session id at await entry and compare after, or bump a generation
counter. Verified at HEAD.

---

### C4. LOW — TUI haru poll silently drops `haru_said` and `stt_deaf` ring rows; the TUI status-bar haru row is a TUI-only surface and neither deviation is documented

**Files:** `internal/tui/models/voice.go:139-152` (`isHaruVoiceEventKind`), `internal/tui/models/voice.go:374` (filter), vs `cmd/meept/voice.go:1668-1683` and `ui/flutter_ui/lib/services/voice_service.dart:641-653` (both render `haru_said` + `stt_deaf`)

```go
// models/voice.go:145-152 — the whitelist has exactly the seven engine kinds
func isHaruVoiceEventKind(kind string) bool {
	switch kind {
	case tuiHaruKindAttached, tuiHaruKindDuckStart, tuiHaruKindDuckEnd,
		tuiHaruKindInjectDone, tuiHaruKindDuckCapReengaged,
		tuiHaruKindResume, tuiHaruKindPoolUnavailable:
		return true
	}
	return false
}
```

**Mechanism.** `PollHaruEvents` (voice.go:374 `if !isHaruVoiceEventKind(ev.Kind) { continue }`) drops
`haru_said` and `stt_deaf` before they can reach `App.Update`, yet both kinds are rendered by the CLI
feed (`voiceEventRender`, cmd/meept/voice.go:1668-1683 — `stt_deaf` is the deaf-call operator signal:
"surface the reason instead of silence") and by the Dart feed (`voiceEventLine`, voice_service.dart:641-653).
A TUI operator on a deaf call sees nothing, where the CLI/GUI operator sees `STT UNAVAILABLE (deaf call)`.
The repo parity rule (AGENTS.md: "TUI and Flutter GUI stay at parity ... Document deviations with a
reason") requires this be documented; `haru_status.go`'s deviation block documents bubblezone/tableutil
but not the missing kinds, and the comment at models/voice.go:120-122 only says non-haru kinds are "the
CLI feed's domain" — `stt_deaf` is not an engine kind and its absence is operator-visible. Additionally
the TUI's status-bar haru row (`app.go:3640-3653`, last-row-only) has no GUI counterpart in the status
bar (GUI renders the full feed in the voice page) — defensible, but undocumented. Verified at HEAD.

---

### C5. LOW — supervisor status parity: the Flutter widget is defined but never mounted anywhere in the app (string parity exists only in tests), and the TUI's event-sourced `SupervisorCategory` is wiped by the next roster fetch

**Files:** `ui/flutter_ui/lib/features/agents/supervisor_status.dart` (whole file, only references are tests), `internal/tui/agents_panel.go:1281-1293` vs `agents_panel.go:894-908` (`fetchAgents`)

```dart
// supervisor_status.dart ships SupervisorStatusWidget + supervisorStatusLine,
// but grep of ui/flutter_ui/lib/** finds zero mount sites:
//   $ grep -rn "SupervisorStatusWidget|supervisorStatusLine" ui/flutter_ui/lib
//   ui/flutter_ui/lib/features/agents/supervisor_status.dart   (self only)
```

```go
// agents_panel.go:1288-1292 — event-sourced state on the row...
for i := range p.agents {
    if p.agents[i].ID == msg.agentID {
        p.agents[i].SupervisorCategory = msg.category
```
```go
// agents_panel.go:894-908 — ...replaced wholesale by the roster refetch, whose
// rows cannot carry the category (agents.roster serves no supervisor_category)
var resp struct {
    Agents []AgentSummary `json:"agents"`
}
```

**Mechanism.** Commit `90acdf996` claims "TUI,gui: supervisor status parity — detail-view element +
Flutter mirror". On the TUI side the element is genuinely rendered (agents_panel.go:1855-1870, detail
view). On the Flutter side the mirror file pins the byte-exact strings and the parity fixture passes,
but `SupervisorStatusWidget` is mounted by no screen — the GUI operator surface does not actually exist,
and `docs/workflows/flutter_gui.md` (including the `841960080` deviation section) says nothing about the
supervisor element. That is an undocumented parity deviation, not a documented one. Separately, on the
TUI the category is stored on the `AgentSummary` row and any roster refresh (`r` key, refetch paths at
agents_panel.go:1304/1345) replaces `p.agents` with rows the roster RPC never populates with
`supervisor_category`, silently clearing the element until the next escalation event. Verified at HEAD.

---

### C6. LOW — single-flight: waiters released by a FAILED owner re-render directly, bypassing the flight map, so concurrent waiters of the same failed key can still double-synth

**File:** `internal/voicechild/clips.go:348-372` (`renderPrewarmClipFlighted`), `clips.go:686-710` (pipeline `renderClip` waiter path)

```go
// clips.go:368-371 — the waiter's fallback render does not re-join the flight
    // The owner failed or was cancelled before Put: render it ourselves.
    return c.renderPrewarmClip(ctx, store, identity, callID, ref, tts, spec)
```
```go
// clips.go:708-709 — same shape on the pipeline path
            // The owner failed or was cancelled before Put: render here.
```

**Mechanism.** Commit `85708aae1`'s keyed flight satisfies the audited contract: joiner waits
ctx-cancellable (`prewarmFlightWait`, child.go:296-306), re-checks the store after the owner lands, and
the owner deletes the map entry on every exit (`defer c.prewarmFlightDone`, clips.go:353 /
clips.go:705), so no key leak and both render paths route through `prewarmFlightFor`. Residual race:
when the owner fails/cancels before `Put`, `prewarmFlightDone` closes `done` and deletes the entry;
every waiter then re-checks the store, misses, and renders **outside** the flight. Two concurrent
waiters of the same failed key therefore both `Speak` — the exact double-synth shape the commit fixes,
reintroduced on the failure path only. Narrow (needs owner failure + ≥2 waiters), and the store's
content-addressed `Put` makes the outcome benign (same key/bytes), so LOW. Verified at HEAD.

---

### C7. LOW — `recordPromptSections` recover logs the panic value without a stack, against the house recover-logging rule its own sibling follows

**File:** `internal/agent/loop.go:10876-10885` (HEAD), added by `fb83d990b`

```go
        if r := recover(); r != nil {
            l.logger.Debug("prompt section telemetry recorder panicked",
                "panic", r)
        }
```

**Mechanism.** `internal/daemon/AGENTS.md` (typed-nil wiring section): "capture `debug.Stack()` in
recovers ... a recover that logs no stack makes this class undiagnosable from the log". The window's
other new recover — `warnVoiceDeltaSinkPanic` (`internal/agent/voice_spoken_guard.go:42-48`) — does
exactly that (`"stack", string(debug.Stack())`). The `fb83d990b` hunks log panic-only. Not a
correctness bug (the prompt assembly still returns), LOW. Verified at HEAD.

---

### C8. LOW — greeting echo rescue narrows the drop band to exactly 2 content tokens, so a garbled room echo of the greeting that survives STT as two content tokens now dispatches as user speech

**File:** `internal/voicechild/pipeline.go:2060-2075` (`echoDropLocked`), `pipeline.go:2081-2090` (`echoRescueMaxContentTokens`)

```go
// pipeline.go:2071-2074
    // Only the greeting supports the match. Rescue the answer class
    // (<= 2 provenance tokens: "yeah here"); a longer final that echoes
    // the greeting verbatim ("hello here what") is still self-speech
    // noise and drops — the self-answer posture holds.
    return echoRescueContentTokens(trimmed) > echoRescueMaxContentTokens
```

**Mechanism.** Commit `bab37202a`'s rescue band is `{2}` (the comment notes the provenance floor
`echoMinContentTokens = 2` makes the band exactly one value). Pre-rescue, a 2-token final whose only
window supporter was the greeting was dropped as echo; now it dispatches into a live LLM turn. The
false-positive channel: mic echo of the agent's own greeting that whisper garbles down to exactly two
≥4-letter tokens (e.g. "line live", "what help") matches only the greeting, qualifies for rescue, and
spawns a spurious turn on a silent line (the LLM then answers nothing in particular). The inverse
direction (user speech flagged as assistant) is unchanged on non-armed calls and covered by the
`matchesIgnoring` pre-check on armed calls — that half holds. Accepted-risk shaped, but the band sits
exactly on the provenance floor, so the two bounds co-vary; worth a pin if `echoMinContentTokens` ever
moves. Verified at HEAD.

---

## Verified-clean classes (evidence checked, no finding)

- **Exactly-once ledger mechanics (50b5c5542):** forwarder moves the flushed sentence out of the buffer
  (loop.go:3329-3341), so early-flush + remainder-commit cannot overlap; `voiceDeltaBeginIteration` →
  `voiceDeltaDiscard` → guard-trip commit cannot double-retract (each clears `voiceDeltaStreamed` under
  the lock before the other can see it); the attempt ledger (`voiceDeltaAttempt`, loop.go:8462 store /
  6727-6730 compare-and-retract) retracts the dead attempt's prefix on the fresh attempt's first delta;
  `lastAttempt` re-zeroes per `reasoningCycle` entry so the post-rearm rewrite's first delta is inert.
  Red-proof e2e `e2e/suites/voice-local/voice_retract_midgen_test.go` present at HEAD. The defects are
  the two corner paths C1/C2, not the core ledger.
- **Opening latch (a306dff3c):** uncertain finals leave `firstFinalSeen` untouched
  (talkloop.go:1396-1401, `class == "" || class == AnswerUncertain` returns before the set at 1407); a
  classified attempt consumes it even on pool miss/denial/send failure (no per-final retry,
  no double-speak); the only `dispatchPrompt` re-entry (link park release, talkloop.go:2089-2103) runs
  on the same Run goroutine, so the latch has no concurrent writer; farewell finals return before the
  branch without spending it. `TestTalkLoopOpeningUncertainKeepsLatch` pins the
  certain-second-final-after-uncertain-first path.
- **TUI cmd scheduling (aaef02f6f + fb83d990b):** all 26 `a.chat.Update` sites in app.go now capture or
  return the cmd (grep: zero bare statements, zero `// cmd discarded` markers needed); the source pin
  `TestAppGoChatUpdateDiscardsAreExplicit` passes at HEAD (`go test ./internal/tui/ -run
  TestAppGoChatUpdateDiscardsAreExplicit` ok). No double-schedule found: the haru chain re-arms through
  one HandleHaruPollTick seam and duplicate-chain events converge on the shared cursor + idempotent
  `ApplyHaruEvent`.
- **Deadline-less dial (e35175eaf):** `dialBounded` wraps every rumble attempt in a per-attempt 10 s
  child ctx (stt_rumble.go:67-71, 209); the touched file has no other dial; sibling providers
  (qwen 10 s, gemini 10 s, tts transports 30 s/10 s) were already bounded and untouched by the window.
  Known-fixed items (8de3a36f8 / fec4d53a7 / 0d6930878) intact at HEAD.
- **Wire-consumer (a06b4cd4f):** the TUI classification is a real consumer — `App.Update`
  `VoiceHaruEventMsg` case (app.go:2374-2385) → `ApplyHaruEvent` → status-bar render through the
  parity-pinned `HaruEventLine`; red-proof test present; chain paces via `VoiceHaruPollTickMsg` (500 ms,
  never a synchronous re-poll) and dies on stop via `stopLocked` reset. Gaps are C4 only.
- **Greeting fixtures (bab37202a):** `lanes_test.go` sets `GreetingLine: "One"` explicitly (assertion
  unweakened, now pins `DefaultVoiceGreeting`); e2e `voice_clips` uses its own "Hello there!" greeting;
  template mirrored and pinned; no fixture relied on the old `""`/colliding default.
- **Slice/nil/goroutine sweep:** clip worker re-checks queue under the lock (clips.go:591-599);
  `haruClockStamp` length-guards; rumble run()'s defers order correctly (cancelRead before closeQuiet);
  `streamSayTurn` closes `done` via defer; `go vet` clean on all touched packages; `go test` green at
  HEAD for internal/tui (full), internal/tui/models, internal/voice (98.4 s), internal/voicechild
  (85.1 s), internal/agent (voice-delta/retract/guard subset).

---

## Coverage

**Files read (at HEAD unless noted):** internal/agent/loop.go (delta-ledger region 3100-3410, reasoningCycle
dispatch/commit sites 6180-6210, 6690-6760, 6950-6975, 7630-7660, 7700-7860, chatWithFailoverRaw 8255-8480,
recordPromptSections 10854-10885), internal/agent/voice_spoken_guard.go (full), internal/daemon/voice_employee.go
(920-1040), internal/daemon/voice_keys.go (325-345), internal/daemon/voice_answer_hold.go (250-300),
internal/daemon/voice_wiring.go (1340-1400, 1570-1600), internal/daemon/voice_haru_invariant_test.go (360-410),
internal/voice/talkloop.go (540-560, 1064-1170, 1344-1445, 1755-1830, 2080-2115, 2280-2330, 2380-2470,
2560-2660, 2800-2985, 3030-3200), internal/voice/stream.go (full), internal/voicechild/child.go (flight
region), internal/voicechild/clips.go (260-380, 580-760), internal/voicechild/echo_window.go (full),
internal/voicechild/keys.go (region), internal/voicechild/pipeline.go (470-490, 1540-1560, 2010-2100),
internal/voicechild/haru_leg.go (30-60, 300-390, 440-560), internal/voicechild/providers/stt_rumble.go
(30-110, 195-345), internal/tui/app.go (1216, 1760-1930, 2050, 2295-2345, 2374-2480, 2790-2870, 3608-3690),
internal/tui/models/voice.go (full haru region), internal/tui/haru_status.go (full), internal/tui/haru_status_test.go,
internal/tui/chat_update_cmd_discard_pin_test.go, internal/tui/agents_panel.go (124-175, 240-275, 825-910,
1275-1310, 1840-1880), internal/tui/supervisor_status.go (full), internal/tui/voice_command.go (70-110),
internal/tui/command_handler.go (40-50), cmd/meept/voice.go (1583-1700), internal/rpc/voice_local.go
(130-230), internal/rpc/roster.go (grep-level), internal/agent/loop_refusal.go (200-235),
internal/agent/supervisor_actions.go (100-170), internal/config/schema.go **via `git show HEAD:`** (5440-5450,
6098, 6713-6721), ui/flutter_ui/lib/services/voice_service.dart (560-660), ui/flutter_ui/lib/features/agents/supervisor_status.dart (full),
ui/flutter_ui/lib/features/sessions/sessions_detail.dart (region), ui/flutter_ui/test/supervisor_gate_test.dart (grep),
ui/flutter_ui/test/services/voice_events_subscription_test.dart (grep), e2e/suites/voice-local/voice_retract_midgen_test.go (full),
e2e/suites/voice_clips/voice_clips_test.go (grep), docs/workflows/flutter_gui.md (parity section).

**Commits fully diffed:** 50b5c5542, e35175eaf, a306dff3c, bab37202a, 85708aae1, a06b4cd4f, aaef02f6f,
fb83d990b, dec62d34b (diff + HEAD re-read), 841960080, 90acdf996. Diff-stat reviewed: 0d6930878,
8de3a36f8, fec4d53a7 (known-fixed, confirmed intact), 659d07dd2, 31aca0bc3, 7e6da2229, f54eac178,
90fef704b, c0d1bf1cc, 5473d06c3, 02962dfcb, 7663e9006 (test/timeformat, skimmed for interaction with
scope C — none found).

**NOT read:** the supervisor producer internals beyond loop_refusal.go/supervisor_actions.go
(supervisor_judge.go, supervisor_hook.go, supervisor_fleet.go — out of scope C, producer side verified
only at the event payload); internal/voicechild/providers gemini.go/qwen.go/stt_deepgram.go bodies
(dial bounds grep-verified only, pre-window code); internal/tui/chat.go and the rest of the ChatModel
(the aaef02f6f audit covered app.go call sites; ChatModel's own 26 branches were trusted to the pin
test's green run); ui/ JS/other platforms; internal/voice/lanes.go full body (greeting lane read at the
talkloop call sites only); the e2e harness internals; any file under docs/plans/.
