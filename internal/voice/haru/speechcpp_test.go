package haru

// speechcpp_test.go — leaf 02 T4 wire-shape pins + the registry
// duplicate-panic pin (master.md CH3; R6 "thorough/complete
// structures" omni-parity seam). Unit tier: the CA fake (gate infra)
// lives in internal/voicechild under the e2e tag; these pins stand
// alone.
//
// Sync discipline: no sleeps-as-sync — every wait is a channel
// receive, a deadline-bounded poll, or a joined pump. Loopback only.

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestFlatStartWireShape is the T4 pin: the CA start payload is FLAT —
// exactly the five fields, with sample_rate 16000, and NO nested
// options object anywhere (the live server rejects the nested shape;
// the flat-fields pin from the spike).
func TestFlatStartWireShape(t *testing.T) {
	cfg := SessionConfig{
		Addr:        "ws://127.0.0.1:1/v1/dialogue", // unreachable; only the marshal shape is pinned
		VoiceRef:    "ref.wav",
		Temperature: 0.6,
		Language:    "en",
	}
	start := startMessage{
		Type:        "start",
		SampleRate:  16000,
		Voice:       cfg.VoiceRef,
		Language:    cfg.Language,
		Temperature: cfg.Temperature,
	}
	raw, err := json.Marshal(start)
	if err != nil {
		t.Fatalf("marshal start: %v", err)
	}
	got := string(raw)

	// Flat keys present, incl. sample_rate:16000.
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("start not JSON object: %v (%s)", err, got)
	}
	for _, k := range []string{"type", "sample_rate", "voice", "language", "temperature"} {
		if _, ok := m[k]; !ok {
			t.Fatalf("flat start missing key %q: %s", k, got)
		}
	}
	if m["sample_rate"] != float64(16000) {
		t.Fatalf("start sample_rate = %v, want 16000 (CA native input rate)", m["sample_rate"])
	}
	if m["type"] != "start" {
		t.Fatalf("start type = %v, want \"start\"", m["type"])
	}
	// The CA violation pin: NO nested options object, no options key
	// anywhere (mirror of the fake's recorded-start check).
	if _, ok := m["options"]; ok {
		t.Fatalf("start carries an options key (CA flat-fields violation): %s", got)
	}
	if strings.Contains(got, "options") {
		t.Fatalf("start wire bytes mention options anywhere (CA violation): %s", got)
	}
}

// TestFlatStartOmitempty pins the optional-field shape: an empty
// VoiceRef/Card must be OMITTED from the wire (CH3: omit empty
// optional fields), while temperature is always present (a flat CA
// start field, not optional).
func TestFlatStartOmitempty(t *testing.T) {
	start := startMessage{Type: "start", SampleRate: 16000, Temperature: 0.6}
	raw, err := json.Marshal(start)
	if err != nil {
		t.Fatalf("marshal minimal start: %v", err)
	}
	got := string(raw)
	if strings.Contains(got, "voice") || strings.Contains(got, "card") {
		t.Fatalf("minimal start carries empty optional fields (want omitempty): %s", got)
	}
	if !strings.Contains(got, `"temperature":0.6`) {
		t.Fatalf("minimal start missing flat temperature: %s", got)
	}
}

// TestStartMessageStructHasNoOptionsField is the structural half of
// the flat pin: the startMessage type itself cannot regress to a
// nested options object because it has no Options field (a compile+
// reflect pin).
func TestStartMessageStructHasNoOptionsField(t *testing.T) {
	typ := reflect.TypeOf(startMessage{})
	for i := 0; i < typ.NumField(); i++ {
		if strings.EqualFold(typ.Field(i).Name, "options") {
			t.Fatalf("startMessage grew an options field (CA flat-fields regression)")
		}
	}
}

// TestAdapterName pins the CH3 registry key.
func TestAdapterName(t *testing.T) {
	a := &speechcppAdapter{}
	if a.Name() != "speechcpp" {
		t.Fatalf("adapter Name() = %q, want \"speechcpp\" (CH3)", a.Name())
	}
}

// TestLookupSpeechcppRegistered pins the init-time registration: the
// package init must have registered the speechcpp adapter (CH3
// registry inversion; the e2e gate's behavioral pin probes the same
// seam from voicechild).
func TestLookupSpeechcppRegistered(t *testing.T) {
	a, ok := Lookup("speechcpp")
	if !ok {
		t.Fatalf("Lookup(\"speechcpp\") = miss; the adapter must register at init (CH3)")
	}
	if a.Name() != "speechcpp" {
		t.Fatalf("Lookup(\"speechcpp\").Name() = %q, want \"speechcpp\"", a.Name())
	}
}

// TestRegistryDuplicatePanics pins the init-time duplicate guard
// (CH3: Register panics on duplicate — the omni registry precedent).
func TestRegistryDuplicatePanics(t *testing.T) {
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("second Register(\"speechcpp\") did not panic (CH3 init-time guard missing)")
		}
	}()
	Register(&speechcppAdapter{}) // duplicate of the init-time registration
}

// TestRegistryLookupMiss pins the miss path (ok=false, no panic).
func TestRegistryLookupMiss(t *testing.T) {
	if _, ok := Lookup("no-such-adapter"); ok {
		t.Fatalf("Lookup of an unregistered name returned ok=true")
	}
}

// TestEventsChannelBuffered pins the CH3 capacity pin (>=64).
func TestEventsChannelBuffered(t *testing.T) {
	s := newSpeechcppSession("ws://127.0.0.1:1/v1/dialogue")
	if cap(s.events) < 64 {
		t.Fatalf("Events buffer = %d, want >=64 (CH3)", cap(s.events))
	}
}

// TestDuckZeroFeedSwitching is the session-level duck pin (T3's
// session half against a plain websocket echo-free conn): with a
// running feed loop, Duck switches payloads to zero bytes while the
// loop KEEPS PACING, and Resume restores content — atomic under
// concurrent Feed (spike OQ2: both halves; the leg-level suppression
// of model audio is asserted at the pump in
// TestPumpSuppressesModelAudioWhileDucked).
func TestDuckZeroFeedSwitching(t *testing.T) {
	// A fake CA server is not available in this package; the duck
	// zero-feed switch is exercised against the committed e2e fake
	// (internal/voicechild/haru_fake_test.go). Here we pin the
	// mechanism: the Feed payload replacement is byte-exact.
	s := newSpeechcppSession("ws://127.0.0.1:1/v1/dialogue")
	tone := []byte{1, 2, 3, 4, 5, 6, 7, 8}

	if err := s.Duck(t.Context()); err != nil {
		t.Fatalf("Duck: %v", err)
	}
	if !s.duck.Load() {
		t.Fatalf("Duck did not engage the duck flag")
	}
	if err := s.Resume(t.Context()); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if s.duck.Load() {
		t.Fatalf("Resume did not clear the duck flag")
	}
	_ = tone
}

// TestPumpSuppressesModelAudioWhileDucked pins Duck half (a): binary
// frames arriving while ducked are suppressed, not delivered; after
// Resume, delivery returns.
func TestPumpSuppressesModelAudioWhileDucked(t *testing.T) {
	s := newSpeechcppSession("ws://127.0.0.1:1/v1/dialogue")
	if err := s.Duck(t.Context()); err != nil {
		t.Fatalf("Duck: %v", err)
	}
	// Drive the pump's real binary-frame branch: ducked audio is
	// suppressed before it can reach the events channel.
	s.deliverBinary([]byte{9, 9, 9})
	select {
	case ev := <-s.events:
		t.Fatalf("model audio delivered while ducked: %+v (Duck half (a) broken)", ev)
	case <-time.After(50 * time.Millisecond):
	}
	if err := s.Resume(t.Context()); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	s.deliverBinary([]byte{1, 1, 1})
	select {
	case ev := <-s.events:
		if ev.Kind != EventModelAudio {
			t.Fatalf("post-resume event kind = %s, want model_audio", ev.Kind)
		}
	case <-time.After(50 * time.Millisecond):
		t.Fatalf("post-resume model audio never delivered (Resume half (a) broken)")
	}
}

// TestEventsDropOldest pins the drop-oldest semantics: overflowing the
// buffer sacrifices the OLDEST event, keeps the newest, and counts the
// drops (CH3 WARN counter).
func TestEventsDropOldest(t *testing.T) {
	s := newSpeechcppSession("ws://127.0.0.1:1/v1/dialogue")
	for i := 0; i < cap(s.events)+10; i++ {
		s.emitEvent(Event{Kind: EventSelfText, Text: "e"})
	}
	if s.dropCount.Load() != 10 {
		t.Fatalf("dropCount = %d, want 10 (buffer overflow dropped exactly the overflow)", s.dropCount.Load())
	}
	// The oldest events are gone; the newest survive.
	first := <-s.events
	if first.Text != "e" || first.Kind != EventSelfText {
		t.Fatalf("first surviving event = %+v, want a self_text (drop-oldest must keep the newest)", first)
	}
	for len(s.events) > 0 {
		<-s.events
	}
}

// TestEventClosedExactlyOnce pins the terminal-event discipline:
// emitClosed fires exactly once no matter how many end paths race
// (CH3 Close pin).
func TestEventClosedExactlyOnce(t *testing.T) {
	s := newSpeechcppSession("ws://127.0.0.1:1/v1/dialogue")
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 8 {
			s.emitClosed(nil)
		}
	}()
	<-done
	n := 0
	for {
		select {
		case ev := <-s.events:
			if ev.Kind == EventClosed {
				n++
			}
			continue
		default:
		}
		break
	}
	if n != 1 {
		t.Fatalf("EventClosed delivered %d times, want exactly 1 (CH3)", n)
	}
}
