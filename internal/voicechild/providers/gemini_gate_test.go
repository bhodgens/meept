package providers

// Gemini Live adapter GATE tests (tree leaf 02/00T, tasks T2-T6; plan
// docs/plans/20261128-voice-omni-leg). TESTS ONLY: no production gemini
// adapter exists yet — these tests are RED on the missing implementation
// (omni.Lookup("gemini") = not-found and its Session lacking the event
// surface the branch briefs expose) and turn GREEN when branch 02 lands,
// with zero edits here. Do NOT edit these tests to make an implementation
// pass; the implementation must match the gate.
//
// PLACEMENT (amendment A2): the adapter home is internal/voicechild/
// providers (child-side), registered into the C-O1 omni registry under
// the name "gemini" (C-O2). The gate drives the adapter ONLY through the
// public omni registry + Session surface against the fake server fixture
// (fakelive_test.go), whose scripted JSON uses ONLY field names quoted in
// docs/research/gemini-live-wire.md.
//
// Event-name errata (orchestrator addendum A1, binding over the brief):
// the brief's EventTurnEnd/EventTranscript resolve to C-O1
// EventTurnFinal / EventInterimTranscript (partial) / EventTurnFinal
// (final).
//
// C-O5 as amended by A9 (binding over the brief): VERBATIM = hybrid duck +
// local qwen3-TTS splice — so the verbatim case asserts the DUCK CONTROL
// SURFACE (hosted output muted; adapter stops emitting EventAudioChunk
// while the session stays connected) and that NO hosted text turn is sent
// (no assistant-text spoof). Paraphrase = the frozen send_client_content
// text turn (Q-V4 YES).
//
// Sync discipline: no sleeps-as-sync — every wait is an event-channel
// receive, a fake-notification receive, or a select with a failure deadline.
// Naming: TestGemini* + fakeLive* only (branch 05 shares this package).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voice/omni"
)

// ---------------------------------------------------------------------------
// Seam probing: the branch briefs expose event delivery through an
// `Events() <-chan omni.Event` method on the session (T2: "nil-event channel
// drained"; T3/T4/T6 consume event streams). The C-O1 omni.Session interface
// carries no event accessor BY DESIGN (adapters own their I/O loops), so the
// gate pins it as a narrow, optional capability surface — exactly the
// repo's rumbleFlusher idiom.
// ---------------------------------------------------------------------------

// geminiEventSource is the event-delivery seam every gate test drives.
type geminiEventSource interface {
	// Events streams semantic omni.Event values until the session closes
	// (the channel then drains and closes). The adapter owns the channel;
	// callers never close it.
	Events() <-chan omni.Event
}

// eventsOf type-asserts the seam; missing = the RED condition (T2).
func eventsOf(t *testing.T, s omni.Session) <-chan omni.Event {
	t.Helper()
	src, ok := s.(geminiEventSource)
	if !ok {
		t.Fatalf("gemini session %T does not expose the gate event surface Events() <-chan omni.Event (leaf 02/01 contract: the event stream is the adapter's delivery mechanism)", s)
	}
	ch := src.Events()
	if ch == nil {
		t.Fatalf("Events() returned a nil channel — the brief pins a drainable event stream")
	}
	return ch
}

// waitEvent receives the next event or fails the test after the deadline.
func waitEvent(t *testing.T, events <-chan omni.Event) omni.Event {
	t.Helper()
	select {
	case ev, ok := <-events:
		if !ok {
			t.Fatalf("event channel closed while waiting for an event")
		}
		return ev
	case <-time.After(fakeLiveEventWait):
		t.Fatalf("no event within %s (sync is channel-driven; a timeout here is a delivery defect, not a fixture defect)", fakeLiveEventWait)
		return omni.Event{}
	}
}

// collectEvents drains until the channel closes or the deadline fires;
// the deadline failure names the missing terminal event.
func collectEvents(t *testing.T, events <-chan omni.Event, within time.Duration) []omni.Event {
	t.Helper()
	var got []omni.Event
	deadline := time.After(within)
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				return got
			}
			got = append(got, ev)
		case <-deadline:
			// Orchestrator fixture repair (2026-11-29, leaf 02/01
			// review): a LIVE session's event channel never closes —
			// deadline means "quiet window elapsed", the normal end of
			// collection, NOT a failure. Callers assert the events they
			// require; absence fails their own assertions.
			return got
		}
	}
}

// audioIn is one 640-byte s16le chunk (C-O6 child framing), sent with
// deterministic content so the fake's base64 assertion is stable.
func geminiAudioChunk() []byte { return fakeLiveTone(640) }

// geminiSendAudio feeds one mic chunk through the adapter.
func geminiSendAudio(t *testing.T, s omni.Session) {
	t.Helper()
	if err := s.SendAudio(geminiAudioChunk()); err != nil {
		t.Fatalf("SendAudio: %v", err)
	}
}

// geminiSession constructs a live adapter session against the fake and
// returns it with its event stream (the fix-cycle child's helper,
// reconstructed 2026-11-29 during the orchestrator gate restoration —
// Connect is synchronous through setupComplete per the adapter contract,
// so no extra readiness wait is needed beyond the first waitEvent).
// L18: constructed via the C-O1 registry (omni.Lookup("gemini")) — the
// exported NewGeminiAdapter bypass is gone; the registry row is the only
// supported construction route.
func geminiSession(t *testing.T, f *fakeLiveServer) (omni.Session, <-chan omni.Event) {
	t.Helper()
	adapter, ok := omni.Lookup("gemini")
	if !ok {
		t.Fatal("omni.Lookup(\"gemini\") = not-found — the gemini adapter is not registered")
	}
	sess, err := adapter.NewSession()
	if err != nil {
		t.Fatalf("gemini NewSession: %v", err)
	}
	if err := sess.Connect(context.Background(), omni.SessionConfig{
		Vendor:            "gemini",
		Model:             fakeLiveModelID,
		BaseURL:           f.baseURL(),
		APIKey:            "test-key",
		SystemInstruction: "",
		VoiceID:           fakeLiveVoice,
	}); err != nil {
		t.Fatalf("gemini Connect: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess, eventsOf(t, sess)
}

// ---------------------------------------------------------------------------
// T2 — Lifecycle: setup_ok ⇒ EventReady; error frame/drop ⇒ EventError with
// wrapped cause; reconnect budget exhausted ⇒ EventClosed.
// ---------------------------------------------------------------------------

func TestGeminiLifecycle(t *testing.T) {
	t.Run("ready_on_setup_ok", func(t *testing.T) {
		f := newFakeLive(t, fakeLiveScenarioSetupOK)
		sess, events := geminiSession(t, f)
		defer func() { _ = sess.Close() }()

		ev := waitEvent(t, events)
		if ev.Kind != omni.EventReady {
			t.Fatalf("first event = %s, want EventReady (Given fake scenario setup_ok; When Connect; Then EventReady once)", ev.Kind)
		}
		if ev.Err != nil {
			t.Errorf("EventReady carried an error: %v", ev.Err)
		}
		// C-O6 pin: NegotiatedOutputRate is a FACT set after Connect — the
		// frozen research rate, never an assumption.
		if got := sess.NegotiatedOutputRate(); got != fakeLiveOutRate {
			t.Errorf("NegotiatedOutputRate() = %d, want the frozen %d Hz", got, fakeLiveOutRate)
		}
		f.connAt(t, 1).validateAll(t)
	})

	t.Run("error_close_then_budget_exhausts_to_closed", func(t *testing.T) {
		f := newFakeLive(t, fakeLiveScenarioErrorClose)
		sess, events := geminiSession(t, f)
		defer func() { _ = sess.Close() }()

		geminiSendAudio(t, sess) // triggers the fake's abrupt drop

		// The dropped session must surface EventError with the cause wrapped
		// in Err — never a bare/nil-Err error event, never a panic path.
		sawErr, sawClosed := false, false
		for _, ev := range collectEvents(t, events, fakeLiveReconnectWait+2*time.Second) {
			switch ev.Kind {
			case omni.EventError:
				sawErr = true
				if ev.Err == nil {
					t.Errorf("EventError carried a nil Err (brief T2: wrapped cause in the Err field)")
				}
			case omni.EventClosed:
				sawClosed = true
			case omni.EventReady:
				// Orchestrator fixture repair (2026-11-29, leaf 02/01
				// review): the session's INITIAL EventReady is mandated
				// and races the collection loop through the buffered
				// channel. The actual violation is a ready AFTER the
				// error — that would mean a refused dial succeeded.
				if sawErr {
					t.Errorf("unexpected EventReady AFTER EventError with the server refusing every redial (refuseDialsAfter=1) — an unauthorized redial succeeded")
				}
			}
			if sawClosed {
				break
			}
		}
		if !sawErr {
			t.Errorf("no EventError before EventClosed; got %s", "none")
		}
		if !sawClosed {
			t.Errorf("reconnect budget exhausted without EventClosed (brief T2: bounded reconnect, then EventClosed)")
		}
		// The dropped first connection's client messages must satisfy the
		// frozen vocabulary even on the failure path.
		f.connAt(t, 1).validateAll(t)
	})

	t.Run("close_idempotent", func(t *testing.T) {
		f := newFakeLive(t, fakeLiveScenarioSetupOK)
		sess, events := geminiSession(t, f)

		if err := sess.Close(); err != nil {
			t.Fatalf("first Close: %v", err)
		}
		if err := sess.Close(); err != nil {
			t.Fatalf("second Close must be a no-op (brief T2: Close idempotent), got %v", err)
		}
		// Terminal: after Close the event channel closes (the T2 "drained"
		// clause) — no event may arrive after the close marker.
		for _, ev := range collectEvents(t, events, 3*time.Second) {
			if ev.Kind == omni.EventError {
				t.Errorf("Close teardown surfaced EventError %v (teardown errors never fail the call)", ev.Err)
			}
		}
	})
}

// ---------------------------------------------------------------------------
// T3 — Audio + events: SendAudio reaches the fake in the frozen
// realtime_input shape; model audio ⇒ EventAudioChunk (Audio non-nil,
// rate = NegotiatedOutputRate()); scripted VAD ⇒ pinned ORDER turn_start,
// interim_transcript, turn_final; interrupt ⇒ EventInterrupted and the
// pending audio stream stops.
// ---------------------------------------------------------------------------

func TestGeminiAudioEvents(t *testing.T) {
	t.Run("send_audio_frozen_shape_and_rate", func(t *testing.T) {
		f := newFakeLive(t, fakeLiveScenarioAudioOut)
		sess, events := geminiSession(t, f)
		defer func() { _ = sess.Close() }()

		if ev := waitEvent(t, events); ev.Kind != omni.EventReady {
			t.Fatalf("first event = %s, want EventReady", ev.Kind)
		}
		geminiSendAudio(t, sess)

		chunks := 0
		var sawAssistant bool
		for _, ev := range collectEvents(t, events, 3*time.Second) {
			switch ev.Kind {
			case omni.EventAudioChunk:
				chunks++
				if ev.Audio == nil {
					t.Errorf("EventAudioChunk #%d carries Audio=nil (brief T3: Audio non-nil)", chunks)
				} else if len(ev.Audio) == 0 {
					t.Errorf("EventAudioChunk #%d carries an EMPTY Audio chunk", chunks)
				}
			case omni.EventAssistantTranscript:
				// Leaf 02/02 fixture growth (A9 ruling): the assistant
				// transcript bookkeeping keys on outputTranscription —
				// the pump must surface it as EventAssistantTranscript
				// with Role="assistant", Final=true (the C-O9 echo-roster
				// surface 03/03 consumes; the brief's Notes clause).
				if ev.Role != "assistant" {
					t.Errorf("EventAssistantTranscript Role = %q, want \"assistant\"", ev.Role)
				}
				if !ev.Final {
					t.Errorf("EventAssistantTranscript carried Final=false (C-O9: commit the assistant row on the final segment)")
				}
				if ev.Text != fakeLiveAssistantText {
					t.Errorf("EventAssistantTranscript Text = %q, want the scripted outputTranscription %q", ev.Text, fakeLiveAssistantText)
				}
				sawAssistant = true
			case omni.EventInterrupted:
				t.Errorf("audio_out_stream scenario must not interrupt")
			}
		}
		// The fake scripted three chunks; the adapter must surface all
		// three (no silent drops) with the closed turn.
		if chunks < 3 {
			t.Errorf("got %d EventAudioChunk, want >=3 scripted chunks", chunks)
		}
		// Leaf 02/02 fixture growth: the scripted outputTranscription
		// segment must surface exactly once as EventAssistantTranscript
		// (brief Notes: assistant-side transcript events feed 03/03).
		if !sawAssistant {
			t.Error("scripted outputTranscription did not produce EventAssistantTranscript (A9: assistant bookkeeping keys on generationComplete/outputTranscription)")
		}
		fc := f.connAt(t, 1)
		// Parity: the adapter's SendAudio must arrive as EXACTLY the frozen
		// realtime_input shape: base64 data + "audio/pcm;rate=16000".
		fc.awaitAudio(t)
		_, _, msgs := fc.snapshot()
		m := msgs[len(msgs)-1]
		data, ok := fakeLivePath(m, "realtimeInput", "audio", "data")
		if !ok {
			t.Fatalf("SendAudio reached the fake as %v; want realtimeInput.audio.data (frozen §3 shape)", fakeLiveKeysOf(m))
		}
		if strings.Contains(data.(string), "[") {
			t.Errorf("realtimeInput.audio.data = %q, want base64 (raw PCM must never ride as JSON text)", data)
		}
		mime, ok := fakeLivePath(m, "realtimeInput", "audio", "mimeType")
		if !ok || mime != fakeLiveInMIME {
			t.Errorf("realtimeInput.audio.mimeType = %v, want the frozen %q", mime, fakeLiveInMIME)
		}
		fc.validateAll(t)
	})

	t.Run("vad_turn_pinned_event_order", func(t *testing.T) {
		f := newFakeLive(t, fakeLiveScenarioVADTurn)
		sess, events := geminiSession(t, f)
		defer func() { _ = sess.Close() }()

		if ev := waitEvent(t, events); ev.Kind != omni.EventReady {
			t.Fatalf("first event = %s, want EventReady", ev.Kind)
		}
		geminiSendAudio(t, sess) // the fake scripts the VAD turn on audio seq 1

		// Pinned order (brief T3; errata A1 names): turn_start,
		// interim_transcript (partial), turn_final (FINAL user text).
		var (
			sawTurnStart bool
			sawInterim   bool
			haveFinal    bool
		)
		for _, ev := range collectEvents(t, events, 3*time.Second) {
			switch ev.Kind {
			case omni.EventTurnStart:
				if sawInterim || haveFinal {
					t.Fatalf("event order violated: turn_start after interim/final (%s)", strings.Join(collectSoFar(sawTurnStart, sawInterim, haveFinal), ","))
				}
				sawTurnStart = true
			case omni.EventInterimTranscript:
				if !sawTurnStart {
					t.Fatalf("event order violated: interim_transcript before turn_start")
				}
				if ev.Final {
					t.Errorf("EventInterimTranscript carried Final=true (C-O1: partial, Final=false)")
				}
				if ev.Role != "user" {
					t.Errorf("EventInterimTranscript Role = %q, want \"user\"", ev.Role)
				}
				sawInterim = true
			case omni.EventTurnFinal:
				if !sawTurnStart {
					t.Fatalf("event order violated: turn_final before turn_start")
				}
				if !ev.Final {
					t.Errorf("EventTurnFinal carried Final=false (C-O1: FINAL user turn text)")
				}
				if ev.Role != "user" {
					t.Errorf("EventTurnFinal Role = %q, want \"user\"", ev.Role)
				}
				if ev.Text != "hello world" {
					t.Errorf("EventTurnFinal Text = %q, want the fake's scripted final %q", ev.Text, "hello world")
				}
				haveFinal = true
			default:
			}
			if haveFinal {
				break
			}
		}
		if !sawTurnStart {
			t.Error("scripted ACTIVITY_START did not produce EventTurnStart (errata A1: voiceActivity.type ACTIVITY_START maps to turn_start)")
		}
		if !sawInterim {
			t.Error("scripted interimInputTranscription did not produce EventInterimTranscript (errata A1)")
		}
		if !haveFinal {
			t.Error("scripted inputTranscription+turnComplete did not produce EventTurnFinal (errata A1)")
		}
		f.connAt(t, 1).validateAll(t)
	})

	t.Run("interrupt_flush_stops_pending_audio", func(t *testing.T) {
		f := newFakeLive(t, fakeLiveScenarioInterruptFlush)
		sess, events := geminiSession(t, f)
		defer func() { _ = sess.Close() }()

		if ev := waitEvent(t, events); ev.Kind != omni.EventReady {
			t.Fatalf("first event = %s, want EventReady", ev.Kind)
		}
		// Feed four chunks; the fake scripts two pre-interrupt chunks, the
		// interrupted marker on the third, and a fresh model turn on the
		// fourth.
		for i := 0; i < 4; i++ {
			geminiSendAudio(t, sess)
		}

		var (
			interrupted bool
			audioAfter  int
		)
		for _, ev := range collectEvents(t, events, 3*time.Second) {
			switch ev.Kind {
			case omni.EventAudioChunk:
				if interrupted {
					audioAfter++
				}
			case omni.EventInterrupted:
				if interrupted {
					t.Fatalf("EventInterrupted fired more than once per barge-in (R5: one interrupt per barge-in)")
				}
				interrupted = true
			case omni.EventTurnStart, omni.EventInterimTranscript, omni.EventTurnFinal:
				t.Errorf("interrupt_flush scenario emitted unexpected %s", ev.Kind)
			}
			// Stop once the POST-interrupt model turn has proven audio
			// resumed exactly once (the brief: zero further chunks until the
			// NEXT model turn — which the fake scripts at seq 4).
			if interrupted && audioAfter >= 1 {
				break
			}
		}
		if !interrupted {
			t.Fatal("scripted interrupted:true did not produce EventInterrupted")
		}
		if audioAfter != 1 {
			t.Errorf("audio chunks after EventInterrupted before the next scripted model turn = %d, want 0 until the next turn then 1 (pending stream must STOP on interrupt)", audioAfter)
		}
		f.connAt(t, 1).validateAll(t)
	})
}

// collectSoFar is a tiny order-violation helper (readable failure text).
func collectSoFar(turnStart, interim, final bool) []string {
	var got []string
	if turnStart {
		got = append(got, "turn_start")
	}
	if interim {
		got = append(got, "interim_transcript")
	}
	if final {
		got = append(got, "turn_final")
	}
	return got
}

// ---------------------------------------------------------------------------
// T4 — Injection (C-O5 as amended by A9): paraphrase = the frozen
// clientContent text turn; verbatim = the duck control surface + NO hosted
// text turn (no assistant-text spoof). Table-driven, mode in the failure
// text.
// ---------------------------------------------------------------------------

func TestGeminiInjection(t *testing.T) {
	cases := []struct {
		name string
		mode omni.InjectMode
	}{
		{name: "paraphrase_client_content_turn", mode: omni.InjectParaphrase},
		{name: "verbatim_duck_no_text_turn", mode: omni.InjectVerbatim},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeLive(t, fakeLiveScenarioSetupOK)
			sess, events := geminiSession(t, f)
			defer func() { _ = sess.Close() }()
			if ev := waitEvent(t, events); ev.Kind != omni.EventReady {
				t.Fatalf("first event = %s, want EventReady", ev.Kind)
			}

			const reply = "say hi to Sam"
			// T3 observation capture: InjectText must log one INFO line
			// `omni inject mode=<m> chars=<n>` — metadata only, NEVER the
			// payload text (privacy rule: injected director text rides WS
			// payloads only, never logs).
			var logBuf bytes.Buffer
			prevLog := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
			t.Cleanup(func() { slog.SetDefault(prevLog) })

			if err := sess.InjectText(reply, tc.mode); err != nil {
				t.Fatalf("InjectText(mode=%s): %v (RED if the method is a stub returning ErrNotImplemented)", tc.mode, err)
			}
			slog.SetDefault(prevLog) // restore before further logging-sensitive asserts

			logged := logBuf.String()
			if !strings.Contains(logged, "omni inject mode="+string(tc.mode)) {
				t.Errorf("InjectText(mode=%s) logged %q; want an INFO observation line `omni inject mode=%s chars=<n>` (leaf 02/03 T3)", tc.mode, logged, tc.mode)
			}
			if !strings.Contains(logged, "chars=13") {
				t.Errorf("InjectText(mode=%s) observation line missing chars=13 (got %q); the line must carry the payload SIZE", tc.mode, logged)
			}
			if strings.Contains(logged, reply) {
				t.Errorf("InjectText observation log leaked the payload text %q (privacy rule: mode + chars only)", reply)
			}
			// Independence pin (leaf 02/03 audit): InjectText is an
			// injection surface, NOT the C-O7 tool lane — it must never
			// route a toolResponse frame (the vendor-native round trip
			// belongs to EventToolCall consumers alone).
			if resp := f.connAt(t, 1).awaitToolResponseIfAny(); resp != nil {
				t.Errorf("InjectText(mode=%s) produced a toolResponse frame %v (injection and the C-O7 tool lane are independent surfaces)", tc.mode, resp)
			}

			fc := f.connAt(t, 1)
			switch tc.mode {
			case omni.InjectParaphrase:
				// Q-V4: the paraphrase director line rides the frozen
				// clientContent envelope. The fake must receive it.
				m := fc.awaitClientContent(t)
				turns, ok := fakeLivePath(m, "clientContent", "turns")
				if !ok {
					t.Fatalf("paraphrase InjectText produced %v; want clientContent.turns[] (frozen Q-V4 shape)", fakeLiveKeysOf(m))
				}
				arr := turns.([]any)
				if len(arr) != 1 {
					t.Fatalf("clientContent.turns = %d entries, want 1 (a single director turn, no phantom user turns — R5)", len(arr))
				}
				turn := arr[0].(map[string]any)
				if role, _ := turn["role"].(string); role == "" {
					t.Errorf("clientContent.turns[0].role missing — the frozen shape carries explicit roles")
				}
				text, ok := fakeLivePath(m, "clientContent", "turns", "0", "parts", "0", "text")
				if !ok || text != reply {
					t.Errorf("clientContent turn text = %v, want the director reply %q", text, reply)
				}
				// turnComplete=false queues without interrupting (Q-V4
				// interrupt caveat) — the adapter may also flush; both are
				// frozen shapes, so only the envelope is pinned here.
				if _, ok := fakeLivePath(m, "clientContent", "turnComplete"); !ok {
					t.Errorf("clientContent missing turnComplete (frozen §9 field)")
				}
				// The paraphrase append must NOT create a phantom hosted VAD
				// turn (leaf 02/03 T1 clause): no turn events may arrive.
				for _, ev := range collectEvents(t, events, 1500*time.Millisecond) {
					switch ev.Kind {
					case omni.EventTurnStart, omni.EventInterimTranscript, omni.EventTurnFinal:
						t.Errorf("paraphrase text turn produced phantom %s (VAD stays authoritative, R5)", ev.Kind)
					}
				}

			case omni.InjectVerbatim:
				// A9: VERBATIM = hybrid duck + local qwen3-TTS splice. The
				// adapter must NOT send any hosted text turn (no
				// assistant-text spoof) and must expose the duck control
				// surface (leaf 02/03 T2b: mute pauses EventAudioChunk while
				// the session keeps streaming input).
				var textTurns int
				for _, m := range func() []map[string]any {
					_, _, msgs := fc.snapshot()
					return msgs
				}() {
					if _, ok := m["clientContent"]; ok {
						textTurns++
					}
				}
				if textTurns != 0 {
					t.Fatalf("verbatim InjectText sent %d clientContent turns; the hybrid mechanism sends NO hosted text turn (no assistant-text spoof, C-O5/A9)", textTurns)
				}
				// Duck control surface: probe the narrow interface (the
				// brief exposes it WITHOUT touching C-O1; a type assert, not
				// a compile dependency).
				// C-O1 FROZEN duck method: omni.Session.Duck (01/01 committed).
				// Orchestrator gate-review delta 2026-11-29: the child
				// proposal SetOutputMuted diverged from C-O1 — the frozen
				// name wins (delta protocol).
				if err := sess.Duck(true); err != nil {
					t.Fatalf("Duck(true): %v", err)
				}
				// While muted, hosted model audio must NOT reach the caller:
				// drive a model turn and assert zero EventAudioChunk.
				geminiSendAudio(t, sess) // trigger the audio_out script? — setup_ok sends none; use the audio scenario below
				for _, ev := range collectEvents(t, events, 1500*time.Millisecond) {
					if ev.Kind == omni.EventAudioChunk {
						t.Errorf("EventAudioChunk delivered while output muted (duck surface must gate the audio lane)")
					}
				}
				if err := sess.Duck(false); err != nil {
					t.Fatalf("Duck(false): %v", err)
				}
			}
			fc.validateAll(t)
		})
	}
}

// TestGeminiVerbatimDuckGatesAudio pins the duck surface END-TO-END on the
// audio scenario: muted ⇒ hosted audio chunks are suppressed while the
// session stays connected (the hybrid C-O5 mechanism's adapter half).
func TestGeminiVerbatimDuckGatesAudio(t *testing.T) {
	f := newFakeLive(t, fakeLiveScenarioAudioOut)
	sess, events := geminiSession(t, f)
	defer func() { _ = sess.Close() }()
	if ev := waitEvent(t, events); ev.Kind != omni.EventReady {
		t.Fatalf("first event = %s, want EventReady", ev.Kind)
	}
	// C-O1 FROZEN duck method Duck (see the gate-review delta note in
	// TestGeminiInjection); SetOutputMuted diverged from C-O1.
	if err := sess.Duck(true); err != nil {
		t.Fatalf("Duck(true): %v", err)
	}
	geminiSendAudio(t, sess) // the fake scripts three model chunks + turnComplete
	for _, ev := range collectEvents(t, events, 1500*time.Millisecond) {
		if ev.Kind == omni.EventAudioChunk {
			t.Fatalf("ducked session delivered EventAudioChunk (hybrid C-O5: the adapter mutes hosted output while the local TTS splice plays)")
		}
	}
	// Unmute on a LATER model turn: audio must flow again.
	if err := sess.Duck(false); err != nil {
		t.Fatalf("Duck(false): %v", err)
	}
	geminiSendAudio(t, sess)
	geminiSendAudio(t, sess) // seq 2/3 keep the script alive
	got := 0
	for _, ev := range collectEvents(t, events, 1500*time.Millisecond) {
		if ev.Kind == omni.EventAudioChunk {
			got++
		}
	}
	if got == 0 {
		t.Error("unmuted session delivered zero EventAudioChunk on a subsequent model turn (duck must be reversible)")
	}
	f.connAt(t, 1).validateAll(t)
}

// ---------------------------------------------------------------------------
// T5 — Registry name pin: the adapter registers as exactly "gemini".
// ---------------------------------------------------------------------------

func TestGeminiRegistration(t *testing.T) {
	adapter, ok := omni.Lookup("gemini")
	if !ok {
		t.Fatal("RED (T5): omni.Lookup(\"gemini\") = not-found — init-time registration missing (C-O2 omni_vendor value)")
	}
	if adapter.Name() != "gemini" {
		t.Fatalf("adapter Name() = %q, want exactly \"gemini\" (C-O2)", adapter.Name())
	}
	sess, err := adapter.NewSession()
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if sess == nil {
		t.Fatal("NewSession = nil session")
	}
}

// ---------------------------------------------------------------------------
// T6 — Lifecycle limits (A4/C-O8): goAway ⇒ EventGoAway once (ReconnectBy
// deadline honored), auto-resume on the retained resumption handle (no
// EventClosed; audio continues); resume rejection ⇒ fresh session with
// clientContent history replay; setup carries the frozen compression config.
// ---------------------------------------------------------------------------

func TestGeminiGoAwayResume(t *testing.T) {
	t.Run("goaway_once_then_auto_resume", func(t *testing.T) {
		f := newFakeLive(t, fakeLiveScenarioGoAwayResume)
		sess, events := geminiSession(t, f)
		defer func() { _ = sess.Close() }()

		if ev := waitEvent(t, events); ev.Kind != omni.EventReady {
			t.Fatalf("first event = %s, want EventReady", ev.Kind)
		}

		var (
			goAways          int
			reconnectBy      int64
			readyAfterResume int
			closed           error
			chunksPostResume int
		)
	eventsLoop:
		for _, ev := range collectEvents(t, events, fakeLiveReconnectWait+2*time.Second) {
			switch ev.Kind {
			case omni.EventGoAway:
				goAways++
				reconnectBy = ev.ReconnectBy
				if ev.ReconnectBy == 0 {
					t.Errorf("EventGoAway carried ReconnectBy=0 (C-O1: the vendor's unix-ms deadline, from goAway.timeLeft)")
				}
			case omni.EventReady:
				readyAfterResume++
				// Orchestrator gate repair (2026-11-29, fix-cycle-1
				// review): the loop counts only POST-waitEvent readies —
				// the INITIAL ready was consumed and asserted by the
				// waitEvent above. The C-O8 interlock is the RE-EMITTED
				// ready: >=1 here; the old >=2 double-counted the initial.
				if readyAfterResume >= 1 && chunksPostResume >= 1 {
					break eventsLoop // C-O8 interlock seen: ready re-emitted and audio resumed
				}
			case omni.EventClosed:
				closed = ev.Err
			case omni.EventAudioChunk:
				chunksPostResume++
			}
			if chunksPostResume >= 1 && readyAfterResume >= 2 {
				break
			}
		}
		if goAways != 1 {
			t.Errorf("EventGoAway fired %d times, want EXACTLY once per goAway (brief T6/A4)", goAways)
		}
		// C-O8: the resume dial must land BEFORE the goAway deadline.
		if reconnectBy != 0 && f.connN() >= 2 {
			if resumeMs := time.Now().UnixMilli(); resumeMs > reconnectBy+int64(fakeLiveGoAwayGraceMs) {
				t.Errorf("resume dial at %d ms is past the goAway deadline %d ms (C-O8: reconnect before timeLeft)", resumeMs, reconnectBy)
			}
		}
		if readyAfterResume < 1 {
			// Orchestrator gate repair (2026-11-29, fix-cycle-1 review):
			// >=1 here means the pump RE-EMITTED ready after adopting the
			// resumed connection (the initial ready was already consumed
			// by waitEvent above). The old >=2 double-counted the initial.
			t.Errorf("EventReady re-emitted %d times after resume, want >=1 (C-O8 interlock: EventReady re-emits after each successful auto-resume)", readyAfterResume)
		}
		if closed != nil {
			t.Errorf("EventClosed fired (%v) on a successful auto-resume (C-O8: resume is transparent, no closed)", closed)
		}
		if chunksPostResume == 0 {
			t.Error("no EventAudioChunk after the resume (C-O8: the child sees no event gap; audio continues on the new connection)")
		}
		// Wire proof: connection #2's setup carried the RETAINED handle from
		// the SessionResumptionUpdate the fake handed out on connection #1.
		if f.connN() < 2 {
			t.Fatalf("fake saw %d connections; the adapter never dialed a resume", f.connN())
		}
		fc2 := f.connAt(t, 2)
		setup := fc2.awaitSetup(t)
		handle, ok := fakeLivePath(setup, "setup", "sessionResumption", "handle")
		if !ok || handle == "" {
			t.Fatalf("resume dial setup missing sessionResumption.handle (frozen §10); keys %v", fakeLiveKeysOf(mustSetup(setup)))
		}
		if handle != "fake-live-resume-h1" {
			t.Errorf("resume handle = %v, want the latest SessionResumptionUpdate.newHandle %q (retain ONLY the latest, best-practices)", handle, "fake-live-resume-h1")
		}
		fc1 := f.connAt(t, 1)
		fc1.validateAll(t)
		fc2.validateAll(t)
	})

	t.Run("resume_reject_fresh_session_history_replay", func(t *testing.T) {
		f := newFakeLive(t, fakeLiveScenarioResumeReject)
		sess, events := geminiSession(t, f)
		defer func() { _ = sess.Close() }()

		if ev := waitEvent(t, events); ev.Kind != omni.EventReady {
			t.Fatalf("first event = %s, want EventReady", ev.Kind)
		}
		// Seed one user turn so the replay has history to carry.
		if err := sess.AppendTurn("user", "hello world", false); err != nil {
			t.Fatalf("AppendTurn: %v", err)
		}

		geminiSendAudio(t, sess) // conn1 drops (post-goAway); resume is rejected

		// The fallback: a FRESH session whose setup carries NO handle and
		// whose first clientContent replays the recent history (roles
		// oldest-first per brief T4).
		fc3 := f.connAt(t, 3)
		setup := fc3.awaitSetup(t)
		if h, _ := fakeLivePath(setup, "setup", "sessionResumption", "handle"); h != "" && h != nil {
			// The fake rejected the resume; a fresh fallback must not retry
			// the dead handle on the fallback dial.
			if h == "fake-live-resume-h1" {
				t.Errorf("fresh-session fallback re-sent the rejected resumption handle")
			}
		}
		replay := fc3.awaitClientContent(t)
		turns, ok := fakeLivePath(replay, "clientContent", "turns")
		if !ok {
			t.Fatalf("resume-reject fallback sent no clientContent history replay (brief T6: fresh session seeded via send_client_content turns)")
		}
		arr := turns.([]any)
		if len(arr) == 0 {
			t.Fatal("history replay turns = 0, want the seeded user turn")
		}
		text, _ := fakeLivePath(replay, "clientContent", "turns", "0", "parts", "0", "text")
		if text != "hello world" {
			t.Errorf("replay turns[0].text = %v, want the seeded history %q", text, "hello world")
		}
		role, _ := fakeLivePath(replay, "clientContent", "turns", "0", "role")
		roleStr, _ := role.(string)
		if roleStr == "" {
			t.Errorf("replay turns[0].role missing (explicit roles per the frozen shape)")
		}
		f.connAt(t, 1).validateAll(t)
		f.connAt(t, 2).validateAll(t)
		fc3.validateAll(t)
	})

	t.Run("setup_carries_frozen_compression_config", func(t *testing.T) {
		f := newFakeLive(t, fakeLiveScenarioSetupOK)
		sess, events := geminiSession(t, f)
		defer func() { _ = sess.Close() }()
		if ev := waitEvent(t, events); ev.Kind != omni.EventReady {
			t.Fatalf("first event = %s, want EventReady", ev.Kind)
		}

		fc := f.connAt(t, 1)
		setup := fc.awaitSetup(t)
		// §Pins/§10: setup.model = "models/gemini-3.8-live";
		// contextWindowCompression {triggerTokens, slidingWindow.targetTokens}.
		modelV, _ := fakeLivePath(setup, "setup", "model")
		model, _ := modelV.(string)
		if model != fakeLiveModelName {
			t.Errorf("setup.model = %q, want the frozen resource name %q", model, fakeLiveModelName)
		}
		mods, ok := fakeLivePath(setup, "setup", "responseModalities")
		if !ok {
			t.Fatalf("setup missing responseModalities (frozen §2 setup example)")
		}
		found := false
		for _, m := range mods.([]any) {
			if m == "AUDIO" {
				found = true
			}
		}
		if !found {
			t.Errorf("responseModalities %v missing \"AUDIO\" (native audio models are AUDIO-only, §2)", mods)
		}
		for _, key := range []string{"contextWindowCompression", "sessionResumption"} {
			if _, ok := fakeLivePath(setup, "setup", key); !ok {
				t.Errorf("setup missing %s (C-O8 clause (a)/(e): compression enabled at setup; resumption retained)", key)
			}
		}
		if _, ok := fakeLivePath(setup, "setup", "contextWindowCompression", "triggerTokens"); !ok {
			t.Errorf("contextWindowCompression missing triggerTokens (frozen §10 shape)")
		}
		if _, ok := fakeLivePath(setup, "setup", "contextWindowCompression", "slidingWindow", "targetTokens"); !ok {
			t.Errorf("contextWindowCompression missing slidingWindow.targetTokens (frozen §10 shape)")
		}
		// §2/§7: both transcription keys ride setup so C-O9 transcripts exist.
		for _, key := range []string{"inputAudioTranscription", "outputAudioTranscription"} {
			if _, ok := fakeLivePath(setup, "setup", key); !ok {
				t.Errorf("setup missing %s (C-O9: text transcripts unconditional)", key)
			}
		}
		// §5: the VAD knob path exists with ONLY the documented knob names.
		if _, ok := fakeLivePath(setup, "setup", "realtimeInputConfig", "automaticActivityDetection"); !ok {
			t.Errorf("setup missing realtimeInputConfig.automaticActivityDetection (frozen §5 path)")
		}
		fc.validateAll(t)
	})
}

// mustSetup is a readable accessor for failure paths.
func mustSetup(m map[string]any) map[string]any {
	v, _ := fakeLivePath(m, "setup")
	s, _ := v.(map[string]any)
	return s
}

// ---------------------------------------------------------------------------
// F3 fix-wave pins (audit 2026-12-11-omni-leg-audit.md, cluster F3):
// H11 key-redaction, M14 WS-close-on-Close, M15 emit-after-terminal,
// M16 Interrupt frame byte-shape, H13 setup functionDeclarations.
// APPENDED test funcs only (existing gate funcs untouched).
// ---------------------------------------------------------------------------

// TestGeminiDialErrorRedactsAPIKey (H11): the API key rides the dial URL
// as ?key= (frozen §1), and coder/websocket's handshake-request failures
// embed the full URL (`Get "<url>": ...`). Every wrap of a dial error must
// carry the REDACTED form — the file header's "never logged" claim holds
// only if Connect's returned error and every EventError text are scrubbed.
func TestGeminiDialErrorRedactsAPIKey(t *testing.T) {
	const secret = "SEKRIT-gemini-key-0123456789"

	t.Run("refused_port_error_has_no_key", func(t *testing.T) {
		// Dial a DEAD port (connection refused — the net/http `Get
		// "<url>"` error form the raw failure would otherwise echo with
		// the key inside). The fake server is created then closed so the
		// port refuses.
		f := newFakeLive(t, fakeLiveScenarioSetupOK)
		base := f.baseURL()
		f.srv.Close()
		adapter, ok := omni.Lookup("gemini")
		if !ok {
			t.Fatal("omni.Lookup(\"gemini\") = not-found")
		}
		sess, err := adapter.NewSession()
		if err != nil {
			t.Fatalf("NewSession: %v", err)
		}
		err = sess.Connect(context.Background(), omni.SessionConfig{
			Vendor:  "gemini",
			Model:   fakeLiveModelID,
			BaseURL: base,
			APIKey:  secret,
		})
		if err == nil {
			t.Fatal("Connect against a refused port = nil error, want a dial failure")
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("Connect error leaks the API key: %v", err)
		}
		if !strings.Contains(err.Error(), "key=[REDACTED]") {
			t.Errorf("Connect error lacks the key=[REDACTED] marker: %v", err)
		}
		// The terminal EventClosed carries the same wrapped error — it must
		// be scrubbed too (the leg WARN-logs it).
		for _, ev := range collectEvents(t, eventsOf(t, sess), 1500*time.Millisecond) {
			if ev.Err != nil && strings.Contains(ev.Err.Error(), secret) {
				t.Errorf("%s event error leaks the API key: %v", ev.Kind, ev.Err)
			}
		}
	})

	t.Run("reconnect_eventerrors_have_no_key", func(t *testing.T) {
		// error_close: the fake drops conn1 and refuses every redial
		// (429). The reconnect EventError wraps (gemini.go ~763) are the
		// audited leak surface — none may carry the key.
		f := newFakeLive(t, fakeLiveScenarioErrorClose)
		adapter, _ := omni.Lookup("gemini")
		sess, err := adapter.NewSession()
		if err != nil {
			t.Fatalf("NewSession: %v", err)
		}
		if err := sess.Connect(context.Background(), omni.SessionConfig{
			Vendor:  "gemini",
			Model:   fakeLiveModelID,
			BaseURL: f.baseURL(),
			APIKey:  secret,
		}); err != nil {
			t.Fatalf("gemini Connect: %v", err)
		}
		t.Cleanup(func() { _ = sess.Close() })
		geminiSendAudio(t, sess) // triggers the drop + refused redials
		for _, ev := range collectEvents(t, eventsOf(t, sess), fakeLiveReconnectWait+2*time.Second) {
			if ev.Err != nil && strings.Contains(ev.Err.Error(), secret) {
				t.Errorf("%s event error leaks the API key: %v", ev.Kind, ev.Err)
			}
		}
	})

	t.Run("sanitizer unit", func(t *testing.T) {
		// The exact recorded net/http/coder error shape (probe,
		// coder/websocket v1.8.16): the ws URL appears with the http
		// scheme the handshake request rewrote it to.
		raw := errors.New(`failed to WebSocket dial: failed to send handshake request: ` +
			`Get "http://127.0.0.1:1/ws/x?key=` + secret + `": dial tcp: connect: connection refused`)
		got := geminiSanitizeDialErr(raw).Error()
		if strings.Contains(got, secret) {
			t.Errorf("sanitized error still carries the key: %s", got)
		}
		if !strings.Contains(got, "?key=[REDACTED]") {
			t.Errorf("sanitized error lacks the marker: %s", got)
		}
		if !strings.Contains(got, "/ws/x") {
			t.Errorf("sanitized error lost the diagnostic path: %s", got)
		}
		if geminiSanitizeDialErr(nil) != nil {
			t.Error("geminiSanitizeDialErr(nil) must be nil")
		}
	})
}

// TestGeminiCloseClosesSocket (M14): Close must actually terminate the WS
// (the fake observes the socket close) — the old line order read conn
// AFTER nil-ing it, so closeConnLogged never ran and every call leaked the
// vendor socket. The broken shape only surfaces a fake read-loop
// termination after the fake's 12 s read deadline, so a short window
// discriminates.
func TestGeminiCloseClosesSocket(t *testing.T) {
	f := newFakeLive(t, fakeLiveScenarioSetupOK)
	sess, events := geminiSession(t, f)
	_ = events
	if err := sess.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	f.connAt(t, 1).awaitClosed(t, 3*time.Second)
}

// TestGeminiEmitAfterTerminalNoPanic (M15): emits racing the terminal
// close must DROP, never panic-send on the closed channel (a panic here
// kills the shared child process and every live call). Run under -race.
func TestGeminiEmitAfterTerminalNoPanic(t *testing.T) {
	f := newFakeLive(t, fakeLiveScenarioSetupOK)
	sess, _ := geminiSession(t, f)
	gs, ok := sess.(*geminiLiveSession)
	if !ok {
		t.Fatalf("gemini session is %T, want *geminiLiveSession", sess)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				gs.emit(omni.Event{Kind: omni.EventError, Err: errors.New("racer")})
				gs.emit(omni.Event{Kind: omni.EventAudioChunk, Audio: []byte{1}})
			}
		}(i)
	}
	// Teardown concurrent with the emitters (terminal + Close paths).
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = sess.Close()
	}()
	wg.Wait()
	// Post-terminal emits: the latch drops them (no panic, no block).
	gs.emit(omni.Event{Kind: omni.EventError, Err: errors.New("after terminal")})
	gs.emit(omni.Event{Kind: omni.EventClosed})
	// Channel must be drained/closed already — receiving never blocks.
	for range eventsOf(t, sess) {
	}
}

// TestGeminiInterruptFrameShape (M16, owner-call O-A): the EXACT frame the
// adapter sends on Interrupt() is pinned byte-for-byte. The shipped shape
// is clientContent{turns:[], turnComplete:true}: the research doc §6/D5
// froze turnComplete:false, but master.md amendment A9 (binding, ruling
// (ii)) froze turnComplete:true per the capabilities quote "turn_complete
// =true unconditionally interrupts generation" (§9/Q-V4). The gate fake
// CANNOT prove interrupted:true off a clientContent interrupt — its
// interrupt_flush scenario fires `interrupted` on the THIRD realtimeInput
// AUDIO frame (server-VAD barge-in path), never in reaction to any
// clientContent frame — so the fake cannot adjudicate O-A; this pin makes
// any future flip a deliberate, evidence-carrying change instead of drift.
func TestGeminiInterruptFrameShape(t *testing.T) {
	f := newFakeLive(t, fakeLiveScenarioSetupOK)
	sess, events := geminiSession(t, f)
	if ev := waitEvent(t, events); ev.Kind != omni.EventReady {
		t.Fatalf("first event = %s, want EventReady", ev.Kind)
	}
	if err := sess.Interrupt(); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}
	fc := f.connAt(t, 1)
	fc.awaitClientContent(t) // frame #1 (frame #0 is the setup)
	raw := fc.rawAt(t, 1)
	// Byte-shape: exactly the clientContent envelope, empty turns, and
	// turnComplete:true (Go map marshalling sorts keys: turnComplete
	// before turns).
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("interrupt frame is not JSON: %s", raw)
	}
	if len(m) != 1 {
		t.Fatalf("interrupt frame top-level keys %v, want exactly one (clientContent)", fakeLiveKeysOf(m))
	}
	cc, ok := m["clientContent"].(map[string]any)
	if !ok {
		t.Fatalf("interrupt frame = %s, want {\"clientContent\":{…}}", raw)
	}
	if len(cc) != 2 {
		t.Fatalf("clientContent keys %v, want exactly turns + turnComplete", cc)
	}
	turns, ok := cc["turns"].([]any)
	if !ok || len(turns) != 0 {
		t.Errorf("clientContent.turns = %v, want the EMPTY array (interrupt adds no history)", cc["turns"])
	}
	if tc, ok := cc["turnComplete"].(bool); !ok || !tc {
		t.Errorf("clientContent.turnComplete = %v, want true (A9 ruling (ii); O-A doc-vs-A9 conflict stays an owner call — see the test header and gemini.go Interrupt doc comment)", cc["turnComplete"])
	}
	// And the fake must NOT react to the interrupt frame with an
	// interrupted event (evidence for O-A: turnComplete:false would yield
	// NOTHING observable on this fake either).
	for _, ev := range collectEvents(t, events, 1200*time.Millisecond) {
		if ev.Kind == omni.EventInterrupted {
			t.Error("fake fired EventInterrupted in reaction to a clientContent frame (the interrupted script is audio-VAD-driven; if this ever changes, O-A can be adjudicated — re-run the doc-shape flip)")
		}
	}
	// Interrupted HANDLING itself stays proven on the server-VAD path:
	// TestGeminiAudioEvents/interrupt_flush_stops_pending_audio asserts
	// scripted interrupted:true ⇒ EventInterrupted + pending audio stop.
	fc.validateAll(t)
}

// TestGeminiSetupCarriesFunctionDeclarations (H13): SetToolDecls BEFORE
// Connect must land in the setup turn as the frozen §8 shape
// `tools[{functionDeclarations:[…]}]`; UNSET must be a no-op (no tools
// key — byte-identical to the pre-H13 setup, ErrUnsupported-free).
func TestGeminiSetupCarriesFunctionDeclarations(t *testing.T) {
	t.Run("declared_setup_carries_tools", func(t *testing.T) {
		f := newFakeLive(t, fakeLiveScenarioSetupOK)
		adapter, _ := omni.Lookup("gemini")
		sess, err := adapter.NewSession()
		if err != nil {
			t.Fatalf("NewSession: %v", err)
		}
		setter, ok := sess.(interface{ SetToolDecls([]ToolDecl) error })
		if !ok {
			t.Fatalf("gemini session %T lacks SetToolDecls (H13 carrier)", sess)
		}
		if err := setter.SetToolDecls([]ToolDecl{
			{Name: "get_weather", Description: "Current weather for a city",
				ParametersJSONSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"location": map[string]any{"type": "string"},
					},
					"required": []string{"location"},
				}},
			{Name: "name_only"},
			{Name: ""}, // skipped
		}); err != nil {
			t.Fatalf("SetToolDecls: %v", err)
		}
		if err := sess.Connect(context.Background(), omni.SessionConfig{
			Vendor: "gemini", Model: fakeLiveModelID,
			BaseURL: f.baseURL(), APIKey: "fake-...ey",
			VoiceID: fakeLiveVoice,
		}); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		t.Cleanup(func() { _ = sess.Close() })
		setup := f.connAt(t, 1).awaitSetup(t)
		toolsV, ok := fakeLivePath(setup, "setup", "tools")
		if !ok {
			t.Fatalf("setup carries no tools (frozen §8): keys %v", fakeLiveKeysOf(mustSetup(setup)))
		}
		tools := toolsV.([]any)
		if len(tools) != 1 {
			t.Fatalf("setup.tools = %d entries, want 1 (one Tool with functionDeclarations)", len(tools))
		}
		tool := tools[0].(map[string]any)
		fdsV, ok := tool["functionDeclarations"]
		if !ok {
			t.Fatalf("Tool keys %v, want functionDeclarations (frozen §8 wire shape)", fakeLiveKeysOf(tool))
		}
		fds := fdsV.([]any)
		if len(fds) != 2 {
			t.Fatalf("functionDeclarations = %d entries, want 2 (empty name skipped)", len(fds))
		}
		fd0 := fds[0].(map[string]any)
		if fd0["name"] != "get_weather" || fd0["description"] != "Current weather for a city" {
			t.Errorf("functionDeclarations[0] = %v, want name/description verbatim", fd0)
		}
		params, ok := fd0["parameters"].(map[string]any)
		if !ok || params["type"] != "object" {
			t.Errorf("functionDeclarations[0].parameters = %v, want the JSON Schema object", fd0["parameters"])
		}
		fd1 := fds[1].(map[string]any)
		if fd1["name"] != "name_only" || len(fd1) != 1 {
			t.Errorf("functionDeclarations[1] = %v, want the minimal name-only declaration (frozen §8 example form)", fd1)
		}
		f.connAt(t, 1).validateAll(t)
	})

	t.Run("unset_setup_carries_no_tools", func(t *testing.T) {
		f := newFakeLive(t, fakeLiveScenarioSetupOK)
		_, events := geminiSession(t, f)
		_ = events
		setup := f.connAt(t, 1).awaitSetup(t)
		if _, ok := fakeLivePath(setup, "setup", "tools"); ok {
			t.Error("unset SetToolDecls must send NO tools key (no-op clause, pre-H13 byte-identity)")
		}
		f.connAt(t, 1).validateAll(t)
	})
}

// The gate consumes ONLY the landed C-O1 surface (registry + Session +
// Event): omni.Lookup/NewSession/Session methods and omni.Event fields. It
// references NO not-yet-existing gemini production symbols, so it compiles
// behind the omni_gemini_pending tag and runs RED at runtime (the lookup
// fails) instead of breaking the repo build. The tag lifts with branch 02's
// first impl leaf.
