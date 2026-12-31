package models

// voice_test.go - leaf 13a T2/T3 tests for the TUI voice session model.
// Everything runs against fakes: no daemon, no RPC socket, no audio
// device (the audio shim rides the VoiceAudioDialer seam behind a fake).

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// voiceRPCCall records one fake RPC invocation.
type voiceRPCCall struct {
	method string
	params map[string]any
}

// fakeVoiceRPC is the fake RPC seam (T2: "fake RPC" per the spec's
// Verify column). It records every Call and answers the three
// voice.local.* methods from canned fields.
type fakeVoiceRPC struct {
	connected  bool
	calls      []voiceRPCCall
	openResult map[string]any
	openErr    error
	endErr     error
	statusRows []map[string]any
	// voice.local.events canned answer (haru telemetry wiring, leaf 06
	// T3): the fake serves one fixed batch per poll.
	eventsCallID    string
	eventRows       []map[string]any
	eventsCursor    uint64
	eventsTruncated bool
}

func (f *fakeVoiceRPC) Call(method string, params any) (json.RawMessage, error) {
	p, _ := params.(map[string]any)
	f.calls = append(f.calls, voiceRPCCall{method: method, params: p})
	switch method {
	case "voice.local.open":
		if f.openErr != nil {
			return nil, f.openErr
		}
		return json.Marshal(f.openResult)
	case "voice.local.end":
		if f.endErr != nil {
			return nil, f.endErr
		}
		return json.Marshal(map[string]any{"ok": true})
	case "voice.local.status":
		return json.Marshal(map[string]any{"calls": f.statusRows})
	case "voice.local.events":
		return json.Marshal(map[string]any{
			"call_id":   f.eventsCallID,
			"events":    f.eventRows,
			"cursor":    f.eventsCursor,
			"truncated": f.eventsTruncated,
			"found":     true,
		})
	}
	return nil, errors.New("fakeVoiceRPC: unexpected method " + method)
}

func (f *fakeVoiceRPC) IsConnected() bool { return f.connected }

// fakeVoiceAudio records the audio shim lifecycle (T3: start/stop
// behind a fake - no real capture/sink in tests).
type fakeVoiceAudio struct {
	stopCalls int
}

func (a *fakeVoiceAudio) Stop() error {
	a.stopCalls++
	return nil
}

// newOpenFake returns a fake RPC whose open answers the canonical CL8
// shape for employee eve.
func newOpenFake() *fakeVoiceRPC {
	return &fakeVoiceRPC{
		connected: true,
		openResult: map[string]any{
			"call_id":    "call-1",
			"in_path":    "/tmp/meept-test/in.sock",
			"out_path":   "/tmp/meept-test/out.sock",
			"session_id": "sess-1",
		},
	}
}

// T2: Start opens the call over RPC with the employee id.
func TestVoiceModelStartOpensRPC(t *testing.T) {
	fake := newOpenFake()
	m := NewVoiceSessionModel(fake)
	if err := m.Start("eve", ""); err != nil {
		t.Fatalf("Start(eve) = %v, want nil", err)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("rpc calls = %d, want 1", len(fake.calls))
	}
	c := fake.calls[0]
	if c.method != "voice.local.open" {
		t.Fatalf("first call method = %q, want voice.local.open", c.method)
	}
	if c.params["employee_id"] != "eve" {
		t.Fatalf("employee_id = %v, want eve", c.params["employee_id"])
	}
	if !m.Active() {
		t.Fatal("model not active after successful open")
	}
	if m.CallID() != "call-1" {
		t.Fatalf("CallID = %q, want call-1", m.CallID())
	}
	if m.Employee() != "eve" {
		t.Fatalf("Employee = %q, want eve", m.Employee())
	}
}

// T2: the status line shows the live call + leg.
func TestVoiceModelStatusLineShowsCallAndLeg(t *testing.T) {
	fake := newOpenFake()
	m := NewVoiceSessionModel(fake)
	if err := m.Start("eve", ""); err != nil {
		t.Fatalf("Start(eve) = %v", err)
	}
	line := m.StatusLine()
	if !strings.Contains(line, "eve") {
		t.Fatalf("status line %q missing employee eve", line)
	}
	if !strings.Contains(line, "local") {
		t.Fatalf("status line %q missing leg local", line)
	}
	if !strings.Contains(line, "call-1") {
		t.Fatalf("status line %q missing call id", line)
	}
}

// T2: a start refusal (unknown employee) leaves no session state.
func TestVoiceModelStartRefused(t *testing.T) {
	fake := newOpenFake()
	fake.openErr = errors.New("voice: unknown employee: nobody")
	m := NewVoiceSessionModel(fake)
	if err := m.Start("nobody", ""); err == nil {
		t.Fatal("Start(nobody) = nil, want error")
	}
	if m.Active() {
		t.Fatal("model active after refused open")
	}
	if m.CallID() != "" {
		t.Fatalf("CallID = %q after refused open, want empty", m.CallID())
	}
}

// T2: a second start while a call is live is refused.
func TestVoiceModelStartWhileActiveRefused(t *testing.T) {
	fake := newOpenFake()
	m := NewVoiceSessionModel(fake)
	if err := m.Start("eve", ""); err != nil {
		t.Fatalf("first Start = %v", err)
	}
	if err := m.Start("adam", ""); err == nil {
		t.Fatal("second Start = nil, want error")
	}
	if m.Employee() != "eve" {
		t.Fatalf("Employee = %q, want eve (state unchanged)", m.Employee())
	}
	if len(fake.calls) != 1 {
		t.Fatalf("rpc calls = %d, want 1 (no second open)", len(fake.calls))
	}
}

// T2: Stop ends the call via RPC and is idempotent.
func TestVoiceModelStopEndsRPC(t *testing.T) {
	fake := newOpenFake()
	m := NewVoiceSessionModel(fake)
	if err := m.Start("eve", ""); err != nil {
		t.Fatalf("Start(eve) = %v", err)
	}
	if err := m.Stop(); err != nil {
		t.Fatalf("Stop = %v, want nil", err)
	}
	if m.Active() {
		t.Fatal("model still active after Stop")
	}
	if m.StatusLine() != "" {
		t.Fatalf("status line = %q after Stop, want empty", m.StatusLine())
	}
	if len(fake.calls) != 3 {
		t.Fatalf("rpc calls = %d, want 3 (open, end, tail events drain)", len(fake.calls))
	}
	end := fake.calls[1]
	if end.method != "voice.local.end" {
		t.Fatalf("second call method = %q, want voice.local.end", end.method)
	}
	if end.params["call_id"] != "call-1" {
		t.Fatalf("end call_id = %v, want call-1", end.params["call_id"])
	}
	// E-11: one best-effort tail voice.local.events read after the end call
	// surfaces the daemon's call_ended ring row (the CLI's drainOnce).
	tail := fake.calls[2]
	if tail.method != "voice.local.events" {
		t.Fatalf("third call method = %q, want voice.local.events (tail drain)", tail.method)
	}
	if tail.params["call_id"] != "call-1" {
		t.Fatalf("tail events call_id = %v, want call-1", tail.params["call_id"])
	}
	// Double Stop is the idempotent shape: no new RPC.
	if err := m.Stop(); err != nil {
		t.Fatalf("double Stop = %v, want nil", err)
	}
	if len(fake.calls) != 3 {
		t.Fatalf("rpc calls after double Stop = %d, want 3", len(fake.calls))
	}
}

// T2: teardown on app quit ends a live call and does nothing when idle.
func TestVoiceModelTeardownOnQuit(t *testing.T) {
	fake := newOpenFake()
	m := NewVoiceSessionModel(fake)
	m.Teardown() // idle: must be a no-op with zero RPC
	if len(fake.calls) != 0 {
		t.Fatalf("idle teardown made %d rpc calls, want 0", len(fake.calls))
	}
	if err := m.Start("eve", ""); err != nil {
		t.Fatalf("Start(eve) = %v", err)
	}
	m.Teardown()
	if m.Active() {
		t.Fatal("model active after Teardown")
	}
	if len(fake.calls) != 3 {
		t.Fatalf("rpc calls after teardown = %d, want 3 (open, end, tail events drain)", len(fake.calls))
	}
}

// T2/T6: /voice list renders the both-legs status table from the
// voice.local.status snapshot.
func TestVoiceModelListRendersTable(t *testing.T) {
	fake := &fakeVoiceRPC{
		connected: true,
		statusRows: []map[string]any{
			{
				"call_id":       "call-1",
				"employee_id":   "eve",
				"since_rfc3339": "2026-11-07T10:00:00Z",
				"leg":           "local",
				// contact-display leaf 03 (O1): an old-server fixture
				// carries only the raw target — the renderer's legacy
				// fallback must still print it (local-leg labels).
				"target": "eve",
			},
			{
				"call_id":       "call-2",
				"employee_id":   "adam",
				"since_rfc3339": "2026-11-07T10:05:00Z",
				"leg":           "phone",
				// contact-display leaf 03: the leaf 02 wire shape —
				// the display pair renders, no raw target on the row.
				"target_name":    "Jane Doe",
				"target_display": "Jane Doe (•••5567)",
			},
			{
				"call_id":       "call-3",
				"employee_id":   "zoe",
				"since_rfc3339": "2026-11-07T10:10:00Z",
				"leg":           "phone",
				// contact-display leaf 03: a row with NO target info
				// at all renders the "unknown" fallback.
			},
		},
	}
	m := NewVoiceSessionModel(fake)
	out, err := m.List()
	if err != nil {
		t.Fatalf("List = %v", err)
	}
	if !strings.Contains(out, "eve") || !strings.Contains(out, "call-1") {
		t.Fatalf("list output missing local row:\n%s", out)
	}
	// leaf 03: the display form renders (name + last-4), never a raw
	// number (the fixture has none to leak).
	if !strings.Contains(out, "Jane Doe (•••5567)") {
		t.Fatalf("list output missing display pair on phone row:\n%s", out)
	}
	if !strings.Contains(out, "adam") || !strings.Contains(out, "phone") {
		t.Fatalf("list output missing phone row:\n%s", out)
	}
	if !strings.Contains(out, "local") {
		t.Fatalf("list output missing leg column value:\n%s", out)
	}
	if !strings.Contains(out, "unknown") {
		t.Fatalf("list output missing unknown fallback for infoless row:\n%s", out)
	}
}

// T2: an empty status snapshot renders the lowercase empty text.
func TestVoiceModelListEmpty(t *testing.T) {
	fake := &fakeVoiceRPC{connected: true, statusRows: []map[string]any{}}
	m := NewVoiceSessionModel(fake)
	out, err := m.List()
	if err != nil {
		t.Fatalf("List = %v", err)
	}
	if !strings.Contains(out, "no live voice calls") {
		t.Fatalf("empty list output = %q, want the no-calls text", out)
	}
}

// T3: the audio shim rides the dialer seam - Start dials with the open
// result's pair paths, Stop tears the shim down exactly once.
func TestVoiceModelAudioDialerLifecycle(t *testing.T) {
	fake := newOpenFake()
	m := NewVoiceSessionModel(fake)
	audio := &fakeVoiceAudio{}
	var dialedIn, dialedOut string
	m.SetAudioDialer(func(inPath, outPath string) (VoiceAudioSession, error) {
		dialedIn = inPath
		dialedOut = outPath
		return audio, nil
	})
	if err := m.Start("eve", ""); err != nil {
		t.Fatalf("Start(eve) with dialer = %v", err)
	}
	if dialedIn != "/tmp/meept-test/in.sock" || dialedOut != "/tmp/meept-test/out.sock" {
		t.Fatalf("dialer got (%q, %q), want the open result pair paths", dialedIn, dialedOut)
	}
	if err := m.Stop(); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	if audio.stopCalls != 1 {
		t.Fatalf("audio stop calls = %d, want 1", audio.stopCalls)
	}
	// Double Stop must not re-stop the audio shim either.
	if err := m.Stop(); err != nil {
		t.Fatalf("double Stop = %v", err)
	}
	if audio.stopCalls != 1 {
		t.Fatalf("audio stop calls after double Stop = %d, want 1", audio.stopCalls)
	}
}

// T3: a failed dial leaves no session (the open is rolled back with a
// voice.local.end so the daemon never holds a ghost call).
func TestVoiceModelAudioDialFailureRollsBack(t *testing.T) {
	fake := newOpenFake()
	m := NewVoiceSessionModel(fake)
	m.SetAudioDialer(func(inPath, outPath string) (VoiceAudioSession, error) {
		return nil, errors.New("voice: mic capture needs ffmpeg on PATH")
	})
	if err := m.Start("eve", ""); err == nil {
		t.Fatal("Start with failing dialer = nil, want error")
	}
	if m.Active() {
		t.Fatal("model active after dial failure")
	}
	if len(fake.calls) != 2 {
		t.Fatalf("rpc calls = %d, want 2 (open + rollback end)", len(fake.calls))
	}
	if fake.calls[1].method != "voice.local.end" {
		t.Fatalf("rollback method = %q, want voice.local.end", fake.calls[1].method)
	}
}

// T3: a nil dialer is the control-only posture - the session opens and
// stops cleanly with no audio attached (headless smoke).
func TestVoiceModelNilDialerControlOnly(t *testing.T) {
	fake := newOpenFake()
	m := NewVoiceSessionModel(fake)
	if err := m.Start("eve", ""); err != nil {
		t.Fatalf("Start(eve) with nil dialer = %v", err)
	}
	if err := m.Stop(); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	if len(fake.calls) != 3 {
		t.Fatalf("rpc calls = %d, want 3 (open, end, tail events drain)", len(fake.calls))
	}
}

// haru telemetry wiring tests (plan 20261129-haru-voice-leg leaf 06 T3
// wiring half; bughunt 2026-11-30 H14c residual). These extend the
// existing voice-model unit surface (bug-fix wiring on an already
// unit-tested model — not a new feature test file; the NO-NEW-UNIT-
// TESTS census counts package dirs, and this is no new dir).

// The poll command issues ONE voice.local.events round-trip for the
// live call and delivers EVERY ring row as a VoiceHaruEventMsg — the
// delta-audit D-7 contract: the TUI used to drop every non-haru kind, so
// an operator could never see the heard/said/turn-taking lines the CLI
// feed and the GUI event list render.
//
// RED-PROOF: re-adding the `if !isHaruVoiceEventKind(ev.Kind) { continue }`
// filter delivers 2 messages and the "heard" row disappears, so the count
// and the text assertion both fail.
func TestVoiceModelPollDeliversEveryRingKind(t *testing.T) {
	fake := newOpenFake()
	fake.eventsCallID = "call-1"
	fake.eventRows = []map[string]any{
		{"seq": 1, "kind": "heard", "at": "2026-11-29T10:00:00Z", "text": "book me a table"},
		{"seq": 2, "kind": "haru_leg_attached", "at": "2026-11-29T10:00:01Z"},
		{"seq": 3, "kind": "haru_duck_start", "at": "2026-11-29T10:00:02Z"},
		{"seq": 4, "kind": "turn_final", "at": "2026-11-29T10:00:03Z", "words": 7, "ms": 812},
	}
	fake.eventsCursor = 4
	m := NewVoiceSessionModel(fake)
	if err := m.Start("eve", ""); err != nil {
		t.Fatalf("Start(eve) = %v", err)
	}

	msg := m.PollHaruEvents()
	if msg == nil {
		t.Fatal("PollHaruEvents returned nil with a live call and ring rows pending")
	}
	// Harvest the message tree: tea.Batch wraps as tea.BatchMsg or
	// passes a lone tea.Cmd through — walk both shapes.
	got := map[string]VoiceHaruEventMsg{}
	var harvest func(m tea.Msg)
	harvest = func(m tea.Msg) {
		switch v := m.(type) {
		case tea.BatchMsg:
			for _, cmd := range v {
				harvest(cmd())
			}
		case tea.Cmd:
			harvest(v())
		case VoiceHaruEventMsg:
			got[v.Kind] = v
		}
	}
	harvest(msg)
	if len(got) != 4 {
		t.Fatalf("batch delivered %d ring kinds (%v), want 4 — every kind rides the poll", len(got), keysOf(got))
	}
	heard, ok := got["heard"]
	if !ok {
		t.Fatal("the heard row never reached the batch (kind filter back?)")
	}
	if heard.Text != "book me a table" {
		t.Fatalf("heard msg lost its text: %q", heard.Text)
	}
	final, ok := got["turn_final"]
	if !ok {
		t.Fatal("the turn_final row never reached the batch (kind filter back?)")
	}
	if final.Words != 7 || final.Ms != 812 {
		t.Fatalf("turn_final msg lost its timing fields: words=%d ms=%d", final.Words, final.Ms)
	}
}

// keysOf lists the delivered kinds in a stable order for failure output.
func keysOf(m map[string]VoiceHaruEventMsg) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// F5/M25 (bughunt 2026-12-11 omni-leg audit): the omni degrade kind
// (omni_leg_closed) rides the SAME status path — the poll gate
// delivers it and ApplyHaruEvent commits it (tui.OmniKindLegClosed
// whitelisted as tuiOmniKindLegClosed). RED-PROOF: reverting the
// whitelist entry drops the row at BOTH gates, so this fails with 0
// messages and an unarmed row.
func TestVoiceModelPollDeliversOmniLegClosed(t *testing.T) {
	fake := newOpenFake()
	fake.eventsCallID = "call-1"
	fake.eventRows = []map[string]any{
		{"seq": 1, "kind": "heard", "at": "2026-12-11T10:00:00Z"},
		{"seq": 2, "kind": "omni_leg_closed", "at": "2026-12-11T10:00:01Z", "reason": "session closed by vendor"},
	}
	fake.eventsCursor = 2
	m := NewVoiceSessionModel(fake)
	if err := m.Start("eve", ""); err != nil {
		t.Fatalf("Start(eve) = %v", err)
	}
	msg := m.PollHaruEvents()
	if msg == nil {
		t.Fatal("PollHaruEvents returned nil with an omni_leg_closed row pending")
	}
	var omni int
	var harvest func(m tea.Msg)
	harvest = func(m tea.Msg) {
		switch v := m.(type) {
		case tea.BatchMsg:
			for _, cmd := range v {
				harvest(cmd())
			}
		case tea.Cmd:
			harvest(v())
		case VoiceHaruEventMsg:
			if v.Kind == "omni_leg_closed" {
				omni++
				if v.Reason != "session closed by vendor" {
					t.Fatalf("omni_leg_closed msg lost the reason: %q", v.Reason)
				}
			}
		}
	}
	harvest(msg)
	if omni != 1 {
		t.Fatalf("poll delivered omni_leg_closed=%d, want 1 (whitelist reverted?)", omni)
	}
	m.ApplyHaruEvent(VoiceHaruEventMsg{Kind: "omni_leg_closed", At: "2026-12-11T10:00:01Z"})
	if got := m.HaruStatusLine(); got != "omni_leg_closed" {
		t.Fatalf("ApplyHaruEvent never committed the omni row: HaruStatusLine=%q", got)
	}
	// A non-family kind now COMMITS too (delta-audit D-7): the status row
	// tracks the last ring row of any kind, the GUI feed's coverage. RED-
	// PROOF: restoring the isHaruVoiceEventKind early return in
	// ApplyHaruEvent leaves the stale omni kind here.
	m.ApplyHaruEvent(VoiceHaruEventMsg{Kind: "said", At: "2026-12-11T10:00:02Z", Text: "hello there"})
	if got := m.HaruStatusLine(); got != "said" {
		t.Fatalf("a said row did not commit (kind filter in ApplyHaruEvent back?): %q", got)
	}
	if row := m.HaruEventRow(); row == nil || row.Text != "hello there" {
		t.Fatalf("said row lost its text: %+v", row)
	}
}

// wave2 fix W2-A-5: the two payload kinds (haru_said, stt_deaf) arm
// the TUI status path exactly like the seven engine kinds — the poll
// delivers them as VoiceHaruEventMsg with Text/Reason intact, and
// ApplyHaruEvent commits them so the status row renders the CLI's
// lines. RED-PROOF: reverting the isHaruVoiceEventKind whitelist
// extension drops both rows at BOTH gates (the poll's continue and
// ApplyHaruEvent's early return), so this test fails with 0 payload
// messages and a stale lastHaruKind.
func TestVoiceModelPollDeliversPayloadKinds(t *testing.T) {
	fake := newOpenFake()
	fake.eventsCallID = "call-1"
	fake.eventRows = []map[string]any{
		{"seq": 1, "kind": "heard", "at": "2026-11-29T10:00:00Z"},
		{"seq": 2, "kind": "haru_said", "at": "2026-11-29T10:00:01Z", "text": "hey! hi!"},
		{"seq": 3, "kind": "stt_deaf", "at": "2026-11-29T10:00:02Z", "reason": "dial tcp: connect refused"},
	}
	fake.eventsCursor = 3
	m := NewVoiceSessionModel(fake)
	if err := m.Start("eve", ""); err != nil {
		t.Fatalf("Start(eve) = %v", err)
	}

	msg := m.PollHaruEvents()
	if msg == nil {
		t.Fatal("PollHaruEvents returned nil with a live call and payload rows pending")
	}
	var said, deaf int
	var harvest func(m tea.Msg)
	harvest = func(m tea.Msg) {
		switch v := m.(type) {
		case tea.BatchMsg:
			for _, cmd := range v {
				harvest(cmd())
			}
		case tea.Cmd:
			harvest(v())
		case VoiceHaruEventMsg:
			switch v.Kind {
			case "haru_said":
				said++
				if v.Text != "hey! hi!" {
					t.Fatalf("haru_said msg lost text: %q", v.Text)
				}
			case "stt_deaf":
				deaf++
				if v.Reason != "dial tcp: connect refused" {
					t.Fatalf("stt_deaf msg lost reason: %q", v.Reason)
				}
			}
		}
	}
	harvest(msg)
	if said != 1 || deaf != 1 {
		t.Fatalf("poll delivered haru_said=%d stt_deaf=%d, want 1/1 (non-haru kinds still skipped)", said, deaf)
	}

	// The apply path commits the payload rows (the status row source).
	m.ApplyHaruEvent(VoiceHaruEventMsg{Kind: "stt_deaf", At: "2026-11-29T10:01:00Z", Reason: "dial tcp: connect refused"})
	row := m.HaruEventRow()
	if row == nil || row.Kind != "stt_deaf" || row.Reason != "dial tcp: connect refused" {
		t.Fatalf("ApplyHaruEvent dropped the stt_deaf row (whitelist reverted?): %+v", row)
	}
	m.ApplyHaruEvent(VoiceHaruEventMsg{Kind: "haru_said", At: "2026-11-29T10:01:01Z", Text: "hey! hi!"})
	row = m.HaruEventRow()
	if row == nil || row.Kind != "haru_said" || row.Text != "hey! hi!" {
		t.Fatalf("ApplyHaruEvent dropped the haru_said row (whitelist reverted?): %+v", row)
	}
	// A non-family kind commits the ROW but never the leg state (delta-audit
	// D-7: the row is the last telemetry line of any kind; the leg flip is
	// still owned by haru_leg_attached alone).
	m.ApplyHaruEvent(VoiceHaruEventMsg{Kind: "heard", At: "2026-11-29T10:02:00Z", Text: "hi"})
	if got := m.HaruStatusLine(); got != "heard" {
		t.Fatalf("heard row did not commit (kind filter in ApplyHaruEvent back?): %q", got)
	}
	if m.LegAttached() {
		t.Fatal("a heard row must not flip the haru leg")
	}
}

// A haru_leg_attached ring row applied through the real Update entry
// flips the status-line leg to "local haru" — the HaruStatusToken
// shape (leaf 06 T1 pin) — and the status row becomes available.
// RED-PROOF (pin): without the App.Update haru case, ApplyHaruEvent is
// never reachable from the message loop and this state never lands.
func TestVoiceModelApplyHaruAttachFlipsLegAndRow(t *testing.T) {
	fake := newOpenFake()
	m := NewVoiceSessionModel(fake)
	if err := m.Start("eve", ""); err != nil {
		t.Fatalf("Start(eve) = %v", err)
	}
	if m.HaruEventRow() != nil {
		t.Fatal("HaruEventRow non-nil before any haru event")
	}

	m.ApplyHaruEvent(VoiceHaruEventMsg{
		Kind: "haru_leg_attached",
		At:   "2026-11-29T10:01:02Z",
	})
	line := m.StatusLine()
	want := "voice: eve (local haru, call call-1)"
	if line != want {
		t.Fatalf("StatusLine = %q, want %q (HaruStatusToken parity shape)", line, want)
	}
	row := m.HaruEventRow()
	if row == nil || row.Kind != "haru_leg_attached" || row.At != "2026-11-29T10:01:02Z" {
		t.Fatalf("HaruEventRow = %+v, want the attach row", row)
	}

	// A non-family row commits the ROW but leaves the LEG alone: the leg
	// column keeps naming the haru leg while the telemetry row moves on
	// (delta-audit D-7).
	m.ApplyHaruEvent(VoiceHaruEventMsg{Kind: "heard", At: "2026-11-29T10:02:00Z", Text: "hi"})
	if got := m.HaruStatusLine(); got != "heard" {
		t.Fatalf("heard row did not commit (kind filter in ApplyHaruEvent back?): %q", got)
	}
	if line := m.StatusLine(); line != want {
		t.Fatalf("StatusLine = %q, want %q (a non-haru row must not drop the haru leg)", line, want)
	}
}

// Stop clears the haru leg state with the call, but E-11 keeps the last
// telemetry row until the NEXT call starts (the call_ended line the shared
// renderer formats renders in the status bar after /voice stop); a fresh
// Start clears the row and the poll cursor reads from zero.
func TestVoiceModelStopClearsHaruState(t *testing.T) {
	fake := newOpenFake()
	m := NewVoiceSessionModel(fake)
	if err := m.Start("eve", ""); err != nil {
		t.Fatalf("Start(eve) = %v", err)
	}
	m.ApplyHaruEvent(VoiceHaruEventMsg{Kind: "haru_leg_attached", At: "2026-11-29T10:01:02Z"})
	if err := m.Stop(); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	if line := m.StatusLine(); line != "" {
		t.Fatalf("StatusLine after stop = %q, want empty", line)
	}
	if m.LegAttached() {
		t.Fatal("leg stayed attached after stop")
	}
	// E-11: the last row survives the stop so the chip is not swallowed
	// with the call; the next Start clears it.
	if row := m.HaruEventRow(); row == nil || row.Kind != "haru_leg_attached" {
		t.Fatalf("HaruEventRow after stop = %+v, want the last row kept until the next call", row)
	}
	// The cursor reset: the next poll (a fresh Start) reads from zero.
	if err := m.Start("eve", ""); err != nil {
		t.Fatalf("re-Start = %v", err)
	}
	if m.HaruEventRow() != nil {
		t.Fatal("HaruEventRow survived a new Start (stale row from the prior call)")
	}
	_ = m.PollHaruEvents()
	last := fake.calls[len(fake.calls)-1]
	if last.method != "voice.local.events" {
		t.Fatalf("last rpc call = %q, want voice.local.events", last.method)
	}
	if cur, _ := last.params["cursor"].(uint64); cur != 0 {
		t.Fatalf("cursor after re-start = %v, want 0 (reset with the call)", cur)
	}
}

// StartHaruPoll is a no-op command when idle, and a live command when
// a session is up.
func TestVoiceModelStartHaruPollGatesOnActive(t *testing.T) {
	fake := newOpenFake()
	m := NewVoiceSessionModel(fake)
	if m.StartHaruPoll() != nil {
		t.Fatal("StartHaruPoll armed with no live session")
	}
	if err := m.Start("eve", ""); err != nil {
		t.Fatalf("Start(eve) = %v", err)
	}
	if m.StartHaruPoll() == nil {
		t.Fatal("StartHaruPoll returned nil with a live session")
	}
}
