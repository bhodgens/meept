package providers

// Qwen-Omni (DashScope realtime) adapter GATE tests (tree leaf 05/00T,
// tasks T1-T5; plan docs/plans/20261128-voice-omni-leg). TESTS ONLY: no
// production qwen adapter exists yet — these tests are RED on the missing
// implementation (omni.Lookup("qwen") = not-found) and turn GREEN when
// branch 05 lands, with zero edits here. Do NOT edit these tests to make an
// implementation pass; the implementation must match the gate.
//
// PLACEMENT (amendment A2): the adapter home is internal/voicechild/
// providers (child-side), registered into the C-O1 omni registry under the
// frozen name "qwen" (C-O2 omni_vendor value per the wire doc §12 pin
// table).
//
// A9 DEGRADATION CLAUSES (binding): (1) AppendTurn/paraphrase on qwen =
// omni.ErrUnsupported — Q-O2 NO: conversation.item.create has NO
// text-message form (documented ONLY for function_call_output and
// mcp_approval_response); T4 asserts the ErrUnsupported CONTRACT, never a
// wire frame. (2) go_away / tool_call_cancelled are Gemini-only semantics —
// nothing in fakedashscope_test.go emits them, and these tests never wait
// for them.
//
// Assertion discipline: events are asserted in C-O1 semantic kinds only
// (master.md C-O1); DashScope raw names appear exclusively inside the fake
// fixture. Every wait is a channel receive (no sleeps-as-sync). Naming:
// TestQwen* + fakeDS* only (branch 02 shares this package).

import (
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voice/omni"
)

// ---------------------------------------------------------------------------
// Seam probing: identical shape to the gemini gate (eventsOf/waitEvent/
// collectEvents) — qwenEventSource is the event-delivery seam the branch
// briefs expose via `Events() <-chan omni.Event`.
// ---------------------------------------------------------------------------

type qwenEventSource interface {
	Events() <-chan omni.Event
}

func qwenEventsOf(t *testing.T, s omni.Session) <-chan omni.Event {
	t.Helper()
	src, ok := s.(qwenEventSource)
	if !ok {
		t.Fatalf("qwen session %T does not expose the gate event surface Events() <-chan omni.Event (leaf 05/01 contract: the event stream is the adapter's delivery mechanism)", s)
	}
	ch := src.Events()
	if ch == nil {
		t.Fatalf("Events() returned a nil channel — the brief pins a drainable event stream")
	}
	return ch
}

func qwenWaitEvent(t *testing.T, events <-chan omni.Event) omni.Event {
	t.Helper()
	select {
	case ev, ok := <-events:
		if !ok {
			t.Fatalf("event channel closed while waiting for an event")
		}
		return ev
	case <-time.After(fakeDSEventWait):
		t.Fatalf("no event within %s (sync is channel-driven; a timeout here is a delivery defect, not a fixture defect)", fakeDSEventWait)
		return omni.Event{}
	}
}

func qwenCollectEvents(t *testing.T, events <-chan omni.Event, within time.Duration) []omni.Event {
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
			t.Fatalf("event stream did not close within %s after %d events", within, len(got))
			return got
		}
	}
}

// qwenSession builds a connected qwen session over the fake scenario.
// RED today: omni.Lookup("qwen") is not-found until leaf 05/01 registers
// the adapter (and init() runs on import).
func qwenSession(t *testing.T, f *fakeDSServer) (omni.Session, <-chan omni.Event) {
	t.Helper()
	adapter, ok := omni.Lookup("qwen")
	if !ok {
		t.Fatal("RED (T2): omni.Lookup(\"qwen\") = not-found — the qwen adapter is not implemented/registered yet (leaf 05/01)")
	}
	sess, err := adapter.NewSession()
	if err != nil {
		t.Fatalf("qwen NewSession: %v", err)
	}
	cfg := omni.SessionConfig{
		Vendor:  "qwen",
		Model:   fakeDSModelID,
		BaseURL: f.baseURL(),
		APIKey:  "fake-dashscope-gate-key",
		VoiceID: fakeDSVoice,
	}
	if err := sess.Connect(t.Context(), cfg); err != nil {
		t.Fatalf("qwen Connect: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess, qwenEventsOf(t, sess)
}

// qwenAudioChunk is one 640-byte s16le chunk (C-O6 child framing; passes the
// wire unchanged — §3 C-O6 check) with deterministic content.
func qwenAudioChunk() []byte { return fakeDSTone(640) }

func qwenSendAudio(t *testing.T, s omni.Session) {
	t.Helper()
	if err := s.SendAudio(qwenAudioChunk()); err != nil {
		t.Fatalf("SendAudio: %v", err)
	}
}

// ---------------------------------------------------------------------------
// T2 — Lifecycle: Connect reaches EventReady on session.updated; error
// (abrupt drop) ⇒ EventError wrapped; Close idempotent; reconnect budget
// exhausted ⇒ EventClosed.
// ---------------------------------------------------------------------------

func TestQwenLifecycle(t *testing.T) {
	t.Run("ready_on_session_updated", func(t *testing.T) {
		f := newFakeDashScope(t, fakeDSScenarioSetupOK)
		sess, events := qwenSession(t, f)

		ev := qwenWaitEvent(t, events)
		if ev.Kind != omni.EventReady {
			t.Fatalf("first event = %s, want EventReady (C-O1 mapping: ready emits on session.updated, never on session.created)", ev.Kind)
		}
		if ev.Err != nil {
			t.Errorf("EventReady carried an error: %v", ev.Err)
		}
		// Q-O3 pin: NegotiatedOutputRate is a FACT set after Connect — the
		// frozen 24000 Hz, never a shared Gemini constant (§4: "NOT assumed
		// from Gemini").
		if got := sess.NegotiatedOutputRate(); got != fakeDSOutRate {
			t.Errorf("NegotiatedOutputRate() = %d, want the frozen %d Hz (Q-O3)", got, fakeDSOutRate)
		}
		fc := f.connAt(t, 1)
		f.validateHandshake(t, fc)
		// The adapter must gate input on session.updated (§2: "Send input
		// only after receiving session.updated confirmation") — session.update
		// must have arrived before any input_audio_buffer.append.
		fc.awaitUpdate(t)
		fc.validateAll(t)
	})

	t.Run("drop_on_update_then_budget_exhausts_to_closed", func(t *testing.T) {
		f := newFakeDashScope(t, fakeDSScenarioErrorClose)
		sess, events := qwenSession(t, f)

		qwenSendAudio(t, sess) // the adapter's session.update is already in; input triggers nothing extra — the fake dropped at session.update

		// The dropped session must surface EventError with the cause wrapped
		// in Err, then — once the bounded reconnect budget exhausts (§9: no
		// vendor resume exists; reconnect-by-rebuild still is BOUNDED) —
		// EventClosed. No EventGoAway may EVER fire (A9: qwen has no goAway
		// semantics; §9 gap).
		sawErr, sawClosed := false, false
		for _, ev := range qwenCollectEvents(t, events, fakeDSReconnectWait+2*time.Second) {
			switch ev.Kind {
			case omni.EventError:
				sawErr = true
				if ev.Err == nil {
					t.Errorf("EventError carried a nil Err (brief T2: wrapped cause in the Err field)")
				}
			case omni.EventClosed:
				sawClosed = true
			case omni.EventReady:
				t.Errorf("unexpected EventReady after the server refuses every redial (refuseDialsAfter=1)")
			case omni.EventGoAway:
				t.Errorf("EventGoAway fired on a QWEN session — A9/§9: qwen has NO go-away semantics (Gemini-only; never emit, never wait)")
			}
			if sawClosed {
				break
			}
		}
		if !sawErr {
			t.Errorf("no EventError before EventClosed (brief T2: error event ⇒ EventError wrapped)")
		}
		if !sawClosed {
			t.Errorf("reconnect budget exhausted without EventClosed (brief T2: bounded reconnect, then EventClosed)")
		}
		f.connAt(t, 1).validateAll(t)
	})

	t.Run("close_idempotent", func(t *testing.T) {
		f := newFakeDashScope(t, fakeDSScenarioSetupOK)
		sess, events := qwenSession(t, f)

		if err := sess.Close(); err != nil {
			t.Fatalf("first Close: %v", err)
		}
		if err := sess.Close(); err != nil {
			t.Fatalf("second Close must be a no-op (brief T2: Close idempotent), got %v", err)
		}
		// Terminal: after Close the event channel closes (drained) — no
		// event may arrive after the close marker.
		for _, ev := range qwenCollectEvents(t, events, 3*time.Second) {
			if ev.Kind == omni.EventError {
				t.Errorf("Close teardown surfaced EventError %v (teardown errors never fail the call)", ev.Err)
			}
		}
	})
}

// ---------------------------------------------------------------------------
// T3 — Audio + events: SendAudio arrives as the frozen
// input_audio_buffer.append; out-audio ⇒ EventAudioChunk at the frozen
// 24 kHz; scripted VAD ⇒ pinned C-O1 ORDER turn_start, interim_transcript,
// turn_final; barge-in ⇒ EventInterrupted EXACTLY once + pending output
// stops + exactly one response.cancel on the wire.
// ---------------------------------------------------------------------------

func TestQwenAudioEvents(t *testing.T) {
	t.Run("send_audio_frozen_append_shape", func(t *testing.T) {
		f := newFakeDashScope(t, fakeDSScenarioAudioOut)
		sess, events := qwenSession(t, f)

		if ev := qwenWaitEvent(t, events); ev.Kind != omni.EventReady {
			t.Fatalf("first event = %s, want EventReady", ev.Kind)
		}
		qwenSendAudio(t, sess)

		chunks := 0
		for _, ev := range qwenCollectEvents(t, events, 3*time.Second) {
			switch ev.Kind {
			case omni.EventAudioChunk:
				chunks++
				if len(ev.Audio) == 0 {
					t.Errorf("EventAudioChunk #%d carries an EMPTY Audio chunk (Q-O3: decoded base64 PCM, never empty)", chunks)
				}
			case omni.EventInterrupted:
				t.Errorf("audio_out_stream scenario must not interrupt")
			case omni.EventGoAway:
				t.Errorf("EventGoAway on qwen (A9 gap — never emitted)")
			}
		}
		if chunks < 3 {
			t.Errorf("got %d EventAudioChunk, want >=3 scripted chunks", chunks)
		}
		// Parity: SendAudio must arrive as EXACTLY the frozen append shape:
		// type + base64 audio (§3: "audio string(required) The Base64-encoded
		// audio data").
		fc := f.connAt(t, 1)
		m := fc.awaitAppend(t)
		audio, ok := fakeDSPath(m, "audio")
		if !ok {
			t.Fatalf("SendAudio reached the fake as %v; want input_audio_buffer.append.audio (frozen §3 shape)", fakeDSKeysOf(m))
		}
		s, _ := audio.(string)
		if s == "" {
			t.Errorf("input_audio_buffer.append.audio is empty — raw PCM must never ride as an empty/base64-less field")
		}
		fc.validateAll(t)
	})

	t.Run("vad_turn_pinned_event_order", func(t *testing.T) {
		f := newFakeDashScope(t, fakeDSScenarioVADTurn)
		sess, events := qwenSession(t, f)

		if ev := qwenWaitEvent(t, events); ev.Kind != omni.EventReady {
			t.Fatalf("first event = %s, want EventReady", ev.Kind)
		}
		qwenSendAudio(t, sess) // the fake scripts the VAD turn on append seq 1

		// Pinned C-O1 order (brief T3; wire doc §11 mapping):
		// turn_start (speech_started), interim_transcript (transcription
		// delta, Final=false), turn_final (transcription completed, Final=true).
		var (
			sawTurnStart bool
			sawInterim   bool
			haveFinal    bool
		)
		for _, ev := range qwenCollectEvents(t, events, 3*time.Second) {
			switch ev.Kind {
			case omni.EventTurnStart:
				if sawInterim || haveFinal {
					t.Fatalf("event order violated: turn_start after interim/final (%s)", qwenOrderSoFar(sawTurnStart, sawInterim, haveFinal))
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
				// §7: preview = text (confirmed) + stash (draft).
				if ev.Text != "how is the weather in Beijing" {
					t.Errorf("EventInterimTranscript Text = %q, want text+stash concatenated %q", ev.Text, "how is the weather in Beijing")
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
				if ev.Text != fakeDSUserText {
					t.Errorf("EventTurnFinal Text = %q, want the fake's scripted final %q", ev.Text, fakeDSUserText)
				}
				haveFinal = true
			}
			if haveFinal {
				break
			}
		}
		if !sawTurnStart {
			t.Error("scripted input_audio_buffer.speech_started did not produce EventTurnStart (§11 mapping)")
		}
		if !sawInterim {
			t.Error("scripted conversation.item.input_audio_transcription.delta did not produce EventInterimTranscript (§11 mapping)")
		}
		if !haveFinal {
			t.Error("scripted conversation.item.input_audio_transcription.completed did not produce EventTurnFinal (§11 mapping)")
		}
		f.connAt(t, 1).validateAll(t)
	})

	t.Run("assistant_transcript_and_rate_from_audio_out", func(t *testing.T) {
		f := newFakeDashScope(t, fakeDSScenarioAudioOut)
		sess, events := qwenSession(t, f)

		if ev := qwenWaitEvent(t, events); ev.Kind != omni.EventReady {
			t.Fatalf("first event = %s, want EventReady", ev.Kind)
		}
		if got := sess.NegotiatedOutputRate(); got != fakeDSOutRate {
			t.Fatalf("NegotiatedOutputRate() = %d, want the frozen Q-O3 %d Hz", got, fakeDSOutRate)
		}
		qwenSendAudio(t, sess)
		sawAssistant, sawAssistantFinal := false, false
		for _, ev := range qwenCollectEvents(t, events, 3*time.Second) {
			switch ev.Kind {
			case omni.EventAssistantTranscript:
				if ev.Role != "assistant" {
					t.Errorf("EventAssistantTranscript Role = %q, want \"assistant\"", ev.Role)
				}
				if sawAssistantFinal {
					t.Fatalf("EventAssistantTranscript order violated: a segment arrived after the Final=true one (§7: done closes the transcript)")
				}
				if ev.Final {
					if ev.Text != "The weather in Beijing is 4 degrees." {
						t.Errorf("final EventAssistantTranscript Text = %q, want the scripted full transcript", ev.Text)
					}
					sawAssistantFinal = true
				} else if ev.Text != "The" {
					t.Errorf("partial EventAssistantTranscript Text = %q, want the scripted delta %q", ev.Text, "The")
				}
				sawAssistant = true
			}
		}
		// §11 mapping: response.audio_transcript.delta (Final=false) /
		// .done (Final=true) ⇒ EventAssistantTranscript.
		if !sawAssistant || !sawAssistantFinal {
			t.Errorf("assistant transcript events incomplete: saw=%v final=%v (the scripted response.audio_transcript.delta/.done must map onto EventAssistantTranscript per §11)", sawAssistant, sawAssistantFinal)
		}
		f.connAt(t, 1).validateAll(t)
	})

	t.Run("interrupt_flush_once_and_stop_pending", func(t *testing.T) {
		f := newFakeDashScope(t, fakeDSScenarioInterruptFlush)
		sess, events := qwenSession(t, f)

		if ev := qwenWaitEvent(t, events); ev.Kind != omni.EventReady {
			t.Fatalf("first event = %s, want EventReady", ev.Kind)
		}
		// Feed two chunks (response activates, two audio deltas scripted),
		// then the third triggers the barge-in speech_started.
		qwenSendAudio(t, sess)
		qwenSendAudio(t, sess)

		var (
			interrupted bool
			audioAfter  int
		)
		for _, ev := range qwenCollectEvents(t, events, 3*time.Second) {
			switch ev.Kind {
			case omni.EventAudioChunk:
				if interrupted {
					audioAfter++
				}
			case omni.EventInterrupted:
				if interrupted {
					t.Fatalf("EventInterrupted fired more than once per barge-in (§6 recipe: one interrupt per barge-in)")
				}
				interrupted = true
			case omni.EventGoAway, omni.EventToolCallCancelled:
				t.Errorf("%s fired on qwen (A9: Gemini-only semantics — never emit, never wait)", ev.Kind)
			}
			// Stop after the interrupt proved terminal: the fake sends NO
			// further audio post-barge-in, so the drain must close the
			// stream with zero post-interrupt chunks.
			if interrupted {
				break
			}
		}
		if !interrupted {
			t.Fatal("scripted speech_started-during-active-response did not produce EventInterrupted (§6 adapter recipe)")
		}
		if audioAfter != 0 {
			t.Errorf("audio chunks after EventInterrupted = %d, want 0 (pending output must STOP on barge-in; the fake scripts none)", audioAfter)
		}
		// Wire proof: the adapter sent EXACTLY ONE response.cancel (§6
		// recipe: flush, send response.cancel, emit interrupted). The
		// await closes the scheduler race the count read otherwise loses
		// (orchestrator gate delta 2026-11-29, leaf 05/01 review — the
		// adapter must NOT sleep for test visibility).
		f.connAt(t, 1).awaitCancel(t)
		if n := f.connAt(t, 1).cancelCount(); n != 1 {
			t.Errorf("response.cancel count = %d, want exactly 1 per barge-in", n)
		}
		f.connAt(t, 1).validateAll(t)
	})
}

// qwenOrderSoFar is a tiny order-violation helper (readable failure text).
func qwenOrderSoFar(turnStart, interim, final bool) string {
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
	return strings.Join(got, ",")
}

// ---------------------------------------------------------------------------
// T4 — AppendTurn + ToolCall. A9 binding: AppendTurn(paraphrase) on qwen =
// omni.ErrUnsupported (Q-O2 NO — conversation.item.create has NO text-message
// form). The ErrUnsupported contract is asserted, NEVER a wire frame. The
// vendor-native C-O7 tool round-trip IS asserted on the wire:
// function_call_arguments.delta/.done ⇒ one EventToolCall (id/name/args
// from .done's complete arguments); the result rides
// conversation.item.create(function_call_output) + response.create.
// ---------------------------------------------------------------------------

func TestQwenInjectionTools(t *testing.T) {
	t.Run("append_turn_unsupported_q_o2", func(t *testing.T) {
		f := newFakeDashScope(t, fakeDSScenarioSetupOK)
		sess, events := qwenSession(t, f)
		if ev := qwenWaitEvent(t, events); ev.Kind != omni.EventReady {
			t.Fatalf("first event = %s, want EventReady", ev.Kind)
		}

		if err := sess.AppendTurn("user", "hello world", false); err == nil {
			t.Fatal("AppendTurn on qwen returned nil; want omni.ErrUnsupported (Q-O2 NO: no documented text-message form of conversation.item.create — A9 degradation clause)")
		} else if !isQwenErrUnsupported(err) {
			t.Fatalf("AppendTurn error = %v, want (a wrap of) omni.ErrUnsupported", err)
		}
		// InjectText(paraphrase) is the same AppendTurn-shaped append — the
		// same degradation applies (C-O1: paraphrase = AppendTurn-shaped).
		if err := sess.InjectText("say hi to Sam", omni.InjectParaphrase); err == nil {
			t.Fatal("InjectText(paraphrase) on qwen returned nil; want omni.ErrUnsupported (Q-O2)")
		} else if !isQwenErrUnsupported(err) {
			t.Fatalf("InjectText(paraphrase) error = %v, want (a wrap of) omni.ErrUnsupported", err)
		}
		// Degradation means the session STAYS healthy: still connected, no
		// phantom turns, no client event reached the fake.
		fc := f.connAt(t, 1)
		_, _, _, msgs := fc.snapshot()
		for _, m := range msgs {
			if typ, _ := m["type"].(string); typ == "conversation.item.create" || typ == "response.create" {
				t.Errorf("degraded AppendTurn/InjectText sent a %s frame (the ErrUnsupported path must be local-only)", typ)
			}
		}
		fc.validateAll(t)
	})

	t.Run("tool_call_round_trip_frozen_shapes", func(t *testing.T) {
		f := newFakeDashScope(t, fakeDSScenarioFunctionCall)
		sess, events := qwenSession(t, f)
		if ev := qwenWaitEvent(t, events); ev.Kind != omni.EventReady {
			t.Fatalf("first event = %s, want EventReady", ev.Kind)
		}
		qwenSendAudio(t, sess) // the fake scripts delta+done on append seq 1

		var tool *omni.Event
		for _, ev := range qwenCollectEvents(t, events, 3*time.Second) {
			if ev.Kind == omni.EventToolCall {
				ev := ev
				tool = &ev
				break
			}
		}
		if tool == nil {
			t.Fatal("scripted response.function_call_arguments.delta/.done produced NO EventToolCall (C-O7 vendor-native route)")
		}
		// C-O1 EventToolCall contract: ID+Name+parsed Args.
		if tool.ID != fakeDSCallID {
			t.Errorf("EventToolCall ID = %q, want call_id %q", tool.ID, fakeDSCallID)
		}
		if tool.Name != fakeDSFuncName {
			t.Errorf("EventToolCall Name = %q, want name %q", tool.Name, fakeDSFuncName)
		}
		if string(tool.Args) != fakeDSFuncArgs {
			t.Errorf("EventToolCall Args = %s, want the COMPLETE .done arguments %s (§8: parse from done, not concatenated deltas)", tool.Args, fakeDSFuncArgs)
		}
		// The result round-trip: conversation.item.create
		// (function_call_output + call_id + output) then response.create
		// (§8 flow, verbatim order).
		fc := f.connAt(t, 1)
		item := fc.awaitItemCreate(t)
		if typ, _ := fakeDSPath(item, "item", "type"); typ != "function_call_output" {
			t.Errorf("item.type = %v, want \"function_call_output\" (frozen §8 shape)", typ)
		}
		if cid, _ := fakeDSPath(item, "item", "call_id"); cid != fakeDSCallID {
			t.Errorf("item.call_id = %v, want the tool call's %q", cid, fakeDSCallID)
		}
		if out, _ := fakeDSPath(item, "item", "output"); out == "" || out == nil {
			t.Errorf("item.output empty (frozen §8: \"Required only for function_call_output. The tool function execution result.\")")
		}
		fc.awaitResponseCreate(t)
		fc.validateAll(t)
	})
}

// isQwenErrUnsupported reports whether err is (or wraps) omni.ErrUnsupported.
func isQwenErrUnsupported(err error) bool {
	return err != nil && strings.Contains(err.Error(), omni.ErrUnsupported.Error())
}

// ---------------------------------------------------------------------------
// T5 — Registry name pin: the adapter registers under EXACTLY the frozen
// omni_vendor value "qwen" (C-O2 / wire doc §12 pin table).
// ---------------------------------------------------------------------------

func TestQwenRegistration(t *testing.T) {
	adapter, ok := omni.Lookup("qwen")
	if !ok {
		t.Fatal("RED (T5): omni.Lookup(\"qwen\") = not-found — init-time registration missing (C-O2 omni_vendor value \"qwen\")")
	}
	if adapter.Name() != "qwen" {
		t.Fatalf("adapter Name() = %q, want exactly \"qwen\" (C-O2 frozen omni_vendor)", adapter.Name())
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
// Leaf 05/03 — Voice-clone hook (Q-O1 verdict YES, master amendment A9).
// T1: SessionConfig.VoiceID (an enrolled qwen-omni-vc-* clone) rides the
// session.update voice VERBATIM. T2: the vendor's rejection of an
// unenrolled/target_model-mismatched id surfaces as EventError carrying the
// vendor code — LOUD degrade, never a silent revoice to the preset, and no
// EventReady (a rejected update never fakes ready; loud-degrade, brief T2).
// T3: the adapter-LOCAL qwenCloneCapability marker asserts true.
// APPENDED test funcs only (orchestrator addendum 1: appending test funcs is
// fixture-growth-adjacent and pre-approved; existing gate funcs untouched).
// ---------------------------------------------------------------------------

// fakeDSCloneVoice aliases the fake's scripted GOOD enrolled clone id
// (fakeDSEnrolledCloneVoice, §10 voice-name shape
// "qwen-omni-vc-<name>-voice-<ts>-<suffix>", the doc's own guanyu example
// form), as an operator would provision it via the C-O2 omni_voice config
// key. The fake's voice_rejected scenario accepts it (an enrollment the
// operator actually made) and rejects everything else non-preset.
const fakeDSCloneVoice = fakeDSEnrolledCloneVoice

// fakeDSCloneSession connects a qwen session with the given VoiceID over the
// given scenario (the gate's qwenSession helper pins VoiceID=fakeDSVoice; a
// clone leg needs a custom one).
func fakeDSCloneSession(t *testing.T, f *fakeDSServer, scenario, voiceID string) (omni.Session, <-chan omni.Event) {
	t.Helper()
	adapter, ok := omni.Lookup("qwen")
	if !ok {
		t.Fatal("omni.Lookup(\"qwen\") = not-found — the qwen adapter is not registered")
	}
	sess, err := adapter.NewSession()
	if err != nil {
		t.Fatalf("qwen NewSession: %v", err)
	}
	cfg := omni.SessionConfig{
		Vendor:  "qwen",
		Model:   fakeDSModelID,
		BaseURL: f.baseURL(),
		APIKey:  "fake-...ey",
		VoiceID: voiceID,
	}
	if err := sess.Connect(t.Context(), cfg); err != nil {
		t.Fatalf("qwen Connect: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess, qwenEventsOf(t, sess)
}

// TestQwenCloneVoice covers leaf 05/03 T1 + T2.
func TestQwenCloneVoice(t *testing.T) {
	t.Run("clone_voice_id_rides_session_update_verbatim", func(t *testing.T) {
		// Given VoiceID = an enrolled clone id, the fake's session.update
		// must carry EXACTLY that value in session.voice (frozen §2 voice
		// field; §10: the enrollment's output.voice "can be used as the
		// voice parameter in subsequent Omni API calls") — and the fake
		// (which accepts ONLY the enrolled id) answers session.updated ⇒
		// EventReady, proving the update was not silently rewritten to the
		// preset.
		f := newFakeDashScope(t, fakeDSScenarioVoiceRejected)
		_, events := fakeDSCloneSession(t, f, fakeDSScenarioVoiceRejected, fakeDSCloneVoice)

		if ev := qwenWaitEvent(t, events); ev.Kind != omni.EventReady {
			t.Fatalf("first event = %s (err %v), want EventReady — the enrolled clone id must be accepted verbatim", ev.Kind, ev.Err)
		}
		m := f.connAt(t, 1).awaitUpdate(t)
		got, ok := fakeDSPath(m, "session", "audio", "output", "voice")
		if !ok {
			t.Fatalf("session.update carried NO audio.output.voice; want the enrolled clone id %q (frozen §2/§4 output config: \"output\": {\"voice\":…, …})", fakeDSCloneVoice)
		}
		if got != fakeDSCloneVoice {
			t.Errorf("audio.output.voice = %v, want the enrolled clone id EXACTLY %q (no rewrite, no preset fallback)", got, fakeDSCloneVoice)
		}
		// The enrolled id must ALSO not regress the wire: every frame the
		// adapter sent stays inside the frozen vocabulary.
		f.connAt(t, 1).validateAll(t)
	})

	t.Run("preset_default_when_voice_id_empty", func(t *testing.T) {
		// Empty VoiceID keeps the §Pins default "Tina" — the clone path
		// must not have disturbed the preset path (T1's passthrough is an
		// override, not a replacement).
		f := newFakeDashScope(t, fakeDSScenarioSetupOK)
		_, events := fakeDSCloneSession(t, f, fakeDSScenarioSetupOK, "")

		if ev := qwenWaitEvent(t, events); ev.Kind != omni.EventReady {
			t.Fatalf("first event = %s, want EventReady", ev.Kind)
		}
		m := f.connAt(t, 1).awaitUpdate(t)
		if got, _ := fakeDSPath(m, "session", "audio", "output", "voice"); got != fakeDSVoice {
			t.Errorf("empty VoiceID: audio.output.voice = %v, want the frozen default %q", got, fakeDSVoice)
		}
		f.connAt(t, 1).validateAll(t)
	})

	t.Run("rejected_clone_voice_loud_degrade_no_silent_revoice", func(t *testing.T) {
		// Brief T2: an unenrolled/target_model-mismatched id ⇒ the §9
		// vendor error event ⇒ EventError with the vendor code in the
		// wrapped text. LOUD degrade: no silent fallback to the preset (the
		// employee asked for a clone), no EventReady (the fake never sends
		// session.updated for the rejected update), and NO second
		// session.update (the adapter must not revoice to the preset).
		f := newFakeDashScope(t, fakeDSScenarioVoiceRejected)
		sess, events := fakeDSCloneSession(t, f, fakeDSScenarioVoiceRejected, "qwen-omni-vc-gone-voice-20250101000000000-0000")

		// Probe shape: a vendor error event is NOT a turn close (§11 maps
		// it to EventError only), so the stream stays open — probe the next
		// event, then Close to release the probe (a rejected-voice session
		// is a dead session by loud-degrade; nothing else is scripted).
		ev := qwenWaitEvent(t, events)
		if ev.Kind != omni.EventError {
			t.Fatalf("first event = %s, want EventError (brief T2: the §9 vendor error event maps to EventError)", ev.Kind)
		}
		if ev.Err == nil {
			t.Fatalf("EventError carried a nil Err (brief T2: the vendor code rides the wrapped text)")
		}
		// The §9-quoted vendor code ("invalid_parameter") MUST appear in
		// the wrapped error text — loud, greppable degrade.
		if !strings.Contains(ev.Err.Error(), "invalid_parameter") {
			t.Errorf("EventError text %q does not carry the vendor code %q (brief T2: vendor code in the wrapped text)", ev.Err.Error(), "invalid_parameter")
		}
		if err := sess.Close(); err != nil {
			t.Fatalf("Close after the loud degrade: %v", err)
		}
		for ev := range events {
			if ev.Kind == omni.EventReady {
				t.Errorf("EventReady fired on a REJECTED clone voice — the fake never sent session.updated for it (a rejected update must never fake ready)")
			}
			if ev.Kind == omni.EventGoAway {
				t.Errorf("EventGoAway on qwen (A9 — never emitted)")
			}
		}
		// NO silent revoice: the adapter sent exactly ONE session.update —
		// the rejected one — and never a follow-up rewriting the voice to
		// the preset.
		fc := f.connAt(t, 1)
		fc.awaitUpdate(t)
		_, _, _, msgs := fc.snapshot()
		updates := 0
		for _, m := range msgs {
			if typ, _ := m["type"].(string); typ == "session.update" {
				updates++
				if v, _ := fakeDSPath(m, "session", "audio", "output", "voice"); v == fakeDSVoice {
					t.Errorf("session.update revoiced to the preset %q — silent fallback is BANNED (the employee asked for a clone)", fakeDSVoice)
				}
			}
		}
		if updates != 1 {
			t.Errorf("session.update count = %d, want exactly 1 (no retry/revoice after the vendor rejection)", updates)
		}
		fc.validateAll(t)
		_ = sess
	})
}

// TestQwenCloneCapability covers leaf 05/03 T3: the adapter-local
// qwenCloneCapability marker (type-assert pattern, narrow interface —
// omni.CloneCapability does NOT exist in the core and the core gains nothing
// without a master amendment, same rule as leaf 02/03).
func TestQwenCloneCapability(t *testing.T) {
	adapter, ok := omni.Lookup("qwen")
	if !ok {
		t.Fatal("omni.Lookup(\"qwen\") = not-found — the qwen adapter is not registered")
	}
	sess, err := adapter.NewSession()
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	capable, ok := any(sess).(qwenCloneCapability)
	if !ok {
		t.Fatalf("qwen session %T does not assert qwenCloneCapability — branch 04's leg selection cannot prefer qwen for clone voices (leaf 05/03 contract)", sess)
	}
	if !capable.SupportsClonedVoice() {
		t.Error("SupportsClonedVoice() = false, want true (Q-O1 verdict YES: the adapter forwards SessionConfig.VoiceID as the realtime voice)")
	}
}
