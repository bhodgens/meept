package daemon

// Voice wiring (leaf 14): constructs the whole-daemon voice stack when
// [voice].enabled=true and wires it onto Components. The voice block in
// components.go calls WireVoice once every dependency it captures exists
// (msgBus, session store, agent loop manager, template loop, employee
// manager, effects ledger, tool registry); pointer-capture order is
// checked at the call site (repo defect class).
//
// Structure:
//   - ResolveVoiceSecrets: Broker.Value("telnyx_api_key") -> telnyx client
//     (in-process only; allowlisted in scripts/audit-secrets-value-callers.py).
//   - Talk loops: per-call goroutine (internal/voice.TalkLoop) consuming
//     final prompts -> binding RunTurn -> pipelined supervisor -> say.
//   - Release-hook fan-out: registry Release + binding OnCallEnd +
//     childproc NoteCallEnd on EVERY terminal outcome.
//   - SpliceRunner closure for the HTTP media route (leaf 06 RunSplice
//     with the per-call AudioPair).
//   - voice_call tool registration via the toolprov provider seam.
//   - Shutdown: child stopped before stores closed (Stop order).
//
// internal/daemon imports both internal/voice and internal/comm/http, so
// this is the one file allowed to bridge the cycle the leaf-10 NOTE
// describes (voice -> activity -> employee -> bot -> comm/http).

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/activity"
	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/auditlog"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/callerid"
	commhttp "github.com/bhodgens/meept/internal/comm/http"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/contact"
	"github.com/bhodgens/meept/internal/ledger"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/rpc"
	"github.com/bhodgens/meept/internal/secrets"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/sms"
	"github.com/bhodgens/meept/internal/tools/builtin"
	"github.com/bhodgens/meept/internal/voice"
	"github.com/bhodgens/meept/internal/voice/opening"
	"github.com/bhodgens/meept/internal/voice/telnyx"
	"github.com/bhodgens/meept/internal/voiceframe"
	"github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/security"
)

// VoiceWiring is the constructed voice stack carried on Components. Every
// field is nil when the voice block is disabled.
type VoiceWiring struct {
	// Manager drives the call lifecycle (C5).
	Manager *voice.Manager
	// Registry tracks live calls (C8).
	Registry voice.Registry
	// Dialer places outbound calls (C9).
	Dialer *voice.Dialer
	// releaseWg joins the off-webhook release-hook goroutines (A4-2)
	// before Stop closes the stores they read/write (the D2 no-stranded-
	// rows contract survives the async hop: Stop waits, callers who need
	// the ended row poll their own deadline).
	releaseWg sync.WaitGroup
	// Binding is the employee phone binding (leaf 12).
	Binding *voice.Binding
	// ChildProc manages the meept-voice child (leaf 13).
	ChildProc *voice.ChildProc
	// TextServer is the C1 socket listener.
	TextServer *voice.TextServer
	// Routes serves the two Telnyx HTTP endpoints (leaf 10).
	Routes *commhttp.VoiceRoutes
	// Employee holds the goal hold seam + call store (leaf 12 wiring).
	Employee *VoiceEmployeeWiring
	// SupervisorClient is the DEDICATED voice-supervisor chatter client
	// resolved at wire time when voice.supervisor_model is set (R2-2,
	// bughunt 2026-12-04 regression review). Nil when unset/unresolved
	// (the gate falls back to the classifier chatter, which the drain
	// already covers). drainLLMUsageStores includes it so an in-flight
	// supervisor-verdict llm_calls row cannot be dropped at shutdown.
	SupervisorClient *llm.Client
	// Local is the local voice leg (leaf 07). Nil when
	// voice.local.enabled is false - leaf 08's RPC refuses opens on nil
	// with the disabled-leg error.
	Local *voice.LocalLeg
	// Messaging is the Telnyx SMS webhook routes (leaf 12). Nil when
	// voice.messaging.enabled is false (the route stays unserved).
	Messaging *commhttp.MessagingRoutes

	// Signal is the armed Signal voice leg + its sidecar supervisor
	// (contact-channels leaf 11a T6). Nil when [signal].enabled is
	// false (clean disabled boot) OR the sidecar failed to arm (the
	// degrade posture: Signal call paths stay refused, boot proceeds).
	Signal *WireSignalLegResult

	// Contact is the employee contact chain (leaf 02). Nil when the
	// chain could not assemble (store failure) - the contact tool stays
	// unregistered and the feature stays refused (opt-in posture).
	Contact *ContactChainWiring

	// outcomes collects terminal call outcomes for the contact voice
	// attempts (leaf 02 T2): fed from the release hook (section 8).
	outcomes *voice.OutcomeRegistry

	// auditStore is the canonical audit chain (leaf 02's chain sinks).
	auditStore *auditlog.Store

	// supervisor is the C6 gate shared by all talk loops.
	supervisor voice.Supervisor

	// tel is the resolved telnyx seam (shared by manager + dialer +
	// hangup paths). The narrow CallController interface (not the
	// concrete client) keeps the wiring testable with a fake seam.
	tel telnyx.CallController

	// telClient is the CONCRETE client behind tel (leaf 02): the reaper's
	// standalone CallStatusChecker is satisfied by *telnyx.Client, which
	// the narrow controller interface does not carry. nil in test wirings
	// (a fake controller has no status authority; RunReaper's nil-Status
	// guard then keeps the reaper a logged no-op — exactly the
	// TestReaperWithoutCheckerDoesNothing contract).
	telClient *telnyx.Client

	// loops maps call_control_id -> live talk loop so the C1 frame
	// handler routes frames and teardown cancels the right goroutine.
	// loopCancels (same lock) holds the per-call context cancel armed at
	// loop setup (audit H4): releaseCall cancels it so a released call's
	// talk loop exits promptly instead of self-reaping after silence
	// timers.
	loopsMu     sync.Mutex
	loops       map[string]*voice.TalkLoop
	loopCancels map[string]context.CancelFunc

	// linkTurns is the half-duplex coordinator registry shared with the
	// LinkManager (voice_link_rpc.go passes it into LinkDeps.Turns): the
	// link's two legs pre-register by registry target BEFORE their leg
	// opens, so routeFrame resolves each setup'd link call to its
	// coordinator and constructs a turn-locked talk loop. Plain
	// (phone/local) calls never match a target and keep the legacy
	// uncoordinated construction byte-for-byte.
	linkTurns *voice.LinkTurnRegistry

	// callEvents is the operator-telemetry ring shared by every talk loop
	// (routeFrame arms TalkDeps.OnEvent from it) and read back over
	// voice.local.events (voice_local_rpc.go adapts it onto the seam).
	// Best-effort observability: append-only under its own mutex, FIFO
	// evicted per call id, NEVER consulted on any call-path decision.
	callEvents *voice.TelemetryRing

	// callTimingOverrides holds the per-call timing overrides set by
	// `meept voice local --turn-confirm-ms/--smart-turn-mode/
	// --deepgram-endpoint-ms`, keyed by employee id (unique per live
	// call). Registered before leg.Open (the setup/keys race), applied
	// in sendKeysFrame AFTER config resolution, deleted on refusal and
	// on release. Mutex-guarded; no entry = byte-identical behavior.
	callTimingOverrides timingOverridesByEmployee

	// bus publishes voice.call.ended (typed topic); nil drops events.
	bus *bus.MessageBus

	// broker resolves the cloud STT/TTS keys at emission time (leaf 03,
	// C4). In-process Broker.Value consumers only - never a child env,
	// command line, or bus payload. nil degrades keys emission to empty
	// keys with a loud WARN (keys are still sent: the child factory fails
	// that call, the child and other calls stay up).
	broker *secrets.Broker

	// omniModelRef resolves the per-call omni MODEL ref for the C-O2
	// selectors (voice-omni-leg leaf 01/02 seam; leaf 04/02 replaces the
	// default with the real config source). Empty string = no omni leg =
	// cascade (byte-identity golden default). Test seam: injectable so
	// the posture gate arms the fixture registry without a config file.
	omniModelRef func(ccid, employeeID string) string

	// omniProvidersConfig supplies the provider registry resolveOmniLeg
	// consults. nil falls back to llm.LoadProvidersConfigDefault (the
	// text lane's bundled-config lookup). Test seam: injectable.
	omniProvidersConfig func() *llm.ProvidersConfig

	// omniSensitiveScanner is the R4 turn-text detector resolveOmniLeg
	// consults (the SAME detector class the text lane's postureFilter
	// uses). nil falls back to a fresh security.NewSecretScanner. Test
	// seam: injectable double.
	omniSensitiveScanner interface {
		Scan(text string) []string
	}

	// omniClassifyClient is the C-O7 auto-router classifier lane: a
	// client over the EXISTING classifier alias (schema.go:3012),
	// resolved by components.go through the same auxiliary-client
	// factory the supervisor chatter uses. Nil = no classifier lane =
	// the loop's nil-Classify fail-open (auto behaves as NATIVE).
	omniClassifyClient *llm.Client

	// omniTools is the daemon tool registry behind the hosted
	// tool_call route (handoff iv): the template loop's registry, the
	// SAME set the per-session voice clones draw from. nil (hand-built
	// test wirings) disables the real tool lane — the loop keeps its
	// echo-ack behavior.
	omniTools agent.ToolRegistry

	// omniEmployeeDef resolves the bound employee's definition for the
	// H13 tools-declaration producer: resolveOmniLeg filters the
	// omniTools registry through the employee's constitution
	// (employeeVisibleTools — the SAME allowlist the text lane
	// enforces) and stamps omni_tools onto the admitted leg. nil
	// (hand-built test wirings, definition store unavailable) = no
	// declarations (the leg runs toolless; SEC: never declare a set
	// that was not constitution-filtered). Injectable, mirroring the
	// omniModelRef seam shape.
	omniEmployeeDef EmployeeDefinitionResolver

	// stopCtx/stopCancel bound the text server lifetime (set at Start).
	// They are also the lifetime ctx every inbound prewarm lane binds
	// (bughunt 2026-11-30 MED-3, via prewarmLifetimeCtx): a wiring
	// teardown cancels in-flight renders instead of letting them drain
	// against a dead socket.
	stopCtx    context.Context
	stopCancel context.CancelFunc
	// textSocketPath is the C1 socket path (kept for the Start readiness
	// probe and Stop cleanup).
	textSocketPath string

	// displayLookup is the contact-display boundary resolver seam
	// (contact-display tree leaf 01): resolveDisplay keys caller numbers
	// through it. Wired at construction (leaf 02) from
	// WireVoiceDeps.ContactDisplayStore via the sqliteDisplayLookup
	// adapter; nil (no contact store, or store open failed) keeps the
	// unknown-caller path — the resolver is nil-safe and never panics.
	// The caller-authz tree (O5) will satisfy the seam structurally with
	// the store's own LookupByPhone and retire the adapter.
	displayLookup CallerDisplayLookup

	// displayStore is the contacts.db handle behind displayLookup (leaf
	// 02). Owned (opened at the components.go voice block, closed at
	// Stop). nil when unwired.
	displayStore *contact.SQLiteStore

	// reaperCancel stops the dead-air reaper goroutine at shutdown (leaf
	// 02, T4). nil when the reaper never started (phone leg disabled, or
	// a negative config knob = explicitly off).
	reaperCancel context.CancelFunc

	// cfg + logger are construction-time values.
	cfg    config.VoiceConfig
	logger *slog.Logger

	// dailyCounter is the shared, durable per-day outbound-egress counter
	// (issue #165 follow-up). Constructed once in WireVoice from the
	// voice state dir and handed to BOTH the dialer and the telnyx SMS
	// client in BuildContactChain, so dials and sends share one restart-
	// safe file but keep distinct (kind, scope) keys. Nil when no cap is
	// configured (then neither path touches the file).
	dailyCounter *voice.DailyCounter

	// caller is the inbound caller-authz resolver slot (caller-authz
	// leaf 02). Nil resolver reads fail-soft to Info{Number} at the
	// answer site; components.go arms it with the contact-store resolver
	// right after BuildContactChain succeeds (the store handle does not
	// exist at WireVoice time - the chain is built over the live wiring).
	caller *callerResolverSlot

	// plainOpts configures the optional plain-HTTP loopback listener's
	// middleware (rate limit + access log parity with the main listener;
	// zero values take the server.go defaults). Set by WireVoice from the
	// transport.http block.
	plainOpts commhttp.PlainListenerOptions

	// plainServe is the plain-listener serve seam (bughunt D9 test
	// hook): production leaves it nil (the real commhttp listener);
	// tests inject an immediately-returning Serve to pin the
	// immediate-exit-is-fatal contract.
	plainServe func(ctx context.Context, addr string) error

	// Filler-clip planner (plan 20261113-filler-clips leaf 02). Nil on
	// hand-built test wirings that skip initClipPlanner (the planner
	// methods guard nil); production arms both via WireVoice.
	clipPlanner *ClipPlanner
	refCache    *refHashCache
	// clipPrewarm is the F3 deferral gate: with voice.clip_prewarm_delay_ms
	// > 0 the setup-time render burst is held until the call's first played
	// edge plus the configured delay. nil on hand-built wirings that skip
	// initClipPlanner; planClipsForCall falls back to an immediate pass.
	clipPrewarm *clipPrewarmGate
	// Prewarm dispatch (plan 20261130-voice-opening-prewarm leaf 07, CP7):
	// one render lane per employee (latest request wins), the bounded
	// clip_ready watches for a positive voice.opening.budget_ms, and the
	// CP5 composer behind voice.opening.generate. All lazily initialized so
	// a hand-built test wiring works unchanged.
	prewarmMu       sync.Mutex
	prewarmLanes    map[string]*prewarmLane
	prewarmWaits    map[string]*prewarmWaiter
	openingComposer opening.Composer
	// cfgMu guards cfgLive: the LIVE [voice] snapshot republished on
	// daemon.reloaded (the keys frame, clip identity, and lane pools all
	// read currentVoiceCfg; w.cfg itself stays the immutable
	// construction value so pre-leaf readers never race the swap).
	cfgMu   sync.RWMutex
	cfgLive *config.VoiceConfig
	// gateSnapshots holds the ONE live [voice] snapshot resolved per armed
	// call at call setup, keyed by call_control_id. The stream gate (which
	// has no ctx arg), the supervisor Check and the turn runner ALL read
	// this SAME recorded value, so a daemon.reloaded toggle can never
	// leave them disagreeing for a live call. Dropped on release.
	gateMu        sync.RWMutex
	gateSnapshots map[string]callGateSnapshot
	// sessions resolves the session_id/conversation_id pair for
	// sessionFor's handle (bughunt 2026-11-19 wave 4). Nil on hand-built
	// test wirings: the handle keeps the legacy sid/sid shape.
	sessions session.Store

	// contextWarmer is this wiring's registered partial-warm state
	// machine (phase2-context-warm leaf 02; nil when the feature is
	// off). Kept for the Stop-path's identity-guarded unregister:
	// the package seam is process-global, so Stop must only clear it
	// when the live registration is OUR warmer.
	contextWarmer *voice.ContextWarmer
	// dlrSlot hands the contact chain's live *telnyx.SMSAttempt to the
	// armed messaging OnFinalized seam (leaf 03/02, the D6 fix). The
	// attempt is constructed in BuildContactChain — AFTER WireVoice
	// returns — so the closure reads this slot per event; components.go
	// arms it via setSMSAttempt. nil-safe both ways. The sms store and
	// nonce handles stay Components-owned (stopComponents closes the
	// store after the voice stack, matching the callstore ordering
	// precedent).
	dlrSlot *dlrAttemptSlot

	// replySlot hands the production consent reply hook (leaf 04/02) to
	// the armed OnInbound seam. Same late-arming rationale as dlrSlot:
	// the hook closes over the contacts.db handle + messaging
	// telnyx.Client that only BuildContactChain has, so it registers
	// through this slot after WireVoice returns. nil-safe: an unarmed
	// slot reads nil and OnInbound does no reply handling (the inert
	// posture every pre-04/02 test pins).
	replySlot *consentReplySlot
}

// callGateSnapshot is the ONE resolved [voice] snapshot per live call. It is
// taken from currentVoiceCfg at call setup and stamped on the loop ctx, so
// the stream gate (streamEnabledForCall), the connected-utterance gate, the
// supervisor Check and the turn runner (streamEnabledForTurn) all agree for
// the life of that call. A daemon.reloaded toggle applies to the NEXT call
// setup; re-planning a live call's audio never flips its gate mid-call.
//
// P1 posture (plan master.md:384): supervisorEnabled=true makes streaming
// INERT regardless of streamReply; it is the single disqualifier shared by
// every consumer below.
type callGateSnapshot struct {
	supervisorEnabled bool
	streamReplyOn     bool // nil StreamReply resolves ON (CT4)
}

// streamEnabled reports the CT5 stream gate for this snapshot (P1: the
// supervisor disqualifier wins over stream_reply).
func (s callGateSnapshot) streamEnabled() bool {
	return s.streamReplyOn && !s.supervisorEnabled
}

// callGateSnapshotCtx carries the resolved snapshot on a per-call loop ctx.
// A dedicated struct key (SA1029 pattern); the zero value (no stamp) resolves
// to the frozen boot snapshot so hand-built and pre-wiring callers stay
// byte-identical.
type callGateSnapshotCtxKey struct{}

func withCallGateSnapshot(ctx context.Context, s callGateSnapshot) context.Context {
	return context.WithValue(ctx, callGateSnapshotCtxKey{}, s)
}

func callGateSnapshotFrom(ctx context.Context) (callGateSnapshot, bool) {
	if ctx == nil {
		return callGateSnapshot{}, false
	}
	s, ok := ctx.Value(callGateSnapshotCtxKey{}).(callGateSnapshot)
	return s, ok
}

// liveAwareSupervisor resolves the C6 gate against the SAME per-call
// snapshot the stream gate and turn runner use. The inner supervisor is
// constructed always-ENABLED when a chatter exists; Check consults the
// snapshot stamped on ctx by the talk loop (which inherits the call's loop
// ctx), and returns the documented allow-all "disabled" verdict on an OFF
// snapshot. This keeps P1 agreement without editing internal/voice (the
// frozen supervisor has no live setter).
type liveAwareSupervisor struct {
	inner voice.Supervisor
	w     *VoiceWiring
}

func (s *liveAwareSupervisor) Check(ctx context.Context, callID, sentence string) (voice.Verdict, error) {
	// Prefer the snapshot stamped on ctx (the ordinary talk-loop path). If
	// a caller hands us a bare ctx, resolve by callID from the recorded
	// per-call snapshot instead — Check always carries the call id, so the
	// gate can never fall back to a different config generation than the
	// turn runner. Only the truly-unrecorded path (tests / hand-built
	// wirings) consults the current live snapshot.
	snap, ok := callGateSnapshotFrom(ctx)
	if !ok && s != nil && s.w != nil && callID != "" {
		snap, ok = s.w.snapshotForCall(callID), true
	}
	if ok && !snap.supervisorEnabled {
		return voice.Verdict{Sentence: sentence, Allowed: true, Reason: "disabled"}, nil
	}
	if s == nil || s.inner == nil {
		// No chatter was resolvable at wiring (the documented INERT
		// posture): allow every sentence, never panic.
		return voice.Verdict{Sentence: sentence, Allowed: true, Reason: "disabled"}, nil
	}
	return s.inner.Check(ctx, callID, sentence)
}

// WireVoiceDeps carries the components WireVoice captures. All pointer
// fields are typed-nil guarded by the caller (components.go checks each
// before calling; WireVoice re-checks the load-bearing ones). The narrow
// interface shapes match the leaf-12 adapters, so the concrete components
// satisfy them structurally.
type WireVoiceDeps struct {
	Config   *config.Config
	Bus      *bus.MessageBus
	Sessions session.Store
	Loops    *agent.Manager
	Template *agent.AgentLoop
	Audit    *auditlog.Store
	Effects  voice.EffectsLedger
	Broker   *secrets.Broker
	// Employees resolves the bound employee's definition for the voice
	// turn runner (persona prompt + constitution stamping). Nil degrades
	// to the daemon template persona (the legacy behavior).
	Employees EmployeeDefinitionResolver
	// FenceFactory (bughunt H4/S-3): the #138 per-session jail mint the
	// voice turn runner arms on its GetOrCreateWired clones. components.go
	// passes the SAME closure the ChatHandler/Dispatcher sites receive.
	// Nil (fence disabled / tests) keeps the legacy un-fenced posture.
	FenceFactory func(rootPath string, noFence bool, sessionID string) security.FenceStage
	// LLMResolver is the daemon's alias resolver: the context-warm lane
	// resolves the real turn's alias via PeekAliasForWarm (read-only) and
	// carries the candidate on the per-request opts. Nil = the warm serves
	// whatever the resolved client holds (alias stays a DEBUG label).
	LLMResolver *llm.Resolver
	// SupervisorChatter is the resolved fast-model client for the C6
	// gate (voice.supervisor_model alias). nil degrades the gate to
	// disabled (every sentence allowed) with a logged warning.
	SupervisorChatter voice.SupervisorChatter
	// SupervisorChatterClient resolves a *llm.Client for the
	// voice.supervisor_model ref (alias or provider/model) at
	// construction time (audit M1). Nil (or a failed resolution) falls
	// back to the components-injected SupervisorChatter - the legacy
	// classifier-chatter behavior. components.go passes a closure over
	// createAuxiliaryLLMClientWithResolver, the SAME resolution path
	// classifier chatter uses.
	SupervisorChatterClient func(modelRef string) *llm.Client
	// SupervisorDeciderFactory (jev-voice-supervisor leaf 04, C2b)
	// resolves a voice.SupervisorDecider for the voice.supervisor_model
	// ref when that model is DECISION-SHAPED (ModelConfig.DecisionType ==
	// "systemone"). Nil return = text-shaped or unresolvable: the wiring
	// keeps the legacy SupervisorChatterClient path byte-identically.
	// components.go passes a closure over the voice-side model
	// resolution; nil factory (tests) = legacy shape only.
	SupervisorDeciderFactory func(modelRef string) voice.SupervisorDecider
	// Day-brief sources for the local leg (leaf 07): the activity
	// aggregator adapts onto voice.ActivitySource, and the memory/goal
	// narrow interfaces are injected by components.go (the employee
	// framework owns both stores). Nil sources omit their brief section
	// (leaf-04 rule); Transcripts always comes from the employee stack's
	// call store, never nil here.
	ActivityAggregator *activity.Aggregator
	MemorySource       voice.MemorySource
	GoalSource         voice.GoalSource
	Logger             *slog.Logger
	// LedgerStore + BriefLLM (leaf 03-voice/01): the employee ledger
	// store (buildLedger) and the prompt-in/text-out brief LLM seam over
	// the daemon's EXISTING llm client. Either nil -> the per-call brief
	// at release no-ops (feature off by absence, no config knob in v1).
	LedgerStore *ledger.Store
	BriefLLM    func(prompt string) (string, error)
	// OmniClassifyClient (leaf 04/03, C-O7): the classifier-alias
	// client behind the auto-router's Classify seam (the intent lane's
	// same client). Nil = no classifier lane = the loop's documented
	// nil-Classify fail-open (auto behaves as NATIVE, never a stall).
	OmniClassifyClient *llm.Client
	// DayBriefBuilder (leaf 03-voice/03): set by WireVoice to the shared
	// day-brief closure (with the ledger open-commitments seam) when a
	// ledger store is present, so the signal leg's bindCall populates its
	// OnCallStart brief through the SAME builder the local/phone legs use.
	// Nil -> the signal leg keeps the empty-brief posture (nil store).
	DayBriefBuilder func(ctx context.Context, employeeID, number string) (voice.DayBrief, error)
	// ContactDisplayStore (contact-display leaf 02): the contacts.db
	// handle the boundary resolver keys caller numbers through. Owned by
	// the caller (components.go opens it beside the voice block, closes
	// via the wiring's displayStore reference at Stop). Nil -> the
	// displayLookup seam stays unwired and every surface renders the
	// unknown-caller form.
	ContactDisplayStore *contact.SQLiteStore
	// MomentResolver (plan 20261110-situational leaf 01-moment/02): the
	// per-employee "# Moment" renderer resolver from buildAwareness
	// (awareness_wiring.go), threaded to the voice turn runner so each
	// session clone gets the bound employee's renderer before its turn.
	// Nil (awareness disabled — the default) = the inert D1 posture.
	MomentResolver func(employeeID string) func() string
	// MessagingStore (plan 20261110-telnyx-texting leaf 03/02, §6): the
	// durable SMS store handle built by components.go when
	// [voice.messaging].Enabled || InboundEnabled. Nil => the messaging
	// webhook arms parse-and-ack only (the D3 disabled posture —
	// buildMessagingDeps yields nil consumer callbacks).
	MessagingStore *sms.Store
	// MessagingNonces (leaf 03/02, §6): the replay-dedupe NonceStore
	// shared by the messaging webhook handler. The `telnyx` import here
	// IS internal/voice/telnyx (§1's home), matching the gate's
	// voicetelnyx.NonceStore pin. Nil with a non-nil store still arms
	// the consumer seams; only the handler-level dedupe degrades (the
	// store's insert-ignore stays the redelivery guard).
	MessagingNonces *telnyx.NonceStore
}

// WireVoice constructs the voice stack from cfg. It returns (nil, nil)
// when voice.enabled is false (the caller treats that as the disabled
// boot). A configuration error returns a named error: voice is opt-in, so
// a HALF-configured voice block must fail the boot loudly, never degrade
// to half-wired.
// Config returns the resolved [voice] config block (read-only; the
// guided-intake arming seam reads the employee_leg rows).
func (w *VoiceWiring) Config() config.VoiceConfig { return w.cfg }

func WireVoice(ctx context.Context, deps WireVoiceDeps) (*VoiceWiring, error) {
	cfg := deps.Config.Voice
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	vlog := logger.With("component", "voice")

	// -- 1. Telnyx client (PHONE leg). Broker.Value resolves the API token
	// in-process ONLY (audit-secrets-value-callers allowlist row); it reaches
	// the client constructor and nothing else - never a log line, env entry,
	// or child process. A missing broker/secret DEGRADES the PHONE leg to
	// disabled (nil carrier client; every phone call path fails closed at
	// dial/answer time) - scratch boots and broker-less installs still boot,
	// mirroring the wireSlackChannel optional-channel shape. It does NOT
	// disable the LOCAL leg: the local leg never imports telnyx or touches
	// the broker key (internal/voice/AGENTS.md invariant), so it arms
	// independently of the phone secret. Only when BOTH the phone token is
	// unresolvable AND voice.local.enabled=false is the whole block disabled
	// (the fully-disabled boot, unchanged posture).
	var tel *telnyx.Client
	if deps.Broker != nil {
		token, err := deps.Broker.Value("telnyx_api_key")
		if err != nil {
			vlog.Warn("voice wiring: telnyx_api_key unresolvable (secrets broker error); phone leg disabled, local leg unaffected",
				"err", err)
		} else {
			tel = telnyx.NewClient(telnyxBaseURL(), token)
		}
	} else {
		vlog.Warn("voice wiring: no secrets broker configured; telnyx_api_key unresolvable " +
			"(phone leg disabled, local leg unaffected; declare it under [secrets.sources] for phone calls)")
	}
	phoneEnabled := tel != nil
	if !phoneEnabled && !cfg.Local.Enabled {
		vlog.Warn("voice wiring degraded to disabled: no telnyx_api_key and voice.local.enabled=false; no voice leg can arm")
		return nil, nil //nolint:nilnil // deliberate: no voice leg can arm is a valid disabled deployment; callers (daemon.go boot) nil-check the wiring
	}

	// -- 2. Signature verifiers (leaf 02): mandatory for the PHONE routes;
	// an undecodable public key fails the boot. Only the phone leg needs
	// them (the local leg rides C2 audio pairs over SocketDir, never Telnyx
	// HTTP), so a local-only install skips this - it must not REQUIRE a
	// voice.telnyx_public_key.
	var verify commhttp.VerifyFuncs
	if phoneEnabled {
		pubKey, err := decodeTelnyxPublicKey(cfg.TelnyxPublicKey)
		if err != nil {
			return nil, err
		}
		// Issue #159: per-path future-skew windows. voice.future_skew_seconds
		// covers the call-control + media-socket paths;
		// voice.messaging.future_skew_seconds (row > global) covers the SMS
		// webhook route below. 0/absent = the 60s package default, so a
		// zero-config boot is byte-identical. A NEGATIVE messaging value
		// means "no override" too (L17/T-10): it inherits voice's value
		// exactly as the schema doc promises — maxFuture() maps <=0 to
		// the 60s default, so letting a negative through here would
		// silently DROP the inherited voice window instead.
		voiceFutureSkew := time.Duration(cfg.FutureSkewSeconds) * time.Second
		smsFutureSkew := voiceFutureSkew
		if cfg.Messaging.FutureSkewSeconds > 0 {
			smsFutureSkew = time.Duration(cfg.Messaging.FutureSkewSeconds) * time.Second
		}
		verify = commhttp.VerifyFuncs{
			Webhook: func(body []byte, headers http.Header) error {
				return telnyx.VerifyWebhookSignatureWithOptions(body, headers, pubKey, telnyx.VerifyOptions{
					Path:          telnyx.SkewPathVoiceWebhook,
					MaxFutureSkew: voiceFutureSkew,
				})
			},
			Media: func(headers http.Header, streamURL string) error {
				return telnyx.VerifyMediaSocketWithOptions(headers, streamURL, pubKey, telnyx.VerifyOptions{
					Path:          telnyx.SkewPathMediaSocket,
					MaxFutureSkew: voiceFutureSkew,
				})
			},
			MessagingWebhook: func(body []byte, headers http.Header) error {
				return telnyx.VerifyWebhookSignatureWithOptions(body, headers, pubKey, telnyx.VerifyOptions{
					Path:          telnyx.SkewPathSMSWebhook,
					MaxFutureSkew: smsFutureSkew,
				})
			},
		}
	}

	// -- 3. C1 text server (shared by every call). Started at Start;
	// closed at Stop AFTER the child stops. The socket path derives from
	// SocketDir (C1 lives beside the per-call audio pairs).
	textSocketPath := filepath.Join(voice.SocketDir(), "text.sock")
	textServer := voice.NewTextServer(textSocketPath, vlog.With("sub", "text-socket"))

	// -- 4. Registry (C8) + call manager (C5). The manager's SessionSpawner
	// ensures the child is up before the call is answered; a spawn failure
	// refuses the call (ErrChildUnavailable), never hangs it.
	registry := voice.NewRegistry(cfg.MaxConcurrentCalls)
	child := voice.NewChildProc(voice.ChildProcConfig{
		BinaryPath:     cfg.ChildBinaryPath,
		TextSocketPath: textSocketPath,
		AudioDir:       voice.SocketDir(),
		OnnxLib:        cfg.OnnxRuntimeLib,
		IdleStop:       time.Duration(cfg.IdleStopSeconds) * time.Second,
		StartTimeout:   30 * time.Second,
		Handshake:      voice.HandshakeProbe(textServer),
		TokenAuth:      textServer,
		Live:           func() int { return len(registry.Live()) },
	}, vlog.With("sub", "child"), nil)
	// phoneHold is filled once the employee stack exists (below). The
	// spawn closure reads it at call time, never during WireVoice, so
	// the later assignment is visible. A nil read degrades to no
	// ended-state rather than panicking.
	var phoneHold *VoiceEmployeeWiring
	// Caller-authz slot (leaf 02): captured by the spawn closure below
	// (the inbound answer site) and handed to VoiceWiring at construction.
	// components.go arms the contact-store resolver into it once the
	// contact chain builds; a call that lands before arming (or with the
	// contact feature off) resolves fail-soft to Info{Number} — the call
	// still answers (O1).
	callerSlot := &callerResolverSlot{}
	spawn := func(callCtx context.Context, ev telnyx.CallEvent) (context.CancelFunc, error) {
		if err := child.EnsureRunning(callCtx); err != nil {
			return nil, err
		}
		// Acquire the C8 registry slot for THIS inbound call: the C1 setup
		// router resolves the talk loop through Registry.Live(), so a call
		// that skips Acquire can never arm its loop (leaf-15 e2e finding).
		// The employee is the configured default phone employee; outbound
		// dials Acquire through the dialer with the requesting employee.
		if cfg.DefaultEmployee == "" {
			return nil, fmt.Errorf("voice wiring: voice.default_employee is empty; " +
				"inbound calls have no owning employee (set the phone employee id)")
		}
		if _, err := registry.Acquire(ev.CallControlID, cfg.DefaultEmployee, ev.From); err != nil {
			return nil, fmt.Errorf("voice wiring: registry acquire: %w", err)
		}
		// Caller-authz (leaf 02): resolve the inbound caller ONCE here,
		// BEFORE holdPhoneCall arms the call row. The 2s budget bounds the
		// sqlite read; every failure mode (resolver not armed, store error,
		// expired budget) degrades to fail-soft Info{Number} with a WARN
		// and the call PROCEEDS — answering is never gated (O1). The
		// identity rides the registry row (SetCaller) so the setup router
		// hands the SAME instance (Caller populated) to the talk loop ->
		// bindingTurnRunner stamps it on every turn ctx. Registry fakes
		// without the SetCaller lane keep the zero Info (the legal
		// "unresolved caller" posture; TestBindingTurnRunnerStampsZeroCaller
		// pins the stamp's behavior there).
		//
		// Master Q2: the TURN-STAMP site (bindingTurnRunner) is shared
		// across legs, but this RESOLVE site is the phone leg's answer.
		// The signal leg's Instance.Caller stays zero — signal targets are
		// uuids, and contact resolution over signal_uuid is the flagged
		// fast-follow; enforcement (step 1c) treats an unresolved caller as
		// unapproved (O2 posture), never as an open gate.
		{
			resolveCtx, resolveCancel := context.WithTimeout(context.Background(), callerResolveBudget)
			caller := voice.ResolveCallerOrFailSoft(resolveCtx, callerSlot.get(), ev.From, vlog.With("ccid", ev.CallControlID))
			resolveCancel()
			registry.SetCaller(ev.CallControlID, caller)
		}
		// Goal-hold + call row (ended-state gap): same acquire the local
		// leg's Hold seam does. Release rides ReleaseHook exactly once;
		// do not keep AcquireCallHold's release func (a second release
		// would be a double-unlock without the once-guard, and the
		// contract is hook-only, matching the local wiring).
		//
		// audit 2026-11-09 finding 1: holdPhoneCall (AcquireCallHold ->
		// mu.Lock) can block a FULL prior goal round. It must never run
		// on this goroutine — HandleCallEvent rides the carrier webhook
		// handler, and a stall there buys a Telnyx redelivery storm on a
		// 500 after the leg was already answered. The spawn arms a
		// per-call hold gate and runs the hold + OnCallStart on its own
		// goroutine; the webhook returns immediately. Serialization of
		// the GOAL ROUND is unchanged: the talk loop's turn runner
		// awaits this same gate before the employee's FIRST turn
		// (holdReady), so the hold is still taken before any employee
		// state the call could race is touched. fact-free filler/
		// greeting lines may play while the gate pends (they read no
		// employee state; the supervisor-gate contract keeps `say`
		// gated on the supervisor, not on the goal hold).
		fresh := voice.FreshSessionFor(cfg, cfg.DefaultEmployee)
		if phoneHold != nil && phoneHold.gates != nil {
			gate := phoneHold.gates.arm(ev.CallControlID)
			go func() {
				defer gate.markReady()
				holdPhoneCall(phoneHold, ev.CallControlID, cfg.DefaultEmployee, ev.From,
					voice.DirectionIncoming, fresh, gate)
			}()
		} else {
			// Degraded posture (hand-built wirings without the tracker):
			// the pre-leaf synchronous hold — correct, just unbounded.
			holdPhoneCall(phoneHold, ev.CallControlID, cfg.DefaultEmployee, ev.From,
				voice.DirectionIncoming, fresh)
		}
		return func() {}, nil
	}
	manager := voice.NewManager(voice.ManagerConfig{
		StreamURL: cfg.PublicStreamURL,
		Codec:     telnyx.DefaultCodec,
		// LIVE HOLD BUDGET (bughunt 2026-11-30 MED-4): the manager's
		// AnswerHoldMs is construction-frozen — a daemon.reloaded changing
		// answer_hold_ms never reached it, so the manager silently clamped
		// the hook's delay to the stale boot value. The liveAware posture
		// (the supervisor/stream-gate merge, d81fa6f9b): the manager budget
		// is set to its own documented hard ceiling so its clamp is a pure
		// safety bound, and the LIVE answer_hold_ms is read at hold-arm
		// time by the hook (w.answerHold -> currentVoiceCfg, the same
		// snapshot every other reload-live knob reads). The hook is always
		// armed right below; 0 there disables the hold on the live config,
		// not the boot config. 3500 mirrors voice.maxInboundAnswerHold
		// (unexported there); a smaller value would re-freeze the budget.
		AnswerHoldMs: 3500,
		Personalized: cfg.Inbound.Personalized,
		KnownLines:   cfg.Inbound.KnownLines,
	}, tel, spawn)

	// streamReplyLiveSlot hands the runner the live stream_reply resolver;
	// WireVoice arms it against w's cfgLive snapshot AFTER w is constructed
	// (same late-arm pattern as phoneHold / callerSlot). No call can reach
	// a runner before WireVoice returns, so the arm is always visible.
	streamReplyLiveSlot := &streamReplyLiveSlot{}

	// -- 5. Employee stack (leaf 12): call store + binding + goal hold.
	// The voice dir must exist before the sqlite store opens calls.db.
	if err := os.MkdirAll(config.MeeptPath("voice"), 0o755); err != nil {
		return nil, fmt.Errorf("voice wiring: voice dir: %w", err)
	}
	// Contact-display resolver seam (leaf 02): the components-injected
	// contacts.db handle adapts through sqliteDisplayLookup (O5 shim)
	// onto VoiceWiring.displayLookup AND the employee relay's seam, so
	// every egress surface (ended event, status rows, relay header)
	// resolves through the SAME boundary. Nil handle -> unwired (unknown-
	// caller path everywhere, nil-safe).
	displayLookup := newDisplayLookupSeam(deps.ContactDisplayStore)
	employee, err := WireVoiceEmployee(VoiceEmployeeDeps{
		Sessions:       deps.Sessions,
		LoopManager:    deps.Loops,
		TemplateLoop:   deps.Template,
		WorkingDir:     config.MeeptPath("voice"),
		Bus:            deps.Bus,
		Employees:      deps.Employees,
		CallStorePath:  filepath.Join(config.MeeptPath("voice"), "calls.db"),
		LedgerStore:    deps.LedgerStore,
		DisplayLookup:  displayLookup,
		BriefLLM:       deps.BriefLLM,
		MomentResolver: deps.MomentResolver,
		// C-8 (bughunt 2026-11-11): the voice clock stamp falls back to
		// the scheduler timezone (the same config the awareness lane's
		// moment block resolves via aw2SchedulerLoc) instead of the raw
		// daemon local zone.
		SchedulerTZ: deps.Config.Scheduler.Timezone,
		// Guided intake prompt seam (leaf 05, secretary-scoped): resolved
		// per bound employee id from the [voice.employee_leg] rows; an
		// employee whose row lacks guided_intake gets an empty extension.
		GuidedIntakePromptFor: func(employeeID string) string {
			return guidedIntakePromptExtension(cfg, employeeID)
		},
		// CT4: nil/absent stream_reply resolves ON at resolution time.
		StreamReply: cfg.StreamReply,
		// late-armed live resolver over w.currentVoiceCfg (armed below).
		streamReplyLiveSlot: streamReplyLiveSlot,
		// Bughunt H4/S-3: the same jail mint components.go passes — the
		// manager arms at loop construction and the runner re-checks.
		// R2-1 (bughunt 2026-12-04 regression): the binding drains the
		// adapter-guard PendingClearFrame latch through this sender, so a
		// spoken-guard trip reaches the child as an EventClear ahead of
		// the corrected reply. Same C1 seam the talk loop's Send uses.
		SendSay:      textFrameSender{srv: textServer}.Send,
		FenceFactory: deps.FenceFactory,
		Logger:       vlog.With("sub", "employee"),
	})
	if err != nil {
		return nil, fmt.Errorf("voice wiring: employee stack: %w", err)
	}
	phoneHold = employee

	// -- 5b. Shared day-brief builder (leaf 03-voice/03): ONE builder
	// closure over the leaf-04 sources - the SAME sources the local leg
	// has always used - now extended with the ledger open-commitments
	// seam. Reused by: the local leg's DayBriefBuilder, the phone leg's
	// holdPhoneCall (via VoiceEmployeeWiring.dayBriefFn), and the signal
	// leg (via WireVoiceDeps.DayBriefBuilder). Phone/signal only build a
	// brief when the ledger store is present (nil store -> those leg
	// sites keep passing today's empty DayBrief — posture unchanged);
	// the local leg keeps its pre-existing always-build posture.
	buildCallBrief := func(ctx context.Context, employeeID, number string) (voice.DayBrief, error) {
		return voice.BuildDayBrief(ctx, voice.Deps{
			Activity:    voice.AggregatorSource{Agg: deps.ActivityAggregator},
			Transcripts: employee.store,
			Memory:      deps.MemorySource,
			Goals:       deps.GoalSource,
			Commitments: ledgerCommitmentsSource(deps.LedgerStore),
		}, employeeID, number, time.Now(), time.Local)
	}
	if deps.LedgerStore != nil {
		employee.dayBriefFn = buildCallBrief
		deps.DayBriefBuilder = buildCallBrief
	}

	// -- 6. Supervisor (C6). The fast-model seam honors
	// voice.supervisor_model (audit M1): when set, a dedicated client is
	// resolved for that alias/model through the same resolution path
	// components.go uses for classifier chatter. Empty model, no
	// factory, or failed resolution falls back to the components-built
	// classifier chatter (legacy behavior); nil chatter with
	// Enabled=true degrades the gate to allow-all with a logged warning.
	var supervisor voice.Supervisor
	var supervisorDedicatedClient *llm.Client
	chatter := deps.SupervisorChatter
	threshold := cfg.SupervisorThreshold
	failOpen := cfg.SupervisorFailOpen
	if threshold == 0 {
		// C4 threshold-zero handling: an UNSET voice.supervisor_threshold
		// must not deny everything at p >= 0 once the decide path is
		// active. Apply the 0.5 pre-calibration default here, at the
		// wiring layer (leaf 07 replaces the constant with the calibrated
		// number). Inert for a text-shaped supervisor: Check never
		// consults Threshold off the decide path.
		threshold = voice.DefaultDecideThreshold
	}
	if cfg.SupervisorModel != "" {
		if deps.SupervisorDeciderFactory != nil {
			if decider := deps.SupervisorDeciderFactory(cfg.SupervisorModel); decider != nil {
				// DECISION-SHAPED model (decision_type "systemone"): the
				// decider REPLACES the text chatter as the injected seam.
				// The gate's Check() honors voice.SupervisorDecider via
				// its interface check and runs the probability path
				// (p >= Threshold, FailOpen posture) instead of Ask.
				// The R2-2 drain retention still applies below — the
				// decider rides the same resolved ModelConfig, and the
				// systemone transport writes NO llm_calls rows (infra-
				// call posture), so there is nothing to drain.
				chatter = &deciderChatterAdapter{decider: decider}
				vlog.Info("voice wiring: supervisor gate wired the decide seam",
					"supervisor_model", cfg.SupervisorModel,
					"threshold", threshold,
					"fail_open", failOpen)
			}
		}
		if _, isDecider := chatter.(*deciderChatterAdapter); !isDecider {
			if deps.SupervisorChatterClient != nil {
				if dedicated := deps.SupervisorChatterClient(cfg.SupervisorModel); dedicated != nil {
					chatter = &chatterAdapter{client: dedicated}
					// R2-2 (bughunt 2026-12-04 regression): retain the client
					// on the wiring so drainLLMUsageStores can reach it at
					// shutdown - without this the dedicated client's
					// llm_calls inserts were invisible to the drain.
					supervisorDedicatedClient = dedicated
					vlog.Info("voice wiring: supervisor gate resolved dedicated model",
						"supervisor_model", cfg.SupervisorModel)
				} else {
					vlog.Warn("voice wiring: voice.supervisor_model did not resolve to a model; "+
						"supervisor gate falls back to the classifier chatter chain",
						"supervisor_model", cfg.SupervisorModel)
				}
			} else {
				vlog.Warn("voice wiring: no client factory available for voice.supervisor_model; "+
					"supervisor gate falls back to the classifier chatter chain",
					"supervisor_model", cfg.SupervisorModel)
			}
		}
	}
	if chatter != nil {
		// LIVE SUPERVISOR GATE (bughunt: supervisor/stream-gate snapshot
		// disagreement): the inner supervisor is built ALWAYS enabled when a
		// chatter exists. Enable/disable is NOT frozen here — it is decided
		// per call by liveAwareSupervisor from the SAME [voice] snapshot the
		// stream gate and turn runner read. The old shape froze cfg.Enabled
		// at construction, so a daemon.reloaded toggle moved the gate while
		// Check stayed on the boot verdict (a live OFF left facts unchecked;
		// a live ON kept checking a gate the operator had turned off).
		supervisor = voice.NewSupervisor(voice.SupervisorConfig{
			Enabled:      true, // enable/disable governed by the live-aware wrapper below
			Timeout:      time.Duration(cfg.SupervisorTimeoutMs) * time.Millisecond,
			FallbackLine: "I cannot confirm that yet.",
			Threshold:    threshold,
			FailOpen:     failOpen,
		}, chatter, vlog.With("sub", "supervisor"))
	} else {
		// No chatter can be built (no classifier client and no LLM client).
		// The documented posture (voice_wiring docblock above) is allow-all
		// WITH A WARNING: an operator who configured the gate on must be told
		// it is actually off. Constructing the gate as Enabled=false keeps
		// Check on its allow-all path — passing Enabled=true with a nil
		// chatter would panic at s.chatter.Ask — so the fix is the missing
		// warning, not a change to Check's verdict.
		if cfg.SupervisorEnabled {
			vlog.Warn("voice wiring: voice.supervisor_enabled is true but no chatter is available; " +
				"the supervisor gate is INERT (every sentence is allowed unchecked)")
		}
		supervisor = voice.NewSupervisor(voice.SupervisorConfig{Enabled: false}, nil, vlog.With("sub", "supervisor"))
	}

	// -- 7. Dialer (C9) with the audit adapter. Phone-only: nil without a
	// telnyx key, so the voice_call tool refuses outbound dials (fail
	// closed) and the phone side stays visibly disabled while the local
	// leg lives.
	var dialer *voice.Dialer
	// CP7 prewarm hook target: the wiring value is assigned after the
	// struct literal below; the dialer closure only reads it at dial time.
	var prewarmWiring *VoiceWiring
	// Durable daily egress cap: one shared counter for dial + SMS, path
	// derived from the voice state dir (no new config field). Constructed
	// only when a cap is configured so a default/zero boot touches no
	// file and stays byte-identical.
	var dailyCounter *voice.DailyCounter
	if cfg.DailyDialCap > 0 || cfg.Messaging.MaxMessagesPerDay > 0 {
		dailyCounter = voice.NewDailyCounter(config.MeeptPath("voice", "daily_counters.json"))
	}
	if phoneEnabled {
		var audit voice.AuditWriter
		if deps.Audit != nil {
			audit = auditWriterAdapter{store: deps.Audit}
		}
		// CP7 prewarm hook: the dialer is built before the VoiceWiring value
		// exists, and the closure is only invoked at dial time (after
		// WireVoice returned), so it reads the wiring through this pointer.
		dialer = voice.NewDialer(voice.DialConfig{
			Enabled:         true,
			AllowedNumbers:  cfg.AllowedNumbers,
			PublicStreamURL: cfg.PublicStreamURL,
			ConnectionID:    cfg.ConnectionID,
			FromNumber:      cfg.FromNumber,
			TimeoutSecs:     cfg.TimeoutSecs,
			DailyDialCap:    cfg.DailyDialCap,
			Counter:         dailyCounter,
			Prewarm: func(_ context.Context, employeeID, callID string) {
				// Fire-and-forget by contract (CP7): the render warms
				// the CALL, not the request that dialed it. The dialer
				// hands this closure its caller ctx (an RPC handler ctx
				// for voice.dial, a turn ctx for the voice_call tool),
				// which dies the moment the dial returns - a lane bound
				// to it would drop the render before the POST finishes.
				// The wiring lifetime ctx is bound instead (bughunt
				// 2026-11-30 MED-3): prewarmLifetimeCtx returns stopCtx,
				// so a daemon teardown cancels in-flight renders, and
				// the lane goroutine self-retires once its queue drains
				// or its ctx ends - the detached dial never leaks a
				// worker. Outbound dials are phone-leg calls (MED-1):
				// the render must resolve the phone profile or the
				// call's clip_id misses it.
				if prewarmWiring != nil {
					prewarmWiring.PrewarmAsync(prewarmWiring.prewarmLifetimeCtx(), PrewarmRequest{
						EmployeeID: employeeID,
						CallID:     callID,
						Leg:        voice.LegPhone,
					})
				}
			},
			// Outbound twin of LocalDeps.Hold. Nil is not used here:
			// the phone leg is armed, so the hold is wired. A nil
			// employee cannot happen (WireVoiceEmployee already
			// returned). Release is the manager hook, not this closure.
			Hold: func(ccid, emp string) {
				holdPhoneCall(employee, ccid, emp, livePhoneTarget(registry, ccid), voice.DirectionOutgoing,
					voice.FreshSessionFor(cfg, emp))
			},
		}, tel, manager, registry, deps.Effects, audit, vlog.With("sub", "dialer"))
	}

	w := &VoiceWiring{
		Manager:          manager,
		Registry:         registry,
		Dialer:           dialer,
		Binding:          employee.Binding,
		ChildProc:        child,
		TextServer:       textServer,
		Employee:         employee,
		SupervisorClient: supervisorDedicatedClient,
		// LIVE SUPERVISOR ENABLEMENT (leaf 06/01 merge fix): resolved
		// post-construction below (the literal cannot reference w).
		supervisor:         supervisor,
		loops:              make(map[string]*voice.TalkLoop),
		loopCancels:        make(map[string]context.CancelFunc),
		gateSnapshots:      make(map[string]callGateSnapshot),
		omniTools:          templateRegistry(deps.Template),
		omniEmployeeDef:    deps.Employees,
		linkTurns:          voice.NewLinkTurnRegistry(vlog.With("sub", "link-turns")),
		callEvents:         voice.NewTelemetryRing(voice.DefaultCallEvents, voice.DefaultCallEventRings),
		dlrSlot:            &dlrAttemptSlot{},
		replySlot:          &consentReplySlot{},
		bus:                deps.Bus,
		textSocketPath:     textSocketPath,
		broker:             deps.Broker,
		omniClassifyClient: deps.OmniClassifyClient,
		displayLookup:      displayLookup,
		displayStore:       deps.ContactDisplayStore,
		cfg:                cfg,
		sessions:           deps.Sessions,
		dailyCounter:       dailyCounter,
		logger:             vlog,
		caller:             callerSlot,
		plainOpts: commhttp.PlainListenerOptions{
			RateLimitPerMinute: deps.Config.Transport.HTTP.RateLimitRPM,
			RateLimitBurst:     deps.Config.Transport.HTTP.RateLimitBurst,
			TrustXForwardedFor: deps.Config.Transport.HTTP.TrustXForwardedFor,
			Logger:             vlog.With("sub", "voice-plain"),
		},
	}
	w.supervisor = &liveAwareSupervisor{inner: w.supervisor, w: w}
	// CP7: arm the dialer's prewarm closure now that the wiring exists.
	prewarmWiring = w
	// Arm the runner's live stream_reply resolver against w's LIVE [voice]
	// snapshot (the same currentVoiceCfg the keys frame / clip identity /
	// lane pools read). An operator toggle via daemon.reloaded reaches the
	// NEXT voice turn without a restart; the P1 supervisor disqualifier is
	// applied separately by both the gate and the runner.
	streamReplyLiveSlot.arm(func() bool {
		vc := w.currentVoiceCfg()
		return vc.StreamReply == nil || *vc.StreamReply
	})
	// The phone seam is an interface field; assigning a nil *Client here
	// would leave a non-nil interface wrapping a nil pointer (typed-nil
	// trap). Set it only when the phone leg actually armed so the
	// nil-carrier manager + nil-tel guards read the truth (phone leg
	// disabled) in the local-only boot.
	w.auditStore = deps.Audit
	if phoneEnabled {
		w.tel = tel
		w.telClient = tel
	}
	// Filler-clip planner (leaf 02): cheap + inert construction — the
	// store dir is NEVER created here (R4); the first filesystem read
	// happens on a gated, async planner pass.
	w.initClipPlanner()

	// -- 6b-i. Inbound answer hold (plan 20261130-voice-opening-prewarm leaf
	// 08, CP8): arm the readiness hook now that the clip store exists. The
	// hook is inert while voice.inbound.answer_hold_ms is 0 (the default),
	// so an unconfigured deployment answers exactly as before.
	w.Manager.SetAnswerHoldHook(w.answerHold)

	// -- 6b-ii. CP5 composer behind voice.opening.generate (leaf 08 T7): the
	// chatter is resolved LAZILY at prewarm time from the existing employee
	// template loop (the same fallback the context warmer uses), so no new
	// config key is introduced and a nil template leaves compose off.
	w.SetOpeningComposer(&openingChatterComposer{get: func() llm.Chatter {
		if deps.Template == nil {
			return nil
		}
		return deps.Template.Chatter()
	}})

	// -- 6c. Context warm (phase2-context-warm leaf 02, C6): construct
	// and register the partial-triggered warmer ONCE per daemon, only
	// when voice.context_warm is true (disabled = zero overhead: the
	// warmer is never allocated, never registered, and the routeFrame
	// hooks read one nil atomic pointer per partial frame). The
	// request ctx parents on this wiring's lifecycle ctx so daemon
	// shutdown cancels every in-flight warm. Stop unregisters.
	if cw := w.newContextWarmer(ctx, contextWarmSources{
		Loops:     deps.Loops,
		Template:  deps.Template,
		Employees: deps.Employees,
		Resolver:  deps.LLMResolver,
		Sessions:  deps.Sessions,
		Moment:    deps.MomentResolver,
	}); cw != nil {
		voice.SetContextWarmRouting(cw)
		w.contextWarmer = cw
		vlog.Info("voice wiring: context warm enabled",
			"min_tokens", w.cfg.ContextWarmMinTokens,
			"window_ms", w.resolveContextWarmWindow().Milliseconds())
	}

	// -- 7a-b. Call recording (leaf 06, T3): consent gate evaluated at
	// STARTUP, never lazily at first call. record_calls=true with an
	// empty record_consent_pin is a refusal: Error log + recording forced
	// off (fail-closed — a silent record-without-consent is the one
	// outcome this gate exists to make impossible; all-party-consent
	// states). Recording rides the PHONE leg only: with the carrier
	// client unresolvable there is nothing to record, so the wiring
	// degrades to unwired (same nil-tel posture as the reaper).
	{
		policy := voice.RecordingPolicy{
			Enabled:          cfg.RecordCalls,
			ConsentAnnounced: cfg.RecordConsentPin != "",
		}
		switch {
		case policy.ConsentRefused():
			vlog.Error("voice wiring: record_calls enabled but record_consent_pin is empty; "+
				"recording FORCED OFF — set voice.record_consent_pin (the call must announce "+
				"recording and AI before any record_start)",
				"record_calls", true)
		case policy.Enabled && phoneEnabled:
			store := employee.store
			manager.ArmRecording(policy, tel, func(ctx context.Context, ccid, url string) error {
				return store.SetRecordingURL(ctx, ccid, url)
			})
			vlog.Info("voice wiring: call recording armed (consent pin set)",
				"format", "mp3", "channels", "dual")
		}
	}

	// -- 7b. LocalLeg (local-leg plan CL5/leaf 07): constructed when
	// voice.local.enabled; nil otherwise (leaf 08's RPC checks nil before
	// refusing with the disabled-leg error). The brief builder adapts the
	// leaf-04 BuildDayBrief over the day-brief sources - the SAME sources
	// the phone path would use, injected as a closure so internal/voice
	// stays dependency-free. The cancel-draft hook routes the splice's
	// barge-in seam to the wiring's talk loop (same HandleBargeIn the
	// media-side interrupt uses). --
	if cfg.Local.Enabled {
		local, lerr := voice.NewLocalLeg(voice.LocalLegConfig{
			Enabled:    true,
			Label:      cfg.Local.Name,
			BargeInRms: cfg.Local.BargeInRms,
		}, voice.LocalDeps{
			Registry:        registry,
			ChildProc:       child,
			TextServer:      textServer,
			Manager:         manager,
			Binding:         employee.Binding,
			DayBriefBuilder: buildCallBrief,
			Profile: func(employeeID string) voice.Profile {
				return voice.ResolveProfile(cfg, employeeID, "", voice.LegLocal)
			},
			// Fresh-session flag (fresh-session plan leaf 02): resolve
			// global voice.fresh_session_per_call + the employee_leg
			// override once per call, daemon-side, so the binding just
			// receives the computed bool (mirrors the Profile closure).
			FreshSession: func(employeeID string) bool {
				return voice.FreshSessionFor(cfg, employeeID)
			},
			// Barge-in RMS override (voice-peragent leaf 01): resolve
			// employee_leg.barge_in_rms over voice.local.barge_in_rms
			// once per call for the open frame (mirrors the Profile /
			// FreshSession closures). No row = the global value,
			// byte-identical to the leg-level cfg.BargeInRms.
			BargeInRms: func(employeeID string) int {
				return voice.ResolveBargeInRms(cfg, employeeID)
			},
			// Goal-hold seam (AcquireCallHold gap closure): every opened
			// local call acquires the per-employee hold so the release
			// fan-out's ReleaseHook sees it in heldCalls and runs
			// Binding.OnCallEnd to mark the calls.db row 'ended'. The
			// release itself rides ReleaseHook -> ReleaseForCall at teardown;
			// this only acquires. Phone inbound/outbound use holdPhoneCall;
			// do not fold them into this closure (a second OnCallStart
			// on the local leg would duplicate the call row).
			Hold: func(ccid, emp string) {
				employee.AcquireCallHold(ccid, emp)
			},
			// Drain-driven floor (turn-taking leaf 02): the local leg
			// resolves each opened call's registry target against the
			// SAME coordinator registry routeFrame uses for talk loops
			// (link targets are pre-registered by LinkManager.Open
			// before Leg.Open). A link leg's splice gets the
			// AudioDrained dep -> the floor releases on the paced
			// tail's actual drain, not on turn_final alone. Plain
			// local calls never match -> nil dep -> byte-identical.
			LinkTurns: w.linkTurns,
			Logger:    vlog.With("sub", "local-leg"),
		})
		if lerr != nil {
			return nil, fmt.Errorf("voice wiring: local leg: %w", lerr)
		}
		local.SetCancelDraftHook(func(ccid string) {
			w.loopsMu.Lock()
			loop := w.loops[ccid]
			w.loopsMu.Unlock()
			if loop != nil {
				// Splice-side barge-in (local leg): same drop contract
				// as a child interrupt frame, minus the clear echo (the
				// splice itself sent clear toward the child).
				loop.HandleBargeIn(ccid)
			}
		})
		w.Local = local
		vlog.Info("voice wiring: local leg armed", "label", cfg.Local.Name)
	}

	// -- 7c. Signal leg (contact-channels leaf 11a T6): constructed when
	// [signal].enabled; nil otherwise (the disabled boot is clean - no
	// Leg, no supervisor, no warnings beyond the wiring's info line).
	// The leg rides the SAME registry/manager/text-server/binding as the
	// phone+local legs (one child, one registry, one call store), and
	// carries its own supervised signal-cli sidecar. Degrade posture
	// mirrors the phone leg's secrets gate: an unarmed sidecar logs a
	// loud WARN and leaves Signal call paths refused; the boot proceeds.
	if deps.Config.Signal.Enabled {
		sigRes, serr := WireSignalLeg(ctx, deps.Config.Signal, deps, registry, manager, textServer, employee.Binding, vlog.With("sub", "signal"))
		if serr != nil {
			return nil, fmt.Errorf("voice wiring: signal leg: %w", serr)
		}
		if sigRes != nil {
			w.Signal = sigRes
		}
	}

	// -- 8. Release-hook fan-out (the leaf's once-per-outcome contract).
	// Sinks: talk-loop teardown, registry Release, binding OnCallEnd (via
	// the leaf-12 ReleaseHook), childproc NoteCallEnd. Manager fires the
	// hook exactly once per ccid; each sink is idempotent under it.
	// Contact outcome collector (leaf 02): the voice attempts wait on
	// this map; the release hook is the single terminal-outcome source.
	w.outcomes = voice.NewOutcomeRegistry()
	manager.SetReleaseHook(func(ccid string, out voice.Outcome) {
		w.outcomes.Record(ccid, out)
		w.releaseCall(ccid, out)
	})

	// -- 8b. Structured call brief + commitments (leaf 04, C4/C7):
	// ADDITIVE observers on the answered + terminal lanes. The stub is
	// written at answer; the finalize (analyzer + idempotent store write
	// + C7 commitment filing) runs on a post-release goroutine, off the
	// hot path. The frozen releaseOnce funnel above is untouched. Fail-
	// soft throughout: nil analyzer or nil ledger store = stub stays /
	// filing skipped, never a release failure.
	wireBriefObservers(w, employee, manager, vlog.With("sub", "callbrief"))

	// -- 9. C1 frame router: frames from the child land on the right
	// call's talk loop; a setup frame registers a fresh loop.
	textServer.SetHandler(w.routeFrame)

	// -- 10. HTTP routes (leaf 10) with the splice runner closure.
	// Phone-only: without a telnyx key the Telnyx webhook/media endpoints
	// stay unserved, so no inbound phone call can ever reach the manager
	// (the phone leg stays fully disabled); the local leg needs no HTTP
	// route (it rides C2 audio pairs over SocketDir).
	if phoneEnabled {
		runner := w.spliceRunner()
		routes, err := commhttp.NewVoiceRoutes(manager, verify, commhttp.VoiceRoutesConfig{
			Enabled:      true,
			SpliceRunner: runner,
		}, vlog.With("sub", "routes"))
		if err != nil {
			if closeErr := employee.Close(); closeErr != nil {
				w.logger.Debug("voice wiring: employee close", "err", closeErr)
			}
			return nil, fmt.Errorf("voice wiring: routes: %w", err)
		}
		w.Routes = routes
	}

	// -- 10b. Messaging webhook routes (leaf 12, armed by leaf 03/02):
	// the SAME Ed25519 verifier as the voice routes (injected; no second
	// crypto impl). Consumer seams come from buildMessagingDeps: when
	// inbound_enabled AND a store handle was injected, OnInbound/On-
	// Finalized arm (store rows + sms.* bus fan-out + DLR resolve — the
	// D6 fix); the disabled posture (D3 golden) keeps the historical
	// Verify-only shape so the route stays byte-identical parse-and-ack.
	// The SMSAttempt reaches the OnFinalized closure through w.dlrSlot
	// (BuildContactChain arms it after WireVoice returns; gate tests can
	// inject Attempts directly into messagingArmingDeps). Disabled block
	// leaves the route unserved.
	if deps.Config.Voice.Messaging.Enabled {
		armed := deps.Config.Voice.Messaging.InboundEnabled && deps.MessagingStore != nil
		msgDeps := commhttp.MessagingWebhookDeps{
			// Issue #159: prefer the messaging-path verifier (its own
			// future-skew window); falls back to the shared voice
			// verifier when the daemon wiring built none.
			Verify: verify.MessagingVerify(),
		}
		if armed {
			consumer := buildMessagingDeps(messagingArmingDeps{
				Store:     deps.MessagingStore,
				Nonce:     deps.MessagingNonces,
				Bus:       deps.Bus,
				Attempts:  nil, // late-armed through w.dlrSlot (see above)
				Logger:    vlog.With("sub", "messaging-arming"),
				slot:      w.dlrSlot,
				replySlot: w.replySlot, // late-armed by BuildContactChain (leaf 04/02)
			})
			msgDeps.OnInbound = consumer.OnInbound
			msgDeps.OnFinalized = consumer.OnFinalized
			if consumer.Nonce != nil {
				msgDeps.Nonce = consumer.Nonce
			}
		}
		mr, err := commhttp.NewMessagingRoutes(msgDeps, vlog.With("sub", "messaging"))
		if err == nil {
			w.Messaging = mr
			if armed {
				vlog.Info("voice wiring: messaging webhook armed (inbound store + DLR resolve)",
					"nonce_dedupe", deps.MessagingNonces != nil)
			}
		} else {
			vlog.Warn("voice wiring: messaging routes degraded (route unserved)", "error", err)
		}
	}

	return w, nil
}

// telnyxBaseURL returns the API origin for telnyx.NewClient. Empty uses
// the telnyx default. The MEEPT_TELNYX_TEST_BASE_URL override exists for
// hermetic scratch-daemon gates (leaf 14 integration step 4); it is read
// from the process environment at boot, never from config, so a test
// override cannot leak into a production deployment. A plain env override,
// not a secret.
func telnyxBaseURL() string {
	return os.Getenv("MEEPT_TELNYX_TEST_BASE_URL")
}

// decodeTelnyxPublicKey decodes the base64 Ed25519 public key.
func decodeTelnyxPublicKey(b64 string) (ed25519.PublicKey, error) {
	if b64 == "" {
		return nil, fmt.Errorf("voice wiring: voice.telnyx_public_key is empty; routes would fail closed (configure the key from Telnyx Mission Control)")
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("voice wiring: voice.telnyx_public_key: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("voice wiring: voice.telnyx_public_key: got %d bytes, want %d", len(raw), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(raw), nil
}

// auditWriterAdapter adapts *auditlog.Store onto voice.AuditWriter (C9).
type auditWriterAdapter struct {
	store *auditlog.Store
}

// WriteAudit implements voice.AuditWriter. One canonical row per dial
// attempt, written BEFORE the POST by the dialer's own order.
//
// bughunt D10 (disclosure): the dialer hands this adapter the FULL
// normalized E.164 target, and the naive append put it verbatim into the
// hash chain — a permanent egress surface the tree's disclosure rule
// (contact-display master O1/O4, pinned here by publishCallEnded's
// CallerDisplay contract) restricts to contact name + last-4. The
// payload is sanitized BEFORE the append: `target` becomes the masked
// last-4 form ("•••NNNN"), `target_e164_len` records the digit count so
// the row stays attributable without carrying the number. The chain hash
// covers the sanitized payload, so the full number is unrecoverable from
// the stored row by construction.
func (a auditWriterAdapter) WriteAudit(ctx context.Context, row map[string]any) error {
	sanitized := make(map[string]any, len(row)+1)
	maps.Copy(sanitized, row)
	if target, ok := row["target"].(string); ok && target != "" {
		digits := dialAuditDigits(target)
		sanitized["target"] = dialAuditMaskedTarget(target)
		sanitized["target_e164_len"] = len(digits)
	}
	rec := auditlog.Record{
		Type:    "voice.dial",
		Payload: sanitized,
	}
	if emp, ok := row["employee_id"].(string); ok {
		rec.EmployeeID = emp
	}
	_, err := a.store.Append(ctx, rec)
	return err
}

// dialAuditDigits returns the digit-only content of a target number.
func dialAuditDigits(target string) string {
	digits := make([]rune, 0, len(target))
	for _, r := range target {
		if r >= '0' && r <= '9' {
			digits = append(digits, r)
		}
	}
	return string(digits)
}

// dialAuditMaskedTarget renders the operator-safe last-4 form of a
// target number ("•••5567"); fewer than five digits renders the whole
// digit tail (a non-sensitive degenerate case the display resolver's
// short-number rule shares).
func dialAuditMaskedTarget(target string) string {
	digits := dialAuditDigits(target)
	if len(digits) <= 4 {
		return digits
	}
	return "•••" + digits[len(digits)-4:]
}

// routeFrame is the C1 frame router (TextServer handler). Setup frames
// create a talk loop per call; prompt/interrupt/end frames route to the
// loop registered for that call_control_id.
func (w *VoiceWiring) routeFrame(f voice.Frame) {
	switch f.Event {
	case voiceframe.EventClipReady:
		// Child -> daemon result of one clip_render entry (leaf 02,
		// C3): {key, ok}. Pure observability — the store already has
		// (or lacks) the clip regardless of this frame, and a missing
		// clip falls through to live synth. DEBUG + the per-call
		// telemetry ring (nil-safe append, no new bus topic).
		ok := false
		if f.OK != nil {
			ok = *f.OK
		}
		w.logger.Debug("voice wiring: clip ready", "ccid", f.CallID, "key", f.Key, "ok", ok)
		// CP7: feed the prewarm readiness watch (nil when no prewarm waiter
		// is armed for this call id, which is every live call).
		w.prewarmNoteReady(f.CallID, f.Key)
		w.callEvents.Append(f.CallID, voice.EventInput{
			Kind:   "clip_ready",
			Reason: f.Key,
		})
	case voiceframe.EventSaid:
		// Hosted assistant speech marker (C-O3/A8, H24): the child relays
		// every FINAL hosted assistant transcript segment as a `said`
		// frame. Bookkeeping consumes final:true segments only (A3/R9:
		// mid-segment updates ride the same wire but never double-count;
		// the child's own echo window already carries partials).
		// (a) the ring row (name-bearing, mirroring the haru_said rows:
		// the Source attributes the VOICE so the operator can tell
		// hosted speech apart from a daemon say), (b) the cross-call
		// echo roster feed — the SAME voice.RecordSpoken the say choke
		// uses, so hosted speech stops self-triggering echoes on other
		// live calls (R9), and (c) the C-O9 omni-native assistant row,
		// delegated to the talk loop's current-turn NATIVE latch (the
		// said frame carries no turn_seq — voiceframe is F1-owned and
		// the shape is pinned {call_id,event:said,text,final}; the loop
		// correlates by turn state and honestly drops a final that
		// arrives after a newer turn superseded the native verdict).
		// A non-final segment is DEBUG-only. An old child never sends
		// the frame; an old daemon drops the unknown event silently.
		text := strings.TrimSpace(f.Text)
		if !f.Final || text == "" {
			w.logger.Debug("voice wiring: hosted said segment not final",
				"ccid", f.CallID, "final", f.Final)
			return
		}
		w.callEvents.Append(f.CallID, voice.EventInput{
			Kind:   f.Event,
			Text:   text,
			Words:  len(strings.Fields(text)),
			Source: "omni-hosted",
		})
		voice.RecordSpoken(f.CallID, text)
		w.loopsMu.Lock()
		saidLoop := w.loops[f.CallID]
		w.loopsMu.Unlock()
		if saidLoop != nil {
			saidLoop.NoteHostedSaidFinal(f.CallID, text)
		}
	case "omni_leg_closed":
		// Omni leg degrade (M25): the child's hosted session closed
		// mid-call (terminal EventClosed); the call continues on the
		// cascade fallback and the operator must SEE it instead of
		// reading child.log. Kind-only, C4 discipline (no text/paths/
		// error strings — the reason rides the Reason field only if the
		// emitter supplied one). The child-side emit + the voiceframe
		// const are F1's surface; the kind string is the frozen wire
		// contract, so the case names the literal. Renderers live in
		// internal/tui/omni_status.go + cmd/meept/voice.go + the Dart
		// voiceEventLine mirror (parity-pinned).
		w.callEvents.Append(f.CallID, voice.EventInput{
			Kind:   f.Event,
			Reason: f.Reason,
		})
	case "haru_leg_attached", "haru_duck_start", "haru_duck_end",
		"haru_inject_done", "haru_duck_cap_reengaged", "haru_resume",
		"haru_pool_unavailable":
		// Haru leg telemetry (plan 20261129-haru-voice-leg CH5; bughunt
		// 2026-11-30 H7 wiring half): the child emits the name-only
		// haru kinds as C1 frames - the event value IS the kind, and
		// the close reason (haru_resume only) rides the frame's Reason.
		// C4 discipline: names only, never text/paths/card material, so
		// both fields append to the operator ring verbatim. The frame
		// is CONSUMED here (the talk loop has no haru branch and must
		// never gain one - the leg's control plane lives child-side).
		// The renderer labels live in internal/tui/haru_status.go +
		// the Dart voiceEventLine mirror (parity-pinned); this site
		// only classifies.
		w.callEvents.Append(f.CallID, voice.EventInput{
			Kind:   f.Event,
			Reason: f.Reason,
		})
	case voiceframe.EventHaruSaid, voiceframe.EventSttDeaf, voiceframe.EventEchoDropped:
		// Voice speaker-attribution rows (additive): the child relays
		// Haru's self-text speech (haru_said — text IS the payload, the
		// same class every said/stt row rides; the C4 name-only rule
		// governs engine telemetry, not the model's spoken words), the
		// permanent STT-open failure (stt_deaf — the call is deaf, the
		// operator feed must say why instead of staying silent), and
		// one STT final dropped as a suspected agent echo
		// (echo_dropped — false-rejection visibility: the caller spoke,
		// the provenance gate said echo, the operator feed must show
		// what was lost instead of silence). The frames are CONSUMED
		// here (the talk loop has no branch for either). An old child
		// never sends them; a lookalike event value cannot classify
		// (the case names are exact constants).
		w.callEvents.Append(f.CallID, voice.EventInput{
			Kind:   f.Event,
			Text:   strings.TrimSpace(f.Text),
			Reason: f.Reason,
		})
	case voice.EventPlayed:
		// Child -> daemon end-of-turn AUDIO marker (turn-final drain fix):
		// the final byte of a last:true say stream left the child's .out
		// socket. Arm the live local splice's drain watch from this edge
		// (played-armed mode: nothing more can arrive for the turn, so the
		// fire is pending==0 + the SHORT final quiet window). The frame is
		// CONSUMED here — it never reaches the talk loop's frame queue.
		// No live splice (phone leg, plain local without the seam, torn
		// down) or a splice without the AudioDrained dep: silent no-op;
		// plain calls never gate a floor on this edge.
		if sp := voice.LocalSpliceFor(f.CallID); !sp.MarkFinalPlayed() {
			w.logger.Debug("voice wiring: played edge with no live drain watch",
				"ccid", f.CallID)
		}
		// F3: the first played edge releases any deferred clip prewarm
		// pass (voice.clip_prewarm_delay_ms > 0). The played edge is a
		// one-shot per call inside the gate, so later turns never re-arm
		// it. No-op when the knob is 0 (no call in the gate map).
		w.clipPrewarm.onPlayed(f.CallID)
	case voice.EventSetup:
		// bughunt 2026-11-07 voice F-6: idempotent setup, mirroring the
		// child's handleSetup ("setup for live call ignored"). Without the
		// guard a duplicate setup (child reconnect/replay) overwrote the
		// loop + loopCancel map entries: the replaced loop kept running
		// unreached (router looks up by map), received no frames, and its
		// silence timer eventually fired t.end -> managerHangup on the
		// CURRENT live call. The lost cancel func also leaked the ctx.
		//
		// bughunt A10: the ORIGINAL shape checked-then-inserted in TWO
		// separate critical sections. A hangup (releaseCall drops the map
		// entry + registry row) between them found no loop entry and the
		// setup armed a ZOMBIE talk loop on a dead call — the loop's
		// silence timers then fired managerHangup on the released id and
		// its registry row was already gone. The fix: build the loop and
		// resolve the instance OUTSIDE the lock, then make
		// check + insert + liveness-recheck ONE critical section. The
		// re-check consults the registry (releaseCall's Release runs
		// under the registry's own mutex, so a released call is absent
		// from Live()); a zombie arming is refused and the loop is never
		// registered, started, or sent keys.
		//
		// Setup carries the call identity the talk loop needs. The
		// registry instance was acquired at answer/dial time; find it.
		var inst voice.Instance
		for _, live := range w.Registry.Live() {
			if live.CallControlID == f.CallID {
				inst = live
				break
			}
		}
		if inst.CallControlID == "" {
			w.logger.Warn("voice wiring: setup for unknown call", "ccid", f.CallID)
			return
		}
		// Link half-duplex (turn-taking leaf): a link leg's registry
		// target resolves to its coordinator (pre-registered by
		// LinkManager.Open BEFORE the leg opened). Bound loops carry the
		// HoldPrompt/TurnState seams and side B suppresses its greeting
		// (single-greeting contract). A nil lookup = phone/plain-local =
		// the legacy uncoordinated construction, seams nil.
		coord, turnSide := w.linkTurns.Lookup(inst.Target)
		// Per-call acoustic profile (voice-peragent leaf 01): the
		// employee_leg row over the global [voice] block, resolved ONCE
		// here for the talk-loop knobs below.
		loopAcoustics := voice.ResolveAcoustics(w.cfg, inst.EmployeeID)
		// clip identity (plan 20261113-filler-clips leaf 04): the SAME
		// inputs the clip planner keys with (the shared
		// ResolveTTSIdentity helper), so clip_id-bearing say frames hit
		// exactly the store the planner renders into. An empty model is
		// a complete identity (qwen3 "server default"); an incomplete
		// identity (R4 gate b) => nil => no clip_id => today's frames
		// byte-identically.
		var clipIdent *voice.ClipIdentity
		{
			vcfg := w.currentVoiceCfg()
			tid := ResolveTTSIdentity(vcfg, inst.EmployeeID, inst.Leg, w.ttsRefHash(vcfg))
			if tid.Complete() {
				clipIdent = &voice.ClipIdentity{Vendor: tid.Vendor, Model: tid.Model, Voice: tid.Voice, RefHash: tid.RefHash}
			}
		}
		// ONE live [voice] snapshot per call (bughunt: supervisor/stream
		// gate disagreement). Recorded once here from currentVoiceCfg and
		// stamped on the loop ctx below; the CT5/CT7 gates, the supervisor
		// Check and the turn runner all read this SAME value for the life
		// of the call. A daemon.reloaded toggle applies to the NEXT call.
		gateSnap := w.resolveGateSnapshot()
		w.recordGateSnapshot(f.CallID, gateSnap)
		var holdPrompt func(voice.Instance, func()) bool
		var turnState func(ccid string, seq uint64, kind string)
		var backchannelGuard func(voice.Instance, string) bool
		suppressGreeting := false
		if coord != nil {
			holdPrompt = coord.HoldPromptFor(turnSide)
			turnState = coord.TurnStateFor(turnSide)
			// #129 T-HR6 child guard (link loops only; nil verdict-state
			// unless voice.hard_serialize is armed for this side).
			backchannelGuard = coord.BackchannelGuardFor(turnSide)
			suppressGreeting = coord.SuppressesGreeting(turnSide)
		}
		// Omni router wiring (plan 20261128-voice-omni-leg, leaf 04/03,
		// C-O7 + the 04/01 handoff items). The leg/admission chain
		// mirrors resolveOmniLeg EXACTLY (the child selects the hosted
		// leg on the same non-empty admitted omni_vendor — the loop
		// flag and the keys line can never disagree). A cascade call
		// (no ref, unresolvable, posture-skipped) leaves every omni
		// seam nil/zero: the loop constructs byte-identically to the
		// pre-omni shape (T1 cascade regression anchor).
		//
		// Router knobs resolve through voice.ResolveOmni (row > global >
		// default) — handoff (iii) is the RouterTimeoutMs passthrough
		// below. The Classify closure (auto mode) dials the daemon's
		// EXISTING classifier alias lane; nil client => nil closure =>
		// the loop's nil-seam fail-open (auto = NATIVE, never a stall).
		// The tool lane (handoff iv) executes through the daemon's real
		// tool registry; nil registry keeps the loop's echo-ack posture
		// (the gate's frozen behavior).
		//
		// Assistant-row dedupe (handoff i): the loop's registry rows are
		// the C-O9 rows of record on omni legs, so the per-call sink
		// wraps the real store with the binding-row suppressor and the
		// runner wraps turnRunnerFor with the RunTurn-window arm. The
		// suppression wrapper REPLACES the raw binding runner in the
		// loop's Turns dep — bindingTurnRunner semantics (gates, ctx
		// stamps, Binding.RunTurn) run unchanged inside (R2).
		omniActive := w.omniLegActive(w.currentVoiceCfg(), inst.EmployeeID, f.Text)
		omniProfile := voice.ResolveOmni(w.currentVoiceCfg(), inst.EmployeeID)
		omniTurns := turnRunnerFor(w.Employee.Binding, w.Employee.gates, inst)
		// Run-turn stamp (leaf 06/01 e2e finding, 04/03 handoff ii as
		// amended post-streaming-merge): BOTH legs register — the binding
		// row IS the C-O9 record for DIRECTOR turns on BOTH legs. Omni
		// legs stamp omni-injected (the streamed-say path never writes a
		// loop-side row — CT7 P4 — and the pre-streaming dedupe
		// suppression was RETIRED: it would drop the only row); cascade
		// legs stamp cascade. Release drops the stamp in releaseCall.
		if omniActive {
			voice.RegisterRunTurnSource(f.CallID, voice.TranscriptSourceOmniInjected)
		} else {
			voice.RegisterRunTurnSource(f.CallID, voice.TranscriptSourceCascade)
		}
		// Handoff (i) sink wrap RETIRED (post-streaming-merge, leaf 06/01):
		// the omniDedupeSink suppressed Binding.RunTurn's rows inside the
		// RunTurn window on the assumption the loop's playVerdict rows were
		// the record. The streamed-say path bypasses playVerdict entirely
		// and relies on the binding row (CT7 P4), so suppression now DROPS
		// the only DIRECTOR row. The per-call source stamps above keep the
		// provenance distinction instead; no dedupe sink is registered.
		var omniClassify func(prompt string) (bool, error)
		if omniActive {
			omniClassify = w.omniClassifyFor()
		}
		var omniToolExec func(ctx context.Context, callID, name, argsJSON string) string
		if omniActive {
			omniToolExec = w.omniToolExecFor(inst)
		}
		// A3/R9 nudge-deferral feed (bughunt 2026-12-11 F5/H24): on an
		// omni-accepted call the silence seam ORs the splice tail (local
		// legs) with the loop's hosted-said stamp — a NATIVE turn speaks
		// NO daemon say, so without the said feed the seam reports
		// silence while the hosted model is mid-sentence and the nudge
		// lands on top of it (the exact pre-omni worst case the
		// TalkDeps.AudioActive doc names). CASCADE/PHONE NON-OMNI calls
		// keep silenceAudioActiveFor EXACTLY (byte-identical; the
		// optional-seam mirror rule). loopRef is written before Run
		// starts (go-statement happens-before) and read only from the
		// silence-fire path.
		var omniLoopRef *voice.TalkLoop
		omniAudioSeam := silenceAudioActiveFor(inst.Leg)
		if omniActive {
			baseAudio := omniAudioSeam
			omniAudioSeam = func(ccid string, window time.Duration) bool {
				if baseAudio != nil && baseAudio(ccid, window) {
					return true
				}
				return omniLoopRef != nil && omniLoopRef.HostedSaidActive(window)
			}
		}
		// Call-opening lane (plan 20261130-voice-opening-prewarm, leaf 08
		// T6 + A10): the PURE VoiceOpeningLanes pools combined with the
		// resolved enabled flag (global voice.opening.enabled, row tri-state
		// override). A disabled lane yields nil pools and a nil classifier,
		// reproducing the legacy first-final loop exactly.
		openingCfg := &config.Config{Voice: w.currentVoiceCfg()}
		openingLines := openingLanesForCall(openingCfg, inst.EmployeeID)
		classifyAnswer := classifyAnswerForCall(openingCfg, inst.EmployeeID)
		// Tier-2 post-greeting line (leaf 08b, CP8): the personalized
		// inbound greeting, resolved to the SAME normalized text the
		// answer-time prewarm rendered and returned ONLY when its clip is
		// already in the store. An outbound dial (the dialer's own calls
		// share this setup path) and every miss case leave it empty, so
		// the loop's greeting block stays byte-identical to pre-08b.
		outboundCall := w.Manager != nil && w.Manager.IsOutbound(f.CallID)
		postGreeting := w.inboundPostGreetingLine(openingCfg.Voice, inst.EmployeeID, inst.Caller.Name, outboundCall)
		loop := voice.NewTalkLoop(voice.TalkDeps{
			Supervisor: w.supervisor,
			Turns:      omniTurns,
			// CT5 streaming gate (branch 02): create a fresh per-turn
			// sink on the talk loop's turn ctx when stream_reply is on
			// AND the supervisor is off (matrix P1, master.md:384). The
			// turn runner reads that same sink from the ctx to install
			// the agent delta callback.
			//
			// LIVE CONFIG (this fix): read the daemon.reloaded [voice]
			// snapshot via currentVoiceCfg, NOT the frozen construction
			// value. Both flags resolve PER CALL from the live snapshot,
			// so an operator toggling stream_reply / supervisor_enabled
			// takes effect on the NEXT call without a daemon restart.
			// Nil-safe (nil pointer resolves ON). The supervisor
			// disqualifier is UNCHANGED — supervisor on keeps the legacy
			// per-sentence-gated path (P1), never streamed sentences.
			StreamEnabled: w.streamEnabledForCall,
			// CT7 P2: install the SPOKEN-lane guard pre-check that internal/
			// voice cannot import on its own (voice must not import agent).
			// The predicate is agent.SpokenReplyViolation — the SAME detector
			// the completion path runs at voice_employee.go:873 — wrapped in
			// the TalkDeps.CheckSpokenText bool shape. Pure, cheap, idempotent.
			// The hook is consulted ONLY on the streamed path; with the
			// supervisor enabled or stream_reply=false no sink attaches, so
			// this field is inert and the golden wire shapes stay identical
			// (matrix P1). Keep it installed unconditionally so the off rows
			// can never accidentally gain a second guard decision.
			CheckSpokenText: func(text string) bool {
				_, trips := agent.SpokenReplyViolation(text)
				return trips
			},
			SessionFor: func(call voice.Instance) voice.SessionHandle {
				return w.sessionFor(call)
			},
			Binding: w.Employee.Binding,
			// Stored-transcript completeness (call local-9b2b7e4bdcf29778):
			// every scripted line the loop actually sent (greeting,
			// filler, silence nudge, fragment clarify, fallback,
			// farewell) appends an assistant row, so the end-of-call
			// transcript shows both sides as heard, not just the LLM
			// turn rows. Rides the binding's cancellation-resilient
			// AppendTranscript; errors log, never cut audio.
			RecordSpokenLine: func(ccid, text string) {
				if err := w.Employee.Binding.RecordSpokenLine(ccid, text); err != nil {
					w.logger.Debug("voice wiring: spoken-line transcript append", "ccid", ccid, "error", err)
				}
			},
			// Opening-branch HISTORY seam (CP3 step 5 gap): the branch
			// speaks a cached line INSTEAD of a turn, and the next turn's
			// prompt is rendered from the employee SESSION — which only
			// Binding.RunTurn wrote. Without this append the model never
			// sees that the agent already said the opening line and can
			// repeat or contradict it. The transcript row above stays the
			// only call-transcript write (no double row); this one rides
			// the Run turn's own persistence path (see
			// VoiceWiring.recordOpeningHistory).
			RecordOpeningHistory: func(ccid, callerText, line string) {
				w.recordOpeningHistory(ccid, inst, callerText, line)
			},
			Send:       textFrameSender{srv: w.TextServer}.Send,
			OnEnd:      func(ccid, reason string) { w.managerHangup(ccid, reason) },
			Logger:     w.logger.With("sub", "talk", "ccid", f.CallID),
			HoldPrompt: holdPrompt,
			TurnState:  turnState,
			// #129 T-HR6: link loops only (nil for plain local/phone —
			// coord is nil there), same seam discipline as HoldPrompt.
			BackchannelGuard: backchannelGuard,
			// Silence-clock audio awareness (self-talk fix, defect S1/S2,
			// call local-53b347f028f0a43f): LOCAL legs only - the
			// silence fire defers while this call's own reply/greeting
			// audio is still inside the window (splice tail: pump read +
			// paced client writes). The splice lookup is nil-safe (no
			// live splice = nothing audible). Phone legs (Leg zero value)
			// stay nil = the loop's silence path is byte-identical
			// (mirror rule of the link seams above: OPTIONAL seams only,
			// never wire link-era postures onto the phone lane).
			// Omni-accepted calls wrap this seam with the loop's
			// hosted-said stamp (omniAudioSeam above — byte-identical
			// to silenceAudioActiveFor on every NON-omni call, so the
			// cascade/phone lanes never gain behavior here; A3/R9).
			AudioActive:  omniAudioSeam,
			CallerActive: silenceCallerActiveFor(inst.Leg),
			// Operator telemetry (voice-events): append the loop's
			// dispatch/final/barge-in/ended events to the shared per-call
			// ring, polled via voice.local.events. Pure bookkeeping;
			// never gates the loop (the seam is nil-safe in voice).
			OnEvent: w.appendCallEvent,
			// Omni router seams (leaf 04/03): nil/zero on a cascade
			// call (see the block above — the pre-omni construction is
			// byte-identical). OmniLeg flips the loop's reply transport
			// to inject frames and arms the router at turn dispatch
			// (04/01); ToolExec is handoff (iv)'s real tool lane (nil =
			// the loop's frozen echo-ack); the config knobs ride below.
			OmniLeg:  omniActive,
			ToolExec: omniToolExec,
			// CP3/CP4 call-opening branch: nil on a disabled lane (legacy
			// first-final path byte-identical).
			ClassifyAnswer: classifyAnswer,
		}, voice.TalkLoopConfig{
			// Acoustic knobs resolve PER CALL through the call's
			// employee_leg row (voice-peragent leaf 01: row > global,
			// voice.ResolveAcoustics). The registry instance is the
			// authority for the employee id (acquire pinned it); an
			// employee with no row lands on the exact global values
			// the pre-leaf code read - zero-config = byte-identical.
			FillerLines:               w.cfg.Filler,
			GreetingLine:              w.cfg.GreetingLine,
			FallbackLine:              "I cannot confirm that yet.",
			MaxCallMinutes:            w.cfg.MaxCallMinutes,
			SilencePromptSeconds:      loopAcoustics.SilencePromptSeconds,
			SilencePromptLine:         loopAcoustics.SilencePrompt,
			SilenceHangupAfterSeconds: loopAcoustics.SilenceHangupAfterS,
			TurnTimeoutSeconds:        w.cfg.TurnTimeoutSeconds,
			FillerGrace:               time.Duration(loopAcoustics.FillerGraceMs) * time.Millisecond,
			SuppressGreeting:          suppressGreeting,
			// ConnectSentences: a reply is ONE connected utterance when
			// the supervisor gate is OFF (nothing to check per sentence
			// — splitting into separate TTS requests made qwen3 read each
			// sentence flat with 400-760 ms artificial gaps). When the
			// supervisor IS enabled the per-sentence path is mandatory.
			// LIVE CONFIG (this fix): resolve from the daemon.reloaded
			// snapshot (same as clipIdent above) so a supervisor toggle
			// takes effect on the next call setup without a restart. The
			// P1 posture is unchanged — supervisor on still forces the
			// per-sentence path.
			ConnectSentences: w.connectSentencesForCall(f.CallID),
			// FragmentClarify: speak this line instead of coldly running
			// the LLM turn when the caller trailed off into an unfinished
			// fragment (dispatched after fragment_confirm_ms with no
			// continuation). empty = legacy behavior.
			FragmentClarify: w.cfg.FragmentClarify,
			Lanes:           w.lanesFor(inst.EmployeeID),
			Identity:        clipIdent,
			// CP3 opening lane pools (class -> pool, "" = class-agnostic
			// fallback). nil = the lane is off (legacy loop).
			OpeningLines: openingLines,
			// CP8 tier-2 (leaf 08b): spoken right after the greeting,
			// empty unless the line is inbound, personalized, named and
			// already cached.
			PostGreetingLine: postGreeting,
			// Omni router knobs (leaf 04/03, handoff iii): resolved ONCE per
			// call through voice.ResolveOmni (employee_leg row > global
			// [voice] > contract default — the same chain the keys line's
			// omni_inject_mode rode). OmniRouterTimeoutMs is the classifier
			// budget PASSED THROUGH to the loop (handoff iii); OmniInjectMode
			// is the effective inject mode every inject frame carries;
			// OmniRouter + Classify arm the C-O7 auto policy. CASCADE
			// BYTE-IDENTITY: the values below are the resolved defaults on a
			// cascade call too, but the loop consults the router ONLY behind
			// deps.OmniLeg (talkloop routeHostedTurn dispatch site) — a
			// cascade leg never reaches it, so carrying the resolved policy
			// changes no cascade behavior (T1 cascade regression anchor
			// re-verified green). Classify is nil on cascade AND on an omni
			// call with no classifier client: the loop's nil-seam fail-open
			// (auto = NATIVE, the conversation never stalls).
			OmniInjectMode:      omniProfile.InjectMode,
			OmniRouter:          omniProfile.Router,
			OmniRouterTimeoutMs: omniProfile.RouterTimeoutMs,
			Classify:            omniClassify,
		})
		// Hand the AudioActive wrapper its loop (the hosted-said stamp
		// reader). Written here, BEFORE loop.Run spawns below (the
		// go-statement gives happens-before), and read only when the
		// silence seam fires — the wrapper never runs during construction.
		omniLoopRef = loop
		// H4 + A10: arm the per-call context and install the loop in ONE
		// critical section. releaseCall cancels the ctx so a released
		// call's talk loop exits promptly instead of self-reaping after
		// silence timers; loopContext owns the daemon-lifecycle parent.
		// The registry re-check inside the SAME section closes the A10
		// window: a releaseCall that ran (registry row dropped) before we
		// took loopsMu refuses the arming outright — no zombie loop, no
		// keys frame, no goroutine.
		w.loopsMu.Lock()
		if _, exists := w.loops[f.CallID]; exists {
			w.loopsMu.Unlock()
			w.logger.Debug("voice wiring: setup for live call ignored", "ccid", f.CallID)
			return
		}
		stillLive := false
		for _, live := range w.Registry.Live() {
			if live.CallControlID == f.CallID {
				stillLive = true
				break
			}
		}
		if !stillLive {
			w.loopsMu.Unlock()
			w.logger.Warn("voice wiring: setup raced a hangup; loop not armed",
				"ccid", f.CallID)
			return
		}
		w.loops[f.CallID] = loop
		loopCtx, loopCancel := context.WithCancel(w.loopContext(f.CallID))
		// Stamp the ONE resolved gate snapshot on the loop ctx. Every turn
		// (turnCtx derives from it) and every supervisor Check reads it, so
		// gate/runner/supervisor agree for the life of this call.
		loopCtx = withCallGateSnapshot(loopCtx, gateSnap)
		w.loopCancels[f.CallID] = loopCancel
		w.loopsMu.Unlock()
		if coord != nil {
			coord.Bind(turnSide, loop)
		}
		// Leaf 03 (C4): the extended keys frame goes out right after the
		// loop registers, once per call, on the setup goroutine. The
		// idempotency guard above returned on duplicate setups before
		// reaching this line, so a replayed setup never re-sends keys;
		// the unknown-ccid and raced-hangup returns also precede it
		// (refused setups send nothing). Send failure degrades inside
		// sendKeysFrame (warn, no teardown).
		w.sendKeysFrame(f.CallID, f.Text)
		// Leaf 02 (R4 gate (a) by construction): the setup frame just
		// arrived THROUGH the child's text connection, so a child is
		// live for this call. The clip planner pass rides the call's
		// own loop context (teardown = cancel) and runs async — the
		// keys frame and the talk loop above are never delayed by the
		// store diff. Gates (b)/(c) are checked inside.
		w.planClipsForCall(loopCtx, f.CallID, inst.EmployeeID, inst.Leg)
		go func() {
			// Talk loop lives for the call; Run returns at end (end
			// frame, timers) or when releaseCall cancels loopCtx. Run's
			// own error paths log; the goroutine cannot surface further.
			if runErr := loop.Run(loopCtx, inst); runErr != nil {
				w.logger.Debug("voice wiring: talk loop ended", "ccid", f.CallID, "err", runErr)
			}
			// Own the cancel either way: a self-ended loop releases its
			// context slot; a released loop was already cancelled.
			loopCancel()
			if coord != nil {
				// Half-duplex: the side is gone - release the peer's
				// parked prompt (it can no longer be answered by this
				// side going idle) and drop the dead loop reference.
				coord.Unbind(turnSide)
			}
			w.loopsMu.Lock()
			delete(w.loops, f.CallID)
			delete(w.loopCancels, f.CallID)
			w.loopsMu.Unlock()
		}()
		w.logger.Info("voice wiring: talk loop armed", "ccid", f.CallID, "employee_id", inst.EmployeeID)
	default:
		// turn-2 leaf 01: the local leg's AUDIO-plane barge-in trip.
		// The child's interrupt frame historically only reached the talk
		// loop (control plane); the live local splice was never latched,
		// so up to 64 already-read child chunks kept pacing the old
		// answer's tail toward the client. Latch + drain the splice's
		// outbound pump HERE, BEFORE the frame enters the loop queue
		// (the queue wait can be seconds; the resume on the next say
		// would otherwise pace the stale backlog out first). Phone legs
		// have no local splice (nil receiver -> no-op); a second trip
		// while latched is a no-op. The frame is still forwarded below:
		// the talk loop keeps sole ownership of the control plane
		// (draft cancel, clear frame to the child, binding publish,
		// telemetry) — the latch here emits none of those.
		//
		// BARGE-IN CONTRACT (2026-11-11): the ONE client ev-clear emit
		// site. After a SUCCESSFUL latch transition, push {"event":"clear"}
		// onto the call's <ccid>.c.ev lane so the CLI silences its
		// speakers within one oto callback (~20 ms): without this the
		// client keeps playing its SpeakerSink backlog (up to
		// liveMaxPendingAudioBytes = 375 ms) plus the last handed-off
		// burst (~375 ms) = the ~750 ms ghost-tail defect this closes
		// (audit 2026-11-11-voice-fix-regression-review defect 1). WHY
		// HERE, not talkloop.handleInterrupt: this is the true AUDIO-plane
		// edge — the splice's outbound stop and the client's speaker stop
		// must fire as ONE transition on the same goroutine, before the
		// frame queues behind the loop's turn work (the queue wait can be
		// seconds; a loop-side emit would inherit that latency). The
		// bool from LatchBargeIn keeps it one clear per latch (a
		// duplicate interrupt frame lands on an already-latched splice
		// and emits nothing). Emit is non-blocking by contract (100 ms
		// write deadline, drop-never-block): it can NEVER stall frame
		// routing. ClientAudio side of the contract: SpeakerSink.Clear()
		// had ZERO production callers before this commit - any refactor
		// must keep at least this emit -> sink.Clear path alive, and
		// drainLiveSpeaker must NOT flush a post-clear tail on EOF.
		if f.Event == voice.EventInterrupt {
			if voice.LocalSpliceFor(f.CallID).LatchBargeIn() {
				voice.ClientEventsFor(f.CallID).Emit(voice.ClientEvent{Event: voice.ClientEventClear})
			}
		}
		w.loopsMu.Lock()
		loop := w.loops[f.CallID]
		w.loopsMu.Unlock()
		if loop == nil {
			// Frames for a call without a loop (setup lost, or teardown
			// already ran): prompt/interrupt are dropped with a log; end
			// is a no-op (the manager owns teardown idempotency).
			w.logger.Debug("voice wiring: frame for call without talk loop", "ccid", f.CallID, "event", f.Event)
			return
		}
		// Operator telemetry (voice-events): a FINAL prompt frame landing
		// here is the mic-speech evidence - the transcript reached the
		// daemon BEFORE the talk loop's dispatch of the same text. Partials
		// (last != true) never record: they are preview traffic, and the
		// ring's "heard" line is the operator's "speech detected" signal.
		// The append rides the SUCCESSFUL enqueue (C-13): a frame the
		// full-queue default branch DROPS never reached the loop, so it
		// must never be recorded as heard - the telemetry would lie about
		// delivery. The enqueue itself stays non-gating (never blocks).
		if f.Event == voice.EventPrompt && f.Last != nil && *f.Last {
			// Dead-air reaper refresh (leaf 02): a caller-side turn event
			// resets that call's dead-air clock. The manager fans this to
			// the additive activity observers (one nil-check when no
			// reaper runs); the notify itself is pure bookkeeping.
			w.Manager.NotifyCallActivity(f.CallID)
			// Context warm (phase2 leaf 02): the imminent real turn
			// supersedes every pending/in-flight warm for this call —
			// abandon BEFORE the turn's request can race a zombie warm
			// for the provider lane. Nil-safe no-op when the feature
			// never registered a warmer (voice.context_warm=false).
			voice.RouteFinal(f.CallID)
			// Heard TEXT source: the RAW transcript rides From in
			// aggregation mode. From is read BEFORE the swap below moves
			// it into Text. The live line carries the full sentence.
			// A final with no From (legacy per-final mode, or an older
			// child) falls back to Text. An empty heard line would lie.
			heardText := f.From
			if heardText == "" {
				heardText = f.Text
			}
			select {
			case loop.Frames() <- f:
				w.callEvents.Append(f.CallID, voice.EventInput{
					Kind:  voice.EventKindHeard,
					Text:  strings.TrimSpace(heardText),
					Words: len(strings.Fields(heardText)),
				})
			default:
				w.logger.Warn("voice wiring: talk loop frame queue full", "ccid", f.CallID, "event", f.Event)
			}
			return
		}
		// Leaf 03 (T3 raw-capture) — AS-BUILT CONTRACT + DEAD ARM REMOVED
		// (bughunt 2026-11-25 A4-5). The child sends a FINAL prompt with
		// NORMALIZED transcript in Text and the RAW (un-normalized)
		// transcript in From; the frame rides to the talk loop UNMODIFIED
		// (the loop dispatches Text — the LLM turn runs on the normalized
		// text — and the daemon binding stores the RAW via the
		// WithRawTranscript ctx seam; AppendTranscript keeps RAW so eval
		// replays see the un-normalized audio transcript). The block that
		// used to follow this comment swapped From/Text on the daemon
		// side: it was unreachable (every final prompt RETURNS inside the
		// heard-text block above) AND inverted relative to its own comment
		// (the swap would have put RAW into Text, exactly what the loop
		// must not dispatch). Deleting it changes no behavior; a future
		// refactor must NOT re-add a swap here. The heard append above
		// reads From BEFORE the frame is forwarded (pinned by
		// TestRouteFrameHeardFallsBackToTextWhenFromEmpty). Partials keep
		// Text as-is (preview traffic) and carry no From payload.
		// Context warm (phase2 leaf 02): a PARTIAL prompt (last !=
		// true — the same shape the talk loop treats as preview
		// traffic) feeds the debounced warm lane. The identity fields
		// ride the registry instance (the acquire pinned the employee)
		// + the call's resolved session — the SAME (employee, session)
		// the imminent turn will run under. The faster path is a
		// pointer load + map write inside the warmer (the render and
		// the request run on its debounce goroutine, never here); with
		// no warmer registered (the disabled default) this whole branch
		// costs one atomic load.
		if f.Event == voice.EventPrompt && (f.Last == nil || !*f.Last) {
			if voice.ContextWarmRouting() != nil && w.Employee != nil {
				var warmInst voice.Instance
				for _, live := range w.Registry.Live() {
					if live.CallControlID == f.CallID {
						warmInst = live
						break
					}
				}
				if warmInst.CallControlID != "" {
					voice.RoutePartial(f.CallID, warmInst.EmployeeID, w.sessionFor(warmInst).ID, f.Text)
				}
			}
		}
		select {
		case loop.Frames() <- f:
		default:
			w.logger.Warn("voice wiring: talk loop frame queue full", "ccid", f.CallID, "event", f.Event)
		}
	}
}

// resolveGateSnapshot is the ONE [voice] snapshot resolution per call. It is
// called once at call setup and recorded on w.gateSnapshots; the stream gate,
// connected-utterance gate, supervisor Check and turn runner all read THAT
// record for the life of the call. A daemon.reloaded toggle therefore takes
// effect on the NEXT call, never mid-call — and the four consumers can never
// disagree about a live call's supervisor/stream posture.
func (w *VoiceWiring) resolveGateSnapshot() callGateSnapshot {
	vcfg := w.currentVoiceCfg()
	return callGateSnapshot{
		supervisorEnabled: vcfg.SupervisorEnabled,
		streamReplyOn:     vcfg.StreamReply == nil || *vcfg.StreamReply,
	}
}

// recordGateSnapshot stores the resolved snapshot under ccid at call setup.
func (w *VoiceWiring) recordGateSnapshot(ccid string, snap callGateSnapshot) {
	w.gateMu.Lock()
	if w.gateSnapshots == nil {
		w.gateSnapshots = make(map[string]callGateSnapshot)
	}
	w.gateSnapshots[ccid] = snap
	w.gateMu.Unlock()
}

// snapshotForCall returns the recorded snapshot for a live call. A miss
// (hand-built wirings that never armed a loop, or a test calling the gate
// directly) falls back to resolving the CURRENT live snapshot, which keeps
// the existing gate-reload tests byte-identical while production always
// goes through the recorded value.
func (w *VoiceWiring) snapshotForCall(ccid string) callGateSnapshot {
	w.gateMu.RLock()
	snap, ok := w.gateSnapshots[ccid]
	w.gateMu.RUnlock()
	if !ok {
		return w.resolveGateSnapshot()
	}
	return snap
}

// streamEnabledForCall is the CT5 streaming gate (matrix P1). It reads the
// per-call resolved [voice] snapshot recorded at call setup from the LIVE
// config, so a daemon.reloaded toggle takes effect on the next call. The
// supervisor disqualifier is DELIBERATE and shared (plan master.md:384):
// supervisor_enabled=true → stream inert, regardless of stream_reply.
func (w *VoiceWiring) streamEnabledForCall(call voice.Instance) bool {
	return w.snapshotForCall(call.CallControlID).streamEnabled()
}

// connectSentencesForCall is the CT7 connected-utterance gate: a reply is
// ONE utterance only while the supervisor is OFF. Reads the same per-call
// snapshot as the stream gate; supervisor on forces the per-sentence path.
func (w *VoiceWiring) connectSentencesForCall(ccid string) bool {
	return !w.snapshotForCall(ccid).supervisorEnabled
}

// recordOpeningHistory appends CP3's opening-branch exchange to the bound
// session so the NEXT turn's prompt history shows the agent already spoke
// the line (the gap the leaf-09 doc cross-check found: RecordSpokenLine
// writes the CALL transcript, while the prompt history is rendered from
// the employee SESSION). It reuses the Run turn's own persistence path,
// with no turn and no second transcript row:
//
//   - GetOrCreateWired + SessionConversation(sess.ConversationID): the
//     conversation RunOnce renders prompt history from (loop.go keys it by
//     conversation id; SessionConversation auto-vivifies, the documented
//     idiom for recording an exchange before any turn has run).
//   - loopTurnRunner.persistExchange: the SAME session_messages writer the
//     Run turn calls, with the caller's triggering utterance as the user
//     message and the spoken line as the assistant reply.
//
// Both appends are best-effort: a session/lookup miss logs and returns, so
// a lost history row can never cut the caller's audio. Nil employee stack
// (tests, unwired daemon) = no-op.
func (w *VoiceWiring) recordOpeningHistory(ccid string, inst voice.Instance, callerText, line string) {
	if w == nil || w.Employee == nil || w.Employee.streamRunner == nil {
		return
	}
	if strings.TrimSpace(line) == "" || strings.TrimSpace(callerText) == "" {
		return
	}
	runner := w.Employee.streamRunner
	if runner.mgr == nil || runner.template == nil {
		return
	}
	sess := w.sessionFor(inst)
	if sess.ID == "" || sess.ConversationID == "" {
		w.logger.Debug("voice wiring: opening-line history skipped: no bound session",
			"employee_id", inst.EmployeeID)
		return
	}
	loop, err := runner.mgr.GetOrCreateWired(sess.ID, runner.workingDir, runner.template)
	if err != nil {
		w.logger.Warn("voice wiring: opening-line history loop",
			"session_id", sess.ID, "error", err)
		return
	}
	// The caller's row belongs in the stored transcript too: the branch ran no
	// turn, so nothing else writes it (see Binding.RecordHeardLine). Errors
	// log and never cut audio; a duplicate is impossible because RunTurn is
	// the only other user-row writer and it did not run for this final.
	if err := w.Employee.Binding.RecordHeardLine(ccid, callerText); err != nil {
		w.logger.Debug("voice wiring: opening-line heard row", "ccid", ccid, "error", err)
	}

	if conv := loop.SessionConversation(sess.ConversationID); conv != nil {
		// Order matters: the caller's words are the prompt the line
		// answered, so the user message precedes the assistant one.
		conv.AddUserMessage(callerText)
		conv.AddAssistantMessage(line)
	} else {
		w.logger.Warn("voice wiring: opening-line history conversation", "session_id", sess.ID)
		// Keep the durable row write below: the store row is the
		// reload path even when the in-memory conversation is gone.
	}
	runner.persistExchange(sess.ID, callerText, line)
}

// sessionFor resolves the bound meept session for a call. The binding owns
// per-call state; the session handle comes from its resolve path via the
// call store's session id. A miss returns an empty handle (the turn runner
// errors with a nameable message, the call never panics).
func (w *VoiceWiring) sessionFor(call voice.Instance) voice.SessionHandle {
	if sid, ok := w.Employee.store.SessionIDFor(call.Target, call.EmployeeID); ok && sid != "" {
		// Identity duality (bughunt 2026-11-19 wave 4): the handle must
		// carry the session's REAL conversation id, not the session id in
		// both fields - a consumer trusting handle.ConversationID (the
		// turn runner's RunOnce accounting scope shape) would otherwise
		// key the wrong lane. The store lookup resolves the pair; a nil
		// store or a miss keeps the legacy sid/sid shape (the production
		// turn path re-resolves through the binding anyway).
		if w.sessions != nil {
			if sess := w.sessions.Get(sid); sess != nil && sess.ConversationID != "" {
				return voice.SessionHandle{ID: sid, ConversationID: sess.ConversationID}
			}
		}
		return voice.SessionHandle{ID: sid, ConversationID: sid}
	}
	return voice.SessionHandle{}
}

// loopContext returns the parent context for one call's talk loop: the
// daemon lifecycle context cancels every loop at shutdown. The per-call
// cancellation lives in loopCancels (armed in routeFrame, fired by
// releaseCall — audit H4).
func (w *VoiceWiring) loopContext(string) context.Context {
	if w.stopCancel != nil && w.stopCtx != nil {
		return w.stopCtx
	}
	return context.Background()
}

// managerHangup is the talk loop's OnEnd seam: the loop decided the call is
// over (max duration, silence, child end). The manager owns idempotent
// teardown; a plain hangup on a tracked id releases everything.
func (w *VoiceWiring) managerHangup(ccid, reason string) {
	// The carrier POST is best-effort and phone-led only: a nil seam (the
	// local-only boot with no telnyx key) skips it entirely - the manager
	// already owns teardown state. Without the guard, a self-reaped LOCAL
	// call (silence/max-call) whose talk loop fires managerHangup would
	// nil-deref the phone seam.
	if w.tel != nil {
		if err := w.tel.HangupCall(context.Background(), ccid); err != nil {
			// Best-effort carrier hangup; the manager already owns teardown
			// state. A failed POST leaves the leg to Telnyx's own timeout.
			w.logger.Debug("voice wiring: carrier hangup", "ccid", ccid, "err", err)
		}
	}
	w.Manager.FailOutcome(ccid, voice.OutcomeHangup, reason)
}

// spliceHangup is the splice's HangupFn seam (backpressure grace exceeded).
// It mirrors managerHangup (audit M4): the carrier POST kills the live
// phone leg, then FailOutcome runs the once-per-outcome release fan-out.
// The POST is best-effort — a failed call leaves the leg to Telnyx's own
// timeout while the daemon-side teardown still completes.
func (w *VoiceWiring) spliceHangup(ccid, reason string) {
	w.logger.Info("voice wiring: splice hangup", "ccid", ccid, "reason", reason)
	// The POST is best-effort and phone-led only; a nil seam (local-only
	// boot, no telnyx key) skips the carrier POST while the daemon-side
	// teardown still completes.
	if w.tel != nil {
		if err := w.tel.HangupCall(context.Background(), ccid); err != nil {
			w.logger.Debug("voice wiring: splice carrier hangup", "ccid", ccid, "err", err)
		}
	}
	w.Manager.FailOutcome(ccid, voice.OutcomeFailed, reason)
}

// holdPhoneCall registers the goal hold and starts the calls.db row for a
// live phone leg (inbound answer and outbound dial). Release is NOT taken
// here: Manager release hook -> ReleaseHook -> ReleaseForCall unlocks the
// per-employee mutex exactly once. Keeping AcquireCallHold's returned
// release func and also running the hook would be a second release attempt;
// the map-delete once-guard makes that a no-op, but the contract is
// hook-only, matching the local leg's Hold seam.
//
// Nil employee degrades to no ended-state (the pinned posture). OnCallStart
// failure is logged and does not fail the call (local-leg posture): without
// a live binding entry, OnCallEnd is a no-op and the row cannot reach ended,
// so the start has to land here — the phone leg had no other OnCallStart
// call site.
//
// fresh (fresh-session plan leaf 02): the caller resolves the per-call
// fresh-session flag from the voice config (voice.FreshSessionFor) and
// passes it through to the binding; false is byte-identical to the
// pre-leaf-02 shared-session behavior.
//
// gate (audit 2026-11-09 finding 1, optional variadic): set only by the
// ASYNC inbound path — the webhook spawn goroutine passes the call's hold
// gate. AcquireCallHold may block here for a FULL prior goal round; that
// is by design on this goroutine (not the webhook's). After the hold
// registers, the gate's released flag is re-checked: if the call
// terminal-fired while the hold pended, releaseCall's gate drop already
// ran BEFORE the ReleaseHook peek, so the hook saw an unregistered hold
// and skipped it — this side rolls the registration back instead
// (ReleaseForCall + OnCallEnd). Both sides are once-guarded (map delete +
// binding live check), so an interleaving where the hook DID see the
// registration makes the rollback a clean no-op. No gate = today's
// synchronous posture with no rollback check.
func holdPhoneCall(emp *VoiceEmployeeWiring, ccid, employeeID, number, direction string, fresh bool, gate ...*holdGate) {
	if emp == nil || ccid == "" || employeeID == "" {
		return
	}
	// NB: mu.Lock() below is the ONE place a long unbounded block is
	// legitimate on this stack — callers guarantee it is either the
	// webhook's decoupled goroutine (gate variant) or the dialer's own
	// goroutine (outbound). never hold any per-wiring lock across it
	// (mutexio).
	emp.AcquireCallHold(ccid, employeeID)
	if len(gate) > 0 && gate[0] != nil && emp.Binding != nil {
		if released, outcome := gate[0].releaseState(); released {
			// The call died while this hold pended and releaseCall's
			// hook-side teardown already skipped the (then-unregistered)
			// hold: no OnCallStart ran, so only the registration needs
			// rolling back. OnCallEnd is no-op-safe without a live
			// binding entry; run it anyway for the pathological
			// ordering where the start landed first.
			if emp.logger != nil {
				emp.logger.Info("voice wiring: phone hold rolled back — call released while the hold pended",
					"ccid", ccid, "outcome", outcome)
			}
			rollbackCtx, rbCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = emp.Binding.OnCallEnd(rollbackCtx, ccid, outcome)
			rbCancel()
			emp.ReleaseForCall(ccid)
			return
		}
	}
	if emp.Binding == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Day brief (leaf 03-voice/03): built through the wiring's shared
	// builder ONLY when the ledger store armed it (nil dayBriefFn = no
	// store = today's empty-brief posture, byte-identical). A build
	// failure is fail-soft: the call proceeds with an empty brief —
	// teardown/call paths never depend on ledger health.
	brief := voice.DayBrief{}
	if emp.dayBriefFn != nil {
		if b, err := emp.dayBriefFn(ctx, employeeID, number); err != nil {
			if emp.logger != nil {
				emp.logger.Warn("voice wiring: phone day brief build failed (continuing with an empty brief)",
					"ccid", ccid, "error", err)
			}
		} else {
			brief = b
		}
	}
	_, err := emp.Binding.OnCallStart(ctx, ccid, number, employeeID, direction, brief, fresh)
	if err != nil && emp.logger != nil {
		emp.logger.Warn("voice wiring: phone OnCallStart failed (call continues unbound)",
			"ccid", ccid, "direction", direction, "error", err)
	}
	// Second gate re-check AFTER the start (closes the narrow window where
	// releaseCall's drop + hook-side OnCallEnd landed between the pre-check
	// and b.calls registration — the hook would have skipped the then-
	// unbound row, and without this check the row strands 'live'). Both
	// rollback sinks are idempotent (heldCalls map-delete once-guard,
	// binding live check), so racing the hook again is a clean no-op.
	if len(gate) > 0 && gate[0] != nil && emp.Binding != nil {
		if released, outcome := gate[0].releaseState(); released {
			if emp.logger != nil {
				emp.logger.Info("voice wiring: phone call row rolled back — released during hold start",
					"ccid", ccid, "outcome", outcome)
			}
			endCtx, endCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = emp.Binding.OnCallEnd(endCtx, ccid, outcome)
			endCancel()
			emp.ReleaseForCall(ccid)
		}
	}
}

// livePhoneTarget returns the registry target for ccid, or "" when the
// slot is already gone. Outbound dial Acquires before Hold, so the
// normalized target is present for OnCallStart.
func livePhoneTarget(reg voice.Registry, ccid string) string {
	if reg == nil || ccid == "" {
		return ""
	}
	for _, inst := range reg.Live() {
		if inst.CallControlID == ccid {
			return inst.Target
		}
	}
	return ""
}

// appendCallEvent is the talk loop's OnEvent seam (voice-events operator
// telemetry): the shared per-call ring append. Nil-safe (a nil ring drops
// the event); pure bookkeeping, never I/O (mutexio-safe).
func (w *VoiceWiring) appendCallEvent(ccid string, in voice.EventInput) uint64 {
	return w.callEvents.Append(ccid, in)
}

// silenceAudioActiveFor builds the talk loop's AudioActive seam for one
// leg (self-talk fix, call local-53b347f028f0a43f). LOCAL legs read the
// live local splice's outbound tail (LocalSpliceFor is nil-safe; an
// unregistered ccid - splice ended - reports "not audible"). EVERY other
// leg (phone, signal; Leg zero value = phone) returns nil: the loop's
// silence path stays byte-identical, per the optional-seam mirror rule
// (non-link/non-local lanes must not gain new seams implicitly).
func silenceAudioActiveFor(leg string) func(ccid string, window time.Duration) bool {
	if leg != voice.LegLocal {
		return nil
	}
	return func(ccid string, window time.Duration) bool {
		return voice.LocalSpliceFor(ccid).TailActive(window)
	}
}

// silenceCallerActiveFor builds the talk loop's CallerActive seam for
// one leg. LOCAL legs read the live splice's inbound speech stamp.
// Every other leg returns nil so the phone silence path stays
// byte-identical.
func silenceCallerActiveFor(leg string) func(ccid string, window time.Duration) bool {
	if leg != voice.LegLocal {
		return nil
	}
	return func(ccid string, window time.Duration) bool {
		return voice.LocalSpliceFor(ccid).CallerSpeaking(window)
	}
}

// releaseCall is the Manager release hook fan-out. Order matters for
// observability, not correctness (each sink is once-guarded):
//  1. hold-gate drop (audit 2026-11-09 finding 1): mark the pending-hold
//     gate released and remove it BEFORE the ReleaseHook peek, so exactly
//     one side (the hook, or the hold goroutine's rollback) tears the
//     registration down when a hold was still pending on the mutex
//  2. C1 end frame (audit 2026-11-09 finding 10): the child learns the
//     call ended through the frame protocol, best-effort BEFORE the talk
//     loop is dropped and the transport closes
//  3. childproc NoteCallEnd (idle timer accounting)
//  4. talk-loop cancel (per-call ctx, audit H4 — the loop's Run select
//     sees ctx.Done and exits promptly, cancelling its in-flight turn
//     pipeline)
//  5. registry Release (frees the C8 slot + target)
//  6. binding OnCallEnd (leaf-12 ReleaseHook: call row + goal hold)
func (w *VoiceWiring) releaseCall(ccid string, outcome voice.Outcome) {
	// Per-call timing overrides die with the call: resolve the employee
	// from the registry BEFORE Release drops the row, then delete the
	// keyed entry. Idempotent on unknown calls (a release for a call
	// with no override costs one map miss).
	for _, inst := range w.Registry.Live() {
		if inst.CallControlID == ccid {
			w.deleteCallTimingOverride(inst.EmployeeID)
			break
		}
	}
	if w.Employee != nil && w.Employee.gates != nil {
		w.Employee.gates.drop(ccid, string(outcome))
	}
	// Guided intake (leaf 05): the call's confirm state dies with the
	// call — a replayed outcome or a new call on a recycled ccid can
	// never inherit a confirmation.
	clearIntakeSession(ccid)
	// Gate snapshot (bughunt: supervisor/stream-gate agreement): drop the
	// per-call [voice] snapshot with the call so a recycled ccid never
	// inherits a previous call's supervisor/stream posture.
	w.gateMu.Lock()
	delete(w.gateSnapshots, ccid)
	w.gateMu.Unlock()
	// Run-turn stamp (handoff ii, leaf 06/01): the per-call cascade
	// stamp dies with the call (a recycled ccid never inherits it).
	voice.UnregisterRunTurnSource(ccid)
	// Context warm (phase2 leaf 02): tear the call's warm state down
	// entirely — pending debounce timer stopped, in-flight warm's ctx
	// cancelled, session entry deleted. Nil-safe no-op with no warmer
	// registered; idempotent on unknown ccids (a release for a call
	// that never received a partial costs one map miss).
	voice.RouteEnd(ccid)
	// F3: drop any deferred clip prewarm state for the released call so
	// a late timer never fires into a torn-down loop. The pass closure
	// is already bound to the (now cancelled) loop ctx, but forgetting
	// avoids holding it until the delay elapses. Nil-safe no-op.
	w.clipPrewarm.forget(ccid)
	w.sendEndFrame(ccid, outcome)
	w.ChildProc.NoteCallEnd(ccid)

	w.loopsMu.Lock()
	loop := w.loops[ccid]
	cancel := w.loopCancels[ccid]
	delete(w.loops, ccid)
	delete(w.loopCancels, ccid)
	w.loopsMu.Unlock()
	// Operator telemetry (voice-events): the call_ended line normally
	// comes from the talk loop's own end() (rich reason, endOnce-guarded).
	// A call that never armed a loop AND never recorded anything (a dial
	// failure before setup, a no-answer reaper) gets its terminal here
	// instead, so every ring-visible call has a named end. The probe is
	// HasRing (C-20): "no ring" must mean never-created, not FIFO-EVICTED
	// - a Since/!found probe resurrects an evicted call's ring with a
	// synthetic call_ended, inflating the live-ring map with dead calls.
	if loop == nil && !w.callEvents.HasRing(ccid) {
		w.callEvents.Append(ccid, voice.EventInput{
			Kind:   voice.EventKindCallEnded,
			Reason: string(outcome),
		})
	}
	if loop == nil {
		// The loop's frames channel is not closed here (close would race
		// a concurrent routeFrame send); the drop from the map stops
		// delivery, and the loop's own end path reaps it. Prompt frames
		// after release are dropped by the router's unknown-call branch.
	} else {
		w.logger.Debug("voice wiring: talk loop dropped from map on release", "ccid", ccid)
	}
	// H4: cancel the per-call context AFTER the map drop. The loop's
	// deferred cleanup re-runs cancel (idempotent) when Run returns; a
	// cancel racing loop setup is impossible — releaseCall only sees a
	// ccid after the manager tracks the call, and the loop arms its ctx
	// at the setup frame, which strictly precedes any terminal event.
	if cancel != nil {
		cancel()
	}

	w.Registry.Release(ccid)
	// A4-2 (bughunt 2026-11-25): Employee.ReleaseHook runs the call-brief
	// LLM (<=5 s) + OnCallEnd DB writes (<=5 s) + the relay read (<=5 s)
	// — and on the phone leg its caller is Telnyx's WEBHOOK goroutine
	// (comm/http HandleCallEvent -> fireRelease -> this hook), where that
	// blocking is exactly the shape the repo forbids for the spawn seam
	// (internal/voice/AGENTS.md release fan-out: stalling HandleCallEvent
	// pins the carrier webhook until Telnyx times the POST out and
	// redelivers). Move the whole hook off the request goroutine onto one
	// bounded worker per release, keeping the documented event ordering
	// intact INSIDE the goroutine (ReleaseHook teardown -> voice.call.ended
	// publish). releaseWg is the join Stop runs before the stores close,
	// so the drain/Stop contract ("no stranded live rows after Stop",
	// D2) still holds synchronously for anything waiting on Stop.
	w.releaseWg.Add(1)
	go func() {
		defer w.releaseWg.Done()
		w.Employee.ReleaseHook(ccid, outcome)
		w.publishCallEnded(ccid, outcome)
	}()
}

// sendEndFrame ships the C1 end frame (finding 10: teardown parity — the
// child used to learn release only through socket EOF; internal/voicechild
// handleEnd tears the pipeline down on this frame). Frame contract per
// internal/voice/AGENTS.md: byte-exact JSON line, call_id carried, `last`
// OMITTED for end (nil pointer, not explicit false). Reason carries the
// terminal outcome so child logs name why the call ended.
//
// Best-effort by contract: TextServer.Send fails fast when no child is
// connected (it never queues, unlike SendRaw's child-readiness wait), and
// a write error means the transport is already dead — either way the
// failure is logged and the release fan-out continues. It must NEVER
// block or fail teardown: socket EOF remains the fallback signal.
func (w *VoiceWiring) sendEndFrame(ccid string, outcome voice.Outcome) {
	if w.TextServer == nil || ccid == "" {
		return
	}
	if err := w.TextServer.Send(voice.Frame{
		CallID: ccid,
		Event:  voice.EventEnd,
		Reason: string(outcome),
	}); err != nil {
		w.logger.Debug("voice wiring: end frame not delivered (child gone; socket EOF is the fallback)",
			"ccid", ccid, "outcome", string(outcome), "err", err)
	}
}

// publishCallEnded publishes voice.call.ended (typed topic, WS class
// event, payload {call_id, employee_id, caller_name, caller_display,
// direction, outcome, duration_ms}). The registry's live snapshot supplies
// the identity fields; a released ccid is gone from it, so the payload
// degrades to call_id + outcome (never an error). Best-effort: a nil bus
// drops it. DISCLOSURE (contact-display O1/O4): the raw caller number is
// NEVER published on this egress surface — the boundary resolver renders
// the contact name (CallerName) plus the operator-safe last-4 display form
// (CallerDisplay); an unknown or unresolved number still carries at most
// its last four digits.
func (w *VoiceWiring) publishCallEnded(ccid string, outcome voice.Outcome) {
	if w.Employee == nil {
		return
	}
	ev := CallEndedEvent{CallID: ccid, Outcome: string(outcome)}
	for _, inst := range w.Registry.Live() {
		if inst.CallControlID == ccid {
			ev.EmployeeID = inst.EmployeeID
			info := w.resolveDisplay(context.Background(), inst.Target)
			ev.CallerName = info.Name
			ev.CallerDisplay = info.Display
			break
		}
	}
	if w.bus != nil {
		bus.PublishT(w.bus, TopicVoiceCallEnded, "voice", ev)
	}
	w.logger.Info("voice call ended", "call_id", ccid, "outcome", ev.Outcome,
		"employee_id", ev.EmployeeID, "caller_display", ev.CallerDisplay)
}

// CallEndedEvent is the typed payload of voice.call.ended.
//
// DISCLOSURE RULE (contact-display master O1/O4, FROZEN): this payload is
// an EGRESS surface — it identifies the caller by resolved contact name
// (CallerName) and the operator-safe last-4 form (CallerDisplay). The raw
// E.164 number field was REMOVED: no bus/WS/relay consumer routed on it
// (verified by survey at leaf 02). Nothing beyond a 4-digit tail may ever
// be added to this shape.
type CallEndedEvent struct {
	CallID        string `json:"call_id"`
	EmployeeID    string `json:"employee_id,omitempty"`
	CallerName    string `json:"caller_name"`
	CallerDisplay string `json:"caller_display"`
	Direction     string `json:"direction,omitempty"`
	Outcome       string `json:"outcome"`
	DurationMs    int64  `json:"duration_ms,omitempty"`
}

// TopicVoiceCallEnded is the typed voice.call.ended declaration (the
// started event fires from the binding's OnCallStart path via the progress
// topic; ended carries the terminal outcome here).
var TopicVoiceCallEnded = bus.NewTopic[CallEndedEvent]("voice.call.ended")

// sendOpenFrame sends the C1 open frame (local-leg plan CL1) for ccid.
// The leg comes from the registry instance (leaf 06); provider selection
// follows CL4 precedence (local-leg config falls back to global, empty
// stays empty). The child-native codec (L16@16k, the C2 chunk format) is
// always the open frame codec - the NEGOTIATED wire codec belongs to the
// splice, not to the child.
func (w *VoiceWiring) sendOpenFrame(ccid string) error {
	f := voice.Frame{
		CallID:     ccid,
		Event:      voice.EventOpen,
		Codec:      telnyx.DefaultCodec.BidirectionalCodec,
		SampleRate: telnyx.DefaultCodec.SamplingRate,
		Direction:  "inbound",
		From:       w.cfg.FromNumber,
	}
	if w.Manager != nil && w.Manager.IsOutbound(ccid) {
		f.Direction = "outbound"
	}
	for _, inst := range w.Registry.Live() {
		if inst.CallControlID != ccid {
			continue
		}
		f.To = inst.Target
		// CL4 resolver: per-call employee defaults (voice.employee_leg)
		// over per-leg config over provider default. The registry leg is
		// authoritative for THIS call (acquire pinned it; ResolveLeg is
		// for acquire-time, not send-time).
		p := voice.ResolveProfile(w.cfg, inst.EmployeeID, "", inst.Leg)
		f.SttVendor = p.SttVendor
		f.SttModel = p.SttModel
		f.TtsVendor = p.TtsVendor
		f.TtsModel = p.TtsModel
		f.TtsVoice = p.TtsVoice
		if inst.Leg == voice.LegLocal {
			f.Local = true
			// Per-employee override (voice-peragent leaf 01): the
			// employee_leg row's barge_in_rms beats the global
			// voice.local.barge_in_rms; nil inherits byte-identically.
			f.BargeInRms = voice.ResolveBargeInRms(w.cfg, inst.EmployeeID)
		}
		break
	}
	return w.TextServer.Send(f)
}

// spliceRunner builds the leaf-10 SpliceRunner closure: RunSplice for this
// call with a per-call AudioPair under the manager's per-call context.
func (w *VoiceWiring) spliceRunner() func(context.Context, string, commhttp.WebSocketConn, commhttp.StartFrame) error {
	return func(ctx context.Context, ccid string, conn commhttp.WebSocketConn, start commhttp.StartFrame) error {
		w.ChildProc.NoteCallStart(ccid)
		audio, err := voice.NewAudioPair(voice.SocketDir(), ccid)
		if err != nil {
			w.logger.Error("voice wiring: audio pair", "ccid", ccid, "error", err)
			return err
		}
		defer audio.Close()

		// bughunt voice-sidecar local leg (CL1): open the call on the child
		// BEFORE splicing. The child creates its pipeline, dials the C2 pair
		// this runner splices, and answers with the setup frame routeFrame
		// arms the talk loop on. Without this frame the child never builds a
		// pipeline, so no setup ever arrives, so no loop arms - the omission
		// that kept every production call on stub audio. Failure is warn-and-
		// continue (degrade, not fail - mirrors the supervisor philosophy): a
		// call must not die because an optional arm frame failed to send.
		if err := w.sendOpenFrame(ccid); err != nil {
			w.logger.Warn("voice wiring: open frame send failed", "ccid", ccid, "error", err)
		}

		// Codec is the child-native config (legacy wiring field, default
		// L16@16k). CodecWire (audit H2) is the NEGOTIATED wire codec
		// from the media start frame: the splice transcodes wire <-> child
		// through it (PCMU negotiated => mulaw both directions) while the
		// child's C2 chunks stay L16 s16le@16k. Empty (no encoding in the
		// start frame) falls back to Codec.
		var cfg voice.SpliceConfig
		cfg.Codec.BidirectionalCodec = telnyx.DefaultCodec.BidirectionalCodec
		cfg.Codec.SamplingRate = telnyx.DefaultCodec.SamplingRate
		if start.Encoding != "" {
			cfg.CodecWire.BidirectionalCodec = start.Encoding
			cfg.CodecWire.SamplingRate = start.SampleRate
			// bughunt 2026-11-07 voice F-3: the echoed sample rate must
			// MATCH what the transcode path assumes, or the splice
			// silently mis-resamples. The path is codec-selected ONLY:
			// L16 passes bytes through and everything downstream
			// (640-byte "20 ms" chunks, silence fill, pacing) assumes
			// 16 kHz; PCMU is 8 kHz with explicit up/downsample. An
			// L16@8000 negotiation would play at double speed with
			// half-length chunks; a PCMU@16000 would double-decode.
			// Refuse the mismatched media leg instead of shipping
			// corrupted audio (the SpliceRunner error ends the call
			// path; the caller hears the carrier's failure, not noise).
			switch start.Encoding {
			case "L16":
				if start.SampleRate != 0 && start.SampleRate != 16000 {
					err := fmt.Errorf("voice wiring: negotiated wire codec %s@%d is unsupported (L16 must be 16000)", start.Encoding, start.SampleRate)
					w.logger.Error("voice wiring: wire rate mismatch", "ccid", ccid, "error", err)
					return err // deferred audio.Close() tears the pair down
				}
			case "PCMU":
				if start.SampleRate != 0 && start.SampleRate != 8000 {
					err := fmt.Errorf("voice wiring: negotiated wire codec %s@%d is unsupported (PCMU must be 8000)", start.Encoding, start.SampleRate)
					w.logger.Error("voice wiring: wire rate mismatch", "ccid", ccid, "error", err)
					return err // deferred audio.Close() tears the pair down
				}
			}
		}

		return voice.RunSplice(ctx, ccid, cfg, voice.SpliceDeps{
			TelnyxWS: conn,
			Audio:    audio,
			Text:     rawFrameSender{srv: w.TextServer},
			HangupFn: func(hangupCcid, reason string) {
				w.spliceHangup(hangupCcid, reason)
			},
			CancelDraftFn: func(cancelCcid string) {
				w.loopsMu.Lock()
				loop := w.loops[cancelCcid]
				w.loopsMu.Unlock()
				if loop != nil {
					// Media-side barge-in (Telnyx interrupt): same drop
					// contract as a child interrupt frame.
					loop.HandleBargeIn(cancelCcid)
				}
			},
			Logger: w.logger.With("sub", "splice", "ccid", ccid),
		})
	}
}

// Start brings the text server up and registers the voice_call tool via the
// toolprov provider seam. Called from Components.Start AFTER the loop
// machinery runs (the tool registration needs the dialer, which needs the
// employee stack).
//
// TextServer.Start is a lifetime-blocking method (it waits on ctx.Done), so
// it runs on its own goroutine bound to the wiring's stop context; this
// function waits only for the listener to accept (the socket file appears)
// before returning, so Components.Start stays synchronous and a bind
// failure still fails the boot.
func (w *VoiceWiring) Start(ctx context.Context, registerTool func(dial builtin.DialerFunc, agentID builtin.AgentIDFunc)) error {
	w.stopCtx, w.stopCancel = context.WithCancel(ctx)
	// Dead-air call reaper (leaf 02, T4): phone-led only — the reaper
	// probes Telnyx, so it is meaningless without the carrier client.
	// A NEGATIVE knob (interval or max minutes) explicitly disables it;
	// 0 takes the frozen defaults (interval 30s / dead air 60s / max 30m).
	// Runs on its own goroutine bound to the daemon lifecycle ctx, stopped
	// by reaperCancel at Stop.
	if w.tel != nil && (w.cfg.ReaperIntervalS >= 0 || w.cfg.ReaperMaxCallMinutes >= 0) {
		reaperCtx, reaperCancel := context.WithCancel(ctx)
		w.reaperCancel = reaperCancel
		// Status rides the CONCRETE *telnyx.Client (the standalone
		// CallStatusChecker is satisfied by *Client, not by the narrow
		// CallController interface the wiring carries — the manager's
		// client field is the same instance).
		var status voice.CallStatusChecker
		if w.telClient != nil {
			status = w.telClient
		}
		go w.Manager.RunReaper(reaperCtx, voice.ReaperConfig{
			Status:      status,
			Errors:      w.Employee.store,
			Interval:    time.Duration(w.cfg.ReaperIntervalS) * time.Second,
			DeadAir:     time.Duration(w.cfg.ReaperDeadAirS) * time.Second,
			MaxDuration: time.Duration(w.cfg.ReaperMaxCallMinutes) * time.Minute,
		})
		w.logger.Info("voice reaper started",
			"interval_s", w.cfg.ReaperIntervalS,
			"dead_air_s", w.cfg.ReaperDeadAirS,
			"max_call_minutes", w.cfg.ReaperMaxCallMinutes)
	}
	srvErr := make(chan error, 1)
	go func() { srvErr <- w.TextServer.Start(w.stopCtx) }()
	// Wait for the socket file (listener bound) or a bind failure.
	deadline := time.Now().Add(5 * time.Second)
	for {
		select {
		case err := <-srvErr:
			return fmt.Errorf("voice wiring: text server: %w", err)
		default:
		}
		if _, err := os.Stat(w.textSocketPath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			w.stopCancel()
			return fmt.Errorf("voice wiring: text server socket %s never appeared within 5s", w.textSocketPath)
		}
		time.Sleep(5 * time.Millisecond)
	}
	w.logger.Info("voice wiring: text server armed")
	// Plain-HTTP loopback listener (voice.loopback_plain_addr, leaf 10 T6;
	// audit HIGH: previously a dead knob with no production caller). Rides
	// w.stopCtx so VoiceWiring.Stop's cancel shuts it down with the rest of
	// the subsystem. A refused address fails the boot loudly.
	if err := w.startPlainListener(w.stopCtx); err != nil {
		return err
	}
	if registerTool != nil {
		registerTool(w.dialForTool(), w.agentIDForTool())
	}
	// Clip planner reload watch (leaf 02): subscribe daemon.reloaded so
	// a config reload re-plans lane pools for live calls. Nil-safe (no
	// bus / no planner on hand-built test wirings = no subscription).
	w.startClipReloadWatch()
	return nil
}

// dialForTool adapts the dialer onto the voice_call tool seam (and, per
// issue #208, onto the voice.dial RPC seam - one function so the tool
// path and the RPC path can never drift in gate behavior).
func (w *VoiceWiring) dialForTool() builtin.DialerFunc {
	// Same underlying signature; the conversion is the type bridge the
	// two named seam types (builtin.DialerFunc / rpc.VoiceDialFunc) need
	// so both surfaces share ONE closure.
	return builtin.DialerFunc(w.dialSeam())
}

// dialSeam is the shared outbound-dial closure: the phone-leg-disabled
// refusal plus voice.Dialer.Dial (which owns the frozen gate order:
// allowlist/cap -> audit -> effects reservation -> registry -> DialOut,
// CP7 prewarm dispatch after every gate). Both dial surfaces - the
// voice_call tool and voice.dial (issue #208) - call THIS, so the gate
// order has exactly one call site outside internal/voice.
func (w *VoiceWiring) dialSeam() rpc.VoiceDialFunc {
	return func(ctx context.Context, employeeID, target, requestID string) (string, error) {
		// Phone leg disabled (local-only boot, no telnyx key): the dialer
		// is nil, so an outbound phone dial refuses cleanly instead of a
		// nil-deref panic.
		if w.Dialer == nil {
			return "", fmt.Errorf("voice: phone leg disabled (no telnyx_api_key); outbound dial refused")
		}
		// No idempotency key from the caller: mint one (the voice_call
		// tool's posture) so the effects ledger always has a stable key.
		if requestID == "" {
			requestID = id.Generate("voicedial-")
		}
		res, err := w.Dialer.Dial(ctx, voice.DialRequest{
			EmployeeID: employeeID,
			Target:     target,
			RequestID:  requestID,
		})
		if err != nil {
			return "", err
		}
		return res.CallControlID, nil
	}
}

// agentIDForTool resolves the calling employee from the executor context.
func (w *VoiceWiring) agentIDForTool() builtin.AgentIDFunc {
	return func(ctx context.Context) string { return agentIDFromContext(ctx) }
}

// openContactDisplayStore opens the daemon-owned contacts.db handle for
// the caller-display resolver (components.go voice block, contact-display
// leaf 02). It reads the SAME database file the contact chain uses
// (contact_wiring.go's path convention); the store's WAL + busy_timeout
// pragmas make the concurrent handles safe. Fail-soft by contract: any
// error logs a WARN and returns nil — the seam stays unwired and every
// egress surface renders the unknown-caller form (a display nicety must
// never fail the boot).
func openContactDisplayStore(logger *slog.Logger) *contact.SQLiteStore {
	if logger == nil {
		logger = slog.Default()
	}
	baseDir := config.MeeptPath("contact")
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		logger.Warn("caller display: contact store dir unavailable; display resolver unwired", "error", err)
		return nil
	}
	store, err := contact.NewStore(filepath.Join(baseDir, "contacts.db"))
	if err != nil {
		logger.Warn("caller display: contact store open failed; display resolver unwired", "error", err)
		return nil
	}
	return store
}

// Stop tears the stack down in dependency order: live calls first (each
// release fires the release-hook fan-out — end frame, talk-loop cancel,
// registry release, binding OnCallEnd, per-call brief — so terminal call
// rows land while the call store is still open), then the signal sidecar,
// the child (it holds the text socket connection), the text server
// listener, and finally the stores.
//
// bughunt D2 (HIGH): Stop previously went straight to w.Employee.Close()
// with live calls untouched — their release hooks then wrote terminal call
// rows into a CLOSED store (rows stranded 'live' + sql.ErrConnDone). The
// pre-close drain below drives every live call through the release funnel
// BEFORE any store closes.
//
// The Signal sidecar stops after the drain (its client holds a signal-cli
// socket conn, not the C1 socket — but the order keeps the leg's call
// paths quiesced before the shared transport closes).
func (w *VoiceWiring) Stop(ctx context.Context) {
	if w == nil {
		return
	}
	stopCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Context warm (phase2 leaf 02): unregister this wiring's warmer
	// from the process-global route seam — but ONLY if the live
	// registration is ours (a reload hands the next VoiceWiring its own
	// warmer before this Stop runs; clearing that would silently kill
	// the new subsystem's warm lane). In-flight warms die with the
	// subsystem ctx at stopCancel below.
	if w.contextWarmer != nil && voice.ContextWarmRouting() == w.contextWarmer {
		voice.SetContextWarmRouting(nil)
	}
	// Stop the reaper FIRST (leaf 02): its sweep must not release calls
	// while the drain below is running the funnel itself.
	if w.reaperCancel != nil {
		w.reaperCancel()
	}
	w.drainLiveCalls(stopCtx)
	// A4-2: join the off-webhook release-hook workers BEFORE the stores
	// close below — the hook writes calls.db (OnCallEnd/ended row) and the
	// brief ledger, and the D2 contract ("no stranded live rows after
	// Stop", pinned by the drain tests) must still hold synchronously for
	// anything waiting on Stop. Bounded per hook by its own 5 s contexts;
	// the wait rides stopCtx's remaining budget only in the sense that a
	// wedged hook surfaces via the stop-timeout Warn below, never hangs
	// Stop forever: join on a channel with the stop budget.
	done := make(chan struct{})
	go func() { w.releaseWg.Wait(); close(done) }()
	select {
	case <-done:
	case <-stopCtx.Done():
		w.logger.Warn("voice wiring: stop budget exceeded waiting for release hooks",
			"budget", "10s")
	}
	StopSignalLeg(stopCtx, w.Signal)
	if w.ChildProc != nil {
		if err := w.ChildProc.Stop(stopCtx); err != nil {
			w.logger.Warn("voice wiring: child stop", "error", err)
		}
	}
	if w.stopCancel != nil {
		w.stopCancel() // unblocks the TextServer.Start lifetime goroutine
	}
	if w.TextServer != nil {
		w.TextServer.Close()
	}
	if w.Employee != nil {
		if err := w.Employee.Close(); err != nil {
			w.logger.Warn("voice wiring: call store close", "error", err)
		}
	}
	if w.displayStore != nil {
		// Contact-display store (leaf 02): owned via
		// WireVoiceDeps.ContactDisplayStore (components.go opened it).
		if err := w.displayStore.Close(); err != nil {
			w.logger.Warn("voice wiring: display contacts store close", "error", err)
		}
	}
	w.logger.Info("voice wiring: stopped")
}

// drainLiveCalls terminates every live call before the stores close. Each
// registry row is driven through the manager's once-per-ccid release
// funnel (FailOutcome -> releaseOnce -> fireRelease -> the release hook),
// which runs SYNCHRONOUSLY: end frame to the child, talk-loop ctx cancel,
// registry release, binding OnCallEnd (the terminal call-row write), and
// the per-call ledger brief all complete before FailOutcome returns — so
// every terminal row lands while the call store is still open. Unknown
// ids (loop self-reaped between the snapshot and the drain) are idempotent
// no-ops per the manager contract. ctx is honored only by the downstream
// hooks' own bounded contexts; the drain itself never blocks on it
// (releaseCall never waits on this caller).
func (w *VoiceWiring) drainLiveCalls(ctx context.Context) {
	if w.Manager == nil || w.Registry == nil {
		return
	}
	live := w.Registry.Live()
	if len(live) == 0 {
		return
	}
	ccids := make([]string, 0, len(live))
	for _, inst := range live {
		ccids = append(ccids, inst.CallControlID)
	}
	sort.Strings(ccids)
	w.logger.Info("voice wiring: draining live calls before store close",
		"count", len(ccids))
	for _, ccid := range ccids {
		w.Manager.FailOutcome(ccid, voice.OutcomeHangup, "daemon shutdown")
	}
}

// voiceSupervisorChatter resolves the C6 gate's fast-model seam for the
// components.go call site (audit M1). voice.supervisor_model is honored in
// WireVoice itself (via deps.SupervisorChatterClient, the
// createAuxiliaryLLMClientWithResolver resolution path shared with the
// classifier chain); when the model ref is empty, unresolvable, or no
// factory was injected, this returns the classifier client - else the main
// LLM client - as the legacy fallback. nil when neither exists (the gate
// then runs disabled - NewSupervisor logs it once).
func voiceSupervisorChatter(c *Components) voice.SupervisorChatter {
	if c == nil {
		return nil
	}
	if c.ClassifierClient != nil {
		return &chatterAdapter{client: c.ClassifierClient}
	}
	if c.LLMClient != nil {
		return &chatterAdapter{client: c.LLMClient}
	}
	return nil
}

// chatterAdapter adapts *llm.Client onto voice.SupervisorChatter (one
// fixed-shot ask).
type chatterAdapter struct {
	client *llm.Client
}

// Ask implements voice.SupervisorChatter.
func (a *chatterAdapter) Ask(ctx context.Context, prompt string) (string, error) {
	resp, err := a.client.Chat(ctx, []llm.ChatMessage{
		{Role: llm.RoleUser, Content: prompt},
	})
	if err != nil {
		return "", err
	}
	return resp.Content, nil
}

// voiceSupervisorDecider is the C2b decide-seam adapter (jev-voice-
// supervisor leaf 04): a thin voice.SupervisorDecider over the RESOLVED
// supervisor ModelConfig whose decision_type is "systemone". Each
// DecideSpeak is ONE C1 systemone question through llm.SystemOneNoul —
// the SAME transport DecisionClient.askSystemOne rides, so the wire shape
// can never fork — with the C4 policy framing (state preamble + "may the
// assistant speak" question, criteria per master.md). Infra-call posture
// (no ledger, no alias health, no slot gate, single attempt, ctx-bounded)
// is owned by the transport. The gate's own timeout budget bounds the
// call via its Check ctx.
type voiceSupervisorDecider struct {
	cfg    *llm.ModelConfig
	logger *slog.Logger
}

// C4 policy framing (master.md, verbatim) lives as the SINGLE pinned
// constant voice.defaultSupervisorPolicy in internal/voice/supervisor.go
// (leaf 05 relocation): this adapter consumes it via
// voice.DefaultSupervisorPolicy() and MUST NOT re-declare the strings —
// the decide-path request state carries the preamble verbatim from that
// one source.

// DecideSpeak implements voice.SupervisorDecider: P(speak this sentence)
// from one systemone forward pass.
func (d *voiceSupervisorDecider) DecideSpeak(ctx context.Context, sentence string) (float64, error) {
	// Leaf 05: the C4 preamble rides the request state VERBATIM from the
	// single pinned source (voice.defaultSupervisorPolicy).
	pol := voice.DefaultSupervisorPolicy()
	return llm.SystemOneNoul(ctx, d.logger, d.cfg,
		pol.State,
		"noul",
		pol.Question+" Sentence: "+sentence,
		pol.CriteriaTrue,
		pol.CriteriaFalse,
	)
}

// deciderChatterAdapter lets a SupervisorDecider ride the existing
// SupervisorChatter injection seam: the gate's Check() interface-checks
// the chatter for voice.SupervisorDecider and finds the decider behind
// the Ask-shaped wrapper. Ask is never called on it (Check takes the
// probability path first); it exists purely so NewSupervisor keeps its
// existing signature and the nil-chatter posture is unchanged.
type deciderChatterAdapter struct {
	decider voice.SupervisorDecider
}

// Ask satisfies voice.SupervisorChatter; unreachable in production
// (Check honors the decider before any Ask) and fails closed if it ever
// were.
func (a *deciderChatterAdapter) Ask(_ context.Context, _ string) (string, error) {
	return "", fmt.Errorf("decider-shaped supervisor chatter has no text Ask path")
}

// resolveVoiceSupervisorModelConfig resolves the voice-side
// voice.supervisor_model ref (alias or provider/model) to its ModelConfig
// WITHOUT constructing a client: alias resolution through the shared
// resolver (read-only Peek-style; no rotation perturbation), then the
// direct provider/model ref. Nil = unresolvable.
func resolveVoiceSupervisorModelConfig(c *Components, modelRef string, logger *slog.Logger) *llm.ModelConfig {
	if modelRef == "" {
		return nil
	}
	if c != nil && c.LLMResolver != nil {
		if mc := c.LLMResolver.ResolveRef(modelRef); mc != nil {
			return mc
		}
	}
	if c != nil && c.ModelsConfig != nil {
		return resolveModelRef(c.ModelsConfig, modelRef, logger)
	}
	return nil
}

// ---- wiring adapters ----

// turnRunnerFor adapts the binding onto voice.TurnRunner for ONE call:
// Binding.RunTurn(ctx, ccid, text) keys per-call state by call_control_id
// (leaf-12 contract), and the returned runner also stamps the calling
// employee's id onto the turn context so a voice_call executed DURING the
// call is attributable to this employee (the turn ctx reaches tool
// execution unbroken through RunOnce -> executeToolCalls -> Execute).
//
// gates (audit 2026-11-09 finding 1): for ASYNC-held inbound calls the
// runner awaits the call's goal-hold gate before the FIRST employee turn,
// so the per-employee serialization the synchronous hold provided is
// preserved even though the hold now runs off the webhook goroutine. A
// nil tracker or a never-armed ccid (outbound leg, local leg, sync-
// degraded wirings) is an immediate no-op.
func turnRunnerFor(b *voice.Binding, gates *holdTracker, inst voice.Instance) voice.TurnRunner {
	return bindingTurnRunner{b: b, gates: gates, inst: inst}
}

type bindingTurnRunner struct {
	b     *voice.Binding
	gates *holdTracker
	inst  voice.Instance
}

// Run implements voice.TurnRunner.
func (r bindingTurnRunner) Run(ctx context.Context, _ voice.SessionHandle, prompt string) (string, error) {
	if r.gates != nil && !r.gates.await(ctx, r.inst.CallControlID) {
		// The call released while the hold was still pending (or the
		// turn ctx was otherwise cancelled): never start an employee
		// turn for a dead call.
		return "", ctx.Err()
	}
	turnCtx := context.WithValue(ctx, employeeIDContextKey{}, r.inst.EmployeeID)
	// Caller-authz (leaf 02): the caller identity rides EVERY turn ctx
	// alongside the employee stamp. The stamp is unconditional — a zero
	// Info is a legal "voice turn, caller unresolved" mark (enforcement
	// distinguishes stamped-zero from absent; never-stamped is only
	// possible off the voice path).
	//
	// Local-leg callers are trusted by construction: the caller is the
	// operator at this machine, there is no carrier/E.164 identity and
	// no unapproved-stranger threat model. Force the approved + known bits
	// so the step-1c caller gate is inert and full tool use works for a
	// local call. Phone/signal callers keep their resolved contact identity
	// — unknown numbers stay gated by voice.unapproved_caller_allowed_tools.
	// Detect the leg via the explicit Instance.Leg field (the zero value is
	// "phone"); NEVER a "local:" target-prefix heuristic.
	caller := r.inst.Caller
	if r.inst.Leg == voice.LegLocal {
		caller.Approved = true
		caller.Known = true
	}
	turnCtx = callerid.With(turnCtx, caller)
	// Guided intake (leaf 05): the ccid rides the turn ctx (the
	// intake_save tool's callID seam keys the confirm state by it), and
	// the caller-turn boundary advances the confirm state machine — a
	// save demanded last turn becomes confirmable THIS turn (the
	// uptractor turn-count rule: one full caller exchange between the
	// read-back and the commit).
	turnCtx = WithIntakeCCID(turnCtx, r.inst.CallControlID)
	advanceIntakeTurn(r.inst.CallControlID)
	return r.b.RunTurn(turnCtx, r.inst.CallControlID, prompt)
}

// employeeIDContextKey scopes the calling-employee stamp on turn contexts
// (dedicated struct key, repo SA1029 pattern).
type employeeIDContextKey struct{}

// textFrameSender adapts *TextServer (Frame-typed Send) onto the talk
// loop's Send func seam.
type textFrameSender struct {
	srv *voice.TextServer
}

func (s textFrameSender) Send(f voice.Frame) error { return s.srv.Send(f) }

// rawFrameSender adapts *TextServer onto voice.TextSender (the splice's
// raw-byte seam): frames are encoded to C1 JSON lines before the send.
type rawFrameSender struct {
	srv *voice.TextServer
}

// Send implements voice.TextSender.
func (s rawFrameSender) Send(raw []byte) error {
	f, err := voice.DecodeFrame(raw)
	if err != nil {
		return fmt.Errorf("voice wiring: decode frame for child: %w", err)
	}
	return s.srv.Send(f)
}

// agentIDFromContext resolves the calling employee's id from the tool
// execution context. The stamp is written by turnRunnerFor (the voice
// turn path); an absent scope returns empty (the tool then refuses with a
// nameable error - a dial is attributable only to an employee).
func agentIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(employeeIDContextKey{}).(string); ok {
		return v
	}
	return ""
}

// ---- inbound caller resolution (caller-authz leaf 02) ----

// callerResolveBudget bounds the answer-time identity lookup. Resolution
// rides the INBOUND ANSWER path but must never delay it: the budget is
// generous for a local sqlite read and tiny against ringing timeouts, and
// an expiry degrades to the same fail-soft Info{Number} as any error.
const callerResolveBudget = 2 * time.Second

// callerResolverSlot is the late-bound resolver seam. The spawn closure
// (the inbound answer site) is constructed inside WireVoice, BEFORE the
// contact chain exists (BuildContactChain runs over the live wiring, so
// the contacts.db handle arrives after WireVoice returns). The slot lets
// the answer site read the resolver at CALL time — components.go arms it
// via VoiceWiring.SetCallerResolver — without a pointer-capture-order
// hazard. A zero slot (never armed) reads fail-soft.
type callerResolverSlot struct {
	mu       sync.Mutex
	resolver voice.CallerResolver
}

func (s *callerResolverSlot) set(r voice.CallerResolver) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resolver = r
}

func (s *callerResolverSlot) get() voice.CallerResolver {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resolver
}

// SetCallerResolver arms the inbound caller-authz resolver (components.go
// calls it after the contact chain builds). Nil-safe on a nil wiring/slot;
// re-setting replaces the resolver (the daemon arms exactly once at boot).
func (w *VoiceWiring) SetCallerResolver(r voice.CallerResolver) {
	if w == nil {
		return
	}
	w.caller.set(r)
}

// daemonCallerResolver builds the voice.CallerResolver over the contact
// store (contacts.db is the system of record, decision O2). A nil store is
// tolerated: the resolver degrades to the fail-soft Number-only Info with a
// WARN per call (never-wired posture, pinned by the gate).
func daemonCallerResolver(store *contact.SQLiteStore, logger *slog.Logger) voice.CallerResolver {
	if logger == nil {
		logger = slog.Default()
	}
	return &contactCallerResolver{store: store, logger: logger.With("sub", "caller-resolver")}
}

type contactCallerResolver struct {
	store  *contact.SQLiteStore
	logger *slog.Logger
}

// ResolveCaller implements voice.CallerResolver. Fail-soft by contract:
// every lookup failure (nil store, db error, expired budget) returns
// callerid.Info{Number} with a WARN and a NIL error - the answer path has
// no failure branch to take (decision O1: gate actions, never answering).
// An unknown number is NOT an error: Known=false, Name="", Approved=false
// (decision O2), the Number-only Info.
func (r *contactCallerResolver) ResolveCaller(ctx context.Context, e164 string) (callerid.Info, error) {
	number := voice.NormalizeE164(e164)
	info := callerid.Info{Number: number}
	if r.store == nil {
		r.logger.Warn("daemon: caller resolver has no contact store; fail-soft unapproved caller")
		return info, nil
	}
	rec, found, err := r.store.LookupByPhone(ctx, number)
	if err != nil {
		// Includes the expired/cancelled answer budget: same fail-soft.
		r.logger.Warn("daemon: caller lookup failed; fail-soft unapproved caller", "err", err)
		return info, nil
	}
	if !found {
		return info, nil
	}
	info.Name = rec.DisplayName
	info.Approved = rec.VoiceApproved
	info.Known = true
	return info, nil
}
