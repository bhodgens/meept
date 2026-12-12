// Package voiceframe holds the voice sidecar frame codec shared by the
// daemon side (internal/voice) and the child side (internal/voicechild,
// cmd/meept-voice). Contract references (C1, C2) point at
// docs/plans/20261102-voice-sidecar/master.md.
//
// This package is deliberately dependency-free (stdlib only): neither side
// of the socket may drag the other's world in through the shared codec.
// jargo is never imported here (import pin, gate test T9).
package voiceframe

import (
	"encoding/json"
	"fmt"
)

// Frame is one line of JSON on the shared text socket. Every frame carries
// CallID so a single child connection can host N concurrent call pipelines.
//
// Last is *bool so an omitted "last" key (setup, interrupt, end) is
// distinguishable from an explicit false: only final prompts
// (last:true) start an employee turn.
//
// The JSON keys here are byte-exact per contract C1; a wrong key silently
// breaks the child.
type Frame struct {
	CallID     string `json:"call_id"`
	Event      string `json:"event"` // setup|prompt|interrupt|end|say|clear|played|open
	Text       string `json:"text,omitempty"`
	Last       *bool  `json:"last,omitempty"`
	From       string `json:"from,omitempty"`
	To         string `json:"to,omitempty"`
	Direction  string `json:"direction,omitempty"` // inbound|outbound
	Codec      string `json:"codec,omitempty"`     // L16|PCMU
	SampleRate int    `json:"sample_rate,omitempty"`
	Reason     string `json:"reason,omitempty"`

	// Per-call provider profile (local-leg plan CL1, additive). The daemon
	// sets these on the open frame; zero values are omitted, so existing
	// frames stay byte-identical on the wire.
	Local      bool   `json:"local,omitempty"`
	SttVendor  string `json:"stt_vendor,omitempty"`
	SttModel   string `json:"stt_model,omitempty"`
	TtsVendor  string `json:"tts_vendor,omitempty"`
	TtsModel   string `json:"tts_model,omitempty"`
	TtsVoice   string `json:"tts_voice,omitempty"`
	BargeInRms int    `json:"barge_in_rms,omitempty"`

	// Filler-clip cache (plan 20261113-filler-clips-and-context-warm,
	// Contract C3, ALL fields additive + omitempty). An old child ignores
	// clip_id/clip_render/clip_ready and falls back to live synth —
	// today's byte-identical behavior; an old daemon never sends them.
	//
	// ClipID rides a say frame: the 64-hex clipstore key of the pre-rendered
	// PCM for Text. Text stays the transcript source (R6): the clip is an
	// audio-only optimization, never a second speech path.
	ClipID string `json:"clip_id,omitempty"`
	// Clips carries the render list on a clip_render frame (daemon ->
	// child). Capped at 32 entries per frame per Contract C3; the daemon
	// shards larger pools across frames and the cap is enforced there.
	Clips []ClipSpec `json:"clips,omitempty"`
	// Key + OK are the clip_ready result fields (child -> daemon):
	// Key is the 64-hex clip key that was rendered (or found warm), OK
	// reports success. OK is *bool so an explicit false ("ok":false) is
	// distinguishable from an absent field, exactly like Last.
	Key string `json:"key,omitempty"`
	OK  *bool  `json:"ok,omitempty"`

	// LLM -> TTS sentence streaming (branch 02, CT8, additive + omitempty):
	// StreamSeq is the 1..N ordinal of a streamed say on one turn; LLMMs is
	// the dispatch -> first-complete-sentence latency on the first streamed
	// say. Both are zero on legacy (non-streamed) frames, so old children
	// ignore them and the wire shape is byte-identical.
	StreamSeq int   `json:"stream_seq,omitempty"`
	LLMMs     int64 `json:"llm_ms,omitempty"`

	// Omni director lane (plan 20261128-voice-omni-leg, C-O3 + A8, ALL
	// fields additive + omitempty). An old child ignores inject/said/
	// tool_call/tool_response as unknown events; an old daemon never
	// sends them; every frame WITHOUT the new fields stays byte-identical
	// (no mode/turn_seq/final keys on legacy lines).
	//
	// Mode rides an inject frame: the C-O1 wire string ("paraphrase" |
	// "verbatim") the hosted leg applies to the director reply.
	// TurnSeq rides an inject frame: the per-call monotonically
	// increasing DIRECTOR dispatch sequence (A8 stale-inject guard —
	// stamped on dispatch-derived injects only; scripted lanes omit it).
	// Final rides a said frame: the hosted assistant transcript segment's
	// completion flag — an explicit true for the finished segment, OMITTED
	// (not false) for a mid-segment update, per the additive omitempty
	// convention.
	Mode    string `json:"mode,omitempty"`
	TurnSeq int    `json:"turn_seq,omitempty"`
	Final   bool   `json:"final,omitempty"`
}

// ClipSpec is one {key,text} entry of a clip_render frame (Contract C3).
// The key is pre-computed by the daemon planner with the pinned C1
// formula; the child renders Text through its installed TTS provider and
// stores the result under Key — the child never recomputes the key.
type ClipSpec struct {
	Key  string `json:"key"`
	Text string `json:"text"`
}

// Text-socket event values (C1).
const (
	EventSetup     = "setup"
	EventPrompt    = "prompt"
	EventInterrupt = "interrupt"
	EventEnd       = "end"
	EventSay       = "say"
	EventClear     = "clear"

	// EventOpen is the daemon -> child open frame (local-leg plan CL1):
	// per call, at pipeline registration, for both legs. The child creates
	// the pipeline, dials the C2 audio pair, and answers with setup.
	EventOpen = "open"

	// EventPlayed is the child -> daemon end-of-turn audio marker (turn-final
	// drain fix): the child's playback worker sends exactly ONE played frame
	// (last:true) after the FINAL successful audioOut.Write of a last:true
	// say frame's stream, on the text socket. It is the audio-truth signal
	// that this turn's speech cannot produce any more PCM: the daemon arms
	// the splice's drain watch from this edge instead of blindly on the
	// turn_final TEXT edge, where the child still has queued sentences whose
	// inter-sentence synth gaps (measured 1.4-3.8 s) exceed the quiescence
	// window and fake a mid-reply drain (link-2fdc3f5fd8d81805: 10.94 s of
	// both-audible overlap). Older child binaries never send it; the
	// coordinator's fallback margin keeps bounding those.
	// Unknown-event decode tolerance means a daemon that predates this
	// constant drops the frame silently.
	EventPlayed = "played"

	// EventClipRender is the daemon -> child clip-warming request (Contract
	// C3, plan 20261113-filler-clips-and-context-warm): one frame carries
	// up to 32 Clips {key,text} specs the daemon's planner diffed against
	// the clip store. The child renders misses in the background (never on
	// the turn lane) and answers each spec with one EventClipReady frame.
	// An old child decodes the frame as an unknown event and drops it
	// silently (C3 back-compat).
	EventClipRender = "clip_render"

	// EventClipReady is the child -> daemon result of one clip_render
	// entry: {"call_id":"<ccid>","event":"clip_ready","key":"<64 hex>",
	// "ok":true|false}. ok:false means the render or store write failed;
	// the line stays playable via live synth (the clip path never fails
	// a turn). An old daemon drops the unknown event silently.
	EventClipReady = "clip_ready"

	// Omni director lane event kinds (plan 20261128-voice-omni-leg,
	// C-O3 + A8, same additive-omitempty convention as clip_render
	// above: an old peer drops the unknown event silently, a peer that
	// predates the kind never sends it).
	//
	// EventInject is the daemon -> child DIRECTOR reply (C-O3): the
	// employee loop's reply text handed to the hosted session INSTEAD of
	// a say frame on omni legs. Mode carries the C-O1 inject mode;
	// TurnSeq carries the per-call dispatch sequence (A8 stale guard).
	// Text remains the transcript source (R6 precedent: the audio path
	// never forks the transcript).
	EventInject = "inject"

	// EventSaid is the child -> daemon spoken-text marker (A8): the
	// hosted assistant's transcript segment, sent for EVERY finished
	// hosted segment on both router outcomes — on NATIVE turns it IS the
	// spoken record (echo roster / C-O9 rows have no daemon say frame to
	// read); on DIRECTOR turns it feeds only the echo roster. Final
	// marks the finished segment; mid-segment updates omit the key.
	// Handling lives in the child leg (03/03); the daemon's TalkLoop
	// deliberately does not consume it yet.
	EventSaid = "said"

	// EventToolCall is the child -> daemon relay of the hosted model's
	// tool request (C-O7 vendor-native route): the daemon executes it
	// once through the existing tool lane and answers EventToolResponse.
	// The employee loop does NOT run for that turn.
	EventToolCall = "tool_call"

	// EventToolResponse is the daemon -> child result frame feeding the
	// hosted session the tool result (per-vendor round-trip shapes are
	// frozen in C-O7's research contracts).
	EventToolResponse = "tool_response"

	// EventRetract is the daemon -> child token-level retraction command
	// (bughunt 2026-11-30 H14): the loop's first-sentence boundary was
	// emitted and the draft was cancelled by a genuine re-render trigger
	// (a barge-in retract), so the child must drop the already-delivered
	// sentence range from its speech plan. Text carries the control
	// payload {"boundary":<int>,"nsent":<int>} - the child drops the
	// [boundary-nsent, boundary) rune range and re-renders from the
	// remaining boundary. Additive per the C3 convention: an old child
	// decodes the frame as an unknown event and drops it silently, an
	// old daemon never sends it.
	EventRetract = "retract"

	// Voice speaker-attribution kinds (additive, same C3 convention as
	// retract above: an old peer decodes the unknown event and drops it
	// silently, a peer that predates the kind never sends it).
	//
	// EventHaruSaid is the child -> daemon relay of one segment of
	// Haru's SELF-TEXT stream (the duplex model's own speech, exactly
	// what the operator wants attributed). Text carries the trimmed
	// segment. The daemon appends it to the operator ring as a haru_said
	// row rendered "[haru] said:"; unlike the seven name-only haru
	// telemetry kinds, this one carries SPEECH TEXT (the same class the
	// said row already rides) — the C4 name-only rule governs engine
	// internals, not the model's spoken words.
	EventHaruSaid = "haru_said"

	// EventSttDeaf is the child -> daemon report of a PERMANENT STT
	// stream-open failure (the bounded retry chain exhausted): the call
	// is deaf and no transcript will ever ride it. Reason carries the
	// last open error's text so the operator feed can say WHY no user
	// text appears instead of staying silent. An old daemon drops the
	// unknown event silently.
	EventSttDeaf = "stt_deaf"

	// EventEchoDropped is the child -> daemon report of one STT final
	// DROPPED as a suspected agent echo by the echo window (false
	// echo-rejection visibility, live call local-1b61e0c6cbfd00e8):
	// the caller spoke, STT heard words, and the provenance gate
	// classified the final as the agent's own voice — the operator
	// feed must say so instead of staying silent while the caller
	// repeats themselves. Text carries the dropped final's preview.
	// ADDITIVE kind per the C3 convention: an old daemon drops the
	// unknown event silently; an old child never sends it.
	EventEchoDropped = "echo_dropped"

	// EventOmniLegClosed is the child -> daemon report that a live
	// hosted omni leg died MID-CALL (terminal EventClosed on the
	// session's event lane; bughunt 2026-12-11 M25): the child has
	// degraded the call to the cascade leg and the call continues
	// audibly. Emitted exactly once per call; the frame carries only
	// call_id + event (no key material, no vendor error text — the
	// degrade WARN log line on the child carries that). ADDITIVE kind
	// per the C3 convention: an old daemon DEBUG-drops the unknown
	// event silently; an old child never sends it.
	EventOmniLegClosed = "omni_leg_closed"
)

// EncodeFrame serializes f as one JSON line: compact JSON plus '\n'.
func EncodeFrame(f Frame) ([]byte, error) {
	b, err := json.Marshal(f)
	if err != nil {
		return nil, fmt.Errorf("encode frame: %w", err)
	}
	return append(b, '\n'), nil
}

// DecodeFrame parses one JSON line into a Frame. Unknown event values
// (including "dtmf") decode without error: a voicemail-tree "press 1" must
// never error the call; handling of unrecognized events is the handler's
// business, not the codec's.
func DecodeFrame(line []byte) (Frame, error) {
	var f Frame
	if err := json.Unmarshal(line, &f); err != nil {
		return Frame{}, fmt.Errorf("decode frame: %w", err)
	}
	return f, nil
}

// ChunkBytes returns the raw-PCM chunk size in bytes for a 20 ms frame of
// the negotiated codec (C2). L16 is s16le at the negotiated rate (NOT
// big-endian RTP L16); PCMU is 8 kHz mu-law.
func ChunkBytes(codec string, sampleRate int) (int, error) {
	switch {
	case codec == "L16" && sampleRate == 16000:
		return 640, nil
	case codec == "PCMU" && sampleRate == 8000:
		return 160, nil
	default:
		return 0, fmt.Errorf("voiceframe: unsupported codec %q at sample rate %d", codec, sampleRate)
	}
}
