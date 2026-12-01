package voice

// talkloop_said_source_test.go — the voice-side half of the voice
// speaker-attribution improvement: said ring rows carry the additive
// Source naming the voice that spoke, so the operator can tell a
// clip-backed line from a live-synth line at a glance.

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// TestSaidVoiceSourcePins the source computation: nil identity = ""
// (old-daemon shape, plain render); a preset voice is the bare vendor;
// a clone voice is vendor/voice-id.
func TestSaidVoiceSource(t *testing.T) {
	loop := &TalkLoop{cfg: TalkLoopConfig{}}
	if got := loop.saidVoiceSource(); got != "" {
		t.Errorf("nil identity source = %q, want \"\" (plain said: render)", got)
	}
	loop.cfg.Identity = &ClipIdentity{Vendor: "qwen3", Model: "", Voice: "", RefHash: nil}
	if got := loop.saidVoiceSource(); got != "qwen3" {
		t.Errorf("preset source = %q, want qwen3", got)
	}
	loop.cfg.Identity = &ClipIdentity{Vendor: "qwen3", Model: "", Voice: "vc_ce7d47c6", RefHash: []byte{1}}
	if got := loop.saidVoiceSource(); got != "qwen3/vc_ce7d47c6" {
		t.Errorf("clone source = %q, want qwen3/vc_ce7d47c6", got)
	}
}

// TestSaidEventCarriesVoiceSource drives a real loop turn and pins the
// said ring rows: the reply sentence (live lane, no clip) carries the
// resolved identity as Source; a scripted line under a resolved identity
// WITHOUT a resolved clip id also carries the identity (live synth
// fallback), and with Identity nil everything stays "" (byte-identical
// old shape).
func TestSaidEventCarriesVoiceSource(t *testing.T) {
	newLoop := func(identity *ClipIdentity) (*TalkLoop, *recordSink, func() []EventInput) {
		sink := &recordSink{}
		var mu sync.Mutex
		var events []EventInput
		loop := NewTalkLoop(TalkDeps{
			Supervisor: &cannedSupervisor{},
			Turns:      &cannedTurns{reply: "The report is ready."},
			SessionFor: constSession(SessionHandle{ID: "s-1", ConversationID: "c-1"}),
			Send:       sink.Send,
			OnEnd:      func(ccid, reason string) {},
			Logger:     testLogger(),
			OnEvent: func(ccid string, in EventInput) uint64 {
				mu.Lock()
				defer mu.Unlock()
				events = append(events, in)
				return 1
			},
		}, TalkLoopConfig{
			FillerLines:  []string{"Hold on, let me check."},
			GreetingLine: "Hello, how can I help?",
			FillerGrace:  0,
			Identity:     identity,
		})
		return loop, sink, func() []EventInput {
			mu.Lock()
			defer mu.Unlock()
			return append([]EventInput(nil), events...)
		}
	}

	// Clone identity: every said row carries qwen3/vc_ce7d47c6 — the
	// scripted lanes resolve clip keys through clipID (which needs
	// text), so the greeting/filler lines land with a non-empty clip key
	// and report "clip" (the clip lane); the reply sentence rides the
	// content lane with NO clip key (ContentClipOK false) and reports
	// the identity.
	loop, sink, events := newLoop(&ClipIdentity{Vendor: "qwen3", Voice: "vc_ce7d47c6"})
	cancel, done := runLoop(t, loop, "cc-src")
	last := true
	loop.frames <- Frame{CallID: "cc-src", Event: EventPrompt, Text: "is it done?", Last: &last}
	waitFor(t, 2*time.Second, "reply say missing", func() bool {
		return len(sink.sayTexts()) >= 3
	})
	cancel()
	<-done
	sawLive := false
	for _, ev := range events() {
		if ev.Kind != EventKindSaid {
			continue
		}
		// The scripted lines resolved their clip keys (identity is
		// complete + text non-empty): the clip lane.
		if ev.Text == "Hello, how can I help?" || ev.Text == "Hold on, let me check." {
			if ev.Source != "clip" {
				t.Errorf("scripted said row for %q carries source %q, want clip", ev.Text, ev.Source)
			}
			continue
		}
		// The reply sentence is the live content lane: the identity.
		if ev.Source != "qwen3/vc_ce7d47c6" {
			t.Errorf("live said row for %q carries source %q, want qwen3/vc_ce7d47c6", ev.Text, ev.Source)
		}
		sawLive = true
	}
	if !sawLive {
		t.Fatal("no live-lane said row observed")
	}

	// Nil identity: every said row keeps Source "" (the old-daemon shape).
	loop2, sink2, events2 := newLoop(nil)
	cancel2, done2 := runLoop(t, loop2, "cc-src2")
	loop2.frames <- Frame{CallID: "cc-src2", Event: EventPrompt, Text: "is it done?", Last: &last}
	waitFor(t, 2*time.Second, "reply say missing (nil identity)", func() bool {
		return len(sink2.sayTexts()) >= 3
	})
	cancel2()
	<-done2
	for _, ev := range events2() {
		if ev.Kind != EventKindSaid && !strings.HasPrefix(ev.Kind, EventKindSaid) {
			continue
		}
		if ev.Source != "" {
			t.Errorf("nil-identity said row carries source %q, want \"\" (byte-identical old shape)", ev.Source)
		}
	}
}

// TestSaidClipLaneReportsClip pins the clip-vs-live distinction inside
// the say choke: a scripted line whose clip key RESOLVED (non-empty
// clipID) reports source "clip" even under a resolved identity.
func TestSaidClipLaneReportsClip(t *testing.T) {
	sink := &recordSink{}
	var mu sync.Mutex
	var sources []string
	loop := NewTalkLoop(TalkDeps{
		Supervisor: &cannedSupervisor{},
		Turns:      &cannedTurns{reply: "ok"},
		SessionFor: constSession(SessionHandle{ID: "s-1", ConversationID: "c-1"}),
		Send:       sink.Send,
		OnEnd:      func(ccid, reason string) {},
		Logger:     testLogger(),
		OnEvent: func(ccid string, in EventInput) uint64 {
			mu.Lock()
			defer mu.Unlock()
			if in.Kind == EventKindSaid {
				sources = append(sources, in.Source)
			}
			return 1
		},
	}, TalkLoopConfig{
		FillerLines: []string{"Hold on."},
		Identity:    &ClipIdentity{Vendor: "qwen3", Voice: "vc_ce7d47c6"},
	})
	// Drive the choke directly: a sayClip with a RESOLVED clip key is
	// the clip lane; the empty-key call is the live lane.
	if err := loop.sayClip("cc-clip", "One moment.", "abcd", false); err != nil {
		t.Fatalf("sayClip clip lane: %v", err)
	}
	if err := loop.sayClip("cc-clip", "Two moments.", "", false); err != nil {
		t.Fatalf("sayClip live lane: %v", err)
	}
	waitFor(t, time.Second, "said events missing", func() bool { return len(sources) >= 2 })
	mu.Lock()
	defer mu.Unlock()
	if len(sources) != 2 || sources[0] != "clip" || sources[1] != "qwen3/vc_ce7d47c6" {
		t.Fatalf("sources = %v, want [clip qwen3/vc_ce7d47c6]", sources)
	}
}
