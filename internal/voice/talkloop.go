package voice

// Talk loop (leaf 14): the per-call goroutine that turns final prompts into
// supervised speech. Contract assembly point for C1 (frames over the text
// socket), C6 (supervisor verdicts), and the leaf-12 binding (employee
// turns on the bound session).
//
// Flow per final prompt (last:true):
//
//	prompt -> delayed filler: arm a FillerGrace timer and speak the
//	         round-robin filler line only if the turn has not produced
//	         its first allowed sentence inside the grace window
//	         (FillerGrace == 0 keeps the legacy immediate behavior)
//	       -> Binding turn (employee draft on the pinned endpoint)
//	       -> SplitSentences
//	-> pipelined supervisor Check (sentence N+1 is checked while
//	         sentence N is playing)
//	-> allowed sentences become say frames; denied sentences are
//	         dropped; a check FAILURE speaks the C6 fallback line
//	-> the draft's turn-final say flush (last:true) goes out exactly
//	         once per draft: carried by the final allowed sentence or the
//	         fallback line, or sent as an empty-text marker at drain when
//	         no verdict carried it (denied final sentence after earlier
//	         spoken sentences, empty reply)
//
// Fact-free lines (greeting on connect, filler on each final prompt) bypass
// the supervisor by contract C1 ("say only after supervisor allow, except
// filler/greeting").
//
// Concurrency shape: Run is the single goroutine that reads inbound frames
// AND plays verdicts, so barge-in frames are consumed while a draft is
// speaking - the interrupt contract cannot be blocked by playback. The
// checker goroutine runs Supervisor.Check one sentence ahead of playback;
// every pipeline (turn + checks) carries a generation stamped at spawn, and
// an interrupt bumps the generation and cancels the turn context, so stale
// verdicts and queued sentences are dropped unsaid. The interruptMu lock
// guards only the generation counter and cancel swap - never a send, a
// Check, or the frame loop.
//
// Timers with named reasons: max_call_minutes bounds the call; the silence
// path (silence_prompt_seconds) speaks one dedicated nudge line (voice.
// silence_prompt, "Are you still there?" by default; empty config falls
// back to the legacy filler round-robin) after the first quiet window and
// hangs up if the silence persists voice.silence_hangup_after_seconds (H)
// longer - nudge@S, hangup@(S+H). H unset (<=0) reuses S, reproducing the
// legacy double-window shape byte-for-byte.
// The silence clock is TURN-AWARE: while a prompt's employee turn is in
// flight (final prompt dispatched, reply not yet fully spoken), the
// silence window is suspended - a slow cloud LLM (30-90s) must never lose
// the call to the 45s silence reaper before its reply is spoken. Once the
// draft's verdict channel drains (reply spoken or flushed), the window
// re-arms fresh. An opt-in hard cap (voice.turn_timeout_seconds, default
// 0 = disabled) bounds a hung LLM; without it an in-flight turn can hold
// the silence path off indefinitely.

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/bhodgens/meept/internal/voice/clipstore"
)

// Turn-state kinds for the link half-duplex seam (TalkDeps.TurnState).
// Emitted ONLY when deps.TurnState is non-nil - a plain (phone or local)
// call never carries turn-state traffic. turn_start = a draft dispatched
// (this side is about to speak); turn_final = the draft's say stream fully
// flushed (this side just finished speaking); idle = the side stopped
// speaking without a final (barge-in cancel, or loop teardown).
const (
	TurnKindStart = "turn_start"
	TurnKindFinal = "turn_final"
	TurnKindIdle  = "idle"
)

// fallbackSentence is the C6 fail-closed line spoken when a supervisor
// check fails or when a draft ends with nothing allowed. FallbackLine is
// the operator override; this constant is the wiring default.
const fallbackSentence = "I cannot confirm that yet."

// silenceWindowUnit converts the integer silence-window config values
// (seconds) into timer durations. It is second-scale in production; the
// test suite shrinks it to millisecond scale so the two-window
// nudge->hangup sequence pins run fast without sleeping 90 s. Tests that
// mutate it run sequentially (no package test in the silence path calls
// t.Parallel - go test runs same-package tests one at a time unless a test
// opts in).
var silenceWindowUnit = time.Second

// TalkLoopConfig carries the leaf-01 config values the loop enforces.
// Zero MaxCallMinutes or SilencePromptSeconds disables the corresponding
// timer (tests and disabled-config cases).
type TalkLoopConfig struct {
	// FillerLines are the fact-free lines spoken immediately on each final
	// prompt while the employee turn runs (config voice.filler).
	FillerLines []string
	// GreetingLine is the fact-free line spoken once on connect. Empty
	// falls back to FillerLines[0]; an empty filler list disables the
	// greeting entirely (the greeting is filler-class, never hardcoded).
	GreetingLine string
	// OpeningLines is the call-opening lane (plan
	// 20261130-voice-opening-prewarm, CP3): class -> pool of cached
	// first-final lines, with the "" key holding the class-agnostic
	// fallback. Resolved by VoiceOpeningLanes at wiring; a nil or empty
	// map means the lane is OFF and the legacy first-final path is
	// byte-identical. A classifier returning "" means NO CLASS (live
	// turn) and never consults the "" pool - the two meanings live in
	// different namespaces.
	OpeningLines map[string][]string
	// ContentClipOK authorises a clip_id on a CONTENT-lane say (tree
	// amendment, CP3): true lets a reply sentence carry the clip key its
	// text hashes to, so a pre-warmed content clip can be played. False
	// (the default) is the pre-tree rule - live-content says carry no
	// clip_id at all.
	//
	// Awaiting wiring (plan leaf 03/07 residual, bughunt 2026-11-30
	// P2-L3): no daemon TalkLoopConfig construction site sets this yet -
	// the field and the child-side path are shipped, but every content
	// say still renders live. Leave the default false until a leaf owns
	// content-clip prewarm; do NOT delete (the CP3 tree amendment
	// authorises the seam and the gate test pins it).
	ContentClipOK bool
	// PostGreetingLine is a pre-resolved, clip-ready line spoken
	// immediately AFTER the greeting on the same connection (plan
	// 20261130-voice-opening-prewarm, leaf 08b: the tier-2 personalized
	// inbound greeting). The wiring sets it ONLY when the line's clip is
	// already in the store, so the loop never has to decide readiness.
	// It never starts a turn, never re-arms a timer, and a send failure
	// is a WARN: the greeting path itself is untouched. Empty (the
	// default) leaves the loop byte-identical to the pre-08b shape.
	PostGreetingLine string
	// FallbackLine is spoken in place of failed checks (C6). Empty falls
	// back to fallbackSentence.
	FallbackLine string
	// MaxCallMinutes bounds the call length; zero disables the timer.
	MaxCallMinutes int
	// SilencePromptSeconds arms the silence path: after this long with no
	// final prompt, the loop speaks the silence nudge line; if the
	// silence persists another SilenceHangupAfterSeconds window, the
	// call hangs up. Zero disables.
	SilencePromptSeconds int
	// SilencePromptLine is the dedicated dead-air nudge spoken on the
	// FIRST silence fire (voice.silence_prompt, "Are you still there?"
	// by default). Dead air has nothing pending, so an answer-pending
	// filler promise ("give me a second on that") is the wrong semantics
	// (operator complaint, live call local-4dcfb291c2094ec9). Fallback
	// chain: configured line; empty line -> fillerLine() round-robin
	// (legacy byte-compat for callers that never set this field); empty
	// filler list -> no line spoken (the fire still latches + re-arms).
	SilencePromptLine string
	// SilenceHangupAfterSeconds is the SECOND silence window: how long
	// after the nudge the hangup fires when the caller stays quiet
	// (voice.silence_hangup_after_seconds) - nudge@S, hangup@(S+H).
	// Zero or negative reuses SilencePromptSeconds, reproducing the
	// legacy double-window (hangup at 2x S) exactly.
	SilenceHangupAfterSeconds int
	// TurnTimeoutSeconds is the opt-in hard cap on one in-flight turn
	// (final prompt dispatched -> turn-final say flushed). While a turn
	// is in flight the silence timer is suspended, so without a cap a
	// hung employee LLM would keep the call alive forever. Zero (the
	// default) disables the cap: the legacy behavior where only the
	// silence path ends a quiet call.
	TurnTimeoutSeconds int
	// FillerGrace is how long the loop waits after dispatching a final
	// prompt before speaking the round-robin filler line: the filler is
	// spoken only if the turn has not produced its first allowed
	// sentence inside the window (dead-air finding 2026-11-09: "Hold on,
	// let me check." on every single prompt was noise). Zero keeps the
	// legacy immediate filler (spoken inline at dispatch); the daemon
	// wiring passes voice.filler_grace_ms (default 2500). The silence
	// nudge is NEVER grace-gated - that line is the dead-air prompt
	// itself.
	FillerGrace time.Duration
	// SuppressGreeting skips the on-connect greeting say (link
	// half-duplex, turn-taking leaf: exactly ONE side of a link greets
	// - side A. Side B opens silent and speaks first only after A's
	// greeting crosses its mic as a final prompt). False (the default,
	// every non-link call) keeps the greeting byte-identical.
	SuppressGreeting bool
	// ConnectSentences speaks a reply as ONE connected utterance when
	// no supervisor gate is active. The supervisor is per-SENTENCE:
	// when the gate is off there is nothing to check per sentence, yet
	// the legacy path still SplitSentences'd the draft and submitted
	// each sentence as a separate TTS request — qwen3 then read each
	// sentence as a flat standalone unit, producing a robotic
	// list-cadence plus 400-760 ms artificial gaps between every
	// sentence (live call local-4aaa6ea97de14a22 baseline; the gaps are
	// the TTS SYNTHESIS deferral between independent requests, not the
	// pacer). When true, the WHOLE draft is sent as one say frame and
	// the TTS synthesizes natural cross-sentence prosody with real
	// (short) intra-reply pauses. When a supervisor IS enabled the
	// per-sentence path is mandatory (the gate must check each
	// sentence), so this is only consulted when no check is needed.
	ConnectSentences bool
	// FragmentClarify is the line spoken when a dispatched prompt is an
	// unfinished fragment (whisper cut it mid-thought; the endpointing
	// layer already waited fragment_confirm_ms for the caller to resume
	// and they trailed off anyway). A human agent then says "Was that
	// all? I'm not sure I understand you" rather than coldly answering
	// the half-broken sentence. Empty (the default) preserves legacy
	// behavior (the turn runs on whatever text reached the loop);
	// non-empty speaks the line and SKIPS the LLM turn for that
	// fragment.
	FragmentClarify string
	// Lanes is the C5 lane-pool set for this call (plan
	// 20261113-filler-clips leaf 04): the resolved VoiceLanes output for
	// the call's employee. When non-empty, greeting/filler/silence/
	// fragment/farewell lines resolve through voice.PickLine per lane
	// with the loop's own round-robin cursors; a lane that resolves to
	// "" keeps the legacy scalar fallback chain below, so a partial
	// lane set never loses a line the old resolvers would have spoken.
	// Empty/nil (the default — every caller that has not wired the lane
	// plan) leaves all four resolvers byte-identical to today.
	Lanes []LaneLine
	// FarewellLines is the legacy scalar farewell pool for callers that
	// do not wire Lanes (additive field; empty default = the farewell
	// rule NEVER fires, so zero-config is byte-identical). When Lanes
	// carries a farewell lane it wins; otherwise this list round-robins.
	FarewellLines []string
	// Identity is the TTS voice identity the clip key is computed under
	// (Contracts C1 + C3, leaf 04). Nil (the default) => say frames
	// carry NO clip_id => byte-identical today. When set, every
	// filler-class say (greeting, filler, silence nudge, fragment-
	// clarify, fallback, farewell) gains
	// clip_id = clipstore.ClipKey(text, Vendor, Model, Voice, RefHash)
	// so the child can serve pre-rendered PCM. Reply sentences are
	// live content and NEVER get a clip_id (R6).
	Identity *ClipIdentity
	// OmniRouter is the C-O7 router policy for an omni-leg call (A3):
	// OmniRouterNative (hosted model keeps the floor — a final prompt
	// runs NO employee loop and emits NO reply speech), OmniRouterDirector
	// (every turn runs the loop — pre-amendment behavior), OmniRouterAuto
	// (classifier first, fail-open to NATIVE on timeout or error — the
	// conversation must never stall on the router). Empty (every caller
	// that has not wired the omni plan) behaves as DIRECTOR on omni legs:
	// the pre-A3 regression anchor. Cascade legs never consult it.
	OmniRouter string
	// OmniInjectMode is the C-O1 inject mode carried on every inject
	// frame this loop emits ("paraphrase" | "verbatim"; empty =
	// paraphrase). The wiring resolves it per call through
	// voice.ResolveOmni / voice.ResolveOmniMode (row > global > default;
	// the per-turn override lands there).
	OmniInjectMode string
	// OmniRouterTimeoutMs is the C-O7 classifier budget in ms (0 = the
	// default omniRouterTimeoutDefault). Only the AUTO policy consults
	// it; timeout or error fails open to NATIVE.
	OmniRouterTimeoutMs int
	// Classify is the C-O7 auto-router classifier seam: given the
	// last:true prompt text, does answering this turn require tools/
	// memory/facts the hosted model cannot answer? The loop bounds the
	// call with the timeout budget and fails open to NATIVE on timeout
	// or error. Nil Classify on an auto call fails open to NATIVE (a
	// nil classifier answers nothing).
	Classify func(prompt string) (bool, error)
}

// ClipIdentity is the TTS identity half of the C1 clip key: the exact
// (vendor, model, voice, reference-audio-hash) inputs the clip planner
// renders under and the talk loop keys its say frames with, so a clip the
// planner never pre-rendered simply misses in the store and the child
// speaks the frame text live (the text always rides the frame).
// RefHash is nil/empty for preset (non-clone) voices — the C1 formula's
// documented zero-bytes branch.
type ClipIdentity struct {
	Vendor  string
	Model   string
	Voice   string
	RefHash []byte
}

// TalkDeps wires the loop. Send is the C1 seam: the talk loop never touches
// the TextServer directly, so the wiring injects a closure and tests record
// frames through a func. OnEnd tears the call down with a reason (both
// sides of C1 end; the wiring adapts it to the release-hook fan-out).
type TalkDeps struct {
	// Supervisor checks draft sentences (C6). Required.
	Supervisor Supervisor
	// Turns runs one employee turn per final prompt (the leaf-12 binding
	// adapter in the daemon wiring; fakes in tests). Required.
	Turns TurnRunner
	// SessionFor resolves the SessionHandle for a call Instance. In the
	// daemon wiring this reads the binding's per-call state; tests inject
	// a constant. Required.
	SessionFor func(call Instance) SessionHandle
	// Binding publishes per-call progress (say/interrupt kinds); nil
	// drops those events.
	Binding *Binding
	// RecordSpokenLine is the OPTIONAL transcript seam (call
	// local-9b2b7e4bdcf29778): one SCRIPTED assistant line (greeting,
	// filler, silence nudge, fragment clarify, fallback, farewell) the
	// talk loop successfully sent, appended to the call's stored
	// transcript so the end-of-call printout shows EVERYTHING the
	// caller heard, not just the LLM turn rows. Nil (tests, old
	// wiring) = zero appends, byte-identical behavior. LLM reply
	// sentences are NOT routed here — the binding's Run turn row is
	// their transcript home already.
	RecordSpokenLine func(ccid, text string)
	// RecordOpeningHistory is the OPTIONAL session-history seam for CP3's
	// opening branch (a spoken cached line INSTEAD of a turn). The call
	// transcript row for that line is RecordSpokenLine's job; this seam
	// exists because the NEXT turn's prompt history is rendered from the
	// employee SESSION, which only Binding.RunTurn ever wrote — so without
	// it the model never sees that it already said the opening line and
	// can repeat or contradict it. Called at most once per call, only after
	// the branch say actually SENT, with the caller's triggering utterance
	// and the line: the daemon wiring appends user-then-assistant to the
	// session's conversation + message store. Nil (tests, old wiring) =
	// no write, byte-identical behavior on every non-opening loop.
	RecordOpeningHistory func(ccid, callerText, line string)
	// ClassifyAnswer is the OPTIONAL call-opening classifier seam (plan
	// 20261130-voice-opening-prewarm, CP3/CP4): maps the caller's first
	// final transcript to an answer class (AnswerYes, AnswerNo, ...).
	// "" means NO CLASS - the live turn runs unchanged and the
	// class-agnostic opening pool is never consulted. Nil (tests, old
	// wiring) disables the opening branch entirely, byte-identically.
	ClassifyAnswer func(transcript string) string
	// Send writes one frame toward the child (C1 daemon->child side).
	// Required.
	Send func(Frame) error
	// OnEnd terminates the call with a reason. Required.
	OnEnd func(ccid, reason string)
	// Now is the clock seam for tests; zero value means time.Now.
	Now func() time.Time
	// Logger is optional; nil falls back to slog.Default.
	Logger *slog.Logger
	// HoldPrompt is the link half-duplex seam (turn-taking leaf): when
	// non-nil, every final prompt routes through it BEFORE dispatch.
	// Returning true = dispatch now (the legacy path); false = the
	// coordinator holds the turn because the other side of the link is
	// speaking, and the loop parks the dispatch closure (at most ONE
	// pending held prompt - a second held final REPLACES the pending
	// one, latest question wins, telemetry kind=prompt_held). The
	// coordinator releases via TalkLoop.FlushHeld. Nil (every non-link
	// call) keeps dispatch byte-identical.
	HoldPrompt func(call Instance, dispatch func()) bool
	// BackchannelGuard is the #129 hard-serialization child-guard seam
	// (T-HR6): when non-nil, EVERY final prompt consults it BEFORE the
	// HoldPrompt park/claim. Returning true = DROP the prompt outright
	// at this single choke point (telemetry kind=backchannel_dropped):
	// a backchannel-class interjection arriving while the peer holds
	// the floor never parks, so no later release can flush it. The
	// coordinator's closure only ever returns true on link sides with
	// voice.hard_serialize armed for that side. Nil (every non-link
	// call, and link calls while the toggle is off... the coordinator
	// itself returns false) keeps dispatch byte-identical.
	BackchannelGuard func(call Instance, text string) bool
	// TurnState is the link half-duplex observation seam: when non-nil
	// the loop publishes (ccid, seq, kind) at turn start / turn final /
	// idle (barge-in cancel or teardown), so a coordinator can tell when
	// this side is speaking. Nil (every non-link call) = zero emissions.
	// Binding progress was considered and rejected: it carries no seq,
	// has no turn_start/idle kind, and rides the bus (the coordinator
	// needs a synchronous in-process edge).
	TurnState func(ccid string, seq uint64, kind string)
	// AudioActive is the OPTIONAL silence-deferral seam (self-talk fix,
	// call local-53b347f028f0a43f): when non-nil the silence fire checks
	// whether the AGENT's own audio was active within the expiring
	// window (window = the armed S/H duration) BEFORE speaking the nudge
	// or hanging up. A true verdict defers the fire: the window re-arms
	// (same duration) instead, bounded by silenceAudioDeferralCap
	// consecutive deferrals. At the cap a still-active tail does not
	// speak the nudge (call local-a7588dbe40dbe78c); silenceCapSkipsNudge
	// advances the hangup ladder so a stuck-audible stream cannot
	// suppress hangup forever. This kills the
	// two live defects: (S1) rearmSilence at TEXT drain counted down
	// while the reply audio still paced, so the nudge fired over the
	// agent's own voice; (S2) the loop-start window fired while the
	// greeting's audio tail was still inside the window. Nil (phone
	// legs, legacy/test callers) = zero behavior change, byte-identical.
	// The daemon wires it for LOCAL legs to
	// LocalSpliceFor(ccid).TailActive(window) (nil-safe splice lookup).
	// It reads audio-truth (pump/pace writes), never the text lane.
	// Omni legs (plan 20261128-voice-omni-leg, leaf 04/05 T3): the seam
	// is fed on a hosted leg by 03/03's said-frame path (the child's
	// EventAssistantTranscript dispatch stamps the outbound-audio
	// activity this seam reads) — NOT YET LANDED (omni_leg.go drops
	// said frames with a DEBUG line today; internal/voicechild is
	// 03/02's concurrent surface, untouched here). Safe by construction
	// meanwhile: on an omni leg AudioActive is wired nil unless 03/03
	// lands its feed, so the silence fire can never DEFER on phantom
	// hosted-audio activity — the worst case is the pre-omni behavior
	// (the nudge may fire while the host speaks; R5's no-double-fire
	// guarantee is restored when 03/03's said feed lands and the deferral
	// branch sees real activity). Do NOT implement the said feed here.
	AudioActive func(ccid string, window time.Duration) bool
	// CallerActive is the OPTIONAL caller-speech hold (call
	// local-a7588dbe40dbe78c): when non-nil the silence fire checks
	// whether the CALLER was speaking inside the lookback BEFORE the
	// nudge or the hangup. A true verdict re-arms a fresh S window and
	// does not speak. It is not charged against silenceAudioDeferralCap
	// (that cap is a stuck agent tail). A separate caller cap still
	// lets a stuck-hot mic reach the nudge. Nil (phone legs, legacy
	// callers) = zero behavior change. The daemon wires it for LOCAL
	// legs to LocalSpliceFor(ccid).CallerSpeaking(window).
	CallerActive func(ccid string, window time.Duration) bool
	// OnEvent is the operator-telemetry append hook (voice-events tree):
	// when non-nil the loop records dispatch / final / barge-in / held /
	// released / dropped / call-ended events at its existing log sites
	// through the shared per-call ring (TalkDeps.OnEvent returns the
	// assigned seq, which the loop never consumes). Nil (the default on
	// every wiring that has not armed the ring) = zero emissions and a
	// byte-identical loop: this seam is observability-only and NEVER
	// gates dispatch, playback, or teardown. The hook is synchronous and
	// must be cheap (a ring append is pure bookkeeping; the repo mutex-
	// scope rule forbids I/O here anyway - the daemon adapter only appends
	// to the in-process TelemetryRing).
	OnEvent func(ccid string, in EventInput) uint64
	// CheckSpokenText is the OPTIONAL spoken-guard pre-check seam (CT7 P2).
	// When non-nil it is consulted for each streamed sentence BEFORE its say
	// frame is dispatched; true = violation (the daemon's
	// agent.SpokenReplyViolation predicate — pure, idempotent, bool in/bool
	// out). The first trip stops the streamer with NO violating sentence
	// aired; the completion path then hands the corrected full reply to the
	// existing guard/rewrite decision. Nil (default on every non-voice
	// caller and the legacy off-wiring shape) consults nothing and is
	// byte-identical to the pre-leaf loop. This hook is NEVER consulted on
	// the supervisor / stream_reply=false paths (matrix P1).
	CheckSpokenText func(text string) bool

	// StreamEnabled is the OPTIONAL sentence-streaming gate (branch 02 CT5).
	// When it returns true for a call, spawnPipeline creates a fresh
	// StreamSink on the TURN context before calling Turns.Run — so the sink
	// is visible to both the talk loop (which drains it) and the turn
	// runner (which receives that same ctx and installs the agent delta
	// callback). Context values flow DOWN only: creating the sink inside
	// loopTurnRunner.Run would make it invisible to its caller. Nil (every
	// non-voice caller and the legacy off row) = no sink, byte-identical.
	StreamEnabled func(call Instance) bool

	// OmniLeg marks this call as a hosted omni leg (plan
	// 20261128-voice-omni-leg, C-O3): the loop's reply speech routes to
	// EventInject frames INSTEAD of say frames at the single say
	// chokepoint, with the C-O1 mode on every frame. Draft pipeline,
	// denial checks, pacing, and transcript rows are SHARED with the
	// cascade path (R2: transport swap, not a brain swap). False (the
	// default — every phone/local/link call) keeps the say path
	// byte-identical.
	OmniLeg bool
	// ToolExec is the C-O7 vendor-native tool lane (leaf 04/03,
	// handoff iv): the daemon executes a hosted tool_call ONCE through
	// its existing tool registry and returns the result payload (raw
	// JSON string) for the tool_response frame. Args is the raw JSON
	// the child relayed ("" = no args). Nil (cascade calls, tests that
	// predate the lane) keeps the loop's echo-ack behavior byte-
	// identical. The name/args NEVER reach a log line (privacy C4).
	ToolExec func(ctx context.Context, callID, name, argsJSON string) string
}

// pipeline is one prompt's draft-to-speech state: the generation and turn
// sequence it was spawned under, its cancel func (interrupt/teardown), and
// the verdict channel the checker feeds. said/fallback are owned by the
// playback goroutine (Run), never the checker. The filler*/utteranceOut/
// dispatchedAt/replyWords/replyText fields are guarded by TalkLoop.interruptMu
// (the delayed-filler timer closure runs on the runtime timer goroutine, so the
// latch lives under that lock; the mutex-scope rule still binds — no I/O,
// send, or Check happens while it is held). Per-phase telemetry (voice-events)
// uses dispatchedAt for STT->dispatch and dispatch->final/play ms values and
// replyText for the model_final full reply. voicePlaySeen is Run-owned like
// turnEnded (only playVerdict, on the Run goroutine, touches it).
type pipeline struct {
	gen      uint64
	seq      uint64
	cancel   context.CancelFunc
	checks   chan verdict
	said     int  // allowed sentences spoken so far in this draft
	fallback bool // fallback line already spoken in this draft
	// turnEnded marks that a last:true say already went out for this
	// draft (final allowed sentence or fallback line). Owned by the
	// playback goroutine (Run); the drain flush checks it so the
	// turn-final marker is sent exactly once (M2).
	turnEnded bool

	// Delayed filler (leaf 02, dead-air fix). Arm sets fillerTimer to a
	// time.AfterFunc closure; the closure re-checks under interruptMu
	// that this pipeline is STILL the live draft (t.cur == p) and nothing
	// has been spoken yet before calling say — the latch that keeps a
	// cancelled/hung-up draft from emitting zombie filler.
	fillerTimer   *time.Timer
	fillerPending bool   // armed and not yet fired/cancelled
	fillerFired   bool   // closure took the latch (filler is being spoken)
	fillerText    string // round-robin line picked at dispatch (Run picks it;
	// the timer goroutine only reads it under interruptMu — no second
	// fillerIdx touch off the Run goroutine)
	utteranceOut  bool // first allowed/fallback sentence went out
	fillerSkipped bool // grace timer was stopped by a real utterance (telemetry)
	dispatchedAt  time.Time
	replyWords    int    // words across allowed spoken sentences (turn_final)
	replyText     string // full model reply (model_final telemetry, not a preview)
	voicePlaySeen bool   // voice_play fired once for this turn; Run-owned like turnEnded

	// firstSentenceBoundary tracks the token-index boundary of the draft's
	// first sentence as it is emitted through the C1 say path. It starts at
	// the byte length of that sentence when the first allowed sentence goes
	// out and is decremented by the unpublish path as the affected tokens are
	// dropped from the client's audio. A nil/zero bound means the first
	// sentence is fully delivered (or not yet emitted) and no retraction is
	// pending.
	firstSentenceBoundary firstSentenceBoundary

	// Omni director lane (plan 20261128-voice-omni-leg, C-O3/A8):
	// turnSeq is the per-call monotonically increasing DIRECTOR
	// dispatch sequence stamped on this pipeline's inject frames (the
	// A8 stale guard correlates a dispatch with its injects); routed
	// records whether a NATIVE router verdict skipped the loop for this
	// dispatch (defensive bookkeeping; a NATIVE pipeline never spawns).
	turnSeq int
	routed  string // "" | "native" | "director" — the C-O7 verdict taken at dispatch
}

// firstSentenceBoundary tracks the token-index boundary of the draft's first
// sentence as it is emitted through the C1 say path. It starts at the byte
// length of that sentence when the first allowed sentence goes out and is
// decremented by the unpublish path as the affected tokens are dropped from
// the client's audio. A nil/zero bound means the first sentence is fully
// delivered (or not yet emitted) and no retraction is pending.
type firstSentenceBoundary int

// stopFillerLocked cancels a pending delayed-filler timer. Callers hold
// t.interruptMu. Returns true when a pending timer was actually stopped
// (i.e. the grace window had not elapsed — "answered inside grace").
func (p *pipeline) stopFillerLocked() bool {
	if !p.fillerPending {
		return false
	}
	p.fillerPending = false
	if p.fillerTimer != nil {
		p.fillerTimer.Stop()
	}
	return true
}

// TalkLoop runs one live call's conversation. Run blocks until the call
// ends (end frame, max duration, silence hangup) or ctx is cancelled.
type TalkLoop struct {
	deps TalkDeps
	cfg  TalkLoopConfig
	log  *slog.Logger
	now  func() time.Time

	// frames is the inbound C1 frame channel; close ends the loop.
	frames chan Frame
	// fillerIdx round-robins over the filler list (legacy scalar pool —
	// the same cursor drives the C5 filler lane when Lanes is wired).
	fillerIdx int
	// Per-lane round-robin cursors (plan 20261113-filler-clips leaf 04,
	// C5: "Pool selection = round-robin per lane with its own cursor").
	// Run-owned like fillerIdx (the delayed-filler timer only reads the
	// picked text under interruptMu, never a cursor).
	silenceIdx  int
	fragmentIdx int
	farewellIdx int
	// farewellSpoken latches the R5 farewell: at most one goodbye per
	// call (never double-speaks with a fallback or a repeat bye).
	farewellSpoken bool
	// openingIdx round-robins the opening lane's pool (CP3); Run-owned
	// like the other lane cursors (only dispatchPrompt reads it).
	openingIdx int
	// firstFinalSeen latches CP3's "FIRST final of a call only" rule.
	// Consumed by every dispatched final, branch or not, so a denied or
	// absent opening line can never let a LATER final branch (which
	// would speak the cached line twice).
	firstFinalSeen bool

	// interruptMu guards ONLY the generation counter and pipeline pointer
	// swap (repo mutex-scope rule: no I/O, send, or Check under it). The
	// delayed-filler latch (pipeline.filler*/utteranceOut) also rides this
	// lock; no I/O happens while it is held.
	interruptMu sync.Mutex
	gen         uint64
	seq         uint64
	cur         *pipeline

	// runCcid is the call id of the live Run (bughunt 2026-11-11 C-14):
	// the link coordinator's Bind reads it to ring floor-lifecycle
	// telemetry under the side's REAL ccid (the ring is keyed per call).
	// Atomic because Bind can run just before or after Run starts.
	runCcid atomic.Value // string

	// silencePrompted latches the one silence nudge: the first silence
	// fire speaks SilencePromptLine, the second hangs up.
	silencePrompted bool

	// Omni hosted-turn state (H24/M10, plan 20261128-voice-omni-leg):
	// omniMu guards three small pieces of bookkeeping shared between the
	// Run goroutine (dispatchPrompt's router verdict) and the daemon's
	// text-socket router goroutine (NoteHostedSaidFinal).
	//   nativeTurnOn: the CURRENT turn's route verdict was NATIVE — the
	//     said frame carries no turn_seq (voiceframe is the shared
	//     codec, the frame shape is pinned {call_id,event:said,text,
	//     final}), so native-vs-director correlation rides this latch.
	//     KNOWN LIMITATION (reported honestly): a final said frame that
	//     arrives AFTER a newer prompt re-routed the turn to DIRECTOR
	//     (hosted latency racing the caller) lands no native row — the
	//     latch says the current turn is not native. The window is one
	//     turn boundary; a wrong turn attribution was judged worse than
	//     a possibly-late row.
	//   lastHostedSaidAt: most recent final said stamp — the A3/R9
	//     AudioActive feed for hosted legs (the nudge must not fire
	//     over the hosted model's own voice; there is no daemon say to
	//     consult because a NATIVE turn speaks none).
	//   omniRouterInertLogged: M10 once-per-CALL latch for the
	//     auto->native inert-classifier INFO (never per turn).
	omniMu                sync.Mutex
	nativeTurnOn          bool
	lastHostedSaidAt      time.Time
	omniRouterInertLogged bool

	// drainSignal wakes Run's select after cancelPipeline drops a LIVE
	// draft (barge-in/supersede). The silence clock is suspended from
	// dispatch until the draft DRAINS, and the drain edge is normally the
	// checker closing p.checks — but a cancelled draft's close is invisible
	// to Run (t.cur is already nil, so current() is the disarmed nil
	// channel forever): bughunt 2026-11-12 defect 7, the silence
	// nudge/hangup never fired after a barge-in with no follow-up speech.
	// Buffered(1): the signal is level-free (any pending wake-up triggers
	// the re-arm check on the next select) and a non-blocking send from the
	// splice's CancelDraftFn goroutine can never wedge the cancel path.
	drainSignal chan struct{}

	// Link half-duplex state (turn-taking leaf). held is the ONE parked
	// prompt (a second held final replaces the pending one, latest
	// question wins); heldMu guards ONLY the swap - the closure itself is
	// always invoked on the Run goroutine, drained from the flush
	// channel (repo mutex-scope rule). flush is buffered(1): FlushHeld
	// signals from the coordinator's goroutine and the signal survives
	// until Run's select drains it, which closes the park-vs-release race
	// (a flush that lands before the park store is still in the buffer
	// when the park completes).
	flush  chan struct{}
	heldMu sync.Mutex
	held   *heldPrompt

	endOnce sync.Once
}

// NewTalkLoop constructs the loop. Deps.Supervisor, deps.SessionFor,
// deps.Send, and deps.OnEnd are required (a nil turns Run into a call that
// ends immediately with a named reason, never a panic); Binding, Now, and
// Logger are nil-safe.
func NewTalkLoop(deps TalkDeps, cfg TalkLoopConfig) *TalkLoop {
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	now := deps.Now
	if now == nil {
		now = time.Now
	}
	return &TalkLoop{
		deps:        deps,
		cfg:         cfg,
		log:         logger,
		now:         now,
		frames:      make(chan Frame, 16),
		flush:       make(chan struct{}, 1),
		drainSignal: make(chan struct{}, 1),
	}
}

// Frames returns the inbound frame sink. The wiring routes this call's C1
// frames (prompt/interrupt/end frames) from the TextServer handler here.
func (t *TalkLoop) Frames() chan<- Frame { return t.frames }

// FlushHeld signals the loop that a coordinator wants its parked prompt
// released. Safe from any goroutine: the signal is a non-blocking send on
// a buffered channel; the Run goroutine drains it and performs the
// dispatch (the parked closure is NEVER invoked off the Run goroutine -
// the silence/turn timer discipline and fillerIdx ownership stay intact).
func (t *TalkLoop) FlushHeld() {
	select {
	case t.flush <- struct{}{}:
	default:
	}
}

// publishTurnState emits one turn-state edge when the seam is wired
// (link calls only). Never called with deps.TurnState == nil by callers
// behind this helper.
func (t *TalkLoop) publishTurnState(ccid string, seq uint64, kind string) {
	if t.deps.TurnState != nil {
		t.deps.TurnState(ccid, seq, kind)
	}
}

// emitEvent appends one operator-telemetry event when the OnEvent seam is
// wired (nil = zero work, byte-identical loop). The hook is the daemon's
// per-call ring append - pure bookkeeping, never I/O, and its return
// value (the assigned seq) is deliberately ignored: the loop's own seq
// space (pipeline.seq) and the ring's cursor space are independent.
func (t *TalkLoop) emitEvent(ccid string, in EventInput) {
	if t.deps.OnEvent != nil {
		t.deps.OnEvent(ccid, in)
	}
}

// emitVoicePlay records the FIRST spoken model output of a turn as
// kind=voice_play: full text + dispatch->say-send ms (the say choke, not
// audible playback). Called from the say
// choke in playVerdict (never from the fact-free greeting/filler/clarify
// lanes), once per draft via p.voicePlaySeen. text is the FULL sentence
// the child was asked to speak (a fallback line when the check failed).
// p and its voicePlaySeen latch are Run-owned — all call sites are on the
// Run goroutine — so no lock is taken here (mirrors turnEnded).
func (t *TalkLoop) emitVoicePlay(ccid string, p *pipeline, text string) {
	if p == nil || p.voicePlaySeen || text == "" {
		return
	}
	p.voicePlaySeen = true
	ms := t.now().Sub(p.dispatchedAt).Milliseconds()
	if ms < 0 {
		ms = 0
	}
	t.emitEvent(ccid, EventInput{Kind: EventKindVoicePlay, Text: text, Ms: ms})
}

// emitStreamVoicePlay is the streamer-goroutine twin of emitVoicePlay. It
// reads p.dispatchedAt (written once before the streamer starts, so no race)
// but never touches p.voicePlaySeen, which stays Run-owned for playVerdict.
// The caller holds the streamer-owned latch (streamedSpeech.markVoicePlay).
func (t *TalkLoop) emitStreamVoicePlay(ccid string, p *pipeline, text string) {
	if p == nil || text == "" {
		return
	}
	ms := t.now().Sub(p.dispatchedAt).Milliseconds()
	if ms < 0 {
		ms = 0
	}
	t.emitEvent(ccid, EventInput{Kind: EventKindVoicePlay, Text: text, Ms: ms})
}

// ccidForTelemetry returns the call id the link coordinator rings this
// side's floor-lifecycle events under (bughunt 2026-11-11 C-14): the
// Run call's ccid (the wiring arms Run with the live Instance; before
// Run starts the zero value surfaces, and the coordinator falls back to
// the link id). Read-only accessor for link.go's Bind.
func (t *TalkLoop) ccidForTelemetry() string {
	if v, ok := t.runCcid.Load().(string); ok {
		return v
	}
	return ""
}

// heldPrompt is ONE parked final-prompt dispatch: the Run-owned closure,
// its text (telemetry preview), and the call Instance the re-gate needs.
type heldPrompt struct {
	dispatch func()
	text     string
	call     Instance
	at       time.Time // speech-end (FINAL prompt frame arrival) for stt_final ms
}

// nextSeq reads the seq the NEXT spawnPipeline will claim (telemetry
// correlation only - the authoritative seq still increments at dispatch).
func (t *TalkLoop) nextSeq() uint64 {
	t.interruptMu.Lock()
	defer t.interruptMu.Unlock()
	return t.seq + 1
}

// parkPrompt stores the pending held dispatch (at most ONE: a second
// held final REPLACES the pending one - latest question wins) and logs
// the prompt_held telemetry line. Called on the Run goroutine after
// deps.HoldPrompt returned false.
func (t *TalkLoop) parkPrompt(call Instance, dispatch func(), text string, at time.Time) {
	t.heldMu.Lock()
	replaced := t.held != nil
	t.held = &heldPrompt{dispatch: dispatch, text: text, call: call, at: at}
	t.heldMu.Unlock()

	ccid := call.CallControlID
	t.log.Info("voice talk loop: prompt held",
		"ccid", ccid, "seq", t.nextSeq(), "kind", "prompt_held",
		"text_preview", previewPrompt(text), "replaced_pending", replaced)
	t.emitEvent(ccid, EventInput{Kind: EventKindHeld, Text: previewPrompt(text), Words: wordCount(text)})
}

// releaseHeld dispatches the parked prompt (if any) with the
// prompt_released telemetry line. Runs on the Run goroutine (flush
// channel consumer). A stale signal with nothing parked is a no-op.
//
// Re-gate: when HoldPrompt is wired, the coordinator is consulted once
// more before dispatch - a flush signal that raced the peer starting a
// NEW turn (margin fired, then the peer spoke again) must re-park, not
// speak over the fresh turn. Re-parked prompts ride the next terminal
// edge (every turn ends in turn_final or idle, both signal a release),
// so the re-gate cannot strand a prompt.
func (t *TalkLoop) releaseHeld(ccid string) {
	t.heldMu.Lock()
	h := t.held
	t.held = nil
	t.heldMu.Unlock()
	if h == nil {
		return
	}
	if t.deps.HoldPrompt != nil && !t.deps.HoldPrompt(h.call, h.dispatch) {
		t.heldMu.Lock()
		t.held = h
		t.heldMu.Unlock()
		t.log.Info("voice talk loop: release re-held (peer busy again)",
			"ccid", ccid, "kind", "prompt_reheld",
			"text_preview", previewPrompt(h.text))
		t.emitEvent(ccid, EventInput{Kind: EventKindHeld, Text: previewPrompt(h.text), Words: wordCount(h.text)})
		return
	}
	t.log.Info("voice talk loop: prompt released",
		"ccid", ccid, "seq", t.nextSeq(), "kind", "prompt_released",
		"text_preview", previewPrompt(h.text))
	t.emitEvent(ccid, EventInput{Kind: EventKindReleased, Text: previewPrompt(h.text), Words: wordCount(h.text)})
	h.dispatch()
}

// dropHeld logs and discards a parked prompt (a newer prompt took the
// floor, or loop exit). heldMu is taken so a racing FlushHeld's later
// signal finds nothing.
func (t *TalkLoop) dropHeld(ccid, reason string) {
	t.heldMu.Lock()
	h := t.held
	t.held = nil
	t.heldMu.Unlock()
	if h == nil {
		return
	}
	t.log.Info("voice talk loop: held prompt dropped",
		"ccid", ccid, "kind", "prompt_dropped", "reason", reason,
		"text_preview", previewPrompt(h.text))
	t.emitEvent(ccid, EventInput{Kind: EventKindDropped, Text: previewPrompt(h.text), Reason: reason})
}

// previewPrompt truncates prompt text for a telemetry line.
func previewPrompt(text string) string {
	preview := text
	if runes := []rune(preview); len(runes) > 40 {
		preview = string(runes[:40]) + "…"
	}
	return preview
}

// greetingLine returns the configured greeting, falling back to the first
// filler line (the greeting is filler-class; an operator who configured no
// filler gets no greeting rather than a hardcoded line). With the C5 lane
// pool wired the greeting lane resolves first; an empty lane keeps this
// exact legacy chain (GreetingLine -> FillerLines[0] -> "").
func (t *TalkLoop) greetingLine() string {
	if line := PickLine(t.cfg.Lanes, LaneGreeting, nil); line != "" {
		return line
	}
	if t.cfg.GreetingLine != "" {
		return t.cfg.GreetingLine
	}
	if len(t.cfg.FillerLines) > 0 {
		return t.cfg.FillerLines[0]
	}
	return ""
}

// fillerLine picks the next fact-free line round-robin over the config
// list; an empty list disables the filler. With the C5 lane pool wired,
// the filler lane round-robins through the SAME cursor (fillerIdx), so a
// single-line pool equals the legacy pick order exactly; an empty lane
// falls back to the legacy scalar list byte-identically (callers that
// never set Lanes keep today's behavior).
func (t *TalkLoop) fillerLine() string {
	if line := PickLine(t.cfg.Lanes, LaneFiller, &t.fillerIdx); line != "" {
		return line
	}
	if len(t.cfg.FillerLines) == 0 {
		return ""
	}
	line := t.cfg.FillerLines[t.fillerIdx%len(t.cfg.FillerLines)]
	t.fillerIdx++
	return line
}

// silencePromptLine picks the line for the FIRST silence fire (the
// dead-air nudge). Fallback chain (contract: no filler-class promise on
// the silence path when a dedicated line is configured): C5 silence lane
// (round-robin, own cursor); configured SilencePromptLine; empty line ->
// fillerLine() round-robin (legacy callers that never set the new field
// keep byte-compatible behavior, INCLUDING consuming a filler index);
// empty filler -> "" (no line — the fire still latches and re-arms the
// hangup window).
func (t *TalkLoop) silencePromptLine() string {
	if line := PickLine(t.cfg.Lanes, LaneSilence, &t.silenceIdx); line != "" {
		return line
	}
	if t.cfg.SilencePromptLine != "" {
		return t.cfg.SilencePromptLine
	}
	return t.fillerLine()
}

// fragmentClarifyLine picks the clarification line for an unfinished
// fragment. C5 fragment lane (round-robin, own cursor) first; the legacy
// scalar FragmentClarify otherwise (empty = no clarify, turn runs).
func (t *TalkLoop) fragmentClarifyLine() string {
	if line := PickLine(t.cfg.Lanes, LaneFragment, &t.fragmentIdx); line != "" {
		return line
	}
	return t.cfg.FragmentClarify
}

// farewellLine picks the R5 goodbye line: the C5 farewell lane first
// (round-robin, own cursor), the legacy FarewellLines scalar pool
// otherwise. Empty from both = the farewell rule never speaks (a caller's
// bye rides the normal turn path, exactly today's behavior).
func (t *TalkLoop) farewellLine() string {
	if line := PickLine(t.cfg.Lanes, LaneFarewell, &t.farewellIdx); line != "" {
		return line
	}
	if len(t.cfg.FarewellLines) == 0 {
		return ""
	}
	line := t.cfg.FarewellLines[t.farewellIdx%len(t.cfg.FarewellLines)]
	t.farewellIdx++
	return line
}

// silenceAudioDeferralCap bounds CONSECUTIVE audio-aware deferrals of a
// silence window (self-talk fix, call local-53b347f028f0a43f). After this
// many deferrals the same window is not re-armed again. A still-active
// agent tail does not then speak the nudge (that talked over the agent
// on call local-a7588dbe40dbe78c); silenceCapSkipsNudge advances the
// hangup ladder instead, so a stuck-audible stream cannot suppress
// hangup forever. Do not raise this cap to paper over a stuck tail.
const silenceAudioDeferralCap = 2

// silenceCallerLookback is how recently inbound speech must have been
// loud for a silence fire to hold. It is wall time, not the armed S
// window: the user who has started talking must hold the nudge now,
// not for the whole 10 s dead-air window. 2 s (call
// local-9b2b7e4bdcf29778): the nudge was dispatched 18 ms BEFORE the
// caller's "Hey, I" tripped barge-in — the caller had been speaking
// roughly 1-2.5 s (loud mic chunks predate the fire), so the old 1 s
// lookback missed the first above-floor stamp and the loop talked over
// the caller. 2 s covers the STT-final lag (speech start -> barge-in ->
// final -> dispatch is 0.3-1.5 s) so a mid-utterance fire holds instead
// of colliding. A stuck-hot mic is still bounded by
// silenceCallerDeferralCap consecutive holds.
const silenceCallerLookback = 2 * time.Second

// silenceCallerDeferralCap bounds consecutive caller-speech holds.
// A stuck-hot mic must still reach the nudge. This cap is separate
// from silenceAudioDeferralCap.
const silenceCallerDeferralCap = 6

// silenceAudioActive reports whether the agent's own audio was active
// inside the expiring window. False whenever the seam is nil (phone and
// legacy callers stay byte-identical) or the window length is
// unrecordable (<= 0 - nothing to consult the seam about). The deferral
// cap is not applied here: the caller still needs the verdict at the
// cap, so a still-audible tail is not treated as silence.
func (t *TalkLoop) silenceAudioActive(ccid string, armedSeconds int) bool {
	if t.deps.AudioActive == nil || armedSeconds <= 0 {
		return false
	}
	// The seam's window is the LIVE window length in real time: at
	// production scale armedSeconds are seconds; under the ms test unit
	// they are ms. TailActive's own clock is wall time, so a test seam
	// receives the same unit the timer was armed with.
	return t.deps.AudioActive(ccid, time.Duration(armedSeconds)*silenceWindowUnit)
}

// silenceCapSkipsNudge reports whether this silence fire must skip the
// nudge and advance the hangup ladder. True only when the agent's own
// audio is still active, the consecutive-deferral cap is already spent,
// and the nudge has not been latched. The caller sets silencePrompted,
// re-arms the hangup window, and leaves the deferral streak at the cap
// so the following fire takes the existing hangup leg instead of
// speaking over the agent or opening a fresh deferral budget. A nil
// seam never returns true (active is false). The cap is not raised.
func silenceCapSkipsNudge(active bool, deferrals int, prompted bool) bool {
	return active && deferrals >= silenceAudioDeferralCap && !prompted
}

// silenceHangupSeconds is the post-nudge window H, or S when H is unset
// (legacy double-window).
func (t *TalkLoop) silenceHangupSeconds() int {
	if t.cfg.SilenceHangupAfterSeconds > 0 {
		return t.cfg.SilenceHangupAfterSeconds
	}
	return t.cfg.SilencePromptSeconds
}

// silenceCallerDefers reports whether a silence fire must HOLD because
// the caller was speaking inside the lookback. False when the seam is
// nil (phone and legacy callers stay byte-identical).
func (t *TalkLoop) silenceCallerDefers(ccid string) bool {
	if t.deps.CallerActive == nil {
		return false
	}
	return t.deps.CallerActive(ccid, silenceCallerLookback)
}

// itoaSilence renders a deferral count for the telemetry Reason field
// (additive wire info only; the count never gates behavior).
func itoaSilence(n int) string { return fmt.Sprintf("%d", n) }

// fallbackLine returns the configured C6 fallback line or the default.
func (t *TalkLoop) fallbackLine() string {
	if t.cfg.FallbackLine != "" {
		return t.cfg.FallbackLine
	}
	return fallbackSentence
}

// omniRouterTimeoutDefault is the C-O7 classifier budget default (ms)
// when the loop config carries no explicit value.
const omniRouterTimeoutDefault = 400

// omniRouteVerdict is the C-O7 per-turn outcome (A3): NATIVE (the
// hosted model keeps the floor — no employee loop run, no reply speech)
// or DIRECTOR (the loop runs and its reply injects).
type omniRouteVerdict int

const (
	omniRouteDirector omniRouteVerdict = iota
	omniRouteNative
)

// routeHostedTurn resolves the C-O7 outcome for one hosted turn-final
// (A3). Policy: "" and unknown values behave as DIRECTOR (the pre-A3
// regression anchor); native/director force their outcome with the
// classifier unconsulted; auto consults cfg.Classify under the timeout
// budget and FAILS OPEN TO NATIVE on timeout or error — the
// conversation must never stall on the router (the supervisor fail-open
// posture). Cascade legs never reach this (the dispatch site gates on
// OmniLeg).
func (t *TalkLoop) routeHostedTurn(prompt string) omniRouteVerdict {
	switch t.cfg.OmniRouter {
	case OmniRouterNative:
		t.setNativeTurnVerdict(true)
		return omniRouteNative
	case OmniRouterAuto:
	default:
		// "" and "director": every turn runs the loop.
		t.setNativeTurnVerdict(false)
		return omniRouteDirector
	}
	if t.cfg.Classify == nil {
		// Fail open to NATIVE: a nil classifier answers nothing, and a
		// stalled router must never wedge the conversation. M10: the
		// downgrade was silent — an operator running omni_router=auto
		// with no classifier client saw "native" turns and no clue why.
		// Log ONCE PER CALL at INFO (latched; a per-turn line would
		// spam the log on exactly this static configuration).
		if !t.logOmniRouterInert() {
			t.log.Info("voice talk loop: omni router inert: no classifier (auto->native)",
				"kind", "omni_route", "outcome", "native", "why", "no_classifier")
		}
		t.setNativeTurnVerdict(true)
		return omniRouteNative
	}
	budget := t.cfg.OmniRouterTimeoutMs
	if budget <= 0 {
		budget = omniRouterTimeoutDefault
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(budget)*time.Millisecond)
	defer cancel()
	type verdict struct {
		needs bool
		err   error
	}
	ch := make(chan verdict, 1)
	go func() {
		needs, err := t.cfg.Classify(prompt)
		ch <- verdict{needs: needs, err: err}
	}()
	select {
	case v := <-ch:
		if v.err != nil {
			t.log.Info("voice talk loop: omni route fail-open (classifier error)",
				"kind", "omni_route", "outcome", "native", "why", "fail_open_error")
			t.setNativeTurnVerdict(true)
			return omniRouteNative
		}
		if v.needs {
			t.setNativeTurnVerdict(false)
			return omniRouteDirector
		}
		t.log.Info("voice talk loop: omni route native (classifier no)",
			"kind", "omni_route", "outcome", "native", "why", "classifier")
		t.setNativeTurnVerdict(true)
		return omniRouteNative
	case <-ctx.Done():
		t.log.Info("voice talk loop: omni route fail-open (classifier timeout)",
			"kind", "omni_route", "outcome", "native", "why", "fail_open_timeout",
			"budget_ms", budget)
		t.setNativeTurnVerdict(true)
		return omniRouteNative
	}
}

// setNativeTurnVerdict records the CURRENT turn's route verdict for the
// H24 said-frame correlation: the child's said frame carries no turn id,
// so NoteHostedSaidFinal consults this latch to decide whether a final
// hosted segment is a NATIVE-turn assistant row (omni-native source) or
// DIRECTOR-turn echo traffic (row owned by the binding's RunTurn — the
// loop must not double-row it, the H15 one-writer-per-row pin).
// Run-owned write; read from the daemon's frame-router goroutine.
func (t *TalkLoop) setNativeTurnVerdict(native bool) {
	t.omniMu.Lock()
	t.nativeTurnOn = native
	t.omniMu.Unlock()
}

// logOmniRouterInert returns true when the once-per-call inert-router
// INFO was already emitted (the M10 latch — one line per call, never
// per turn).
func (t *TalkLoop) logOmniRouterInert() bool {
	t.omniMu.Lock()
	defer t.omniMu.Unlock()
	if t.omniRouterInertLogged {
		return true
	}
	t.omniRouterInertLogged = true
	return false
}

// NoteHostedSaidFinal is the daemon routeFrame entry for one FINAL
// hosted said frame (H24). It stamps the A3/R9 audio-activity feed
// (lastHostedSaidAt: the hosted model just spoke — the silence nudge
// must defer over it like it defers over paced local audio) and, when
// the CURRENT turn's route verdict was NATIVE, appends the C-O9
// assistant transcript row with source TranscriptSourceOmniNative
// through the existing appendTurnRow path. A DIRECTOR turn's hosted
// speech is echoed transcript traffic the binding's RunTurn already
// rows — no second row (the H15 one-writer pin). LIMITATION (pinned,
// reported): correlation rides the current-turn latch because the
// frame shape is frozen ({call_id,event:said,text,final}, voiceframe
// is F1-owned); a final that arrives after a newer prompt already
// re-routed the turn lands audio-stamp + echo-roster feed only, never
// a mis-attributed row. The echo-roster feed itself happens at the
// daemon routeFrame site (voice.RecordSpoken, R9).
func (t *TalkLoop) NoteHostedSaidFinal(ccid, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	t.omniMu.Lock()
	t.lastHostedSaidAt = t.now()
	native := t.nativeTurnOn
	t.omniMu.Unlock()
	if !native {
		return
	}
	t.log.Info("voice talk loop: hosted native speech row",
		"ccid", ccid, "kind", "omni_native_row",
		"text_preview", previewPrompt(text))
	appendTurnRow(context.Background(), ccid, "assistant", text, TranscriptSourceOmniNative)
}

// HostedSaidActive reports whether a FINAL hosted said frame landed
// within window — the A3/R9 nudge-deferral feed for omni legs (a NATIVE
// turn speaks no daemon say, so the splice tail never moves and the
// pre-omni seam would report silence while the hosted model is mid-
// sentence; the said stamp IS the hosted audio-truth edge). False on a
// zero stamp. The daemon's wiring consults it ONLY behind omniActive,
// so every cascade/phone construction keeps the exact nil-seam shape.
func (t *TalkLoop) HostedSaidActive(window time.Duration) bool {
	if window <= 0 {
		return false
	}
	t.omniMu.Lock()
	defer t.omniMu.Unlock()
	if t.lastHostedSaidAt.IsZero() {
		return false
	}
	return t.now().Sub(t.lastHostedSaidAt) < window
}

// say sends one say frame. last marks the final sentence of a turn.
// It delegates to sayClip with an empty clip key, so the single-audible
// choke (RecordSpoken on every successful send — echo_roster.go) lives in
// exactly one place.
func (t *TalkLoop) say(ccid, text string, last bool) error {
	return t.sayClip(ccid, text, "", last)
}

// streamMeta carries the CT8 additive frame fields for one streamed say.
// The variadic parameter on sayClip keeps every legacy call site identical
// (zero value = fields omitted on the wire).
type streamMeta struct {
	seq   int
	llmMs int64
}

// sayStream speaks one streamed sentence (branch 02, CT8). It delegates
// through sayClip — the single-audible choke — so RecordSpoken and the
// event/telemetry path stay in one place. Content lane: the clip key is
// stamped only under ContentClipOK (CP3 tree amendment); with the flag
// false the frame is today's live-synth shape, no clip_id at all. Unlike
// sayScripted, it does NOT call RecordSpokenLine: a reply's transcript
// home is binding.Run's full-reply row (CT7 P4), so a row per streamed
// sentence would double-row the answer and break the
// "transcript/history unchanged" invariant.
func (t *TalkLoop) sayStream(ccid, text string, last bool, meta streamMeta) error {
	return t.sayClip(ccid, text, t.contentClip(text), last, meta)
}

// omniInjectMode is the C-O1 mode string carried on every inject frame
// this loop emits. The loop-level mode comes from the wiring's resolved
// config (voice.ResolveOmni at construction — row > global chain); the
// per-turn override (voice.ResolveOmniMode) rides a later wiring pass,
// so the loop config carries the effective per-call value here.
func (t *TalkLoop) omniInjectMode() string {
	if t.cfg.OmniInjectMode != "" {
		return t.cfg.OmniInjectMode
	}
	return OmniInjectParaphrase
}

// sendInject emits one C-O3 inject frame (the omni-leg replacement of
// the say choke): same text transcript source (R6), the resolved mode,
// and turnSeq stamped ONLY on dispatch-derived injects (scripted lanes
// omit it — omitempty keeps the key off the wire). last is carried in
// the frame's Last flag so the child's turn-boundary machinery keeps
// working unchanged on the hosted leg.
func (t *TalkLoop) sendInject(ccid, text string, turnSeq int, last bool) error {
	f := Frame{
		CallID: ccid,
		Event:  EventInject,
		Text:   text,
		Mode:   t.omniInjectMode(),
		Last:   &last,
	}
	if turnSeq > 0 {
		f.TurnSeq = turnSeq
	}
	err := t.deps.Send(f)
	if err == nil && strings.TrimSpace(text) != "" {
		// Cross-call echo + telemetry parity with the say choke (the
		// inject IS this call's spoken output on a hosted leg).
		RecordSpoken(ccid, text)
		t.emitEvent(ccid, EventInput{
			Kind:   EventKindSaid,
			Text:   text,
			Words:  len(strings.Fields(text)),
			Source: t.saidVoiceSource(),
		})
	}
	return err
}

// sayScripted sends one SCRIPTED (filler-class) line — greeting, filler,
// silence nudge, fragment clarify, fallback, farewell — and on a
// successful send routes the text through the optional RecordSpokenLine
// transcript seam, so the stored call transcript shows every line the
// caller actually heard, not just the LLM turn rows (call
// local-9b2b7e4bdcf29778: the printout claimed "1 user / 1 assistant"
// through a greeting + two nudges + an interrupted reply). Reply
// sentences never route here (binding.Run's turn row is their
// transcript home already). The seam failure is logged, never fatal — a
// lost bookkeeping row must not cut the caller's audio.
func (t *TalkLoop) sayScripted(ccid, text, clipID string, last bool) error {
	// Omni director lane (C-O3): scripted lanes route to inject at this
	// ONE chokepoint — same transcript seam, zero say frames.
	if t.deps.OmniLeg {
		err := t.sendInject(ccid, text, 0, last)
		if err == nil && t.deps.RecordSpokenLine != nil && strings.TrimSpace(text) != "" {
			t.deps.RecordSpokenLine(ccid, text)
		}
		return err
	}
	err := t.sayClip(ccid, text, clipID, last)
	if err == nil && t.deps.RecordSpokenLine != nil && strings.TrimSpace(text) != "" {
		t.deps.RecordSpokenLine(ccid, text)
	}
	return err
}

// sayClip sends one say frame that may carry a pre-rendered clip key
// (Contracts C1 + C3, leaf 04). clipID is the 64-hex clipstore key of
// text when the call's TTS identity resolved; an EMPTY clipID omits the
// wire field entirely (omitempty), so the frame is byte-identical to a
// plain say — the nil-identity / live-synth path is today's shape. The
// text ALWAYS rides the frame: a child whose store misses the key
// synthesizes frame.Text live (internal/voicechild/clips.go), so a
// clip_id on a line the planner never rendered is a miss, never a mute.
// This is the single-audible choke for ALL agent speech (CROSS-CALL ECHO
// CONTRACT, 2026-11-11): say delegates here; every new say variant MUST
// too. RecordSpoken runs only on a successful send (a frame that never
// left the daemon produced no room audio, so it must not gate anything).
func (t *TalkLoop) sayClip(ccid, text, clipID string, last bool, stream ...streamMeta) error {
	lastFlag := last
	var meta streamMeta
	if len(stream) > 0 {
		meta = stream[0]
	}
	err := t.deps.Send(Frame{
		CallID:    ccid,
		Event:     EventSay,
		Text:      text,
		Last:      &lastFlag,
		ClipID:    clipID,
		StreamSeq: meta.seq,
		LLMMs:     meta.llmMs,
	})
	// CROSS-CALL ECHO CONTRACT (2026-11-11): say is the single choke for
	// ALL agent speech (greeting, filler, replies, fallback, fragment
	// clarify), so this is where the process-wide roster learns what each
	// live call is speaking. Recorded only on a successful send (a frame
	// that never left the daemon produced no room audio, so it must not
	// gate anything). The empty turn-final flush marker is a no-op inside
	// the roster. See echo_roster.go for the full contract.
	if err == nil {
		RecordSpoken(ccid, text)
		if strings.TrimSpace(text) != "" {
			// Voice attribution (additive): clipID non-empty = this
			// line is served (or at least keyable) from the pre-rendered
			// clip store, so the operator sees "said (clip):"; otherwise
			// the resolved TTS identity names the live synth voice.
			source := t.saidVoiceSource()
			if clipID != "" {
				source = "clip"
			}
			t.emitEvent(ccid, EventInput{
				Kind:   EventKindSaid,
				Text:   text,
				Words:  len(strings.Fields(text)),
				Source: source,
			})
		}
	}
	return err
}

// speakFarewell speaks one farewell-lane goodbye for the R5 rule: it
// cancels any in-flight draft (a bye supersedes an answer the caller is
// walking away from — the same skip shape as the fragment clarify, no LLM
// turn), then sends the line as a FINAL (last:true) say with clip_id so
// the child's turn-final flush + played-drain machinery completes the
// audio before teardown. Exactly-once per call (farewellSpoken latch).
// Runs on the Run goroutine (dispatchPrompt), so the cursor and latch are
// lock-free like fillerIdx. Returns false when the latch already fired
// (a repeat bye never double-speaks) or no line resolves.
//
// Omni director lane (C-O3, plan 20261128-voice-omni-leg leaf 04/05):
// the line routes through sayScripted to an INJECT frame (zero say
// frames), which is APPEND-TEXT to the hosted session — the hosted
// model synthesizes and plays the goodbye itself, and there is no local
// played edge to drain against. speakOmniFarewellDrain therefore holds
// the call open for omniFarewellDrainWindow before the teardown so the
// model can speak the line; the window is timer- and ctx-driven (NEVER
// a sleep — hooks BAN time.Sleep in production), cancellable, and the
// inject is sent BEFORE the end fan-out (program order on this
// goroutine), so the frame can never race a closed session. A failed
// inject still drains (the teardown proceeds; the window costs at most
// the configured bound).
func (t *TalkLoop) speakFarewell(ctx context.Context, ccid string) bool {
	if t.farewellSpoken {
		t.log.Info("voice talk loop: farewell already spoken; bye ignored",
			"ccid", ccid, "lane", string(LaneFarewell))
		return false
	}
	line := t.farewellLine()
	if line == "" {
		return false
	}
	t.farewellSpoken = true
	// Cancel any live draft so its verdicts cannot interleave a reply
	// under the goodbye (and the grace filler cannot zombie behind it).
	t.cancelPipeline(ccid, "farewell")
	if err := t.sayScripted(ccid, line, t.clipID(line), true); err != nil {
		t.log.Warn("voice talk loop: farewell send failed", "ccid", ccid, "error", err)
		return true // the latch fired: a failed send must not re-arm the rule
	}
	// Omni director lane (leaf 04/05, T2): the farewell left as an
	// inject (sayScripted's C-O3 branch) — the hosted model speaks it,
	// so hold the call open for the drain window BEFORE the teardown
	// fan-out (dispatchPrompt -> t.end -> OnEnd -> releaseCall). Local
	// legs keep the played-drain shape byte-identical (no window, no
	// timer).
	if t.deps.OmniLeg {
		t.speakOmniFarewellDrain(ctx, ccid)
	}
	t.log.Info("voice talk loop: farewell",
		"ccid", ccid, "kind", "farewell", "line", line,
		"lane", string(LaneFarewell), "clip", t.cfg.Identity != nil)
	t.sayProgress(ccid)
	return true
}

// omniFarewellDrainWindow is the T2 farewell drain window on an omni
// leg: how long the call stays open after the farewell inject so the
// hosted model can synthesize and play the goodbye before teardown
// kills the session. Basis (frozen research doc
// docs/research/gemini-live-wire.md §Lifecycle): send_client_content is
// supported throughout the ENTIRE session lifecycle and turn_complete
// semantics are client-side, but the server keeps generating after the
// append — generationComplete may lag the append under realtime
// playback ("delay between generation_complete and turn_complete that
// is caused by model waiting for playback to finish"), and there is no
// played edge from a hosted leg to arm a watched drain against. A short
// fixed bound is therefore the only available teardown guidance; 2 s
// covers a goodbye-length synthesis + playback start without holding a
// dead call open (the hangup-timeout budget: the window is bounded,
// cancellable, and never exceeds the silence/turn timeout shapes).
const omniFarewellDrainWindow = 2 * time.Second

// speakOmniFarewellDrain holds the Run goroutine for the omni farewell
// drain window after a SUCCESSFUL farewell inject (T2). Timer + ctx
// driven — never a sleep (production hooks ban time.Sleep): the first
// of the window timer or the run ctx cancelling wins, so an external
// teardown (releaseCall cancels the per-call ctx) never waits out the
// full window and the drain can never outlive the loop. Runs on the
// Run goroutine (called from speakFarewell <- dispatchPrompt), which
// is the same ordering guarantee the local-leg farewell relies on:
// the inject is already on the wire, and end() fans out only after
// this returns.
func (t *TalkLoop) speakOmniFarewellDrain(ctx context.Context, ccid string) {
	timer := time.NewTimer(omniFarewellDrainWindow)
	defer timer.Stop()
	t.log.Info("voice talk loop: omni farewell drain",
		"ccid", ccid, "kind", "omni_farewell_drain",
		"window_ms", omniFarewellDrainWindow.Milliseconds())
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

// clipID returns the C1 clip key of a filler-class line under the call's
// resolved TTS identity — the EXACT inputs the clip planner renders and
// the store keys by, so a loop-said line hits the store iff the planner
// pre-rendered it. "" (no clip_id on the frame) whenever the identity is
// nil (a call whose daemon predates the clip plan — byte-identical
// today) or the frame carries no speakable text (the turn-final flush
// marker).
func (t *TalkLoop) clipID(text string) string {
	if t.cfg.Identity == nil || text == "" {
		return ""
	}
	id := t.cfg.Identity
	return clipstore.ClipKey(text, id.Vendor, id.Model, id.Voice, id.RefHash)
}

// saidVoiceSource is the additive speaker attribution (voice speaker-
// attribution improvement): the VOICE label an operator sees next to a
// said line so a clip-backed line and a live-qwen3 line are
// distinguishable at a glance. The clip lane reports "clip"; the live
// lane reports the resolved TTS identity — "qwen3" bare when no voice
// id resolves, "qwen3/vc_ce7d47c6" when it does, and bare
// <vendor> otherwise. "" (identity unset — an old-daemon shape) keeps
// the plain "said:" render byte-identical.
func (t *TalkLoop) saidVoiceSource() string {
	if t.cfg.Identity == nil {
		return ""
	}
	id := t.cfg.Identity
	if id.Voice != "" {
		return id.Vendor + "/" + id.Voice
	}
	return id.Vendor
}

// contentClip is the CONTENT-lane clip authorisation (CP3 tree
// amendment): a reply sentence carries the clip key its text hashes to
// ONLY under ContentClipOK. With the flag false this returns "" for every
// text, so a content say is pre-tree byte-identical (no clip_id field).
func (t *TalkLoop) contentClip(text string) string {
	if !t.cfg.ContentClipOK {
		return ""
	}
	return t.clipID(text)
}

// pickPoolLine round-robins one line out of a class-keyed opening pool
// with PickLine's exact cursor discipline (lanes.go): the cursor advances
// past the picked line, and nil picks the first line without advancing.
// An empty pool picks nothing (""), which is CP3's live-turn fall-through.
func pickPoolLine(pool []string, cursor *int) string {
	if len(pool) == 0 {
		return ""
	}
	if cursor == nil {
		return pool[0]
	}
	idx := *cursor % len(pool)
	if idx < 0 {
		idx += len(pool)
	}
	*cursor = idx + 1
	return pool[idx]
}

// speakOpeningLine is CP3's opening branch: it speaks ONE cached,
// class-keyed line in place of an employee turn for the FIRST final of a
// call, and reports whether it did. Every miss is a FALSE fall-through to
// the live turn, never an error:
//
//  1. ClassifyAnswer returns "" -> no class, and the class-agnostic ""
//     pool is deliberately NOT consulted (the two "" meanings differ).
//  2. OpeningLines[class], else OpeningLines[""]; PickLine "" -> miss.
//  3. no clip identity -> miss (no clip_id could be stamped).
//  4. the SAME supervisor allowance a content sentence gets; denial or a
//     check error -> miss (fail closed to the live turn).
//  5. the line rides sayScripted -> sayClip (the single-audible choke,
//     clip_id stamped) and its RecordSpokenLine seam appends the ONE
//     assistant row; the caller's words already have their user row from
//     the heard path. The caller starts NO turn, so the caller hears the
//     line exactly once (a turn here would answer on top of it).
//     CP3 step 5's history half: RecordOpeningHistory then appends the
//     (caller utterance, line) exchange to the SESSION history the next
//     turn's prompt is rendered from — without it the model would never
//     see that it already spoke the line. Separate stores, one row each.
//
// Text always rides the say frame, so a clipstore miss falls through to
// the child's live synth with no extra code (CP3 step 6).
func (t *TalkLoop) speakOpeningLine(ctx context.Context, ccid, text string) bool {
	if t.deps.ClassifyAnswer == nil {
		return false
	}
	class := t.deps.ClassifyAnswer(text)
	// "" (classifier disabled/never ran) AND AnswerUncertain (the caller's
	// first words were not a placeable answer - a hello, a noise, an
	// unrelated question) are both NO CLASS: run the live turn and keep the
	// branch opportunity open for a later final. Before 2026-12-02 the
	// uncertain verdict consumed the latch and spoke the generic fallback
	// line mid-conversation (live-verified regression: the caller's first
	// "here." got the opener, and the real yes/no answer then waited on a
	// full LLM turn). A class NAMED but unservable (empty pool after
	// fallback, denial, send failure) still consumes below, so a denial
	// never re-tries the branch on every final.
	if class == "" || class == AnswerUncertain {
		return false
	}
	// Attempted with a real class: consume the opportunity regardless of
	// whether this call ends up speaking (pool miss / denial / send error
	// fall through to the live turn below).
	t.firstFinalSeen = true
	pool := t.cfg.OpeningLines[class]
	if len(pool) == 0 {
		pool = t.cfg.OpeningLines[""]
	}
	line := pickPoolLine(pool, &t.openingIdx)
	if line == "" {
		return false
	}
	clipID := t.clipID(line)
	if clipID == "" {
		return false
	}
	if t.deps.Supervisor == nil {
		return false
	}
	v, err := t.deps.Supervisor.Check(ctx, ccid, line)
	if err != nil {
		if ctx.Err() == nil {
			t.log.Warn("voice talk loop: opening line check failed; live turn",
				"ccid", ccid, "class", class, "error", err)
		}
		return false
	}
	if !v.Allowed {
		t.log.Info("voice talk loop: opening line denied; live turn",
			"ccid", ccid, "class", class, "reason", v.Reason)
		return false
	}
	if err := t.sayScripted(ccid, line, clipID, false); err != nil {
		t.log.Warn("voice talk loop: opening line send failed; live turn",
			"ccid", ccid, "class", class, "error", err)
		return false
	}
	// CP3 step 5 (history half): the branch spoke INSTEAD of a turn, so
	// the session history the NEXT turn's prompt is rendered from has no
	// record that this line was said. Append the caller's triggering
	// utterance + the line there (user then assistant) through the
	// optional seam; nil = no write (every non-opening loop is
	// byte-identical). The CALL transcript row is RecordSpokenLine's,
	// already written by sayScripted above — nothing is double-rowed.
	if t.deps.RecordOpeningHistory != nil {
		t.deps.RecordOpeningHistory(ccid, text, line)
	}
	// CP9: names and counts only. The line itself is conversational
	// content and never reaches a log.
	t.log.Info("voice opening branch",
		"ccid", ccid, "class", class, "chars", len(line),
		"lane", string(LaneOpening), "clip", true)
	return true
}

// farewellPhrases is the builtin R5 bye-phrase set (leaf
// 20261113-filler-clips/04): matched against the WHOLE normalized caller
// utterance, case- and punctuation-insensitive. A phrase embedded in a
// longer sentence never matches ("bye for now to the router issue" is a
// real question). Keep the list small and documented — a cheap rule,
// deliberately no LLM.
var farewellPhrases = []string{"bye", "goodbye", "see ya", "see you", "talk later", "later", "that's all"}

// isFarewellUtterance reports whether the caller's final prompt is a
// whole-utterance goodbye per the R5 builtin rule.
func isFarewellUtterance(text string) bool {
	norm := normalizeUtterance(text)
	if norm == "" {
		return false
	}
	for _, p := range farewellPhrases {
		if norm == normalizeUtterance(p) {
			return true
		}
	}
	return false
}

// normalizeUtterance lowercases, strips punctuation, and collapses
// whitespace for whole-utterance bye matching ("Goodbye!" -> "goodbye",
// "See  ya!" -> "see ya", "that's all" -> "thats all").
func normalizeUtterance(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := true // suppresses a leading space
	for _, r := range s {
		switch {
		case r == ' ' || r == '	' || r == '\n' || r == '\r':
			if !prevSpace {
				b.WriteRune(' ')
				prevSpace = true
			}
		case unicodeIsPunct(r):
			// stripped; a comma never joins words into a phrase
			if !prevSpace {
				b.WriteRune(' ')
				prevSpace = true
			}
		default:
			b.WriteRune(r)
			prevSpace = false
		}
	}
	return strings.TrimSpace(b.String())
}

// unicodeIsPunct reports whether r is a unicode punct/symbol (the
// farewell-rule's strip set) without pulling unicode into the import
// block used by the hot path.
func unicodeIsPunct(r rune) bool {
	switch r {
	case '!', '"', '#', '$', '%', '&', '\'', '(', ')', '*', '+', ',', '-', '.', '/',
		':', ';', '<', '=', '>', '?', '@', '[', ']', '^', '_', '`', '{', '|', '}', '~',
		'…':
		return true
	}
	return false
}

// farewellPoolConfigured reports whether ANY farewell line is resolvable
// (C5 lane or the legacy scalar pool) without consuming a round-robin
// cursor — the rule must not advance the pool on non-bye prompts.
func (t *TalkLoop) farewellPoolConfigured() bool {
	if len(t.cfg.FarewellLines) > 0 {
		return true
	}
	for _, ll := range t.cfg.Lanes {
		if ll.Lane == LaneFarewell {
			return true
		}
	}
	return false
}

// sayProgress publishes one allowed-say progress event through the binding
// (nil-safe: tests without a binding skip it).
func (t *TalkLoop) sayProgress(ccid string) {
	if t.deps.Binding != nil {
		t.deps.Binding.PublishSay(ccid)
	}
}

// end tears the call down once with the given reason.
func (t *TalkLoop) end(ccid, reason string) {
	t.endOnce.Do(func() {
		t.log.Info("voice talk loop: call ended", "ccid", ccid, "reason", reason)
		t.emitEvent(ccid, EventInput{Kind: EventKindCallEnded, Reason: reason})
		// CROSS-CALL ECHO CONTRACT (2026-11-11): drop this call's roster
		// entries at teardown (hygiene only — TTL ages them out within
		// 30 s regardless; a dead call's speech should stop gating early).
		ClearSpoken(ccid)
		t.deps.OnEnd(ccid, reason)
	})
}

// Run consumes this call's frames and plays the pipelined verdicts until an
// end frame, a timer, or ctx cancellation ends the call. It lives for the
// call: the wiring spawns it when the media bridge registers and cancels it
// on teardown.
func (t *TalkLoop) Run(ctx context.Context, call Instance) error {
	ccid := call.CallControlID
	// Telemetry key (bughunt 2026-11-11 C-14): publish the live ccid for
	// the link coordinator's floor-lifecycle ring emissions (Bind reads
	// it). Stored before the greeting so an early idle edge is already
	// keyed correctly.
	t.runCcid.Store(ccid)

	// Greeting first (spec call flow: the agent speaks first on a
	// connected call; fact-free, interruptible, never supervisor-gated).
	// SuppressGreeting (link half-duplex B side): exactly ONE side of a
	// link greets - A's greeting crosses B's mic as B's first final
	// prompt (the conversation seed), so B opening silent prevents the
	// live-run defect of two employees saying hello at once.
	if line := t.greetingLine(); line != "" && !t.cfg.SuppressGreeting {
		if err := t.sayScripted(ccid, line, t.clipID(line), false); err != nil {
			t.log.Warn("voice talk loop: greeting send failed", "ccid", ccid, "error", err)
		}
	}

	// Post-greeting line (plan 20261130-voice-opening-prewarm, leaf 08b):
	// the tier-2 personalized inbound greeting, already resolved to a
	// store-ready clip by the wiring. It rides the SAME scripted-say path
	// as the greeting (clip_id + transcript row), starts no turn, arms
	// nothing, and a send failure is a WARN - the call is already live and
	// one missing nicety must never change the loop's shape. Empty (the
	// default) makes this block a no-op: byte-identical to pre-08b.
	if line := t.cfg.PostGreetingLine; line != "" {
		if err := t.sayScripted(ccid, line, t.clipID(line), false); err != nil {
			t.log.Warn("voice talk loop: post-greeting line send failed", "ccid", ccid, "error", err)
		}
	}

	// Link half-duplex: a prompt parked at loop exit is logged and
	// dropped, never silently leaked into a dead call (the closure would
	// dispatch into a loop nobody is selecting on).
	defer t.dropHeld(ccid, "loop ended")

	// Max-duration timer (voice.max_call_minutes).
	var maxC <-chan time.Time
	if t.cfg.MaxCallMinutes > 0 {
		timer := time.NewTimer(time.Duration(t.cfg.MaxCallMinutes) * time.Minute)
		defer timer.Stop()
		maxC = timer.C
	}

	// Silence timer (voice.silence_prompt_seconds): re-armed after every
	// turn (final prompt dispatched -> reply fully spoken).
	//
	// TURN-AWARE silence (bughunt 2026-11-08): while a turn is in flight
	// (t.cur != nil, i.e. prompt dispatched, turn-final say not yet
	// flushed), the silence window is SUSPENDED - a slow cloud LLM (30-90s)
	// must not be reaped by the 45s silence clock before its reply is
	// spoken. Concretely: the final-prompt handler stops the silence timer
	// instead of re-arming it; the draft-drain branch re-arms a fresh
	// window once the reply is out. Between prompts (caller quiet), the
	// two-fire silence structure is unchanged: first fire nudges, second
	// hangs up.
	//
	// Timer discipline (M5): never Reset a timer whose fire may already
	// be buffered (or racing Stop) — the stale value would be consumed
	// by the next select and double-fire the silence path. Instead every
	// re-arm abandons the old timer and arms a FRESH one: a stale fire
	// lands in an orphaned channel nobody reads and is GC'd with the old
	// timer; the new window starts clean.
	//
	// Two windows: the FIRST window (and every re-arm after a spoken
	// turn) is S = SilencePromptSeconds; after the nudge fires the re-arm
	// uses H = SilenceHangupAfterSeconds (S when H <= 0 - legacy
	// double-window equivalence). silenceWindowUnit is the ms-tunable
	// seam for tests (second scale by default; the package test suite
	// mutates it only from silence-window tests, which never run in
	// parallel - go test runs package tests sequentially).
	var silenceTimer *time.Timer
	var silenceC <-chan time.Time
	// silenceArmedAt stamps when the live window was armed, so the fire
	// telemetry can report the REAL elapsed window (after_s) - with H
	// configured the two windows differ and the log line alone would
	// under-report the gap since the nudge.
	var silenceArmedAt time.Time
	// silenceArmedSeconds remembers the window length the live timer was
	// armed with, so an audio-aware DEFERRAL re-arms the SAME window
	// (self-talk fix, call local-53b347f028f0a43f) instead of guessing.
	var silenceArmedSeconds int
	// silenceDeferrals counts CONSECUTIVE audio-aware deferrals of the
	// live window (capped at silenceAudioDeferralCap): a text-drain
	// re-arm or a real nudge starts a fresh silent stretch and resets
	// it. silenceCapSkipsNudge leaves the streak at the cap so the
	// following fire cannot defer again.
	var silenceDeferrals int
	var callerDeferrals int
	rearmSilenceWindow := func(seconds int) {
		if seconds <= 0 {
			return
		}
		if silenceTimer != nil {
			silenceTimer.Stop()
		}
		silenceTimer = time.NewTimer(time.Duration(seconds) * silenceWindowUnit)
		silenceC = silenceTimer.C
		silenceArmedAt = t.now()
		silenceArmedSeconds = seconds
	}
	rearmSilence := func() {
		if t.cfg.SilencePromptSeconds <= 0 {
			return
		}
		// A fresh turn just drained: the audio-deferral streak restarts
		// with the new window (the fire-time check below still defers
		// while this turn's reply audio paces - defect S1).
		silenceDeferrals = 0
		callerDeferrals = 0
		rearmSilenceWindow(t.cfg.SilencePromptSeconds)
	}
	stopSilence := func() {
		if silenceTimer != nil {
			silenceTimer.Stop()
		}
		silenceC = nil
	}
	rearmSilence()
	defer stopSilence()

	// Turn hard cap (voice.turn_timeout_seconds, opt-in, default 0 =
	// disabled): bounds a hung employee LLM. The silence timer cannot
	// reap an in-flight turn, so without this cap a wedged turn keeps
	// the call alive forever. The timer arms FRESH at each final-prompt
	// dispatch and stops when the draft drains; a fire with no live
	// pipeline is a dropped no-op (the turn finished inside the cap).
	var turnTimer *time.Timer
	var turnTimerC <-chan time.Time
	armTurn := func() {
		if t.cfg.TurnTimeoutSeconds <= 0 {
			return
		}
		if turnTimer != nil {
			turnTimer.Stop()
		}
		turnTimer = time.NewTimer(time.Duration(t.cfg.TurnTimeoutSeconds) * time.Second)
		turnTimerC = turnTimer.C
	}
	stopTurn := func() {
		if turnTimer != nil {
			turnTimer.Stop()
		}
		turnTimerC = nil
	}
	defer stopTurn()

	// current drains the live pipeline's verdict channel, or nil between
	// prompts. A nil channel is the DISARMED verdict arm: select never
	// picks it, so the drain branch stays parked while a turn is in
	// flight (the silence clock is suspended). The cancel path re-arms
	// the clock through the dedicated drain channel instead (see
	// drainSignal) rather than by making this channel readable.
	current := func() chan verdict {
		t.interruptMu.Lock()
		defer t.interruptMu.Unlock()
		if t.cur == nil {
			return nil
		}
		return t.cur.checks
	}

	// flushTurnEnd sends the turn-final say flush (last:true) exactly
	// once per draft (M2): the final verdict usually carries it, but a
	// draft whose final sentence was DENIED after earlier sentences were
	// spoken (or which ended with an empty reply) reaches the channel
	// close with no last:true sent, leaving the child's turn-taking
	// without its end marker. On an omni leg the empty marker is
	// DROPPED: the hosted session has no say/played drain machinery to
	// signal, and an empty inject frame would be wire noise (C-O3).
	flushTurnEnd := func(ccid string) {
		if t.deps.OmniLeg {
			return
		}
		t.interruptMu.Lock()
		p := t.cur
		if p == nil || p.turnEnded {
			t.interruptMu.Unlock()
			return
		}
		p.turnEnded = true
		t.interruptMu.Unlock()
		if err := t.say(ccid, "", true); err != nil {
			t.log.Warn("voice talk loop: final flush send failed", "ccid", ccid, "error", err)
		}
	}

	// dispatchPrompt is the EventPrompt final-prompt body, hoisted
	// into a Run-owned closure so the link half-duplex seam can park
	// it verbatim: held dispatch runs LATER on this same goroutine
	// (timer discipline + fillerIdx ownership untouched). stopSilence/
	// armTurn close over Run's timer locals, so this MUST live here.
	// speechEnd is the FINAL-prompt frame's arrival time — the STT
	// phase end — carried through a link park so stt_final measures the
	// true speech-end -> dispatch gap even for a delayed turn.
	dispatchPrompt := func(text string, speechEnd time.Time) {
		// Opening branch latch (CP3, widened 2026-12-02): the cached
		// opening line answers the first CLASSIFIABLE final of a call.
		// Uncertain finals (greetings, noise, unrelated chatter) do NOT
		// consume the latch - see speakOpeningLine. A classified attempt
		// consumes it even on a miss or denial, so the branch never
		// retries per final and can never double-speak behind a live
		// turn. An echo-dropped prompt never reaches here, so room echo
		// does not spend the latch.
		firstFinal := !t.firstFinalSeen
		// Farewell rule (R5, plan 20261113-filler-clips leaf 04): a
		// whole-utterance bye never starts an LLM turn — the loop
		// speaks one farewell-lane line as a FINAL (last:true) say
		// carrying the clip_id, then ends the call through the loop's
		// own teardown (t.end -> OnEnd -> managerHangup -> releaseCall
		// -> sendEndFrame), riding the SAME once-guarded fan-out a
		// silence hangup uses — never a second release path. The
		// farewell say is written to the shared text connection BEFORE
		// the end frame (program order on this goroutine), and the
		// last:true shape hands the child its turn-final flush +
		// played-drain guarantee (C1), so the goodbye audio completes
		// before teardown kills the leg. Zero-config (no farewell pool
		// resolvable) = the rule NEVER fires: "bye" rides the normal
		// turn path byte-identically. dispatchPrompt (and the
		// link-park release that re-runs it) lives on the Run
		// goroutine, so the farewell cursor/latch need no lock
		// (same discipline as fillerIdx).
		if t.farewellPoolConfigured() && isFarewellUtterance(text) {
			if t.speakFarewell(ctx, ccid) {
				t.end(ccid, "caller farewell")
			}
			return
		}
		// Opening branch (plan 20261130-voice-opening-prewarm, CP3): on
		// the FIRST final only, a recognized answer class with a
		// configured pool speaks the cached line INSTEAD of starting a
		// turn - the caller's words keep their heard-path row, the line
		// gets its RecordSpokenLine row, and NOTHING is dispatched (a
		// turn here would answer on top of the line: double speech).
		// Every miss inside speakOpeningLine falls through to the live
		// turn below, so a nil/empty OpeningLines map or a nil
		// ClassifyAnswer leaves this path byte-identical to pre-tree
		// (the short-circuit means neither seam is even consulted).
		if firstFinal && len(t.cfg.OpeningLines) > 0 && t.deps.ClassifyAnswer != nil {
			if t.speakOpeningLine(ctx, ccid, text) {
				// The line answered this prompt: no turn is in flight,
				// so there is no drain edge to re-arm the silence clock
				// - re-arm it fresh from the branch so the dead-air
				// nudge never lands right on top of the line.
				rearmSilence()
				return
			}
		}
		// The clock stops while the turn runs: the silence window
		// is turn-aware, and the draft-drain branch re-arms it
		// fresh once the reply is fully spoken (a slow 30-90s LLM
		// must not lose the call mid-generation). The turn cap
		// (opt-in) arms fresh per prompt for the same window.
		stopSilence()
		armTurn()
		t.silencePrompted = false
		callerDeferrals = 0
		// A newer prompt supersedes any in-flight draft (the
		// barge-in drop rule applies to a fresh question too).
		t.cancelPipeline(ccid, "supersede")
		// Omni director lane (A3/C-O7): the router consult happens
		// BEFORE any dispatch bookkeeping — a NATIVE verdict runs NO
		// employee loop and emits NO reply speech (bookkeeping only:
		// the user transcript row below, the hosted model keeps the
		// floor). The verdict is consulted only on omni legs.
		if t.deps.OmniLeg && t.routeHostedTurn(text) == omniRouteNative {
			// Bookkeeping only (C-O9): the user row rides the SAME
			// per-call transcript sink the say path uses — the row must
			// exist even though no loop runs (the wiring's prompt-frame
			// path appends it in production; this registry append keeps
			// the loop-side parity for wiring that registered the
			// sink). No timers stop, no pipeline spawns, no floor
			// effects: the hosted session continues natively.
			appendTurnRow(context.Background(), ccid, "user", text, "")
			return
		}
		// Pick the filler line on THIS goroutine (fillerIdx is
		// Run-owned); whether it speaks now (legacy grace==0) or
		// after the grace window is spawnPipeline's call (call
		// flow step 6: fact-free, so it needs no supervisor
		// verdict). The fragment-clarify line is picked here too,
		// but ONLY when the prompt's trailing-ellipsis shape trips
		// (isTrailingEllipsis is pure over the immutable text), so
		// the fragment cursor never advances on a non-fragment
		// prompt — today's scalar path only reads
		// cfg.FragmentClarify on the ellipsis shape, and the lane
		// pick must not consume a round on every dispatch.
		fragmentLine := ""
		if isTrailingEllipsis(text) {
			fragmentLine = t.fragmentClarifyLine()
		}
		t.spawnPipeline(ctx, call, text, t.fillerLine(), fragmentLine, speechEnd)
	}

	for {
		select {
		case <-ctx.Done():
			t.cancelPipeline(ccid, "teardown")
			t.end(ccid, "hangup")
			return ctx.Err()
		case <-maxC:
			t.cancelPipeline(ccid, "teardown")
			t.end(ccid, fmt.Sprintf("max_call_minutes reached (%d)", t.cfg.MaxCallMinutes))
			return nil
		case <-silenceC:
			silenceC = nil
			if t.cfg.SilencePromptSeconds <= 0 {
				continue
			}
			// A turn was in flight when this stale fire landed (the
			// final-prompt handler stops the timer; a fire already
			// buffered before the stop is possible). The silence path
			// must never reap an in-flight turn: drop the fire, keep
			// the clock stopped until the turn drains and re-arms it.
			if t.curPipeline() != nil {
				continue
			}
			// Caller speech holds the nudge and the hangup. The
			// agent-audio cap does not apply: a person who has
			// started talking is not dead air. A stuck-hot mic
			// still reaches the nudge after silenceCallerDeferralCap
			// consecutive holds.
			if callerDeferrals < silenceCallerDeferralCap && t.silenceCallerDefers(ccid) {
				callerDeferrals++
				// Escalation counters are deliberately NOT reset here:
				// a stuck-hot mic must not rewind the nudge/hangup ladder.
				// silencePrompted stays set after the nudge and
				// silenceDeferrals keeps its streak, so sustained holds
				// burn callerDeferrals to the cap and the next fire takes
				// the hangup leg (bounded escalation). Only a fresh
				// dispatch (dispatchPrompt) legitimately resets both.
				t.log.Info("voice talk loop: silence window held (caller speaking)",
					"ccid", ccid, "holds", callerDeferrals)
				t.emitEvent(ccid, EventInput{
					Kind:   EventKindSilenceDeferred,
					Reason: "caller",
				})
				rearmSilenceWindow(t.cfg.SilencePromptSeconds)
				continue
			}
			callerDeferrals = 0
			// Audio-aware deferral (self-talk fix, defect S1/S2, call
			// local-53b347f028f0a43f): the TEXT lane drains seconds
			// before the reply's AUDIO finishes pacing (measured: the
			// drain re-arm fired a 10 s window while the pacer was
			// still stalling chunks 1.3-3.8 s apart, and the nudge
			// landed on top of the agent's own voice - the operator
			// heard "two agents talking"). When the seam reports the
			// call's own audio active inside the expiring window,
			// DEFER: re-arm the same window instead of speaking.
			// Bounded at silenceAudioDeferralCap consecutive deferrals.
			// At the cap a still-active tail must not speak the nudge
			// over the agent (call local-a7588dbe40dbe78c):
			// silenceCapSkipsNudge advances the hangup ladder and the
			// following fire takes the existing hangup leg. A nil seam
			// is byte-identical. The same check covers the loop-start
			// window over the greeting's audio tail (S2).
			audioActive := t.silenceAudioActive(ccid, silenceArmedSeconds)
			if audioActive && silenceDeferrals < silenceAudioDeferralCap {
				silenceDeferrals++
				t.log.Info("voice talk loop: silence window deferred (agent audio active)",
					"ccid", ccid, "window_s", float64(silenceArmedSeconds),
					"deferrals", silenceDeferrals)
				t.emitEvent(ccid, EventInput{
					Kind:   EventKindSilenceDeferred,
					Reason: itoaSilence(silenceDeferrals),
				})
				rearmSilenceWindow(silenceArmedSeconds)
				continue
			}
			if silenceCapSkipsNudge(audioActive, silenceDeferrals, t.silencePrompted) {
				// Cap spent, agent still audible. Do not say the nudge.
				// Latch the ladder and re-arm H; leave the deferral
				// streak at the cap so the following fire cannot defer
				// again and takes the hangup leg below.
				t.silencePrompted = true
				t.log.Info("voice talk loop: silence nudge skipped (agent audio still active)",
					"ccid", ccid, "deferrals", silenceDeferrals)
				rearmSilenceWindow(t.silenceHangupSeconds())
				continue
			}
			silenceDeferrals = 0
			if !t.silencePrompted {
				// First fire: the dedicated dead-air nudge, then re-arm
				// with the hangup window H (S when H unset - legacy
				// double-window). Fallback chain inside
				// silencePromptLine: configured line -> fillerLine() ->
				// nothing. Reached only when agent audio is not active
				// (nil seam included).
				t.silencePrompted = true
				line := t.silencePromptLine()
				afterS := t.now().Sub(silenceArmedAt).Seconds()
				t.log.Info("voice talk loop: silence prompt",
					"ccid", ccid, "line", line, "after_s", afterS,
					"lane", string(LaneSilence), "clip", t.cfg.Identity != nil && line != "")
				if line != "" {
					if sayErr := t.sayScripted(ccid, line, t.clipID(line), false); sayErr != nil {
						t.log.Debug("talkloop: partial say dropped", "ccid", ccid, "err", sayErr)
					}
				}
				rearmSilenceWindow(t.silenceHangupSeconds())
				continue
			}
			// Hangup leg: the nudge already latched (spoken, or skipped
			// because agent audio was still active at the cap) and this
			// fire is not a fresh audio deferral. A stuck-audible stream
			// lands here on the fire after silenceCapSkipsNudge.
			t.cancelPipeline(ccid, "teardown")
			t.end(ccid, fmt.Sprintf("silence (%ds without caller speech after prompt)", t.silenceHangupSeconds()))
			return nil
		case <-turnTimerC:
			// Hard cap on ONE in-flight turn (opt-in). The fire is
			// consulted once: nil pipeline (turn already drained or
			// never started) means the cap missed its window - drop it
			// and let the silence path own the call from here.
			turnTimerC = nil
			if t.curPipeline() == nil {
				continue
			}
			t.cancelPipeline(ccid, "teardown")
			t.end(ccid, fmt.Sprintf("turn timeout (%ds without a spoken reply)", t.cfg.TurnTimeoutSeconds))
			return nil
		case <-t.drainSignal:
			// A cancelled draft ends the silence suspension (defect 7).
			// Only re-arm when NOTHING is in flight and the clock is
			// still stopped: after a supersede the signal lands while
			// the NEWER draft is already live, and re-arming there would
			// unsuspend the clock mid-generation (the fresh draft's own
			// drain branch re-arms instead). A live silenceC means some
			// other path already re-armed — never stomp a fresher window.
			if t.curPipeline() == nil && silenceC == nil {
				rearmSilence()
			}
		case vr, ok := <-current():
			if !ok {
				// Draft finished (checker closed the channel): the
				// turn is no longer in flight, so the silence clock
				// re-arms fresh from NOW (turn-aware suspension ends)
				// and the turn cap stands down.
				p := t.curPipeline()
				stopTurn()
				flushTurnEnd(ccid)
				t.logTurnFinal(ccid, p)
				t.clearPipeline()
				rearmSilence()
				if p != nil {
					// Link half-duplex: the speaker's stream is fully
					// flushed - the coordinator arms its drain margin
					// on this edge and releases the held side.
					t.publishTurnState(ccid, p.seq, TurnKindFinal)
				}
				continue
			}
			t.playVerdict(ccid, vr)
		case <-t.flush:
			// Link half-duplex release signal (coordinator's margin
			// fired, or teardown flush): dispatch the parked prompt on
			// THIS goroutine, preserving the Run-owned timer discipline.
			t.releaseHeld(ccid)
		case f, ok := <-t.frames:
			if !ok {
				t.cancelPipeline(ccid, "teardown")
				t.end(ccid, "hangup")
				return nil
			}
			switch f.Event {
			case EventPrompt:
				if f.Last == nil || !*f.Last {
					// Partial transcript: preview only, never a turn.
					continue
				}
				// CROSS-CALL ECHO CONTRACT (2026-11-11): a final prompt
				// that fuzzy-matches agent speech spoken by ANOTHER live
				// call inside the roster TTL is room echo (call A's TTS
				// out the speakers -> call B's mic -> whisper final ->
				// B would answer A: the "two agents answering each other"
				// defect, audit symptom (b)). Drop the DISPATCH — the call
				// lives on. This gate lives ONLY in the voice talk loop's
				// prompt path; agent/chat dispatch paths are untouched
				// by contract. LINK calls are exempt: a link is a
				// DELIBERATE two-agent conversation (the half-duplex
				// coordinator pins A's greeting crossing B's mic as the
				// conversation seed — internal/voice/AGENTS.md turn-taking
				// section), and the only loops that ever receive the
				// HoldPrompt/TurnState seams are link loops, so the seam
				// is the discriminator. Link speech is still RECORDED
				// (say-choke): a plain local/phone call that overhears a
				// link conversation must still drop the echo. The
				// short-prompt floor (echoMinPromptWords)
				// is enforced inside the roster; interaction with the
				// sibling 9f860991 min_turn_words gate is documented in
				// echo_roster.go (harmless overlap: that gate drops short
				// finals by length for every call, this floor just
				// declines to run the scorer on them).
				//
				// Telemetry posture: routeFrame already appended the
				// `heard` ring event BEFORE enqueueing this frame (the
				// mic really did hear it — keeping the ring honest means
				// we do NOT retroactively hide that), so we only append
				// the dispatch-drop marker here. The gate runs BEFORE
				// any dispatch bookkeeping (no timers stop, no pipeline
				// cancels, no park slot touched).
				if t.deps.HoldPrompt == nil && RecentOtherSpeech(ccid, f.Text) {
					// Pure no-op dispatch: no cancelPipeline, no timer
					// churn, no floor effects — an echo must not interrupt
					// a legitimate in-flight reply or touch the link park.
					t.log.Info("voice talk loop: echo prompt dropped (cross-call)",
						"ccid", ccid, "text_preview", previewPrompt(f.Text),
						"words", wordCount(f.Text))
					t.emitEvent(ccid, EventInput{
						Kind:   EventKindDropped,
						Text:   previewPrompt(f.Text),
						Reason: "cross-call echo",
					})
					continue
				}
				// HARD SERIALIZATION (#129, T-HR6): the backchannel-
				// class drop lives HERE, at the single pre-dispatch
				// choke point (same point as the dead-air/echo guard),
				// BEFORE any park: a dropped interjection never takes
				// the park slot, so no later release can flush it.
				// Nil seam (every non-link call) = zero effect, byte-
				// identical. The verdict touches no dispatch state.
				if t.deps.BackchannelGuard != nil && t.deps.BackchannelGuard(call, f.Text) {
					continue
				}
				// Link half-duplex seam: when a coordinator holds (the
				// other side of the link is mid-turn), park the dispatch
				// closure instead of running it - the prompt waits for
				// the speaker's turn_final + margin, then releases on
				// THIS goroutine via the flush channel. Nil HoldPrompt
				// (every non-link call) dispatches inline, byte-identical.
				if t.deps.HoldPrompt != nil {
					text := f.Text
					at := t.now() // speech-end: FINAL prompt frame arrival
					dispatch := func() { dispatchPrompt(text, at) }
					if !t.deps.HoldPrompt(call, dispatch) {
						t.parkPrompt(call, dispatch, text, at)
						continue
					}
					// Coordinator allows dispatch NOW: a prompt parked
					// from an earlier question is stale under the
					// latest-question-wins rule - drop it, then speak.
					t.dropHeld(ccid, "newer prompt took the floor")
					dispatch()
					continue
				}
				dispatchPrompt(f.Text, t.now())
			case EventInterrupt:
				t.handleInterrupt(ccid)
			case EventToolCall:
				// C-O7 vendor-native route (A3): the hosted model
				// requested a tool; the employee loop does NOT run for
				// this turn. With the daemon tool lane wired (04/03
				// handoff iv) the call executes ONCE through the existing
				// registry and the result rides the tool_response frame;
				// a nil lane keeps the echo-ack (the hosted session's
				// request/response pairing stays intact either way and
				// the turn cap stays well-defined). Loop-back: the frame
				// travels the same Send seam as say/inject. Tool name and
				// args never reach a log line (privacy C4).
				t.log.Info("voice talk loop: omni tool call",
					"ccid", ccid, "kind", "tool_call", "name", previewPrompt(f.Text))
				t.emitEvent(ccid, EventInput{Kind: "omni_tool_call", Text: previewPrompt(f.Text)})
				respText := f.Text
				if t.deps.ToolExec != nil {
					var argsJSON string
					name := f.Text
					if i := strings.IndexByte(f.Text, ' '); i >= 0 {
						name = f.Text[:i]
						argsJSON = f.Text[i+1:]
					}
					if result := t.deps.ToolExec(ctx, ccid, name, argsJSON); result != "" {
						respText = result
					}
				}
				if err := t.deps.Send(Frame{CallID: ccid, Event: EventToolResponse, Text: respText}); err != nil {
					t.log.Warn("voice talk loop: tool_response send failed", "ccid", ccid, "error", err)
				}
			case EventEnd:
				t.cancelPipeline(ccid, "teardown")
				t.end(ccid, namedEndReason(f.Reason))
				return nil
			default:
				// setup and unknown events are not the talk loop's
				// business; the splice and wiring own them.
			}
		}
	}
}

// spawnPipeline starts one prompt's draft-to-speech pipeline: the employee
// turn runs on its own context (cancelled on interrupt/teardown), sentences
// split, and a checker goroutine walks them one Check ahead of playback.
// Verdicts flow through p.checks; Run plays them in its select.
//
// Filler posture (leaf 02, dead-air fix): fillerLine is picked here (Run
// goroutine owns fillerIdx). With cfg.FillerGrace == 0 it speaks inline at
// dispatch (legacy behavior, byte-identical order pin); with a positive
// grace it arms a time.AfterFunc that speaks the line ONLY if the draft has
// still not produced its first allowed sentence when the window elapses.
// The closure re-checks under interruptMu that this pipeline is still the
// live draft before saying anything — a cancelled or hung-up draft never
// emits zombie filler.
//
// fragmentLine is the Run-picked clarification line ("" = no fragment
// handling — either no lane configured or the prompt is not a fragment);
// it is passed in, never re-picked here, so the fragment cursor stays
// Run-owned (spawnPipeline's checker goroutine must not touch it).
func (t *TalkLoop) spawnPipeline(ctx context.Context, call Instance, prompt, fillerLine, fragmentLine string, speechEnd time.Time) {
	ccid := call.CallControlID

	turnCtx, cancel := context.WithCancel(ctx)

	t.interruptMu.Lock()
	t.gen++
	t.seq++
	seq := t.seq
	dispatchedAt := t.now()
	p := &pipeline{
		gen:          t.gen,
		seq:          seq,
		cancel:       cancel,
		checks:       make(chan verdict, 1),
		fillerText:   fillerLine,
		dispatchedAt: dispatchedAt,
	}
	// A8 (C-O3): every DIRECTOR dispatch stamps the per-call
	// monotonically increasing turn_seq its inject frames carry - the
	// stale-inject guard correlates a dispatch with its injects.
	if t.deps.OmniLeg {
		p.turnSeq = int(seq)
		p.routed = "director"
	}
	t.cur = p
	t.interruptMu.Unlock()

	// NO loop-side user row on omni legs (H15): Binding.RunTurn - the
	// transcript home per the AGENTS.md contract - appends the user row
	// BEFORE its LLM step (defect-B ordering), and the retired
	// loop-side append double-rowed every omni turn (the dedupe sink
	// that used to gate this was removed with nothing replacing it).
	// One writer per row per turn.

	// Telemetry: the prompt actually dispatched a turn (non-speech finals
	// never reach this point — the child-side guard drops them before the
	// frame is sent). kind=prompt_dispatch (preview + words, unchanged).
	preview := prompt
	if runes := []rune(preview); len(runes) > 40 {
		preview = string(runes[:40]) + "…"
	}
	t.log.Info("voice talk loop: turn dispatch",
		"ccid", ccid, "seq", seq, "kind", "prompt_dispatch",
		"text_preview", preview, "words", wordCount(prompt))
	t.emitEvent(ccid, EventInput{Kind: EventKindDispatch, Text: preview, Words: wordCount(prompt)})

	// Per-phase STT telemetry: stt_final carries the FULL final transcript
	// and the speech-end -> dispatch latency. speechEnd is stamped when the
	// FINAL prompt frame reached the loop (the end of the caller's speech);
	// a hand-built caller with no frame timestamp falls back to the dispatch
	// instant so the phase reads 0 rather than a bogus multi-year gap.
	sttEnd := speechEnd
	if sttEnd.IsZero() {
		sttEnd = dispatchedAt
	}
	sttMs := dispatchedAt.Sub(sttEnd).Milliseconds()
	if sttMs < 0 {
		sttMs = 0
	}
	t.emitEvent(ccid, EventInput{Kind: EventKindSttFinal, Text: prompt, Ms: sttMs})

	// Link half-duplex: this side is now the speaker (the turn will
	// emit say frames) - the coordinator marks it busy so the OTHER
	// side's next final prompt parks instead of talking over it.
	if t.deps.TurnState != nil {
		t.publishTurnState(ccid, seq, TurnKindStart)
	}

	if fillerLine != "" {
		if t.cfg.FillerGrace <= 0 {
			// Legacy: speak immediately at dispatch (order pinned by
			// TestTalkLoopGreetingAndFiller's grace-0 sibling runs).
			t.interruptMu.Lock()
			p.utteranceOut = true // no filler can fire later for this draft
			p.fillerFired = true
			after := int64(0)
			t.interruptMu.Unlock()
			if err := t.sayScripted(ccid, fillerLine, t.clipID(fillerLine), false); err != nil {
				t.log.Warn("voice talk loop: filler send failed", "ccid", ccid, "error", err)
			}
			t.log.Info("voice talk loop: turn filler",
				"ccid", ccid, "seq", seq, "kind", "filler",
				"line", fillerLine, "after_ms", after,
				"lane", string(LaneFiller), "clip", t.cfg.Identity != nil)
		} else {
			grace := t.cfg.FillerGrace
			t.interruptMu.Lock()
			p.fillerPending = true
			p.fillerTimer = time.AfterFunc(grace, func() {
				// Timer goroutine: latch under interruptMu BEFORE any
				// I/O. Emit only if this draft is still live, nothing
				// has gone out for it yet, and its filler is still
				// pending (not superseded/cancelled/answered).
				t.interruptMu.Lock()
				if t.cur != p || !p.fillerPending || p.utteranceOut || p.fillerFired {
					t.interruptMu.Unlock()
					return
				}
				p.fillerPending = false
				p.fillerFired = true
				after := t.now().Sub(p.dispatchedAt).Milliseconds()
				t.interruptMu.Unlock()
				if err := t.sayScripted(ccid, p.fillerText, t.clipID(p.fillerText), false); err != nil {
					t.log.Warn("voice talk loop: delayed filler send failed", "ccid", ccid, "error", err)
					return
				}
				t.log.Info("voice talk loop: turn filler",
					"ccid", ccid, "seq", seq, "kind", "filler",
					"line", p.fillerText, "after_ms", after,
					"lane", string(LaneFiller), "clip", t.cfg.Identity != nil)
			})
			t.interruptMu.Unlock()
		}
	}

	// LLM -> TTS sentence streaming (branch 02, F7/F8/F10): stream when the
	// turn ctx already carries a sink (gate tests inject one there) OR when
	// the daemon installed a StreamEnabled gate — in the latter case CREATE
	// the sink here, on the turn ctx that Turns.Run receives, so the runner
	// can install the agent delta callback on the SAME sink this loop drains.
	// Context values flow down only: a sink created inside the runner would
	// be invisible here (production gap found by the e2e parity fixture).
	// With no sink the block is inert and the path is byte-identical (F8).
	sink := StreamSinkFrom(turnCtx)
	if sink == nil && t.deps.StreamEnabled != nil && t.deps.StreamEnabled(call) {
		sink = NewStreamSink()
		turnCtx = WithStreamSink(turnCtx, sink)
	}
	var spoken *streamedSpeech
	var streamDone chan struct{}
	if sink != nil {
		spoken = &streamedSpeech{}
		streamDone = make(chan struct{})
		go t.streamSayTurn(ccid, p, turnCtx, sink, dispatchedAt, spoken, streamDone)
	}

	go func() {
		// Fragment-clarify (voice.fragment_clarify): if the caller
		// trailed off into an unfinished fragment (whisper cut it
		// mid-thought and the endpointing layer already waited
		// fragment_confirm_ms with no continuation), speak the
		// configured clarification line and SKIP the LLM turn — a human
		// says "Was that all? I'm not sure I understand you" rather than
		// coldly answering the half-broken sentence. Fact-free like
		// filler, so it bypasses the supervisor gate. Empty config keeps
		// the legacy ready path; only the trailing-ellipsis shape trips
		// (a completed word/sentence never does), so a real one-word
		// command like "Stop." is never clarified away. The line was
		// picked on the Run goroutine (fragmentIdx, like fillerIdx); the
		// empty string means either no lane configured or the prompt is
		// not a fragment.
		if fragmentLine != "" && isTrailingEllipsis(prompt) {
			t.interruptMu.Lock()
			stale := t.gen != p.gen
			if !stale {
				p.utteranceOut = true
				p.fillerPending = false
				if p.fillerTimer != nil {
					p.fillerTimer.Stop()
					p.fillerTimer = nil
				}
				p.turnEnded = true
			}
			t.interruptMu.Unlock()
			if !stale {
				if err := t.sayScripted(ccid, fragmentLine, t.clipID(fragmentLine), true); err == nil {
					t.log.Info("voice talk loop: fragment clarify", "ccid", ccid, "seq", seq, "kind", "fragment_clarify", "line", fragmentLine, "lane", string(LaneFragment), "clip", t.cfg.Identity != nil)
					t.sayProgress(ccid)
				} else {
					t.log.Warn("voice talk loop: fragment clarify send failed", "ccid", ccid, "error", err)
				}
			}
			close(p.checks)
			return
		}
		// The turn itself: run AFTER the pipeline is registered so an
		// interrupt racing the spawn still bumps past this gen.
		var finishOnce sync.Once
		finishStream := func() {
			if sink == nil {
				return
			}
			finishOnce.Do(func() {
				// Flush any unterminated tail on every exit path so
				// the streamer never parks on NextSentence.
				sink.Close()
				<-streamDone
			})
		}
		defer finishStream()
		reply, err := t.deps.Turns.Run(turnCtx, t.deps.SessionFor(call), prompt)
		if err != nil {
			if turnCtx.Err() != nil {
				// Omni director lane (A8 stale-inject guard): a reply
				// the turn produced before/while the interrupt landed
				// is still GENERATED text — the transcript must
				// reflect what was generated even though nothing will
				// be injected. blocking-style runners return the reply
				// alongside a context error; append the stale row.
				if t.deps.OmniLeg {
					t.appendStaleAssistantRow(ccid, reply)
				}
				return // interrupt/teardown: the draft dies silently
			}
			t.log.Error("voice talk loop: employee turn failed", "ccid", ccid, "error", err)
			p.checks <- verdict{fallback: true, final: true}
			close(p.checks)
			return
		}
		if strings.TrimSpace(reply) == "" {
			close(p.checks)
			return
		}
		// Omni director lane (A8): the draft was superseded while the
		// turn ran — the checker below will drop every verdict unsaid,
		// so the assistant row lands HERE, stamped omni-injected (the
		// caller did not HEAR it; the transcript must reflect what was
		// generated). The live path appends its row at the inject send.
		if t.deps.OmniLeg && t.checkStale(p, turnCtx) {
			t.appendStaleAssistantRow(ccid, reply)
		}
		// Per-phase model telemetry: keep the FULL raw reply on the draft
		// so logTurnFinal can emit model_final with the exact text the
		// employee produced (turn_final still carries words + ms only).
		// replyText is read under interruptMu (same lock as replyWords).
		t.interruptMu.Lock()
		p.replyText = reply
		t.interruptMu.Unlock()
		if sink != nil {
			// Reconciliation: the streamed prefix + the authoritative
			// remainder must equal the full reply exactly once. Drain
			// the sink and wait for the streamer so no sentence is
			// spoken twice; then feed only the unspoken tail through
			// the existing ConnectSentences completion shape. When
			// nothing remains, flushTurnEnd's empty last:true marker
			// ends the turn (exactly one final on every path).
			finishStream()
			if t.checkStale(p, turnCtx) {
				return
			}
			remainder := streamRemainder(reply, spoken.spoken())
			if spoken.wasGuarded() {
				// CT7 P2 handoff (bughunt 2026-11-29 V2): a streamed
				// sentence tripped the spoken guard, so the authoritative
				// reply is NOT safe to speak verbatim. Two things must hold:
				//  (1) RETIRE the clean prefix the streamer already aired /
				//      queued. Send the SAME clear frame handleInterrupt uses
				//      so the child flushes its queued TTS before the
				//      corrected utterance. We deliberately do NOT call
				//      cancelPipeline here: that would bump the generation,
				//      drop t.cur, and strand the very verdict we are about
				//      to hand off (playVerdict reads t.cur).
				//  (2) NEVER re-speak the clean prefix verbatim. The rewrite
				//      (voice_employee.go's RunVoiceSpokenRewriteRetry) often
				//      KEEPS the good opening; feeding the whole rewritten
				//      reply made the caller hear prefix + prefix + answer.
				//      Speak only the unspoken suffix when the corrected
				//      reply still starts with the streamed prefix; if the
				//      rewrite diverged entirely, the whole corrected reply
				//      is the suffix (the clear retires the old-prefix audio).
				if t.checkStale(p, turnCtx) {
					return
				}
				if err := t.deps.Send(Frame{CallID: ccid, Event: EventClear}); err != nil {
					t.log.Warn("voice talk loop: guard-handoff clear send failed", "ccid", ccid, "error", err)
				}
				corrected := strings.TrimSpace(reply)
				if suffix := streamRemainder(corrected, spoken.spoken()); suffix != "" {
					corrected = suffix
				}
				select {
				case p.checks <- verdict{sentence: corrected, allowed: true, final: true}:
				case <-turnCtx.Done():
					return
				}
				close(p.checks)
				return
			}
			if remainder != "" {
				for _, u := range splitRunesCapped(remainder, maxSentenceRunes*3) {
					select {
					case p.checks <- verdict{sentence: u, allowed: true, final: true}:
					case <-turnCtx.Done():
						return
					}
				}
			}
			close(p.checks)
			return
		}
		// Connected-utterance path (ConnectSentences, wired for a disabled
		// supervisor gate): the per-sentence split exists ONLY so the
		// supervisor can check each sentence. With no gate to satisfy, sort
		// by the whole draft as ONE connected utterance — the TTS then
		// produces natural cross-sentence prosody and real short pauses
		// instead of a flat per-sentence list reading of independent
		// requests (the 400-760 ms artificial gaps in the baseline live
		// call). The utterance is still capped so a runaway draft cannot
		// turn into one unbounded TTS request; beyond the cap it falls back
		// to split sentences so no speech is ever lost.
		unit := strings.TrimSpace(reply)
		if t.cfg.ConnectSentences {
			// Keep the connected-utterance fast-first-audio split (opening
			// sentence out first, remainder as one connected utterance) but
			// NEVER drop text. The old cap truncated the reply at 840 runes
			// and emitted the cut tail as final, so long answers were silently
			// cut off mid-sentence. A cap still bounds any single TTS request;
			// oversize replies become a bounded first chunk plus one or more
			// bounded continuation chunks, all in order, last one final.
			const maxUnitRunes = maxSentenceRunes * 3
			units := splitRunesCapped(unit, maxUnitRunes)
			// Fast-first-audio: split the FIRST sentence off as its own
			// (short, fast-to-synthesize) say, then the REMAINDER as the
			// final connected utterance. The child's depth-2 prefetch
			// overlaps the remainder's synthesis under the first
			// sentence's playback, so the caller hears the opening within
			// ~1-2s instead of waiting for the WHOLE reply to synthesize
			// (qwen3 does not stream; the full-utterance synthesis latency
			// was the dominant post-dispatch delay — measured 2-5.6s in
			// live call local-fbf9a76ef9357454). A single-sentence reply
			// stays a single final utterance. Bounded continuation chunks
			// keep each TTS request finite without dropping any text.
			emits := make([]string, 0, len(units)+1)
			first, rest := splitFirstSentence(units[0])
			if first != "" && rest != "" {
				emits = append(emits, first, rest)
			} else {
				emits = append(emits, units[0])
			}
			emits = append(emits, units[1:]...)
			if t.checkStale(p, turnCtx) {
				return
			}
			defer close(p.checks)
			v, err := t.deps.Supervisor.Check(turnCtx, ccid, unit)
			if err != nil {
				if turnCtx.Err() != nil {
					return
				}
				if t.checkStale(p, turnCtx) {
					return
				}
				select {
				case p.checks <- verdict{fallback: true, final: true}:
				case <-turnCtx.Done():
				}
				return
			}
			for i, u := range emits {
				if t.checkStale(p, turnCtx) {
					return
				}
				select {
				case p.checks <- verdict{sentence: u, allowed: v.Allowed, final: i == len(emits)-1}:
				case <-turnCtx.Done():
					return
				}
			}
			return
		}
		sentences := SplitSentences(reply)
		defer close(p.checks)
		for i, sentence := range sentences {
			v, err := t.deps.Supervisor.Check(turnCtx, ccid, sentence)
			if err != nil {
				if turnCtx.Err() != nil {
					// Transport-level cancel (interrupt/teardown): the
					// whole pipeline dies silently (C6 contract).
					return
				}
				// Genuine check failure (timeout/quota/transport error on
				// a live call): fail closed via the fallback verdict; the
				// caller hears the fallback line and the call continues
				// (never quota-parked, never silent).
				t.interruptMu.Lock()
				stale := t.gen != p.gen
				t.interruptMu.Unlock()
				if stale {
					return
				}
				select {
				case p.checks <- verdict{fallback: true, final: i == len(sentences)-1}:
				case <-turnCtx.Done():
					return
				}
				continue
			}
			t.interruptMu.Lock()
			stale := t.gen != p.gen
			t.interruptMu.Unlock()
			if stale {
				return // superseded by an interrupt or newer prompt
			}
			select {
			case p.checks <- verdict{
				sentence: sentence,
				allowed:  v.Allowed,
				final:    i == len(sentences)-1,
			}:
			case <-turnCtx.Done():
				return
			}
		}
	}()
}

// appendStaleAssistantRow appends the A8 stale assistant row (source
// omni-injected) for a reply the interrupt superseded. Runs on the
// checker goroutine; nil-safe on an empty reply (nothing was generated).
func (t *TalkLoop) appendStaleAssistantRow(ccid, reply string) {
	if strings.TrimSpace(reply) == "" {
		return
	}
	t.log.Info("voice talk loop: stale reply kept in transcript",
		"ccid", ccid, "kind", "stale_inject_row",
		"text_preview", previewPrompt(reply))
	appendTurnRow(context.Background(), ccid, "assistant", reply, TranscriptSourceOmniInjected)
}

// playVerdict speaks one verdict: allowed sentences become say frames;
// denied sentences are dropped (never enter a say frame); a fallback
// verdict (check failure) speaks the C6 line. A stale verdict (older
// generation) is dropped unsaid.
func (t *TalkLoop) playVerdict(ccid string, vr verdict) {
	t.interruptMu.Lock()
	p := t.cur
	t.interruptMu.Unlock()
	if p == nil {
		return
	}

	// Record the rune-count boundary of the draft's first sentence as it
	// is emitted through the C1 say path. The child cannot unsend tokens
	// already delivered, so the loop keeps an explicit boundary here. The
	// unpublish path (cancelPipeline, a genuine barge-in retract)
	// commands the child to drop the affected range [boundary-nsent,
	// boundary). The boundary lands on p, the pipeline the verdict was
	// captured from - never on t.cur re-read (a supersede racing this
	// call must not plant the boundary on the newer draft).
	if vr.allowed && t.publishFirstSentenceBoundary(ccid, vr.sentence, p) {
		// NOTE: no unpublish here. The retract path is the cancelPipeline
		// hook (reason "barge-in"), which sends the EventRetract control
		// frame through the C1 text-socket seam. A retract fires as soon
		// as the boundary exists; the boundary is only written once per
		// draft.
	}

	if vr.fallback {
		// Check failure (C6): the caller hears the fallback line, the
		// call continues. Spoken once per draft, with the turn-final
		// flush carried on it.
		if !p.fallback {
			p.fallback = true
			p.turnEnded = true
			t.interruptMu.Lock()
			p.utteranceOut = true // fallback counts as the utterance
			p.stopFillerLocked()
			t.interruptMu.Unlock()
			line := t.fallbackLine()
			if err := t.sayScripted(ccid, line, t.clipID(line), true); err == nil {
				t.emitVoicePlay(ccid, p, line) // check-failure fallback is this turn's spoken output
				t.log.Info("voice talk loop: fallback line",
					"ccid", ccid, "line", line,
					"lane", "fallback", "clip", t.cfg.Identity != nil)
				t.sayProgress(ccid)
			}
		}
		return
	}

	if vr.allowed {
		// Omni director lane (C-O3 + A8 stale-inject guard): the reply
		// injects INSTEAD of saying, behind the SAME stale guard the
		// cascade path gets from cancelPipeline — a pipeline the
		// interrupt/supersede already cancelled (t.cur != p or the
		// generation bumped) drops the inject UNSAID but STILL appends
		// the assistant transcript row with source omni-injected (the
		// caller did not HEAR it; the transcript must reflect what was
		// generated). The whole-draft flag (ConnectSentences) is
		// honored upstream by the checker, so the inject granularity
		// matches the say granularity exactly (no double-injection).
		if t.deps.OmniLeg {
			stale := func() bool {
				t.interruptMu.Lock()
				defer t.interruptMu.Unlock()
				return t.cur != p || t.gen != p.gen
			}()
			if stale {
				t.log.Info("voice talk loop: stale inject dropped",
					"ccid", ccid, "seq", p.seq, "kind", "inject_dropped",
					"turn_seq", p.turnSeq, "text_preview", previewPrompt(vr.sentence))
				// The stale assistant row is NOT written here (H15): a stale
				// verdict means the turn's Run already returned and the
				// completion path appends the authoritative full-reply row
				// (appendStaleAssistantRow at the two Run-return stale
				// guards). The binding's Run-turn row is the transcript home
				// - a per-sentence stale row would DOUBLE-row the same
				// generated text.
				return
			}
			err := t.sendInject(ccid, vr.sentence, p.turnSeq, vr.final)
			if err != nil {
				t.log.Warn("voice talk loop: inject send failed", "ccid", ccid, "error", err)
			} else {
				t.emitVoicePlay(ccid, p, vr.sentence)
				t.sayProgress(ccid)
			}
			// C-O9/H15: the binding's Run-turn row IS the omni assistant row
			// (the transcript home per the AGENTS.md contract - "Run turn
			// rows are their transcript home, so an answer is never
			// double-rowed"). The retired per-sentence loop-side write
			// double-rowed every DIRECTOR reply: the Run turn completes
			// after these injects and appends the same reply text through
			// Binding.RunTurn with the per-call omni-injected stamp. No row
			// here; the stale-inject rows above ride appendStaleAssistantRow
			// on the paths where Run returns with no turn row.
			t.interruptMu.Lock()
			p.said++
			p.replyWords += wordCount(vr.sentence)
			if vr.final {
				p.turnEnded = true
			}
			t.interruptMu.Unlock()
			return
		}
		// Latch the filler BEFORE the synchronous socket write. The timer
		// goroutine checks utteranceOut under interruptMu; if we set it only
		// AFTER t.say + emitVoicePlay + sayProgress, the timer can win the
		// race in that window and speak filler behind an answer already on
		// the wire (the caller hears the answer, then "hold on, let me
		// check"). Setting the latch first makes any concurrent timer see
		// utteranceOut and skip. On send failure we roll the latch back AND
		// re-arm the grace timer (bughunt 2026-11-19 L5): stopFillerLocked
		// already stopped it and cleared fillerPending, so without the
		// re-arm nothing could cover the dead air the failed say left.
		t.interruptMu.Lock()
		p.utteranceOut = true
		fillerStopped := p.stopFillerLocked()
		if fillerStopped {
			p.fillerSkipped = true
		}
		t.interruptMu.Unlock()
		if err := t.sayClip(ccid, vr.sentence, t.contentClip(vr.sentence), vr.final); err != nil {
			t.log.Warn("voice talk loop: say send failed", "ccid", ccid, "error", err)
			t.interruptMu.Lock()
			p.utteranceOut = false
			// Re-arm ONLY when this verdict's pre-latch stop actually
			// cancelled a pending timer and the draft is still live: a
			// filler that already fired (fillerFired) or a legacy
			// grace-0 dispatch must not gain a new filler, and a
			// superseded/cancelled draft must never emit zombie filler
			// (the timer closure re-checks t.cur/gen under interruptMu).
			if fillerStopped && !p.fillerFired && t.cur == p && t.gen == p.gen && p.fillerText != "" {
				p.fillerSkipped = false // the stop was rolled back; not "answered inside grace"
				p.fillerPending = true
				p.fillerTimer = time.AfterFunc(t.cfg.FillerGrace, func() {
					// Same latch discipline as the dispatch-time timer:
					// validate under interruptMu BEFORE any I/O.
					t.interruptMu.Lock()
					if t.cur != p || !p.fillerPending || p.utteranceOut || p.fillerFired {
						t.interruptMu.Unlock()
						return
					}
					p.fillerPending = false
					p.fillerFired = true
					after := t.now().Sub(p.dispatchedAt).Milliseconds()
					t.interruptMu.Unlock()
					if err := t.sayScripted(ccid, p.fillerText, t.clipID(p.fillerText), false); err != nil {
						t.log.Warn("voice talk loop: delayed filler send failed", "ccid", ccid, "error", err)
						return
					}
					t.log.Info("voice talk loop: turn filler",
						"ccid", ccid, "seq", p.seq, "kind", "filler",
						"line", p.fillerText, "after_ms", after,
						"lane", string(LaneFiller), "clip", t.cfg.Identity != nil)
				})
			}
			t.interruptMu.Unlock()
		} else {
			t.emitVoicePlay(ccid, p, vr.sentence) // first allowed sentence of the turn
			t.sayProgress(ccid)
		}
		t.interruptMu.Lock()
		p.said++
		p.replyWords += wordCount(vr.sentence)
		if vr.final {
			p.turnEnded = true
		}
		t.interruptMu.Unlock()
		return
	}

	// Denied sentence: dropped, never spoken. When the whole draft ends
	// with nothing allowed, the fallback line keeps the caller informed
	// (spoken at the draft's final slot). Otherwise the flush at drain
	// sends the turn-final marker, so a denied final sentence after
	// spoken sentences still ends the child's turn (M2).
	if vr.final && p.said == 0 {
		p.fallback = true
		p.turnEnded = true
		t.interruptMu.Lock()
		p.utteranceOut = true // fallback counts as the utterance
		p.stopFillerLocked()
		t.interruptMu.Unlock()
		line := t.fallbackLine()
		if err := t.sayScripted(ccid, line, t.clipID(line), true); err == nil {
			t.emitVoicePlay(ccid, p, line) // all-sentences-denied fallback is this turn's spoken output
			t.log.Info("voice talk loop: fallback line (all sentences denied)",
				"ccid", ccid, "line", line,
				"lane", "fallback", "clip", t.cfg.Identity != nil)
			t.sayProgress(ccid)
		}
	} else {
		t.log.Info("voice talk loop: sentence denied and dropped", "ccid", ccid, "position", p.said)
	}
}

// curPipeline returns the live pipeline pointer (nil between turns). The
// select loop uses it to make the silence path turn-aware: a nil pipeline
// means no turn is in flight, so the silence clock may act.
func (t *TalkLoop) curPipeline() *pipeline {
	t.interruptMu.Lock()
	defer t.interruptMu.Unlock()
	return t.cur
}

// clearPipeline drops the reference to a finished pipeline (the checker's
// close already told Run it ended).
func (t *TalkLoop) clearPipeline() {
	t.interruptMu.Lock()
	t.cur = nil
	t.interruptMu.Unlock()
}

// cancelPipeline cancels the live pipeline (interrupt/teardown semantics)
// and removes it. The checker goroutine observes the generation bump or the
// cancelled context and exits without speaking. reason feeds the
// turn-cancelled telemetry line (leaf 02): "barge-in" | "supersede" |
// "teardown". A pending delayed-filler timer is stopped here - the
// zombie-fillers pin (a cancelled draft never speaks filler afterwards).
//
// Retraction hook: when a draft's first sentence has been partially emitted
// (firstSentenceBoundary > 0), the retract lands here - a barge-in,
// turnComplete, or a model thinking revision. Rather than waiting for the
// child's natural drain and letting the stale tokens play to the end of
// the wire, the loop decrements the boundary and sends a control/event frame
// telling the child to drop the affected tokens. The text that already
// crossed the wire cannot be unsent, but the child can re-render from the
// remaining boundary, which is the closest the C1 say path can get to
// true token-level retraction.
func (t *TalkLoop) cancelPipeline(ccid, reason string) {
	t.interruptMu.Lock()
	p := t.cur
	t.cur = nil
	if p != nil {
		t.gen++ // stale-proof any in-flight Check racing the cancel
		p.stopFillerLocked()
	}
	t.interruptMu.Unlock()
	if p == nil {
		return
	}
	// A retract (not a plain teardown/supersede/farewell) retracts the
	// already-emitted first sentence if a boundary is recorded: the child
	// drops the [boundary-nsent, boundary) rune range and re-renders.
	// nsent is the rune count of the first sentence already delivered to
	// the child; the whole-sentence retract is the behavior (the child
	// re-renders from boundary 0). ALLOW-LIST, not deny-list (H14d): the
	// frame only fires for reasons that genuinely mean "stop and
	// re-render" - "barge-in" (the caller took the floor and the draft
	// dies) and any future re-render trigger. "teardown" (the call is
	// ending), "supersede" (a newer draft replaces it wholesale), and
	// "farewell" (the goodbye was spoken AFTER the answer finished - a
	// retract here would un-speak a fully played sentence) are excluded
	// by construction, so a new reason defaults to no retract.
	if reason == "barge-in" && p.firstSentenceBoundary > 0 {
		nsent := t.deliveredFirstSentenceRunes(p)
		t.unpublishFirstSentence(p, ccid, nsent, reason)
	}
	t.log.Info("voice talk loop: turn cancelled",
		"ccid", ccid, "seq", p.seq, "kind", "draft_cancel", "reason", reason)
	// Link half-duplex: a barge-in/teardown cancel means THIS side
	// stopped speaking without a turn_final - the coordinator releases
	// the peer's parked prompt immediately (nothing is playing anymore).
	// A "supersede" cancel does NOT idle: the same side immediately
	// spawns a newer draft (turn_start follows), so the speaker slot
	// stays held and no premature release fires.
	if t.deps.TurnState != nil && reason != "supersede" {
		t.publishTurnState(ccid, p.seq, TurnKindIdle)
	}
	if p.cancel != nil {
		p.cancel()
	}
	// Defect-7 re-arm wake-up: a cancelled draft is a DRAIN for the
	// silence suspension, but its p.checks close is invisible to Run
	// (t.cur was already dropped, so current() is the disarmed nil
	// channel). Wake the select so the Run-goroutine handler can restart
	// the clock. Non-blocking send on a buffered(1) channel: cancelPipeline
	// may run on the splice's CancelDraftFn goroutine, and one pending
	// wake-up is all the level-free re-arm check needs (teardown sends are
	// harmless — Run returns right after and never reads the signal).
	select {
	case t.drainSignal <- struct{}{}:
	default:
	}
}

// deliveredFirstSentenceRunes reports how many runes of the recorded
// first sentence the child actually received. The pipeline records the
// boundary at the first successful say send, so until a per-sentence
// delivered-state seam exists the honest value is the recorded boundary
// itself: the sentence went out whole, and the retract drops it whole
// (the child re-renders from boundary 0). A future partial-delivery
// seam (mid-sentence streamed retract) narrows this without touching
// the caller.
func (t *TalkLoop) deliveredFirstSentenceRunes(p *pipeline) int {
	if p == nil {
		return 0
	}
	return int(p.firstSentenceBoundary)
}

// unpublishFirstSentence commands the child to drop the affected tokens of
// the draft's first sentence. The loop reads the boundary on the captured
// pipeline, decrements it by nsent (the rune count already delivered),
// logs the retract, and sends the EventRetract control frame to the child
// (the C1 text-socket seam) telling it to drop the affected range
// [boundary-nsent, boundary) and re-render from the remaining boundary.
// The payload and this log line carry the SAME nsent (H14e: the telemetry
// must agree with the wire). p is the live pipeline captured under
// interruptMu before cancelPipeline drops t.cur; the child decodes the
// control frame (an old child ignores the unknown event, so the pair is
// byte-identical pre-retraction).
func (t *TalkLoop) unpublishFirstSentence(p *pipeline, ccid string, nsent int, reason string) {
	if p == nil || p.firstSentenceBoundary <= 0 {
		// No first-sentence boundary recorded (sentence not yet emitted, or
		// the retract lands after the draft drained): nothing to retract.
		return
	}
	// nsent clamps to the recorded boundary: a retract can never drop
	// more than was emitted, and the whole-sentence retract (nsent ==
	// boundary) re-renders from token boundary 0.
	if nsent < 0 {
		nsent = 0
	}
	if nsent > int(p.firstSentenceBoundary) {
		nsent = int(p.firstSentenceBoundary)
	}
	old := p.firstSentenceBoundary
	p.firstSentenceBoundary = firstSentenceBoundary(int(p.firstSentenceBoundary) - nsent)

	// The log and the wire payload carry the same nsent: "tokens_sent"
	// counts the runes the retract drops from the child's speech plan,
	// and boundary_after is what remains (0 for the whole-sentence
	// retract - the only shape reachable today).
	t.log.Info("voice talk loop: retract first sentence tokens",
		"ccid", ccid, "seq", p.seq, "kind", "first_sentence_retract",
		"tokens_sent", nsent, "boundary_before", int(old), "boundary_after", int(p.firstSentenceBoundary), "reason", reason)

	// Send the retraction control frame to the child. Text carries the
	// control payload as JSON: the boundary the child re-renders from
	// and the rune count to drop from the already-delivered speech.
	ctrl := Frame{
		CallID: ccid,
		Event:  EventRetract,
		Text:   fmt.Sprintf(`{"boundary":%d,"nsent":%d}`, int(p.firstSentenceBoundary), nsent),
	}
	if err := t.deps.Send(ctrl); err != nil {
		t.log.Warn("voice talk loop: retract control send failed",
			"ccid", ccid, "error", err)
	}
}

// publishFirstSentenceBoundary records the rune-count boundary of the
// draft's first sentence as it is emitted. It is the length of the
// sentence the first allowed verdict sends (last or non-last). The
// boundary lands on the pipeline the verdict BELONGS to (H14, C1-C5
// part): a verdict captured from t.cur at playVerdict entry is the
// authority - reading t.cur again under the lock would silently
// attribute the boundary to a newer draft if a supersede raced between
// the capture and the publish. Returns true when the boundary was just
// registered. Callers hold t.interruptMu only around the entry capture.
func (t *TalkLoop) publishFirstSentenceBoundary(ccid string, sentence string, p *pipeline) bool {
	if p == nil {
		return false
	}
	t.interruptMu.Lock()
	defer t.interruptMu.Unlock()
	// Stale guard: the pipeline the verdict was captured from must still
	// be the live draft. A superseded verdict must not plant a boundary
	// on a draft that is about to die (its retract window is gone).
	if t.cur != p || t.gen != p.gen {
		return false
	}
	// The first sentence boundary is the rune length of the first
	// allowed sentence emitted for this draft. A final sentence closes
	// the draft, so we still record the boundary (no retraction can
	// follow a final).
	if p.firstSentenceBoundary == 0 {
		p.firstSentenceBoundary = firstSentenceBoundary(utf8.RuneCountInString(sentence))
		t.log.Info("voice talk loop: first sentence boundary registered",
			"ccid", ccid, "seq", p.seq, "kind", "first_sentence_boundary", "boundary", int(p.firstSentenceBoundary), "sentence", sentence)
		return true
	}
	return false
}

// logTurnFinal emits the per-turn completion telemetry (leaf 02): words
// spoken + dispatch->final wall time. p may be nil (no draft was live).
func (t *TalkLoop) logTurnFinal(ccid string, p *pipeline) {
	if p == nil {
		return
	}
	t.interruptMu.Lock()
	words := p.replyWords
	replyText := p.replyText
	ms := t.now().Sub(p.dispatchedAt).Milliseconds()
	p.stopFillerLocked()
	skipped := p.fillerSkipped
	t.interruptMu.Unlock()
	if skipped {
		t.log.Info("voice talk loop: turn filler skipped",
			"ccid", ccid, "seq", p.seq, "kind", "filler_skipped",
			"reason", "answered inside grace")
	}
	t.log.Info("voice talk loop: turn final",
		"ccid", ccid, "seq", p.seq, "kind", "turn_final",
		"reply_words", words, "ms", ms)
	t.emitEvent(ccid, EventInput{Kind: EventKindFinal, Words: words, Ms: ms})
	// Per-phase model telemetry: model_final rides the SAME turn-final
	// edge with the SAME ms, adding the full reply text the operator
	// needs for a precise model-phase readout. Still additive: existing
	// turn_final consumers keep their words+ms row unchanged.
	t.emitEvent(ccid, EventInput{Kind: EventKindModelFinal, Text: replyText, Words: words, Ms: ms})
}

// wordCount counts whitespace-separated words in spoken text
// (telemetry preview only - exactness does not matter).
func wordCount(text string) int {
	return len(strings.Fields(text))
}

// streamedSpeech records the sentences a turn's streamer actually spoke.
// The completion path reads it only after the streamer's done channel
// closes, so no text can be re-spoken or lost during reconciliation.
type streamedSpeech struct {
	mu            sync.Mutex
	text          strings.Builder
	seq           int
	guarded       bool // a streamed sentence tripped the spoken guard; see guardTripped
	voicePlaySeen bool // first streamed say emitted kind=voice_play (streamer-owned)
}

// markVoicePlay returns true only for the FIRST streamed say. The streamer
// owns this latch (the pipeline.voicePlaySeen field is Run-owned and belongs
// to playVerdict, which the streamed path bypasses). Emitting here keeps the
// additive voice_play telemetry contract for streamed turns.
func (s *streamedSpeech) markVoicePlay() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.voicePlaySeen {
		return false
	}
	s.voicePlaySeen = true
	return true
}

// nextSeq reserves the next 1..N ordinal for a streamed sentence. It is
// called before the send so the frame carries the right seq; the text itself
// is recorded only after a successful send (see streamSayTurn).
func (s *streamedSpeech) nextSeq() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	return s.seq
}

func (s *streamedSpeech) record(sentence string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.text.WriteString(sentence)
}

func (s *streamedSpeech) spoken() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.text.String()
}

// markGuarded latches that a streamed sentence tripped the spoken guard.
// The streamer calls it BEFORE a guard-violating sentence would be aired and
// stops the drain; the completion path reads wasGuarded (after the streamer's
// done closes) to know the full reply must go through TODAY's guard/rewrite
// decision instead of being fed verbatim as a streamed remainder.
func (s *streamedSpeech) markGuarded() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.guarded = true
}

// wasGuarded reports whether the streamer tripped the spoken guard.
func (s *streamedSpeech) wasGuarded() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.guarded
}

// streamRemainder returns the not-yet-spoken suffix of the authoritative
// reply after the streamed prefix, compared whitespace-normalized. When the
// streams diverged (a guard rewrite landed in 02/03, or the delta feed and
// final reply disagree) it returns "" — never re-speak text already aired.
func streamRemainder(reply, spoken string) string {
	r, s := strings.Fields(reply), strings.Fields(spoken)
	if len(s) >= len(r) {
		return ""
	}
	for i := range s {
		if s[i] != r[i] {
			return ""
		}
	}
	return strings.Join(r[len(s):], " ")
}

// streamSayTurn drains a turn's StreamSink concurrently with Turns.Run,
// speaking each completed sentence through sayClip (the single audible
// choke). It bypasses supervisor checks by the off-matrix (P1: supervisor
// off when streaming is eligible), but respects checkStale/gen fencing so
// an interrupt or a newer prompt kills emission silently. The turn-final
// last=true is owned by the completion path (flushTurnEnd / remainder), so
// every streamed sentence here is non-final.
func (t *TalkLoop) streamSayTurn(ccid string, p *pipeline, turnCtx context.Context, sink *StreamSink, dispatchedAt time.Time, spoken *streamedSpeech, done chan<- struct{}) {
	defer close(done)
	for {
		if t.checkStale(p, turnCtx) {
			return
		}
		sentence, ok := sink.NextSentence(turnCtx)
		if !ok {
			return
		}
		if strings.TrimSpace(sentence) == "" {
			continue
		}
		if t.checkStale(p, turnCtx) {
			return
		}
		// CT7 P2: per-sentence spoken-guard pre-check. The stream bypasses
		// the supervisor by the off-matrix (P1), so this OPTIONAL hook is
		// the only pre-speech check on streamed text. A nil hook (every
		// non-voice caller and the legacy off-wiring shape) consults nothing
		// and leaves the loop byte-identical. true = violation: stop the
		// streamer WITHOUT airing this sentence; the completion path below
		// sees the latch and hands the full reply to TODAY's guard/rewrite
		// decision (voice_employee.go's SpokenReplyViolation +
		// RunVoiceSpokenRewriteRetry), which owns every last=true and the
		// correction line over the existing clear/gen machinery. A sentence
		// already aired cannot be un-spoken — accepted risk in the CT7
		// matrix. The hook is a pure predicate (bool in, bool out): nothing
		// to wrap and no error semantics to fail open on.
		if t.deps.CheckSpokenText != nil && t.deps.CheckSpokenText(sentence) {
			spoken.markGuarded()
			t.log.Warn("voice talk loop: spoken guard stopped streamed sentence", "ccid", ccid, "seq", p.seq)
			return
		}
		// Omni director lane (C-O3): a hosted leg's reply routes to inject
		// frames — the streamed TTS path is bypassed entirely (there is no
		// local synthesis on a hosted leg). Every streamed sentence here is
		// NON-FINAL by contract (the completion path owns last=true via
		// flushTurnEnd / remainder), so each inject carries last=false and
		// turnSeq omitted; the completion path's own inject carries the
		// final marker. Rows: the binding's Run-turn row is the C-O9
		// record (the Run-turn stamp registry), so no per-sentence row is
		// written here.
		if t.deps.OmniLeg {
			if err := t.sendInject(ccid, sentence, p.turnSeq, false); err != nil {
				t.log.Warn("voice talk loop: streamed inject send failed", "ccid", ccid, "error", err)
				return
			}
			spoken.record(sentence)
			if spoken.markVoicePlay() {
				t.emitStreamVoicePlay(ccid, p, sentence)
			}
			t.interruptMu.Lock()
			p.said++
			p.replyWords += wordCount(sentence)
			t.interruptMu.Unlock()
			continue
		}
		seq := spoken.nextSeq()
		var llmMs int64
		if seq == 1 {
			llmMs = t.now().Sub(dispatchedAt).Milliseconds()
			if llmMs < 1 {
				llmMs = 1 // telemetry gate wants a measured, positive value
			}
			t.log.Info("voice talk loop: llm_stream_ms",
				"ccid", ccid, "seq", p.seq, "kind", "llm_stream",
				"ms", llmMs)
		}
		// Latch the filler BEFORE the synchronous write, exactly as
		// playVerdict does, so a grace-timer fire cannot speak filler
		// behind an answer already on the wire. Both fields are guarded
		// by interruptMu; no I/O happens while the lock is held.
		t.interruptMu.Lock()
		p.utteranceOut = true
		p.stopFillerLocked()
		t.interruptMu.Unlock()
		if err := t.sayStream(ccid, sentence, false, streamMeta{seq: seq, llmMs: llmMs}); err != nil {
			t.log.Warn("voice talk loop: streamed say send failed", "ccid", ccid, "error", err)
			return
		}
		// Streamed-prefix first-sentence boundary (H14b): the retract gate
		// reads the same pipeline field the verdict path records, so the
		// first ALLOWED streamed sentence registers it exactly once. The
		// stale guard inside publishFirstSentenceBoundary drops the publish
		// when a supersede/barge-in already killed this draft (a dead
		// pipeline must not grow a retractable boundary).
		t.publishFirstSentenceBoundary(ccid, sentence, p)
		// Record only AFTER a successful send: a failed say left the
		// caller silent, so reconciliation keeps that text in the
		// remainder rather than treating it as already spoken.
		spoken.record(sentence)
		if spoken.markVoicePlay() {
			// Streamed turns bypass playVerdict, so emit the additive
			// voice_play telemetry here for the first spoken sentence.
			// Use the streamer-owned latch only — p.voicePlaySeen is
			// Run-owned and must not be read from this goroutine.
			t.emitStreamVoicePlay(ccid, p, sentence)
		}
		t.interruptMu.Lock()
		p.said++
		p.replyWords += wordCount(sentence)
		t.interruptMu.Unlock()
	}
}

// splitRunesCapped splits s into consecutive rune slices of at most cap
// runes. It preserves every rune (no text loss) and keeps chunk boundaries at
// rune boundaries so a multi-byte character is never cut in half. Used by the
// connected-utterance path to bound a single TTS request while still speaking
// the whole reply. A non-positive cap yields one chunk with the whole string.
func splitRunesCapped(s string, cap int) []string {
	if cap <= 0 {
		return []string{s}
	}
	r := []rune(s)
	if len(r) <= cap {
		return []string{s}
	}
	parts := make([]string, 0, (len(r)+cap-1)/cap)
	for start := 0; start < len(r); start += cap {
		end := start + cap
		if end > len(r) {
			end = len(r)
		}
		parts = append(parts, string(r[start:end]))
	}
	return parts
}

// checkStale reports whether this draft has been superseded by an interrupt
// or a newer prompt, or its turn context is done. Shared by both the
// connected and split-sentence check paths so the staleness gate stays in one
// place.
func (t *TalkLoop) checkStale(p *pipeline, turnCtx context.Context) bool {
	if turnCtx.Err() != nil {
		return true
	}
	t.interruptMu.Lock()
	stale := t.gen != p.gen
	t.interruptMu.Unlock()
	return stale
}

func splitFirstSentence(text string) (string, string) {
	t := strings.TrimSpace(text)
	if t == "" {
		return "", ""
	}
	for i, r := range t {
		if r == '.' || r == '!' || r == '?' || r == '\n' {
			first := strings.TrimSpace(t[:i+1])
			rest := strings.TrimSpace(t[i+1:])
			if first != "" && rest != "" {
				return first, rest
			}
		}
	}
	return t, ""
}

// isTrailingEllipsis reports whether text ends in an ellipsis (the U+2026
// rune or an ASCII multi-dot run) — whisper's mark for a mid-thought
// cutoff ("...got any t..."). Single terminal '.?!' is a completed
// sentence. Mirrors voicechild.isUnfinishedReport at the dispatch layer so
// the talk loop can decide fragment-clarify without importing the child.
func isTrailingEllipsis(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" {
		return false
	}
	runes := []rune(t)
	if len(runes) == 0 {
		return false
	}
	last := runes[len(runes)-1]
	if last == '…' {
		return true
	}
	if last != '.' {
		return false
	}
	dots := 0
	for _, rune := range slices.Backward(runes) {
		if rune == '.' || rune == '…' {
			dots++
		} else {
			break
		}
	}
	return dots >= 2
}

// handleInterrupt runs the barge-in contract for THIS call only: drop the
// pipeline (generation bump + turn cancel), tell the binding, and send a
// clear frame on the text socket (the child flushes its TTS queue; the
// splice owns the Telnyx-side clear).
//
// Local-leg media latch (bughunt 2026-11-11 C-1): the child interrupt
// frame is ALSO the local leg's cancel trigger — the live splice's
// HandleInterrupt is what latches the outbound pacer, bumps the
// fresh-audio gate, sends the child clear, and fires CancelDraft. The
// glue's cancelDraftHook only ever runs from the splice-side CancelDraft
// dep (RMS trips), so without this call the frame path left the splice
// un-latched: no gate bump, no CancelDraft, and the pacer kept draining
// buffered .out audio over the caller's new turn. HandleInterrupt is
// ccid-guarded (foreign/no live splice = no-op) and per-barge-in latched
// (a second call for the same cancel is a no-op), so phone and plain
// local calls resolve to nil and stay byte-identical. The RMS seam never
// re-runs it: the splice latches cancelOne first, and the loop's
// cancelPipeline is idempotent per generation.
func (t *TalkLoop) handleInterrupt(ccid string) {
	if sp := LocalSpliceFor(ccid); sp != nil {
		sp.HandleInterrupt(ccid)
	}
	t.cancelPipeline(ccid, "barge-in")
	if t.deps.Binding != nil {
		t.deps.Binding.PublishInterrupt(ccid)
	}
	if err := t.deps.Send(Frame{CallID: ccid, Event: EventClear}); err != nil {
		t.log.Warn("voice talk loop: clear send failed", "ccid", ccid, "error", err)
	}
	t.log.Info("voice talk loop: barge-in", "ccid", ccid)
	t.emitEvent(ccid, EventInput{Kind: EventKindBargeIn})
}

// HandleBargeIn is the media-side barge-in seam (the splice's
// CancelDraftFn): identical semantics to a child interrupt frame, minus the
// clear echo on the text socket (the splice itself sent clear toward
// Telnyx; the child's queue flush still applies).
func (t *TalkLoop) HandleBargeIn(ccid string) {
	t.cancelPipeline(ccid, "barge-in")
	if t.deps.Binding != nil {
		t.deps.Binding.PublishInterrupt(ccid)
	}
	if err := t.deps.Send(Frame{CallID: ccid, Event: EventClear}); err != nil {
		t.log.Warn("voice talk loop: media clear send failed", "ccid", ccid, "error", err)
	}
	t.log.Info("voice talk loop: media barge-in", "ccid", ccid)
	t.emitEvent(ccid, EventInput{Kind: EventKindBargeIn})
}

// verdict is one supervisor outcome flowing from the checker to playback.
type verdict struct {
	sentence string
	allowed  bool
	final    bool
	// fallback marks a check failure (turn error): speak the C6 line.
	fallback bool
}

// namedEndReason maps a child end frame's reason onto the hangup reason
// recorded by the release fan-out. An empty reason stays "hangup".
func namedEndReason(reason string) string {
	if reason == "" {
		return "hangup"
	}
	return "child end: " + reason
}
