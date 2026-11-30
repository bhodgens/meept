// Package-level contract symbols for the provider-agnostic duplex-engine
// seam (plan docs/plans/20261129-haru-voice-leg master.md contract CH3,
// verbatim). Mirrors internal/voice/omni structurally: the package doc
// and the A2-style adapter-location placement statement live in doc.go —
// this file carries only the CH3 type block with doc comments citing
// the omni parallels and the frozen spike facts.
package haru

import (
	"context"
	"errors"
)

// ErrUnsupported mirrors omni.ErrUnsupported discipline: a capability
// probe returns it (never silently dropped) when this adapter tier
// lacks a capability. The speechcpp adapter exposes the full CH3
// surface, so nothing returns it today — the symbol pins the seam
// convention for future adapters (the omni precedent, C-O1 graceful
// degradation clause).
var ErrUnsupported = errors.New("haru: capability not supported by this adapter")

// EventKind is the SEMANTIC, protocol-agnostic event vocabulary (CH3,
// the omni EventKind mirror, A1 discipline): the speechcpp adapter maps
// Contract CA wire messages onto these kinds — never the reverse.
type EventKind string

const (
	// EventReady signals the session is usable — the CA "started" frame
	// was received after the flat start message.
	EventReady EventKind = "ready" // session usable (started frame received)
	// EventModelAudio carries Haru output audio: s16le 24k chunks
	// (CA: 3200 samples = 6400 bytes per 20 ms output frame).
	EventModelAudio EventKind = "model_audio" // Haru output audio, s16le 24k chunks
	// EventSelfText is a text-ahead token chunk (CA text events ride
	// AHEAD of their audio frame — frozen spike ordering).
	EventSelfText EventKind = "self_text" // text-ahead token chunk (CA text events)
	// EventInterrupted is user barge-in sensed on the duplex stream
	// (spike OQ4: the stream keeps listening during Haru speech).
	EventInterrupted EventKind = "interrupted" // user barge-in sensed (duplex listening)
	// EventClosed signals the session ended (CA end frame / wire error /
	// local Close); emitted exactly once per session (omni C-O8
	// terminal-event discipline).
	EventClosed EventKind = "closed" // session ended (end frame / error / close)
)

// Event is one semantic session event (CH3 verbatim; the omni Event
// mirror). Audio is valid on EventModelAudio, Text on EventSelfText,
// Err on EventClosed when error-ended.
type Event struct {
	Kind  EventKind
	Audio []byte // valid on EventModelAudio
	Text  string // valid on EventSelfText
	Err   error  // valid on EventClosed when error-ended
}

// SessionConfig carries the CA start-message fields (CH3 verbatim).
// Temperature is a FLAT start field (CA: NO nested options object —
// the live server rejects the nested shape; frozen spike pin).
type SessionConfig struct {
	Addr        string  // ws://host:port/v1/dialogue
	VoiceRef    string  // --add-voice me=<wav> value; "" = server default
	Card        string  // compact JSON per HaruCardConfig; "" = none
	Temperature float64 // start-message flat field (CA: NO nested options object)
	Language    string
}

// Session is one live duplex dialogue with the Haru engine (CH3
// verbatim; the omni Session mirror).
//
// CONCURRENCY CONTRACT (leaf 02 notes): safe for ONE driver goroutine
// (the pipeline leg) calling Connect/Feed/Duck/Resume/Close, plus the
// session-internal read pump. Events() is consumed by the same driver
// or a single dedicated consumer goroutine; the channel is
// drop-oldest buffered, so a slow consumer never blocks the pump
// (monitor-tap discipline).
type Session interface {
	// Connect dials the WS, sends the FLAT start message, and waits
	// for the "started" reply (CA).
	Connect(ctx context.Context, cfg SessionConfig) error
	// Feed writes one L16@16k 20 ms chunk; the server accepts 16k
	// natively and resamples to its 24k output side (spike OQ1).
	// Paced by the CALLER.
	Feed(ctx context.Context, userPCM []byte) error
	// Duck mutes model audio AND switches the feed to zero-payload
	// frames (listener protection; spike OQ2: stopping the feed alone
	// does not silence Haru, so the frame loop must keep pacing).
	Duck(ctx context.Context) error
	// Resume un-mutes and resumes the real feed (both Duck halves
	// restore).
	Resume(ctx context.Context) error
	// Events streams semantic events; buffered >=64, drop-oldest on
	// overflow with a WARN counter — no blocking on a slow consumer.
	Events() <-chan Event
	// Close performs the polite CA hang_up then socket close; exactly
	// one EventClosed is emitted and the read pump is joined.
	Close() error
}

// Adapter is the registry-mountable engine adapter (CH3 verbatim; the
// omni Adapter mirror, R1 registry inversion).
type Adapter interface {
	// Name is the registry key — "speechcpp" for the CA adapter.
	Name() string
	// NewSession builds a fresh Session for the engine at addr (the
	// cmd-side factory mount shape, omni_leg.go precedent).
	NewSession(addr string) Session
}

// Register and Lookup live in registry.go (CH3: init-time registration,
// panic on duplicate — the omni registry precedent, C-O1 R1).
// Consumers per CH3: leaf 03 (addr producer), leaf 04 (session driver).
