package omni

import (
	"context"
	"errors"
)

// Package-level contract symbols for the provider-agnostic realtime-omni
// session seam (master.md contract C-O1; owner decisions R1/R5). The
// package doc and the A2 adapter-location placement statement live in
// doc.go — this file carries only the C-O1 type block, verbatim, with
// doc comments citing master contract IDs.

// InjectMode selects how InjectText presents a director reply to the
// hosted model (C-O1; R3 inject modes).
type InjectMode string

const (
	// InjectParaphrase appends a text turn; the model voices it in its
	// own words.
	InjectParaphrase InjectMode = "paraphrase" // append text turn; model voices it in its own words
	// InjectVerbatim requires the reply be spoken exactly (mechanism per
	// the frozen research contract).
	InjectVerbatim InjectMode = "verbatim" // reply must be spoken exactly (mechanism per frozen research contract)
)

// VADMode selects the turn-endpointing mode (C-O1).
type VADMode string

const (
	// VADServer is vendor automatic VAD.
	VADServer VADMode = "server" // vendor automatic VAD
	// VADSemantic is the qwen3.8 semantic_vad class, when the tier
	// supports it.
	VADSemantic VADMode = "semantic" // qwen3.8 semantic_vad class, when the tier supports it
	// VADManual is push-to-talk: the caller commits turns (qwen
	// turn_detection:null).
	VADManual VADMode = "manual" // push-to-talk: caller commits turns (qwen turn_detection:null)
)

// ErrUnsupported is returned (never silently dropped) when a capability
// is missing on this adapter/session tier — the graceful-degradation
// clause of A1 (C-O1). Callers (the child leg) probe once post-Connect
// and log `omni capability duck=<bool> semantic_vad=<bool>` (O2).
var ErrUnsupported = errors.New("omni: capability not supported by this adapter")

// EventKind is the SEMANTIC, protocol-agnostic event vocabulary (A1;
// C-O1). Vendor adapters map their protocol's messages onto these kinds
// — never the reverse.
type EventKind string

const (
	// EventReady signals the session is usable; it is re-emitted after
	// each successful auto-resume (C-O8).
	EventReady EventKind = "ready" // session usable; re-emitted after each successful auto-resume (C-O8)
	// EventAudioChunk carries model output audio (native rate; see
	// FROZEN-BY-RESEARCH).
	EventAudioChunk EventKind = "audio_chunk" // model output audio (native rate; see FROZEN-BY-RESEARCH)
	// EventTurnStart means hosted VAD detected user speech.
	EventTurnStart EventKind = "turn_start" // hosted VAD detected user speech
	// EventInterimTranscript is a streaming user partial
	// (Role user, Final=false).
	EventInterimTranscript EventKind = "interim_transcript" // streaming user partial (Role user, Final=false)
	// EventTurnFinal closes the user turn: user turn text FINAL
	// (Role user, Text, Final=true).
	EventTurnFinal EventKind = "turn_final" // user turn text FINAL (Role user, Text, Final=true) — closes the user turn
	// EventAssistantTranscript is an assistant-side transcript segment
	// (Role assistant; Final=finished per C-O9).
	EventAssistantTranscript EventKind = "assistant_transcript" // assistant-side transcript segment (Role assistant; Final=finished per C-O9)
	// EventInterrupted is user barge-in; the adapter already flushed
	// pending output.
	EventInterrupted EventKind = "interrupted" // user barge-in; adapter already flushed pending output
	// EventToolCall is a hosted model tool request (ID+Name+parsed Args)
	// on the C-O7 vendor-native route.
	EventToolCall EventKind = "tool_call" // hosted model requests a tool (ID+Name+parsed Args) — C-O7 vendor-native route
	// EventToolCallCancelled means the vendor cancelled pending tool
	// calls (CancelledIDs).
	EventToolCallCancelled EventKind = "tool_call_cancelled" // vendor cancelled pending tool calls (CancelledIDs)
	// EventGoAway means the vendor plans to drop the connection; the
	// ReconnectBy deadline (C-O8) is set when the vendor gives one.
	EventGoAway EventKind = "go_away" // vendor plans to drop the connection; ReconnectBy deadline (C-O8)
	// EventError reports a session error (Event.Err).
	EventError EventKind = "error"
	// EventClosed reports the session ended.
	EventClosed EventKind = "closed"
)

// Event is one semantic event from an omni session (C-O1). Which fields
// are populated depends on Kind; the per-kind comments on the EventKind
// consts above pin the mapping.
type Event struct {
	Kind EventKind
	// Role is "user" | "assistant" | "".
	Role  string
	Text  string
	Final bool
	// Audio is s16le PCM at NegotiatedOutputRate() when
	// Kind==EventAudioChunk — the child resamples by FACT (this rate),
	// never by assumption.
	Audio []byte // s16le PCM at adapter.NegotiatedOutputRate() when Kind==EventAudioChunk
	// ID is the ToolCall id.
	ID string // ToolCall id
	// Name is the ToolCall tool name.
	Name string // ToolCall tool name
	// Args are the ToolCall arguments (raw JSON; parsing is the
	// caller's).
	Args []byte // ToolCall arguments (raw JSON; parse is the caller's)
	// CancelledIDs lists tool calls the vendor cancelled
	// (EventToolCallCancelled).
	CancelledIDs []string // ToolCallCancelled
	// ReconnectBy is the GoAway unix-ms deadline the vendor gave
	// (0 = unknown).
	ReconnectBy int64 // GoAway: unix ms deadline the vendor gave (0 = unknown)
	Err         error
}

// SessionConfig carries the per-session vendor settings resolved from
// the C-O2 keys line (C-O1).
type SessionConfig struct {
	Vendor, Model, BaseURL, APIKey string
	SystemInstruction              string
	// VoiceID is the vendor voice/clone id — FROZEN-BY-RESEARCH per
	// vendor (Gemini preset; qwen clone per Q-O1).
	VoiceID string // vendor voice/clone id — FROZEN-BY-RESEARCH per vendor (Gemini preset; qwen clone per Q-O1)
}

// Session is the provider-agnostic realtime-omni session (C-O1; R1).
// ADAPTERS OWN RECONNECTS: reconnect/resume handling (including the
// C-O8 go_away deadline) never surfaces as a caller-visible failure —
// EventReady re-arms after each successful auto-resume. No goroutines
// are owned by this package; adapters own their own I/O loops.
type Session interface {
	// Connect dials the vendor session with cfg (same semantics as the
	// pre-amendment Start).
	Connect(ctx context.Context, cfg SessionConfig) error // was Start; same semantics
	// SendAudio feeds one mic chunk: 16kHz s16le mono, 640-byte/20ms
	// chunks (the child's native mic framing, C-O6). The ADAPTER
	// resamples to its own vendor input rate if it differs (A1).
	SendAudio(pcm16le []byte) error // 16kHz s16le mono, 640-byte/20ms chunks (child's native mic framing); the ADAPTER resamples to its own input rate if its vendor differs (A1)
	// AppendTurn appends a mid-session text turn (a paraphrase director
	// line; role is explicit per vendor; interrupt is the
	// barge-in-now flag where the vendor supports turn_complete
	// semantics).
	AppendTurn(role, text string, interrupt bool) error // mid-session text turn append (paraphrase director line; role explicit per vendor, interrupt=barge-in-now flag where the vendor supports turn_complete semantics)
	// InjectText is the director-reply entry point; each adapter maps
	// mode onto its own frozen shape (paraphrase = AppendTurn-shaped
	// append; verbatim = the C-O5 mechanism).
	InjectText(text string, mode InjectMode) error // director reply entry (was the pre-amendment single method; each adapter maps mode -> its own frozen shape: paraphrase=AppendTurn-shaped append, verbatim=C-O5 mechanism)
	// Interrupt barges in on current output.
	Interrupt() error
	// SetVADMode switches turn endpointing; ErrUnsupported when the
	// tier lacks the mode (graceful-degradation clause).
	SetVADMode(m VADMode) error // ErrUnsupported when the tier lacks the mode (graceful-degradation clause)
	// Duck is the output-duck control (hybrid C-O5 path); ErrUnsupported
	// where the vendor has no equivalent — the caller degrades to
	// Interrupt()+splice per C-O5.
	Duck(muted bool) error // output-duck control (hybrid C-O5 path); ErrUnsupported where the vendor has no equivalent — caller degrades to Interrupt()+splice per C-O5
	// Close tears the session down.
	Close() error
	// NegotiatedOutputRate reports the output PCM rate in Hz, valid
	// after Connect. It exists so the child resamples by FACT, never by
	// assumption (Gemini Live 24000 confirmed-by-docs; qwen rate frozen
	// by 00b Q-O3).
	NegotiatedOutputRate() int // Hz, set after Connect (Gemini Live 24000 confirmed-by-docs; qwen rate frozen by 00b Q-O3)
}

// Adapter is a named omni vendor adapter (C-O1; R1 registry inversion).
// Implementations live CHILD-SIDE per the A2 placement pin (doc.go).
type Adapter interface {
	// Name is the registry key, equal to the keysWire omni_vendor value.
	Name() string // registry key, == keysWire omni_vendor value
	// NewSession constructs a fresh Session.
	NewSession() (Session, error)
}

// EventSource is the OPTIONAL event-delivery capability a Session
// exposes (orchestrator gate-review delta 2026-11-29, branch 02/00T
// finding): C-O1's method set carries no accessor, so callers probe the
// narrow interface (the repo's rumbleFlusher idiom — a type assert,
// never a compile dependency). The channel delivers C-O1 events until
// Close; it must never be nil after a successful Connect (the gate pins
// this). Consumers: the child omni leg pump (branch 03) and the e2e
// suites (branch 06). Adapters that deliver events by callback instead
// of channel simply do not implement EventSource; the seam stays
// optional by contract.
type EventSource interface {
	Events() <-chan Event
}
