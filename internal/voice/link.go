package voice

// link.go - the two-agent voice link (deadair-link plan leaf 03,
// docs/plans/20261110-voice-deadair-link/03-voice-link.md): cross-connect
// TWO local-leg calls in-process so one employee's spoken PCM becomes the
// other employee's microphone and vice versa. Real TTS -> real socket PCM
// -> real STT -> real employee turns on both sides; no human, no ffmpeg,
// no oto. This is the loop-testing harness for the jitter + dead-air
// acceptance.
//
// Architecture (in-daemon bridge; the CLI never touches audio):
//
//   - LocalLeg.Open is used UNCHANGED (leaf 03 touches no local.go line).
//     Two calls open with labels "link-a-<id>" / "link-b-<id>" so the
//     registry targets ("local:link-a-...", "local:link-b-...") stay
//     distinct from each other AND from phone/local: labels; NormalizeE164
//     never runs for local labels (dial.go leg rules, C-registry/CL6).
//   - The bridge then dials BOTH client pair sockets for each leg exactly
//     like the CLI does (net.Dial("unix", InPath/OutPath)): A's OutPath
//     conn READS A's speaker bytes, B's InPath conn WRITES B's mic bytes,
//     and io.Copy crosses them; the second pump mirrors the direction.
//     Each leg sees precisely what a human client would - no splice,
//     frame, or registry change.
//   - Close ends both calls (LocalLeg.End, idempotent), cancels the pump
//     ctx, and closes the four dialed conns.
//   - Optional audible monitor (Open opts.Monitor): two extra unix
//     listeners <pair dir>/<link id>.mon-a / .mon-b carry a NON-BLOCKING
//     tee of each pump direction so the operator's CLI can play BOTH
//     employees through speakers. The tap drops bytes whenever no
//     client is attached or a tap write fails - monitor traffic NEVER
//     stalls or gates the bridge itself.
//
// Deliberate link-mode notes (pinned here, not accidents):
//
//   - Barge-in. The local leg's child-side RMS barge-in is driven by the
//     voice.local.barge_in_rms knob baked into LocalLegConfig AT wiring
//     construction (internal/daemon/voice_wiring.go NewLocalLeg) - there
//     is NO per-call override seam on LocalLeg.Open (the variadic is the
//     TtsVoice arg only). So machine speech arriving at the OTHER leg's
//     mic CAN trip that leg's RMS window. The trip is STT-gated with
//     one-shot evidence (AGENTS.md C11: a trip zeroes lastFinalAt, a
//     second window needs a NEW final transcript, and the echo guard
//     requires window energy > 130% of the last outbound chunk), so a
//     real transcript interrupts and the interrupted chain re-forms from
//     what the other employee said - which is exactly the conversational
//     semantics a link wants. Where a run must NOT interrupt, the
//     operator applies the config-level workaround (voice.employee_leg
//     rows / voice.local.barge_in_rms=0); leaf 03 deliberately ships no
//     per-call knob because the seam does not exist and local.go is
//     frozen for this leaf.
//   - Greetings. The half-duplex coordinator (turn-taking leaf) hands
//     side B a SuppressGreeting loop: exactly ONE side (A) greets on
//     connect, and A's greeting audio crossing into B's mic is the
//     conversation SEED prompt for B (both-greeting was the live-run
//     defect link-6a3f3b65: two employees saying hello at once). The
//     splice's client-join grace (a first mic byte within JoinTimeout,
//     default 10 s) is satisfied by the bridge's deterministic silence
//     seed at dial (linkSilenceSeedChunks) - with B silent on open, A's
//     mic would otherwise starve until B's first LLM reply, which a
//     slow model could push past the gate.
//   - The silence reaper (45 s talk-loop timer) stays ENABLED: it is the
//     dead-air circuit breaker, and the acceptance run must prove it
//     fires or never has to.
//   - Registry capacity: max_concurrent_calls caps the instance; a link
//     consumes TWO slots. With the default cap 2 a link fills the
//     registry (no further calls until it closes).
//
// Teardown rides LocalLeg.End -> Manager.FailOutcome -> the normal
// release fan-out (registry release, binding end, childproc note) exactly
// once per call; the link adds only the conn closes and pump cancel.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bhodgens/meept/pkg/id"
)

// maxMonitorSocketPathLen bounds a monitor socket path's byte length.
// Unix sockaddr_un sun_path is 103 usable bytes on macOS (socket.go C2
// note); the monitor suffix is checked at CREATE time and a longer path
// is the named ErrLinkMonitorPathTooLong refusal (zero side effects:
// no listener is created, both legs are unwound).
const maxMonitorSocketPathLen = 100

// ErrLinkMonitorPathTooLong is the named Monitor refusal when the
// derived monitor socket path (<pair dir>/<link id>.mon-a|.mon-b) would
// overflow the kernel sun_path limit.
var ErrLinkMonitorPathTooLong = errors.New("voice: voice link: monitor socket path exceeds the unix sun_path limit")

// linkFloorFallbackDefault is the FALLBACK drain window the half-duplex
// coordinator arms on a side's turn_final when the audio-drain signal
// never arrives (splice gone, seam nil, lost race, old child binary with
// no played edge). The real release is drain-driven: turn_final sets the
// splice's EXPECTED-final state (LocalSpliceFor(ccid).ExpectFinalDrain),
// the child's C1 played edge arms the watch (MarkFinalPlayed), and the
// AudioDrained fire releases the floor after linkFloorTailPad. turn_final
// alone no longer frees the floor after the short legacy 600 ms, because
// the daemon pacer can still hold seconds of that turn's paced audio
// (measured on link-1108d776b0a1efb3: 335 talk-over windows, 6.70 s
// total), and BLIND-arming the watch at turn_final was still early — the
// child's inter-sentence synth gaps (1.4-3.8 s) exceed the quiescence
// window and fake a mid-reply drain (link-2fdc3f5fd8d81805: 10.94 s
// overlap). A stale extra hold is harmless; early release is the bug.
//
// 12 s, not the original 4 s: measured tails run 5-10 s (link-
// 6eb490abd8349958: child cadence write_ms=11136 on one turn — synth
// backlog + paced audio AFTER the daemon-side turn_final is real, since
// turn_final means the last say FRAME left the daemon, not that the
// child finished playing). A 4 s watchdog beat the drain edge to the
// release on every long turn (all 5 margin releases landed at exactly
// +4 s while audio still paced), reintroducing the talk-over the drain
// seam exists to kill. The drain must be the NORMAL release path; the
// margin only bounds a dead-splice worst case.
const linkFloorFallbackDefault = 12 * time.Second

// linkFloorTailPad is the small gap added after the audio-drain edge
// before the floor releases: the last paced chunk plus bridge transit
// must fully leave the peer's mic path before the parked listener
// dispatches.
const linkFloorTailPad = 250 * time.Millisecond

// linkWatchdogReason is the releaseFloor reason carried by the
// deferred-chain watchdog's own fire (bughunt 2026-11-10 A8): the
// funnel must NOT re-defer on its own watchdog (the reDispatched guard
// would loop forever), so the watchdog fire bypasses the chain branch
// and releases the floor for real. The hold stays bounded at roughly
// one margin past the deferred edge even when a chained holder's LLM
// hangs forever (no further turn edges — turn cap 0, reaper suspended
// mid-turn).
const linkWatchdogReason = "floor_watchdog"

// linkReasonDrained is the releaseFloor reason for the played-drain
// edge path (drain noted + tail pad). Under backchannel soften the
// release path treats EVERY OTHER reason (margin fallback, deferred-
// chain watchdog) as "the holder may still be mid-reply-chain": only a
// drained release is the audio truth that the tail is gone.
const linkReasonDrained = "drained"

// ---------------------------------------------------------------------------
// Backchannel soften (#130) — A/B toggle, default OFF; per-employee
// rows (#143) — each link side resolves its own voice.employee_leg row.
//
// The toggle resolves config-side (voice.backchannel_soften global +
// voice.employee_leg row, internal/voice/profile.go
// BackchannelSoftenFor — sibling leaf 01's schema). The daemon link
// adapter (internal/daemon/voice_link_rpc.go) passes a PER-EMPLOYEE
// resolver closure into LinkDeps.BackchannelSoftenFor (#143); LinkManager
// .Open resolves each side against its employee id. A nil resolver (or
// agreeing / absent rows) falls back to the single GLOBAL
// LinkDeps.BackchannelSoften bool — byte-identical to the pre-#143
// shape. When ON the coordinator's release TIMING softens so a short
// parked backchannel ("Sure.", "mm-hm") never flushes into a peer tail:
//   - tail pad linkFloorTailPad (250 ms) -> softFloorTailPad (700 ms);
//   - fallback margin linkFloorFallbackDefault (12 s) ->
//     softFloorFallbackMargin (15 s) — ONLY when the margin still
//     carries the production default: an explicitly tuned
//     LinkDeps.TurnMargin (tests, future per-row config) wins;
//   - at any release that is NOT a played-drain edge (margin fallback,
//     deferred-chain watchdog) OR whose holder is still mid-reply
//     (reDispatched), a parked prompt of <= backchannelMaxWords words
//     is NOT flushed: it flushes at the holder's NEXT drained release,
//     or after softenMaxDefer (a bounded forced flush). A full (>2-
//     word) parked question flushes on ANY release exactly as today.
//
// OPERATOR REQUIREMENT: backchannels are NEVER dropped — only their
// flush TIMING softens. The forced-flush timer is the never-dies
// backstop, and even it cannot drop: a FlushHeld into a still-held
// floor rides the loop's re-gate (prompt_reheld), never prompt_dropped.
//
// Toggle OFF (the default everywhere): byte-identical coordinator —
// every branch below is gated on c.soften.
// ---------------------------------------------------------------------------

// softFloorTailPad is the softened tail pad (drain edge -> floor
// release) while backchannel soften is ON.
const softFloorTailPad = 700 * time.Millisecond

// softFloorFallbackMargin is the softened fallback margin while
// backchannel soften is ON (replaces the 12 s default only when the
// margin is still the default).
const softFloorFallbackMargin = 15 * time.Second

// backchannelMaxWords is the word-count ceiling that classifies a
// parked prompt as a short backchannel (daemon-side len(strings.Fields)
// of the parked text — the same shape as the talk loop's wordCount).
const backchannelMaxWords = 2

// softenMaxDefer bounds how long a softened (deferred) parked
// backchannel may wait for the holder's next drained release before the
// forced flush fires. A var (not a const) so same-package tests drive
// the never-die backstop on short timers; production is 10 s.
var softenMaxDefer = 10 * time.Second

// ---------------------------------------------------------------------------
// Hard serialization (#129) — voice.hard_serialize, default OFF; per-side
// rows mirror the #143 soften shape.
//
// Issue #129 option 1: eliminate the residual interjection overlap
// (measured 9.22 s per 90 s after T-HR1..T-HR4) BY CONSTRUCTION, closing
// the two demonstrable overlap channels:
//
//   T-HR5 (flush rule): a parked PEER prompt flushes only on an
//   audio-truth edge — the floor holder is idle AND fully audio-drained
//   (the drained-edge release, linkReasonDrained) or a margin release
//   whose fire proved the holder tail quiet (TailActive false: the same
//   drain-edge machinery, no second signal). Two relief edges bypass
//   this funnel by design and are audio-truth-safe by construction
//   (holder `idle` = audio already dropped on barge-in/teardown; Unbind
//   = the released side is dead and can never answer) — see the comments
//   at each site and the AGENTS.md T-HR5 bullet. A margin/watchdog
//   release whose audio truth is
//   unproven (tail still audible, or a watchdog bypass releasing a
//   possibly-busy holder) releases the FLOOR but DEFERS the peer flush:
//   kind=park_flush_deferred, the park rides the holder's next real
//   drained/idle release (latest-question-wins and the loop-exit drop
//   bound its life if one never comes).
//
//   T-HR6 (drop guard): at the child-guard choke point (HoldPromptFor),
//   a final prompt whose REAL-text residue is <= backchannelMaxWords
//   (2) words while the PEER holds the floor is DROPPED outright
//   (HoldDrop verdict, telemetry kind=backchannel_dropped reason=
//   peer_holds_floor) — never parked, so nothing can flush it later.
//   Real-text counting mirrors the child gate's isRealSpeech residue
//   shape (internal/voicechild/pipeline.go): bracket/asterisk
//   paralinguistic runs are stripped, THEN whitespace tokens counted
//   ("[laughs] Sure." = 1 word, "(uh-huh)" = 0). The reacting model
//   never hears the interjection (issue proposal 3: acceptable under
//   the clarity-over-naturalism goal contract).
//
// COST (the issue's own admission): conversion of overlap into latency
// (flushes deferred to quiet finals can reintroduce >= 1 s inter-turn
// gaps) and lost interjections (stiffer turn pace). This is a BEHAVIOR
// DECISION the operator owns: decision owner: operator ear-check. The
// toggle ships default OFF (byte-identical coordinator); enabling it is
// the ear-check's call, never this change's.
// ---------------------------------------------------------------------------

// linkNonSpeechTokenRe matches one whisper paralinguistic token run —
// the CHILD gate's shape rule (internal/voicechild/pipeline.go
// bracketedTokenRe) mirrored daemon-side for the #129 classifier: the
// child symbols (isRealSpeech/stripNonSpeechTokens) are unexported and
// the child is a separate binary's package tree, so the regex is
// duplicated here BYTE-IDENTICAL and pinned against the child copy by
// TestHardSerializeResidueMirrorPinsChildRule.
var linkNonSpeechTokenRe = regexp.MustCompile(`(?i)[\[(][^\]\n]{1,60}[\])]|\*[^*\n]{1,60}\*`)

// realWordCount counts the WHITESPACE tokens of a final's real-text
// residue (bracket/asterisk paralinguistic runs stripped, the isReal-
// Speech residue shape). 0 for pure-artifact transcripts.
func realWordCount(text string) int {
	residue := strings.TrimSpace(linkNonSpeechTokenRe.ReplaceAllString(text, " "))
	return len(strings.Fields(residue))
}

// backchannelClassPrompt reports whether a fresh final prompt is back-
// channel-class for the T-HR6 drop guard: real residue <= backchannel-
// MaxWords (2) words. Same ceiling constant as the #130 parked-prompt
// classifier (both encode the issue's "<=2 words").
func backchannelClassPrompt(text string) bool {
	return realWordCount(text) <= backchannelMaxWords
}

// linkSilenceSeedChunks is the mic-join seed length in exact 640 B
// L16@16k chunks (5 chunks = 100 ms of digital silence per side).
// Enough to satisfy the splice's first-byte join gate, short enough to
// stay inside a unix socket buffer alongside the first pumped speech
// (the pumps must never block on an unread seeded mic).
const linkSilenceSeedChunks = 5

// Link turn side ids - side A greets, side B opens silent (the
// single-greeting contract: A's greeting audio crosses into B's mic and
// arrives as B's first final prompt, the conversation seed).
const (
	LinkSideA = "a"
	LinkSideB = "b"
)

// linkTurnSideState is one side's half-duplex slot: its bound talk loop
// (nil until the wiring's routeFrame constructs it, and again on
// teardown), whether it is mid-turn (busy: turn_start..turn_final),
// whether it still HOLDS THE AUDIO FLOOR (floorHeld: turn_start..floor
// release — turn_final alone does NOT clear it because the daemon pacer
// may still hold seconds of that turn's paced audio), the ccid of the
// side's last turn (the AudioDrained signal resolves by ccid), and the
// armed floor-release timer. releaseGen is the timer identity: every
// re-arm bumps it, and a stale timer's callback fire (Stop racing a
// buffered signal) compares its captured gen and no-ops, so a
// superseded margin can never release on the wrong edge.
type linkTurnSideState struct {
	loop         *TalkLoop
	busy         bool
	floorHeld    bool
	ccid         string
	seq          uint64
	releaseTimer *time.Timer
	releaseGen   uint64

	// Holder-only release bookkeeping (link-b9d221d8d8cddcce, measured
	// 13.70 s overlap): the drained/margin arms live on the FLOOR
	// HOLDER's stream only. lastFinalCcid is the chain-tracking anchor
	// (a turn_start after a non-empty lastFinalCcid marks reDispatched);
	// marginTimer/marginGen/marginCcid/marginSeq are the margin arm's
	// OWN identity (the drained arm keeps releaseTimer/releaseGen — one
	// timer per shape so the two arms can never cancel each other's
	// pending fire).
	// reDispatched marks "turn_start seen after this side's turn_final":
	// the holder's LLM chained a new sub-turn while the tail drained, so
	// the drained release must KEEP the floor with the holder and defer
	// the peer flush (see releaseFloor).
	lastFinalCcid string
	marginTimer   *time.Timer
	marginGen     uint64
	marginCcid    string
	marginSeq     uint64
	reDispatched  bool
}

// LinkTurnCoordinator enforces one-speaker-at-a-time on ONE voice link
// (turn-taking leaf, live-run defect link-6a3f3b65: two independent
// talk loops greeted at once and each side's STT dispatched while the
// other was still speaking -> simultaneous audio + half-answers;
// link-1108d776b0a1efb3: releasing the floor on turn_final + 600 ms
// still let side B start while A's pacing tail ran -> 335 talk-over
// windows, 6.70 s total).
//
// Contract:
//   - at most ONE side holds the floor (mid-turn OR draining its
//     audio tail) at a time: the peer's final prompt parks while
//     floorHeld is set — both the parked-prompt path AND the fresh
//     claim path check the floor; exactly one side is the FLOOR
//     HOLDER (c.holder, set on claim/turn_start, mirrors floorHeld);
//   - the floor releases on AUDIO DRAIN, not on the turn_final text
//     edge, and ONLY EVER for the HOLDER: the holder's turn_final
//     sets the splice's EXPECTED-final state (LocalSpliceFor(ccid).
//     ExpectFinalDrain) AND arms a long FALLBACK margin timer; the
//     child's C1 played edge then arms the watch (MarkFinalPlayed),
//     and the first of (drain edge + linkFloorTailPad) or (margin
//     fire with the tail provably quiet) releases the floor and
//     flushes the peer's parked prompt. A NON-holder's turn_final is
//     a LISTENING side's chained response to speech it heard (the
//     live defect link-b9d221d8d8cddcce: B's non-holder final armed
//     its own margin, and the 12 s fire released a side=b floor while
//     holder A was still audible) — it records bookkeeping only, never
//     arms expect/margin, never releases. An idle edge (barge-in
//     cancel, unbind, teardown) on the HOLDER releases IMMEDIATELY —
//     nothing is playing; a non-holder's idle edge releases nothing;
//   - holder chaining: while a holder's LLM dispatches new sub-turns
//     (turn_start after its turn_final -> reDispatched), a drained/
//     margin edge for the finished burst DEFERS the release
//     (kind=floor_release_deferred): the floor stays with the holder
//     and the peer flush waits for the holder's next quiet-final
//     release, so a parked prompt can never flush between sub-turns
//     and talk over the holder's next sentence;
//   - side B never greets (TalkLoopConfig.SuppressGreeting honored by
//     the wiring when it constructs B's loop).
//
// Thread shape: every method takes c.mu ONLY for state swaps and never
// invokes a callback or performs I/O under it (repo mutex-scope rule).
// The flush edge into a loop is TalkLoop.FlushHeld - a non-blocking send
// on a buffered channel; the parked dispatch always runs on the loop's
// own Run goroutine. ExpectFinalDrain / MarkFinalPlayed on the splice
// take localSpliceMu + the splice's own mutex briefly - never under c.mu.
type LinkTurnCoordinator struct {
	id     string
	log    *slog.Logger
	margin time.Duration // fallback floor-release window after turn_final
	pad    time.Duration // release delay after the drain edge (linkFloorTailPad)
	// onEvent is the operator-telemetry append hook (bughunt 2026-11-11
	// C-14, optional nil-by-default): the floor lifecycle kinds this
	// coordinator logs (margin_rearmed / floor_release_deferred /
	// floor_released / floor_watchdog) reach the per-call event ring
	// through it, so `meept voice link` renders them. Nil = zero
	// emissions, byte-identical logging (the same mirror rule as the
	// talk loop's TalkDeps.OnEvent). The ring key resolves at EMIT time
	// from the side's bound loop (loop.ccidForTelemetry), falling back
	// to the link id when the slot is unbound or Run has not stamped
	// its ccid yet — events never drop merely because the slot is
	// early/late.
	onEvent func(ccid string, kind, reason string)

	mu     sync.Mutex
	a      linkTurnSideState
	b      linkTurnSideState
	holder string // the side currently holding the floor ("" = free); mirrors floorHeld exactly (holder-only release, link-b9d221d8d8cddcce)
	closed bool   // link Closed/unwound: parks DROP at loop exit, never dispatch into a dying peer

	// Backchannel soften (#130, voice.backchannel_soften; OFF = every
	// field below stays zero and the coordinator is byte-identical to
	// today): when soften is set, a release that lands while the holder
	// may still be mid-reply (reDispatched, or a margin/watchdog fire
	// rather than the played-drain edge) does NOT flush a SHORT parked
	// backchannel (<= backchannelMaxWords words). softenSide/softenTimer
	// track the deferred park: it flushes at the next real (drained)
	// release, or when the one bounded softenMaxDefer force-flush fires —
	// a softened backchannel never dies, only its timing softens.
	soften      bool
	softenSide  string
	softenTimer *time.Timer

	// Per-side soften (#143): softenA/softenB carry each side's OWN
	// employee-row value (voice.employee_leg backchannel_soften >
	// global), resolved at LinkManager.Open through
	// LinkDeps.BackchannelSoftenFor. Uniform flags (a == b — every
	// global-only shape, including a nil resolver) delegate to
	// SetBackchannelSoften so the global path stays byte-identical.
	// DIVERGENT flags (softenPerSide) keep the coordinator-level
	// pad/margin at the configured (hard) values and apply the soft
	// values PER RELEASE at arm time (padForLocked /
	// marginForLocked). PEER-SIDE SEMANTICS: the softened park always
	// belongs to the PEER of the current floor holder (a released
	// holder flushes the peer's park), so every soften consult — the
	// short-park defer gate AND the holder's release-timing softening
	// (a longer pad/margin delays exactly the peer's flush) — keys on
	// the PEER side's row value: each side's backchannel behaves per
	// its OWN employee row at the release points (the opposite
	// employee holding the floor), which is the issue's "each side's
	// coordinator behavior keyed on the opposite employee's row
	// value" seam read from the parked side.
	softenPerSide bool
	softenA       bool
	softenB       bool

	// Hard serialization (#129, voice.hard_serialize; OFF = every field
	// below stays zero and the coordinator is byte-identical to today):
	// when set for a side, that side's FRESH final prompts are gated by
	// T-HR6 (backchannel-class drop while the peer holds the floor —
	// see BackchannelGuardFor) and the PEER's parked prompts flush only
	// on the holder's idle+drained release edge (T-HR5, releaseFloor).
	// Same uniform + per-side shape as the #143 soften flags: uniform
	// mode delegates to SetHardSerialize, divergent rows keep per-side
	// flags consulted by hardSerializeForSideLocked.
	hardSerialize  bool
	hardPerSide    bool
	hardSerializeA bool
	hardSerializeB bool

	// pendingFlushCcid/Side: the #129 T-HR5 deferred park. When a hard-
	// serialize release did NOT prove the holder idle+drained (margin
	// fire #2 with the tail still audible, or the chain watchdog's
	// busy-bypass), the floor still releases (T-HR3's bounded-hold rule
	// stands) but the peer flush waits: keyed by the released turn's
	// ccid, discharged on that stream's REAL drain edge — NoteAudio-
	// Drained, the existing drain-edge machinery, gains one additional
	// consumer (no second signal invented). The loop's releaseHeld re-
	// gate still protects the dispatch: a drain racing a fresh holder
	// claim re-parks (prompt_reheld) instead of talking over it.
	pendingFlushCcid string
	pendingFlushSide string
}

func NewLinkTurnCoordinator(linkID string, fallbackMargin time.Duration, logger *slog.Logger) *LinkTurnCoordinator {
	if fallbackMargin <= 0 {
		fallbackMargin = linkFloorFallbackDefault
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &LinkTurnCoordinator{
		id:     linkID,
		log:    logger.With("sub", "link-turn", "link_id", linkID),
		margin: fallbackMargin,
		pad:    linkFloorTailPad,
	}
}

// SetBackchannelSoften arms the #130 soften mode (voice.backchannel_soften;
// LinkManager.Open calls it when LinkDeps.BackchannelSoften is set). OFF is
// the zero state = byte-identical today. When ON: the tail pad and fallback
// margin take their soft values ONLY when they still carry the production
// defaults (an explicitly tuned LinkDeps.TurnMargin, e.g. a test's short
// timer or a future per-row knob, is respected untouched), and the flush
// rule below applies: a release whose reason is NOT the played-drain edge
// (margin fallback, deferred-chain watchdog) does not flush a SHORT parked
// backchannel - it rides the next drained release or the softenMaxDefer
// force-flush. NEVER a drop.
func (c *LinkTurnCoordinator) SetBackchannelSoften(on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.soften = on
	if !on {
		return
	}
	if c.pad == linkFloorTailPad {
		c.pad = softFloorTailPad
	}
	if c.margin == linkFloorFallbackDefault {
		c.margin = softFloorFallbackMargin
	}
}

// SetBackchannelSoftenSides arms the #143 per-employee soften (one
// resolved row value per link side). UNIFORM flags (a == b — the global
// value, no rows, or both rows agreeing) delegate to SetBackchannelSoften
// unchanged, so the global path stays byte-identical (the pad/margin
// swap happens once at arm time exactly as today). DIVERGENT flags keep
// the coordinator-level pad/margin at their configured values and apply
// the soft values PER ARM through padForLocked / marginForLocked, keyed
// on the PEER side's row (the parked backchannel belongs to the peer;
// see the softenA/softenB field comment).
func (c *LinkTurnCoordinator) SetBackchannelSoftenSides(a, b bool) {
	if a == b {
		c.SetBackchannelSoften(a)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.softenPerSide = true
	c.softenA = a
	c.softenB = b
}

// softenForSideLocked reports whether the parked side's backchannel
// flush softens at release points. Uniform/global mode reads c.soften
// exactly as today; divergent per-side mode reads the parked side's own
// resolved row value. Callers hold c.mu.
func (c *LinkTurnCoordinator) softenForSideLocked(side string) bool {
	if c.softenPerSide {
		return c.sideSoftenLocked(side)
	}
	return c.soften
}

// sideSoftenLocked reads one side's per-side row value (zero in the
// uniform/global shape — every divergent-mode consult goes through
// softenForSideLocked's softenPerSide gate). Callers hold c.mu.
func (c *LinkTurnCoordinator) sideSoftenLocked(side string) bool {
	if side == LinkSideA {
		return c.softenA
	}
	return c.softenB
}

// SetHardSerialize arms the #129 hard-serialization mode (voice.hard_
// serialize; LinkManager.Open calls it when LinkDeps.HardSerialize is
// set). OFF is the zero state = byte-identical today. ON applies both
// rules described in the T-HR5/T-HR6 block above: the parked PEER flush
// rides only an audio-truth-proven (drained, or margin-fired-with-quiet-
// tail) release, and T-HR6 drops backchannel-class fresh finals at the
// child guard while the peer holds the floor. Unlike soften this has NO
// timing constants to swap: pad/margin values are untouched.
func (c *LinkTurnCoordinator) SetHardSerialize(on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hardSerialize = on
	if on {
		c.hardPerSide = false
		c.hardSerializeA = false
		c.hardSerializeB = false
	}
}

// SetHardSerializeSides arms the #129 per-employee hard-serialize rows
// (same shape as SetBackchannelSoftenSides #143). UNIFORM flags (a == b)
// delegate to SetHardSerialize. DIVERGENT rows keep per-side flags:
// each side's OWN row gates its fresh-prompt drop guard (T-HR6), and
// the PARKED side's row gates the flush rule on the holder's release
// (T-HR5) — the same peer-keyed read the soften defer uses (#143).
func (c *LinkTurnCoordinator) SetHardSerializeSides(a, b bool) {
	if a == b {
		c.SetHardSerialize(a)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hardPerSide = true
	c.hardSerializeA = a
	c.hardSerializeB = b
}

// hardSerializeForSideLocked reports whether #129 applies to one side
// (the parked side for the T-HR5 flush rule; the incoming side for the
// T-HR6 guard). Uniform/global mode reads c.hardSerialize; divergent
// per-side mode reads that side's own resolved row. Callers hold c.mu.
func (c *LinkTurnCoordinator) hardSerializeForSideLocked(side string) bool {
	if c.hardPerSide {
		if side == LinkSideA {
			return c.hardSerializeA
		}
		return c.hardSerializeB
	}
	return c.hardSerialize
}

// padForLocked is the tail pad for a release of the HOLDER side: in the
// divergent per-side shape the pad's job is to delay the PEER's flush
// (the parked backchannel), so the soft pad applies when the peer's row
// softens AND the pad still carries the production default (an
// explicitly tuned pad — a test seam — wins, mirroring SetBackchannel-
// Soften's TurnMargin rule). Uniform/global mode returns c.pad
// byte-identically (the swap already happened at arm time). Callers
// hold c.mu.
func (c *LinkTurnCoordinator) padForLocked(side string) time.Duration {
	if c.softenPerSide && c.pad == linkFloorTailPad &&
		c.softenForSideLocked(c.peerID(side)) {
		return softFloorTailPad
	}
	return c.pad
}

// marginForLocked is the fallback margin for a release of the HOLDER
// side — the same peer-keyed, default-only rule as padForLocked.
// Callers hold c.mu.
func (c *LinkTurnCoordinator) marginForLocked(side string) time.Duration {
	if c.softenPerSide && c.margin == linkFloorFallbackDefault &&
		c.softenForSideLocked(c.peerID(side)) {
		return softFloorFallbackMargin
	}
	return c.margin
}

// parkedPromptIsShort reports whether the side's loop currently holds a
// parked final prompt of <= backchannelMaxWords words (the #130 short-
// backchannel classifier - daemon-side wordCount of the parked text the
// HoldPrompt park keeps; same package, read-only, no talkloop change).
// Deadlock note: heldMu is only ever held ACROSS a field swap in the loop
// (parkPrompt / releaseHeld / dropHeld all unlock before calling the
// HoldPrompt seam, which takes c.mu), so c.mu -> heldMu nesting is safe
// while the reverse order never exists.
func parkedPromptIsShort(loop *TalkLoop) bool {
	if loop == nil {
		return false
	}
	loop.heldMu.Lock()
	h := loop.held
	loop.heldMu.Unlock()
	if h == nil {
		return false
	}
	return wordCount(h.text) <= backchannelMaxWords
}

// parkedPromptPresent reports whether the side's loop currently holds a
// parked prompt (any length). Gate for the #129 T-HR5 defer branch:
// deferring a flush with nothing parked only records stale pending state
// and emits phantom telemetry (#129 regression review). Same heldMu
// nesting rule as parkedPromptIsShort above.
func parkedPromptPresent(loop *TalkLoop) bool {
	if loop == nil {
		return false
	}
	loop.heldMu.Lock()
	h := loop.held
	loop.heldMu.Unlock()
	return h != nil
}

// armSoftenedFlushLocked (re-)arms the one bounded force-flush for the
// peer side's softened backchannel and records the pending state. Callers
// hold c.mu. The timer flushes via FlushHeld, which the loop re-gates: a
// force-flush that raced a fresh holder claim RE-PARKS (prompt_reheld),
// never drops - the operator's never-drop requirement holds even on the
// backstop path. A pending deferral for the SAME side keeps its original
// deadline (a live chain's repeated margin/watchdog releases must not
// starve the backchannel by extending the bound forever); only an
// un-armed side gets a fresh timer.
func (c *LinkTurnCoordinator) armSoftenedFlushLocked(side, reason string) {
	if c.softenTimer != nil && c.softenSide == side {
		return
	}
	if c.softenTimer != nil {
		c.softenTimer.Stop()
	}
	c.softenSide = side
	c.softenTimer = time.AfterFunc(softenMaxDefer, func() { c.softenForceFlush(side) })
	c.emitLocked(side, "backchannel_softened", reason)
}

// clearSoftenedFlushLocked stands the force-flush down for a side whose
// park just took a REAL flush path (drained release, idle release,
// unbind). Callers hold c.mu.
func (c *LinkTurnCoordinator) clearSoftenedFlushLocked(side string) {
	if c.softenTimer != nil && c.softenSide == side {
		c.softenTimer.Stop()
		c.softenTimer = nil
		c.softenSide = ""
	}
}

// softenForceFlush is the bounded never-die backstop: a softened
// backchannel that never saw the holder's next drained release within
// softenMaxDefer flushes anyway. A FlushHeld into a still-held floor
// rides the loop's re-gate (prompt_reheld), so even this fire cannot
// drop the prompt; a later release re-defers/re-flushes it on its own
// terms.
func (c *LinkTurnCoordinator) softenForceFlush(side string) {
	c.mu.Lock()
	if c.closed || c.softenSide != side || c.softenTimer == nil {
		c.mu.Unlock()
		return
	}
	c.softenTimer = nil
	c.softenSide = ""
	loop := c.sideLocked(side).loop
	c.mu.Unlock()
	c.log.Info("voice: link turn: softened backchannel force-flush", "side", side,
		"kind", "backchannel_forced_flush", "max_defer_ms", softenMaxDefer.Milliseconds())
	if loop != nil {
		loop.FlushHeld()
	}
}

// SetEventSink wires the operator-telemetry append seam (C-14): after it,
// the coordinator's floor lifecycle log sites also append to the ring.
// The sink receives the CCID to ring under (the side's bound loop's live
// ccid, falling back to the link id so early/late edges are still
// visible) and the exact log-kind string. Call once at wiring time; nil
// sink is a no-op (nil-default mirror rule).
func (c *LinkTurnCoordinator) SetEventSink(sink func(ccid string, kind, reason string)) {
	if sink == nil {
		return
	}
	c.mu.Lock()
	c.onEvent = sink
	c.mu.Unlock()
}

// emitLocked appends one telemetry event for side under the onEvent seam
// (no-op when unwired). Callers hold mu (it reads the side slot). The
// ring key resolves LIVE from the side's bound loop so a re-bound or
// re-registered side rings under its current call id, never a stale one.
func (c *LinkTurnCoordinator) emitLocked(side, kind, reason string) {
	if c.onEvent == nil {
		return
	}
	var ccid string
	if loop := c.sideLocked(side).loop; loop != nil {
		ccid = loop.ccidForTelemetry()
	}
	if ccid == "" {
		ccid = c.id
	}
	c.onEvent(ccid, kind, reason)
}

// side returns the state slot for one side id. Callers hold c.mu.
func (c *LinkTurnCoordinator) sideLocked(side string) *linkTurnSideState {
	if side == LinkSideB {
		return &c.b
	}
	return &c.a
}

func (c *LinkTurnCoordinator) peerLocked(side string) *linkTurnSideState {
	if side == LinkSideB {
		return &c.a
	}
	return &c.b
}

// peerID returns the id of the OTHER side.
func (c *LinkTurnCoordinator) peerID(side string) string {
	if side == LinkSideB {
		return LinkSideA
	}
	return LinkSideB
}

// Bind attaches a constructed talk loop to one side (the wiring calls it
// right after the loop registers). Re-binding replaces the loop (a
// duplicate setup was already refused upstream; this is the defensive
// shape, not a live path).
func (c *LinkTurnCoordinator) Bind(side string, loop *TalkLoop) {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.sideLocked(side)
	st.loop = loop
}

// Unbind detaches a side at loop exit: the side goes idle (it will never
// finish another turn, and no audio tail can still be pacing on its
// behalf - the leg teardown closes the pair), its floor-release timer
// stands down, and the PEER's parked prompt is released immediately - a
// prompt held by a dead side would otherwise wait forever. FlushHeld on
// a dead peer loop is a no-op (the loop's Run already dropped its park
// with the prompt_dropped telemetry line).
func (c *LinkTurnCoordinator) Unbind(side string) {
	c.mu.Lock()
	st := c.sideLocked(side)
	st.loop = nil
	st.busy = false
	st.floorHeld = false
	st.ccid = ""
	st.lastFinalCcid = ""
	st.reDispatched = false
	if st.releaseTimer != nil {
		st.releaseTimer.Stop()
		st.releaseTimer = nil
	}
	if st.marginTimer != nil {
		st.marginTimer.Stop()
		st.marginTimer = nil
	}
	st.releaseGen++ // any armed release from this side is now stale
	st.marginGen++
	if c.holder == side {
		c.holder = ""
	}
	peer := c.peerLocked(side)
	peerLoop := peer.loop
	release := peerLoop != nil && !c.closed
	if release {
		// The unbind flush IS the real release for the peer's park (a
		// dead side can no longer answer): stand the softened force-
		// flush down so it cannot log a phantom fire later, and drop
		// any #129 pending deferral for the same park (it just flushed;
		// a stale drain for the dead side's ccid must not re-signal).
		c.clearSoftenedFlushLocked(c.peerID(side))
		if c.pendingFlushSide == c.peerID(side) {
			c.pendingFlushCcid = ""
			c.pendingFlushSide = ""
		}
	}
	c.mu.Unlock()
	if release {
		// The link is still alive: a dead side can no longer answer, so
		// the peer's parked prompt must not strand - flush it. On a
		// CLOSED coordinator the park instead rides the dying peer loop's
		// own exit drop (never dispatched into a torn-down call).
		//
		// This is the SECOND of the two release paths that bypass the
		// T-HR5 drained-edge rule (the first is the holder's idle edge
		// in TurnStateFor), and it is audio-truth-safe by construction:
		// Unbind has just cleared THIS side's slot (ccid, arms, floor
		// claim), so the side being unbound is the one whose audio could
		// still be playing - and it is going away. The PEER's park is
		// what flushes, and the peer's own streams are untouched here;
		// a peer park that is still audibly busy is re-gated by the
		// loop's releaseHeld (fresh holder claim re-parks). "ONLY on the
		// holder's idle AND drained edge" is therefore not the whole
		// truth - see internal/voice/AGENTS.md's T-HR5 bullet.
		peerLoop.FlushHeld()
	}
	c.log.Info("voice: link turn: side unbound", "ccid_side", side)
}

// SuppressesGreeting is the single-greeting rule the wiring consults
// when constructing a side's loop: side A greets, side B opens silent.
func (c *LinkTurnCoordinator) SuppressesGreeting(side string) bool {
	return side == LinkSideB
}

// BackchannelGuardFor returns the side's TalkDeps.BackchannelGuard
// closure (nil on a nil coordinator) — the #129 T-HR6 child-guard drop:
// with hard serialization armed for THIS side, a fresh final prompt
// whose real-text residue is <= backchannelMaxWords words arriving
// while the PEER holds the floor (busy or floorHeld) is DROPPED at the
// guard (true = drop): never parked, so no later release can flush it
// (the issue's key distinction from park-and-flush-later #130). Full
// prompts, an idle peer, or the guard off return false (park/dispatch
// rides HoldPromptFor exactly as before). Telemetry kind=backchannel_
// dropped reason=peer_holds_floor (ring + log), same C-14 emit seam as
// the floor lifecycle kinds. The verdict mutates NO coordinator state:
// the floor/holder/chain invariants (T-HR1..T-HR4) are untouched.
func (c *LinkTurnCoordinator) BackchannelGuardFor(side string) func(Instance, string) bool {
	if c == nil {
		return nil
	}
	return func(call Instance, text string) bool {
		c.mu.Lock()
		if c.closed || !c.hardSerializeForSideLocked(side) {
			c.mu.Unlock()
			return false
		}
		peer := c.peerLocked(side)
		if !peer.busy && !peer.floorHeld {
			c.mu.Unlock()
			return false
		}
		drop := backchannelClassPrompt(text)
		if drop {
			c.emitLocked(side, "backchannel_dropped", "peer_holds_floor")
		}
		holder := c.holder
		c.mu.Unlock()
		if drop {
			c.log.Info("voice: link turn: backchannel dropped at guard (peer holds floor)",
				"side", side, "kind", "backchannel_dropped", "reason", "peer_holds_floor",
				"ccid", call.CallControlID, "holder", holder,
				"text_preview", previewPrompt(text), "real_words", realWordCount(text))
		}
		return drop
	}
}

// HoldPromptFor returns the side's TalkDeps.HoldPrompt closure (nil on a
// nil coordinator: plain local/phone calls never bind here). Allow is a
// CLAIM, not just a vote: when the peer holds NEITHER the turn NOR the
// audio floor, this side marks itself busy + floor-held BEFORE returning
// true, so two prompts arriving at both sides near-simultaneously cannot
// each observe an idle peer and dispatch together - the loser of the
// mutex race parks instead. The floor check (floorHeld) is the
// talk-over fix: under the old busy-only rule a peer could CLAIM the
// floor the moment turn_final fired, while seconds of paced audio from
// the finished turn were still leaving the bridge (measured 6.70 s of
// both-sides-audible on link-1108d776b0a1efb3). The claim is confirmed
// by the loop's own turn_start (same side, idempotent) and cleared by
// every terminal edge (floor release after drain/margin, idle, unbind);
// a claimed dispatch always runs synchronously in the loop's
// EventPrompt branch right after this returns true.
//
// #129 note: the T-HR6 backchannel-class DROP lives in the sibling
// seam (BackchannelGuardFor), consulted by the loop BEFORE this gate,
// so this closure's signature and every existing park/claim pin stay
// byte-identical.
func (c *LinkTurnCoordinator) HoldPromptFor(side string) func(Instance, func()) bool {
	if c == nil {
		return nil
	}
	return func(call Instance, _ func()) bool {
		c.mu.Lock()
		peer := c.peerLocked(side)
		if peer.busy || peer.floorHeld {
			c.mu.Unlock()
			c.log.Info("voice: link turn: hold decision", "side", side,
				"kind", "hold_decision", "ccid", call.CallControlID, "peer_side_held", true)
			return false
		}
		st := c.sideLocked(side)
		if c.holder == side && st.lastFinalCcid != "" {
			// HOLDER CHAIN: this side already holds the floor AND just
			// finalized a turn - the LLM dispatched a new sub-turn while
			// the previous burst's tail was still draining. Flag the
			// chain so a pending release defers the peer flush (see
			// releaseFloor).
			st.reDispatched = true
		}
		st.busy = true
		st.floorHeld = true
		st.ccid = call.CallControlID
		st.lastFinalCcid = ""
		if c.holder != side {
			st.reDispatched = false
			c.holder = side
		}
		c.mu.Unlock()
		return true
	}
}

// TurnStateFor returns the side's TalkDeps.TurnState closure - the
// half-duplex observation edge (turn_start -> this side is the speaker
// and holds the floor; turn_final -> its say stream flushed TEXT-side,
// arm the splice drain watch + the long fallback margin - the floor
// stays held until one of them releases it; idle -> it stopped speaking
// without a final, release the peer now). A second turn_start on the
// same side (supersede inside one side) cancels a previously armed
// release: the side is speaking again.
//
// HOLDER-ONLY RELEASE (link-b9d221d8d8cddcce, measured 13.70 s overlap):
// a turn_final from a NON-holder is a LISTENING side's chained response
// to speech it heard while the peer still holds the floor. It must
// record bookkeeping ONLY - no expect-final on its own splice, no
// margin arm, no release path. The live defect: side B's non-holder
// final armed its own 12 s margin, and the fire released a side=b floor
// 12 s after B's turn_final while A (the real holder) was STILL AUDIBLE
// (A's played edge came 11 s later) - handing B the floor mid-A-tail.
// Release/margin timers belong ONLY to the holder's edge stream; the
// release funnel additionally refuses when c.holder != side.
//
// MARGIN SEMANTICS (holder-no-played watchdog): the fallback margin is
// armed only on the HOLDER's final, and its fire consults the holder's
// splice audio truth before releasing: while the outbound stream is
// still active (backlog pending, or an outbound touch inside the margin
// window) the fire REARMS once instead of cutting the tail short (that
// is exactly how the 07:33:20 margin release talked A under). A second
// consecutive fire releases regardless - the hold is bounded at
// 2 x margin even against a stalled stream, never unbounded.
func (c *LinkTurnCoordinator) TurnStateFor(side string) func(ccid string, seq uint64, kind string) {
	if c == nil {
		return nil
	}
	return func(ccid string, seq uint64, kind string) {
		c.mu.Lock()
		st := c.sideLocked(side)
		peer := c.peerLocked(side)
		holderAtEdge := c.holder
		switch kind {
		case TurnKindStart:
			chain := st.lastFinalCcid != ""
			if c.holder == "" || c.holder == side {
				// This side owns (or freshly takes) the floor: the full
				// claim — busy + floor + holder, cancel its own arms.
				st.busy = true
				st.floorHeld = true
				st.ccid = ccid
				st.seq = seq
				if chain {
					// Chain marker: a turn_start AFTER this side's
					// turn_final — the holder's LLM dispatched a new
					// sub-turn while the previous burst's tail was
					// still draining (see releaseFloor's chain guard).
					st.reDispatched = true
				}
				st.lastFinalCcid = ""
				c.holder = side
				c.cancelSideArmsLocked(st) // the side is speaking again
				c.mu.Unlock()
			} else if chain && st.floorHeld {
				// Same-side chained turn_start while the OTHER side
				// carries the holder marker AND this slot still holds
				// a floor (a stale-shape recovery: this side's release
				// was lost). Corrected semantics
				// (link-b9d221d8d8cddcce): a final does NOT free the
				// floor — the speaker re-claims it, clearing the peer's
				// stale floor + arms and handing the holder marker over,
				// WARN. A slot WITHOUT its own floorHeld is a pure
				// LISTENER (bookkeeping branch below) and must NEVER
				// take the floor off the real holder — that was the
				// measured defect shape (B's chained final edges armed
				// a side=b release while A still held and paced).
				peer.floorHeld = false
				if peer.releaseTimer != nil {
					peer.releaseTimer.Stop()
					peer.releaseTimer = nil
				}
				if peer.marginTimer != nil {
					peer.marginTimer.Stop()
					peer.marginTimer = nil
				}
				peer.ccid = ""
				st.busy = true
				st.floorHeld = true
				st.ccid = ccid
				st.seq = seq
				st.reDispatched = false // the take-over supersedes the chain marker
				st.lastFinalCcid = ""
				c.holder = side
				c.cancelSideArmsLocked(st)
				c.mu.Unlock()
				c.log.Warn("voice: link turn: holder takeover (same-side chain)", "side", side,
					"kind", "holder_takeover", "ccid", ccid, "seq", seq)
			} else {
				// Peer holds the floor: a real loop's turn_start NEVER
				// fires while its prompts park (parking happens before
				// dispatch), so a bare edge with no claim is test/
				// fixture shorthand for the loop's claim — bookkeeping
				// ONLY. The peer keeps floor + holder + every armed
				// release; this side becomes a LISTENER: busy=false
				// (a live holder busy would deadlock the link past the
				// peer's release — the peer could never re-claim), the
				// side's own ccid/seq/lastFinalCcid recorded so its
				// splice still resolves drain edges, but NO floorHeld
				// (floorHeld stays holder-only — the invariant Hold,
				// NoteAudioDrained, and releaseFloor all rely on).
				st.busy = false
				st.ccid = ccid
				st.seq = seq
				c.mu.Unlock()
				c.log.Info("voice: link turn: turn_start while peer holds (listener)",
					"side", side, "kind", "listener_start", "ccid", ccid, "seq", seq,
					"holder", holderAtEdge)
			}
		case TurnKindFinal:
			st.busy = false
			st.lastFinalCcid = ccid
			if holderAtEdge != side || !st.floorHeld {
				// NON-holder final: listening-side bookkeeping ONLY. No
				// expect, no margin, no release - and it must not touch
				// the holder's floor. (Real defect shape: B's final
				// armed a side=b margin release while A still held and
				// paced audio.)
				c.mu.Unlock()
				c.log.Info("voice: link turn: non-holder final (bookkeeping only)",
					"side", side, "kind", "final_non_holder", "ccid", ccid, "seq", seq,
					"holder", holderAtEdge)
				return
			}
			st.reDispatched = false // this final closes subturn N: the guard now tracks only a NEW turn_start after this edge
			st.lastFinalCcid = ccid // chain marker input: a later turn_start reDispatches
			gen := st.marginGen + 1
			st.marginGen = gen
			st.marginCcid, st.marginSeq = ccid, seq
			c.mu.Unlock()
			// Expect the splice-side played edge OFF the lock: resolve the
			// live local splice by ccid (the same package-level registry
			// HandleInterrupt rides) and record that THIS turn's drain
			// rides the child's C1 played edge (EventPlayed, sent after
			// the final byte of the last:true stream left the .out
			// socket), which arms the watch through MarkFinalPlayed.
			//
			// NO BLIND ARM anymore (link-2fdc3f5fd8d81805): at turn_final
			// the child still has queued sentences synthesizing, and the
			// inter-sentence gaps (measured 1.4-3.8 s) exceed the watch's
			// quiescence window — the blind arm fired MID-reply and the
			// peer started talking over the tail (60 short both-audible
			// runs, 10.94 s overlap). The played edge is the true end-of-
			// turn marker; a turn whose edge never arrives (old child
			// binary, aborted/denied final stream) rides the fallback
			// margin below — late, never early. A plain local call's
			// splice has no AudioDrained dep -> expect is a no-op; no
			// splice (already torn down) -> nil receiver. Either way the
			// margin still bounds the hold.
			//
			// Instrumentation: when the drain signal cannot fire for
			// this turn — no splice under the ccid, or the splice's drain
			// deps are unwired / the splice ended — WARN so the next
			// live run distinguishes "never armed" from "armed, never
			// quiescent" without log archaeology.
			sp := LocalSpliceFor(ccid)
			if !sp.ExpectFinalDrain() {
				reason := "no live splice for ccid"
				if sp != nil {
					reason = "splice drain deps unwired/ended"
				}
				c.log.Warn("voice: link turn: drain watch NOT armed",
					"side", side, "kind", "drain_arm_missed", "reason", reason, "ccid", ccid, "seq", seq)
			}
			c.mu.Lock()
			if st.marginGen == gen && !st.busy && st.floorHeld && c.holder == side {
				// Fallback margin (HOLDER ONLY): watchdog against the
				// drain signal never firing. The fire is audio-aware
				// (marginFire): it rearms once while the outbound
				// stream is still active, so a long audio tail can no
				// longer be cut by a text-side timer. #143: in the
				// divergent per-side shape the margin is the PEER-
				// keyed soft value (the margin fire releases the peer's
				// park); uniform/global mode returns c.pad/c.margin
				// exactly as set at arm time.
				st.marginTimer = time.AfterFunc(c.marginForLocked(side), func() {
					c.marginFire(side, gen)
				})
			}
			c.mu.Unlock()
		case TurnKindIdle:
			st.busy = false
			st.floorHeld = false
			st.reDispatched = false
			st.lastFinalCcid = ""
			c.cancelSideArmsLocked(st)
			flushPeer := c.holder == side
			if flushPeer {
				c.holder = ""
			}
			peerLoop := peer.loop
			if flushPeer {
				// The idle release is a REAL flush for the peer's park (nothing
				// is playing: the audio truth is proven): stand any softened
				// force-flush for the peer side down so it cannot fire later
				// against an empty slot and log a phantom forced flush, and
				// drop any #129 pending deferral (the idle edge IS the
				// holder-gone-quiet edge T-HR5 waits for).
				//
				// This is one of the TWO release paths that bypass the T-HR5
				// drained-edge rule (the other is Unbind) and it is
				// audio-truth-safe by construction: idle is published ONLY by
				// the talk loop's cancelPipeline for a non-"supersede" reason
				// (barge-in cancel / teardown - talkloop.go), i.e. the
				// holder's audio was already dropped, not drained. A
				// "supersede" cancel publishes no idle, so the release never
				// fires between a holder's sub-turns.
				c.clearSoftenedFlushLocked(c.peerID(side))
				if c.pendingFlushSide == c.peerID(side) {
					c.pendingFlushCcid = ""
					c.pendingFlushSide = ""
				}
			}
			c.mu.Unlock()
			// Only the HOLDER's idle releases the peer: a non-holder's
			// idle edge is a listening side, and flushing the real
			// holder's would strand its floor behind a live peer turn.
			// A non-holder idle still unbinds bookkeeping; if the
			// holder later releases, that release flushes the parks.
			if flushPeer && peerLoop != nil {
				peerLoop.FlushHeld()
			}
		default:
			c.mu.Unlock()
		}
	}
}

// cancelSideArmsLocked stops BOTH release arms (the drained pad timer
// and the fallback margin timer) and invalidates their generations.
// Callers hold c.mu.
func (c *LinkTurnCoordinator) cancelSideArmsLocked(st *linkTurnSideState) {
	if st.releaseTimer != nil {
		st.releaseTimer.Stop()
		st.releaseTimer = nil
	}
	if st.marginTimer != nil {
		st.marginTimer.Stop()
		st.marginTimer = nil
	}
	st.releaseGen++
	st.marginGen++
}

// NoteAudioDrained is the floor's audio-truth release input: the local
// splice fires it (wired per-call through LocalDeps -> the daemon
// wiring's hook -> here) once the turn's last paced chunk has been
// WRITTEN to the client socket and the child stream went quiet. A
// stale/foreign ccid (no side holds it, or the side went mid-turn
// again) is a no-op — as is a drain for a side that is NOT the floor
// holder (holder-only release: a non-holder's splice quieting can never
// hand its side a floor the peer owns). Matching drains schedule the
// release after linkFloorTailPad - the tiny transit gap so the last
// chunk clears the bridge before the peer may speak.
func (c *LinkTurnCoordinator) NoteAudioDrained(ccid string) {
	if c == nil || ccid == "" {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	var match *linkTurnSideState
	var side string
	for _, s := range []struct {
		id string
		st *linkTurnSideState
	}{{LinkSideA, &c.a}, {LinkSideB, &c.b}} {
		st := s.st
		if st.ccid == ccid && st.floorHeld && !st.busy && c.holder == s.id {
			match = st
			side = s.id
		}
	}
	if match == nil {
		// #129 T-HR5 late-drain discharge: a hard-deferred release
		// (margin fire #2 cut a floor whose tail was STILL audible —
		// pin 3's shape) recorded its turn's ccid. That stream's real
		// drain edge is now arriving with the floor already free (the
		// live-match above cannot fire): this is exactly the moment the
		// holder became idle AND audio-drained, so flush the parked
		// peer. A fresh claim since the defer re-parks via the loop's
		// releaseHeld re-gate, never talks over the new holder.
		if c.pendingFlushCcid == ccid && !c.closed {
			peerSide := c.pendingFlushSide
			peerLoop := c.sideLocked(peerSide).loop
			c.pendingFlushCcid = ""
			c.pendingFlushSide = ""
			c.emitLocked(peerSide, "park_flush_released", linkReasonDrained)
			c.mu.Unlock()
			c.log.Info("voice: link turn: deferred park flushed on holder drain edge",
				"side", peerSide, "kind", "park_flush_released", "ccid", ccid)
			if peerLoop != nil {
				peerLoop.FlushHeld()
			}
			return
		}
		c.mu.Unlock()
		return
	}
	seq := match.seq
	if match.releaseTimer != nil {
		match.releaseTimer.Stop()
	}
	gen := match.releaseGen + 1
	match.releaseGen = gen
	pad := c.padForLocked(side)
	match.releaseTimer = time.AfterFunc(pad, func() {
		c.releaseFloor(side, ccid, seq, gen, linkReasonDrained)
	})
	c.mu.Unlock()
	c.log.Info("voice: link turn: drain noted", "side", side,
		"kind", "floor_drain_noted", "ccid", ccid, "seq", seq, "pad_ms", pad.Milliseconds())
}

// marginFire is the holder's fallback-margin fire (armed at the
// HOLDER's turn_final, generation-checked against this side's margin
// arm). Audio-aware watchdog: before cutting the floor it consults the
// holder's LIVE splice tail activity (TailActive: an outbound touch —
// pump byte or paced client write — inside the margin window). A fire
// while the tail is still AUDIBLE means the drain edge is merely slow
// or lost (old child binary, dropped C1 frame) — releasing now is
// exactly the measured 07:33:20 defect (a 12 s text-side timer cutting
// an A tail whose played edge came 11 s later). The fire REARMS once
// for the same generation instead. A stream that has gone quiet beyond
// the margin window (stale touches, denied/empty turn, dead splice)
// releases normally: the hold is bounded, never unbounded, and the
// rearm keeps extending ONLY while audio is provably still playing.
func (c *LinkTurnCoordinator) marginFire(side string, gen uint64) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	st := c.sideLocked(side)
	if st.marginGen != gen || c.holder != side || st.busy || !st.floorHeld {
		c.mu.Unlock()
		return
	}
	ccid, seq := st.marginCcid, st.marginSeq
	releaseGen := st.releaseGen // drained-arm identity for the funnel check
	margin := c.marginForLocked(side)
	c.mu.Unlock()

	if sp := LocalSpliceFor(ccid); sp.TailActive(margin) {
		c.mu.Lock()
		st := c.sideLocked(side)
		armed := false
		if st.marginGen == gen && c.holder == side && !st.busy && st.floorHeld && !c.closed {
			st.marginTimer = time.AfterFunc(margin, func() {
				c.marginFireRearmed(side, gen)
			})
			armed = true
		}
		if armed {
			// Telemetry ring (bughunt 2026-11-11 C-14): same kind
			// string as the log line below.
			c.emitLocked(side, "margin_rearmed", "")
		}
		c.mu.Unlock()
		if armed {
			c.log.Info("voice: link turn: margin re-armed (holder tail still audible)",
				"side", side, "kind", "margin_rearmed", "ccid", ccid, "seq", seq,
				"tail_ms", sp.TailAge().Milliseconds())
		}
		return
	}
	c.releaseFloor(side, ccid, seq, releaseGen, "margin")
}

// marginFireRearmed is the SECOND consecutive fire of the same margin
// generation. The rearm already proved the tail was audible once; a
// second fire releases regardless — the hold is bounded at 2 x margin
// even against a stream that keeps touching forever (a stalled client
// socket ends the leg via the splice's own backpressure error, so this
// is belt-and-braces, not the expected path).
func (c *LinkTurnCoordinator) marginFireRearmed(side string, gen uint64) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	st := c.sideLocked(side)
	if st.marginGen != gen || c.holder != side || st.busy || !st.floorHeld {
		c.mu.Unlock()
		return
	}
	ccid, seq := st.marginCcid, st.marginSeq
	releaseGen := st.releaseGen
	c.mu.Unlock()
	c.releaseFloor(side, ccid, seq, releaseGen, "margin")
}

// releaseFloor is the single floor-release funnel: the pad-after-drain
// timer and the audio-aware fallback-margin fires both route here. It
// re-checks under the lock that the fire belongs to the LIVE arm AND to
// the FLOOR HOLDER (c.holder == side — a non-holder's arm can exist
// only from before the holder switched; releasing through it would cut
// the real holder's floor, the measured link-b9d221d8d8cddcce shape),
// that the side is not mid-turn again, and — the HOLDER-CHAIN guard —
// that the holder did not dispatch a new sub-turn since its last quiet
// final (reDispatched). A chained holder's drained/margin edge is the
// end of THAT audio burst, not of the holder's turn-taking: the floor
// stays with the holder (its live sub-turn re-claimed it at turn_start)
// and the peer flush is DEFERRED to the holder's next quiet-final
// release. Flushing here would let the peer's parked prompt dispatch
// between the holder's sub-turns and talk over its next sentence.
//
// The defer branch arms a ONE-SHOT bounded watchdog at c.margin
// (bughunt 2026-11-10 A8): the contract says the chain's LIVE sub-turn
// provides the release path (its turn_final re-arms the margin, its
// played edge arms a fresh drain), but a holder whose LLM hangs forever
// after chaining dispatches NO further edges — turn cap 0 disables the
// turn cap and the silence reaper is suspended mid-turn, so the floor
// would be held indefinitely. The watchdog is the backstop, not a
// behavior change for live chains: a live sub-turn's own arms fire
// first or cancel it (every terminal edge bumps releaseGen, which
// invalidates the watchdog arm). On fire it releases through the same
// funnel — kind=floor_watchdog, telemetry distinguishes it from a
// drained/margin release.
//
// When the guard does release: clears the floor, drops the holder
// marker + the side's ccid (a stale drain for a floor-less slot must
// never re-match), logs the telemetry edge (kind=floor_released,
// reason=drained|margin), and flushes the peer's parked prompt. The
// release itself is idempotent (FlushHeld is a buffered non-blocking
// signal and releaseHeld no-ops with nothing parked).
func (c *LinkTurnCoordinator) releaseFloor(side, ccid string, seq, gen uint64, reason string) {
	// #129 T-HR5 audio-truth input, resolved OUTSIDE c.mu (the splice
	// registry takes localSpliceMu — never under c.mu per the
	// coordinator's thread contract). TailActive takes no locks itself
	// (pure atomics); a nil splice (already torn down) reports quiet.
	spTail := LocalSpliceFor(ccid)
	c.mu.Lock()
	st := c.sideLocked(side)
	stillCurrent := st.releaseGen == gen && !st.busy && st.floorHeld && !c.closed && c.holder == side
	if stillCurrent && st.reDispatched && reason != linkWatchdogReason {
		// Holder chained: keep the floor with the holder and defer the
		// peer flush to the holder's next release. The LIVE sub-turn's
		// own turn_final arms a fresh margin (and its own played edge
		// arms a fresh drain), so a live chain always has a release
		// path through the holder's stream, and every live edge bumps
		// releaseGen, invalidating the watchdog armed below. The
		// watchdog is the A8 backstop for a holder whose LLM hangs
		// forever after chaining (no further edges: turn cap 0
		// disables the turn cap, the silence reaper is suspended
		// mid-turn). Its fire carries reason=linkWatchdogReason, which
		// bypasses BOTH the chain branch and the busy gate (a hung
		// sub-turn is busy forever by definition) and releases for
		// real — without the bypass the fire would land on the same
		// reDispatched guard, defer again, and loop forever.
		if st.releaseTimer != nil {
			st.releaseTimer.Stop()
		}
		st.releaseGen++ // this arm is consumed; the watchdog owns the floor until a live edge supersedes it
		watchGen := st.releaseGen
		watchCcid := st.ccid
		watchdogMargin := c.marginForLocked(side)
		st.releaseTimer = time.AfterFunc(watchdogMargin, func() {
			c.releaseFloor(side, watchCcid, seq, watchGen, linkWatchdogReason)
		})
		chainCcid, chainSeq := st.ccid, st.seq
		peerSideForChain := c.peerID(side)
		// Backchannel soften (#130/#143): a chain-defer is a deferral of the
		// peer flush too — with the parked PEER side's soften active (global
		// toggle, or that side's own row in per-side mode) and a SHORT
		// parked prompt, start the bounded softenMaxDefer force-flush HERE
		// so the never-die bound counts from the FIRST deferral, not only
		// from this branch's own watchdog fire. A pending deferral for the
		// same side keeps its original deadline (no starvation-by-
		// extension across a long chain). #129: with hard serialize armed
		// for the peer, NO force-flush is armed — T-HR5's whole point is
		// that the park waits for a proven drained release, never a timer
		// flush into an unproven audio state.
		if !c.hardSerializeForSideLocked(peerSideForChain) &&
			c.softenForSideLocked(peerSideForChain) && parkedPromptIsShort(c.peerLocked(side).loop) {
			c.armSoftenedFlushLocked(peerSideForChain, reason)
		}
		// Telemetry ring (bughunt 2026-11-11 C-14): same kind string
		// as the log line below.
		c.emitLocked(side, "floor_release_deferred", reason)
		c.mu.Unlock()
		c.log.Info("voice: link turn: release deferred (holder chained, watchdog armed)", "side", side,
			"kind", "floor_release_deferred", "reason", reason, "ccid", chainCcid, "seq", chainSeq,
			"watchdog_ms", watchdogMargin.Milliseconds())
		return
	}
	watchdog := reason == linkWatchdogReason && st.releaseGen == gen
	if stillCurrent || watchdog {
		st.floorHeld = false
		if st.releaseTimer != nil {
			st.releaseTimer.Stop()
		}
		st.releaseTimer = nil
		if st.marginTimer != nil {
			st.marginTimer.Stop()
			st.marginTimer = nil
		}
		st.busy = false // a watchdog release ends the hung sub-turn's floor claim
		st.ccid = ""
		st.reDispatched = false
		st.lastFinalCcid = ""
		if c.holder == side {
			c.holder = ""
		}
	}
	if watchdog {
		stillCurrent = true
	}
	peerState := c.peerLocked(side)
	peerLoop := peerState.loop
	peerSide := LinkSideB
	if side == LinkSideB {
		peerSide = LinkSideA
	}
	// Telemetry ring (bughunt 2026-11-11 C-14): the release kind. For a
	// watchdog fire the ring carries floor_watchdog (the distinct
	// telemetry kind the funnel doc names); other reasons ride
	// floor_released.
	releaseKind := "floor_released"
	if reason == linkWatchdogReason {
		releaseKind = linkWatchdogReason
	}
	// BACKCHANNEL SOFTEN (#130/#143): a release whose reason is NOT the
	// played-drain edge (fallback margin, deferred-chain watchdog — the
	// only two non-drained reasons that can reach this point; a
	// reDispatched drained edge defers earlier in the funnel) leaves
	// the holder's reply-chain audio TRUTH unproven: its tail may still
	// be pacing or a subturn may follow. With the parked PEER side's
	// soften active (the global toggle, or that side's own row under
	// #143 per-side flags) and a SHORT (<= backchannelMaxWords words)
	// parked prompt on the peer, the flush is deferred: the park rides
	// the holder's next drained release, or the bounded softenMaxDefer
	// force-flush (never a drop). A full question flushes on ANY
	// release exactly as today; soften inactive for the peer is byte-
	// identical (the branch is skipped entirely).
	softenDefer := c.softenForSideLocked(peerSide) && stillCurrent && reason != linkReasonDrained && parkedPromptIsShort(peerLoop)
	// HARD SERIALIZATION (#129, T-HR5): with hard serialize armed for
	// the PARKED peer side, a deferred park flushes only at a
	// proven-drained release. The drained reason IS
	// that edge (NoteAudioDrained matches only holder && !busy && floor-
	// held, and the funnel re-checks both). A margin release qualifies
	// ONLY when the same drain-edge machinery proves the tail quiet at
	// the fire (TailActive false over the margin window — no second
	// signal invented). A watchdog fire bypasses the chain guard AND
	// the busy gate, so its holder audio truth is unproven by
	// definition: always defer. The two relief edges (holder `idle`,
	// Unbind) do not ride this funnel at all — they are audio-truth-safe
	// by construction, not by proof (see their sites). Hard defer has NO
	// force-flush timer
	// (the whole point is that a peer prompt never lands on unproven
	// audio); the park rides the holder's next proven release, the
	// loop's latest-question-wins replace, or the loop-exit drop. The
	// soften branch is subsumed (hard defers strictly more), so a
	// doubled defer cannot arm the soften backstop behind our back.
	hardDefer := false
	if c.hardSerializeForSideLocked(peerSide) && stillCurrent {
		switch reason {
		case linkReasonDrained:
			// idle+drained proven: flush allowed.
		case linkWatchdogReason:
			hardDefer = true
		default: // "margin": qualifies only with a provably quiet tail
			margin := c.marginForLocked(side)
			hardDefer = spTail.TailActive(margin)
		}
	}
	// #129 regression review: with NOTHING parked on the peer, a defer
	// is vacuous — recording a pending ccid would arm a phantom
	// park_flush_released when that turn's late drain edge arrives
	// (against whatever the peer parks since), and the telemetry line
	// fires on an empty slot. Drop the defer (the normal flush path
	// below no-ops on an empty park) and clear any STALE pending for
	// this side so an earlier deferral cannot mis-attribute either.
	if hardDefer && !parkedPromptPresent(peerLoop) {
		hardDefer = false
		c.clearSoftenedFlushLocked(peerSide)
		c.pendingFlushCcid = ""
		c.pendingFlushSide = ""
	}
	if hardDefer {
		softenDefer = false
		// The pending drain-edge deferral supersedes any live soften
		// force-flush for this peer (a timer flush into unproven audio
		// is exactly what T-HR5 forbids), and records the released
		// turn's ccid: NoteAudioDrained discharges it on the real drain
		// edge, the ONLY extra state this rule adds (no second signal).
		c.clearSoftenedFlushLocked(peerSide)
		c.pendingFlushCcid = ccid
		c.pendingFlushSide = peerSide
		c.emitLocked(side, "park_flush_deferred", reason)
	} else if softenDefer {
		c.armSoftenedFlushLocked(peerSide, reason)
	} else if stillCurrent {
		c.clearSoftenedFlushLocked(peerSide)
		// Any REAL flush path for this peer clears the pending
		// deferral by SIDE, not by ccid: a defer recorded for an
		// earlier holder turn stays stale once the park flushed here,
		// and its late drain edge would otherwise emit a phantom
		// park_flush_released + FlushHeld against whatever the peer
		// parked since (#129 regression review).
		if c.pendingFlushSide == peerSide {
			c.pendingFlushCcid = ""
			c.pendingFlushSide = ""
		}
	}
	c.emitLocked(side, releaseKind, reason)
	c.mu.Unlock()
	if !stillCurrent {
		return
	}
	c.log.Info("voice: link turn: floor released", "side", side,
		"kind", "floor_released", "reason", reason, "ccid", ccid, "seq", seq)
	if softenDefer {
		c.log.Info("voice: link turn: short backchannel flush softened (deferred to drained release or force-flush)",
			"side", peerSide, "kind", "backchannel_softened", "release_reason", reason,
			"max_defer_ms", softenMaxDefer.Milliseconds())
		return
	}
	if hardDefer {
		// #129 T-HR5: the floor released, but this release does NOT
		// prove the holder idle+drained (audio truth unproven) — the
		// peer's parked prompt stays parked and waits for the holder's
		// next drained release (or the idle edge). NO flush, NO timer.
		c.log.Info("voice: link turn: parked flush deferred (holder not idle+drained)",
			"side", peerSide, "kind", "park_flush_deferred", "release_reason", reason,
			"ccid", ccid, "seq", seq)
		return
	}
	if peerLoop != nil {
		peerLoop.FlushHeld()
	}
}

// LinkTurnRegistry maps a live call's REGISTRY TARGET (the
// deterministic "local:link-a-<suffix>" / "local:link-b-<suffix>" the
// leg records) to its coordinator + side. The pre-registration rides
// the target, NOT the ccid, because the child's setup frame can reach
// the daemon's frame router while LinkManager.Open is still executing -
// by target both sides are knowable BEFORE either leg opens (the suffix
// is minted in Open). Non-link calls (phone, plain local) never match:
// Lookup returns nil and the wiring builds a legacy uncoordinated loop.
type LinkTurnRegistry struct {
	mu       sync.Mutex
	byTarget map[string]linkedTurnSide
	log      *slog.Logger
}

type linkedTurnSide struct {
	coord *LinkTurnCoordinator
	side  string
}

// NewLinkTurnRegistry constructs the shared registry. A nil logger falls
// back to slog.Default.
func NewLinkTurnRegistry(logger *slog.Logger) *LinkTurnRegistry {
	if logger == nil {
		logger = slog.Default()
	}
	return &LinkTurnRegistry{
		byTarget: make(map[string]linkedTurnSide),
		log:      logger,
	}
}

// Register pre-binds one link side's target to its coordinator. Safe to
// call before the leg opens (that is the point). Re-registering a target
// overwrites (defensive; the registry's one-live-per-target rule makes
// collisions a stale-entry path only).
func (r *LinkTurnRegistry) Register(target, linkID, side string, coord *LinkTurnCoordinator) {
	if r == nil || target == "" || coord == nil {
		return
	}
	r.mu.Lock()
	r.byTarget[target] = linkedTurnSide{coord: coord, side: side}
	r.mu.Unlock()
}

// Lookup resolves a target to its coordinator + side (nil = no
// coordinator, the legacy construction path).
func (r *LinkTurnRegistry) Lookup(target string) (*LinkTurnCoordinator, string) {
	if r == nil || target == "" {
		return nil, ""
	}
	r.mu.Lock()
	entry, ok := r.byTarget[target]
	r.mu.Unlock()
	if !ok {
		return nil, ""
	}
	return entry.coord, entry.side
}

// Unregister drops a link's two targets, flushing both sides (a parked
// prompt must not sit on a dead coordinator). Idempotent.
func (r *LinkTurnRegistry) Unregister(targets ...string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	var coords []*LinkTurnCoordinator
	for _, t := range targets {
		if entry, ok := r.byTarget[t]; ok {
			delete(r.byTarget, t)
			seen := slices.Contains(coords, entry.coord)
			if !seen {
				coords = append(coords, entry.coord)
			}
		}
	}
	r.mu.Unlock()
	for _, c := range coords {
		c.Shutdown()
	}
}

// Shutdown marks the coordinator closed and stops every margin timer
// (link Close / unwind path). It does NOT flush parked prompts: both
// loops die moments later through the Leg.End fan-out, and each run's
// exit drops its own park with the prompt_dropped line - dispatching a
// held turn into a call the operator just closed would be a half-answer
// on a dead line.
func (c *LinkTurnCoordinator) Shutdown() {
	c.mu.Lock()
	c.closed = true
	c.holder = ""
	if c.softenTimer != nil {
		c.softenTimer.Stop()
		c.softenTimer = nil
		c.softenSide = ""
	}
	c.pendingFlushCcid = ""
	c.pendingFlushSide = ""
	for _, side := range []string{LinkSideA, LinkSideB} {
		st := c.sideLocked(side)
		c.cancelSideArmsLocked(st)
		st.busy = false
		st.floorHeld = false
		st.ccid = ""
		st.lastFinalCcid = ""
		st.reDispatched = false
	}
	c.mu.Unlock()
}

// monitorWriteDeadline bounds one tap write. A monitor client that
// stops draining must NEVER stall the bridge: the write fails at the
// deadline and the tap drops permanently (logged once).
const monitorWriteDeadline = 250 * time.Millisecond

// monitorFailThreshold disarms a tap only after this many CONSECUTIVE
// write failures - one backpressured/slow write must not silence the
// operator's monitor for the rest of the link.
const monitorFailThreshold = 8

// ErrLinkSameEmployee is the named up-front refusal when both sides name
// the same employee: the registry's one-live-call-per-employee rule
// would reject the second Open anyway, but the link checks BEFORE any
// side effect so the harness gets a clear message instead of ErrBusy.
var ErrLinkSameEmployee = errors.New("voice: voice link: employee_a and employee_b must be different employees")

// ErrLinkNotFound is returned by Close/Status for a link id this manager
// never opened (and no longer retains).
var ErrLinkNotFound = errors.New("voice: voice link: unknown link")

const (
	// linkDialTimeoutDefault bounds one pair-socket dial.
	linkDialTimeoutDefault = 5 * time.Second
	// linkRetainEndedDefault keeps a CLOSED link's entry queryable so a
	// CLI that closes then polls once more still gets the final turn
	// counts and transcripts (the calls.db row survives; the entry only
	// carries routing ids).
	linkRetainEndedDefault = 30 * time.Minute
)

// LinkLegOpener is the leg seam the manager drives. The concrete
// *LocalLeg satisfies it; tests inject a fake. (Typed-nil note per the
// repo rule: callers MUST pass a non-nil concrete - the daemon adapter
// checks w.Local != nil before constructing the manager.)
type LinkLegOpener interface {
	Open(ctx context.Context, employeeID, label string, voiceOverride ...string) (LocalCall, error)
	End(ccid, reason string) error
}

// LinkOpenOptions tunes one Open. Zero value = the pre-monitor shape
// (byte-compatible: the Open variadic keeps old callers compiling).
type LinkOpenOptions struct {
	// Monitor stands up two unix listeners (one per side) that carry a
	// NON-BLOCKING tee of each direction's PCM to the operator's
	// speakers. The listener paths derive from the pair-socket dir:
	// <dir>/<linkID>.mon-a / .mon-b. A monitor client is OPTIONAL:
	// nothing ever stalls the bridge waiting for one, and tap bytes are
	// dropped while no client is attached or after a tap write error.
	Monitor bool
}

// LinkTranscriptReader is the call-store seam for per-side turn counts.
// *CallStore satisfies it (EndedCall is read-only and reads live rows
// just as well as ended ones - the name is historical). Nil degrades
// Status to zero counts with empty transcripts (never a failure).
type LinkTranscriptReader interface {
	EndedCall(ctx context.Context, callID string) (CallRecord, []TranscriptLine, bool, error)
}

// LinkDeps carries the injected edges. All optional except Leg
// (constructor-guarded): Store is the transcript reader, Dial replaces
// the unix dialer (tests), DialTimeout/RetainEnded tune the defaults.
type LinkDeps struct {
	Leg         LinkLegOpener
	Store       LinkTranscriptReader
	Dial        func(ctx context.Context, path string) (net.Conn, error)
	DialTimeout time.Duration
	RetainEnded time.Duration
	// Turns is the half-duplex coordinator registry shared with the
	// daemon's frame router: the wiring's VoiceWiring owns the registry
	// (it is the only component that constructs talk loops, on setup)
	// and passes the SAME instance here, so a link's two talk loops
	// resolve their coordinator by registry target at construction.
	// Nil: the manager constructs its own private registry - links stay
	// half-duplex among themselves but nothing in the wiring can bind
	// loops to it (tests-only shape; production wiring always shares).
	Turns *LinkTurnRegistry
	// EventSink is the coordinator's operator-telemetry append seam
	// (C-14): every floor/park lifecycle kind the coordinator logs
	// (floor_released, floor_release_deferred, floor_watchdog,
	// margin_rearmed, backchannel_dropped, park_flush_deferred,
	// backchannel_softened) ALSO appends to the per-call event ring
	// through it, so the operator feed renders what the log carries.
	// Open installs it on the coordinator it registers; nil = zero
	// emissions, byte-identical log-only behavior (the nil-default
	// mirror rule). The sink must be pure bookkeeping — it runs under
	// the coordinator's mutex, so no I/O and no re-entry into the
	// coordinator (the daemon passes TelemetryRing.Append, which is
	// exactly that).
	EventSink func(ccid string, kind, reason string)
	// TurnMargin is the FALLBACK floor-release window the half-duplex
	// coordinator arms on a side's turn_final when the audio-drain
	// signal never fires (splice died mid-turn, no played edge from an
	// old child binary, aborted final stream). The primary release is
	// drain-driven: the local splice's ExpectFinalDrain at turn_final ->
	// the C1 played edge arms MarkFinalPlayed -> AudioDrained edge ->
	// floor after linkFloorTailPad. Zero = linkFloorFallbackDefault (12 s).
	TurnMargin time.Duration
	// BackchannelSoften arms the #130 voice.backchannel_soften toggle
	// (default false = byte-identical coordinator). When true every
	// link's coordinator softens the flush TIMING of short parked
	// backchannels at non-drained releases (tail pad 250 -> 700 ms,
	// fallback margin 12 s -> 15 s when still the defaults, short-park
	// defer) — NEVER a drop; see SetBackchannelSoften. The daemon
	// adapter passes voice.BackchannelSoftenFor(cfg, "") — the
	// resolved global toggle — only when BackchannelSoftenFor (below)
	// is nil; with a resolver set the per-side rows win and this bool
	// is unused (a link spans two employees, so the row tri-state
	// resolves per side at Open — #143).
	BackchannelSoften bool
	// BackchannelSoftenFor is the #143 per-employee resolver: called
	// once per side at Open with that side's employee id (the same
	// voice.employee_leg row > global resolution the non-link legs use,
	// voice.BackchannelSoftenFor). Nil = the global BackchannelSoften
	// bool for both sides (byte-identical pre-#143 shape). When set,
	// uniform resolutions (both sides equal — no rows, or agreeing
	// rows) take the exact global path; only DIVERGENT rows engage the
	// per-side coordinator flags (SetBackchannelSoftenSides).
	BackchannelSoftenFor func(employeeID string) bool
	// HardSerialize arms the #129 voice.hard_serialize toggle (default
	// false = byte-identical coordinator). When true the coordinator
	// hard-serializes turn-taking: fresh backchannel-class finals
	// (<= 2 real words) DROP at the child guard while the peer holds
	// the floor (T-HR6, the BackchannelGuard seam), and a DEFERRED parked
	// peer prompt waits for a proven-drained release (T-HR5 — no timer
	// force-flush; the two audio-truth-safe relief edges, holder `idle`
	// and Unbind, still apply — see the flush rule in link.go).
	// Costs conversational
	// naturalism; decision owner: operator ear-check. The daemon adapter
	// passes the resolved global toggle only when HardSerializeFor
	// (below) is nil.
	HardSerialize bool
	// HardSerializeFor is the per-employee resolver (mirrors
	// BackchannelSoftenFor exactly): called once per side at Open with
	// that side's employee id; nil = the global HardSerialize bool for
	// both sides. Uniform resolutions take the exact global
	// SetHardSerialize path; only DIVERGENT rows engage the per-side
	// coordinator flags (SetHardSerializeSides).
	HardSerializeFor func(employeeID string) bool
	Logger           *slog.Logger
}

// LinkSide is one side's live status: routing ids plus turn counts read
// through the transcript seam.
type LinkSide struct {
	CallID         string
	EmployeeID     string
	AssistantTurns int
	UserTurns      int
	Transcript     []TranscriptLine
}

// LinkStatusResult is one link's status snapshot (both sides + ended).
type LinkStatusResult struct {
	LinkID string
	Ended  bool
	A      LinkSide
	B      LinkSide
}

// linkEntry is the manager's per-link state. Conns and ctx are set once
// at Open; mu (the manager's) guards the ended flag and retention clock.
// monA/monB are the optional monitor listeners (nil when Monitor=false);
// the tapA/tapB writers read the accepted conn through each listener's
// own mutex, never the manager's.
type linkEntry struct {
	id         string
	aCall      LocalCall
	bCall      LocalCall
	aEmployee  string
	bEmployee  string
	aMic       net.Conn // A's client InPath - the bridge WRITES B's speech here
	aSpk       net.Conn // A's client OutPath - the bridge READS A's speech from here
	bMic       net.Conn
	bSpk       net.Conn
	cancel     context.CancelFunc
	pumps      sync.WaitGroup
	ended      bool
	endedAt    time.Time
	closeConns sync.Once
	monA       *monitorListener     // tee sink for the a->b direction
	monB       *monitorListener     // tee sink for the b->a direction
	turns      *LinkTurnCoordinator // half-duplex coordinator (never nil)
	aTarget    string               // registry targets the coordinator
	bTarget    string               // is registered/unregistered under
}

// tapA/tapB hand the pump the tee sink for one direction. A nil
// listener (Monitor off) yields a nil tap, which pumpStream skips
// entirely - the zero-monitor path stays the plain io.Copy it always
// was.
func (e *linkEntry) tapA() *monitorTap {
	if e.monA == nil {
		return nil
	}
	return &monitorTap{ln: e.monA}
}

func (e *linkEntry) tapB() *monitorTap {
	if e.monB == nil {
		return nil
	}
	return &monitorTap{ln: e.monB}
}

// monitorListener is one direction's monitor unix listener: a single
// accept goroutine stores exactly ONE accepted conn (set-once; a second
// client is accepted and immediately closed - the pair-socket posture
// from AudioPair, mirrored). close() is idempotent.
type monitorListener struct {
	path string
	ln   net.Listener

	mu     sync.Mutex
	conn   net.Conn // set once by the accept goroutine; nil until a client dials
	closed bool
}

func newMonitorListener(path string) (*monitorListener, error) {
	// Stale files from a crashed previous daemon must not wedge Listen
	// (NewAudioPair's defensive remove, mirrored).
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("voice: voice link: remove stale monitor socket %s: %w", path, err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("voice: voice link: listen monitor socket %s: %w", path, err)
	}
	// Owner-only: the tap carries call audio, the pair sockets' dir-mode
	// posture applies. A failed chmod is cosmetic (the dir is already
	// user-owned), not fatal - mirror AudioPair's tolerance.
	_ = os.Chmod(path, 0o600)
	ml := &monitorListener{path: path, ln: ln}
	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			// Listener closed during teardown: the expected path.
			return
		}
		ml.mu.Lock()
		if ml.closed || ml.conn != nil {
			ml.mu.Unlock()
			_ = conn.Close()
			return
		}
		ml.conn = conn
		ml.mu.Unlock()
		// A second client still needs retiring: after the first is
		// stored, keep accepting ONLY to close extras fast (no backlog
		// of half-open monitor conns).
		for {
			extra, err := ln.Accept()
			if err != nil {
				return
			}
			_ = extra.Close()
		}
	}()
	return ml, nil
}

// current returns the accepted conn (nil when no client has dialed).
func (ml *monitorListener) current() net.Conn {
	ml.mu.Lock()
	defer ml.mu.Unlock()
	return ml.conn
}

// close tears down the listener + accepted conn and removes the socket
// file. Idempotent; safe concurrently with the accept goroutine.
func (ml *monitorListener) close() {
	ml.mu.Lock()
	if ml.closed {
		ml.mu.Unlock()
		return
	}
	ml.closed = true
	conn := ml.conn
	ml.conn = nil
	ln := ml.ln
	ml.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	if conn != nil {
		_ = conn.Close()
	}
	_ = os.Remove(ml.path)
}

// monitorTap is pumpStream's tee destination for one direction. It is
// NOT an io.Writer with normal semantics: a Write NEVER returns an error
// the pump should act on (the bridge must not stall or die over monitor
// audio). Instead it resolves the accepted conn per write, bounds every
// write with monitorWriteDeadline, and on ANY failure (no conn yet,
// deadline, socket error) marks itself dead - later Writes become
// no-ops, and the drop is logged once by pumpStream's observer. Bytes
// written before a client dials are simply gone (the monitor is a live
// tap, not a recorder - the bytes-may-drop contract).
type monitorTap struct {
	ln    *monitorListener
	dead  atomic.Bool
	fails atomic.Uint32 // consecutive write failures (reset on success)
}

func (t *monitorTap) Write(p []byte) (int, error) {
	if t == nil || t.dead.Load() {
		return len(p), nil
	}
	conn := t.ln.current()
	if conn == nil {
		// No monitor client yet: drop silently (attaching is
		// on-demand; this is not an error state).
		return len(p), nil
	}
	_ = conn.SetWriteDeadline(time.Now().Add(monitorWriteDeadline))
	n, err := conn.Write(p)
	if err != nil {
		// Stale/unread/backpressured monitor conn: drop THIS batch and
		// disarm only after a run of failures (the monitor client may
		// reschedule and catch up - one slow write must not silence the
		// rest of the link; a permanently dead socket keeps failing and
		// disarms via the threshold, logged once by the pump).
		if t.fails.Add(1) >= monitorFailThreshold {
			t.dead.Store(true)
		}
		return n, err
	}
	t.fails.Store(0)
	return n, nil
}

// Link is one live link handle: both ccids plus Close/Status sugar.
// MonitorAPath/MonitorBPath name the monitor tee sockets when
// LinkOpenOptions.Monitor was set ("" otherwise); a CLI monitor client
// dials them like any pair socket. The a->b direction (A's speech into
// B's mic) rides MonitorAPath; b->a rides MonitorBPath.
type Link struct {
	ID           string
	ACCID        string
	BCCID        string
	AEmployee    string
	BEmployee    string
	MonitorAPath string
	MonitorBPath string

	mgr *LinkManager
}

// Close tears the link down (idempotent; a second Close is nil).
func (l *Link) Close(reason string) error { return l.mgr.Close(l.ID, reason) }

// Status snapshots both sides' turn counts + transcripts.
func (l *Link) Status(ctx context.Context) (LinkStatusResult, error) {
	return l.mgr.Status(ctx, l.ID)
}

// LinkManager owns the bridge. All mutable state is mutex-guarded; deps
// are immutable after construction.
type LinkManager struct {
	deps        LinkDeps
	log         *slog.Logger
	dialTimeout time.Duration
	retain      time.Duration
	turns       *LinkTurnRegistry
	turnMargin  time.Duration

	mu    sync.Mutex
	links map[string]*linkEntry
}

// NewLinkManager constructs the manager. A nil leg is a construction
// failure (the bridge is meaningless without it); every other zero
// field takes its default.
func NewLinkManager(deps LinkDeps) (*LinkManager, error) {
	if deps.Leg == nil {
		return nil, errors.New("voice: voice link: local leg is required")
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	m := &LinkManager{
		deps:        deps,
		log:         deps.Logger,
		dialTimeout: deps.DialTimeout,
		retain:      deps.RetainEnded,
		turns:       deps.Turns,
		turnMargin:  deps.TurnMargin,
		links:       make(map[string]*linkEntry),
	}
	if m.turns == nil {
		// Private registry: links are half-duplex among themselves but
		// nothing outside the manager can resolve their coordinators
		// (tests; production wiring always shares VoiceWiring's).
		m.turns = NewLinkTurnRegistry(deps.Logger)
	}
	if m.turnMargin <= 0 {
		m.turnMargin = linkFloorFallbackDefault
	}
	if m.dialTimeout <= 0 {
		m.dialTimeout = linkDialTimeoutDefault
	}
	if m.retain <= 0 {
		m.retain = linkRetainEndedDefault
	}
	if m.deps.Dial == nil {
		m.deps.Dial = m.dialUnix
	}
	return m, nil
}

// dialUnix is the default dialer: exactly the CLI's
// net.Dial("unix", path) pattern, ctx-bounded.
func (m *LinkManager) dialUnix(ctx context.Context, path string) (net.Conn, error) {
	d := net.Dialer{Timeout: m.dialTimeout}
	dialCtx, cancel := context.WithTimeout(ctx, m.dialTimeout)
	defer cancel()
	conn, err := d.DialContext(dialCtx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("dial pair socket %s: %w", path, err)
	}
	return conn, nil
}

// Open cross-connects two local-leg calls. Refusal order (zero side
// effects before each): empty ids -> same employee. Every later failure
// unwinds fully (dialed conns closed, opened legs ended) so a partial
// link never leaks a live call.
//
// opts (variadic; first entry only) carries LinkOpenOptions. With
// Monitor=true the bridge additionally stands up two unix listeners in
// the pair-socket dir and tees each pump direction's PCM into them
// (see monitorTap below). The variadic keeps every pre-monitor caller
// byte-compatible.
func (m *LinkManager) Open(ctx context.Context, employeeA, employeeB string, opts ...LinkOpenOptions) (*Link, error) {
	var option LinkOpenOptions
	if len(opts) > 0 {
		option = opts[0]
	}
	if employeeA == "" || employeeB == "" {
		return nil, fmt.Errorf("%w: both employee ids are required", ErrNoEmployee)
	}
	if employeeA == employeeB {
		return nil, ErrLinkSameEmployee
	}

	linkID := id.Generate("link-")
	// Label suffix keeps two concurrent links from colliding on the
	// registry's one-live-per-TARGET rule while preserving the distinct
	// "link-a"/"link-b" shapes the leaf doc pins.
	suffix := linkID[len("link-"):]

	// Half-duplex coordinator (turn-taking leaf): registered under the
	// deterministic registry targets BEFORE either leg opens - the
	// child's setup frame can reach the daemon's frame router while Open
	// is still executing, and by target both sides are knowable now. The
	// wiring's routeFrame binds each constructed talk loop to its side
	// through this registry (shared instance via LinkDeps.Turns).
	aTarget := "local:link-a-" + suffix
	bTarget := "local:link-b-" + suffix
	coord := NewLinkTurnCoordinator(linkID, m.turnMargin, m.log)
	// Operator telemetry (C-14): install the ring append seam BEFORE
	// registering, so the very first edge a bound loop can publish is
	// already ringed. Nil sink = log-only (the pre-existing shape).
	coord.SetEventSink(m.deps.EventSink)
	// Backchannel soften (#130/#143): apply the toggle before
	// registering so the very first edges ride the soft pad/margin/flush
	// rule. With the per-employee resolver (#143) each side's row
	// (voice.employee_leg backchannel_soften > global) resolves against
	// that side's employee id; uniform resolutions (including a nil
	// resolver or no rows) take the exact global SetBackchannelSoften
	// path — byte-identical. Only divergent rows engage the per-side
	// coordinator flags. Default false = today's coordinator.
	if m.deps.BackchannelSoftenFor != nil {
		softenA := m.deps.BackchannelSoftenFor(employeeA)
		softenB := m.deps.BackchannelSoftenFor(employeeB)
		coord.SetBackchannelSoftenSides(softenA, softenB)
	} else {
		coord.SetBackchannelSoften(m.deps.BackchannelSoften)
	}
	// Hard serialization (#129): same arm-before-register + per-side
	// resolution shape as soften above. Default false = the coordinator
	// is byte-identical to today (every #129 branch gates on the flags).
	if m.deps.HardSerializeFor != nil {
		hardA := m.deps.HardSerializeFor(employeeA)
		hardB := m.deps.HardSerializeFor(employeeB)
		coord.SetHardSerializeSides(hardA, hardB)
	} else {
		coord.SetHardSerialize(m.deps.HardSerialize)
	}
	m.turns.Register(aTarget, linkID, LinkSideA, coord)
	m.turns.Register(bTarget, linkID, LinkSideB, coord)

	aCall, err := m.deps.Leg.Open(ctx, employeeA, "link-a-"+suffix)
	if err != nil {
		m.turns.Unregister(aTarget, bTarget)
		return nil, fmt.Errorf("voice: voice link: open side a (%s): %w", employeeA, err)
	}
	bCall, err := m.deps.Leg.Open(ctx, employeeB, "link-b-"+suffix)
	if err != nil {
		// Unwind the first leg: End is idempotent, the release fan-out
		// does the rest. The unwind error never masks the refusal.
		m.turns.Unregister(aTarget, bTarget)
		if endErr := m.deps.Leg.End(aCall.CallID, "link: side b open failed"); endErr != nil {
			m.log.Debug("voice: link unwind: end side a", "ccid", aCall.CallID, "err", endErr)
		}
		return nil, fmt.Errorf("voice: voice link: open side b (%s): %w", employeeB, err)
	}

	// Monitor listeners BEFORE dialing (the pair dir comes from the
	// opened legs; both legs share SocketDir so either OutPath works).
	// A sun_path overflow refuses here with ZERO side effects beyond the
	// two legs, which the shared unwind below ends.
	var monA, monB *monitorListener
	var monAPath, monBPath string
	if option.Monitor {
		dir := filepath.Dir(aCall.OutPath)
		monAPath = filepath.Join(dir, linkID+".mon-a")
		monBPath = filepath.Join(dir, linkID+".mon-b")
		if len(monAPath) > maxMonitorSocketPathLen || len(monBPath) > maxMonitorSocketPathLen {
			m.turns.Unregister(aTarget, bTarget)
			m.unwindBoth(aCall, bCall, "link: monitor path too long")
			return nil, fmt.Errorf("%w: %s", ErrLinkMonitorPathTooLong, monAPath)
		}
		var lerr error
		monA, lerr = newMonitorListener(monAPath)
		if lerr != nil {
			m.turns.Unregister(aTarget, bTarget)
			m.unwindBoth(aCall, bCall, "link: monitor listen failed")
			return nil, fmt.Errorf("voice: voice link: %w", lerr)
		}
		monB, lerr = newMonitorListener(monBPath)
		if lerr != nil {
			monA.close()
			m.turns.Unregister(aTarget, bTarget)
			m.unwindBoth(aCall, bCall, "link: monitor listen failed")
			return nil, fmt.Errorf("voice: voice link: %w", lerr)
		}
	}

	conns, derr := m.dialAll(ctx, aCall, bCall)
	if derr != nil {
		m.turns.Unregister(aTarget, bTarget)
		m.closeConns(conns)
		if monA != nil {
			monA.close()
		}
		if monB != nil {
			monB.close()
		}
		m.unwindBoth(aCall, bCall, "link: dial failed")
		return nil, fmt.Errorf("voice: voice link: %w", derr)
	}

	pumpCtx, pumpCancel := context.WithCancel(context.Background())
	// Mic silence seed (turn-taking leaf): with B's greeting suppressed,
	// A's mic would receive NOTHING until B's first LLM reply is spoken
	// - and the local splice's JoinTimeout (first client byte, 10 s)
	// used to be satisfied by the OTHER side's greeting crossing the
	// bridge (link.go header note). A short exact-chunk run of zero PCM
	// into each mic joins both legs deterministically at dial time.
	// Safe by the local-leg contract: full 640 B chunks never tear the
	// splice's chunk framing (written BEFORE the pumps start, so nothing
	// interleaves), zero energy never trips the RMS barge-in window or
	// its echo guard, and a non-speech ([BLANK_AUDIO]) STT final from
	// silence never dispatches a turn (C11 nonSpeechTranscript guard).
	seedMic := make([]byte, linkSilenceSeedChunks*640)
	for _, mic := range []net.Conn{conns[0], conns[2]} {
		if _, serr := mic.Write(seedMic); serr != nil {
			m.log.Debug("voice: link mic silence seed write", "err", serr)
		}
	}
	entry := &linkEntry{
		id:        linkID,
		aCall:     aCall,
		bCall:     bCall,
		aEmployee: employeeA,
		bEmployee: employeeB,
		aMic:      conns[0],
		aSpk:      conns[1],
		bMic:      conns[2],
		bSpk:      conns[3],
		cancel:    pumpCancel,
		monA:      monA,
		monB:      monB,
		turns:     coord,
		aTarget:   aTarget,
		bTarget:   bTarget,
	}
	// CROSS-connect, byte-exact: A's speaker -> B's mic, B's speaker ->
	// A's mic. io.Copy is the whole contract (no re-chunking: the daemon
	// already paces each leg's outbound at one 640 B chunk per 20 ms).
	// The monitor tap (nil when Monitor=false) copies every byte the
	// pump moves, non-blocking: a slow or absent monitor client only
	// ever loses tap bytes, never bridge bytes.
	entry.pumps.Add(2)
	go func() {
		defer entry.pumps.Done()
		m.pumpStream(pumpCtx, entry.aSpk, entry.bMic, linkID, "a->b", entry.tapA())
	}()
	go func() {
		defer entry.pumps.Done()
		m.pumpStream(pumpCtx, entry.bSpk, entry.aMic, linkID, "b->a", entry.tapB())
	}()

	m.mu.Lock()
	m.sweepEndedLocked()
	m.links[linkID] = entry
	m.mu.Unlock()

	m.log.Info("voice: link open", "link_id", linkID,
		"a_ccid", aCall.CallID, "b_ccid", bCall.CallID,
		"a_employee", employeeA, "b_employee", employeeB,
		"monitor", option.Monitor)
	return &Link{
		ID:           linkID,
		ACCID:        aCall.CallID,
		BCCID:        bCall.CallID,
		AEmployee:    employeeA,
		BEmployee:    employeeB,
		MonitorAPath: monAPath,
		MonitorBPath: monBPath,
		mgr:          m,
	}, nil
}

// unwindBoth ends both legs with the same reason (each End is
// idempotent; a failure on one never masks the other - debug-logged).
func (m *LinkManager) unwindBoth(aCall, bCall LocalCall, reason string) {
	if endErr := m.deps.Leg.End(aCall.CallID, reason); endErr != nil {
		m.log.Debug("voice: link unwind: end side a", "ccid", aCall.CallID, "err", endErr)
	}
	if endErr := m.deps.Leg.End(bCall.CallID, reason); endErr != nil {
		m.log.Debug("voice: link unwind: end side b", "ccid", bCall.CallID, "err", endErr)
	}
}

// dialAll dials the four client pair sockets in a fixed order:
// [A.mic, A.speaker, B.mic, B.speaker]. A failure mid-way closes
// whatever already dialed and surfaces the named dial error.
func (m *LinkManager) dialAll(ctx context.Context, aCall, bCall LocalCall) ([4]net.Conn, error) {
	paths := [4]string{aCall.InPath, aCall.OutPath, bCall.InPath, bCall.OutPath}
	sideNames := [4]string{"a.mic", "a.speaker", "b.mic", "b.speaker"}
	var conns [4]net.Conn
	for i, p := range paths {
		conn, err := m.deps.Dial(ctx, p)
		if err != nil {
			for j := range i {
				if conns[j] != nil {
					_ = conns[j].Close()
				}
			}
			return conns, fmt.Errorf("dial side %s (%s): %w", sideNames[i], p, err) //nolint:gosec // G602: i indexes the fixed [4] paths array via range — always in bounds
		}
		conns[i] = conn //nolint:gosec // G602: i indexes the fixed [4] paths array via range — always in bounds
	}
	return conns, nil
}

func (m *LinkManager) closeConns(conns [4]net.Conn) {
	for _, c := range conns {
		if c != nil {
			_ = c.Close()
		}
	}
}

// pumpStream copies src -> dst until EOF, a socket error (the leg ended:
// the pair Close breaks the copy - the expected teardown path, logged at
// debug only), or ctx cancel (which closes both conns to unblock the
// copy, never holding a lock across that I/O).
//
// Telemetry (link-72a04aebac963cdb post-mortem: a half-dead splice was
// only inferable from a +0 ms cadence summary): every pump logs its
// FIRST byte at INFO (the moment a direction demonstrably carries PCM)
// and its end with the total bytes copied, so the next live link run
// self-explains which direction died and when.
//
// tee (optional, nil = no monitor) is the monitor tap: every byte read
// from src is copied into it through a separate writer goroutine fed by
// a capacity-1 channel (latest-batch-wins when the tap lags), so a
// stalled monitor client can never slow or stall the io.Copy - the
// bridge's byte-exact contract is untouched by the tap. A tap write
// error marks the tap dead (drop for the rest of the link, logged
// once). Monitor bytes NEVER gate link correctness.
func (m *LinkManager) pumpStream(ctx context.Context, src, dst net.Conn, linkID, direction string, tee *monitorTap) {
	var bytes atomic.Uint64
	var firstOnce sync.Once
	started := time.Now()
	cs := &countingSrc{src: src, n: &bytes, onFirst: func() {
		firstOnce.Do(func() {
			m.log.Info("voice: link pump first byte", "link_id", linkID,
				"dir", direction, "after_ms", time.Since(started).Milliseconds())
		})
	}}

	var (
		teeDone  chan struct{}
		teeBatch chan []byte
		teeStop  chan struct{}
		teeDrop  atomic.Uint64
	)
	if tee != nil {
		teeBatch = make(chan []byte, 1)
		teeDone = make(chan struct{})
		teeStop = make(chan struct{})
		cs.onTee = func(p []byte) {
			// Copy first: the buffer belongs to io.Copy's read loop and
			// is reused on the next read.
			cp := make([]byte, len(p))
			copy(cp, p)
			select {
			case teeBatch <- cp:
			default:
				// Tap writer is behind: drop THIS batch (live-tap
				// semantics, never block the bridge).
				teeDrop.Add(1)
			}
		}
		go func() {
			defer close(teeDone)
			for {
				select {
				case batch := <-teeBatch:
					if _, err := tee.Write(batch); err != nil {
						// First (and only) tap socket death: log once,
						// the tap self-disarms to drops afterwards.
						m.log.Info("voice: link monitor tap dropped", "link_id", linkID,
							"dir", direction, "err", err)
					}
				case <-teeStop:
					// Pump finished (EOF, socket error, or teardown):
					// drain whatever already queued best-effort - each
					// tap Write is deadline-bounded, so this never
					// hangs the pump's exit.
					for {
						select {
						case batch := <-teeBatch:
							_, _ = tee.Write(batch)
						default:
							return
						}
					}
				}
			}
		}()
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := io.Copy(dst, cs)
		copied := bytes.Load()
		if teeDrop.Load() > 0 {
			m.log.Debug("voice: link monitor tap drops", "link_id", linkID,
				"dir", direction, "drops", teeDrop.Load())
		}
		if err != nil && ctx.Err() == nil {
			// A real mid-stream break while the link is supposed to be
			// live. Copy stops either way; the legs stay up (their own
			// reapers bound the wreckage) but this is loud enough to
			// catch in a harness run.
			m.log.Warn("voice: link pump ended with error", "link_id", linkID, "dir", direction,
				"bytes", copied, "err", err)
		} else {
			m.log.Info("voice: link pump ended", "link_id", linkID, "dir", direction, "bytes", copied)
		}
	}()
	select {
	case <-done:
	case <-ctx.Done():
		_ = src.Close()
		_ = dst.Close()
		<-done
	}
	if teeStop != nil {
		// Pump is finished: stop the tap writer (it drains the last
		// queued batch), then join it before returning.
		close(teeStop)
		<-teeDone
	}
	_ = started
}

// countingSrc is an io.Reader wrapper that counts bytes and fires onFirst
// the first time it hands out a non-empty read. onTee (optional) mirrors
// every non-empty read to the monitor tap.
type countingSrc struct {
	src     io.Reader
	n       *atomic.Uint64
	onFirst func()
	onTee   func([]byte)
}

func (c *countingSrc) Read(p []byte) (int, error) {
	n, err := c.src.Read(p)
	if n > 0 {
		c.n.Add(uint64(n))
		c.onFirst()
		if c.onTee != nil {
			c.onTee(p[:n])
		}
	}
	return n, err
}

// Close ends both calls and kills the pumps. Idempotent (a second Close
// is nil); an unknown link id is ErrLinkNotFound. The entry stays
// retained (queryable via Status) for RetainEnded.
func (m *LinkManager) Close(linkID, reason string) error {
	m.mu.Lock()
	entry := m.links[linkID]
	if entry == nil {
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrLinkNotFound, linkID)
	}
	if entry.ended {
		m.mu.Unlock()
		return nil
	}
	entry.ended = true
	entry.endedAt = time.Now()
	aCCID, bCCID := entry.aCall.CallID, entry.bCall.CallID
	m.mu.Unlock()

	// Half-duplex coordinator teardown: drop the registry entries (a
	// stale target must never bind a FUTURE call) and release/stop any
	// parked prompt + margin timer. The talk loops themselves end via
	// the Leg.End fan-out below (loop ctx cancel -> Run exit drops any
	// park with the prompt_dropped line).
	m.turns.Unregister(entry.aTarget, entry.bTarget)
	if entry.turns != nil {
		entry.turns.Unbind(LinkSideA)
		entry.turns.Unbind(LinkSideB)
	}

	// Teardown OUTSIDE the lock (repo rule: no I/O under mutex). Order
	// mirrors a client hangup: kill the pumps + conns first so nothing
	// writes into a closing pair, then End the legs (idempotent; the
	// FailOutcome fan-out owns registry/binding/childproc release). The
	// monitor listeners + tapped conns go last: closing them while a
	// pump still drains its tee channel only drops bytes (the tap is
	// non-gating by contract).
	entry.cancel()
	entry.closeConns.Do(func() {
		m.closeConns([4]net.Conn{entry.aMic, entry.aSpk, entry.bMic, entry.bSpk})
		if entry.monA != nil {
			entry.monA.close()
		}
		if entry.monB != nil {
			entry.monB.close()
		}
	})
	if err := m.deps.Leg.End(aCCID, reason); err != nil {
		m.log.Debug("voice: link close: end side a", "ccid", aCCID, "err", err)
	}
	if err := m.deps.Leg.End(bCCID, reason); err != nil {
		m.log.Debug("voice: link close: end side b", "ccid", bCCID, "err", err)
	}
	m.log.Info("voice: link closed", "link_id", linkID, "a_ccid", aCCID, "b_ccid", bCCID, "reason", reason)
	return nil
}

// Status snapshots both sides. Works after Close for the retention
// window (transcripts ride the calls.db row, which outlives the entry);
// an unknown/expired link is ErrLinkNotFound.
func (m *LinkManager) Status(ctx context.Context, linkID string) (LinkStatusResult, error) {
	m.mu.Lock()
	entry := m.links[linkID]
	if entry == nil {
		m.mu.Unlock()
		return LinkStatusResult{}, fmt.Errorf("%w: %s", ErrLinkNotFound, linkID)
	}
	aCCID, bCCID := entry.aCall.CallID, entry.bCall.CallID
	aEmp, bEmp := entry.aEmployee, entry.bEmployee
	ended := entry.ended
	m.mu.Unlock()

	res := LinkStatusResult{LinkID: linkID, Ended: ended}
	res.A = m.sideStatus(ctx, aCCID, aEmp)
	res.B = m.sideStatus(ctx, bCCID, bEmp)
	return res, nil
}

// sideStatus reads one call's transcript through the store seam. A nil
// or failing seam degrades to zero counts (a status poll must never
// abort a harness run mid-link).
func (m *LinkManager) sideStatus(ctx context.Context, ccid, employee string) LinkSide {
	side := LinkSide{CallID: ccid, EmployeeID: employee}
	if m.deps.Store == nil {
		return side
	}
	_, lines, _, err := m.deps.Store.EndedCall(ctx, ccid)
	if err != nil {
		m.log.Debug("voice: link status: transcript read", "ccid", ccid, "err", err)
		return side
	}
	for _, l := range lines {
		switch l.Role {
		case "assistant":
			side.AssistantTurns++
		case "user":
			side.UserTurns++
		}
	}
	side.Transcript = lines
	return side
}

// sweepEndedLocked drops closed entries past the retention window.
// Called under m.mu from Open (cheap: the map is tiny); callers must
// hold the mutex.
func (m *LinkManager) sweepEndedLocked() {
	cutoff := time.Now().Add(-m.retain)
	for id, entry := range m.links {
		if entry.ended && entry.endedAt.Before(cutoff) {
			delete(m.links, id)
		}
	}
}

// LiveLinks snapshots the currently-open (not yet closed) links for
// observability (voice.link status from the CLI's side).
func (m *LinkManager) LiveLinks() []Link {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Link, 0, len(m.links))
	for _, entry := range m.links {
		if entry.ended {
			continue
		}
		out = append(out, Link{
			ID:        entry.id,
			ACCID:     entry.aCall.CallID,
			BCCID:     entry.bCall.CallID,
			AEmployee: entry.aEmployee,
			BEmployee: entry.bEmployee,
			mgr:       m,
		})
		if entry.monA != nil {
			out[len(out)-1].MonitorAPath = entry.monA.path
		}
		if entry.monB != nil {
			out[len(out)-1].MonitorBPath = entry.monB.path
		}
	}
	return out
}
