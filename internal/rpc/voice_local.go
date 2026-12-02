package rpc

// voice_local.go - the voice.local.* RPC surface (local-leg plan CL8,
// leaf 08): voice.local.open / voice.local.end / voice.local.status, plus
// voice.local.events (operator telemetry: poll a per-call event ring).
//
// The handler is SEAM-BASED (func fields, not voice types): internal/rpc
// must not import internal/voice - the voice package imports activity,
// which already imports rpc, so a direct edge closes the cycle. The
// daemon wiring adapts *voice.LocalLeg onto VoiceLocalSeams
// (registerVoiceLocalRPC); a nil/unwired leg registers the zero seams
// and every method refuses with the named disabled-leg error.
//
// CL8 shapes (updated by the contact-display tree, leaf 02 §4):
//
//	voice.local.open   req {employee_id, label} -> {call_id, in_path, out_path, session_id}
//	voice.local.end    req {call_id}            -> {ok}
//	voice.local.status req {}                   -> {calls:[{call_id, employee_id, target_name, target_display, since_rfc3339, leg}]}
//	voice.local.events req {call_id, cursor?, limit?}
//	                   -> {call_id, events:[{seq, kind, at, text?, words?, ms?, reason?}], cursor, truncated?, found}
//	voice.local.transcript req {call_id}
//	                   -> {call_id, employee_id, session_id, lines:[{role,text,at}], found}
//
// Named refusals: ErrVoiceLocalDisabled (leg unwired/disabled),
// ErrVoiceLocalUnknownEmployee (no such employee - checked BEFORE the
// open seam so a typo never opens a call), ErrVoiceLocalBusy /
// ErrVoiceLocalDuplicate (registry rules, surfaced from the seam).
// No audio over RPC (CL8): the open result carries the two pair socket
// PATHS the client dials; nothing else.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// Named refusals (CL8). Wrapped with %w by the handlers; the daemon
// adapter maps voice.ErrLocalDisabled etc. onto these via errors.Is.
var (
	ErrVoiceLocalDisabled = errors.New("voice: local leg is disabled")
	// ErrVoiceLocalUnknownEmployee covers BOTH an empty employee_id and
	// an id with no employee row: the leg refuses before any side
	// effect either way.
	ErrVoiceLocalUnknownEmployee = errors.New("voice: unknown employee")
	// ErrVoiceLocalBusy / ErrVoiceLocalDuplicate mirror the registry's
	// shared cross-leg rules (CL6): over capacity / employee already
	// live, and a live call to the same target.
	ErrVoiceLocalBusy      = errors.New("voice: call registry busy (over capacity or employee already live)")
	ErrVoiceLocalDuplicate = errors.New("voice: a live call to this target already exists")
	// ErrVoiceLocalUnknownCall is End on a call this leg never opened
	// (double End is the idempotent ok=true, never this error).
	ErrVoiceLocalUnknownCall = errors.New("voice: unknown call")
)

// VoiceLocalTimingOverrides are PER-CALL timing overrides for one
// voice.local.open. Pointer fields so absent (nil) is distinguishable from
// an explicit 0: absent means "no override, use the exact config/current
// behavior"; a non-nil pointer replaces the resolved value on the keys
// frame for this call only. Seam-typed (internal/rpc never imports voice).
type VoiceLocalTimingOverrides struct {
	TurnConfirmMs      *int `json:"turn_confirm_ms,omitempty"`
	SmartTurnMode      *int `json:"smart_turn_mode,omitempty"`
	DeepgramEndpointMs *int `json:"deepgram_endpoint_ms,omitempty"`
}

// VoiceLocalOpen is the voice.local.open result (CL8 verbatim). The
// paths are the audio-pair unix socket files under $MEEPT_HOME/voice/sock
// the client dials (mic writes to in_path, speaker reads from out_path).
//
// EvPath (omitempty, byte-compatible for old clients) is the daemon's
// CONTROL listener for the barge-in clear lane (bughunt 2026-11-11
// defect 1): a unix socket carrying JSON-lines ({"event":"clear"}),
// NEVER PCM — the pair sockets stay raw-audio-only by contract. An
// empty/absent EvPath = an old daemon or a degraded lane: the client
// keeps today's playback behavior (the ghost tail stays), never a crash.
type VoiceLocalOpen struct {
	CallID    string `json:"call_id"`
	InPath    string `json:"in_path"`
	OutPath   string `json:"out_path"`
	SessionID string `json:"session_id"`
	EvPath    string `json:"ev_path,omitempty"`
}

// VoiceLocalEndResult is the voice.local.end result (CL8).
type VoiceLocalEndResult struct {
	OK bool `json:"ok"`
}

// VoiceCallStatus is one live call row (CL8). Leg is "phone" or
// "local"; status lists BOTH legs (the registry's live snapshot), so a
// client can show the whole voice state from one method.
//
// DISCLOSURE RULE (contact-display master O1/O4, leaf 02): a phone-leg
// row identifies the target through the boundary-resolved display pair —
// TargetName (contact name or "Unknown caller") and TargetDisplay
// (operator-safe, at most the last-4 form). The daemon fill NEVER
// populates the raw Target any more; the field survives ONLY as an
// omitempty legacy shim for old fake-driven tests and must not be read
// for routing (leaf 03 migrates the client renderers to the display
// pair). Local-leg rows carry the "local:<label>" string, which has no
// number in it.
type VoiceCallStatus struct {
	CallID        string `json:"call_id"`
	EmployeeID    string `json:"employee_id"`
	TargetName    string `json:"target_name"`
	TargetDisplay string `json:"target_display"`
	SinceRFC3339  string `json:"since_rfc3339"`
	Leg           string `json:"leg"`
	// Deprecated: never filled by the daemon since the leaf 02 swap
	// (O4 raw-number removal). Present so legacy test fixtures keep
	// compiling; empty values omit the key from the wire entirely.
	Target string `json:"target,omitempty"`
}

// VoiceLocalStatusResult is the voice.local.status result (CL8).
// Calls is never nil (empty list, not absent) so clients render "no
// live calls" from the same shape.
type VoiceLocalStatusResult struct {
	Calls []VoiceCallStatus `json:"calls"`
	// Opening status counts (bughunt 2026-11-30 P1-2): the daemon-side
	// opening prewarm passes feed these — OpeningTotal is every clip a
	// pass needed (hits + misses after dedup), OpeningCached the ones
	// already in the store at pass time. Zero until the first prewarm
	// pass runs (and zero when no voice wiring exists), so the TUI /
	// flutter "cached n/m" element renders real dispatch counts, never
	// a fabricated hit rate. Status snapshots only — not persisted.
	OpeningCached int `json:"opening_cached"`
	OpeningTotal  int `json:"opening_total"`
}

// VoiceCallEvent is one operator-telemetry ring entry (voice.local.events).
// The daemon's internal/voice telemetry ring is the producer; the RPC
// mirror stays seam-typed (internal/rpc never imports internal/voice).
// Kind is one of: heard, said, stt_final, model_final, voice_play,
// prompt_dispatch, prompt_held, prompt_released, prompt_dropped,
// turn_final, barge_in, call_ended, silence_deferred. Text is FULL for
// heard/said/stt_final/model_final/voice_play; a 40-rune truncated
// preview for prompt_dispatch and the prompt park lifecycle
// (prompt_held/prompt_released/prompt_dropped); absent for
// turn_final/barge_in/call_ended/silence_deferred. Words/Ms/Reason are
// kind-dependent (0/"" omitted).
type VoiceCallEvent struct {
	Seq  uint64 `json:"seq"`
	Kind string `json:"kind"`
	// At is RFC3339Nano (daemon clock); clients render the time part.
	At     string `json:"at"`
	Text   string `json:"text,omitempty"`
	Words  int    `json:"words,omitempty"`
	Ms     int64  `json:"ms,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Source is the additive speaker/voice attribution (voice
	// speaker-attribution improvement): said rows name the voice
	// (clip | qwen3 | qwen3/<voice_id>). Absent on old-daemon rows and
	// every other kind; the renderers fall back to the plain shapes.
	Source string `json:"source,omitempty"`
}

// VoiceLocalEventsResult is the voice.local.events result. Events is
// never nil (empty list, not absent). Cursor is the highest Seq returned,
// ECHOING the request cursor when nothing new was returned, so a client
// advances by assignment (cursor = res.Cursor) in both directions.
// Truncated reports ONLY genuine eviction (events between the request
// cursor and the ring's retained window were overwritten by newer rows -
// a slow poller lost them): the poller should note the gap, not treat it
// as an error. HasMore reports a limit-capped backlog (rows exist beyond
// the returned window; read again with the returned cursor).
type VoiceLocalEventsResult struct {
	CallID    string           `json:"call_id"`
	Events    []VoiceCallEvent `json:"events"`
	Cursor    uint64           `json:"cursor"`
	Truncated bool             `json:"truncated,omitempty"`
	HasMore   bool             `json:"has_more,omitempty"`
	Found     bool             `json:"found"`
}

// VoiceCallTranscriptLine is one stored call-transcript row
// (voice.local.transcript). Role is "user" (caller speech) or "assistant"
// (the employee's spoken reply); At is RFC3339 (store clock).
type VoiceCallTranscriptLine struct {
	Role string `json:"role"`
	Text string `json:"text"`
	At   string `json:"at"`
	// Source is the store's provenance stamp (C-O9, plan
	// 20261128-voice-omni-leg): "" = legacy cascade row, else
	// "cascade" | "omni-native" | "omni-injected". omitempty so
	// pre-omni rows and old consumers stay byte-identical.
	Source string `json:"source,omitempty"`
}

// VoiceLocalTranscriptResult is the voice.local.transcript result (the
// end-of-call transcript read the CLI prints). Lines is never nil (empty
// list, not absent). Found reports whether the call id exists in the
// store at all; an unknown/never-stored call is the empty envelope, never
// an error - the CLI print is best-effort by contract. EndedAt is the
// call's terminal timestamp (RFC3339, store clock); empty for a live or
// never-stored call. The CLI uses it to bound the FINAL transcript line's
// stop time (there is no "next line" to close it); an old daemon that
// omits it just renders that line start-only.
type VoiceLocalTranscriptResult struct {
	CallID     string                    `json:"call_id"`
	EmployeeID string                    `json:"employee_id"`
	SessionID  string                    `json:"session_id"`
	EndedAt    string                    `json:"ended_at,omitempty"`
	Lines      []VoiceCallTranscriptLine `json:"lines"`
	Found      bool                      `json:"found"`
}

// VoiceLocalSeams carries the daemon-side operations the handler calls.
// ALL fields optional: a nil field degrades THAT operation to the named
// refusal (never a panic, never "method not found"). The daemon wiring
// fills them from *voice.LocalLeg + the registry + the employee store;
// tests fill them with fakes.
type VoiceLocalSeams struct {
	// Open opens a local call. Registry refusals surface as mapped:
	// voice.ErrBusy -> ErrVoiceLocalBusy, voice.ErrDuplicateTarget ->
	// ErrVoiceLocalDuplicate, voice.ErrLocalDisabled ->
	// ErrVoiceLocalDisabled (the adapter wraps; errors.Is walks it).
	// openingText is the optional `text` param: it rides the open frame
	// so the setup-path keys emission can posture-scan the call's
	// first-known text (the R4/A5 omni gate); "" = absent.
	Open func(ctx context.Context, employeeID, label string, overrides VoiceLocalTimingOverrides, openingText string) (VoiceLocalOpen, error)
	// End ends one call. nil return = idempotent success (double End).
	// A foreign call id maps to ErrVoiceLocalUnknownCall.
	End func(callID, reason string) error
	// Status snapshots the live calls across BOTH legs (registry rows;
	// the local leg's live calls carry leg "local", phone rows "phone").
	Status func() []VoiceCallStatus
	// EmployeeExists reports whether employeeID names a real employee.
	// The concrete employee.Manager.GetEmployee returns
	// (nil, employee.ErrEmployeeNotFound) for unknown ids; the adapter
	// folds that onto (false, nil). An error here fails the open with
	// a wrapped plain error (infrastructure, not a named refusal).
	EmployeeExists func(ctx context.Context, employeeID string) (bool, error)
	// Events reads the operator-telemetry ring for one call: events with
	// Seq > cursor, capped at limit (limit <= 0 = server default).
	// truncated reports ONLY evicted backlog (rows the cursor points at
	// no longer exist); hasMore reports a limit-capped backlog; found
	// reports whether the call id has a ring (a ring-less read is an
	// empty list, never an error - the poller must stay quiet on
	// teardown races instead of erroring every tick).
	Events func(callID string, cursor uint64, limit int) (events []VoiceCallEvent, truncated bool, hasMore bool, found bool)
	// Transcript reads ONE call's stored transcript from the call store
	// (voice.local.transcript - the end-of-call print). Returns the
	// call's employee/session ids, its role-tagged lines, and its
	// terminal timestamp endedAt (RFC3339; empty for a live or unknown
	// call - the CLI uses it to bound the final line's stop time);
	// found=false for an unknown call id (empty envelope, never an
	// error). Nil seam (no store wired) answers the same empty envelope.
	Transcript func(ctx context.Context, callID string) (employeeID, sessionID, endedAt string, lines []VoiceCallTranscriptLine, found bool)
	// OpeningCounts snapshots the opening prewarm cache counters
	// (bughunt 2026-11-30 P1-2): (cached, total) rendered by the TUI /
	// flutter "cached n/m" element. Nil seam = (0, 0), the honest
	// "no producer wired" zero.
	OpeningCounts func() (cached, total int)
}

// VoiceLocalHandler serves voice.local.open / .end / .status.
type VoiceLocalHandler struct {
	seams VoiceLocalSeams
}

// NewVoiceLocalHandler constructs the handler. The zero VoiceLocalSeams
// (all nil) is the disabled-leg posture: every mutating method refuses
// with ErrVoiceLocalDisabled; status answers an empty list.
func NewVoiceLocalHandler(seams VoiceLocalSeams) *VoiceLocalHandler {
	return &VoiceLocalHandler{seams: seams}
}

// RegisterVoiceLocalMethods registers the methods on the server.
// Always registers (even with zero seams) so clients get the named
// disabled error instead of "method not found" - the acp.list posture.
func (h *VoiceLocalHandler) RegisterVoiceLocalMethods(server *Server) {
	if server == nil || h == nil {
		return
	}
	server.RegisterHandler("voice.local.open", h.handleOpen)
	server.RegisterHandler("voice.local.end", h.handleEnd)
	server.RegisterHandler("voice.local.status", h.handleStatus)
	server.RegisterHandler("voice.local.events", h.handleEvents)
	server.RegisterHandler("voice.local.transcript", h.handleTranscript)
}

// handleOpen implements voice.local.open (CL8). Order: parse -> gates
// (wired leg, employee exists) -> open seam. Zero side effects before
// every named refusal passes.
func (h *VoiceLocalHandler) handleOpen(ctx context.Context, params json.RawMessage) (any, error) {
	if h.seams.Open == nil {
		return nil, ErrVoiceLocalDisabled
	}
	var req struct {
		EmployeeID         string `json:"employee_id"`
		Label              string `json:"label"`
		Text               string `json:"text,omitempty"`
		TurnConfirmMs      *int   `json:"turn_confirm_ms"`
		SmartTurnMode      *int   `json:"smart_turn_mode"`
		DeepgramEndpointMs *int   `json:"deepgram_endpoint_ms"`
	}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, fmt.Errorf("voice.local.open: invalid parameters: %w", err)
		}
	}
	if req.EmployeeID == "" {
		return nil, fmt.Errorf("%w: employee_id is required", ErrVoiceLocalUnknownEmployee)
	}
	if h.seams.EmployeeExists != nil {
		ok, err := h.seams.EmployeeExists(ctx, req.EmployeeID)
		if err != nil {
			return nil, fmt.Errorf("voice.local.open: employee lookup: %w", err)
		}
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrVoiceLocalUnknownEmployee, req.EmployeeID)
		}
	}
	return h.seams.Open(ctx, req.EmployeeID, req.Label, VoiceLocalTimingOverrides{
		TurnConfirmMs:      req.TurnConfirmMs,
		SmartTurnMode:      req.SmartTurnMode,
		DeepgramEndpointMs: req.DeepgramEndpointMs,
	}, req.Text)
}

// handleEnd implements voice.local.end (CL8). A missing call_id refuses
// before the seam; the seam's nil return is the idempotent ok=true.
func (h *VoiceLocalHandler) handleEnd(_ context.Context, params json.RawMessage) (any, error) {
	if h.seams.End == nil {
		return nil, ErrVoiceLocalDisabled
	}
	var req struct {
		CallID string `json:"call_id"`
	}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, fmt.Errorf("voice.local.end: invalid parameters: %w", err)
		}
	}
	if req.CallID == "" {
		return nil, fmt.Errorf("%w: call_id is required", ErrVoiceLocalUnknownCall)
	}
	if err := h.seams.End(req.CallID, "rpc voice.local.end"); err != nil {
		return nil, err
	}
	return VoiceLocalEndResult{OK: true}, nil
}

// handleStatus implements voice.local.status (CL8): the live snapshot
// across both legs. Unwired status seam = empty envelope (the same
// disabled posture acp.list pins, query-shaped because status is safe).
func (h *VoiceLocalHandler) handleStatus(_ context.Context, _ json.RawMessage) (any, error) {
	res := VoiceLocalStatusResult{Calls: []VoiceCallStatus{}}
	if h.seams.Status != nil {
		rows := h.seams.Status()
		if rows == nil {
			rows = []VoiceCallStatus{}
		}
		res.Calls = rows
	}
	// Opening cache counts (P1-2): nil seam = 0/0 (no producer wired).
	if h.seams.OpeningCounts != nil {
		res.OpeningCached, res.OpeningTotal = h.seams.OpeningCounts()
	}
	return res, nil
}

// handleEvents implements voice.local.events (operator telemetry): one
// ring read for a single call since a cursor. Params
// {call_id, cursor?, limit?}; a missing call_id refuses with the named
// unknown-call error. Unwired seam / ring-less call = the empty envelope
// (found:false), never "method not found" and never an error - the CLI
// poller ticks every ~500 ms and a teardown race must not spam failures.
func (h *VoiceLocalHandler) handleEvents(_ context.Context, params json.RawMessage) (any, error) {
	var req struct {
		CallID string `json:"call_id"`
		Cursor uint64 `json:"cursor"`
		Limit  int    `json:"limit"`
	}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, fmt.Errorf("voice.local.events: invalid parameters: %w", err)
		}
	}
	if req.CallID == "" {
		return nil, fmt.Errorf("%w: call_id is required", ErrVoiceLocalUnknownCall)
	}
	res := VoiceLocalEventsResult{CallID: req.CallID, Events: []VoiceCallEvent{}, Cursor: req.Cursor}
	if h.seams.Events == nil {
		return res, nil
	}
	events, truncated, hasMore, found := h.seams.Events(req.CallID, req.Cursor, req.Limit)
	if events == nil {
		events = []VoiceCallEvent{}
	}
	res.Events = events
	res.Truncated = truncated
	res.HasMore = hasMore
	res.Found = found
	for _, ev := range events {
		if ev.Seq > res.Cursor {
			res.Cursor = ev.Seq
		}
	}
	return res, nil
}

// handleTranscript implements voice.local.transcript: one call's stored
// transcript (role-tagged lines) for the CLI's end-of-call print. Params
// {call_id}; a missing call_id refuses with the named unknown-call error.
// Unwired seam / unknown call = the empty envelope (found:false), never an
// error - the CLI read is best-effort like the telemetry poller.
func (h *VoiceLocalHandler) handleTranscript(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		CallID string `json:"call_id"`
	}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, fmt.Errorf("voice.local.transcript: invalid parameters: %w", err)
		}
	}
	if req.CallID == "" {
		return nil, fmt.Errorf("%w: call_id is required", ErrVoiceLocalUnknownCall)
	}
	res := VoiceLocalTranscriptResult{CallID: req.CallID, Lines: []VoiceCallTranscriptLine{}}
	if h.seams.Transcript == nil {
		return res, nil
	}
	emp, sess, endedAt, lines, found := h.seams.Transcript(ctx, req.CallID)
	if lines == nil {
		lines = []VoiceCallTranscriptLine{}
	}
	res.EmployeeID = emp
	res.SessionID = sess
	res.EndedAt = endedAt
	res.Lines = lines
	res.Found = found
	return res, nil
}
