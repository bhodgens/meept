package models

// voice_e11_e18_test.go - status-bar voice telemetry regressions fixed in
// bughunt wave 1 (2026-12-31): E-10 (batch order / seq), E-11 (call_ended
// line survives /voice stop) and E-18 (truncated backlog surfaces a gap).

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// E-11: Stop drains the ring's tail after voice.local.end (the CLI's
// drainOnce posture) and keeps the last row — the call_ended line the
// shared renderer formats — for the status bar until the next call starts.
func TestVoiceModelStopDrainsCallEndedRow(t *testing.T) {
	fake := newOpenFake()
	fake.eventsCallID = "call-1"
	fake.eventRows = []map[string]any{
		{"seq": 4, "kind": "heard", "at": "2026-11-29T10:00:00Z", "text": "bye"},
		{"seq": 5, "kind": "call_ended", "at": "2026-11-29T10:00:05Z", "reason": "user"},
	}
	fake.eventsCursor = 5
	m := NewVoiceSessionModel(fake)
	if err := m.Start("eve", ""); err != nil {
		t.Fatalf("Start(eve) = %v", err)
	}
	if err := m.Stop(); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	row := m.HaruEventRow()
	if row == nil || row.Kind != "call_ended" || row.Reason != "user" || row.Seq != 5 {
		t.Fatalf("HaruEventRow after stop = %+v, want the call_ended row (seq 5, reason user)", row)
	}
	// A second poll cannot resurrect the call state: the model is idle and
	// the kept row is the tail row.
	if m.Active() {
		t.Fatal("model active after Stop")
	}
}

// E-18: a poll envelope carrying truncated=true marks the model so the
// status bar can render a gap token; a fresh call starts unmarked.
func TestVoiceModelPollRecordsTruncatedBacklog(t *testing.T) {
	fake := newOpenFake()
	fake.eventsCallID = "call-1"
	fake.eventRows = []map[string]any{
		{"seq": 9, "kind": "heard", "at": "2026-11-29T10:00:00Z", "text": "after the gap"},
	}
	fake.eventsCursor = 9
	fake.eventsTruncated = true
	m := NewVoiceSessionModel(fake)
	if err := m.Start("eve", ""); err != nil {
		t.Fatalf("Start(eve) = %v", err)
	}
	if m.HaruEventsTruncated() {
		t.Fatal("truncated flag set before any poll")
	}
	if msg := m.PollHaruEvents(); msg == nil {
		t.Fatal("PollHaruEvents = nil with rows pending")
	}
	if !m.HaruEventsTruncated() {
		t.Fatal("truncated=true envelope did not mark the model (rows were lost silently)")
	}
	if err := m.Stop(); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	if err := m.Start("eve", ""); err != nil {
		t.Fatalf("re-Start = %v", err)
	}
	if m.HaruEventsTruncated() {
		t.Fatal("truncated flag survived a new Start")
	}
}

// E-10: the poll commits every row in the ring's seq order on the poll
// goroutine, and ApplyHaruEvent refuses a row older than the highest seq
// already committed — so whatever order a tea.Batch lands in, the last
// row is always the highest seq.
func TestVoiceModelPollCommitsInSeqOrderAndRefusesOlderRows(t *testing.T) {
	fake := newOpenFake()
	fake.eventsCallID = "call-1"
	fake.eventRows = []map[string]any{
		{"seq": 1, "kind": "heard", "at": "2026-11-29T10:00:00Z", "text": "one"},
		{"seq": 2, "kind": "turn_final", "at": "2026-11-29T10:00:01Z", "words": 3, "ms": 100},
		{"seq": 3, "kind": "heard", "at": "2026-11-29T10:00:02Z", "text": "three"},
	}
	fake.eventsCursor = 3
	m := NewVoiceSessionModel(fake)
	if err := m.Start("eve", ""); err != nil {
		t.Fatalf("Start(eve) = %v", err)
	}
	msg := m.PollHaruEvents()
	if msg == nil {
		t.Fatal("PollHaruEvents = nil with rows pending")
	}
	// The poll goroutine already committed the highest-seq row.
	if row := m.HaruEventRow(); row == nil || row.Seq != 3 || row.Text != "three" {
		t.Fatalf("HaruEventRow after poll = %+v, want seq 3 (highest seq committed in order)", row)
	}
	// Deliver the batch in REVERSE order (the worst case of tea.Batch's
	// unordered results): replaying older rows must not regress the chip.
	var replay func(tea.Msg)
	replay = func(got tea.Msg) {
		switch v := got.(type) {
		case tea.BatchMsg:
			for i := len(v) - 1; i >= 0; i-- {
				replay(v[i]())
			}
		case tea.Cmd:
			replay(v())
		case VoiceHaruEventMsg:
			m.ApplyHaruEvent(v)
		}
	}
	replay(msg)
	if row := m.HaruEventRow(); row == nil || row.Seq != 3 || row.Text != "three" {
		t.Fatalf("HaruEventRow after reverse-order replay = %+v, want seq 3 (older seq overwrote newer)", row)
	}
}
