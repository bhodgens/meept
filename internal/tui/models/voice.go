package models

// voice.go - the TUI voice session model (local-leg leaf 13a, T2/T3).
//
// /voice eve opens a local call for employee eve over the RPC control
// plane (voice.local.open / voice.local.end / voice.local.status, leaf
// 08) and the status line renders the live call + leg; /voice stop ends
// it; /voice list shows the both-legs table. NO AUDIO CODE LIVES HERE:
// internal/voice transitively imports internal/tui (activity -> rpc),
// so the concrete leaf 08 audio shim (voice.RawMicCapture /
// voice.SpeakerSink) cannot be constructed in this package. Instead the
// model takes a VoiceAudioDialer seam - the cmd/meept wiring injects a
// func that dials both pair sockets with the shim (the exact wiring
// cmd/meept/voice.go runVoiceLocalLive uses). A nil dialer is the
// control-only posture: open/end/status work with no audio attached
// (headless hosts, tests).
//
// Deviation note (leaf 13a T4): none - this file implements the spec
// verbatim; the dialer seam is the required consequence of the
// package cycle documented above. Spec: docs/plans/20261106-voice-local-leg/13a-tui-voice.md

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
)

// VoiceAudioSession is one live audio attachment (both pair sockets
// dialed, mic + speaker running). Stop tears the shim down (capture
// closed, sink flushed and released); it must be safe to call once -
// the model calls it exactly once per session.
type VoiceAudioSession interface {
	Stop() error
}

// VoiceAudioDialer attaches the client audio shim to the open call's
// pair sockets. The daemon-side shape comes from voice.local.open
// (CL8): in_path carries the mic, out_path the speaker. cmd/meept
// builds the concrete dialer from voice.NewRawMicCapture +
// voice.NewSpeakerSink (leaf 08); tests inject fakes.
type VoiceAudioDialer func(inPath, outPath string) (VoiceAudioSession, error)

// voiceCallStatus mirrors the voice.local.status row shape (CL8,
// contact-display leaf 02 swap) for the /voice list table.
type voiceCallStatus struct {
	CallID        string `json:"call_id"`
	EmployeeID    string `json:"employee_id"`
	TargetName    string `json:"target_name"`
	TargetDisplay string `json:"target_display"`
	SinceRFC3339  string `json:"since_rfc3339"`
	Leg           string `json:"leg"`
	// Deprecated: the raw target. A contact-display daemon never fills
	// it for phone legs (O4) and local-leg rows carry their verbatim
	// "local:<label>" here too (leaf 02). Read ONLY as a render fallback
	// for old servers / local-leg labels — never for routing.
	Target string `json:"target"`
}

// targetDisplay picks the row's render string (contact-display leaf 03,
// master O1): the boundary-resolved display first, then the name, then
// the legacy raw target (non-empty = an old server or a local-leg
// label), else "unknown". NO client-side resolution or number
// formatting — this is pure field preference.
func (c voiceCallStatus) targetDisplay() string {
	if c.TargetDisplay != "" {
		return c.TargetDisplay
	}
	if c.TargetName != "" {
		return c.TargetName
	}
	if c.Target != "" {
		return c.Target
	}
	return "unknown"
}

// voiceStatusResult mirrors the voice.local.status envelope (CL8).
type voiceStatusResult struct {
	Calls []voiceCallStatus `json:"calls"`
}

// voiceOpenResult mirrors the voice.local.open result (CL8).
type voiceOpenResult struct {
	CallID    string `json:"call_id"`
	InPath    string `json:"in_path"`
	OutPath   string `json:"out_path"`
	SessionID string `json:"session_id"`
}

// voiceEventRow mirrors the voice.local.events wire row (rpc.
// VoiceCallEvent shape: seq/kind/at/text/words/ms/reason) — the SAME
// row type every other voice kind renders from (the CLI's voiceEventRow
// in cmd/meept/voice.go). The seven haru engine kinds arrive name-only
// (C4: text/words/ms stay empty); the reason field is populated on
// haru_resume, the text field on haru_said (wave2 fix W2-A-5 — both
// payload kinds arm the TUI status path too). Future ring kinds pass
// through with their raw kind name.
type voiceEventRow struct {
	Seq    uint64 `json:"seq"`
	Kind   string `json:"kind"`
	At     string `json:"at"`
	Text   string `json:"text"`
	Words  int    `json:"words"`
	Ms     int64  `json:"ms"`
	Reason string `json:"reason"`
	// Source is the additive speaker/voice attribution on said rows
	// (clip | qwen3 | qwen3/<voice_id>); old daemons omit it.
	Source string `json:"source"`
}

// voiceEventsResult mirrors the voice.local.events result envelope.
// Cursor is the highest seq returned (daemon echo semantics: advance by
// assignment); found=false for a ring-less call.
type voiceEventsResult struct {
	CallID string          `json:"call_id"`
	Events []voiceEventRow `json:"events"`
	Cursor uint64          `json:"cursor"`
	Found  bool            `json:"found"`
}

// VoiceHaruEventMsg is the bubbletea message the voice session model
// emits for ONE voice.local.events ring row (plan 20261129-haru-voice-leg
// leaf 06 T3 wiring half; bughunt 2026-11-30 H14c residual; wave2 fix
// W2-A-5 added the two payload kinds).
//
// EVERY ring kind rides this message (delta-audit D-7): the GUI's feed
// renders all of them, and the TUI status bar renders the last one of any
// kind — the poll used to drop non-haru kinds, so a TUI operator saw
// nothing of the turn-taking/heard/said stream the GUI showed. The fields
// are the RAW ring row; the render happens in App.Update through the
// parity-pinned renderers (internal/tui/voice_feed.go dispatches to
// voicetelemetry.Line and the haru/omni family renderers — this package
// cannot import package tui, so no Line rides the message). Removing the
// case from App.Update removes the render (the red-proof contract).
type VoiceHaruEventMsg struct {
	// Kind is the raw ring kind (heard, turn_final, haru_leg_attached, ...).
	Kind string
	// At is the ring stamp (RFC3339Nano; the renderer takes the time part).
	At string
	// Text rides heard / prompt_dispatch / said / haru_said / the prompt*
	// kinds (the words the operator needs to see).
	Text string
	// Words and Ms ride the turn-timing kinds (prompt_dispatch, turn_final,
	// stt_final, model_final, voice_play) — the CLI/GUI lines print them.
	Words int
	Ms    int64
	// Reason rides haru_resume / omni_leg_closed (lowercase suffix),
	// stt_deaf (the permanent STT-stream open failure), the floor/park/
	// backchannel kinds and call_ended.
	Reason string
	// Source is the additive speaker attribution on said rows.
	Source string
}

// isHaruVoiceEventKind reports whether a ring kind belongs to the haru
// status family (the seven name-only haru engine telemetry kinds, leaf
// 04 CH5) plus the two payload kinds haru_said (self-text speech) and
// stt_deaf (permanent STT-stream failure) — the same nine kinds the
// CLI's voiceEventRender draws (cmd/meept/voice.go) and the Dart
// mirror renders (voice_service.dart voiceEventLine). The seven-name
// set is frozen (a rename must land in internal/tui/haru_status.go and
// the Dart mirror together); the two payload kinds ride the SAME C3
// additive convention (internal/voiceframe/frame.go) and carry Text /
// Reason, not card material — C4 governs engine internals, not the
// model's spoken words. The predicate drives the poll-side early commit
// (the leg column flips without waiting for the Update hop); it is NOT a
// delivery filter — every ring kind is delivered and committed (delta-
// audit D-7).
func isHaruVoiceEventKind(kind string) bool {
	switch kind {
	case tuiHaruKindAttached, tuiHaruKindDuckStart, tuiHaruKindDuckEnd,
		tuiHaruKindInjectDone, tuiHaruKindDuckCapReengaged,
		tuiHaruKindResume, tuiHaruKindPoolUnavailable,
		tuiHaruKindSaid, tuiHaruKindSttDeaf, tuiOmniKindLegClosed:
		return true
	}
	return false
}

// Kind constants mirrored from internal/tui (package tui cannot be
// imported here: internal/tui imports internal/tui/models — one-way).
// The haru_status_test.go parity pin holds the two spellings together.
// The last two are the payload kinds (wave2 fix W2-A-5): haru_said
// carries Haru's self-text speech, stt_deaf the permanent STT-stream
// failure reason — both also ride the ring and the TUI status path.
const (
	tuiHaruKindAttached         = "haru_leg_attached"
	tuiHaruKindDuckStart        = "haru_duck_start"
	tuiHaruKindDuckEnd          = "haru_duck_end"
	tuiHaruKindInjectDone       = "haru_inject_done"
	tuiHaruKindDuckCapReengaged = "haru_duck_cap_reengaged"
	tuiHaruKindResume           = "haru_resume"
	tuiHaruKindPoolUnavailable  = "haru_pool_unavailable"
	tuiHaruKindSaid             = "haru_said"
	tuiHaruKindSttDeaf          = "stt_deaf"
	// tuiOmniKindLegClosed mirrors tui.OmniKindLegClosed (bughunt
	// 2026-12-11 F5/M25): the hosted omni leg's terminal close — the
	// degrade marker the status row surfaces. It arms the SAME status
	// path (VoiceHaruEventMsg) but renders through OmniEventLine.
	tuiOmniKindLegClosed = "omni_leg_closed"
)

// VoiceSessionModel tracks the TUI's one local voice session. It is
// safe for concurrent use: RPC calls run on bubbletea command
// goroutines while the UI thread reads status.
type VoiceSessionModel struct {
	mu      sync.Mutex
	rpc     VoiceSessionRPC
	dialer  VoiceAudioDialer
	audio   VoiceAudioSession
	callID  string
	empID   string
	since   time.Time
	stopped bool
	// haru leg state (leaf 06 T3 wiring half): the leg column rendered
	// by StatusLine ("local" vs "local haru") once an attach event rode
	// the ring for THIS call, and the last rendered haru row (the
	// status row source). legAttached flips ONLY on a real
	// haru_leg_attached ring row; Stop clears it with the call.
	haruLegAttached bool
	lastHaruKind    string
	lastHaruAt      string
	lastHaruText    string
	lastWords       int
	lastMs          int64
	lastHaruReason  string
	lastSource      string
	// eventsCursor is the voice.local.events poll cursor for the live
	// call (highest seq already consumed). Reset to 0 by stopLocked
	// together with the call state.
	eventsCursor uint64
}

// VoiceSessionRPC is the RPC surface the model needs (satisfied by
// *tui.RPCClient; faked in tests).
type VoiceSessionRPC interface {
	Call(method string, params any) (json.RawMessage, error)
	IsConnected() bool
}

// NewVoiceSessionModel creates the model. A nil rpc is valid: every
// command reports the not-connected refusal (the same posture
// executeStatus uses for a nil client).
func NewVoiceSessionModel(rpc VoiceSessionRPC) *VoiceSessionModel {
	return &VoiceSessionModel{rpc: rpc}
}

// SetAudioDialer wires the audio shim dialer (leaf 08 reuse). Call
// once at construction time (App wiring); a nil dialer keeps the
// control-only posture.
func (m *VoiceSessionModel) SetAudioDialer(d VoiceAudioDialer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dialer = d
}

// Start opens a local session for employeeID over RPC and attaches the
// audio shim when the dialer is wired. An already-active session
// refuses (one live call per TUI). A dial failure rolls the open back
// with voice.local.end so the daemon never holds a ghost call. The RPC
// calls + JSON decode + audio attach are I/O and are done OUTSIDE the
// lock (mutexio rule): the needed handles (rpc, dialer) are snapshotted
// under the lock, the work runs unlocked, and committing the new call
// state re-takes the lock.
func (m *VoiceSessionModel) Start(employeeID, label string) error {
	m.mu.Lock()
	if m.callID != "" {
		m.mu.Unlock()
		return fmt.Errorf("voice: a session is already active (call %s); use /voice stop first", m.callID)
	}
	if employeeID == "" {
		m.mu.Unlock()
		return fmt.Errorf("voice: employee id is required (/voice eve)")
	}
	rpc := m.rpc
	dialer := m.dialer
	m.mu.Unlock()

	if rpc == nil || !rpc.IsConnected() {
		return fmt.Errorf("not connected to daemon")
	}
	req := map[string]any{"employee_id": employeeID}
	if label != "" {
		req["label"] = label
	}
	raw, err := rpc.Call("voice.local.open", req)
	if err != nil {
		return fmt.Errorf("voice.local.open: %w", err)
	}
	var open voiceOpenResult
	if err := json.Unmarshal(raw, &open); err != nil {
		// Roll the just-opened call back so the daemon never holds a
		// ghost call on a malformed envelope.
		_, _ = rpc.Call("voice.local.end", map[string]any{"call_id": open.CallID})
		return fmt.Errorf("voice.local.open: bad response: %w", err)
	}
	if open.CallID == "" {
		return fmt.Errorf("voice.local.open: daemon refused (no call id)")
	}
	// Audio attach (leaf 08 shim). Failure rolls the call back.
	var audio VoiceAudioSession
	if dialer != nil {
		audio, err = dialer(open.InPath, open.OutPath)
		if err != nil {
			_, _ = rpc.Call("voice.local.end", map[string]any{"call_id": open.CallID})
			return fmt.Errorf("voice: audio attach: %w", err)
		}
	}
	m.mu.Lock()
	m.audio = audio
	m.callID = open.CallID
	m.empID = employeeID
	m.since = time.Now()
	m.stopped = false
	m.mu.Unlock()
	return nil
}

// Stop ends the live session via voice.local.end and tears the audio
// shim down exactly once. Stopping an idle model is a no-op (the
// daemon's End is idempotent; the model does not even call it).
func (m *VoiceSessionModel) Stop() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stopLocked()
}

// stopLocked is the shared teardown (caller holds mu).
func (m *VoiceSessionModel) stopLocked() error {
	if m.callID == "" {
		return nil
	}
	if !m.stopped {
		m.stopped = true
		if m.audio != nil {
			_ = m.audio.Stop()
			m.audio = nil
		}
	}
	callID := m.callID
	m.callID = ""
	m.empID = ""
	m.since = time.Time{}
	// Haru leg state dies with the call (leaf 06 T3 wiring half): the
	// next Start starts from the plain cascade posture and a zero
	// cursor, and the status row drops the stale haru row.
	m.haruLegAttached = false
	m.lastHaruKind = ""
	m.lastHaruAt = ""
	m.lastHaruText = ""
	m.lastHaruReason = ""
	m.eventsCursor = 0
	if m.rpc == nil || !m.rpc.IsConnected() {
		return nil
	}
	if _, err := m.rpc.Call("voice.local.end", map[string]any{"call_id": callID}); err != nil {
		// The daemon may have reaped the call already; surface the
		// refusal but keep the model clean.
		return fmt.Errorf("voice.local.end: %w", err)
	}
	return nil
}

// PollHaruEvents is the bubbletea Cmd that issues ONE voice.local.events
// round-trip for the live call and returns a tea.BatchMsg of
// VoiceHaruEventMsg entries — one per ring row — plus the next
// poll tick when the session is still live. App.Update arms the first
// tick after a successful /voice start; the chain re-arms itself with
// a PACED tick (500 ms — the CLI poller's cadence) while Active()
// holds, so a stopped call ends the chain without any app-side
// bookkeeping. A nil rpc, a disconnected client, or a call that ended
// mid-flight returns nil (the chain stops quietly; the CLI's poller
// has the same best-effort posture). The synchronous re-poll is
// deliberately forbidden (the CLI poller's bounded cadence exists so
// a busy ring can never spin a goroutine into an RPC storm).
//
// The cursor persists on the model (per-call, monotonically advancing
// by assignment — the daemon echoes the request cursor when nothing
// new was returned). Malformed rows are skipped without failing the
// poll; EVERY well-formed kind is delivered (delta-audit D-7 — the
// TUI used to drop every non-haru kind, so the status bar could never
// show the heard/said/turn-taking lines the GUI feed renders).
func (m *VoiceSessionModel) PollHaruEvents() tea.Msg {
	m.mu.Lock()
	callID := m.callID
	rpc := m.rpc
	cursor := m.eventsCursor
	m.mu.Unlock()

	if callID == "" || rpc == nil || !rpc.IsConnected() {
		return nil
	}
	raw, err := rpc.Call("voice.local.events", map[string]any{
		"call_id": callID,
		"cursor":  cursor,
	})
	if err != nil {
		// Transient (teardown race, daemon restart): stop this chain
		// tick. The next Start re-arms; a UI-level retry is not worth
		// the error spam the CLI's poller explicitly avoids.
		return nil
	}
	var res voiceEventsResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil
	}

	m.mu.Lock()
	if res.Cursor > m.eventsCursor {
		m.eventsCursor = res.Cursor
	}
	m.mu.Unlock()

	var msgs []tea.Msg
	for _, ev := range res.Events {
		msg := VoiceHaruEventMsg{
			Kind:   ev.Kind,
			At:     ev.At,
			Text:   ev.Text,
			Words:  ev.Words,
			Ms:     ev.Ms,
			Reason: ev.Reason,
			Source: ev.Source,
		}
		// Haru-family rows also commit HERE, on the poll goroutine, so the
		// status-line leg flips without waiting for the Update hop; the
		// message still rides the batch for the render. Every other kind
		// commits in ApplyHaruEvent via Update (delta-audit D-7: no kind is
		// dropped any more — the CLI feed and the GUI render them all).
		if isHaruVoiceEventKind(ev.Kind) {
			m.ApplyHaruEvent(msg)
		}
		msgs = append(msgs, msg)
	}

	// Pace the next tick while the call lives (500 ms — the CLI
	// poller's cadence); a stopped call ends the chain here.
	if m.Active() {
		msgs = append(msgs, VoiceHaruPollTickMsg{})
	}
	if len(msgs) == 0 {
		return nil
	}
	cmds := make([]tea.Cmd, len(msgs))
	for i, msg := range msgs {
		cmds[i] = func() tea.Msg { return msg }
	}
	return tea.Batch(cmds...)
}

// VoiceHaruPollTickMsg is the paced re-arm marker: App.Update arms a
// 500 ms tick on it (the CLI poller's cadence) and the tick lands
// VoiceHaruPollDueMsg, which runs the next poll round. The pacing is
// owned by App.Update; the model never re-polls synchronously.
type VoiceHaruPollTickMsg struct{}

// VoiceHaruPollInterval is the haru poll chain's cadence — the CLI
// poller's voiceEventPollInterval (cmd/meept/voice.go, 500 ms).
const VoiceHaruPollInterval = 500 * time.Millisecond

// VoiceHaruPollDueMsg is the paced tick's landing marker: App.Update
// runs the next poll round on it (a no-op when no session is live).
type VoiceHaruPollDueMsg struct{}

// HandleHaruPollTick is the App-side re-arm for VoiceHaruPollTickMsg:
// the next poll command while a session is live (nil otherwise).
func (m *VoiceSessionModel) HandleHaruPollTick() tea.Cmd {
	if !m.Active() {
		return nil
	}
	return m.pollHaruTick
}

// pollHaruTick is the chain's re-arm command: one more poll round.
func (m *VoiceSessionModel) pollHaruTick() tea.Msg {
	return m.PollHaruEvents()
}

// StartHaruPoll arms the event-poll chain (App wiring): a no-op
// command when no session is live, so arming it unconditionally is
// safe.
func (m *VoiceSessionModel) StartHaruPoll() tea.Cmd {
	if !m.Active() {
		return nil
	}
	return m.pollHaruTick
}

// HaruStatusLine returns the kind of the last haru ring row this
// session consumed ("" when none — the status row simply does not
// render). Kept for the tests; the status bar reads HaruEventRow.
func (m *VoiceSessionModel) HaruStatusLine() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastHaruKind
}

// HaruEventRow returns the last ring row this session consumed of ANY
// kind (nil when none — the status bar renders no voice-telemetry
// element). The App renders it through the parity-pinned renderer family
// (VoiceTelemetryLine, internal/tui/voice_feed.go); the row itself can
// only reach the model through the real Update path (ApplyHaruEvent <-
// VoiceHaruEventMsg), so removing that case from App.Update removes both
// the row and the render.
func (m *VoiceSessionModel) HaruEventRow() *VoiceHaruEventMsg {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lastHaruKind == "" {
		return nil
	}
	return &VoiceHaruEventMsg{
		Kind:   m.lastHaruKind,
		At:     m.lastHaruAt,
		Text:   m.lastHaruText,
		Words:  m.lastWords,
		Ms:     m.lastMs,
		Reason: m.lastHaruReason,
		Source: m.lastSource,
	}
}

// ApplyHaruEvent is the Update-path entry the App forwards
// VoiceHaruEventMsg into: it records the row so the status bar renders
// it, and marks the leg attached on a real attach row (the StatusLine
// column switches to "local haru"). EVERY kind commits (delta-audit D-7)
// — the row is the last telemetry line of any kind, exactly the coverage
// the CLI feed and the GUI's event list have. The rendered line itself
// comes from the parity-pinned renderer family in App.Update; this method
// only commits the model state the row derives from. An empty kind is the
// one rejection: it carries nothing to render.
func (m *VoiceSessionModel) ApplyHaruEvent(msg VoiceHaruEventMsg) {
	if msg.Kind == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if msg.Kind == tuiHaruKindAttached {
		m.haruLegAttached = true
	}
	m.lastHaruKind = msg.Kind
	m.lastHaruAt = msg.At
	m.lastHaruText = msg.Text
	m.lastWords = msg.Words
	m.lastMs = msg.Ms
	m.lastHaruReason = msg.Reason
	m.lastSource = msg.Source
}

// Teardown is the app-quit hook: ends a live call if one is active,
// no-op when idle.
func (m *VoiceSessionModel) Teardown() {
	m.mu.Lock()
	defer m.mu.Unlock()
	_ = m.stopLocked()
}

// Active reports whether a session is live.
func (m *VoiceSessionModel) Active() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.callID != ""
}

// LegAttached reports whether a real haru_leg_attached ring row flipped the
// leg column for the live call (delta-audit D-7 pin: no other kind may).
func (m *VoiceSessionModel) LegAttached() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.haruLegAttached
}

// CallID returns the live call id ("" when idle).
func (m *VoiceSessionModel) CallID() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.callID
}

// Employee returns the live session's employee id ("" when idle).
func (m *VoiceSessionModel) Employee() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.empID
}

// StatusLine renders the status-bar token for a live session: the
// employee, the leg, and the call id, lowercase per the repo UI rule.
// A session whose ring produced a haru_leg_attached event renders the
// haru leg name ("local haru") instead of plain "local" — the exact
// token shape HaruStatusToken pins (internal/tui/haru_status.go).
// Empty when idle (the status bar shows nothing extra).
func (m *VoiceSessionModel) StatusLine() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.callID == "" {
		return ""
	}
	leg := "local"
	if m.haruLegAttached {
		leg = "local haru"
	}
	return fmt.Sprintf("voice: %s (%s, call %s)", m.empID, leg, m.callID)
}

// List renders the /voice list table from the voice.local.status
// snapshot (both legs). The daemon's status handler never returns a
// nil calls list (CL8), and a nil fake still marshals to null which
// unmarshals to nil - both render the empty text.
func (m *VoiceSessionModel) List() (string, error) {
	if m.rpc == nil || !m.rpc.IsConnected() {
		return "", fmt.Errorf("not connected to daemon")
	}
	raw, err := m.rpc.Call("voice.local.status", map[string]any{})
	if err != nil {
		return "", fmt.Errorf("voice.local.status: %w", err)
	}
	var res voiceStatusResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", fmt.Errorf("voice.local.status: bad response: %w", err)
	}
	if len(res.Calls) == 0 {
		return "no live voice calls.", nil
	}
	var b strings.Builder
	b.WriteString("leg      call       employee   target       since\n")
	b.WriteString("---------------------------------------------------\n")
	for _, c := range res.Calls {
		leg := c.Leg
		if leg == "" {
			leg = "phone"
		}
		since := c.SinceRFC3339
		if since == "" {
			since = "-"
		}
		fmt.Fprintf(&b, "%-8s %-10s %-10s %-12s %s\n", leg, c.CallID, c.EmployeeID, c.targetDisplay(), since)
	}
	return strings.TrimRight(b.String(), "\n"), nil
}
