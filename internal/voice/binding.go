package voice

// Employee phone binding (leaf 12): one meept session per (number,
// employee), the day brief injected once per call, per-call turn running,
// transcript persistence, and progress events. internal/voice stays
// dependency-free (it must never import internal/agent, internal/session,
// or internal/employee), so the binding works over three narrow interfaces
// the daemon wiring adapts (internal/daemon/voice_employee.go).
//
// SEAM CHOICES (documented per the leaf):
//   - Session lookup: lookup-by-NAME via the session store's List() query
//     using the stable name "voice:<employee>:<number>" (the leaf's
//     preferred option; no new session column). The daemon adapter sets
//     the name at create time via UpdateName and binds employee_id via the
//     existing Store.SetEmployeeID.
//   - Brief injection: per-call prompt PREFIX on the FIRST turn only,
//     through RunOnce's userMessage argument. The alternatives were
//     rejected against GetOrCreateWired semantics: hook-registry
//     injection does not work because ConfigSnapshot shares the template
//     hookRegistry across clones (and RunSessionStart transforms are
//     discarded by the loop's blank-identifier handling of transform
//     messages), and SetContextInjector
//     mutates the shared/cached loop. A first-turn prefix injects exactly
//     once per call, mutates NO shared loop state, survives concurrent
//     sessions by construction, and persists the brief into the session
//     message history (the on-call record of what the employee knew).
//   - Goal hold: NOT here. The binding is per-call mechanics; the
//     goal-round hold/release lives in internal/daemon/voice_employee.go,
//     which owns the employee-manager reference internal/voice may not
//     take.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// Progress event kinds for voice.call.progress.
const (
	ProgressKindPrompt    = "prompt"
	ProgressKindSay       = "say"
	ProgressKindInterrupt = "interrupt"
)

// CallDirection values for the call store rows.
const (
	DirectionIncoming = "incoming"
	DirectionOutgoing = "outgoing"
)

// SessionName is the stable per-(employee, number) session NAME used for
// lookup-by-name. It is a session identity key, never an id: session_id
// and conversation_id remain the store's identifiers (the review
// checklist's resolve-BOTH-ids rule is honored by carrying both in
// SessionHandle).
func SessionName(employeeID, number string) string {
	return "voice:" + employeeID + ":" + number
}

// FreshSessionName is the per-call session NAME used when a call opens a
// fresh session (voice.fresh_session_per_call, fresh-session plan leaf 02).
// The shape deliberately differs from SessionName ("voice " spaces vs
// "voice:" colons), so a fresh session can NEVER satisfy the shared
// (employee, target) lookup on a later call - fresh calls do not
// snowball, shared calls never collide with them.
func FreshSessionName(employeeID, ccid string) string {
	return "voice " + employeeID + " " + ccid
}

// SessionHandle carries BOTH identity keys of the bound meept session
// (session_id and conversation_id are distinct; new code handles both).
// EmployeeID is the call's bound employee id: the daemon turn runner
// stamps that employee's definition (persona + constitution) onto the
// session loop before each turn. Empty = no binding (template persona).
type SessionHandle struct {
	ID             string
	ConversationID string
	EmployeeID     string
}

// SessionStore is the narrow session-store seam (lookup-by-name, create,
// rename, employee bind). The daemon wiring adapts session.Store onto it
// (internal/daemon/voice_employee.go sessionStoreAdapter); internal/voice
// never imports internal/session. The List projection is the lookup-by-
// name input: sessions carry BOTH identity keys.
type SessionStore interface {
	Create(name string) (SessionHandle, error)
	List() ([]NamedSession, error)
	UpdateName(sessionID, name string) error
	SetEmployeeID(sessionID, employeeID string) error
	// SetOrigin stamps the C1 creation origin (session-origin-views
	// leaf 02) on a freshly minted row. The daemon adapter delegates to
	// session.Store.SetOrigin; internal/voice keeps its no-import seam.
	SetOrigin(sessionID, origin string) error
}

// originVoice mirrors session.OriginVoice (C1). internal/voice must not
// import internal/session (seam rule above), so the value is pinned here
// and the e2e gate (session-origin-02) asserts the row carries it.
const originVoice = "voice"

// NamedSession is the projection of a stored session the name lookup
// needs. It carries both identity keys.
type NamedSession struct {
	ID             string
	Name           string
	ConversationID string
	EmployeeID     string
}

// TurnRunner executes one employee turn on a resolved session. The daemon
// adapter wraps agent.Manager.GetOrCreateWired + loop.RunOnce with
// session persistence (the ChatHandler.persistExchange seam: RunOnce does
// NOT persist by itself). internal/voice never imports internal/agent.
type TurnRunner interface {
	Run(ctx context.Context, sess SessionHandle, prompt string) (reply string, err error)
}

// ProgressEvent is the typed payload of the voice.call.progress bus topic
// (one stable shape -> typed Topic[T], WS class "event", never
// chat_message).
type ProgressEvent struct {
	CallID     string    `json:"call_id"`
	EmployeeID string    `json:"employee_id"`
	Kind       string    `json:"kind"` // prompt | say | interrupt
	At         time.Time `json:"at"`
}

// ProgressPublisher is the bus seam; the daemon adapter publishes through
// bus.PublishT on the typed voice.call.progress topic.
type ProgressPublisher interface {
	PublishProgress(ev ProgressEvent)
}

// BindingDeps wires the binding. Stores/publisher may be nil only when
// the corresponding call path is unreachable; a nil transcript store is
// an error at NewBinding (every call must record).
type BindingDeps struct {
	Calls    CallStoreT
	Sessions SessionStore
	Turns    TurnRunner
	Progress ProgressPublisher
	Logger   *slog.Logger
	// SendSay is the OPTIONAL raw frame sender (C2, bughunt 2026-12-04):
	// when wired, the RunTurn completion path drains the turn's pending
	// adapter-guard retraction edge (ClearFrameFrom) and sends the clear
	// frame that retires the aired prefix audio — the same shape the talk
	// loop's wasGuarded handoff produces for a mid-stream trip. Nil (every
	// caller without a live wire: tests, transports without a text
	// socket) keeps the pre-C2 bytes; the edge consumption stays log-only
	// there, which is the documented degradation, never a behavior change
	// on lanes that cannot emit frames at all.
	SendSay func(Frame) error
}

// CallStoreT is the call-record seam (the concrete *CallStore satisfies
// it; tests may fake it). Named to avoid a self-referential type alias.
type CallStoreT interface {
	Start(ctx context.Context, rec CallRecord) error
	End(ctx context.Context, callID string, outcome string) error
	AppendTranscript(ctx context.Context, callID string, line TranscriptLine) error
	TodayTranscripts(ctx context.Context, number string) ([]CallTranscript, error)
	SessionIDFor(number, employeeID string) (string, bool)
}

// Binding runs one call: resolve-or-create the session, inject the day
// brief once, run turns, persist the transcript, publish progress. All
// mutable state is per-call; the Binding itself is lock-free shared.
type Binding struct {
	deps   BindingDeps
	logger *slog.Logger

	mu    sync.Mutex
	calls map[string]*callState // call_control_id -> per-call state

	// resolveMu serializes resolveSession per (employee, number) pair so
	// two concurrent calls for the same pair cannot both miss the name
	// lookup and create two sessions (the leaf-14 -race gate exposed the
	// double-create: the winner of the rename leaves the loser's session
	// unresolvable, and the test pins ONE session id for the pair).
	resolveMu sync.Mutex
}

// callState is one live call's binding state.
type callState struct {
	callID     string
	number     string
	employeeID string
	session    SessionHandle
	brief      string // rendered PromptBlock; injected on the first turn only
	briefUsed  bool
}

// NewBinding constructs the binding.
func NewBinding(deps BindingDeps) (*Binding, error) {
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.Calls == nil || isNilTyped(deps.Calls) {
		return nil, errors.New("voice binding: call store is required")
	}
	if deps.Sessions == nil || isNilTyped(deps.Sessions) {
		return nil, errors.New("voice binding: session store is required")
	}
	if deps.Turns == nil || isNilTyped(deps.Turns) {
		return nil, errors.New("voice binding: turn runner is required")
	}
	return &Binding{
		deps:   deps,
		logger: deps.Logger,
		calls:  make(map[string]*callState),
	}, nil
}

// isNilTyped guards typed-nil pointers stored in interface fields (repo
// typed-nil rule).
func isNilTyped(v any) bool {
	switch t := v.(type) {
	case *CallStore:
		return t == nil
	case nil:
		return true
	default:
		return false
	}
}

// OnCallStart resolves or creates the ONE meept session per
// (number, employee), binds employee_id on it, records the call row, and
// registers per-call state. The brief itself is injected lazily on the
// first RunTurn (the caller supplies it once here).
//
// SEAM CHOICE (fresh-session plan leaf 02): the per-call fresh flag rides
// a trailing variadic bool — the same least-invasive shape as
// LocalLeg.Open's voiceOverride — so every EXISTING caller compiles and
// behaves byte-identically when it is omitted or false. When
// freshSession[0] is true the (employee,target) lookup is skipped
// entirely and a NEW session named FreshSessionName(employeeID, ccid) is
// created, so the call's turns never append to the shared conversation
// (the session-snowball fix). The calls.db row, the goal hold, and the
// release fan-out are unchanged: they key off ccid, never off session
// resolution.
func (b *Binding) OnCallStart(ctx context.Context, ccid, number, employeeID, direction string, brief DayBrief, freshSession ...bool) (string, error) {
	if ccid == "" {
		return "", errors.New("voice binding: call control id is required")
	}
	var sess SessionHandle
	var err error
	if len(freshSession) > 0 && freshSession[0] {
		sess, err = b.createFreshSession(employeeID, ccid)
	} else {
		sess, err = b.resolveSession(employeeID, number)
	}
	if err != nil {
		return "", err
	}
	if err := b.deps.Calls.Start(ctx, CallRecord{
		CallID:     ccid,
		Number:     number,
		EmployeeID: employeeID,
		Direction:  direction,
		SessionID:  sess.ID,
	}); err != nil {
		return "", err
	}

	b.mu.Lock()
	b.calls[ccid] = &callState{
		callID:     ccid,
		number:     number,
		employeeID: employeeID,
		session:    sess,
		brief:      brief.PromptBlock(),
	}
	b.mu.Unlock()

	// Omni turn-row registry (C-O9/A8, plan 20261128-voice-omni-leg):
	// publish the call's transcript sink so the TalkLoop's omni turn
	// bookkeeping (user row at dispatch, assistant row even when the A8
	// guard drops a stale inject) lands in the SAME AppendTranscript
	// store the binding's RunTurn rows use. Unregistered on call end.
	RegisterTurnTranscript(ccid, b.deps.Calls)

	b.logger.Info("voice call bound to session",
		"ccid", ccid, "number", number, "employee_id", employeeID,
		"session_id", sess.ID, "conversation_id", sess.ConversationID)
	return sess.ID, nil
}

// RunTurn runs the caller's utterance as one employee turn on the bound
// session: the first turn carries the day brief as a prompt prefix
// (injected exactly once per call), the reply and both sides are appended
// to the call transcript, the exchange is persisted to the session, and
// progress events publish per final prompt (kind "prompt"). Allowed-say /
// interrupt progress events are published by the talk loop via
// PublishSay / PublishInterrupt.
func (b *Binding) RunTurn(ctx context.Context, ccid, text string) (string, error) {
	// Leaf 03 (T3 raw-capture): text arrives NORMALIZED (the child's
	// normalize pass + the wiring's From->Text swap). The RAW caller
	// words ride ctx (rawTranscriptContextKey) and are what the call
	// transcript stores — eval replays need the un-normalized audio
	// transcript, while the LLM session sees the cleaned prompt.
	raw := RawTranscriptFrom(ctx)
	b.mu.Lock()
	st, ok := b.calls[ccid]
	if !ok {
		b.mu.Unlock()
		return "", fmt.Errorf("voice binding: unknown call %q", ccid)
	}
	prompt := text
	if !st.briefUsed && st.brief != "" {
		prompt = st.brief + "\n\n---\n\n" + text
		st.briefUsed = true
	}
	b.mu.Unlock()

	ev := ProgressEvent{
		CallID:     ccid,
		EmployeeID: st.employeeID,
		Kind:       ProgressKindPrompt,
		At:         time.Now().UTC(),
	}
	b.deps.Progress.PublishProgress(ev)

	// The caller's utterance is recorded BEFORE the LLM step (defect B
	// handoff, 2026-11-10): a turn that errors or is cancelled mid-draft
	// must never lose the user row - live evidence showed 0 user / 0
	// assistant polls while filler audio had already played. The STORED
	// text is the RAW transcript when one rode the frame (leaf 03), else
	// the normalized text (older callers, tests).
	stored := text
	if raw != "" {
		stored = raw
	}
	if uErr := b.deps.Calls.AppendTranscript(ctx, ccid, TranscriptLine{Role: "user", Text: stored, At: time.Now().UTC()}); uErr != nil {
		b.logger.Error("voice binding: transcript user append", "ccid", ccid, "error", uErr)
	}

	reply, err := b.deps.Turns.Run(ctx, SessionHandle{
		ID:             st.session.ID,
		ConversationID: st.session.ConversationID,
		EmployeeID:     st.employeeID,
	}, prompt)
	if err != nil {
		return "", fmt.Errorf("voice binding: turn for call %s: %w", ccid, err)
	}

	// C2 (bughunt 2026-12-04): when the turn's guard trip happened at the
	// ADAPTER (voice_employee.go consumed the loop's retraction marker
	// without any wasGuarded handoff from the talk loop), the aired prefix
	// audio is still live in the child. Drain the pending retraction edge
	// and retire it through the SAME clear frame the wasGuarded handoff
	// sends — exactly once per guard trip, delivered to the caller BEFORE
	// the corrected reply streams (the talk loop's remainder
	// reconciliation runs after Runs returns, so ordering is guaranteed).
	// A nil SendSay (tests, transports without a wire) keeps the pre-C2
	// bytes — the edge consumption stays log-only — as the documented
	// degradation.
	if clearFn := ClearFrameFrom(ctx); clearFn != nil && clearFn.TestAndClear() && b.deps.SendSay != nil {
		if err := b.deps.SendSay(Frame{CallID: ccid, Event: EventClear}); err != nil {
			b.logger.Warn("voice binding: adapter-guard clear send failed", "ccid", ccid, "error", err)
		} else {
			b.logger.Info("voice binding: adapter spoken-guard clear sent", "ccid", ccid)
		}
	}

	now := time.Now().UTC()
	appendErr := error(nil)
	if reply != "" {
		// C-O9 (plan 20261128-voice-omni-leg): the Run-turn assistant row
		// IS the injected-director row on omni legs — the source field
		// distinguishes it. The per-call stamp (leaf 06/01 e2e finding,
		// 04/03 handoff ii completed): the wiring registers
		// TranscriptSourceCascade for cascade legs (the shared runner
		// cannot know the leg); omni legs register nothing — their
		// binding rows are suppressed via the dedupe sink and the
		// loop's registry rows (omni-injected) are the record.
		// An empty reply writes no row, unchanged.
		if aErr := b.deps.Calls.AppendTranscript(ctx, ccid, TranscriptLine{Role: "assistant", Text: reply, At: now, Source: RunTurnSourceFor(ccid)}); aErr != nil {
			appendErr = aErr
		}
	}
	if appendErr != nil {
		// The turn succeeded; transcript loss is logged, never fatal.
		b.logger.Error("voice binding: transcript append", "ccid", ccid, "error", appendErr)
	}
	return reply, nil
}

// PublishSay publishes one allowed-say progress event (talk-loop path).
// Unknown call ids are dropped with a log line.
func (b *Binding) PublishSay(ccid string) {
	b.publishKind(ccid, ProgressKindSay)
}

// PublishInterrupt publishes one caller-interrupt progress event.
func (b *Binding) PublishInterrupt(ccid string) {
	b.publishKind(ccid, ProgressKindInterrupt)
}

// RecordSpokenLine appends one SCRIPTED assistant line (greeting,
// filler, silence nudge, fragment clarify, fallback, farewell) to the
// call's stored transcript. Until this seam, only the two binding.Run
// turn rows (caller final + LLM reply) entered the transcript, so the
// end-of-call printout of a real call showed "1 user / 1 assistant"
// while the caller had actually HEARD a greeting, two nudges, and an
// interrupted reply (live evidence call local-9b2b7e4bdcf29778). The
// write rides the same cancellation-resilient AppendTranscript as the
// turn rows, so a barge-in or hangup racing the append never loses it.
// Unknown call ids surface ErrCallNotFound to the caller (logged, never
// fatal — the talk loop keeps speaking).
// RecordHeardLine appends the CALLER's row for a final that produced no turn.
// The opening branch (plan 20261130-voice-opening-prewarm CP3) answers the
// first final from a cached clip and starts no turn, so RunTurn - the only
// other user-row writer - never runs; without this the end-of-call transcript
// would show the assistant's line with no caller line before it.
func (b *Binding) RecordHeardLine(ccid, text string) error {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if st := b.state(ccid); st == nil {
		return ErrCallNotFound
	}
	return b.deps.Calls.AppendTranscript(context.Background(), ccid,
		TranscriptLine{Role: "user", Text: text, At: time.Now().UTC()})
}

func (b *Binding) RecordSpokenLine(ccid, text string) error {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	st := b.state(ccid)
	if st == nil {
		return ErrCallNotFound
	}
	return b.deps.Calls.AppendTranscript(context.Background(), ccid,
		TranscriptLine{Role: "assistant", Text: text, At: time.Now().UTC()})
}

func (b *Binding) publishKind(ccid, kind string) {
	st := b.state(ccid)
	if st == nil {
		b.logger.Warn("voice binding: progress for unknown call", "ccid", ccid, "kind", kind)
		return
	}
	b.deps.Progress.PublishProgress(ProgressEvent{
		CallID:     ccid,
		EmployeeID: st.employeeID,
		Kind:       kind,
		At:         time.Now().UTC(),
	})
}

// OnCallEnd flushes the terminal outcome and drops the per-call state.
// Unknown call ids are a no-op (idempotent, matching the manager).
func (b *Binding) OnCallEnd(ctx context.Context, ccid, outcome string) error {
	b.mu.Lock()
	_, live := b.calls[ccid]
	delete(b.calls, ccid)
	b.mu.Unlock()
	// Drop the omni turn-row registration with the call state (the
	// registry must never bind a future call to a dead call's store).
	UnregisterTurnTranscript(ccid)
	if !live {
		return nil
	}
	return b.deps.Calls.End(ctx, ccid, outcome)
}

// state returns the per-call state snapshot under the lock.
func (b *Binding) state(ccid string) *callState {
	b.mu.Lock()
	defer b.mu.Unlock()
	st, ok := b.calls[ccid]
	if !ok {
		return nil
	}
	cp := *st // copy: briefUsed is mutated only here, under this lock
	return &cp
}

// resolveSession creates or reuses the session for (number, employee):
// lookup by stable name first, then create + rename + employee-bind.
func (b *Binding) resolveSession(employeeID, number string) (SessionHandle, error) {
	// One live session per (number, employee): serialize the
	// lookup-or-create so a concurrent call for the same pair observes
	// either the prior session or the first caller's create, never a
	// second create racing the rename.
	b.resolveMu.Lock()
	defer b.resolveMu.Unlock()

	name := SessionName(employeeID, number)
	sessions, err := b.deps.Sessions.List()
	if err != nil {
		return SessionHandle{}, fmt.Errorf("voice binding: list sessions: %w", err)
	}
	for _, s := range sessions {
		if s.Name == name {
			return SessionHandle{ID: s.ID, ConversationID: s.ConversationID}, nil
		}
	}

	sess, err := createVoiceSession(b.deps.Sessions, name)
	if err != nil {
		return SessionHandle{}, fmt.Errorf("voice binding: create session: %w", err)
	}
	if err := b.deps.Sessions.SetEmployeeID(sess.ID, employeeID); err != nil {
		return SessionHandle{}, fmt.Errorf("voice binding: bind employee on %s: %w", sess.ID, err)
	}
	return sess, nil
}

// atomicVoiceSessionCreator is the optional capability a SessionStore may
// implement to create a session with its final name and creation origin in
// ONE atomic insert (C-A2). The daemon adapter implements it over
// session.CreateParams; test fakes without it keep the legacy
// Create + UpdateName + SetOrigin sequence below.
type atomicVoiceSessionCreator interface {
	CreateSession(name, origin string) (SessionHandle, error)
}

// createVoiceSession creates a session carrying name/origin atomically when
// the store supports it, else falls back to the legacy create+rename+stamp
// sequence (best-effort origin stamp).
func createVoiceSession(store SessionStore, name string) (SessionHandle, error) {
	if creator, ok := store.(atomicVoiceSessionCreator); ok {
		return creator.CreateSession(name, originVoice)
	}
	sess, err := store.Create(name)
	if err != nil {
		return SessionHandle{}, err
	}
	if err := store.UpdateName(sess.ID, name); err != nil {
		return SessionHandle{}, fmt.Errorf("name session %s: %w", sess.ID, err)
	}
	if err := store.SetOrigin(sess.ID, originVoice); err != nil {
		return SessionHandle{}, fmt.Errorf("stamp origin on %s: %w", sess.ID, err)
	}
	return sess, nil
}

// createFreshSession creates a NEW per-call session named
// FreshSessionName(employeeID, ccid) and binds employee_id on it. No
// lookup, no resolveMu: there is nothing to race — the name carries the
// per-call-unique ccid, so it can never match an existing session and the
// fresh name shape can never satisfy the shared (employee,target) lookup
// on a later call (byte-identical shared behavior across fresh calls).
func (b *Binding) createFreshSession(employeeID, ccid string) (SessionHandle, error) {
	name := FreshSessionName(employeeID, ccid)
	sess, err := createVoiceSession(b.deps.Sessions, name)
	if err != nil {
		return SessionHandle{}, fmt.Errorf("voice binding: create fresh session: %w", err)
	}
	if err := b.deps.Sessions.SetEmployeeID(sess.ID, employeeID); err != nil {
		return SessionHandle{}, fmt.Errorf("voice binding: bind employee on fresh %s: %w", sess.ID, err)
	}
	return sess, nil
}

// BuildDayBrief assembles a call's DayBrief via leaf-04 Build with the
// given sources; the store's TodayTranscripts supplies prior calls. Used
// by the daemon wiring per call, before OnCallStart.
func BuildDayBrief(ctx context.Context, deps Deps, employeeID, number string, now time.Time, loc *time.Location) (DayBrief, error) {
	return Build(ctx, deps, employeeID, number, now, loc)
}
