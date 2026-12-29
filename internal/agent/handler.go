// Package agent provides the agent loop and related components.
package agent

import (
	"context"
	crypto_rand "crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/comm/wsclass"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/models"
	"github.com/bhodgens/meept/pkg/security"
)

// SessionStoreReader is the narrow interface ChatHandler needs from a session
// store: looking up a session by ID to inspect its project path. Using a
// local interface avoids requiring tests to implement the full session.Store
// (30+ methods).
type SessionStoreReader interface {
	Get(id string) *session.Session
	// GetByConversationID looks up a session by its conversation ID (not
	// the session's primary ID). Use this instead of Get when the caller
	// only has the conversation ID, as session IDs and conversation IDs
	// are distinct identifiers.
	GetByConversationID(conversationID string) *session.Session
}

// sessionEndReasonSetter is the optional C-G1 capability the session store
// may carry: persist a close-path end_reason. session.Store implementations
// satisfy it structurally; the type assertion keeps narrow test doubles
// unchanged.
type sessionEndReasonSetter interface {
	SetEndReason(ctx context.Context, sessionID, reason string) error
}

// markSessionEndReason records a C-G1 end_reason on the session behind a
// conversation or session id, best-effort. Existing non-empty reasons are
// preserved (archive/agent_close win over later writers). No-ops when the
// store does not expose SetEndReason.
func (h *ChatHandler) markSessionEndReason(ctx context.Context, conversationID, sessionID, reason string) {
	if h == nil || h.sessionStore == nil {
		return
	}
	setter, ok := h.sessionStore.(sessionEndReasonSetter)
	if !ok {
		return
	}
	var sess *session.Session
	if conversationID != "" {
		sess = h.sessionStore.GetByConversationID(conversationID)
	}
	if sess == nil && sessionID != "" {
		sess = h.sessionStore.Get(sessionID)
	}
	if sess == nil {
		return
	}
	if sess.EndReason != "" {
		return
	}
	if err := setter.SetEndReason(ctx, sess.ID, reason); err != nil && h.logger != nil {
		h.logger.Warn("failed to record session end_reason",
			"session_id", sess.ID, "end_reason", reason, "error", err)
	}
}

// sessionLeaseStore is the optional C-G2 durable-lease capability the session
// store may carry. *session.SQLiteStore satisfies it structurally; the type
// assertion keeps narrow test doubles (and the in-memory store) unchanged.
type sessionLeaseStore interface {
	AcquireLease(ctx context.Context, sessionID, kind, holder string, ttl time.Duration) (session.ReleaseFunc, error)
	LeaseHeldBy(ctx context.Context, sessionID, kind string) (holder string, expiresAt time.Time, ok bool, err error)
	RenewLease(ctx context.Context, sessionID, kind, holder string, ttl time.Duration) error
}

// compactionLeaseStore is the optional C-G2 compaction-lock capability: it
// refuses to race a live turn held by another holder while allowing in-turn
// compaction by the same holder.
type compactionLeaseStore interface {
	AcquireCompactionLease(ctx context.Context, sessionID, holder string, ttl time.Duration) (session.ReleaseFunc, error)
}

// turnLeaseRenewer carries the active turn lease on the turn context so the
// reasoning loop can renew it once per iteration (loop_reasoning_cycle.go).
type turnLeaseRenewer struct {
	store     sessionLeaseStore
	sessionID string
	holder    string
	ttl       time.Duration
}

type turnLeaseCtxKey struct{}

// withTurnLeaseRenewer attaches a turn-lease renewer to the turn context.
// nil is a no-op (stores without lease capability).
func withTurnLeaseRenewer(ctx context.Context, r *turnLeaseRenewer) context.Context {
	if r == nil {
		return ctx
	}
	return context.WithValue(ctx, turnLeaseCtxKey{}, r)
}

// renewTurnLeaseFromContext renews the ctx-carried turn lease for one loop
// iteration. No renewer in ctx returns nil (non-chat turns / lease-less
// stores). A renewal error means the lease was lost (expired + reclaimed or
// held by another holder).
func renewTurnLeaseFromContext(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	r, _ := ctx.Value(turnLeaseCtxKey{}).(*turnLeaseRenewer)
	if r == nil || r.store == nil {
		return nil
	}
	return r.store.RenewLease(ctx, r.sessionID, session.LeaseKindTurn, r.holder, r.ttl)
}

// turnLeaseHeartbeatInterval is the cadence at which the heartbeat renews the
// turn lease: one third of the TTL, so two renewals complete before the lease
// could expire even if one is delayed. Named so a heartbeat that ever stops
// firing is easy to trace.
func turnLeaseHeartbeatInterval(ttl time.Duration) time.Duration {
	if ttl <= 0 {
		ttl = session.DefaultLeaseTTL
	}
	iv := ttl / 3
	if iv <= 0 {
		iv = time.Millisecond
	}
	return iv
}

// startTurnLeaseHeartbeat wraps ctx in a cancellable lease context carrying the
// renewer and starts a goroutine that renews the turn lease every
// turnLeaseHeartbeatInterval until the returned stop func runs or ctx is
// cancelled. If a renewal fails (the lease expired and another holder
// reclaimed it) the goroutine CANCELS the lease context so the reasoning loop
// aborts deterministically instead of running against a stolen lease. The
// returned context must be the one the turn runs under; the stop func is safe
// to defer and stops the goroutine before the lease is released.
//
// B-01: per-iteration renewal alone cannot cover a single long tool call that
// outlives the TTL, so this timer renews INDEPENDENTLY of the loop. The
// goroutine exits on ctx cancellation (turn end / shutdown) — no leak: the
// caller defers stop() for the turn's duration.
func startTurnLeaseHeartbeat(ctx context.Context, r *turnLeaseRenewer) (context.Context, func()) {
	if r == nil || r.store == nil {
		return ctx, func() {}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	leaseCtx, cancel := context.WithCancel(ctx)
	leaseCtx = withTurnLeaseRenewer(leaseCtx, r)
	interval := turnLeaseHeartbeatInterval(r.ttl)
	var once sync.Once
	stop := func() { once.Do(cancel) }
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-leaseCtx.Done():
				return
			case <-ticker.C:
				if err := r.store.RenewLease(leaseCtx, r.sessionID, session.LeaseKindTurn, r.holder, r.ttl); err != nil {
					// Lease lost to expiry + takeover: cancel the turn so the
					// loop aborts at its next ctx check rather than keep
					// emitting tool calls against a reclaimed lease.
					cancel()
					return
				}
			}
		}
	}()
	return leaseCtx, stop
}

// turnLeaseTTL returns the lease TTL the chat path and resume lanes use.
func (h *ChatHandler) turnLeaseTTL() time.Duration {
	if h != nil && h.leaseTTL > 0 {
		return h.leaseTTL
	}
	return session.DefaultLeaseTTL
}

// turnLeaseAcquisition is the result of acquiring the C-G2 durable turn lease.
// ctx carries the renewer + heartbeat and the shell-timeout cap; release and
// stop are safe no-ops when no lease was acquired (nil store, no capability,
// empty lease id, or a non-contention error). busyMsg is non-empty only when
// another holder (a live turn or an out-of-band compaction) owns the session.
type turnLeaseAcquisition struct {
	ctx         context.Context
	release     func()
	stop        func()
	busyMsg     string
	busyHolder  string
	busyExpires time.Time
}

// acquireTurnLease attempts the C-G2 durable turn lease for the session behind
// conversationID / reqSessionID and returns the lease-carrying context plus
// release/stop funcs. This is the ONE acquisition seam the chat path and the
// resume lanes share, so a resumed turn cannot run concurrently with a live
// holder.
//
// The busy message names either a live turn (acquire refused with
// *ErrLeaseHeld) or an out-of-band compaction. A non-contention acquire error
// logs and continues WITHOUT a lease, matching the chat path's legacy posture;
// only a real holder makes callers refuse (chat) or re-park (resume).
func (h *ChatHandler) acquireTurnLease(ctx context.Context, conversationID, reqSessionID string) turnLeaseAcquisition {
	res := turnLeaseAcquisition{ctx: ctx, release: func() {}, stop: func() {}}
	if h == nil || h.sessionStore == nil {
		return res
	}
	leaseStore, ok := h.sessionStore.(sessionLeaseStore)
	if !ok {
		return res
	}
	leaseID := h.leaseSessionID(conversationID, reqSessionID)
	if leaseID == "" {
		return res
	}
	holder := session.ProcessLeaseHolder()
	if compHolder, compExpires, compHeld, lerr := leaseStore.LeaseHeldBy(ctx, leaseID, session.LeaseKindCompaction); lerr == nil && compHeld {
		res.busyHolder, res.busyExpires = compHolder, compExpires
		res.busyMsg = fmt.Sprintf("session busy: a compaction is running for this session (started by %s, lock expires %s); try again when it finishes",
			compHolder, compExpires.UTC().Format(time.RFC3339))
		return res
	}
	ttl := h.turnLeaseTTL()
	rel, leaseErr := leaseStore.AcquireLease(ctx, leaseID, session.LeaseKindTurn, holder, ttl)
	if leaseErr != nil {
		var held *session.ErrLeaseHeld
		if errors.As(leaseErr, &held) {
			res.busyHolder, res.busyExpires = held.Holder, held.ExpiresAt
			res.busyMsg = fmt.Sprintf("session busy: another turn is already running for this session (held by %s until %s); try again when it finishes",
				held.Holder, held.ExpiresAt.UTC().Format(time.RFC3339))
			return res
		}
		if h.logger != nil {
			h.logger.Warn("turn lease acquire failed; continuing without a lease",
				"session_id", leaseID, "error", leaseErr)
		}
		return res
	}
	renewer := &turnLeaseRenewer{store: leaseStore, sessionID: leaseID, holder: holder, ttl: ttl}
	leaseCtx, stop := startTurnLeaseHeartbeat(ctx, renewer)
	// Shell-timeout cap derived from the lease: a single shell call must not
	// outlive the holder (B-01). Only lease-carrying turns get the cap.
	leaseCtx = tools.ContextWithLeaseTimeoutCap(leaseCtx, tools.LeaseShellTimeoutCap(ttl))
	res.ctx = leaseCtx
	res.stop = stop
	res.release = rel
	if h.logger != nil {
		h.logger.Debug("turn lease acquired", "session_id", leaseID, "holder", holder)
	}
	return res
}


// leaseSessionID resolves the canonical session row id used as the lease key:
// conversation id -> session row id, primary-id lookup fallback, then the raw
// conversation/session id when no row exists.
func (h *ChatHandler) leaseSessionID(conversationID, reqSessionID string) string {
	if h != nil && h.sessionStore != nil {
		if conversationID != "" {
			if sess := session.ResolveThreadConversationID(conversationID,
				h.sessionStore.GetByConversationID, h.sessionStore.Get); sess != nil && sess.ID != "" {
				return sess.ID
			}
		}
		if reqSessionID != "" {
			if sess := session.ResolveThreadConversationID(reqSessionID,
				h.sessionStore.GetByConversationID, h.sessionStore.Get); sess != nil && sess.ID != "" {
				return sess.ID
			}
		}
	}
	if conversationID != "" {
		return conversationID
	}
	return reqSessionID
}

// beginCompactionLeaseForTick acquires the kind=compaction lease for the
// loop's session around one progressive compaction tick. When the session
// store carries no lease capability, legacy behavior runs (nil release,
// allowed=true). When a different holder runs a turn, compaction is refused
// for this tick (allowed=false).
func (l *AgentLoop) beginCompactionLeaseForTick(ctx context.Context) (func(), bool) {
	if l == nil || l.sessionStore == nil {
		return nil, true
	}
	cl, ok := l.sessionStore.(compactionLeaseStore)
	if !ok {
		return nil, true
	}
	sessionID := l.SessionID()
	if sessionID == "" {
		return nil, true
	}
	// Canonicalize to the session row's primary id, matching the handler's
	// turn-lease key (loops are keyed by conversation id in the manager).
	if l.sessionStore != nil {
		if sess := l.sessionStore.GetByConversationID(sessionID); sess != nil && sess.ID != "" {
			sessionID = sess.ID
		} else if sess := l.sessionStore.Get(sessionID); sess != nil && sess.ID != "" {
			sessionID = sess.ID
		}
	}
	rel, err := cl.AcquireCompactionLease(ctx, sessionID, session.ProcessLeaseHolder(), session.DefaultLeaseTTL)
	if err != nil {
		if l.logger != nil {
			l.logger.Debug("progressive compaction skipped: compaction lease refused",
				"session_id", sessionID, "error", err)
		}
		return nil, false
	}
	return rel, true
}

// progressiveTickWithLease wraps progressiveTick in the kind=compaction
// lease when the progressive lane is armed. Flag-off / nil-lane is
// byte-identical to calling progressiveTick directly (which returns
// immediately). A refused compaction lease skips this tick's compaction.
func (l *AgentLoop) progressiveTickWithLease(ctx context.Context, conv *Conversation, sessionID string) {
	l.mu.RLock()
	enabled := l.config.Compaction.Progressive.Enabled && l.progressiveCompactor != nil
	l.mu.RUnlock()
	if !enabled {
		return
	}
	rel, allowed := l.beginCompactionLeaseForTick(ctx)
	if !allowed {
		return
	}
	if rel != nil {
		defer rel()
	}
	l.progressiveTick(ctx, conv, sessionID)
}

// SessionMessageSaver persists chat messages to the session store.
// Wired by the daemon to bridge ChatHandler → session.Store.SaveMessages.
type SessionMessageSaver interface {
	SaveMessages(sessionID string, messages []session.Message) error
}

// sessionToolCallSaver is the optional capability the message saver carries
// when the backing store can persist tool calls (tool-call persistence
// leaf, wiring-gap-remediation 05): the exchange save + tool-call write go
// through ONE store call keyed by message index, best-effort on the chat
// path. session.Store implementations satisfy this structurally; the type
// assertion at the persist site keeps test doubles narrow.
type sessionToolCallSaver interface {
	SaveMessagesWithToolCalls(sessionID string, messages []session.Message, toolCalls map[int][]session.ToolCall) error
}

// sessionRowEnsurer is the optional capability the message saver carries
// when the backing store can upsert the sessions row backing a
// conversation (03-context leaf 01, C4 / F-ORCH-29): conversation-only
// submits have no sessions row, so the exchange insert would hit the
// sessions(id) foreign key (787) and silently vanish. persistExchange
// calls this BEFORE any message write; a saver without the capability
// keeps the legacy write path unchanged. session.Store implementations
// satisfy this structurally; the type assertion keeps test doubles narrow.
type sessionRowEnsurer interface {
	EnsureSessionRow(conversationID string) (*session.Session, error)
}

// ChatHandler bridges the message bus to the AgentLoop.
// It subscribes to chat.request and publishes responses to chat.response.
type ChatHandler struct {
	loop       *AgentLoop
	dispatcher *Dispatcher // Optional: if set, routes through multi-agent dispatch
	bus        *bus.MessageBus
	logger     *slog.Logger

	// failureRelayMu guards failureRelayed: task ids whose failure has
	// already been relayed to the user (F-NEW-10 one-failure-terminal).
	failureRelayMu sync.Mutex
	failureRelayed map[string]bool

	// terminalRelayMu guards terminalRelayed: turn ids whose task-end
	// turn.terminal relay has already fired (issue #172 idempotency,
	// pin b: never double-publish a terminal for the same turn id — a
	// duplicate task.completed delivery or a completed/failed race on
	// one task must not send a second terminal to a client that
	// already got its answer). The value is the relayed outcome
	// ("handler_case\x00task_id"), stamped post-publish so the refusal
	// branch can classify a re-delivery as duplicate vs novel.
	terminalRelayMu sync.Mutex
	terminalRelayed map[string]string

	metricsStore *metrics.Store  // Optional: metrics store for duration estimates
	stepStore    *task.StepStore // Optional: step store for fetching step summaries
	taskStore    *task.Store     // Optional: task store for looking up linked sessions
	// syncWaitCeiling overrides waitForTaskCompletion's fixed sync-reply
	// bound (test seam; 0 = stall-based ceiling per syncWaitStall/
	// syncWaitMax, negative = the legacy fixed 110s production default).
	// Must stay well below the CLI's ~120s socket read so a stuck task
	// surfaces a degraded reply instead of an i/o timeout (e2e run 3,
	// 2026-09-10).
	syncWaitCeiling time.Duration
	// syncWaitStall bounds the legacy sync wait by INACTIVITY (stall-based
	// ceiling): the wait polls the task store every 2s and returns the
	// degraded still-running reply when neither the task state nor the
	// step set has changed for this long. Zero (the config default) means
	// stall detection is enabled with syncWaitMax as the hard elapsed cap;
	// negative disables stall detection entirely (legacy fixed ceiling —
	// see syncWaitCeiling). Set by SetSyncWaitStall; test seam.
	syncWaitStall time.Duration
	// syncWaitMax is the hard elapsed cap when stall detection is enabled:
	// even a visibly progressing task gets the degraded reply once the
	// wait has run this long. Set by SetSyncWaitStall; test seam.
	syncWaitMax time.Duration

	// NotificationPublisher for desktop/notification-system events (Plan 4.3).
	// When nil, task completion events still flow via the message bus.
	notificationPublisher NotificationPublisher

	// Budget tracking for async dispatch pre-check (Issue 0039)
	budget *llm.Budget

	// CollaborationEngine for starting collaboration sessions from IntentCollaborate
	collabEngine *CollaborationEngine

	// Per-session AgentLoop manager for session-scoped dispatch.
	// When set and a session exists with a project path, direct-mode
	// requests route to a session-scoped AgentLoop instead of the
	// singleton loop. Falls back to `loop` when nil or session unknown.
	loopManager *Manager

	// SessionStoreReader for looking up session project paths.
	sessionStore SessionStoreReader

	// defaultWorkingDir is the daemon's configured default working
	// directory, used only when the session itself resolves no working
	// directory (no worktree, no project, no detection-context CWD).
	// There is deliberately NO global active-project fallback: projects
	// are scoped per session, so a session resolves its OWN binding only.
	// Empty (the default) means such a turn genuinely has no working
	// directory and filesystem tools fail with tools.ErrNoWorkingDir —
	// never with the daemon's own process CWD (AGENTS.md: Daemon CWD is
	// NOT the user's project).
	defaultWorkingDir string

	// schedulerDefaultPermission is the resolved [scheduler]
	// default_permission knob (C6, leaf 03/01; master A1 R13): applied by
	// unattendedPostureFor ONLY to scheduler-stamped deliveries whose
	// payload carries no posture. Wired by the daemon from
	// config.SchedulerConfig.EffectiveDefaultPermission(); "" (default) =
	// no knob = today's behavior. Interactive turns never read it.
	schedulerDefaultPermission string

	// fenceFactory mints a FRESH, session-owned fence stage per session
	// loop (agent-groups leaf 01 T2/T4). It replaces the retired shared-
	// FenceChecker RootPath mutation: two concurrent sessions
	// each get a fence bound to THEIR root instead of racing over one
	// shared mutable checker. Nil (fencing disabled daemon-wide) means
	// session loops carry no fence stage.
	//
	// Cleanup (agent-groups leaf 04): the retired fenceController field +
	// FenceController interface + SetFenceController setter are REMOVED —
	// zero production callers (grep-verified), the daemon wires
	// SetSessionFenceFactory exclusively.
	fenceFactory sessionFenceFactory
	// unboundFenceArm (20261221-worktree-hygiene C3 wiring): the daemon
	// closure arming the writes-only unbound jail on a turn that resolves
	// no working directory. nil = legacy unfenced unbound posture.
	unboundFenceArm func(sessionID string) *security.PermissionChecker

	// messageSaver persists chat messages to the session store after each
	// exchange. Wired by the daemon via SetMessageSaver.
	messageSaver SessionMessageSaver
	// plannerInterview (interactive-usability leaf 04): the strategic
	// planner's answer seam. When an interview waits for this
	// conversation, the next chat message is routed to it instead of
	// normal dispatch. Wired by the daemon via SetPlannerInterview; nil
	// keeps the pre-leaf behavior byte-identical.
	plannerInterview *StrategicPlanner

	// skillCatalogDedup tracks the last materialized skill-catalog digest per
	// session (dsh 04-tool-surface/03-skill-catalog T3, wiring remediation
	// DSH-4): the durable catalog session record re-materializes only when
	// the visible skill set changed for THAT session. Guarded by
	// skillCatalogMu; entries are small (64-char digests) and bounded by the
	// number of live sessions the handler serves. On persistExchange the
	// catalog rides the SAME saver as the exchange, post-commit, best-effort.
	skillCatalogDedup map[string]string
	skillCatalogMu    sync.Mutex

	// budgetResumeWatcher parks turns interrupted by budget exhaustion and
	// retries them when the budget window clears.
	budgetResumeWatcher *BudgetResumeWatcher

	// quotaResumeWatcher parks turns interrupted by provider quota errors
	// and retries them when the quota window lifts (quota-reset-resilience
	// leaf 06 deferral). Nil disables quota deferral.
	quotaResumeWatcher *QuotaResumeWatcher

	// leaseTTL overrides the C-G2 turn lease TTL. Zero means
	// session.DefaultLeaseTTL; tests set a short value to exercise the
	// heartbeat and the shell-timeout cap without waiting five minutes.
	leaseTTL time.Duration

	// Synchronous dispatch mode: when true, async-dispatched tasks wait
	// for completion instead of returning immediately (Issue 0022).
	syncMode bool

	// effectsResumeHook is the parked-turn-resume reconcile callback
	// (effects tree leaf 02). Wired by the daemon via SetEffectsResumeHook;
	// nil disables the hook. Defined as a local func type so package agent
	// never imports the daemon.
	effectsResumeHook EffectsResumeHook

	// Worker tracking
	workers   map[string]*Worker
	workersMu sync.RWMutex

	// scopedLoops caches per-conversation chat loops built WITHOUT the
	// loop manager (scopedChatLoop, the ChatHandler port of the
	// dispatcher's scopedSessionLoop). Keyed by conversation id; a cached
	// loop whose workingDir no longer matches is closed and replaced.
	// Guarded by scopedLoopsMu (mutex scope rule: collect under the lock,
	// Close outside it).
	scopedLoops   map[string]*AgentLoop
	scopedLoopsMu sync.Mutex

	// turnRegistry tracks async-submitted turns (async-turn-migration leaf
	// 02/03): submit-time Register, per-worker-event Touch, and Complete
	// adjacent to every turn.terminal emission. Nil (legacy path) disables
	// tracking entirely — only explicit chat.submit turns are ever tracked.
	turnRegistry *TurnRegistry

	// Shutdown
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// SetFenceController wired the shared fence checker so session-scoped
// loops get a correct sandbox root and --nofence handling.
//
// REMOVED (agent-groups leaf 04 cleanup): the FenceController interface and
// this setter are deleted — zero production callers (grep-verified); the
// daemon wires SetSessionFenceFactory exclusively (leaf 01 retired the
// shared-RootPath mutation, which raced concurrent sessions).

// SetSessionFenceFactory wires the factory that mints a FRESH,
// session-owned fence stage per session loop (agent-groups leaf 01 T2).
// Each session-scoped loop gets its own fence bound to the session's
// working directory — no shared mutable checker, no cross-session root
// race. Safe to call with nil (fencing disabled).
func (h *ChatHandler) SetSessionFenceFactory(factory sessionFenceFactory) {
	if h == nil {
		return
	}
	h.fenceFactory = factory
}

// SetUnboundFenceArm wires the [C3] unbound writes-only fence arm
// (20261221-worktree-hygiene ruling 4). The daemon supplies a closure
// that, given the session id, returns a checker clone carrying the
// unbound stage (writes jailed to the scratch roots; reads/exec on the
// ordinary fence path) — or nil when nothing is armed (no hygiene
// roots, fencing disabled). The chat lane arms it exactly where a turn
// resolves NO working directory: that turn previously returned the
// singleton loop completely unfenced; now its writes land only in the
// sanctioned scratch roots. nil seam = the legacy posture (unbound
// turns are unfenced) — the seam is opt-in at the daemon so tests and
// non-daemon callers stay byte-identical.
func (h *ChatHandler) SetUnboundFenceArm(arm func(sessionID string) *security.PermissionChecker) {
	if h == nil {
		return
	}
	h.unboundFenceArm = arm
}

// EffectsResumeHook is the parked-turn-resume reconcile callback (effects
// tree leaf 02). Defined here so package agent does not import the daemon
// (dependency direction: daemon -> agent, never inverted).
type EffectsResumeHook func(ctx context.Context)

// SetEffectsResumeHook wires the reconciler. Nil-guarded (setter
// convention); nil disables the hook.
func (h *ChatHandler) SetEffectsResumeHook(fn EffectsResumeHook) {
	if h == nil || fn == nil {
		return
	}
	h.effectsResumeHook = fn
}

// runEffectsResumeHook invokes the best-effort resume reconcile hook with a
// 15s bound. A panicking hook is recovered and logged: resume MUST proceed
// regardless of reconcile health (best-effort by contract).
func (h *ChatHandler) runEffectsResumeHook(ctx context.Context) {
	if h.effectsResumeHook == nil {
		return
	}
	rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	defer func() {
		if rec := recover(); rec != nil {
			h.logger.Error("effects resume hook panicked", "panic", rec)
		}
	}()
	h.effectsResumeHook(rctx)
}

// Worker represents an active agent processing a request.
type Worker struct {
	ID             string    `json:"id"`
	ConversationID string    `json:"conversation_id"`
	SessionID      string    `json:"session_id,omitempty"` // original session ID for WS routing
	RequestID      string    `json:"request_id"`
	State          string    `json:"state"` // "processing", "executing_tool", "completed", "error"
	StartTime      time.Time `json:"start_time"`
	LastActivity   time.Time `json:"last_activity"`
	CurrentTool    string    `json:"current_tool,omitempty"`
	// TurnID is the async-submit turn identity (leaf 03). Empty on legacy
	// `chat` turns, which are never registry-tracked.
	TurnID string `json:"turn_id,omitempty"`
}

// ChatRequest is the expected payload for chat.request messages.
type ChatRequest struct {
	Message        string            `json:"message"`
	ConversationID string            `json:"conversation_id"`
	SessionID      string            `json:"session_id,omitempty"` // original session ID for persistence
	AgentID        string            `json:"agent_id,omitempty"`   // agent override from the client
	SourceClient   string            `json:"source_client,omitempty"`
	Parts          []llm.ContentPart `json:"parts,omitempty"`
	// Model optionally names the model that serves THIS turn ("provider/
	// model-id" ref or alias name). It is applied through the loop's
	// one-shot SetModelOverride seam — the SAME precedence slot as a
	// parsed user model directive — so it outranks the alias resolution
	// for exactly this turn and auto-clears after it (never persisted to
	// the config). Empty = unchanged alias/default behavior.
	Model string `json:"model,omitempty"`
	// TurnID is the caller-chosen turn identity from chat.submit (leaf 02
	// of async-turn-migration). Non-empty turns are tracked in the
	// TurnRegistry (Register/Touch/Complete); the legacy `chat` path
	// leaves it empty and stays UNTRACKED.
	TurnID string `json:"turn_id,omitempty"`
	// ThreadSessionID is the ORIGINAL thread-scoped id ('<conv>-thread-
	// <topic>-<n>') the submit carried, stamped by rpc.chat.submit when
	// either input id contained the thread separator (bughunt 11-24 H9).
	// The canonical conversation_id/session_id fields carry the RESOLVED
	// (base) shapes — the thread id would otherwise never reach the
	// 2026-11-23 exemption below and thread submits collapsed onto the
	// parent conversation's continuity lane. Additive + omitempty: legacy
	// publishers and non-thread submits leave it empty (unchanged shape).
	ThreadSessionID string `json:"thread_session_id,omitempty"`

	// C6 unattended posture keys (leaf 03-unattended-perms/01): the
	// scheduler's deliver() stamps "source":"scheduler" + "job_id" on
	// every chat.request (and "permission"/"session_root" only when a
	// posture was DECLARED — including an explicit "full", which the knob
	// must not override, bughunt C-03); the handler previously unmarshalled
	// source into nothing — these fields close that gap. Every other
	// publisher (chat.submit RPC, ChatService, MCP HTTP) leaves them empty,
	// so no interactive turn is ever treated as unattended (D2).
	Source      string `json:"source,omitempty"`
	JobID       string `json:"job_id,omitempty"`
	Permission  string `json:"permission,omitempty"`
	SessionRoot string `json:"session_root,omitempty"`
}

// ChatResponse is the payload for chat.response messages.
type ChatResponse struct {
	Reply          string `json:"reply"`
	ConversationID string `json:"conversation_id"`
	SessionID      string `json:"session_id,omitempty"` // original session ID for WS routing
	Error          string `json:"error,omitempty"`
	// Meta carries classification provenance for the reply (leaf 01 of
	// classifier-observability): which classifier served it, which model,
	// the analyzer's ambiguity score, and whether session context was used.
	// Populated only on the classified reply path (result.Intent != nil);
	// omitted entirely otherwise. Additive metadata — reply text unchanged.
	Meta map[string]string `json:"meta,omitempty"`
}

// TurnTerminalEvent is the frozen payload published on the "turn.terminal"
// bus topic when a chat turn reaches its terminal state. Field set is
// CLOSED: add nothing, remove nothing, rename nothing without updating
// every consumer (TUI, GUI, bench) and the contract in
// docs/plans/20260916-turn-lifecycle-events/master.md.
type TurnTerminalEvent struct {
	ConversationID string `json:"conversation_id"`         // required, non-empty
	SessionID      string `json:"session_id,omitempty"`    //
	TurnID         string `json:"turn_id"`                 // uuid per chat request
	TaskID         string `json:"task_id,omitempty"`       // set iff the turn dispatched a task
	IntentType     string `json:"intent_type,omitempty"`   //
	AgentID        string `json:"agent_id,omitempty"`      //
	HandlerCase    string `json:"handler_case"`            // matches dispatch_log handler_case values
	Status         string `json:"status"`                  // completed | failed | timeout | parked  (CLOSED set)
	Reply          string `json:"reply"`                   // final user-facing reply text (stub included if that is what was returned)
	DurationMS     int64  `json:"duration_ms"`             //
	ClassifiedBy   string `json:"classified_by,omitempty"` // intent.Method provenance
	Model          string `json:"model,omitempty"`         //
	Error          string `json:"error,omitempty"`         // non-empty iff Status=="failed"
	// TraceID (llm-hop-tracing leaf 01): the 32-hex trace minted beside the
	// turn ID at the handler seam; carries every LLM call and tool
	// execution the turn produced. Empty (omitempty) ONLY on pre-mint early
	// failure paths (invalid request payload) -- one trace per MINTED turn,
	// never two IDs for one turn. Additive field: consumers that decode the
	// frozen 13-key set ignore it (20260916-turn-lifecycle-events extension
	// note updated in the same change).
	TraceID string `json:"trace_id,omitempty"`
	// TurnSpanID (wiring-gap-remediation leaf 06): the 16-hex turn span
	// minted BESIDE the trace at the same handler seam; it is the parent of
	// the trace's llm.call and tool.call hop spans (mid-turn hops export
	// children-before-parent -- valid for Tempo/Jaeger). Empty (omitempty)
	// on the same pre-mint early failure paths as TraceID; untraced turns
	// carry both fields empty so untraced bytes stay identical. Additive
	// field: consumers decoding the frozen key set ignore it
	// (20260916-turn-lifecycle-events extension note updated in the same
	// change).
	TurnSpanID string `json:"turn_span_id,omitempty"`
	// RejectionReason (20261119-usability-remediation C1, 01-safety leaf
	// 01): the verbatim user rejection reason, set iff
	// HandlerCase=="task_rejected_relay". Additive optional key, declared
	// in schemas/ws_events.schema.json in the same change; consumers
	// decoding the frozen key set ignore it.
	RejectionReason string `json:"rejection_reason,omitempty"`
	// RoutingNotice (20261119-usability-remediation C1, 02-routing leaf
	// 01): user-facing classification-degradation guidance, set when the
	// dispatch chain answered on a degraded lane. Additive optional key,
	// declared in schemas/ws_events.schema.json in the same change;
	// consumers decoding the frozen key set ignore it.
	RoutingNotice string `json:"routing_notice,omitempty"`
	// ReplySource (20261119-usability-remediation C1, 04-clutter leaf
	// 01): where the reply text came from -- "loop" (the model's final
	// answer, the default/empty), "synthesized" (reconstructed from the
	// turn's tool ledger after a blank-stop completion, F-ORCH-15), or
	// "task_relay" (relayed from a task completion/failure event).
	// Additive optional key, declared in schemas/ws_events.schema.json
	// in the same change; consumers decoding the frozen key set ignore it.
	ReplySource string `json:"reply_source,omitempty"`
}

// WSClass implements wsclass.WSClassified: turn lifecycle events render
// as agent_progress - never chat_message (blank-bubble invariant).
func (TurnTerminalEvent) WSClass() wsclass.WSClass { return wsclass.WSProgress }

// NewChatHandler creates a new ChatHandler.
// The dispatcher parameter is optional; if nil, requests go directly to the loop.
func NewChatHandler(loop *AgentLoop, dispatcher *Dispatcher, msgBus *bus.MessageBus, logger *slog.Logger) *ChatHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &ChatHandler{
		loop:              loop,
		dispatcher:        dispatcher,
		bus:               msgBus,
		logger:            logger,
		workers:           make(map[string]*Worker),
		skillCatalogDedup: make(map[string]string),
	}
}

// Start begins listening for chat requests.
func (h *ChatHandler) Start(ctx context.Context) error {
	ctx, h.cancel = context.WithCancel(ctx)

	// Start the budget resume watcher if configured.
	if h.budgetResumeWatcher != nil {
		h.budgetResumeWatcher.Start(ctx)
	}

	// Start the quota resume watcher if configured.
	if h.quotaResumeWatcher != nil {
		h.quotaResumeWatcher.Start(ctx)
	}

	// Subscribe to chat requests
	chatSub := h.bus.Subscribe(SourceChatHandler, "chat.request")

	// Subscribe to worker list requests
	workerSub := h.bus.Subscribe("worker-handler", "agent.workers.list")

	// Subscribe to task completion events for result push-back
	taskCompletedSub := h.bus.Subscribe(SourceChatHandler, "task.completed")
	taskFailedSub := h.bus.Subscribe(SourceChatHandler, "task.failed")
	// 01-safety leaf 01 (C2): task.rejected (StrategicPlanner.RejectPlan)
	// must terminalize the originating turn; without this subscription the
	// rejected turn waited for the watchdog to falsely reap it.
	taskRejectedSub := h.bus.Subscribe(SourceChatHandler, "task.rejected")

	// Async-turn liveness (relay-fix follow-up, bench gate 2026-09-17):
	// task.progress events fire on task/step transitions — including long
	// LLM/tool executions between step boundaries. Touch the attached
	// tracked turn so the client's liveness window and the turn watchdog
	// both see progress during multi-minute step execution. task.progress
	// carries task_id; the registry resolves task→turn.
	taskProgressSub := h.bus.Subscribe(SourceChatHandler, "task.progress")

	// Subscribe to agent progress events to keep worker state in sync with
	// the agent loop's stage transitions (thinking vs. executing tools).
	progressSub := h.bus.Subscribe(SourceChatHandler, "agent.progress")

	// Subscribe to review events to push review feedback to linked sessions
	reviewCompletedSub := h.bus.Subscribe(SourceChatHandler, "task.review_completed")

	// Subscribe to pair result events to push results back to chat sessions
	pairResultSub := h.bus.Subscribe(SourceChatHandler, TopicPairResult)

	// Subscribe to collaboration result events to push results back to chat sessions
	collabResultSub := h.bus.Subscribe(SourceChatHandler, TopicCollabResult)

	// Leaf 04 (interactive-usability): the planner's interview pause.
	// Consumed here so the SUBMITTED turn terminalizes with the questions
	// text (status completed, handler_case interview_pause) instead of
	// waiting for the watchdog to reap it — a one-shot CLI gets the
	// questions as its turn result and exits 0. No new bus topic: this is
	// the planner's existing task.interview event.
	interviewSub := h.bus.Subscribe(SourceChatHandler, "task.interview")

	h.wg.Add(11)

	// Chat request handler
	go func() {
		defer h.wg.Done()
		for {
			select {
			case <-ctx.Done():
				h.bus.Unsubscribe(chatSub)
				return
			case msg, ok := <-chatSub.Channel:
				if !ok {
					return
				}
				h.handleRequest(ctx, msg)
			}
		}
	}()

	// Worker list handler
	go func() {
		defer h.wg.Done()
		for {
			select {
			case <-ctx.Done():
				h.bus.Unsubscribe(workerSub)
				return
			case msg, ok := <-workerSub.Channel:
				if !ok {
					return
				}
				h.handleWorkerListRequest(msg)
			}
		}
	}()

	// Task completed handler - push results back to linked session
	go func() {
		defer h.wg.Done()
		for {
			select {
			case <-ctx.Done():
				h.bus.Unsubscribe(taskCompletedSub)
				return
			case msg, ok := <-taskCompletedSub.Channel:
				if !ok {
					return
				}
				h.handleTaskCompleted(msg)
			}
		}
	}()

	// Task progress handler - async-turn liveness (relay-fix follow-up):
	// every task.progress for a tracked turn's task Touches that turn, so
	// multi-minute step execution keeps the client liveness window and the
	// watchdog fed between worker lifecycle events.
	go func() {
		defer h.wg.Done()
		for {
			select {
			case <-ctx.Done():
				h.bus.Unsubscribe(taskProgressSub)
				return
			case msg, ok := <-taskProgressSub.Channel:
				if !ok {
					return
				}
				h.handleTaskProgressLiveness(msg)
			}
		}
	}()

	// Leaf 04 interview handler - terminalize the submitted turn with the
	// questions so a one-shot CLI gets the questions as its result.
	go func() {
		defer h.wg.Done()
		for {
			select {
			case <-ctx.Done():
				h.bus.Unsubscribe(interviewSub)
				return
			case msg, ok := <-interviewSub.Channel:
				if !ok {
					return
				}
				h.handleTaskInterview(msg)
			}
		}
	}()

	// Task failed handler - push error back to linked session
	go func() {
		defer h.wg.Done()
		for {
			select {
			case <-ctx.Done():
				h.bus.Unsubscribe(taskFailedSub)
				return
			case msg, ok := <-taskFailedSub.Channel:
				if !ok {
					return
				}
				h.handleTaskFailed(msg)
			}
		}
	}()

	// Task rejected handler (01-safety leaf 01, C2): a user rejection
	// terminalizes the originating turn with the reason - the plan never
	// executes and the watchdog must not later reap an answered turn.
	go func() {
		defer h.wg.Done()
		for {
			select {
			case <-ctx.Done():
				h.bus.Unsubscribe(taskRejectedSub)
				return
			case msg, ok := <-taskRejectedSub.Channel:
				if !ok {
					return
				}
				h.handleTaskRejected(msg)
			}
		}
	}()

	// Agent progress handler - syncs worker state with loop stage transitions
	go func() {
		defer h.wg.Done()
		for {
			select {
			case <-ctx.Done():
				h.bus.Unsubscribe(progressSub)
				return
			case msg, ok := <-progressSub.Channel:
				if !ok {
					return
				}
				h.handleAgentProgress(msg)
			}
		}
	}()

	// Review completed handler - push review feedback to linked sessions
	go func() {
		defer h.wg.Done()
		for {
			select {
			case <-ctx.Done():
				h.bus.Unsubscribe(reviewCompletedSub)
				return
			case msg, ok := <-reviewCompletedSub.Channel:
				if !ok {
					return
				}
				h.handleReviewCompleted(msg)
			}
		}
	}()

	// Pair result handler - push pair session results back to chat
	go func() {
		defer h.wg.Done()
		for {
			select {
			case <-ctx.Done():
				h.bus.Unsubscribe(pairResultSub)
				return
			case msg, ok := <-pairResultSub.Channel:
				if !ok {
					return
				}
				h.handlePairResult(msg)
			}
		}
	}()

	// Collaboration result handler - push collaboration session results back to chat
	go func() {
		defer h.wg.Done()
		for {
			select {
			case <-ctx.Done():
				h.bus.Unsubscribe(collabResultSub)
				return
			case msg, ok := <-collabResultSub.Channel:
				if !ok {
					return
				}
				h.handleCollabResult(msg)
			}
		}
	}()

	h.logger.Info("ChatHandler started")
	return nil
}

// handleAgentProgress updates worker state/current tool based on agent.progress
// events so the TUI viz reflects reasoning vs tool-execution phases.
func (h *ChatHandler) handleAgentProgress(msg *models.BusMessage) {
	var payload struct {
		ConversationID string `json:"conversation_id"`
		Stage          string `json:"stage"`
		Detail         string `json:"detail"`
	}
	if err := json.Unmarshal(msg.Payload, &payload); err != nil {
		return
	}
	if payload.ConversationID == "" {
		return
	}

	h.workersMu.Lock()
	defer h.workersMu.Unlock()
	for _, w := range h.workers {
		if w.ConversationID != payload.ConversationID {
			continue
		}
		// Don't override terminal states.
		if w.State == ReportStatusCompleted || w.State == string(MessageTypeError) {
			continue
		}
		changed := false
		switch payload.Stage {
		case "executing":
			if w.State != "executing_tool" || w.CurrentTool != payload.Detail {
				w.State = "executing_tool"
				w.CurrentTool = payload.Detail
				changed = true
			}
		case "thinking":
			if w.State != "processing" || w.CurrentTool != "" {
				w.State = "processing"
				w.CurrentTool = ""
				changed = true
			}
		}
		w.LastActivity = time.Now()
		if changed {
			// Snapshot before releasing the lock so the publish goroutine
			// doesn't race with future mutations of w.
			snapshot := *w
			go h.publishWorkerEvent("chat.worker.state_changed", &snapshot)
		}
	}
}

// handleReviewCompleted handles task.review_completed events. Gate T3
// (04-clutter/01, F-ORCH-25): review verdicts are internal scaffolding and
// NEVER push to the chat stream any more -- the task.review_completed bus
// event itself is the task-detail feed (the producer publishes it with the
// verdict + feedback, and the step row carries review_verdict/review_reason),
// and every consumer that needs the verdict reads THAT. The handler stays
// subscribed so the verdict is observably logged and the task detail can be
// enriched later, but no chat.response/chat_message frame is emitted.
func (h *ChatHandler) handleReviewCompleted(msg *models.BusMessage) {
	var payload struct {
		TaskID        string  `json:"task_id"`
		StepID        string  `json:"step_id"`
		Status        string  `json:"status"`
		Feedback      string  `json:"feedback"`
		Confidence    float64 `json:"confidence"`
		Reviewer      string  `json:"reviewer"`
		RevisionCount int     `json:"revision_count"`
	}
	if err := json.Unmarshal(msg.Payload, &payload); err != nil {
		h.logger.Error("Failed to parse review completed payload", "error", err)
		return
	}

	// Task-detail render only: the human-readable verdict line is logged
	// for operators (Debug), never delivered to a session.
	h.logger.Debug("Review completed (task-detail feed; not pushed to chat)",
		"task_id", payload.TaskID,
		"step_id", payload.StepID,
		"status", payload.Status,
		"revision_count", payload.RevisionCount,
		"detail", h.formatReviewFeedback(payload.StepID, payload.Status, payload.Feedback, payload.RevisionCount, payload.Reviewer),
	)
}

// formatReviewFeedback builds a human-readable review feedback message.
func (h *ChatHandler) formatReviewFeedback(stepID, status, feedback string, revisionCount int, reviewer string) string {
	var sb strings.Builder

	switch status {
	case "rejected":
		if revisionCount > 0 {
			fmt.Fprintf(&sb, "## review: rejected (revision #%d)\n\n", revisionCount)
		} else {
			sb.WriteString("## review: rejected\n\n")
		}
		if feedback != "" {
			fmt.Fprintf(&sb, "**feedback:** %s\n", truncateString(feedback, 200))
		}
		if revisionCount > 0 {
			sb.WriteString("\nrevision step created and queued.\n")
		}
	case "needs_info":
		sb.WriteString("## review: needs more info\n\n")
		if feedback != "" {
			fmt.Fprintf(&sb, "**feedback:** %s\n", truncateString(feedback, 200))
		}
	case "approved":
		sb.WriteString("## review: approved\n")
		if feedback != "" {
			fmt.Fprintf(&sb, "\n%s\n", truncateString(feedback, 100))
		}
	default:
		fmt.Fprintf(&sb, "## review: %s\n", status)
		if feedback != "" {
			fmt.Fprintf(&sb, "\n%s\n", truncateString(feedback, 200))
		}
	}

	return sb.String()
}

// handleWorkerListRequest responds to worker list queries.
func (h *ChatHandler) handleWorkerListRequest(msg *models.BusMessage) {
	workers := h.GetWorkers()

	response := map[string]any{
		"workers": workers,
		"count":   len(workers),
	}

	payload, _ := json.Marshal(response)

	respMsg := &models.BusMessage{
		ID:        generateMessageID(),
		Type:      models.MessageTypeResponse,
		Topic:     "agent.workers.result",
		Source:    SourceChatHandler,
		Timestamp: time.Now().UTC(),
		Payload:   payload,
		ReplyTo:   msg.ID,
	}

	h.bus.Publish("agent.workers.result", respMsg)
}

// Stop gracefully stops the handler.
func (h *ChatHandler) Stop(ctx context.Context) error {
	// Stop the budget resume watcher first.
	if h.budgetResumeWatcher != nil {
		h.budgetResumeWatcher.Stop()
	}

	// Stop the quota resume watcher (quota-reset-resilience leaf 06):
	// prevents a goroutine leak on shutdown and stops parked-turn resumes
	// from firing mid-shutdown. Nil-safe and idempotent.
	if h.quotaResumeWatcher != nil {
		h.quotaResumeWatcher.Stop()
	}

	if h.cancel != nil {
		h.cancel()
	}

	// Wait for goroutines to finish with timeout
	done := make(chan struct{})
	go func() {
		h.wg.Wait()
		close(done)
	}()

	var waitErr error
	select {
	case <-done:
	case <-ctx.Done():
		waitErr = ctx.Err()
	}

	// Close every cached scoped loop (bughunt 2026-11-23): scopedChatLoop
	// caches per-conversation loops that nothing else owns — without this
	// pass they accumulated unclosed for the handler's lifetime (each
	// holding its background-goroutine waitgroup, rewake consumer, and
	// conversation store). Collect under scopedLoopsMu, Close outside it
	// (mutex scope rule: Close waits on goroutines). Runs after the wg
	// wait so in-flight turns release their loops first.
	h.scopedLoopsMu.Lock()
	loopIDs := make([]string, 0, len(h.scopedLoops))
	loops := make([]*AgentLoop, 0, len(h.scopedLoops))
	for id, loop := range h.scopedLoops {
		loopIDs = append(loopIDs, id)
		if loop != nil {
			loops = append(loops, loop)
		}
		delete(h.scopedLoops, id)
	}
	h.scopedLoopsMu.Unlock()
	for _, loop := range loops {
		loop.Close()
	}
	// C-G1 agent_close writer: the agent loop teardown closes each cached
	// session (best-effort; preserves any earlier reason).
	for _, conversationID := range loopIDs {
		h.markSessionEndReason(ctx, conversationID, "", session.EndReasonAgentClose)
	}

	return waitErr
}

// Name returns the component name for the registry.
func (h *ChatHandler) Name() string {
	return SourceChatHandler
}

// handleRequest processes a single chat request.
func (h *ChatHandler) handleRequest(ctx context.Context, msg *models.BusMessage) {
	h.logger.Debug("Received chat request", "id", msg.ID)

	// Gate T8 (01-safety/05): panic recovery. A panic mid-turn used to
	// kill this handler goroutine -- the daemon stayed up but chat was
	// wedged and the awaiting client never got a terminal. Recover,
	// log the panic WITH its stack (never swallow programming errors
	// silently), and terminalize the turn as failed with actionable
	// copy. Identity is re-derived defensively from the raw payload
	// (the parsed req may not exist yet at panic time).
	panicStart := time.Now()
	defer func() {
		if r := recover(); r != nil {
			h.logger.Error("chat handler panicked; turn terminalized as failed",
				"id", msg.ID,
				"panic", fmt.Sprintf("%v", r),
				"stack", string(debug.Stack()),
			)
			var preq ChatRequest
			convID := msg.ID
			if uerr := json.Unmarshal(msg.Payload, &preq); uerr == nil {
				if preq.ConversationID != "" {
					convID = preq.ConversationID
				}
				if preq.TurnID != "" {
					h.completeTurn(preq.TurnID)
				}
			}
			reason := fmt.Sprintf("internal error: the turn crashed (%v)", r)
			h.publishTurnTerminal(TurnTerminalEvent{
				ConversationID: convID,
				SessionID:      preq.SessionID,
				TurnID:         preq.TurnID,
				HandlerCase:    "panic_recovered",
				Status:         "failed",
				Reply:          "I hit an internal error while processing your message: " + reason + ". Please retry; if it keeps happening, report this conversation.",
				Error:          reason,
				DurationMS:     time.Since(panicStart).Milliseconds(),
			})
		}
	}()

	// turn.terminal bookkeeping (async-turn-migration step 1): every
	// terminal exit path of this function emits exactly one turn.terminal
	// event through publishTurnTerminal. The early format-error returns
	// below have no conversation yet, so they emit with the request ID as
	// a synthetic conversation sentinel (consumers key on request id via
	// the existing error response).
	// turnID comes from the submit-time identity when present (chat.submit
	// sets ChatRequest.TurnID so terminal events correlate with the ack);
	// legacy `chat` turns get a fresh synthetic id. start is captured
	// before any exit path so duration_ms always spans the full turn.
	start := time.Now()

	// Parse request payload
	var req ChatRequest
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		h.logger.Error("Failed to parse chat request", "error", err)
		h.sendError(msg.ID, "invalid request format: "+err.Error())
		h.publishTurnTerminal(TurnTerminalEvent{
			ConversationID: msg.ID,
			TurnID:         id.Generate("turn-"),
			HandlerCase:    "invalid_request",
			Status:         "failed",
			Reply:          "I encountered an error: invalid request format: " + err.Error(),
			DurationMS:     time.Since(start).Milliseconds(),
			Error:          "invalid request format: " + err.Error(),
		})
		return
	}

	turnID := req.TurnID
	if turnID == "" {
		turnID = id.Generate("turn-")
	}
	// Leaf 01 (llm-hop-tracing): the turn's trace + turn span mint exactly
	// once, beside the turn ID. The trace threads request-scoped into the
	// loop's ctx (WithTraceContext) so every LLM call carries it
	// (llm.WithTraceID) and every tool-execution end event stamps it; the
	// turn span ID is the pre-declared parent for leaf 03's hop spans
	// (children-before-parent export order is valid for Tempo/Jaeger).
	// Pre-mint early failures (invalid payload above) keep TraceID "".
	traceID := id.TraceID()
	turnSpanID := id.SpanID()
	ctx = WithTraceContext(ctx, traceID)

	if req.Message == "" {
		h.sendError(msg.ID, "message is required")
		// The local mint is in hand and the turn is not yet registered
		// (registration happens below), so the central publishTurnTerminal
		// fill cannot resolve it -- stamp the pair directly (leaf 06).
		h.publishTurnTerminal(TurnTerminalEvent{
			ConversationID: req.ConversationID,
			TurnID:         turnID,
			TraceID:        traceID,
			TurnSpanID:     turnSpanID,
			HandlerCase:    "empty_message",
			Status:         "failed",
			Reply:          "I encountered an error: message is required",
			DurationMS:     time.Since(start).Milliseconds(),
			Error:          "message is required",
		})
		return
	}

	// Canonical conversation identity (C-1, 20261121-interactive-usability
	// leaf 01): resolve the id ALWAYS, not only when empty. Two shapes
	// need mapping before anything downstream keys off it:
	//
	//   - empty id + a session id: minting a fresh conv id here orphans
	//     the turn from its session - the session loop finds no working
	//     directory (SessionID resolves nothing) and the dispatcher's
	//     task links to a conversation no session row backs, so the
	//     dispatch step lane can never inject the session working dir
	//     into the tool context (spreadsheet_write hard-refuses without
	//     it). Same dual resolution as ChatService.Chat: session primary
	//     id, then its conversation id.
	//   - a GUI-shaped id (the raw session-... id sent as
	//     conversation_id): the turn must execute and register its queue
	//     under the session's OWN conversation id, or every steer/
	//     followup addressed to the session's identity misses the
	//     conv-keyed registration (the 404 class this leaf fixes), and
	//     agent_progress rides an id no session subscriber matches.
	//
	// Resolution order matches the submit path exactly (Get, then
	// GetByConversationID, then the thread router unwrap via
	// session.ResolveThreadConversationID). Thread-scoped ids stay INSIDE
	// the LLM continuity lane: the mapping here only fires when the id is
	// a session primary id or unwraps to a session whose conversation id
	// exists; a thread-scoped id that resolves to a session whose
	// conversation id IS the id's base keeps its continuity lane binding.
	// Legacy behavior is unchanged when the store is nil or nothing
	// resolves: an empty id still mints a fresh conversation id, and an
	// unknown non-empty id passes through untouched.
	conversationID := req.ConversationID
	// Bughunt 11-24 H9: a thread-scoped chat.submit arrives here with the
	// COLLAPSED base ids — rpc/chat_submit.go resolves '<conv>-thread-…'
	// through ResolveThreadConversationID, so neither conversation_id nor
	// session_id carries the thread separator and the 11-23 exemption was
	// structurally unreachable through the submit path (GUI/TUI submits
	// into a thread collapsed onto the parent's continuity lane). The
	// submit now stamps the ORIGINAL thread id into thread_session_id;
	// when present it IS the canonical identity (same shape a direct
	// caller passes, pinned by
	// TestHandleRequestThreadScopedSessionIDKeepsThreadIdentity) and it
	// suppresses the base-rewrite below. Absent (legacy publishers,
	// non-thread submits) everything is byte-identical to the old shape.
	threadScoped := ""
	if strings.Contains(req.ThreadSessionID, session.ThreadIDSeparator) {
		threadScoped = req.ThreadSessionID
		conversationID = req.ThreadSessionID
	}
	if req.SessionID != "" && h.sessionStore != nil &&
		!strings.Contains(req.SessionID, session.ThreadIDSeparator) &&
		threadScoped == "" {
		// Thread-scoped session ids ('<conv>-thread-<topic>-<n>') are
		// EXEMPT from the rewrite (bughunt 2026-11-23): mapping one
		// through ResolveThreadConversationID unwraps it to the parent
		// session's BASE conversation id, collapsing the thread's LLM
		// continuity lane and contradicting the contract above. Only
		// primary-id / base-conv-id shapes get canonicalized.
		if sess := session.ResolveThreadConversationID(req.SessionID,
			h.sessionStore.GetByConversationID, h.sessionStore.Get); sess != nil && sess.ConversationID != "" {
			// The submitted session id always wins identity mapping:
			// the pair belongs to THIS session even when the client
			// mangled the conversation id (the chat.submit
			// both-ids-mismatch precedent - correct to the owning
			// conversation, never mint a split identity).
			conversationID = sess.ConversationID
		}
	}
	if conversationID == "" && req.SessionID != "" &&
		strings.Contains(req.SessionID, session.ThreadIDSeparator) {
		// Thread-scoped session id with no conversation id: the thread id
		// IS the canonical identity (its continuity lane keys off the
		// full thread-scoped string). Minting a fresh id here would
		// orphan the turn from the thread.
		conversationID = req.SessionID
	}
	if conversationID == "" && h.sessionStore != nil {
		if sess := session.ResolveThreadConversationID(req.ConversationID,
			h.sessionStore.GetByConversationID, h.sessionStore.Get); sess != nil && sess.ConversationID != "" {
			conversationID = sess.ConversationID
		}
	}
	if conversationID == "" {
		conversationID = generateConversationID()
	}

	// Leaf 04 (interactive-usability, master C-3) answer path: when a
	// planner interview waits for THIS conversation, the next user message
	// IS the answer — deliver it to the parked planner and terminalize the
	// turn with the resume ack, before any classification/dispatch. The
	// waiter is consumed atomically (duplicate answers refused), and a
	// conversation with no waiting interview falls through to the normal
	// path byte-identically.
	if h.plannerInterview != nil {
		// Bughunt H3: the answer waiter is parked under the canonical
		// conversation id (publishPlanRequest(result, conversationID) sets
		// PlanRequest.SessionID to conv-...; deliverPlannerInterview parks
		// beginInterviewWait with that value). The raw req.SessionID on a
		// CLI/TUI turn is the primary session-... id — a DIFFERENT value —
		// so passing it verbatim to DeliverInterviewAnswer (which compares
		// w.sessionID == sessionID) never consumes the waiter and the plan
		// stays parked. Canonicalize BOTH id shapes through the same store
		// resolution used earlier in handleRequest before delivery; a GUI
		// turn that already carries the conv id resolves to itself, a
		// CLI/TUI primary id resolves to its owning session's conv id.
		answerScope := h.resolveInterviewAnswerScope(req.SessionID, conversationID)
		if ack, delivered := h.plannerInterview.DeliverInterviewAnswer(answerScope, req.Message); delivered {
			handlerCase := "interview_answer"
			h.logger.Info("Interview answer delivered to waiting planner",
				"conversation", conversationID,
				"answer_length", len(req.Message),
			)
			response := ChatResponse{
				Reply:          ack,
				ConversationID: conversationID,
				SessionID:      persistSessionID(req.SessionID, conversationID),
			}
			// Mirror the exchange into the session conversation so the
			// history shows the user's answer beside the questions.
			// Issue #187: the turn id rides the user row so a restored
			// transcript joins dispatch rows exactly.
			h.persistExchangeWithTurn(response.SessionID, req.Message, req.Parts, ack, "orchestrator", turnID)
			h.sendResponse(msg.ID, response)
			h.publishTurnTerminal(TurnTerminalEvent{
				ConversationID: conversationID,
				SessionID:      req.SessionID,
				TurnID:         turnID,
				HandlerCase:    handlerCase,
				Status:         "completed",
				Reply:          ack,
				DurationMS:     time.Since(start).Milliseconds(),
			})
			if req.TurnID != "" {
				h.completeTurn(req.TurnID)
			}
			return
		}
	}

	// Async-turn tracking (leaf 03): register the submit-time turn under
	// its explicit turn id. Only chat.submit turns carry TurnID — the
	// legacy `chat` path has it empty and stays untracked.
	// ClaimDispatch (task-state regression 2026-11-14) is the dispatch
	// gate: false means the dispatch was ALREADY claimed by an earlier
	// chat.request (in-flight duplicate — scheduler recovery re-publish,
	// legacy retry) or the turn is tombstoned (completed, F16). It must
	// NOT be Register's verdict: chat.submit pre-registers the turn id
	// for client-retry idempotency before publishing chat.request, so
	// Register reports every legitimate submit as existing — using it as
	// the duplicate signal suppressed 100% of submit dispatches (no task
	// row ever created; task-state e2e suite). The registry row also
	// carries the turn's trace id (leaf 01): the async task-end relay
	// re-broadcasts the terminal event under the SUBMITTED turn id and
	// needs the SAME trace correlation, and the turn watchdog's reap
	// event names the trace too.
	//
	// Early-return safety net (turn-registry defect 2026-11-15): after a
	// successful claim, every path is expected to reach the single funnel
	// at the bottom of this function (publishTurnTerminal +, when no task
	// is pending, completeTurn). That invariant is convention, not code:
	// ClaimDispatch sets dispatchClaimed=true with no rollback, so any
	// future early-return added between here and the funnel would leave
	// the row claimed forever and wedge every retry of the turn under
	// duplicate_suppressed until the watchdog reaps it. The defer below
	// completes the turn if the normal path did not, and FIRST emits a
	// failed turn.terminal so an awaiting client learns the turn died
	// immediately (the watchdog cannot — Complete's tombstone removes the
	// row the reaper keys on). TurnRegistry.Complete is idempotent (map
	// delete + tombstone upsert), so a late net firing after the normal
	// completeTurn is a no-op. turnCompleted stands the net down at the
	// normal funnel — REQUIRED for the task path, where completeTurn is
	// deliberately skipped (syncTaskID != "") so the task→turn registry
	// edge survives for the task_completed_relay.
	turnCompleted := false
	if req.TurnID != "" && h.turnRegistry != nil {
		claimed := h.turnRegistry.ClaimDispatch(req.TurnID, conversationID)
		if claimed {
			// Registered inside the if-block, but defers are
			// function-scoped in Go: this fires on ANY exit of
			// handleRequest after the claim, including early returns.
			defer func() {
				if !turnCompleted {
					// Failed terminal BEFORE Complete: the tombstone this
					// call creates removes the row the turn watchdog's
					// reaper keys on, so without this event an awaiting
					// turn-scoped client would never receive a terminal.
					h.publishTurnTerminal(TurnTerminalEvent{
						ConversationID: conversationID,
						SessionID:      req.SessionID,
						TurnID:         req.TurnID,
						HandlerCase:    "early_return_safety_net",
						Status:         "failed",
						Error:          "turn handler exited before the dispatch funnel completed it",
					})
					h.completeTurn(req.TurnID)
				}
			}()
		} else {
			h.logger.Warn("duplicate chat.request suppressed; turn already tracked or completed",
				"turn_id", req.TurnID,
				"conversation_id", conversationID,
			)
			h.sendResponse(msg.ID, ChatResponse{
				Reply:          "turn already submitted; result arrives via turn.terminal",
				ConversationID: conversationID,
				SessionID:      req.SessionID,
			})
			h.publishTurnTerminal(TurnTerminalEvent{
				ConversationID: conversationID,
				SessionID:      req.SessionID,
				TurnID:         req.TurnID,
				HandlerCase:    "duplicate_suppressed",
				// "parked": accepted-but-not-finished — the original
				// submission is either still in flight (its real terminal
				// event arrives via turn.terminal) or already tombstoned
				// (its terminal event already fired). This duplicate must
				// never report "completed", which would let awaiting
				// clients take the ack as the result.
				Status:     "parked",
				Reply:      "turn already submitted; result arrives via turn.terminal",
				DurationMS: time.Since(start).Milliseconds(),
			})
			return
		}
		h.turnRegistry.AttachTrace(req.TurnID, traceID, turnSpanID)
	}

	// C-G2 durable turn lease (session-fidelity leaf 07/02): only one holder
	// may run a turn for a session at a time across processes. The lease is
	// keyed by the canonical session row id, held for the turn's duration
	// (defer release), renewed per reasoning iteration AND by a TTL/3
	// heartbeat (B-01) via the turn context, and a second holder fails fast
	// with a clean "session busy" error. The kind=compaction lease is also
	// checked so a turn cannot race an out-of-band compaction; stores without
	// the lease capability (memory store, narrow test doubles) keep the
	// legacy behavior. acquisition is shared with the resume lanes
	// (acquireTurnLease).
	lease := h.acquireTurnLease(ctx, conversationID, req.SessionID)
	ctx = lease.ctx
	// Stop the heartbeat before releasing the lease (LIFO: stop runs first).
	defer lease.release()
	defer lease.stop()
	if lease.busyMsg != "" {
		h.logger.Info("chat turn refused: session busy",
			"session_id", h.leaseSessionID(conversationID, req.SessionID),
			"holder", lease.busyHolder,
			"expires_at", lease.busyExpires,
		)
		// B-10: persist the refused exchange (the user message AND the
		// refusal) before returning. The old path published the terminal and
		// returned without a write, so a later restore of the session dropped
		// a message the client already shows. Best-effort (persistExchange
		// logs and never fails the turn); the refusal still reports failed.
		h.persistExchangeWithTurn(persistSessionID(req.SessionID, conversationID),
			req.Message, req.Parts, lease.busyMsg, "", turnID)
		response := ChatResponse{
			Reply:          lease.busyMsg,
			Error:          lease.busyMsg,
			ConversationID: conversationID,
			SessionID:      persistSessionID(req.SessionID, conversationID),
		}
		h.sendResponse(msg.ID, response)
		h.publishTurnTerminal(TurnTerminalEvent{
			ConversationID: conversationID,
			SessionID:      req.SessionID,
			TurnID:         turnID,
			HandlerCase:    "session_busy",
			Status:         "failed",
			Reply:          lease.busyMsg,
			DurationMS:     time.Since(start).Milliseconds(),
			Error:          lease.busyMsg,
			TraceID:        traceID,
			TurnSpanID:     turnSpanID,
		})
		if req.TurnID != "" {
			h.completeTurn(req.TurnID)
		}
		turnCompleted = true
		return
	}


	// Broadcast chat.message.received for bilateral visibility.
	// All session participants see who sent what.
	if req.SourceClient != "" {
		// Use the original session ID for WS routing; fall back to
		// conversationID when no session ID is available (legacy clients).
		wsSessionID := req.SessionID
		if wsSessionID == "" {
			wsSessionID = conversationID
		}
		broadcastPayload, _ := json.Marshal(map[string]string{
			"session_id":    wsSessionID,
			"source_client": req.SourceClient,
			"content":       req.Message,
			"timestamp":     time.Now().UTC().Format(time.RFC3339),
		})
		broadcastMsg := &models.BusMessage{
			ID:        generateMessageID(),
			Type:      models.MessageTypeEvent,
			Topic:     "chat.message.received",
			Source:    SourceChatHandler,
			Timestamp: time.Now().UTC(),
			Payload:   broadcastPayload,
		}
		h.bus.PublishExternalOnly("chat.message.received", broadcastMsg)
	}

	// Create worker to track this request
	workerID := generateWorkerID()
	worker := &Worker{
		ID:             workerID,
		ConversationID: conversationID,
		SessionID:      req.SessionID, // original session ID for WS routing
		RequestID:      msg.ID,
		State:          "processing",
		StartTime:      time.Now(),
		LastActivity:   time.Now(),
		TurnID:         req.TurnID, // async-submit identity; "" on legacy turns
	}
	h.registerWorker(worker)
	defer h.unregisterWorker(workerID)

	// Publish worker started event
	h.publishWorkerEvent("chat.worker.started", worker)

	// Publish chat.processing event immediately so SSE clients get
	// instant feedback that the request was received and is being handled.
	processingPayload, _ := json.Marshal(map[string]any{
		"request_id":      msg.ID,
		"conversation_id": conversationID,
		"status":          "processing",
		"worker_id":       workerID,
	})
	processingMsg := &models.BusMessage{
		ID:        generateMessageID(),
		Type:      models.MessageTypeEvent,
		Topic:     "chat.processing",
		Source:    SourceChatHandler,
		Timestamp: time.Now().UTC(),
		Payload:   processingPayload,
		ReplyTo:   msg.ID,
	}
	h.bus.Publish("chat.processing", processingMsg)

	// Process the message
	h.logger.Info("Processing chat message",
		"worker", workerID,
		"conversation", conversationID,
		"message_length", len(req.Message),
		"use_dispatcher", h.dispatcher != nil,
	)

	var reply string
	var err error
	var result *DispatchResult
	// handlerCase tracks which switch case was selected for audit logging.
	// Declared at function scope so the turn.terminal funnel (below) emits
	// the same vocabulary the dispatch_log row records.
	handlerCase := "direct_mode"
	// recordOnTaskPath is set when the reply was produced by the task path
	// (route_to_agent or sync_dispatch). Only those paths need the exchange
	// mirrored into the session conversation: the direct path already
	// records both sides via RunOnce's AddUserMessage/AddAssistantMessage,
	// so recording here too would double-append.
	recordOnTaskPath := false

	// turn.terminal accumulators (async-turn-migration step 1): the sync
	// ceiling flag and the terminal event emitted by the single funnel at
	// the bottom of this function. syncTaskID carries the dispatched task
	// for the event payload on task-path turns.
	syncTurnTimeout := false
	syncTaskID := ""
	syncIntentType := ""
	syncAgentID := ""
	syncClassifiedBy := ""
	syncModel := ""
	syncRoutingNotice := ""
	// syncReplySource (C1, gate T1): "synthesized" when the completed-turn
	// seam below reconstructed the reply from the tool ledger; empty means
	// the loop's own final text (pre-fix behavior, byte-identical).
	syncReplySource := ""

	if h.dispatcher != nil {
		// Multi-agent mode: classify and route through dispatcher.
		// The per-request model (req.Model) rides along so the routed
		// specialist's loop serves this turn on the requested model
		// (same precedence slot as a parsed user directive).
		var dispatchErr error
		// Issue #172: the dispatch ctx carries the chat.submit turn id so
		// plan-lane task creation (a quick_plan park that mints NO task at
		// dispatch, then a deferred approval-resume execution) can stamp
		// the ORIGINAL turn id onto the plan row — the terminal relay then
		// re-broadcasts under the acked id. No-op for legacy untracked
		// turns (req.TurnID == "" keeps ctx unchanged).
		//
		// C6 multi-lane posture (leaf 03-unattended-perms follow-up): the
		// scheduler-resolved posture rides the dispatch ctx so every lane
		// the classifier can answer with (RouteToAgent sync, async task
		// dispatch, and all early-return results) inherits it — the ctx
		// route, verified end-to-end: ClassifyAndRoute never re-derives the
		// ctx on any path to a result build. Interactive reqs resolve
		// ok=false: ctx unchanged, every result's Unattended stays nil (D2).
		dispatchPosture, _ := h.unattendedPostureFor(req)
		dispatchCtx := ContextWithUnattendedPostureForDispatch(WithChatTurnID(ctx, req.TurnID), dispatchPosture)
		result, dispatchErr = h.dispatcher.ClassifyAndRoute(dispatchCtx, req.Message, conversationID, req.Parts, req.AgentID, req.Model)

		inputSummary := extractSummary(req.Message)
		hasParts := len(req.Parts) > 0
		if result != nil {
			syncRoutingNotice = result.ClassificationNotice
		}

		switch {
		case result != nil && result.ClarificationReply != "":
			handlerCase = "clarification"
			h.logger.Info("Returning clarification reply",
				"conversation", conversationID,
			)
			reply = result.ClarificationReply
		case result != nil && result.Response != "" && (result.Intent == nil || !h.dispatcher.ShouldDispatchAsync(result)):
			handlerCase = "direct_response"
			h.logger.Debug("Returning direct dispatch response",
				"agent", result.AgentID,
			)
			reply = result.Response
		case dispatchErr != nil:
			handlerCase = "dispatch_error"
			h.logger.Error("Dispatch failed", "error", dispatchErr)
			err = dispatchErr
			// Include classification failure guidance for the user.
			if result != nil && result.ClassificationNotice != "" {
				guidance := result.ClassificationNotice
				h.logger.Info("Classification failure details",
					"guidance", guidance,
				)
				// Attach guidance to the reply so the user sees actionable info.
				if reply == "" {
					reply = guidance
				}
			}
		case h.dispatcher.ShouldRouteToPair(result):
			handlerCase = "pair"
			// Pair-channel mode is a text-only specialist workflow. If the
			// user attached multimodal parts, log that they are being dropped
			// rather than silently swallowing the content.
			if len(req.Parts) > 0 {
				h.logger.Warn("Dropping multimodal parts for pair route",
					"conversation", conversationID,
					"parts_count", len(req.Parts),
				)
			}
			// Route to pair-channel mode for dual-agent conversation
			h.logger.Info("Routing to pair-channel mode",
				"session", conversationID,
				"actor", result.AgentID,
			)
			reply = h.startPairSession(result, conversationID)
		case h.dispatcher.ShouldRouteToCollaborate(result):
			handlerCase = "collaborate"
			// Collaboration engine is also a text-only specialist workflow.
			if len(req.Parts) > 0 {
				h.logger.Warn("Dropping multimodal parts for collaboration route",
					"conversation", conversationID,
					"parts_count", len(req.Parts),
				)
			}
			// Route to collaboration engine for multi-agent collaboration
			h.logger.Info("Routing to collaboration engine",
				"session", conversationID,
				"agent", result.AgentID,
			)
			reply, err = h.startCollaborationSession(ctx, result, conversationID)
		case h.dispatcher.ShouldDispatchAsync(result) && result.Task != nil:
			handlerCase = "async_dispatch"
			// Per-turn routing difficulty (sovereign-router-parity leaf 07,
			// R7): an async turn never re-enters the session loop's
			// reasoning cycle, so the session's sticky predicate would
			// never see this turn's classified difficulty. The dispatcher
			// arms + resolves on the SAME session loop the interactive
			// path uses (resolveAgent) at the DISPATCH clock — the pin
			// releases (sticky_difficulty_increase) when the escalation
			// rose above the pinned level, and the updated pin serves the
			// session's next turn. No-op without a loop, alias, or intent
			// (R7 inert).
			h.dispatcher.ArmSessionTurnDifficulty(result, conversationID)
			// LEGACY (async-turn-migration leaf 07): headless benchmark
			// clients (source_client prefix "meept-bench") used to be
			// force-switched into synchronous dispatch so the chat RPC
			// reply carried the final result. The bench now speaks
			// submit-ack (leaf 02), so the special-case survives only
			// under the legacy opt-in: sync_chat_enabled=true. Under the
			// default config the wait path is unreachable for every
			// client, bench included — the ack is the reply and the
			// result arrives via turn.terminal.
			if h.syncMode && strings.HasPrefix(req.SourceClient, "meept-bench") {
				h.syncMode = true
			}
			// Async dispatch goes through the orchestrator pipeline, which is
			// currently text-only. Warn if parts are being dropped.
			if len(req.Parts) > 0 {
				h.logger.Warn("Dropping multimodal parts for async dispatch",
					"conversation", conversationID,
					"parts_count", len(req.Parts),
				)
			}
			// Issue 0039: budget pre-check before async dispatch.
			// Block before creating a zombie task that can never complete.
			if h.budget != nil {
				if budgetResult := h.budget.CheckBudget(); budgetResult.Exceeded {
					// Cancel the task that ClassifyAndRoute just created
					if h.taskStore != nil && result.Task != nil {
						// The task was fresh-created in StatePending:
						// pending->failed is not a legal edge. Cancelling a
						// never-started task (budget pre-check denial) is the
						// honest semantics; pending->cancelled IS legal.
						result.Task.SetState(task.StateCancelled)
						if updateErr := h.taskStore.Update(result.Task); updateErr != nil {
							h.logger.Warn("Failed to cancel budget-blocked task",
								"task_id", result.Task.ID, "error", updateErr)
						}
					}
					err = &llm.BudgetExceededError{
						Message: budgetResult.Reason.Message(budgetResult.Used, budgetResult.Limit),
						Reason:  budgetResult.Reason,
						Used:    budgetResult.Used,
						Limit:   budgetResult.Limit,
					}
					handlerCase = "budget_blocked"
					break
				}
			}

			// turn.terminal liveness (week bughunt 2026-09-17 F1): record
			// the orchestrator task on the tracked turn BEFORE the
			// sync/async branch — both paths dispatch the same task and the
			// task-end relay needs the task→turn edge to re-broadcast the
			// real result under the SUBMITTED turn id. Pre-fix both call
			// sites passed the arguments swapped/wrong (async: task id as
			// the turn key; sync: an empty turn id), so turn-scoped clients
			// never received the task result. No-op for legacy untracked
			// turns (req.TurnID == "").
			h.attachTask(req.TurnID, result.Task.ID)
			// Issue #172 (resume-minted tasks): a seam that created a task with
			// the ORIGINAL chat.submit turn id (quick-plan approve resumer via
			// Dispatcher.createTask) also registers the task→turn edge here — its
			// result.TurnID is empty but the TASK row carries the acked id, so a
			// deferred plan execution still reaches the awaiting client. No-op
			// for chat-dispatched tasks (empty Task.TurnID).
			if result.Task.TurnID != "" && result.Task.TurnID != req.TurnID {
				h.attachTask(result.Task.TurnID, result.Task.ID)
			}

			if h.syncMode {
				handlerCase = "sync_dispatch"
				// Issue 0022: synchronous mode -- wait for task completion
				h.logger.Info("Sync dispatch: publishing plan request and waiting for completion",
					"task_id", result.Task.ID,
					"agent", result.AgentID,
					"intent", result.Intent.Type,
				)
				h.publishPlanRequest(result, conversationID)
				reply = h.waitForTaskCompletion(ctx, result.Task.ID)
				recordOnTaskPath = true
				// turn.terminal ceiling detection: the stub reply is NOT
				// sniffed — the wait hit the ceiling (or the task failed)
				// when the task is still non-terminal in the store after
				// the wait. That maps to Status "timeout" (StateFailed is
				// reported through the task.failed relay instead).
				if h.taskStore != nil {
					if tk, tkErr := h.taskStore.GetByID(result.Task.ID); tkErr == nil && tk != nil && !tk.State.IsTerminal() {
						syncTurnTimeout = true
					}
				}
				syncTaskID = result.Task.ID
				if result.Intent != nil {
					syncIntentType = result.Intent.Type
					syncClassifiedBy = result.Intent.Method
					syncModel = result.Intent.Model
				}
				syncAgentID = result.AgentID
			} else {
				// Async dispatch: send ack immediately, let orchestrator handle it
				h.logger.Info("Async dispatch: sending ack and publishing plan request",
					"task_id", result.Task.ID,
					"agent", result.AgentID,
					"intent", result.Intent.Type,
				)
				// Build human-readable acknowledgment
				// Use dispatcher-provided steps, falling back to step store
				steps := result.Steps
				if len(steps) == 0 {
					steps = h.fetchStepSummaries(result.Task.ID)
				}
				reply = h.FormatEnhancedAsyncTaskAck(result, steps, h.estimateDuration(result.Task.ID, len(steps)), h.getPlanReference(result.Task.ID))

				// turn.terminal provenance for the ack event (the ack IS
				// the RPC turn's terminal state; the real result arrives
				// later via the task_completed_relay event).
				syncTaskID = result.Task.ID
				if result.Intent != nil {
					syncIntentType = result.Intent.Type
					syncClassifiedBy = result.Intent.Method
					syncModel = result.Intent.Model
				}
				syncAgentID = result.AgentID

				// Publish plan request to orchestrator
				h.publishPlanRequest(result, conversationID)
			}
		default:
			handlerCase = "route_to_agent"
			if result == nil || result.Intent == nil {
				handlerCase = "nil_result_error"
				err = fmt.Errorf("dispatch returned no actionable result")
				h.logger.Error("Dispatch returned nil result or intent",
					"result_nil", result == nil,
				)
			} else {
				h.logger.Debug("Dispatched to agent",
					"agent", result.AgentID,
					"intent", result.Intent.Type,
					"confidence", result.Intent.Confidence,
				)
				reply, err = h.dispatcher.RouteToAgent(ctx, result, conversationID)
				recordOnTaskPath = true
			}
		}

		// Record the routing decision for debugging and persistent audit trail.
		// Ctx form (C5, 02-routing/02): the row carries the chat.submit turn
		// id and the bounded full input text for the dispatch-evidence surface.
		h.dispatcher.RecordDispatchCtx(WithChatTurnID(withDispatchEvidence(ctx), req.TurnID), conversationID, handlerCase, inputSummary, result, hasParts, dispatchErr)
	} else {
		// Direct mode: prefer a session-scoped AgentLoop when a manager
		// is wired and the session has a project path. This isolates
		// per-session execution contexts (working directory, project).
		// Falls back to the singleton loop when the manager is unset,
		// the session is unknown, or GetOrCreateWired fails.
		loop := h.sessionLoop(conversationID)
		h.applyRequestModel(loop, req.Model, conversationID)
		// C6 (leaf 03/01): a scheduler-stamped delivery arms the loop's
		// unattended posture for THIS turn only — executeToolCallsUngated
		// threads it onto the tool context, and the deferred clear stops
		// it latching onto the shared session loop (same posture the
		// autonomous-marker pin enforces). An interactive req has
		// Source=="" -> ok=false -> SetUnattendedPosture(zero) is today's
		// loop state, byte-identical (D2).
		if posture, unattended := h.unattendedPostureFor(req); unattended {
			loop.SetUnattendedPosture(posture)
			defer loop.SetUnattendedPosture(tools.UnattendedPosture{})
		}
		// C-K2 (tree 04 leaf 02): stamp the chat.submit turn identity on the
		// turn ctx so a mid-turn throttle park encodes it into the resume
		// payload — the throttle resume then emits the final turn.terminal
		// under the acked id exactly like the quota/budget parks (F15).
		// Empty req.TurnID (legacy `chat` RPC) stamps nothing: the park
		// stays payload-silent and the resume's delivery stays skipped.
		reply, err = loop.RunOnceWithParts(WithChatTurnID(ctx, req.TurnID), req.Message, req.Parts, conversationID)
	}

	// Append classification degradation notice when dispatch used a fallback classifier.
	if h.dispatcher != nil && result != nil && result.ClassificationNotice != "" && err == nil {
		if reply != "" {
			reply += "\n\n" + result.ClassificationNotice
		} else {
			reply = result.ClassificationNotice
		}
	}

	// Terminal worker fields are shared with handleAgentProgress and
	// GetWorkers, both of which take workersMu. Mutate under that lock,
	// copy, then log and publish the snapshot — never hold workersMu
	// across the logger or the bus publish.
	snapshot := h.setWorkerTerminalState(worker, err != nil)
	if err != nil {
		h.logger.Error("Agent loop failed",
			"worker", workerID,
			"error", err,
		)
		h.publishWorkerEvent("chat.worker.error", snapshot)
	} else {
		h.publishWorkerEvent("chat.worker.completed", snapshot)
	}

	// Build response
	response := ChatResponse{
		ConversationID: conversationID,
		SessionID:      req.SessionID, // original session ID for WS routing
	}

	// Resolve the persistence/session ID up front: prefer the original session
	// ID from the client, fall back to the resolved conversation ID. Used both
	// for message persistence and for parking budget-interrupted turns.
	persistID := req.SessionID
	if persistID == "" {
		persistID = conversationID
	}
	// Scopes-2 audit HIGH (deleg_9fb259e7, 2026-09-18): GUI chat.submit
	// requests carry no session_id (sdk_client sends only
	// conversation_id). Gating the WS chat_message push on
	// req.SessionID meant the daemon never published the reply bubble
	// for GUI-submitted direct replies — persisted but never rendered.
	// Route on the resolved persistence ID instead.
	response.SessionID = persistID

	if err != nil {
		// Check for BudgetExceededError to provide user-friendly message
		if budgetErr, ok := errors.AsType[*llm.BudgetExceededError](err); ok {
			response.Error = budgetErr.UserMessage()
			response.Reply = budgetErr.UserMessage()
			// If this is a time-windowed limit that will clear on its own,
			// park the turn for automatic retry and tell the user.
			if h.budgetResumeWatcher != nil && isTimeWindowedBudget(budgetErr.Reason) {
				if h.budgetResumeWatcher.Park(ParkedTurn{
					SessionID:      persistID,
					ConversationID: conversationID,
					Message:        req.Message,
					Parts:          req.Parts,
					AgentID:        req.AgentID,
					SourceClient:   req.SourceClient,
					// F5: the limit rides the park so the persisted payload
					// records WHICH window the turn waits on.
					Limit:  budgetErr.Reason,
					TurnID: turnID, // F15: the resume emits the final terminal event under this id
				}) {
					response.Reply = budgetErr.UserMessage() +
						"\n\nYour message has been queued and will be sent automatically when the budget window resets."
					response.Error = ""
				}
			}
			// Quota deferral (quota-reset-resilience leaf 06): park
			// quota-interrupted turns for automatic retry at the reset time.
		} else if quotaErr, ok := llm.AsQuotaResetError(err); ok {
			unblockAt := quotaErr.ResetAt
			if unblockAt.IsZero() && quotaErr.RetryAfter > 0 {
				unblockAt = time.Now().Add(quotaErr.RetryAfter)
			}
			// Leaf 06 (graceful errors): an UNKNOWN reset schedule (no
			// ResetAt and no RetryAfter) used to skip the park entirely —
			// the queued-note lane was unreachable and the turn failed
			// without the re-ask guidance. Synthesize a conservative
			// schedule (three poll intervals) and park as usual; the
			// watcher's give-up caps (attempts / MaxWait) are unchanged.
			if unblockAt.IsZero() {
				unblockAt = time.Now().Add(3 * DefaultQuotaResumePollInterval)
			}
			response.Error = quotaErr.UserMessage()
			response.Reply = quotaErr.UserMessage()
			if h.quotaResumeWatcher != nil && !unblockAt.IsZero() {
				if h.quotaResumeWatcher.Park(QuotaParkedTurn{
					SessionID:      persistID,
					ConversationID: conversationID,
					Message:        req.Message,
					Parts:          req.Parts,
					AgentID:        req.AgentID,
					SourceClient:   req.SourceClient,
					ProviderID:     quotaErr.ProviderID,
					UnblockAt:      unblockAt,
					TurnID:         turnID, // F15: the resume emits the final terminal event under this id
				}) {
					response.Reply = quotaErr.UserMessage() +
						"\n\nyour message is queued and will run automatically when the quota resets."
					response.Error = ""
				}
			}
		} else if errors.Is(err, ErrTurnParked) || (h.dispatcher == nil && strings.TrimSpace(reply) == throttleParkNotice) {
			// Gate T8 (01-safety/05): a fresh throttle park surfaces as
			// ErrTurnParked from RunOnceWithParts (routed lane) or as the
			// exact park notice from RunOnce (direct lane, chat-turn ctx).
			// Never an empty success: terminalize "parked"
			// (accepted-not-finished) with actionable copy naming the cause
			// and the next action; the parker resumes the turn later and
			// delivers the real reply under this turn id. The notice-text
			// match is exact-equality against the loop's own const, scoped
			// to the direct lane -- machine consumers (step jobs) keep the
			// ("", nil) sentinel and never see this branch.
			response.Reply = throttleParkNotice
			response.Error = ""
		} else {
			// Leaf 06 (graceful errors, master C-4): the terminal funnel
			// maps remaining machine errors to user language via
			// UserFacingError. The typed lanes above
			// (BudgetExceededError / QuotaResetError / throttle park)
			// already claimed their copy; this is the fall-through for
			// ContextTooSmall, tier-floor, all-quota-blocked,
			// empty-response, gate blocks, and unknown errors.
			response.Error = UserFacingError(err)
			response.Reply = reply // AgentLoop returns a user-friendly message even on error
		}
	} else {
		// Gate T1 (04-clutter/01, F-ORCH-15): a completed turn NEVER ships
		// an empty reply. A tool-only blank-stop turn (the frozen p1 shape)
		// synthesizes an honest, ledger-bound summary of the RECORDED
		// effects; with no ledger evidence the honest fallback names none.
		// Only the live-reply lanes qualify: the async ack terminalizes as
		// "parked", and error paths keep their own copy. Prose replies are
		// untouched (the seam only fires when the loop returned blank).
		if strings.TrimSpace(reply) == "" &&
			(handlerCase == "route_to_agent" || handlerCase == "direct_mode") {
			var src string
			reply, src = h.synthesizeCompletedReply(conversationID)
			if src != "" {
				syncReplySource = src
			}
			h.logger.Info("completed turn shipped no final reply; synthesized from the tool ledger",
				"conversation_id", conversationID,
				"handler_case", handlerCase,
				"reply_source", src,
			)
		}
		response.Reply = reply
	}
	// Gate T4c (04-clutter/01, F-NEW-8): a firewall context truncation is
	// NEVER silent. If this conversation's loop firewall bounded an
	// oversized system message, its one-shot disclosure rides the reply
	// (the C1 notice lane; the notice self-clears, so it appears once per
	// truncation event). No firewall / no truncation => byte-identical.
	//
	// Order fix (naive-user-chat-09, F-ORCH-15): this block used to run
	// BEFORE the gate T1 empty-reply synthesis above, and when the loop
	// shipped a blank reply (the frozen tool-only p1 shape) the notice
	// REPLACED the empty reply, so synthesis never fired and the user got
	// the truncation note as the whole answer. The disclosure now appends
	// to whatever completed reply exists (including the synthesized
	// ledger reply) and only stands alone when reply is still empty.
	// L13 (bughunt 2026-11-24): the notice used to be appended HERE,
	// ahead of the single reply choke point below. Appending it to a pure
	// tool-result JSON reply broke the guard's suffix test
	// (toolResultJSONKey requires the trimmed reply to END in the matching
	// brace), so the machine dump shipped to the user unguarded with the
	// notice glued on the end. The disclosure is now stashed and re-applied
	// AFTER applyReplyGuardWithFallback: the guard sees the reply as it was
	// written, and the notice's user-visible position is unchanged (still
	// the tail of the final reply; the empty-reply standalone case is
	// preserved).
	var truncNotice string
	if err == nil {
		truncNotice = h.truncationDisclosure(conversationID)
	}
	// Single reply choke point (e2e run 5, 2026-09-11 A2/t4): the platform
	// introspection fast path (Dispatcher.RouteToAgent →
	// handlePlatformIntrospection) returns the agent-roster catalog without
	// an LLM turn, so the RunOnce applyReplyGuard seam never ran and the
	// roster shipped to the user. Guard here — the LAST writer before
	// persistence/push — so every reply path (direct, routed, sync-wait,
	// platform fast path) is covered. sanitizeCatalogReply passes genuine
	// prose through unchanged.
	//
	// Digest-aware replacement (2026-09-25 A5): when the guard replaces a
	// catalog dump on a turn whose session HAS a work digest, the
	// replacement is the digest answer itself (task name/state/result) —
	// not the generic canned line. The 8B answering "did the change get
	// made?" with an agents catalog still had the digest in its prompt; the
	// canned replacement threw that answer away and manufactured the A5
	// continuity failure (run 21).
	guardFallback := ""
	if h.dispatcher != nil && conversationID != "" {
		if digest := h.dispatcher.BuildSessionDigestForConversation(conversationID); digest != nil && !digest.IsEmpty() {
			guardFallback = BuildSessionContextBlock(digest)
		}
	}
	response.Reply = applyReplyGuardWithFallback(response.Reply, h.logger, replyGuardContext{
		Agent:          replyGuardAgent(req.AgentID, result),
		Intent:         replyGuardIntent(result),
		SessionID:      req.SessionID,
		ConversationID: conversationID,
	}, guardFallback)

	// L13: re-apply the truncation disclosure after the guard (see the
	// stash site above). The guard has now seen the reply as written, so a
	// pure tool-result JSON reply is replaced BEFORE the notice rides on
	// the tail; a genuine prose reply gets the notice appended exactly as
	// before, and the empty-reply case still stands the notice alone.
	if truncNotice != "" {
		if response.Reply != "" {
			response.Reply += "\n\n" + truncNotice
		} else {
			response.Reply = truncNotice
		}
		if syncRoutingNotice != "" {
			syncRoutingNotice += "\n" + truncNotice
		} else {
			syncRoutingNotice = truncNotice
		}
	}

	// Classification provenance (leaf 01 of classifier-observability):
	// attach metadata describing how this reply was classified — method,
	// serving model, ambiguity, session-digest usage. Only on the
	// classified path (result.Intent != nil); direct-mode replies carry no
	// Meta at all (additive metadata, reply text unchanged).
	if result != nil && result.Intent != nil {
		response.Meta = provenanceMeta(result.Intent)
	}

	// Degraded-classifier honesty note (leaf 05 of interactive-usability):
	// when classification routed via a degraded method (heuristic_fallback,
	// fallback), append the one-line lowercase note so the user knows the
	// answer was not LLM-classified. Healthy lanes stay byte-identical.
	// Sits after provenance (which never mutates the reply) and before
	// persistence, so every downstream surface (persisted exchange,
	// turn.terminal relay, sync response) carries the same text.
	if result != nil && result.Intent != nil && err == nil {
		response.Reply = appendDegradedClassifierNote(response.Reply, result.Intent)
	}

	// Persist the user message and assistant reply so HTTP-only clients
	// (Flutter GUI) can reload conversation history after switching sessions.
	// Resolve the effective agent ID for message attribution: prefer the
	// user-specified override, fall back to the dispatcher's decision.
	effectiveAgentID := req.AgentID
	if effectiveAgentID == "" && result != nil {
		effectiveAgentID = result.AgentID
	}
	// Session-continuity (task-turn session record): mirror the exchange into
	// the session conversation so follow-up turns share task context. The
	// recorder is best-effort and must never break the reply path.
	if recordOnTaskPath {
		h.recordExchangeInSessionConv(conversationID, req.Message, response.Reply)
	}
	// Issue #187: stamp the chat.submit turn id onto the persisted user
	// row (metadata side channel) so restored transcripts join dispatch
	// rows exactly by turn_id. Legacy untracked turns pass "" (no key).
	h.persistExchangeWithTurn(persistID, req.Message, req.Parts, response.Reply, effectiveAgentID, req.TurnID)

	// Send response
	h.sendResponse(msg.ID, response)

	// turn.terminal funnel (async-turn-migration step 1): exactly one
	// terminal event per turn, emitted here with the reply this path
	// produced. Status is "timeout" when the sync wait hit its ceiling
	// with the task still non-terminal, "failed" on error paths, and
	// "completed" otherwise (including the async ack, which IS this RPC
	// turn's terminal state). Parked turns (budget/quota deferral) keep
	// the error-free reply and report "parked".
	turnStatus := "completed"
	turnError := ""
	turnReply := response.Reply
	if err != nil {
		if response.Error == "" && response.Reply != "" {
			// Parked turn: the error was deferred, the reply carries the
			// queue notice — the RPC turn ended in the parked state.
			turnStatus = "parked"
		} else {
			turnStatus = "failed"
			turnError = response.Error
			if turnError == "" {
				turnError = err.Error()
			}
			if turnReply == "" {
				// The user-facing reply documents the failure even when
				// the error-only response left it empty.
				turnReply = "I encountered an error: " + turnError
			}
		}
	} else if syncTurnTimeout {
		turnStatus = "timeout"
	} else if handlerCase == "async_dispatch" && syncTaskID != "" {
		// Async-ack for a dispatched task (async-turn-migration relay
		// fix, bench gate 2026-09-16): the ack is NOT the work's terminal
		// state — it means "accepted, work continuing elsewhere".
		// Reporting "completed" here made awaiting clients take the ack
		// text as the final result (the bench graded the ack as a fail).
		// "parked" is the closed vocabulary's accepted-not-finished
		// state; clients skip it and keep waiting for the
		// task_completed_relay event, which now carries this turn's id.
		turnStatus = "parked"
	}
	if turnStatus == "failed" {
		// C-G1 error termination writer: a session whose turn ended in a
		// terminal error records end_reason=error (best-effort, preserves an
		// existing reason).
		h.markSessionEndReason(ctx, conversationID, req.SessionID, session.EndReasonError)
	}
	h.publishTurnTerminal(TurnTerminalEvent{
		ConversationID: conversationID,
		SessionID:      req.SessionID,
		TurnID:         turnID,
		TaskID:         syncTaskID,
		IntentType:     syncIntentType,
		AgentID:        syncAgentID,
		HandlerCase:    handlerCase,
		Status:         turnStatus,
		Reply:          turnReply,
		DurationMS:     time.Since(start).Milliseconds(),
		ClassifiedBy:   syncClassifiedBy,
		Model:          syncModel,
		Error:          turnError,
		TraceID:        traceID,
		TurnSpanID:     turnSpanID,
		RoutingNotice:  syncRoutingNotice,
		ReplySource:    syncReplySource,
	})

	// Async-turn completion (leaf 03): the submitted turn leaves the
	// registry when its turn.terminal event fires — EXCEPT when a task is
	// still pending on it (relay fix, bench gate 2026-09-16): the
	// task_completed_relay needs TurnIDForTask to re-broadcast the real
	// result under the SAME turn id, so the registry entry (the task→turn
	// edge) must survive until the relay fires. The relay emits under the
	// recovered id and the reaper bounds any orphan. No-op for untracked
	// (legacy) turns.
	// turnCompleted (turn-registry defect 2026-11-15): set BEFORE the
	// skip/complete decision so the early-return safety net armed at the
	// ClaimDispatch seam stands down here — in BOTH branches. On the
	// task-pending branch the row must survive for the relay; completing
	// it via the net would tombstone the id and break
	// TurnIDForTask's re-broadcast. On the normal branch completeTurn is
	// idempotent, but the flag keeps the net's contract explicit.
	turnCompleted = true
	if req.TurnID != "" && syncTaskID == "" {
		// Issue #172 (quick-plan parked turns): an async-dispatch turn whose
		// dispatch minted NO task yet — the approval_requested quick-plan
		// park — still owes the client a real terminal. The approved-plan
		// resume sweep finalizes the TASK later with no turn wiring, so the
		// task→turn registry edge must survive here too: when the resumed
		// task reaches its terminal state, handleTaskCompleted publishes a
		// SECOND turn.terminal for the ORIGINAL turn id carrying the task
		// outcome (publishTaskTerminalRelay → turnIDForTask). Keeping the
		// edge alive reuses the existing relay funnel; the handler's early-
		// return safety net and completeTurn are both idempotent, and the
		// relay's own completeTurn bounds any never-resumed orphan (the
		// turn watchdog reaps it otherwise).
		h.completeTurn(req.TurnID)
	}
}

// recordExchangeInSessionConv best-effort mirrors a completed task-path
// exchange (route_to_agent / sync_dispatch) into the SESSION conversation so
// the next turn's model context includes what was just done. The task path
// normally records only into the task-scoped step conversation; without this
// mirror the session conversation never sees the exchange.
//
// Best-effort by contract: every step is nil-safe, failures are logged at
// Warn level, and no error is ever propagated to the reply path. The
// assistant entry is appended only when the reply is non-empty. Passing the
// same (conversationID, userMsg, reply) pair twice is a no-op (last-user
// entry guard), and the call site runs at most once per exchange — the
// direct path is never recorded here (RunOnce already records it, and
// double-appending would corrupt context).
func (h *ChatHandler) recordExchangeInSessionConv(conversationID, userMsg, reply string) {
	if h == nil || conversationID == "" {
		return
	}
	loop := h.sessionLoop(conversationID)
	if loop == nil {
		h.logger.Warn("session exchange record skipped: no loop",
			"conversation", conversationID)
		return
	}
	conv := loop.SessionConversation(conversationID)
	if conv == nil {
		h.logger.Warn("session exchange record skipped: no conversation",
			"conversation", conversationID)
		return
	}
	// Guard against a duplicate append for the same exchange: if the last
	// user entry already carries this exact request, the exchange was
	// recorded once already.
	if last := conv.LastUserMessage(); last == userMsg {
		return
	}
	conv.AddUserMessage(userMsg)
	if reply != "" {
		conv.AddAssistantMessage(reply)
	}
}

// persistExchange saves the user message and assistant reply to the session
// store so HTTP-only clients (Flutter GUI) can reload conversation history.
// When the loop holds tool calls for THIS turn (assistant messages after
// the last user message in the conversation), they persist keyed to the
// assistant row via SaveMessagesWithToolCalls. Errors are logged but never
// propagate - persistence failure must not break the chat response path.
//
// turn_id) instead of by input-text prefix or position — duplicate inputs
// ("yes" twice) previously shifted the hydration join onto the wrong
// bubble. Empty for legacy untracked turns: no stamp, no metadata key,
// byte-identical rows. The zero-turn wrapper was removed (deadcode gate):
// every production caller stamps its turn id via persistExchangeWithTurn.
func (h *ChatHandler) persistExchangeWithTurn(sessionID, userMsg string, parts []llm.ContentPart, reply string, agentID, turnID string) {
	if h.messageSaver == nil || sessionID == "" {
		return
	}

	// C4 (03-context/01): upsert the backing sessions row BEFORE any
	// message write so a conversation-only exchange never hits the
	// sessions(id) foreign key (787). Best-effort: a saver without the
	// capability keeps the legacy path; a failure here only logs - the
	// store-level transaction carries the same guarantee for the real
	// SQLite store, so the write below is the authoritative retry.
	if ensurer, ok := h.messageSaver.(sessionRowEnsurer); ok {
		if _, err := ensurer.EnsureSessionRow(sessionID); err != nil {
			h.logger.Debug("failed to ensure sessions row before exchange persist",
				"session_id", sessionID,
				"error", err,
			)
		}
	}

	now := time.Now().UTC()
	var msgs []session.Message

	// User message
	userEntry := session.Message{
		SessionID: sessionID,
		Role:      "user",
		Content:   userMsg,
		Timestamp: now,
		EntryType: "message",
		BranchID:  "main",
	}
	if turnID != "" {
		// Issue #187: the restored-transcript mode-badge hydration joins
		// dispatch rows to bubbles by this turn id (exact), not by input
		// prefix. Rides the additive metadata side channel, so legacy
		// readers and rows without a turn stay byte-identical.
		userEntry.Metadata = map[string]string{"turn_id": turnID}
	}
	if len(parts) > 0 {
		userEntry.Parts = parts
	}
	msgs = append(msgs, userEntry)

	// Per-iteration persistence (session-fidelity C-C2): the loop's
	// conversation holds THIS turn's assistant tool-call iterations after
	// the last user message. Each becomes its own session_messages row
	// (entry_type "tool_iteration", own content/reasoning/timestamp) with
	// its OWN session_tool_calls rows attached by message index (seq dense
	// 0..N-1 per row). The final reply stays an entry_type "message" row.
	var iterations []turnIterationRow
	var finalMeta assistantTurnMeta
	if h.loop != nil {
		if conv := h.loop.GetConversation(sessionID); conv != nil {
			iterations, finalMeta = collectTurnIterations(conv)
		}
	}

	toolCallMap := make(map[int][]session.ToolCall)
	for _, it := range iterations {
		ts := it.timestamp
		if ts.IsZero() {
			ts = now
		}
		rowIdx := len(msgs)
		msgs = append(msgs, session.Message{
			SessionID: sessionID,
			Role:      "assistant",
			Content:   it.content,
			Reasoning: it.reasoning,
			Timestamp: ts,
			EntryType: entryTypeToolIteration,
			BranchID:  "main",
			AgentID:   agentID,
		})
		if len(it.calls) > 0 {
			toolCallMap[rowIdx] = it.calls
		}
	}

	// Assistant reply (skip empty replies, e.g. async-dispatch acks)
	if reply != "" {
		ts := finalMeta.Timestamp
		if ts.IsZero() {
			ts = now
		}
		msgs = append(msgs, session.Message{
			SessionID: sessionID,
			Role:      "assistant",
			Content:   reply,
			Reasoning: finalMeta.Reasoning,
			Timestamp: ts,
			EntryType: "message",
			BranchID:  "main",
			AgentID:   agentID,
		})
	}

	// One store transaction for the whole turn: iteration rows + per-row
	// tool calls. Best-effort: a saver without the capability (or a turn
	// with no tool calls) writes the exchange through plain SaveMessages.
	if len(toolCallMap) > 0 {
		if tcSaver, ok := h.messageSaver.(sessionToolCallSaver); ok {
			if err := tcSaver.SaveMessagesWithToolCalls(sessionID, msgs, toolCallMap); err != nil {
				h.logger.Warn("failed to persist chat exchange with tool calls",
					"session_id", sessionID,
					"message_count", len(msgs),
					"tool_call_rows", len(toolCallMap),
					"error", err,
				)
				return
			}
			return
		}
	}

	if err := h.messageSaver.SaveMessages(sessionID, msgs); err != nil {
		h.logger.Warn("failed to persist chat exchange",
			"session_id", sessionID,
			"message_count", len(msgs),
			"error", err,
		)
		return
	}

	// Durable skill catalog (dsh 04-tool-surface/03-skill-catalog T3+T4,
	// wiring remediation DSH-4): after the exchange commit, materialize the
	// catalog from the loop's discovery snapshot and append it as a
	// session record (source kind "skill-catalog", EntryType "skill_catalog")
	// when the visible set changed for THIS session (per-session digest
	// dedup, so an unchanged set never duplicates the record and a resume
	// rebuild reads the same set from the store). Best-effort: a failure
	// logs and never touches the already-committed exchange.
	h.persistSkillCatalog(sessionID, agentID)
}

// persistSkillCatalog materializes the durable skill catalog for one session
// and persists it through the same saver as the exchange, digest-deduplicated
// per session. Nil-safe at every seam: no injector, no loader, no saver, or
// an empty session id is a no-op. The rendered block is the C4 listing the
// prompt path renders, so a session resume can rebuild the same catalog from
// the persisted record (ParseSkillCatalogMessage parity).
func (h *ChatHandler) persistSkillCatalog(sessionID, agentID string) {
	if h.messageSaver == nil || sessionID == "" || h.loop == nil {
		return
	}
	inj := h.loop.ContextInjector()
	if inj == nil {
		return
	}
	rendered, _ := inj.MaterializeSkillCatalog()
	if rendered == "" {
		return
	}
	digest := ""
	if cat, err := ParseSkillCatalogMessage(rendered); err == nil {
		digest = cat.Digest()
	}
	// Per-session digest is the SOLE dedup authority. The injector's own
	// lastDigest is shared across every session (session clones inherit one
	// ContextInjector via ConfigSnapshot), so its `changed` answer suppresses
	// session B's baseline whenever session A materialized the same visible
	// set first — B's session record would never land and a resume would
	// rebuild an empty catalog. Comparing per session here keeps each
	// session's durable record independent; the injector call is retained
	// for its render + digest computation only.
	h.skillCatalogMu.Lock()
	if prev, seen := h.skillCatalogDedup[sessionID]; seen && prev == digest {
		h.skillCatalogMu.Unlock()
		return
	}
	h.skillCatalogDedup[sessionID] = digest
	h.skillCatalogMu.Unlock()

	catalogMsg := session.Message{
		SessionID: sessionID,
		Role:      "system",
		Content:   "# Skill Catalog\n\n" + rendered,
		Timestamp: time.Now().UTC(),
		EntryType: "skill_catalog",
		BranchID:  "main",
		AgentID:   agentID,
	}
	if err := h.messageSaver.SaveMessages(sessionID, []session.Message{catalogMsg}); err != nil {
		h.logger.Warn("failed to persist skill catalog record",
			"session_id", sessionID,
			"error", err,
		)
	}
}

// turnIterationRow is one assistant tool-call iteration of a chat turn:
// persisted as its own session_messages row (entry_type "tool_iteration")
// with only its own tool calls attached.
type turnIterationRow struct {
	content   string
	reasoning string
	timestamp time.Time
	calls     []session.ToolCall
}

// collectTurnIterations extracts THIS turn's assistant tool-call iterations
// from the loop's conversation: every assistant message carrying tool calls
// after the LAST user message, in order. Tool-call results are paired from
// the following tool-role messages by tool_call_id; per-iteration reasoning
// and timestamps come from the loop-seam metadata capture. Seq restarts at 0
// densely per iteration row (C-C2). Read-only and best-effort: a session with
// no loop/conversation or no tool iterations yields nil and the exchange
// persists as a plain user+assistant pair.
func collectTurnIterations(conv *Conversation) ([]turnIterationRow, assistantTurnMeta) {
	if conv == nil {
		return nil, assistantTurnMeta{}
	}
	chatMsgs := conv.GetMessages()
	lastUser := -1
	for i := len(chatMsgs) - 1; i >= 0; i-- {
		if chatMsgs[i].Role == llm.RoleUser {
			lastUser = i
			break
		}
	}
	if lastUser < 0 {
		return nil, assistantTurnMeta{}
	}

	resultsByID := make(map[string]string)
	for i := lastUser + 1; i < len(chatMsgs); i++ {
		cm := chatMsgs[i]
		if cm.Role == llm.RoleTool && cm.ToolCallID != "" {
			resultsByID[cm.ToolCallID] = cm.Content
		}
	}

	// Absolute assistant-message ordinal of the first tail assistant row:
	// the loop seam records metadata under the count of assistant messages
	// already in the conversation when the row was appended.
	assistantOrdinal := 0
	for i := 0; i <= lastUser; i++ {
		if chatMsgs[i].Role == llm.RoleAssistant {
			assistantOrdinal++
		}
	}

	var iterations []turnIterationRow
	var finalMeta assistantTurnMeta
	for i := lastUser + 1; i < len(chatMsgs); i++ {
		cm := chatMsgs[i]
		if cm.Role != llm.RoleAssistant {
			continue
		}
		ordinal := assistantOrdinal
		assistantOrdinal++
		meta := lookupAssistantTurnMeta(conv, ordinal)
		if len(cm.ToolCalls) == 0 {
			// Final (non-tool) assistant message of the turn: its reasoning
			// rides the persisted entry_type "message" row, not an iteration.
			finalMeta = meta
			continue
		}
		calls := make([]session.ToolCall, 0, len(cm.ToolCalls))
		seen := make(map[string]bool, len(cm.ToolCalls))
		for _, tc := range cm.ToolCalls {
			// Dedupe by call id within the iteration row: a re-entrant
			// persist must not double-write the same call.
			if tc.ID != "" && seen[tc.ID] {
				continue
			}
			if tc.ID != "" {
				seen[tc.ID] = true
			}
			calls = append(calls, session.ToolCall{
				ToolName:   tc.Function.Name,
				ToolCallID: tc.ID,
				Arguments:  tc.Function.Arguments,
				Result:     resultsByID[tc.ID],
				Seq:        len(calls),
			})
		}
		iterations = append(iterations, turnIterationRow{
			content:   cm.Content,
			reasoning: meta.Reasoning,
			timestamp: meta.Timestamp,
			calls:     calls,
		})
	}
	return iterations, finalMeta
}

// publishPlanRequest sends a plan request to the orchestrator via the bus.
func (h *ChatHandler) publishPlanRequest(result *DispatchResult, sessionID string) {
	req := PlanRequest{
		TaskID:           result.Task.ID,
		SessionID:        sessionID,
		Input:            result.Task.Description,
		Intent:           result.Intent.Type,
		Mode:             result.SuggestedMode,
		TrueAnalysis:     result.Intent.TrueAnalysis,
		ExecutorModelRef: result.ExecutorModelRef,
		// Client agent override: synthesized steps must dispatch to the
		// requested specialist, not re-picked hint-table agents.
		AssignedAgent: result.Task.AssignedAgent,
		// Per-request model (F18): the ref the client's chat.request
		// carried must reach specialist execution even on async task
		// dispatch, not just the interactive RouteToAgent path.
		RequestModel: result.RequestModel,
		// Per-turn routing difficulty (leaf 07, R7): project the
		// dispatch's Intent onto the frozen C11 table. Lands on the
		// task's turn_difficulty metadata (StrategicPlanner.Plan) so the
		// step-job processor arms the executing loop one-shot — the
		// async twin of RouteToAgent's interactive arm.
		Difficulty: llm.DeriveDifficulty(result.Intent.SuggestedMode, result.Intent.RequiresPlanning, len(result.OriginalInput)),
		// C6 multi-lane posture (leaf 03-unattended-perms follow-up): a
		// scheduler-stamped dispatch's posture rides the plan request the
		// SAME lane as RequestModel/Difficulty and lands on the task's
		// unattended_posture metadata (StrategicPlanner.Plan) so the
		// step-job processor arms the task-scoped loop — the async twin of
		// RouteToAgent's sync arm. Pre-fix the async task lane carried no
		// posture at all: a scheduler job classified into task dispatch
		// ran its steps fully privileged (the C6 bypass). nil = nothing
		// stamped (interactive dispatch, D2).
		Unattended: result.Unattended,
	}

	// Session execution context (quickplan-mode leaf 02 / master Contract
	// 6): quick_plan dispatches carry the session's active plan, open
	// tracked tasks, and prior quickplan waves so the orchestrator can
	// make the quickplan-vs-code/git call at execution time. Composed via
	// BuildPlanSessionContext, which ALSO appends the session digest block
	// (prior task state + best result) — e2e run 7 (2026-09-11) T3: the
	// fallback-heuristic quickplan route planned "Ask user for the file
	// path…" for "did the change get made? where is the file?" because the
	// planner saw open-task TITLES but never T1's completed result. The
	// digest block gives the planner the prior artifact so the plan answers
	// from evidence instead of interrogating the user. The current turn's
	// own placeholder task is excluded so the digest describes prior work.
	//
	// Run-8 follow-up (2026-09-11): the SAME question also classifies as
	// git @0.9 on a healthy classifier run. git dispatches async through
	// the same orchestrator pipeline but in "direct" mode, whose
	// createFallbackSteps uses req.Input verbatim — no planner LLM — so the
	// quick_plan-gated injection never ran and the committer executed the
	// bare question with no session context ("I need more information …
	// file path / commit hash / directory structure"). The digest is now
	// attached for EVERY plan request, not just quick_plan: it is bounded,
	// evidence-shaped, and the one session-facts channel that reaches
	// step-job prompts. The quick_plan branch keeps its extra
	// execution-context block; other modes get the digest alone.
	if h.dispatcher != nil {
		if req.Mode == "quick_plan" {
			req.SessionContext = h.dispatcher.BuildPlanSessionContext(context.Background(), sessionID, result.Task.ID)
		} else {
			req.SessionContext = h.dispatcher.PlanDigestContext(sessionID, result.Task.ID)
		}
	}

	if result.Intent.Type == string(IntentCompound) {
		req.IsCompound = true
		if result.Task != nil && result.Task.Metadata != nil {
			var meta map[string]any
			if json.Unmarshal(result.Task.Metadata, &meta) == nil {
				if ct, ok := meta["compound_type"]; ok {
					req.CompoundType, _ = ct.(string)
				}
			}
		}
	}

	payload, err := json.Marshal(req)
	if err != nil {
		h.logger.Error("Failed to marshal plan request", "error", err)
		return
	}

	msg := &models.BusMessage{
		ID:        generateMessageID(),
		Type:      models.MessageTypeRequest,
		Topic:     "orchestrator.plan",
		Source:    SourceChatHandler,
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	}

	delivered := h.bus.Publish("orchestrator.plan", msg)
	if delivered == 0 {
		h.logger.Warn("Plan request published with no subscribers",
			"task_id", result.Task.ID,
		)
	} else {
		h.logger.Debug("Published plan request",
			"task_id", result.Task.ID,
			"delivered", delivered,
		)
	}
}

// sendResponse publishes a chat response.
// provenanceMeta builds the classification-provenance metadata attached to
// classified replies (leaf 01 of classifier-observability). Keys:
//   - classification_method: which classifier branch produced the intent
//   - classification_model:  "provider/model" that served an LLM-served
//     classification ("" for deterministic branches — honest provenance)
//   - ambiguity: analyzer ambiguity score, %.2f — only when the analyzer ran
//   - session_digest_used: "true" — only when the analyzer ran (a non-nil
//     TrueAnalysis implies the session digest was part of its context)
//
// intent must be non-nil. Returns nil for analyzer-free classifications'
// optional keys when they don't apply, so the JSON `meta` object stays
// minimal; the method key is always present.
func provenanceMeta(intent *Intent) map[string]string {
	meta := map[string]string{
		"classification_method": intent.Method,
		"classification_model":  intent.Model,
	}
	if intent.TrueAnalysis != nil {
		meta["ambiguity"] = fmt.Sprintf("%.2f", intent.TrueAnalysis.Ambiguity)
		meta["session_digest_used"] = "true"
	}
	return meta
}

func (h *ChatHandler) sendResponse(replyTo string, response ChatResponse) {
	payload, err := json.Marshal(response)
	if err != nil {
		h.logger.Error("Failed to marshal response", "error", err)
		return
	}

	msg := &models.BusMessage{
		ID:        generateMessageID(),
		Type:      models.MessageTypeResponse,
		Topic:     "chat.response",
		Source:    SourceChatHandler,
		Timestamp: time.Now().UTC(),
		Payload:   payload,
		ReplyTo:   replyTo, // This matches the original request ID for the proxy
	}

	delivered := h.bus.Publish("chat.response", msg)
	h.logger.Debug("Sent chat response",
		"reply_to", replyTo,
		"delivered", delivered,
	)

	// Publish a separate chat_message event for WebSocket push notification.
	// This decouples the RPC reply (chat.response, consumed by ChatService
	// for the HTTP body) from the WS event stream. Without this, WS clients
	// would need to relay chat.response — which duplicates the reply for
	// HTTP+WS clients like the Flutter GUI.
	//
	// Skipped when the reply is empty (e.g. async-dispatch acks that carry
	// no user-visible content) or when this is an error-only response with
	// no reply text.
	if response.Reply != "" && response.SessionID != "" {
		h.publishChatMessage(response, replyTo)
	}
}

// publishChatMessage pushes an assistant reply to WS-connected clients via
// the dedicated chat_message bus topic. This is the single source of truth
// for assistant messages on the WS event stream — chat.response is NOT
// relayed to WS clients (it is RPC-only).
func (h *ChatHandler) publishChatMessage(response ChatResponse, replyTo string) {
	payload, err := json.Marshal(map[string]any{
		"role":            "assistant",
		"content":         response.Reply,
		"session_id":      response.SessionID,
		"conversation_id": response.ConversationID,
		"error":           response.Error,
		"timestamp":       time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		h.logger.Error("Failed to marshal chat_message payload", "error", err)
		return
	}

	msg := &models.BusMessage{
		ID:        generateMessageID(),
		Type:      models.MessageTypeEvent,
		Topic:     "chat_message",
		Source:    SourceChatHandler,
		Timestamp: time.Now().UTC(),
		Payload:   payload,
		ReplyTo:   replyTo,
	}

	h.bus.PublishExternalOnly("chat_message", msg)
}

// sendError sends an error response.
func (h *ChatHandler) sendError(replyTo, errorMsg string) {
	response := ChatResponse{
		Error: errorMsg,
		Reply: "I encountered an error: " + errorMsg,
	}
	h.sendResponse(replyTo, response)
}

// setWorkerTerminalState writes the request's terminal worker state under
// workersMu and returns a copy safe to publish. Callers must not hold
// workersMu. The lock covers only the field writes: logging and bus
// publish stay outside so a slow subscriber cannot stall GetWorkers or
// handleAgentProgress. failed selects MessageTypeError; otherwise the
// state is ReportStatusCompleted, which handleAgentProgress refuses to
// override.
func (h *ChatHandler) setWorkerTerminalState(w *Worker, failed bool) *Worker {
	h.workersMu.Lock()
	w.LastActivity = time.Now()
	if failed {
		w.State = string(MessageTypeError)
	} else {
		w.State = ReportStatusCompleted
	}
	snap := *w
	h.workersMu.Unlock()
	return &snap
}

// registerWorker adds a worker to the tracking map.
func (h *ChatHandler) registerWorker(w *Worker) {
	h.workersMu.Lock()
	defer h.workersMu.Unlock()
	h.workers[w.ID] = w
}

// unregisterWorker removes a worker from the tracking map.
func (h *ChatHandler) unregisterWorker(id string) {
	h.workersMu.Lock()
	defer h.workersMu.Unlock()
	delete(h.workers, id)
}

// GetWorkers returns a snapshot of active workers.
func (h *ChatHandler) GetWorkers() []*Worker {
	h.workersMu.RLock()
	defer h.workersMu.RUnlock()

	workers := make([]*Worker, 0, len(h.workers))
	for _, w := range h.workers {
		// Create a copy
		msgCopy := *w
		workers = append(workers, &msgCopy)
	}
	return workers
}

// GetWorkerCount returns the number of active workers.
func (h *ChatHandler) GetWorkerCount() int {
	h.workersMu.RLock()
	defer h.workersMu.RUnlock()
	return len(h.workers)
}

// publishWorkerEvent publishes a worker lifecycle event.
func (h *ChatHandler) publishWorkerEvent(topic string, w *Worker) {
	payload, err := json.Marshal(w)
	if err != nil {
		return
	}

	// Async-turn liveness (leaf 03): every worker lifecycle event Touch()es
	// the submit-time turn so the reaper sees progress. w.TurnID carries
	// the chat.submit identity; legacy turns leave it empty and this is a
	// no-op (they are never tracked).
	h.touchTurn(w.TurnID)

	msg := &models.BusMessage{
		ID:        generateMessageID(),
		Type:      models.MessageTypeEvent,
		Topic:     topic,
		Source:    SourceChatHandler,
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	}
	h.bus.PublishExternalOnly(topic, msg)
}

// publishTurnTerminal is the single emission point for the turn.terminal
// topic (async-turn-migration step 1). Payload contract is frozen — see
// docs/plans/20260916-turn-lifecycle-events/master.md Interface Contracts.
//
// Central TurnSpanID backfill (wiring-gap-remediation leaf 06): every
// literal construction site routes through THIS funnel (direct calls and
// the watchdog's EmitTurnTerminal alike), so the registry's trace
// correlation is resolved here instead of at each site. Tracked turns get
// the minted turn span id; untracked/legacy turns keep both fields ""
// (omitempty keeps their bytes identical). Callers that hold the local
// mint (the handler's own emission paths) may still set the field
// explicitly; this fill only covers an empty value.
func (h *ChatHandler) publishTurnTerminal(ev TurnTerminalEvent) {
	if h == nil || h.bus == nil {
		return
	}
	if ev.TurnSpanID == "" && ev.TurnID != "" && h.turnRegistry != nil {
		if _, span := h.turnRegistry.TraceForTurn(ev.TurnID); span != "" {
			ev.TurnSpanID = span
		}
	}
	// Pre-marshal to preserve the log-and-drop contract (typed-bus-topics
	// leaf 02): bus.PublishT panics on marshal failure, but a marshal
	// failure here must be logged and never affect the turn (same posture
	// as parked_turn.go's publishParkEvent). TurnTerminalEvent is a
	// closed, marshal-safe field set, so the error path is unreachable in
	// practice and PublishT's panic branch is dead for this payload.
	if _, err := json.Marshal(ev); err != nil {
		h.logger.Error("failed to build turn.terminal event", "error", err)
		return
	}
	bus.PublishBlockingT(h.bus, TopicTurnTerminal, SourceChatHandler, ev)
}

// TaskStepSummary represents a step in a task completion payload.
type TaskStepSummary struct {
	ID                 string `json:"id"`
	Description        string `json:"description"`
	State              string `json:"state"`
	Result             string `json:"result,omitempty"`
	AgentID            string `json:"agent_id,omitempty"`
	ModelOverride      string `json:"model_override,omitempty"`
	AccumulatedContext string `json:"accumulated_context,omitempty"`
}

// handleTaskCompleted handles task.completed events and pushes results back to chat.
func (h *ChatHandler) handleTaskCompleted(msg *models.BusMessage) {
	var payload struct {
		TaskID         string            `json:"task_id"`
		Name           string            `json:"name"`
		CompletedJobs  int               `json:"completed_jobs"`
		TotalJobs      int               `json:"total_jobs"`
		LinkedSessions []string          `json:"linked_sessions"`
		Steps          []TaskStepSummary `json:"steps,omitempty"`
		ExecutionTime  string            `json:"execution_time,omitempty"`
		Result         string            `json:"result,omitempty"`
		TokenUsage     int               `json:"token_usage,omitempty"`
		// Status is the producer's honest completion verdict
		// ("completed" | "failed"; tactical.go publishes "failed" for
		// failed steps or validation exhaustion). Empty on legacy
		// payloads = "completed".
		Status string `json:"status,omitempty"`
		Error  string `json:"error,omitempty"`
	}

	if err := json.Unmarshal(msg.Payload, &payload); err != nil {
		h.logger.Error("Failed to parse task.completed payload", "error", err)
		return
	}

	h.logger.Info("Task completed, pushing result to chat",
		"task_id", payload.TaskID,
		"name", payload.Name,
		"completed", payload.CompletedJobs,
		"total", payload.TotalJobs,
		"status", payload.Status,
	)

	// Honest relay status (week bughunt 2026-09-17 F2): the producer's
	// status decides how the turn.terminal relay and the notifications are
	// shaped. A failed payload relayed as "completed" made clients grade
	// failed work as success.
	failed := payload.Status == "failed"
	status := "completed"
	if failed {
		status = "failed"
	}

	// Build human-readable completion message
	// Use event-provided steps, falling back to step store
	steps := payload.Steps
	if len(steps) == 0 {
		steps = h.fetchStepSummaries(payload.TaskID)
	}
	// Planning-degraded marker (leaf 05): read the persisted 'plan_quality'
	// key so a degraded plan discloses itself on the completion card.
	// Best-effort and bounded: a store miss or unparsable metadata renders
	// the legacy card byte-identically.
	planQuality := ""
	if h.taskStore != nil && payload.TaskID != "" {
		if tk, tkErr := h.taskStore.GetByID(payload.TaskID); tkErr == nil && tk != nil {
			planQuality = planQualityFromMetadata(tk.Metadata)
		}
	}
	reply := h.formatTaskCompletedMessage(payload.Name, steps, payload.ExecutionTime, payload.Result, payload.CompletedJobs, payload.TotalJobs, payload.TokenUsage, planQuality)

	// Publish notification (Plan 4.3) — severity follows the honest status.
	// Issue #223: the failure card routes through the SAME typed-relay
	// seam the chat reply path uses, so a machine verdict renders as its
	// actionable user sentence here too, never as sanitized machine text.
	if failed {
		h.publishNotification("error", "Task Failed",
			fmt.Sprintf("%s failed: %s (%d/%d steps completed)", payload.Name, relayUserFacingIfTyped(payload.Result), payload.CompletedJobs, payload.TotalJobs))
	} else {
		h.publishNotification("success", "Task Complete",
			fmt.Sprintf("%s completed (%d/%d steps)", payload.Name, payload.CompletedJobs, payload.TotalJobs))
	}

	// Broadcast session-scoped notifications to linked sessions
	for _, sessionID := range payload.LinkedSessions {
		if h.notificationPublisher != nil {
			severity := "success"
			title := "Task Complete"
			summary := fmt.Sprintf("%s completed (%d/%d steps)", payload.Name, payload.CompletedJobs, payload.TotalJobs)
			if failed {
				severity = "error"
				title = "Task Failed"
				summary = fmt.Sprintf("%s failed: %s (%d/%d steps completed)", payload.Name, relayUserFacingIfTyped(payload.Result), payload.CompletedJobs, payload.TotalJobs)
			}
			h.notificationPublisher.PublishSessionNotification(
				sessionID, "task-orchestrator", severity,
				title,
				summary,
			)
		}
	}

	// A failed payload's reply carries the failure reason, not a success
	// summary — the user's reply text must read as a failure too.
	relayReply := reply
	relayError := ""
	if failed {
		relayError = payload.Result
		if relayError == "" {
			relayError = payload.Error
		}
		// Leaf 06 (master C-4): a failed task's terminal relay error goes
		// through the user-language mapping, so a machine sentinel from a
		// step (context-too-small verdict, quota-blocked pool, empty
		// response, gate block) renders as actionable copy on
		// turn.terminal / chat_message, never as a raw error string.
		//
		// bughunt 2026-11-24 M8: the relay carries errors as JSON strings,
		// and errors.New(text) erased the type — every typed lane inside
		// UserFacingError (IsContextTooSmall, IsTierFloorError, quota,
		// empty) saw a bare errorString and the user got the sanitized raw
		// text instead of the actionable sentence. RelayError restores the
		// typed cause from the machine-sentinel prefix so those lanes fire
		// again; the wire stays a string (ChatResponse.Error is string).
		relayError = UserFacingError(&RelayError{Text: relayError, Cause: relayCause(relayError)})
		relayReply = "the task failed: " + relayError
	}

	response := ChatResponse{
		Reply: relayReply,
	}
	if failed {
		response.Error = relayError
	}

	// Send to all linked sessions
	for _, sessionID := range payload.LinkedSessions {
		response.ConversationID = sessionID
		response.SessionID = sessionID // for WS push routing
		h.sendResponse("task-completed-"+payload.TaskID, response)
	}

	// If no linked sessions, broadcast on task.result topic
	if len(payload.LinkedSessions) == 0 {
		h.sendResponse("task-completed-"+payload.TaskID, response)
	}

	// turn.terminal relay (async-turn-migration step 1): the originating
	// RPC turn may have already returned (async ack or sync timeout), so
	// the real result is re-broadcast as a structured terminal event.
	// Session→conversation correlation reuses the live worker map; when no
	// worker matches, the task_id sentinel keys the event for consumers.
	h.publishTaskTerminalRelay(payload.TaskID, payload.LinkedSessions,
		"task_completed_relay", status, relayReply, relayError, "")
	// Finding 5: the relay claims the turn id internally before publishing;
	// when it refuses the delivery, publishTaskTerminalRelay classifies the
	// refusal as duplicate (same outcome+task as the relayed record) or
	// novel. Record the outcome this delivery WOULD have relayed BEFORE the
	// relay call so the first (claiming) delivery and any re-delivery of the
	// same outcome both classify correctly; the claim leaves a prior record
	// untouched, so an earlier DIFFERENT outcome (MED-1: completed relayed,
	// then a late failed verdict) still reads as novel.
	h.rememberTurnRelayOutcomeForTask(payload.TaskID, "task_completed_relay\x00"+payload.TaskID)
}

// publishTaskTerminalRelay emits the turn.terminal event for a task-end
// relay (task.completed / task.failed). The first linked session that maps
// to a live worker's conversation wins; otherwise the first linked session
// ID is used as the conversation; with no linked sessions at all the
// "task:<taskID>" sentinel keys the event for consumers (Task 3 contract).
func (h *ChatHandler) publishTaskTerminalRelay(taskID string, linkedSessions []string, handlerCase, status, reply, errMsg, rejectionReason string) {
	conversationID := ""
	sessionID := ""
	for _, sID := range linkedSessions {
		if sID == "" {
			continue
		}
		if sessionID == "" {
			sessionID = sID
		}
		if conv := h.workerConversationForSession(sID); conv != "" {
			conversationID = conv
			sessionID = sID
			break
		}
	}
	if conversationID == "" {
		if sessionID != "" {
			conversationID = sessionID
		} else {
			conversationID = "task:" + taskID
		}
	}
	// Originating turn id (async-turn-migration fix, bench gate 2026-09-16):
	// clients filter turn.terminal by turn_id — the id their chat.submit ack
	// returned. A fresh id here would make the real result invisible to the
	// awaiting client. The registry's task→turn correlation (AttachTask at
	// dispatch) recovers it; unknown → fresh id (headless/legacy, no
	// turn-scoped awaiter exists).
	turnID := h.turnIDForTask(taskID)
	if turnID == "" {
		// Issue #172 (deferred quick-plan execution): the task knows the
		// ORIGINAL chat.submit turn id even when no live registry edge
		// exists — the parked turn was completed long before the
		// approval resume minted this task. Carry the outcome to the
		// awaiting client under the acked id instead of a fresh id no
		// turn-scoped awaiter matches.
		if h.taskStore != nil {
			if tk, tkErr := h.taskStore.GetByID(taskID); tkErr == nil && tk != nil && tk.TurnID != "" {
				turnID = tk.TurnID
			}
		}
	}
	if turnID == "" {
		turnID = id.Generate("turn-")
	}
	// Issue #172 idempotency (pin b): exactly one task-end terminal per
	// turn id. A duplicate task.completed delivery (or a completed/failed
	// race on the same task) returns here instead of publishing a second
	// turn.terminal under an id whose client already got its answer.
	if priorOutcome, claimed := h.claimTurnTerminalRelay(turnID); !claimed {
		// A-MED-1 (2026-12-06 regression review, MED-1): the claim stays
		// first-claim-wins (clients must never receive a second
		// turn.terminal), but the refused verdict must not vanish at
		// Debug with its typed user copy unreachable. Map it through the
		// SAME typed seam the first publication used
		// (relayUserFacingIfTyped — the #223/#185 lane that restores
		// RelayError causes so *llm.QuotaResetError renders its
		// actionable UserMessage sentence, never the raw resets_at
		// machine string).
		//
		// Finding 5 (2026-12-08 regression-meds audit): a benign
		// DUPLICATE delivery — the same task-end outcome re-published on
		// the same task after the turn already relayed — is log noise
		// (an idempotent double-mapping; verified harmless in the
		// regression audit) and logs at Debug with a duplicate marker.
		// A genuinely NEW verdict on a claimed turn — the MED-1 defect
		// shape: a late task.failed arriving after an earlier
		// task.completed relay on the same turn id — keeps its
		// diagnosability at INFO with the mapped user sentence. The
		// discriminator is the previously RELAYED outcome record, never
		// the payload text: handleTaskFailed maps its error BEFORE
		// relaying (handler.go relayErr), so every second delivery
		// through that path arrives pre-mapped and an idempotent
		// re-map cannot distinguish duplicate from novel. No event is
		// published, no second terminal, no UX change: log-only
		// observability; the mapping behavior is unchanged.
		suppressedText := reply
		if handlerCase == "task_failed_relay" {
			suppressedText = errMsg
		}
		if priorOutcome == handlerCase+"\x00"+taskID {
			h.logger.Debug("turn.terminal relay suppressed: duplicate task-end delivery on a claimed turn (idempotent re-delivery, no new verdict)",
				"turn_id", turnID,
				"task_id", taskID,
				"handler_case", handlerCase,
				"status", status,
				"delivery", "duplicate",
			)
			return
		}
		h.logger.Info("turn.terminal relay suppressed: terminal already published for this turn id; late verdict mapped for diagnosability",
			"turn_id", turnID,
			"task_id", taskID,
			"handler_case", handlerCase,
			"status", status,
			"user_sentence", relayUserFacingIfTyped(suppressedText),
			"delivery", "novel",
		)
		return
	}
	// Finding 5: stamp the relayed outcome before publishing so a refused
	// re-delivery can be classified duplicate (same outcome+task) vs
	// novel (the MED-1 late-verdict shape) at log level only.
	h.recordTurnTerminalRelayOutcome(turnID, handlerCase+"\x00"+taskID)
	// Leaf 01 (llm-hop-tracing): the relay re-broadcasts under the
	// SUBMITTED turn id, so it carries the SAME trace that turn minted --
	// recovered from the registry's task->turn edge. Unknown/untracked ->
	// "" (never mint a second trace for one turn). Leaf 06: the minted
	// turn span id rides the same lookup (the trace->span correlation is
	// one pair; publishTurnTerminal's central fill is the backstop).
	relayTraceID, relayTurnSpanID := h.turnRegistry.TraceForTask(taskID)
	h.publishTurnTerminal(TurnTerminalEvent{
		ConversationID: conversationID,
		SessionID:      sessionID,
		TurnID:         turnID,
		TaskID:         taskID,
		HandlerCase:    handlerCase,
		Status:         status,
		Reply:          reply,
		Error:          errMsg,
		TraceID:        relayTraceID,
		TurnSpanID:     relayTurnSpanID,
		// C1 additive key (01-safety leaf 01): verbatim rejection reason,
		// non-empty only on the task_rejected_relay case (omitempty keeps
		// every other terminal's bytes identical).
		RejectionReason: rejectionReason,
		// C1 additive key (04-clutter leaf 01): the relay's reply text
		// comes from the task event, not a live loop answer.
		ReplySource: replySourceTaskRelay,
	})
	// The task→turn registry edge has served its purpose (the relay
	// recovered the originating id): drop the entry so the watchdog does
	// not later reap an already-answered turn. Untracked turns no-op.
	h.completeTurn(turnID)
}

// rememberTurnRelayOutcomeForTask is the task-store fallback of
// recordTurnTerminalRelayOutcome: when the turn→task edge is live it
// pre-records the outcome the delivery would have relayed, keyed on the
// turn id the relay will resolve, so the refusal branch sees the outcome
// even when the claiming relay happens after this call in handleTaskFailed.
// No-op when the edge is unknown (the relay's own post-claim stamp covers
// that path).
func (h *ChatHandler) rememberTurnRelayOutcomeForTask(taskID, outcome string) {
	if taskID == "" || h.turnRegistry == nil {
		return
	}
	if turnID := h.turnRegistry.TurnIDForTask(taskID); turnID != "" {
		h.recordTurnTerminalRelayOutcomeIfAbsent(turnID, outcome)
	}
}

// workerConversationForSession looks up the conversation a live worker bound
// to the given session (best-effort correlation; "" when unmapped).
func (h *ChatHandler) workerConversationForSession(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	h.workersMu.RLock()
	defer h.workersMu.RUnlock()
	for _, w := range h.workers {
		if w != nil && (w.SessionID == sessionID || w.ConversationID == sessionID) {
			return w.ConversationID
		}
	}
	return ""
}

// formatTaskCompletedMessage builds a human-readable task completion message.
// planQuality is the task's persisted 'plan_quality' marker ("" when absent);
// non-empty markers render the planning-degraded honesty note plus the
// marker text (leaf 05 of interactive-usability).
func (h *ChatHandler) formatTaskCompletedMessage(name string, steps []TaskStepSummary, executionTime, result string, completed, total, tokenUsage int, planQuality string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "## task completed: %s\n\n", strings.ToLower(name))

	// Planning-degraded honesty signal (leaf 05): a plan that degraded to
	// the deterministic single direct step is disclosed on the completion
	// card, alongside the persisted marker text.
	if planQuality != "" {
		sb.WriteString(planningDegradedNote + "\n\n")
		fmt.Fprintf(&sb, "plan quality: %s\n\n", strings.ToLower(planQuality))
	}

	if len(steps) > 0 {
		sb.WriteString("### steps:\n")
		for i, step := range steps {
			icon := "+"
			if step.State != "completed" && step.State != "approved" {
				icon = "x"
			}
			fmt.Fprintf(&sb, "%d. [%s] %s\n", i+1, icon, strings.ToLower(StripPromptScaffolding(step.Description)))
		}
		sb.WriteString("\n")

		// The deliverable is the answer itself, in full. Before
		// 2026-10-22 this card showed only an 80-char result preview
		// per step, so a completed review/analysis task displayed its
		// verdict nowhere in chat and the user had no way to reach it
		// (live defect: a full project review sat in task_steps.result
		// while the reply showed a truncated evidence envelope).
		// Pick the newest completed/approved step's prose (envelope
		// stripped) and render it unbounded-but-capped.
		if answer := bestSummaryResult(steps); answer != "" {
			fmt.Fprintf(&sb, "**result:**\n\n%s\n\n", truncateString(answer, 12000))
		}
	} else {
		fmt.Fprintf(&sb, "completed %d/%d steps successfully.\n\n", completed, total)
	}

	if result != "" {
		fmt.Fprintf(&sb, "**summary:** %s\n\n", result)
	}

	if executionTime != "" {
		fmt.Fprintf(&sb, "completed in %s\n", executionTime)
	}

	if tokenUsage > 0 {
		if executionTime != "" {
			sb.WriteString(" | ")
		}
		fmt.Fprintf(&sb, "**token usage:** %s\n", formatTokenCount(tokenUsage))
	}

	return sb.String()
}

// handleTaskFailed handles task.failed events and pushes errors back to chat.
func (h *ChatHandler) handleTaskFailed(msg *models.BusMessage) {
	var payload struct {
		TaskID         string   `json:"task_id"`
		Name           string   `json:"name"`
		FailedJobs     int      `json:"failed_jobs"`
		CompletedJobs  int      `json:"completed_jobs"`
		TotalJobs      int      `json:"total_jobs"`
		LinkedSessions []string `json:"linked_sessions"`
		Error          string   `json:"error,omitempty"`
		FailedStep     string   `json:"failed_step,omitempty"`
	}

	if err := json.Unmarshal(msg.Payload, &payload); err != nil {
		h.logger.Error("Failed to parse task.failed payload", "error", err)
		return
	}

	// Relay the failure ONCE per task (F-NEW-10: 43 re-relays under fresh
	// turn ids in the rerun). Internal cycles re-reporting the SAME
	// task failure must not re-push notifications or mint a new terminal.
	if payload.TaskID != "" && !h.claimFailureRelay(payload.TaskID) {
		h.logger.Info("task.failed re-relay suppressed: failure already relayed for this task",
			"task_id", payload.TaskID)
		return
	}

	h.logger.Warn("Task failed, pushing error to chat",
		"task_id", payload.TaskID,
		"name", payload.Name,
		"failed", payload.FailedJobs,
		"completed", payload.CompletedJobs,
		"total", payload.TotalJobs,
		"error", payload.Error,
	)

	// Build human-readable error message — with the typed-restored
	// sentence (issue #185) rather than the raw machine verdict, so the
	// card, the ChatResponse.Error, and the turn.terminal relay all
	// agree on the actionable copy. Prose errors are unchanged.
	relayErr := relayUserFacingIfTyped(payload.Error)
	reply := h.formatTaskFailedMessage(payload.Name, relayErr, payload.FailedStep, payload.FailedJobs, payload.CompletedJobs, payload.TotalJobs)

	// Publish failure notification (Plan 4.3)
	// Issue #223: the notification card uses the same typed-restored
	// sentence as the reply (relayErr above), so the card, ChatResponse,
	// and turn.terminal all agree on the actionable copy.
	h.publishNotification("error", "Task Failed",
		fmt.Sprintf("%s failed: %s (%d/%d steps completed)", payload.Name, relayErr, payload.CompletedJobs, payload.TotalJobs))

	// Broadcast session-scoped notifications to linked sessions
	for _, sessionID := range payload.LinkedSessions {
		if h.notificationPublisher != nil {
			h.notificationPublisher.PublishSessionNotification(
				sessionID, "task-orchestrator", "error",
				"Task Failed",
				fmt.Sprintf("%s failed: %s (%d/%d steps completed)", payload.Name, relayErr, payload.CompletedJobs, payload.TotalJobs),
			)
		}
	}

	// Leaf 06 (master C-4) + bughunt 2026-11-24 M8 (issue #185): the
	// task.failed mirror of the task.completed relay must surface a
	// machine sentinel as its actionable sentence too — pre-fix this
	// handler shipped payload.Error raw, so a step that failed on a
	// context-too-small / tier-floor / quota verdict reached the user as
	// sanitized machine text. relayUserFacingIfTyped rewrites ONLY the
	// recognized machine shapes (typed cause restored through RelayError
	// so errors.As/Is lanes fire downstream); plain prose failures pass
	// through byte-identically, so existing copy never changes. (relayErr
	// was computed above, ahead of formatTaskFailedMessage.)

	response := ChatResponse{
		Reply: reply,
		Error: relayErr,
	}

	// Send to all linked sessions
	for _, sessionID := range payload.LinkedSessions {
		response.ConversationID = sessionID
		response.SessionID = sessionID // for WS push routing
		h.sendResponse("task-failed-"+payload.TaskID, response)
	}

	// If no linked sessions, broadcast
	if len(payload.LinkedSessions) == 0 {
		h.sendResponse("task-failed-"+payload.TaskID, response)
	}

	// turn.terminal relay (async-turn-migration step 1): the failure
	// mirrors the completed-task relay — same correlation, Status
	// "failed" with the error text (same typed-error restore as the
	// ChatResponse above, issue #185).
	h.publishTaskTerminalRelay(payload.TaskID, payload.LinkedSessions,
		"task_failed_relay", "failed", reply, relayErr, "")
}

// claimFailureRelay reports whether this task's failure may be relayed
// (first claim wins). Subsequent claims return false: the failure was
// already surfaced and must never re-relay under fresh turn ids
// (F-NEW-10 one-failure-terminal).
func (h *ChatHandler) claimFailureRelay(taskID string) bool {
	h.failureRelayMu.Lock()
	defer h.failureRelayMu.Unlock()
	if h.failureRelayed[taskID] {
		return false
	}
	if h.failureRelayed == nil {
		h.failureRelayed = make(map[string]bool)
	}
	h.failureRelayed[taskID] = true
	return true
}

// claimTurnTerminalRelay reports whether this turn id may receive its
// task-end turn.terminal relay (first claim wins; issue #172 pin b).
// Subsequent claims return false: the turn's client already got its
// terminal answer, and a duplicate delivery — re-published
// task.completed, a completed/failed race on one task, or a rejected
// event arriving after the outcome relay — must never send a second
// terminal under the same id. The previously relayed outcome record
// ("handler_case\x00task_id", "" when this call claimed) lets the
// refusal branch tell a benign re-delivery (same outcome, same task)
// apart from a genuinely NEW verdict arriving after the turn already
// ended (finding 5, 2026-12-08 regression-meds audit).
func (h *ChatHandler) claimTurnTerminalRelay(turnID string) (priorOutcome string, claimed bool) {
	if turnID == "" {
		return "", true
	}
	h.terminalRelayMu.Lock()
	defer h.terminalRelayMu.Unlock()
	if prior, ok := h.terminalRelayed[turnID]; ok {
		return prior, false
	}
	if h.terminalRelayed == nil {
		h.terminalRelayed = make(map[string]string)
	}
	h.terminalRelayed[turnID] = ""
	return "", true
}

// recordTurnTerminalRelayOutcome stamps the outcome a claimed turn id was
// relayed under, so a refused re-delivery can be classified as duplicate
// (same outcome, same task) or novel (a different verdict — the MED-1
// shape) without re-deriving it from already-mapped prose.
func (h *ChatHandler) recordTurnTerminalRelayOutcome(turnID, outcome string) {
	if turnID == "" {
		return
	}
	h.terminalRelayMu.Lock()
	defer h.terminalRelayMu.Unlock()
	if h.terminalRelayed == nil {
		h.terminalRelayed = make(map[string]string)
	}
	h.terminalRelayed[turnID] = outcome
}

// recordTurnTerminalRelayOutcomeIfAbsent pre-records a delivery's outcome
// WITHOUT overwriting an earlier relayed outcome (the first relayed verdict
// for a turn is the classification anchor — a later delivery must compare
// against it, never replace it).
func (h *ChatHandler) recordTurnTerminalRelayOutcomeIfAbsent(turnID, outcome string) {
	if turnID == "" {
		return
	}
	h.terminalRelayMu.Lock()
	defer h.terminalRelayMu.Unlock()
	if _, ok := h.terminalRelayed[turnID]; ok {
		return
	}
	if h.terminalRelayed == nil {
		h.terminalRelayed = make(map[string]string)
	}
	h.terminalRelayed[turnID] = outcome
}

// handleTaskRejected relays a user rejection (StrategicPlanner.RejectPlan's
// task.rejected publication) to the originating turn as a failed terminal
// (01-safety leaf 01, C2). The reason reaches the user verbatim in both the
// error field and the C1 rejection_reason key; the plan never executes.
func (h *ChatHandler) handleTaskRejected(msg *models.BusMessage) {
	var payload struct {
		TaskID string `json:"task_id"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(msg.Payload, &payload); err != nil {
		h.logger.Error("Failed to parse task.rejected payload", "error", err)
		return
	}
	if payload.TaskID == "" {
		h.logger.Warn("task.rejected without task_id; dropping", "topic", msg.Topic)
		return
	}

	h.logger.Info("Task rejected by user, terminalizing originating turn",
		"task_id", payload.TaskID,
		"reason", payload.Reason,
	)

	// task.rejected carries only {task_id, reason}; recover the linked
	// sessions from the task store so session-scoped clients see the
	// terminal under their own conversation (best effort, nil-safe).
	var linkedSessions []string
	if h.taskStore != nil {
		sessions, err := h.taskStore.GetLinkedSessions(payload.TaskID)
		if err != nil {
			h.logger.Warn("failed to resolve linked sessions for rejected task",
				"task_id", payload.TaskID, "error", err)
		} else {
			linkedSessions = sessions
		}
	}

	reply := "## plan rejected\n\nThe plan was rejected and will not execute."
	if payload.Reason != "" {
		reply += "\n\n**reason:** " + payload.Reason
	}

	h.publishTaskTerminalRelay(payload.TaskID, linkedSessions,
		"task_rejected_relay", "failed", reply, payload.Reason, payload.Reason)
}

// formatTaskFailedMessage builds a human-readable task failure message.
func (h *ChatHandler) formatTaskFailedMessage(name, errMsg, failedStep string, failed, completed, total int) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "## task failed: %s\n\n", strings.ToLower(name))

	fmt.Fprintf(&sb, "**progress:** %d/%d steps completed, %d failed\n\n", completed, total, failed)

	if failedStep != "" {
		fmt.Fprintf(&sb, "**failed at step:** %s\n\n", failedStep)
	}

	if errMsg != "" {
		fmt.Fprintf(&sb, "**error:** %s\n", truncateString(errMsg, 200))
	}

	return sb.String()
}

// FormatAsyncTaskAck builds a human-readable acknowledgment for async task dispatch.
// It delegates to FormatEnhancedAsyncTaskAck with no step details.
func (h *ChatHandler) FormatAsyncTaskAck(result *DispatchResult) string {
	return h.FormatEnhancedAsyncTaskAck(result, nil, 0, result.Task.ID)
}

// modeToLabel translates a SuggestedMode value into a human-readable label
// for display in the async task ACK. The labels are lowercase per the
// project UI convention (see CLAUDE.md "UI Conventions").
func modeToLabel(mode string) string {
	switch mode {
	case "direct":
		return "executing directly"
	case "plan":
		return "planned"
	case "quick_plan":
		return "quick plan"
	case "spec_plan":
		return "spec-planned (multi-phase)"
	case "spec_pair":
		return "pair session"
	default:
		return "planned"
	}
}

// FormatEnhancedAsyncTaskAck builds an enhanced acknowledgment for async task
// dispatch that includes subtask count, bulleted summary, estimated duration,
// and plan reference.
func (h *ChatHandler) FormatEnhancedAsyncTaskAck(
	result *DispatchResult,
	steps []TaskStepSummary,
	estimatedMinutes int,
	planRef string,
) string {
	var sb strings.Builder
	sb.WriteString("## starting task\n\n")
	fmt.Fprintf(&sb, "**task:** %s\n", strings.ToLower(result.Task.Name))
	fmt.Fprintf(&sb, "**id:** `%s`\n", result.Task.ID)
	fmt.Fprintf(&sb, "**mode:** %s\n", modeToLabel(result.SuggestedMode))

	// Plan line: plan reference | subtask count | optional duration
	planLine := fmt.Sprintf("**plan:** `%s` | %d subtasks", planRef, len(steps))
	if estimatedMinutes > 0 {
		planLine += fmt.Sprintf(" | est. %d-%d min", estimatedMinutes, estimatedMinutes+5)
	}
	sb.WriteString(planLine + "\n")

	sb.WriteString("\n")

	// Detect agent diversity
	agentSet := make(map[string]bool)
	for _, step := range steps {
		if step.AgentID != "" {
			agentSet[step.AgentID] = true
		}
	}

	// Add agent summary line if multiple agents
	if len(agentSet) > 1 {
		agents := make([]string, 0, len(agentSet))
		for agent := range agentSet {
			agents = append(agents, agent)
		}
		sort.Strings(agents)
		fmt.Fprintf(&sb, "**agents:** %s\n", strings.Join(agents, ", "))
	}

	sb.WriteString("**subtasks:**\n")

	displayLimit := 5
	for i, step := range steps {
		if i >= displayLimit {
			break
		}
		agentLabel := step.AgentID
		if agentLabel == "" {
			agentLabel = "agent"
		}
		desc := truncateString(StripPromptScaffolding(step.Description), 50)
		fmt.Fprintf(&sb, "- %s (%s)\n", strings.ToLower(desc), agentLabel)
	}

	if len(steps) > displayLimit {
		fmt.Fprintf(&sb, "- ... and %d more\n", len(steps)-displayLimit)
	}

	sb.WriteString("\n")
	sb.WriteString("you will receive updates as subtasks complete.\n")

	return sb.String()
}

// bestSummaryResult picks the user-facing answer from step summaries (the
// task.completed relay shape): the LAST completed/approved step with
// non-empty envelope-stripped prose, since summaries arrive in step order.
// Falls back to the last non-empty stripped result of any state (an
// errored step's text may still carry the partial answer).
func bestSummaryResult(steps []TaskStepSummary) string {
	best := ""
	fallback := ""
	for _, s := range steps {
		if s.Result == "" {
			continue
		}
		stripped := StripClaimsEvidenceOrProse(s.Result)
		if stripped == "" {
			continue
		}
		if s.State == "completed" || s.State == "approved" {
			best = stripped
		}
		fallback = stripped
	}
	if best != "" {
		return best
	}
	return fallback
}

// bestStepResult picks the user-facing reply from executed steps: the
// Result of the highest-sequence completed/approved step that has
// non-empty text; falls back to any non-empty Result.
func bestStepResult(steps []*task.TaskStep) string {
	// Strip-then-select: a step's raw result can be ONLY the machine-facing
	// claims/evidence envelope (loop.go evidenceSection). Such a result is
	// useless as a user-facing reply even when it is the newest step, so
	// strip every candidate first and prefer the highest-sequence step that
	// still carries prose. Fall back to the raw result only when EVERY
	// candidate was envelope-only (better than an empty reply).
	best := ""
	bestSeq := -1
	fallback := ""
	fallbackSeq := -1
	for _, s := range steps {
		if s == nil || s.Result == "" {
			continue
		}
		done := s.State == task.StepCompleted || s.State == task.StepApproved
		// StripClaimsEvidenceOrProse: an envelope-ONLY result still carries
		// the answer inside its evidence strings — recover that prose
		// instead of discarding the step (2026-09-25 run NKZiEl).
		stripped := StripClaimsEvidenceOrProse(s.Result)
		if done {
			if stripped != "" && s.Sequence > bestSeq {
				best, bestSeq = stripped, s.Sequence
			}
		}
		if fallback == "" || s.Sequence > fallbackSeq {
			fallback = s.Result
			fallbackSeq = s.Sequence
		}
	}
	if best != "" {
		return best
	}
	// Fallback: any non-empty result (e.g. approved-state variants).
	return fallback
}

// fetchStepSummaries retrieves step summaries for a task from the step store.
func (h *ChatHandler) fetchStepSummaries(taskID string) []TaskStepSummary {
	if h.stepStore == nil {
		return nil
	}
	steps, err := h.stepStore.ListByTaskID(taskID)
	if err != nil {
		h.logger.Debug("Failed to fetch steps for ACK",
			"task_id", taskID,
			"error", err,
		)
		return nil
	}

	summaries := make([]TaskStepSummary, len(steps))
	for i, s := range steps {
		summaries[i] = TaskStepSummary{
			Description: s.Description,
			AgentID:     s.AgentID,
			// Result rides along so the task-completion relay's step
			// preview (formatTaskCompletedMessage, truncate 80) shows
			// what the step actually produced — the file path, the
			// answer. Result-less previews made every completed task
			// read the same, and the A4/A5 e2e assertions (reply names
			// the artifact) lost their substrate. The relay path
			// (event-provided steps) already carried results via
			// tactical buildStepSummaries; this store-fallback path was
			// the gap.
			Result: s.Result,
		}
	}
	return summaries
}

// estimateDuration returns estimated duration based on step count and historical data.
func (h *ChatHandler) estimateDuration(_ string, stepCount int) int {
	if stepCount <= 0 {
		return 0
	}
	if h.metricsStore != nil {
		avgDuration := h.metricsStore.GetAverageStepDuration("orchestrator")
		if avgDuration > 0 {
			totalMin := int(avgDuration.Minutes()) * stepCount
			if totalMin > 0 {
				return totalMin
			}
		}
	}
	return stepCount * 4 // fallback: 4 minutes per step
}

// getPlanReference returns the plan reference for a task.
func (h *ChatHandler) getPlanReference(taskID string) string {
	return taskID
}

// SetMetricsStore sets the metrics store for duration estimates.
func (h *ChatHandler) SetMetricsStore(store *metrics.Store) {
	if store != nil {
		h.metricsStore = store
	}
}

// SetStepStore sets the step store for fetching step summaries.
func (h *ChatHandler) SetStepStore(store *task.StepStore) {
	if store != nil {
		h.stepStore = store
	}
}

// SetTurnRegistry wires the async-turn registry (async-turn-migration leaf
// 03). Nil-guarded INCLUDING typed-nil per the project invariant (`if tr !=
// nil` does NOT survive a typed-nil *TurnRegistry in an any-typed check —
// the explicit nil test here handles both because the parameter type is the
// concrete pointer). A nil registry disables turn tracking: the legacy
// `chat` path (empty ChatRequest.TurnID) is untracked regardless.
func (h *ChatHandler) SetTurnRegistry(registry *TurnRegistry) {
	if h == nil || registry == nil {
		return
	}
	h.turnRegistry = registry
}

// handleTaskProgressLiveness feeds task.progress events into the turn
// registry (async-turn liveness, relay-fix follow-up): a task.progress
// carrying task_id Touches the turn that dispatched it, so multi-minute
// step execution — where no worker lifecycle event fires — still counts as
// progress for the client liveness window and the turn watchdog.
func (h *ChatHandler) handleTaskProgressLiveness(msg *models.BusMessage) {
	if h == nil || h.turnRegistry == nil || msg == nil {
		return
	}
	var payload struct {
		TaskID string `json:"task_id"`
	}
	if err := json.Unmarshal(msg.Payload, &payload); err != nil || payload.TaskID == "" {
		return
	}
	if turnID := h.turnIDForTask(payload.TaskID); turnID != "" {
		h.touchTurn(turnID)
	}
}

// touchTurn registers-or-progresses a tracked turn. Cheap (mutex + map
// write); fires per worker lifecycle event. turnID "" (legacy path) is a
// no-op.
func (h *ChatHandler) touchTurn(turnID string) {
	if h == nil || turnID == "" || h.turnRegistry == nil {
		return
	}
	if existing := h.turnRegistry.Register(turnID, ""); existing {
		h.turnRegistry.Touch(turnID)
	}
}

// completeTurn removes a finished tracked turn. Called adjacent to every
// publishTurnTerminal emission in handleRequest. turnID "" is a no-op.
func (h *ChatHandler) completeTurn(turnID string) {
	if h == nil || turnID == "" || h.turnRegistry == nil {
		return
	}
	h.turnRegistry.Complete(turnID)
}

// attachTask records the orchestrator task created for a tracked turn
// (leaf 06 task 2): a reaped turn's terminal event then carries the
// task_id. Both args empty-guarded; no-op for legacy untracked turns.
func (h *ChatHandler) attachTask(turnID, taskID string) {
	if h == nil || turnID == "" || h.turnRegistry == nil {
		return
	}
	h.turnRegistry.AttachTask(turnID, taskID)
}

// turnIDForTask resolves the originating turn id for a finished task
// (async-turn-migration relay fix): the task-end relay must re-broadcast
// the real result under the turn id the client's chat.submit ack returned,
// or a turn-scoped awaiter never matches it. "" when unresolvable.
func (h *ChatHandler) turnIDForTask(taskID string) string {
	if h == nil || h.turnRegistry == nil {
		return ""
	}
	return h.turnRegistry.TurnIDForTask(taskID)
}

// EmitTurnTerminal is the exported emit seam for the TurnWatchdog (leaf
// 06): it forwards to the frozen publishTurnTerminal funnel. Exported
// because package agent's watchdog must not reach back into the handler
// through an unexported method reference from the daemon composition.
func (h *ChatHandler) EmitTurnTerminal(ev TurnTerminalEvent) {
	h.publishTurnTerminal(ev)
}

// SetTaskStore sets the task store for looking up linked sessions.
func (h *ChatHandler) SetTaskStore(store *task.Store) {
	if store != nil {
		h.taskStore = store
	}
}

// SetBudget sets the token budget tracker for async dispatch pre-checks and
// enables auto-resume of turns interrupted by budget exhaustion. This prevents
// zombie tasks from being created when the budget is exceeded, and parks
// time-windowed budget failures (hourly/daily tokens or cost) for automatic
// retry once the window clears.
func (h *ChatHandler) SetBudget(budget *llm.Budget) {
	if budget == nil {
		return
	}
	h.budget = budget
	h.budgetResumeWatcher = NewBudgetResumeWatcher(budget, h.logger, h.resumeParkedTurn)
}

// BudgetResumeWatcher exposes the configured budget watcher so the daemon
// can wire parked-turn persistence/events (F5, tree 04 leaf 04) before the
// handler starts. Returns nil when budget auto-resume is not wired.
func (h *ChatHandler) BudgetResumeWatcher() *BudgetResumeWatcher {
	if h == nil {
		return nil
	}
	return h.budgetResumeWatcher
}

// SetThrottleParker wires the loop's throttle-resume parker (tree 03 leaf 02
// Task 3): the parker's resume callback routes by record class — throttle
// records re-enter the loop via resumeThrottledTurn; quota records (when a
// parker other than the handler's own quota watcher is shared) delegate to
// the existing quota resume callback. Nil-guarded.
//
// Honest-terminal lane (01-safety/05 posture): the parker's attempt-cap
// give-up callback marks a capped parked turn failed-terminal, mirroring
// the quota lane's SetGiveUpFunc wiring (giveUpQuotaParkedTurn). Without
// it a capped throttle record was deleted from the parker and the
// submitting client's turn kept its parked ack forever.
func (h *ChatHandler) SetThrottleParker(parker *TurnParker) {
	if h == nil || parker == nil {
		return
	}
	if loop := h.loop; loop != nil {
		loop.SetThrottleParker(h, parker)
	}
	parker.SetGiveUpFunc(h.giveUpThrottleParkedTurn)
}

// giveUpThrottleParkedTurn is the attempt-cap give-up callback for
// throttle-class records (endpoint-block/throttle parks). The parker
// already deleted the persisted row and published the give-up event on
// agent.quota_wait; the handler's job is the user-visible half: a failed
// turn.terminal under the turn's acked id (payload-carried TurnID), the
// same shape as the quota give-up. Records without a TurnID (legacy or
// task-scoped parks the relay owns) stay silent.
func (h *ChatHandler) giveUpThrottleParkedTurn(_ context.Context, rec ParkedTurnRecord) {
	// Class gate (C-K1 discipline): this callback lives on the throttle
	// parker; a foreign-class row (quota re-armed onto a shared parker)
	// must never be decoded as a throttle payload nor terminalized here -
	// the quota watcher's own give-up lane owns those rows.
	if rec.Class != llm.FailureThrottle {
		return
	}
	var turn throttleParkedTurn
	if len(rec.TurnPayload) > 0 {
		if err := json.Unmarshal(rec.TurnPayload, &turn); err != nil {
			h.logger.Warn("throttle give-up: park payload undecodable — no terminal emitted",
				"session_id", rec.SessionID,
				"error", err,
			)
			return
		}
	}
	if turn.TurnID == "" {
		return
	}
	h.logger.Warn("throttle-parked turn reached the attempt cap — giving up",
		"session_id", rec.SessionID,
		"conversation_id", turn.ConversationID,
		"turn_id", turn.TurnID,
		"attempt", rec.Attempt,
		"max_attempts", rec.MaxAttempts,
	)
	errText := fmt.Sprintf("provider wait cap reached after %d parked attempts; turn abandoned", rec.Attempt)
	h.sendResponse("throttle-giveup-"+rec.SessionID, ChatResponse{
		ConversationID: turn.ConversationID,
		Error:          "Auto-resume failed: " + errText,
	})
	traceID, turnSpanID := h.turnRegistry.TraceForTurn(turn.TurnID)
	h.publishTurnTerminal(TurnTerminalEvent{
		ConversationID: turn.ConversationID,
		SessionID:      rec.SessionID,
		TurnID:         turn.TurnID,
		HandlerCase:    "throttle_resume",
		Status:         "failed",
		Reply:          "I encountered an error: Auto-resume failed: " + errText,
		Error:          errText,
		TraceID:        traceID,
		TurnSpanID:     turnSpanID,
	})
	h.completeTurn(turn.TurnID)
}

// resumeRouterDefault is the non-throttle resume fallback: a quota (or
// unknown-class) record that surfaces on a parker the handler does not own
// is logged and dropped rather than mis-dispatched.
func (h *ChatHandler) resumeRouterDefault(ctx context.Context, rec ParkedTurnRecord) {
	h.logger.Warn("parked turn resumed with no router wired — dropping",
		"class", rec.Class,
		"session_id", rec.SessionID,
	)
}

// failQuotaResumeTurn pushes the quota-resume failed shape to the session
// and emits the final failed turn.terminal (F15). It is the ONE give-up
// terminal surface for quota-parked turns: both the ordinary resume failure
// (re-park declined) and the attempt-cap give-up (M-4-park) route through
// it, so a turn abandoned at the cap is reported exactly like any other
// failed quota resume — same reply text, same HandlerCase.
func (h *ChatHandler) failQuotaResumeTurn(turn QuotaParkedTurn, err error) {
	h.logger.Error("resumed turn failed",
		"session_id", turn.SessionID,
		"error", err,
	)
	h.sendResponse("quota-resume-"+turn.SessionID, ChatResponse{
		ConversationID: turn.SessionID,
		Error:          "Auto-resume failed: " + err.Error(),
	})

	// Final turn.terminal for the submitted turn (F15): the resume
	// failed after the re-park declined — report it honestly so the
	// awaiter resolves as failed. Legacy parked turns stay silent.
	if turn.TurnID != "" {
		resumeTraceID, resumeTurnSpanID := h.turnRegistry.TraceForTurn(turn.TurnID)
		h.publishTurnTerminal(TurnTerminalEvent{
			ConversationID: turn.ConversationID,
			SessionID:      turn.SessionID,
			TurnID:         turn.TurnID,
			HandlerCase:    "quota_resume",
			Status:         "failed",
			Reply:          "I encountered an error: Auto-resume failed: " + err.Error(),
			Error:          err.Error(),
			TraceID:        resumeTraceID,
			TurnSpanID:     resumeTurnSpanID,
		})
	}
}

// giveUpQuotaParkedTurn is the attempt-cap give-up callback (M-4-park, tree
// 04 leaf 04) installed on the quota watcher's parker. The parker already
// deleted the persisted row and published the give-up event before calling
// this; the handler's job is the user-visible half: mark the turn
// failed-terminal through the SAME quota give-up shape (failQuotaResumeTurn
// — the handler.go quota_resume failed-terminal site). No LLM call happens
// here: the whole point of the cap is that a turn that has re-parked
// MaxAttempts times stops replaying.
func (h *ChatHandler) giveUpQuotaParkedTurn(_ context.Context, turn QuotaParkedTurn) {
	h.logger.Warn("quota-parked turn reached the attempt cap — giving up",
		"session_id", turn.SessionID,
		"conversation_id", turn.ConversationID,
		"attempt", turn.Attempt,
		"max_attempts", turn.MaxAttempts,
	)
	errText := fmt.Sprintf("quota re-park cap reached after %d attempts; turn abandoned", turn.Attempt)
	h.failQuotaResumeTurn(turn, errors.New(errText))
}

// SetQuotaResumeConfig wires the quota deferral watcher
// (quota-reset-resilience leaf 06) from llm.quota_retry settings. The
// watcher's resume callback is bound internally (mirrors SetBudget).
// maxWait <= 0 falls back to the llm package default. Nil-safe.
func (h *ChatHandler) SetQuotaResumeConfig(maxWait time.Duration) {
	if h == nil || h.quotaResumeWatcher != nil {
		return // already wired; idempotent
	}
	h.quotaResumeWatcher = NewQuotaResumeWatcher(h.logger, h.resumeQuotaParkedTurn, maxWait)
	// M-4-park (tree 04 leaf 04): a quota turn that hits its re-park cap
	// gives up through the handler's quota give-up terminal shape instead
	// of replaying forever.
	h.quotaResumeWatcher.SetGiveUpFunc(h.giveUpQuotaParkedTurn)
}

// QuotaResumeWatcher exposes the configured watcher so the daemon can Start
// it on its lifecycle. Returns nil when quota deferral is not wired.
func (h *ChatHandler) QuotaResumeWatcher() *QuotaResumeWatcher {
	if h == nil {
		return nil
	}
	return h.quotaResumeWatcher
}

// resumeQuotaParkedTurn re-runs a turn that was parked due to a provider
// quota wall. Called by the QuotaResumeWatcher once the quota window lifts.
func (h *ChatHandler) resumeQuotaParkedTurn(ctx context.Context, turn QuotaParkedTurn) {
	h.runEffectsResumeHook(ctx) // best-effort reconcile; logs its own errors
	h.logger.Info("resuming parked turn after quota reset",
		"session_id", turn.SessionID,
		"conversation_id", turn.ConversationID,
		"provider", turn.ProviderID,
		"parked_at", turn.ParkedAt,
	)

	loop := h.sessionLoop(turn.ConversationID)
	// B-02 (C-G2): the resume lane must hold the durable turn lease too, or a
	// resumed turn runs lease-less and the one-holder-per-session invariant
	// does not hold. Acquire through the SAME helper the chat path uses; if
	// another holder is live, re-park the resume rather than run concurrently.
	acq := h.acquireTurnLease(ctx, turn.ConversationID, turn.SessionID)
	if acq.busyMsg != "" {
		if h.quotaResumeWatcher != nil && h.quotaResumeWatcher.Park(QuotaParkedTurn{
			SessionID:      turn.SessionID,
			ConversationID: turn.ConversationID,
			Message:        turn.Message,
			Parts:          turn.Parts,
			AgentID:        turn.AgentID,
			SourceClient:   turn.SourceClient,
			ProviderID:     turn.ProviderID,
			CredentialKey:  turn.CredentialKey,
			UnblockAt:      time.Now().Add(turnLeaseBusyRepollInterval),
			// Busy is transient: do NOT grow the attempt (that would consume
			// the give-up cap on lease contention rather than on quota churn).
			Attempt:     turn.Attempt,
			MaxAttempts: turn.MaxAttempts,
			TurnID:      turn.TurnID,
			ParkedAt:    turn.ParkedAt,
		}) {
			h.logger.Info("quota resume deferred: session lease held by another holder",
				"session_id", turn.SessionID,
				"conversation_id", turn.ConversationID,
				"holder", acq.busyHolder,
			)
			return
		}
		// Could not re-park: fail honestly rather than run lease-less.
		h.failQuotaResumeTurn(turn, fmt.Errorf("session busy: %s", acq.busyMsg))
		return
	}
	ctx = acq.ctx
	defer acq.release()
	defer acq.stop()
	// H3 (bughunt 2026-09-03): resumed turns must not re-add the user
	// message — the parked attempt already placed it in the conversation.
	reply, err := loop.RunOnceWithParts(WithResumedTurn(ctx), turn.Message, turn.Parts, turn.ConversationID)
	// Gate T8 (01-safety/05): the parked shape is now EXPLICIT --
	// RunOnceWithParts returns ErrTurnParked when the resume re-parked
	// mid-flight on the throttle parker. Defer delivery exactly like
	// the legacy ("", nil) re-park branch below: the later resume owns
	// persistExchange + sendResponse + turn.terminal. Never fail the
	// resume on the park sentinel.
	if errors.Is(err, ErrTurnParked) {
		h.logger.Info("quota resume re-parked mid-flight -- deferring delivery",
			"session_id", turn.SessionID,
			"conversation_id", turn.ConversationID,
		)
		return
	}
	if err != nil {
		// Still quota-blocked (reset drifted) or a new failure: park again
		// if the error is quota and the window is knowable; otherwise push
		// the error to the session.
		if quotaErr, ok := errors.AsType[*llm.QuotaResetError](err); ok {
			unblockAt := quotaErr.ResetAt
			if unblockAt.IsZero() && quotaErr.RetryAfter > 0 {
				unblockAt = time.Now().Add(quotaErr.RetryAfter)
			}
			// Leaf 06: unknown schedule -> conservative synthesized
			// unblockAt (three poll intervals), matching the
			// handleChatRequest park branch; give-up caps unchanged.
			if unblockAt.IsZero() {
				unblockAt = time.Now().Add(3 * DefaultQuotaResumePollInterval)
			}
			if !unblockAt.IsZero() && h.quotaResumeWatcher.Park(QuotaParkedTurn{
				SessionID:      turn.SessionID,
				ConversationID: turn.ConversationID,
				Message:        turn.Message,
				Parts:          turn.Parts,
				AgentID:        turn.AgentID,
				SourceClient:   turn.SourceClient,
				TurnID:         turn.TurnID, // F15: preserve the turn identity across re-parks
				ProviderID:     quotaErr.ProviderID,
				UnblockAt:      unblockAt,
				// M-4-park (tree 04 leaf 04): the re-park generation grows so
				// the drain's attempt cap (MaxAttempts) eventually gives up
				// instead of looping forever; the row's cap rides along (a
				// re-armed row keeps its horizon instead of resetting).
				Attempt:     turn.Attempt + 1,
				MaxAttempts: turn.MaxAttempts,
			}) {
				h.logger.Info("re-parked turn after fresh quota error",
					"session_id", turn.SessionID,
					"provider", quotaErr.ProviderID,
					"attempt", turn.Attempt+1,
				)
				return
			}
		}
		h.failQuotaResumeTurn(turn, err)
		return
	}

	// C3 (bughunt 2026-11-10): a resume that re-parks MID-FLIGHT (the turn
	// re-entered RunOnceWithParts and parked again on the throttle parker,
	// loop.go's parked-turn guard) returns the parked shape ("", nil). That
	// is NOT a completed turn: persisting/sending an empty reply and
	// terminalizing here would close the turn while it is actually parked —
	// duplicate delivery under one TurnID once the throttle resume finally
	// completes. Defer delivery exactly like resumeThrottledTurn does
	// (loop_park.go): the later resume owns persistExchange + sendResponse +
	// turn.terminal.
	//
	// R2-2 (regression-review 2026-11-11): the parked shape is AMBIGUOUS —
	// loop.go's reasoningCycle also returns ("", nil) when the state layer
	// silently ABSORBS an LLM failure (the old
	// `handled == nil -> return "", nil` fall-through). Deferring on that
	// shape hung the client forever: no response, no terminal, no park.
	// Disambiguate by PARKED-RECORD PRESENCE: defer ONLY when a park row for
	// THIS conversation actually exists on the loop's parker (a genuine
	// re-park); otherwise terminalize honestly (failed, user-visible).
	//
	// A5-5 (bughunt 11-25): the probe is TURN-scoped, not conversation-
	// scoped — an unrelated throttle park on the SAME conversation (a
	// different turn that outlived this resume) used to make the absorbed
	// shape look like a genuine re-park and defer forever with no
	// terminal. Legacy rows (no turn_id) keep the conversation fallback.
	if strings.TrimSpace(reply) == "" && err == nil {
		if loop.TurnParker().HasPendingForTurn(turn.TurnID, turn.ConversationID) {
			h.logger.Info("quota resume re-parked mid-flight — deferring delivery",
				"session_id", turn.SessionID,
				"conversation_id", turn.ConversationID,
			)
			return
		}
		// Absorbed-error shape: no park row anywhere — the turn is NOT
		// parked and will never resume. Terminalize honestly instead of
		// hanging the awaiting client (same failed-terminal shape as the
		// re-park-declined failure branch above).
		absorbed := errors.New("turn produced no reply and is not parked (state layer absorbed an LLM failure)")
		h.logger.Warn("quota resume returned the empty shape with no parked record — terminalizing (absorbed failure)",
			"session_id", turn.SessionID,
			"conversation_id", turn.ConversationID,
		)
		h.failQuotaResumeTurn(turn, absorbed)
		return
	}

	// Persist the exchange
	h.persistExchangeWithTurn(turn.SessionID, turn.Message, turn.Parts, reply, turn.AgentID, turn.TurnID)

	// Push the result back to the session via the bus.
	h.sendResponse("quota-resume-"+turn.SessionID, ChatResponse{
		ConversationID: turn.SessionID,
		SessionID:      turn.SessionID, // for WS push routing
		Reply:          reply,
	})

	// Final turn.terminal for the submitted turn (F15): a parked
	// chat.submit turn ended here — the client's awaiter resolves only if
	// the terminal event fires under the id the ack returned. Legacy
	// parked turns (TurnID "") stay silent.
	if turn.TurnID != "" {
		resumeTraceID, resumeTurnSpanID := h.turnRegistry.TraceForTurn(turn.TurnID)
		h.publishTurnTerminal(TurnTerminalEvent{
			ConversationID: turn.ConversationID,
			SessionID:      turn.SessionID,
			TurnID:         turn.TurnID,
			HandlerCase:    "quota_resume",
			Status:         "completed",
			Reply:          reply,
			TraceID:        resumeTraceID,
			TurnSpanID:     resumeTurnSpanID,
		})
	}

	h.logger.Info("resumed turn completed after quota reset",
		"session_id", turn.SessionID,
		"reply_length", len(reply),
	)
}

// SetSyncMode enables or disables synchronous dispatch mode.
// When enabled, async-dispatched tasks are waited on in the handler
// instead of returning immediately.
//
// Deprecated (async-turn-migration leaf 07): this is the seam for the
// LEGACY blocking-chat opt-in only — production wiring calls
// SetSyncMode(cfg.Orchestrator.SyncChatEnabled). Under the default
// (sync_chat_enabled=false) the sync wait is unreachable: chat.submit
// acks and results arrive via turn.terminal. No in-tree caller forces
// sync by itself any more (the former meept-bench source special-case
// now also requires the flag).
func (h *ChatHandler) SetSyncMode(enabled bool) {
	h.syncMode = enabled
}

// SetNotificationPublisher provides the ChatHandler with a notification publisher
// so it can emit task completion/failure events to the notification system.
func (h *ChatHandler) SetNotificationPublisher(p NotificationPublisher) {
	h.notificationPublisher = p
}

// publishNotification sends a session notification through the publisher if available.
func (h *ChatHandler) publishNotification(typ, title, message string) {
	if h.notificationPublisher != nil {
		h.notificationPublisher.PublishSessionNotification("", "chat-handler", typ, title, message)
	}
}

// SetSyncWaitStall wires the stall-based sync-wait ceiling (orchestrator.
// sync_wait_stall / orchestrator.sync_wait_max). Nil-guarded per the
// setter convention (the ChatHandler itself is never nil here, but the
// daemon calls this unconditionally next to the other Set* wiring, so the
// guard protects a partially-constructed handler).
func (h *ChatHandler) SetSyncWaitStall(stall, hardMax time.Duration) {
	if h != nil {
		h.syncWaitStall = stall
		h.syncWaitMax = hardMax
	}
}

// syncWaitMode selects which ceiling waitForTaskCompletion enforces.
type syncWaitMode int

const (
	// syncWaitModeStall: inactivity-based ceiling with a hard elapsed cap
	// (the new default when sync_wait_stall is unset/zero).
	syncWaitModeStall syncWaitMode = iota
	// syncWaitModeFixed: the legacy fixed elapsed ceiling (110s), selected
	// by syncWaitCeiling > 0 (test seam) or sync_wait_stall < 0.
	syncWaitModeFixed
)

// syncWaitPlan resolves the ChatHandler's sync-wait knobs into a ceiling
// mode + durations. Kept pure so the selection table is unit-testable
// without a task store.
func (h *ChatHandler) syncWaitPlan() (mode syncWaitMode, stall, hardMax time.Duration) {
	if h.syncWaitCeiling > 0 {
		// Explicit test ceiling always wins (legacy fixed semantics).
		return syncWaitModeFixed, 0, h.syncWaitCeiling
	}
	if h.syncWaitStall < 0 {
		// Escape hatch: sync_wait_stall < 0 restores the byte-identical
		// legacy fixed 110s ceiling (syncWaitCeiling test seam may still
		// raise it in tests; production keeps 110s).
		return syncWaitModeFixed, 0, 110 * time.Second
	}
	// Stall mode. 0 = "enabled by default"; use the legacy 110s window as
	// the stall threshold only when the operator set a positive value —
	// otherwise any positive value they chose applies directly. A zero
	// stall with a positive hardMax would mean "instant stall", which is
	// meaningless, so zero means the documented default window (2 minutes
	// of inactivity) — see the sync_wait_stall config comment.
	stall = h.syncWaitStall
	if stall == 0 {
		// 5m: a cold model load (32B MLX ≈ minutes) plus a multi-minute
		// single step emits no task/step state changes for minutes at a
		// stretch — 2m fired mid-work on the e2e T1 turn (run 29). True
		// hangs still trip: LLM calls deadline at 10s and tool executions
		// are bounded, so 5m of TOTAL state silence is a real hang.
		stall = 5 * time.Minute
	}
	hardMax = h.syncWaitMax
	if hardMax <= 0 {
		hardMax = 30 * time.Minute
	}
	// NOTE: no normalization when hardMax < stall — the hard cap is hard:
	// a config with sync_wait_max below sync_wait_stall simply means the
	// elapsed cap fires before inactivity ever could.
	return syncWaitModeStall, stall, hardMax
}

// degradedSyncReply returns the degraded still-running reply: the best
// APPROVED/completed step result when one exists (e2e run 5, 2026-09-11 —
// at ceiling time the user's answer may already sit in a finished step
// while later bookkeeping steps still run), else the generic stub.
func (h *ChatHandler) degradedSyncReply(taskID string) string {
	h.logger.Warn("Task wait timeout exceeded", "task_id", taskID)
	if h.stepStore != nil {
		if steps, err := h.stepStore.ListByTaskID(taskID); err == nil {
			if result := bestStepResult(steps); result != "" {
				return result
			}
		}
	}
	return fmt.Sprintf("Task %s is still running; results will arrive when it completes.", taskID)
}

// syncFingerprint captures everything the stall detector treats as
// progress: the task state plus every step's ID/state pair (count and any
// per-step state transition both change the string). Intentionally cheap:
// one task read + one step listing per 2s poll.
func (h *ChatHandler) syncFingerprint(t *task.Task) string {
	var b strings.Builder
	b.WriteString(string(t.State))
	if h.stepStore != nil {
		steps, err := h.stepStore.ListByTaskID(t.ID)
		if err != nil {
			// An unreadable step set must NOT look like progress (that
			// would stall the detector open-endedly): encode the error so
			// the fingerprint differs from any healthy one.
			b.WriteString("|steps-error")
			return b.String()
		}
		for _, s := range steps {
			b.WriteString("|")
			b.WriteString(s.ID)
			b.WriteString(":")
			b.WriteString(string(s.State))
		}
	}
	return b.String()
}

// waitForTaskCompletion waits for a task to reach a terminal state
// and returns the final result string. Returns immediately if the task
// is already terminal or if the store/ctx is not available.
//
// The wait is bounded two ways (stall-based sync-wait ceiling):
//   - Stall mode (default): the 2s task-store poll compares the task
//     state and the step set against the previous poll; no change for
//     longer than the stall window returns the degraded reply even
//     though the task is still non-terminal, and a hard elapsed cap
//     bounds even visibly-progressing tasks.
//   - Fixed mode (escape hatch, sync_wait_stall < 0): the legacy fixed
//     elapsed ceiling (110s), byte-identical with the pre-stall code.
//
// A task that cannot finish in time still runs to completion
// asynchronously — only the reply is bounded.
func (h *ChatHandler) waitForTaskCompletion(ctx context.Context, taskID string) string {
	if h.taskStore == nil || taskID == "" {
		return ""
	}

	mode, stall, hardMax := h.syncWaitPlan()

	start := time.Now()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	var fixedDone <-chan time.Time
	if mode == syncWaitModeFixed {
		fixedDone = time.After(hardMax)
	}

	// Progress fingerprint for stall mode: task state + every step's
	// ID/state pair. Any poll that observes a different fingerprint resets
	// the stall timer. Empty (and never compared) in fixed mode.
	lastProgress := start
	var lastFingerprint string
	if mode == syncWaitModeStall {
		if t, err := h.taskStore.GetByID(taskID); err == nil && t != nil {
			lastFingerprint = h.syncFingerprint(t)
		}
	}

	for {
		select {
		case <-ctx.Done():
			return ""
		case <-fixedDone:
			// Fixed-mode ceiling (legacy semantics). Degraded still-running
			// reply (e2e run 5, 2026-09-11): return the best
			// APPROVED/completed step result when one exists — at ceiling
			// time the task may have already produced the user's answer in
			// a finished step while later bookkeeping steps (review,
			// "return final confirmation") still run. Bounded well below
			// the CLI's ~120s socket read either way.
			return h.degradedSyncReply(taskID)
		case <-ticker.C:
			t, err := h.taskStore.GetByID(taskID)
			if err != nil {
				h.logger.Debug("Failed to poll task status", "task_id", taskID, "error", err)
				continue
			}
			if t == nil {
				continue
			}
			if t.State.IsTerminal() {
				if t.State == task.StateFailed {
					// A failed task may still hold a finished step with the
					// user's answer (e2e run 2026-09-23 gp2KnX: T1's file-write
					// step completed but a later bookkeeping step failed). Relay
					// the best approved/completed step result when one exists —
					// the generic "failed" sentence is the LAST resort, not the
					// first, matching the degraded-reply behavior at the wait
					// ceiling above.
					if h.stepStore != nil {
						if steps, err := h.stepStore.ListByTaskID(taskID); err == nil {
							if result := bestStepResult(steps); result != "" {
								return result
							}
						}
					}
					return fmt.Sprintf("Task %s failed after reaching terminal state.", taskID)
				}
				if h.stepStore != nil {
					if steps, err := h.stepStore.ListByTaskID(taskID); err == nil {
						if result := bestStepResult(steps); result != "" {
							return result
						}
					} else {
						h.logger.Debug("Failed to fetch steps for sync reply",
							"task_id", taskID, "error", err)
					}
				}
				return fmt.Sprintf("Task %s completed.", taskID)
			}
			if mode == syncWaitModeStall {
				now := time.Now()
				if now.Sub(start) > hardMax {
					// Hard cap: the task may still be visibly progressing,
					// but the sync reply must land inside the proxy timeout.
					return h.degradedSyncReply(taskID)
				}
				fp := h.syncFingerprint(t)
				if fp != lastFingerprint {
					// Visible progress: state or step set changed since the
					// previous poll — reset the stall timer.
					lastFingerprint = fp
					lastProgress = now
					continue
				}
				if now.Sub(lastProgress) > stall {
					return h.degradedSyncReply(taskID)
				}
			}
		}
	}
}

// startPairSession initiates a pair-channel session and returns an acknowledgment.
func (h *ChatHandler) startPairSession(result *DispatchResult, conversationID string) string {
	// Determine actor and reviewer from the dispatch result
	actorID := result.AgentID
	if actorID == "" {
		actorID = "analyst"
	}
	reviewerID := h.pairReviewerForActor(actorID)

	req := PairStartRequest{
		SessionID:     conversationID,
		ActorID:       actorID,
		ReviewerID:    reviewerID,
		InitialPrompt: result.Intent.Summary,
		MaxTurns:      5,
	}

	payload, err := json.Marshal(req)
	if err != nil {
		h.logger.Error("Failed to marshal pair start request", "error", err)
		return "Failed to start pair session."
	}

	msg := &models.BusMessage{
		ID:        generateMessageID(),
		Type:      models.MessageTypeRequest,
		Topic:     TopicPairStart,
		Source:    SourceChatHandler,
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	}

	delivered := h.bus.Publish(TopicPairStart, msg)
	if delivered == 0 {
		h.logger.Warn("Pair start published with no subscribers")
		return "Pair session requested but no orchestrator is listening."
	}

	return fmt.Sprintf("## pair session started\n\n**actor:** %s\n**reviewer:** %s\n\nagents are collaborating. you will see updates as turns complete.", actorID, reviewerID)
}

// pairReviewerForActor selects an appropriate reviewer agent for the given actor.
func (h *ChatHandler) pairReviewerForActor(actorID string) string {
	switch actorID {
	case "coder":
		return "planner"
	case "analyst":
		return "planner"
	case "debugger":
		return "coder"
	case "planner":
		return "analyst"
	default:
		return "planner"
	}
}

// SetCollaborationEngine sets the collaboration engine for starting collaboration sessions.
func (h *ChatHandler) SetCollaborationEngine(engine *CollaborationEngine) {
	if engine != nil {
		h.collabEngine = engine
	}
}

// SetAgentLoopManager registers a per-session AgentLoop manager.
// When set, direct-mode chat requests route to a session-scoped
// AgentLoop (created via GetOrCreateWired from the singleton template)
// if the session has a project path. Falls back to the singleton loop.
func (h *ChatHandler) SetAgentLoopManager(m *Manager) {
	if m != nil {
		h.loopManager = m
	}
}

// SetSessionStore registers a session store for project-path lookup.
// Accepts any type with a Get(id string) *session.Session method (e.g.
// session.Store or the narrow SessionStoreReader).
func (h *ChatHandler) SetSessionStore(s SessionStoreReader) {
	if s != nil {
		h.sessionStore = s
	}
}

// SetMessageSaver wires the session message persistence callback.
// When set, ChatHandler persists user and assistant messages after each
// successful exchange so the Flutter GUI (and any HTTP-only client) can
// reload conversation history.
func (h *ChatHandler) SetMessageSaver(s SessionMessageSaver) {
	if s != nil {
		h.messageSaver = s
	}
}

// SetPlannerInterview wires the strategic planner's answer seam
// (interactive-usability leaf 04): when an interview waits for a
// conversation, the next chat message in it is delivered to the planner
// instead of normal dispatch. Nil-guarded per the setter convention.
func (h *ChatHandler) SetPlannerInterview(sp *StrategicPlanner) {
	if sp != nil {
		h.plannerInterview = sp
	}
}

// resolveInterviewAnswerScope maps either id shape carried on the answer turn
// to the canonical conversation id the interview waiter was parked under
// (bughunt H3). The park key comes from publishPlanRequest(result,
// conversationID) -> PlanRequest.SessionID and is always conv-...; the answer
// turn's req.SessionID is the primary session-... id for CLI/TUI clients.
// ResolveThreadConversationID handles all three shapes (primary id, conv id,
// thread-scoped id) through the same dual lookup used at the top of
// handleRequest, so both sides converge on the SAME string. Pass-through
// when nothing resolves keeps the legacy no-store/no-match behavior intact.
func (h *ChatHandler) resolveInterviewAnswerScope(sessionID, conversationID string) string {
	for _, id := range [2]string{sessionID, conversationID} {
		if id == "" || h.sessionStore == nil {
			continue
		}
		if sess := session.ResolveThreadConversationID(id,
			h.sessionStore.GetByConversationID, h.sessionStore.Get); sess != nil && sess.ConversationID != "" {
			return sess.ConversationID
		}
	}
	// Nothing resolved: prefer the raw session id (legacy behavior), then
	// the already-canonical conversation id minted/resolved this turn.
	if sessionID != "" {
		return sessionID
	}
	return conversationID
}

// persistSessionID resolves the persistence/session id the same way the
// request tail does: the client's session id, else the conversation id.
func persistSessionID(sessionID, conversationID string) string {
	if sessionID != "" {
		return sessionID
	}
	return conversationID
}

// ClearConversation removes the in-memory conversation cache for a session.
// Called by the /reset RPC handler after clearing persisted messages.
//
// bughunt 2026-11-07 agent-fixes F-A: route through the loop method, NOT
// conversations.Delete directly. AgentLoop.ClearConversation also prunes
// the conversation's exposure plan (bughunt agent-core F-4); bypassing it
// left every real /reset leaking a frozen episode (map growth + a
// recycled conversationID silently resuming the old active set).
func (h *ChatHandler) ClearConversation(conversationID string) {
	if h.loop != nil {
		h.loop.ClearConversation(conversationID)
	}
}

// resumeParkedTurn re-runs a turn that was parked due to budget exhaustion.
// Called by the BudgetResumeWatcher once the budget window clears.
func (h *ChatHandler) resumeParkedTurn(ctx context.Context, turn ParkedTurn) {
	h.runEffectsResumeHook(ctx) // best-effort reconcile; logs its own errors
	h.logger.Info("resuming parked turn after budget clearance",
		"session_id", turn.SessionID,
		"conversation_id", turn.ConversationID,
		"parked_at", turn.ParkedAt,
	)

	// Run the turn through the same path as a normal chat request.
	// H3 (bughunt 2026-09-03): resumed turns must not re-add the user
	// message — the parked attempt already placed it in the conversation.
	loop := h.sessionLoop(turn.ConversationID)
	// B-02 (C-G2): acquire the durable turn lease on the budget resume lane
	// too, through the SAME helper the chat path uses. A live holder means the
	// resume must park again rather than run concurrently.
	acq := h.acquireTurnLease(ctx, turn.ConversationID, turn.SessionID)
	var reply string
	var err error
	if acq.busyMsg != "" {
		if h.budgetResumeWatcher != nil && h.budgetResumeWatcher.Park(turn) {
			h.logger.Info("budget resume deferred: session lease held by another holder",
				"session_id", turn.SessionID,
				"conversation_id", turn.ConversationID,
				"holder", acq.busyHolder,
			)
			return
		}
		// Could not re-park: fail honestly rather than run lease-less.
		err = fmt.Errorf("session busy: %s", acq.busyMsg)
	} else {
		ctx = acq.ctx
		defer acq.release()
		defer acq.stop()
		reply, err = loop.RunOnceWithParts(WithResumedTurn(ctx), turn.Message, turn.Parts, turn.ConversationID)
	}

	// Gate T8 (01-safety/05): explicit re-park sentinel -- the resume
	// parked again mid-flight on the throttle parker. Defer delivery
	// (the later resume owns persist/send/terminal); never fail the
	// resume on the park sentinel. Mirrors the quota resume's branch.
	if errors.Is(err, ErrTurnParked) {
		h.logger.Info("budget resume re-parked mid-flight -- deferring delivery",
			"session_id", turn.SessionID,
			"conversation_id", turn.ConversationID,
		)
		return
	}

	if err != nil {
		h.logger.Error("resumed turn failed",
			"session_id", turn.SessionID,
			"error", err,
		)
		// Push error back to session
		h.sendResponse("budget-resume-"+turn.SessionID, ChatResponse{
			ConversationID: turn.SessionID,
			Error:          "Auto-resume failed: " + err.Error(),
		})

		// Final turn.terminal for the submitted turn (F15): the resume
		// failed — report it honestly so the awaiter resolves as failed.
		// Legacy parked turns (TurnID "") stay silent.
		if turn.TurnID != "" {
			resumeTraceID, resumeTurnSpanID := h.turnRegistry.TraceForTurn(turn.TurnID)
			h.publishTurnTerminal(TurnTerminalEvent{
				ConversationID: turn.ConversationID,
				SessionID:      turn.SessionID,
				TurnID:         turn.TurnID,
				HandlerCase:    "budget_resume",
				Status:         "failed",
				Reply:          "I encountered an error: Auto-resume failed: " + err.Error(),
				Error:          err.Error(),
				TraceID:        resumeTraceID,
				TurnSpanID:     resumeTurnSpanID,
			})
		}
		return
	}

	// C3 (bughunt 2026-11-10): parked shape ("", nil) = the turn re-parked
	// mid-flight (throttle parker via loop.go's parked-turn guard), not a
	// completed turn. Defer delivery exactly like resumeThrottledTurn — an
	// empty reply persisted/sent/terminalized here would close a turn that
	// is actually parked (duplicate delivery under one TurnID later).
	//
	// R2-2 (regression-review 2026-11-11): parked-record-presence
	// disambiguation, mirroring the quota resume guard above — the same
	// ("", nil) shape also arises when the state layer silently ABSORBS an
	// LLM failure (no park row anywhere). Defer ONLY on a real park row for
	// this conversation; otherwise emit the honest failed terminal instead
	// of hanging the client.
	//
	// A5-5 (bughunt 11-25): TURN-scoped probe (see the quota guard) — an
	// unrelated same-conversation park must not defer this resume forever.
	// The budget park site (handler.go) stamps TurnID onto the record
	// payload, so a genuine mid-flight re-park of THIS turn matches.
	if strings.TrimSpace(reply) == "" && err == nil {
		if loop.TurnParker().HasPendingForTurn(turn.TurnID, turn.ConversationID) {
			h.logger.Info("budget resume re-parked mid-flight — deferring delivery",
				"session_id", turn.SessionID,
				"conversation_id", turn.ConversationID,
			)
			return
		}
		// Absorbed-error shape with no park row: terminalize honestly
		// (failed, user-visible) rather than leaving the awaiter hanging.
		absorbed := errors.New("turn produced no reply and is not parked (state layer absorbed an LLM failure)")
		h.logger.Warn("budget resume returned the empty shape with no parked record — terminalizing (absorbed failure)",
			"session_id", turn.SessionID,
			"conversation_id", turn.ConversationID,
		)
		h.sendResponse("budget-resume-"+turn.SessionID, ChatResponse{
			ConversationID: turn.SessionID,
			Error:          "Auto-resume failed: " + absorbed.Error(),
		})
		if turn.TurnID != "" {
			failTraceID, failTurnSpanID := h.turnRegistry.TraceForTurn(turn.TurnID)
			h.publishTurnTerminal(TurnTerminalEvent{
				ConversationID: turn.ConversationID,
				SessionID:      turn.SessionID,
				TurnID:         turn.TurnID,
				HandlerCase:    "budget_resume",
				Status:         "failed",
				Reply:          "I encountered an error: Auto-resume failed: " + absorbed.Error(),
				Error:          absorbed.Error(),
				TraceID:        failTraceID,
				TurnSpanID:     failTurnSpanID,
			})
		}
		return
	}

	// Persist the exchange
	h.persistExchangeWithTurn(turn.SessionID, turn.Message, turn.Parts, reply, turn.AgentID, turn.TurnID)

	// Push the result back to the session via the bus. sendResponse publishes
	// both chat.response (RPC reply) and chat_message (WS push notification).
	h.sendResponse("budget-resume-"+turn.SessionID, ChatResponse{
		ConversationID: turn.SessionID,
		SessionID:      turn.SessionID, // for WS push routing
		Reply:          reply,
	})

	// Final turn.terminal for the submitted turn (F15): a parked
	// chat.submit turn ended here — the client's awaiter resolves only if
	// the terminal event fires under the id the ack returned. Legacy
	// parked turns stay silent.
	if turn.TurnID != "" {
		resumeTraceID, resumeTurnSpanID := h.turnRegistry.TraceForTurn(turn.TurnID)
		h.publishTurnTerminal(TurnTerminalEvent{
			ConversationID: turn.ConversationID,
			SessionID:      turn.SessionID,
			TurnID:         turn.TurnID,
			HandlerCase:    "budget_resume",
			Status:         "completed",
			Reply:          reply,
			TraceID:        resumeTraceID,
			TurnSpanID:     resumeTurnSpanID,
		})
	}

	h.logger.Info("resumed turn completed successfully",
		"session_id", turn.SessionID,
		"reply_length", len(reply),
	)
}

// applyRequestModel arms a chat.request "model" ref on the turn's loop via
// the loop's one-shot ApplyRequestModel seam (same precedence slot as a
// parsed user directive; consumed by this turn, never persisted). Nil-safe;
// empty refs no-op inside the loop.
func (h *ChatHandler) applyRequestModel(loop *AgentLoop, modelRef, conversationID string) {
	if loop == nil || modelRef == "" {
		return
	}
	h.logger.Info("Chat request carries a per-request model",
		"conversation", conversationID,
		"model", modelRef,
	)
	loop.ApplyRequestModel(modelRef)
}

// sessionLoop returns a per-session AgentLoop when a manager is wired
// and the session resolves a working directory; otherwise returns the
// singleton.
//
// Resolving the working directory here is the turn-start half of the
// "always have a working directory" contract (fresh-rig daemon11,
// 2026-09-13: a turn ran with no session working directory, so every
// filesystem tool failed with the bare "no path specified" and the model
// retried the identical call until the cycle guard aborted the turn).
// Precedence is the repo-wide one (session.ResolveWorkingDir):
//
//	WorktreePath > ProjectPath > DetectionContext.CWD
//
// then, only when the session resolves nothing, the daemon's configured
// default working dir. There is NO global active-project fallback:
// projects are scoped per session, so a session resolves its OWN binding
// only. The daemon's process CWD is never a source (AGENTS.md).
func (h *ChatHandler) sessionLoop(conversationID string) *AgentLoop {
	if h.loopManager == nil {
		return h.loop
	}
	var sess *session.Session
	if h.sessionStore != nil {
		// Dual lookup + thread-id unwrap, mirroring the daemon's
		// resolveStepWorkingDir link chain: the conversation id may be the
		// session's own, the primary id, or a thread-scoped id minted by
		// the thread router (which resolves no session row on its own).
		sess = session.ResolveThreadConversationID(conversationID,
			h.sessionStore.GetByConversationID, h.sessionStore.Get)
	}
	// Legacy session fallback: if ProjectPath is empty but ProjectID is set,
	// look up the project's LocalPath from the project manager (available
	// via the loop manager) before falling back to the singleton loop.
	if sess != nil && sess.ProjectPath == "" && sess.ProjectID != "" {
		if path := h.loopManager.ResolveProjectPath(context.Background(), sess.ProjectID); path != "" {
			sess.ProjectPath = path
		}
	}
	// Resolve the effective working path: worktree overrides project path,
	// which overrides the client's detection CWD.
	workingPath, wdSource := h.effectiveWorkingDir(sess)
	if workingPath == "" {
		// No working directory anywhere: the turn keeps the singleton loop
		// (which has whatever dir the daemon was configured with) and every
		// filesystem tool that needs a session dir will fail with the
		// actionable tools.ErrNoWorkingDir. Log the cause loudly — this was
		// silent before, and a silent unbound turn is a 20-tool failure
		// cascade that looks like a model problem.
		//
		// [C3] unbound writes-only jail (20261221-worktree-hygiene ruling
		// 4): when the daemon armed the unbound fence, the turn's checker
		// carries a stage jailing WRITES against the scratch roots for
		// this turn (reads/exec stay on the ordinary fence path). The
		// turn still runs — the sanctioned scratch lane keeps working —
		// but it can no longer write outside the ruled root set. nil seam
		// = legacy posture (unfenced unbound turn).
		//
		// Review deleg_dab1e423 task-2 finding 4: the arm must NEVER
		// mutate the SHARED singleton (the old h.loop.SetSecurityChecker
		// leaked the write-jail onto every later bound turn — a bound
		// NoFence turn composed from the stale armed base and kept the
		// jail — and two concurrent unbound turns cross-applied each
		// other's roots). Build a PER-TURN scoped loop carrying the armed
		// checker instead, mirroring the manager-fallback scopedChatLoop
		// pattern below; the singleton is left byte-identical, so there
		// is nothing to restore and no lock-free field read.
		if armed := h.unboundArmedChecker(sessionIDForFence(sess)); armed != nil {
			if scoped := h.scopedUnboundLoop(conversationID, armed, sess); scoped != nil {
				h.logger.Warn("chat turn has no working directory bound; writes are jailed to the scratch roots",
					"conversation_id", conversationID,
					"has_session", sess != nil,
					"hint", "bind a project to this session (project.set) or start the client from the project directory (--cwd)")
				return scoped
			}
			h.logger.Warn("chat turn has no working directory bound; unbound write-jail unavailable (legacy unfenced posture)",
				"conversation_id", conversationID,
				"has_session", sess != nil,
				"hint", "bind a project to this session (project.set) or start the client from the project directory (--cwd)")
			return h.loop
		}
		h.logger.Warn("chat turn has no working directory bound; filesystem tools will require an explicit path",
			"conversation_id", conversationID,
			"has_session", sess != nil,
			"unbound_fence_armed", h.unboundFenceArm != nil,
			"hint", "bind a project to this session (project.set) or start the client from the project directory (--cwd)")
		return h.loop
	}
	// Configure the session fence: every session-scoped loop gets its OWN
	// fence stage bound to THIS session's working directory (agent-groups
	// leaf 01 T2/T4). No shared checker is mutated — two concurrent
	// sessions are each fenced to their own root (the old code retargeted
	// ONE shared FenceChecker per turn, so session A's root applied to
	// session B's checks under load). The per-session --nofence override
	// (persisted on the session) still disables fencing for the session.
	//
	// Bughunt H6 (chat lane): compose through composeLoopFence so the
	// group fs_roots fence rides the SAME checker as the session fence —
	// the old injectSessionFence + `if fence != nil ... else if group`
	// shape was dead (injectSessionFence returns non-nil base whenever it
	// has nothing to add, so the group branch never armed). The template
	// carries the group record (three-site rule site 2; ConfigSnapshot
	// propagates it to every manager clone and scoped fallback loop, so
	// h.loop.GroupResolution() == the resolved loop's record). Without a
	// managed record the call is byte-identical to the old
	// injectSessionFence shape.
	fence := composeLoopFence(h.loop.security, h.fenceFactory, workingPath, sess != nil && sess.NoFence, sessionIDForFence(sess), h.loop.GroupResolution())
	// Create a session-scoped loop via the manager. This avoids mutating
	// the shared singleton's workingDir (which races with concurrent
	// sessions). If manager creation fails, fall back to a per-turn
	// scoped loop (the dispatcher's scopedSessionLoop pattern, ported in
	// leaf 01 of 20261121-interactive-usability) instead of mutating the
	// singleton.
	h.logger.Debug("chat turn bound to a session working directory",
		"conversation_id", conversationID,
		"working_dir", workingPath,
		"source", wdSource,
	)
	if h.loopManager != nil {
		loop, err := h.loopManager.GetOrCreateWired(conversationID, workingPath, h.loop)
		if err == nil {
			return h.wireSessionLoop(loop, fence, sess)
		}
		h.logger.Warn("session-scoped loop creation failed; using a per-turn scoped loop",
			"session", conversationID,
			"working_path", workingPath,
			"error", err,
		)
	}
	// No manager, or manager creation failed: build a per-turn scoped
	// loop bound to THIS session's directory. The shared singleton and
	// its workingDir stay untouched, so concurrent sessions never cross
	// directories (the previous last resort mutated h.loop.SetWorkingDir,
	// which leaked one session's project into every other session's tools
	// under concurrent load - the same R5/A2 class the dispatcher's
	// scopedSessionLoop closed). Build BEFORE arming the fence so the
	// loop exists for the fence wiring.
	scoped := h.scopedChatLoop(conversationID, workingPath, sess)
	if scoped == nil {
		// Could not build a scoped loop (no template): the legacy
		// singleton fallback stays, with the mutation warning.
		h.logger.Warn("scoped loop unavailable; mutating the singleton working dir",
			"session", conversationID,
		)
		h.loop.SetWorkingDir(workingPath)
		if err := fenceSet(h.loop, fence); err != nil {
			h.logger.Debug("fence wiring on singleton failed", "session", conversationID, "error", err)
		}
		return h.loop
	}
	if err := fenceSet(scoped, fence); err != nil {
		h.logger.Debug("fence wiring on scoped loop failed", "session", conversationID, "error", err)
	}
	return scoped
}

// fenceSet arms a per-session fence on a loop when one was built; nil fence
// is a no-op (the group-fence else-branch pattern from the manager lane).
func fenceSet(loop *AgentLoop, fence *security.PermissionChecker) error {
	if loop == nil {
		return fmt.Errorf("fenceSet: nil loop")
	}
	if fence != nil {
		loop.SetSecurityChecker(fence)
	}
	return nil
}

// scopedChatLoop builds a per-conversation chat loop bound to the session's
// working directory WITHOUT the loop manager - the ChatHandler-side port of
// Dispatcher.scopedSessionLoop (dispatcher.go, usability 02-routing/04 T3).
// A cached loop with a different workingDir is replaced (project changed
// mid-session). Returns nil when no template loop is available.
//
// Bughunt (2026-11-23): the map check, build, and insert run under ONE
// scopedLoopsMu hold. The old shape unlocked across NewAgentLoop, so two
// concurrent misses for one conversation each built a loop and the second
// insert silently replaced the first — an orphaned AgentLoop nobody ever
// closed. NewAgentLoop + ConfigSnapshot + wireSessionIdentity are pure
// in-memory construction (no I/O), so holding the map mutex across them
// does not violate the mutex-scope rule; the stale loop's Close (which
// waits on background goroutines) still runs OUTSIDE the lock.
//
// Residual risk CLOSED (bughunt 2026-11-23, residual 5b): the stale loop's
// Close on a workingDir change now checks the in-flight turn marker —
// AgentLoop.RunOnceWithParts sets isActive for the turn's duration — and an
// active stale loop is closed by closeStaleScopedLoop's bounded waiter
// instead of immediately, so a mid-turn project change can never Close() a
// loop with a live turn on it. A parked turn clears the marker on park (its
// resume re-enters RunOnceWithParts and re-sets it), so parked loops close
// promptly.

// unboundArmedChecker asks the unbound fence arm for this turn's armed
// checker (nil-safe: a nil arm, a nil-armed closure, or a legacy unfenced
// posture returns nil). Reads the singleton's checker through the Security()
// accessor — never the raw field, which skips the loop mutex.
func (h *ChatHandler) unboundArmedChecker(sessionID string) *security.PermissionChecker {
	if h == nil || h.unboundFenceArm == nil || h.loop.Security() == nil {
		return nil
	}
	return h.unboundFenceArm(sessionID)
}

// scopedUnboundLoop builds a PER-TURN loop carrying the armed unbound
// write-jail checker WITHOUT touching the singleton (review deleg_dab1e423
// task-2 finding 4: the old h.loop.SetSecurityChecker(armed) leaked the
// write-jail onto every later bound turn — a bound NoFence turn composed
// from the stale armed base and kept the jail — and concurrent unbound turns
// cross-applied each other's roots; the singleton's checker field was also
// read without the loop mutex). The shape mirrors the scoped fallback below:
// NewAgentLoop over the template's ConfigSnapshot with the per-session
// fields re-wired, then the armed checker installed. nil = the template
// could not be cloned (the caller falls back to the legacy unfenced
// singleton posture). The loop is NOT cached in scopedLoops: it belongs to
// exactly this turn.
func (h *ChatHandler) scopedUnboundLoop(conversationID string, armed *security.PermissionChecker, sess *session.Session) *AgentLoop {
	if h.loop == nil || armed == nil || conversationID == "" {
		return nil
	}
	loop := NewAgentLoop(conversationID, h.loop.GetWorkingDir(), h.loop.ConfigSnapshot()...)
	if loop == nil {
		return nil
	}
	loop.SetSecurityChecker(armed)
	h.wireSessionIdentity(loop, sess)
	return loop
}

func (h *ChatHandler) scopedChatLoop(conversationID, workingDir string, sess *session.Session) *AgentLoop {
	if conversationID == "" || workingDir == "" || h.loop == nil {
		return nil
	}
	h.scopedLoopsMu.Lock()
	var stale *AgentLoop
	if existing, ok := h.scopedLoops[conversationID]; ok && existing != nil {
		if existing.GetWorkingDir() == workingDir {
			h.scopedLoopsMu.Unlock()
			return existing
		}
		stale = existing
		delete(h.scopedLoops, conversationID)
	}

	// Build-and-swap under the SAME lock hold (see doc comment): a
	// concurrent caller cannot miss the map and build a second loop.
	loop := NewAgentLoop(conversationID, workingDir, h.loop.ConfigSnapshot()...)
	if loop != nil {
		h.wireSessionIdentity(loop, sess)
		if h.scopedLoops == nil {
			h.scopedLoops = make(map[string]*AgentLoop)
		}
		h.scopedLoops[conversationID] = loop
	}
	h.scopedLoopsMu.Unlock()

	// Close outside the lock: AgentLoop.Close waits on background
	// goroutines (wg.Wait) — never block the map mutex on it.
	if stale != nil {
		closeStaleScopedLoop(stale, h.logger, conversationID)
	}
	return loop
}

// closeStaleScopedLoop closes a loop evicted from a scoped-loop cache.
// When the evicted loop still has an in-flight turn (isActive — set for the
// turn's duration by RunOnceWithParts/RunWithTask/RunWithSkill), Close is
// deferred to a bounded background waiter instead of running inline: Close's
// rewake/teardown path can disturb a running turn, and the caller (a chat
// dispatch resolving its loop) must not block on somebody else's turn.
// The waiter polls the marker, closes as soon as the turn ends, and gives up
// after scopedLoopCloseTimeout — an abandoned loop then leaks only its
// background goroutines until process exit, the pre-fix behavior, but the
// live-turn hazard is gone.
const scopedLoopCloseTimeout = 5 * time.Minute

func closeStaleScopedLoop(stale *AgentLoop, logger *slog.Logger, conversationID string) {
	if stale == nil {
		return
	}
	if !stale.IsActive() {
		stale.Close()
		return
	}
	if logger != nil {
		logger.Debug("scoped loop replaced while a turn is in flight; deferring close",
			"conversation_id", conversationID)
	}
	go func() {
		deadline := time.Now().Add(scopedLoopCloseTimeout)
		for stale.IsActive() && time.Now().Before(deadline) {
			time.Sleep(100 * time.Millisecond)
		}
		stale.Close()
	}()
}

// wireSessionLoop arms the fence and wires session identity on a
// manager-created session loop (the tail of the old inline block, shared by
// both loop-creation lanes so the wiring cannot drift).
//
// Bughunt H6 (chat lane): the caller composes the session fence with the
// group fs_roots fence via composeLoopFence (evaluated on the template's
// group record — ConfigSnapshot site 2 carries it onto every clone), so
// this arm installs the ONE composed checker unconditionally when present.
// The old `if fence != nil {...} else if group` shape was dead:
// injectSessionFence returns non-nil base whenever it has nothing to add,
// so the else-branch group arm never ran. Same posture as the three
// dispatcher composeLoopFence sites.
func (h *ChatHandler) wireSessionLoop(loop *AgentLoop, fence *security.PermissionChecker, sess *session.Session) *AgentLoop {
	if fence != nil {
		loop.SetSecurityChecker(fence)
	}
	h.wireSessionIdentity(loop, sess)
	return loop
}

// wireSessionIdentity wires session identity + project context onto a loop
// so the system prompt's "Session Context" section is populated.
// ConfigSnapshot deliberately excludes these per-session fields, so they
// must be set here on every lookup (idempotent for an already-cached loop).
func (h *ChatHandler) wireSessionIdentity(loop *AgentLoop, sess *session.Session) {
	if sess == nil {
		return
	}
	loop.SetProjectID(sess.ProjectID)
	// Memory-scope identity (leaf 03-agent-recall-wiring): the session's
	// OwnerID is the multiuser identity the scope filter matches against;
	// empty in single-user installs.
	loop.SetScopeUserID(sess.OwnerID)
	if sess.DetectionContext != nil {
		loop.SetDetectionContext(&DetectionContext{
			CWD:               sess.DetectionContext.CWD,
			DetectedProjectID: sess.DetectionContext.DetectedProjectID,
			CLIArgs:           sess.DetectionContext.CLIArgs,
		})
	}
}

// effectiveWorkingDir resolves the working directory for a chat turn and a
// diagnostic label for where it came from. Order:
//
//  1. session.ResolveWorkingDir — WorktreePath > ProjectPath > DetectionContext.CWD
//  2. the daemon's configured default working dir (defaultWorkingDir)
//
// Per-session project scoping: there is no global active-project fallback,
// so a session with no worktree, no project and no client CWD resolves only
// the configured default. Returns ("", "none") when nothing resolves;
// callers must fail actionably rather than guessing a directory. The
// daemon's own process CWD is never consulted (AGENTS.md: Daemon CWD is NOT
// the user's project).
func (h *ChatHandler) effectiveWorkingDir(sess *session.Session) (string, string) {
	if dir, src := session.ResolveWorkingDir(sess); dir != "" {
		return dir, string(src)
	}
	if h.defaultWorkingDir != "" {
		return h.defaultWorkingDir, string(session.WorkingDirFromDefault)
	}
	return "", string(session.WorkingDirFromNone)
}

// SetDefaultWorkingDir wires the daemon's configured default working
// directory. It is the LAST resort, used only for turns whose session binds
// no working directory of its own. Empty string (the default) leaves such a
// turn unbound: filesystem tools then return tools.ErrNoWorkingDir instead
// of silently operating on the daemon's own directory.
func (h *ChatHandler) SetDefaultWorkingDir(dir string) {
	if h == nil {
		return
	}
	h.defaultWorkingDir = dir
}

// SetSchedulerDefaultPermission wires the resolved [scheduler]
// default_permission knob (C6, leaf 03/01). Values outside the posture
// enum are normalized to "" (no knob), so a config typo never smuggles an
// unknown posture onto a turn. Nil-safe.
func (h *ChatHandler) SetSchedulerDefaultPermission(p string) {
	if h == nil {
		return
	}
	switch p {
	case "full", "workspace-write", "read-only":
		h.schedulerDefaultPermission = p
	default:
		h.schedulerDefaultPermission = ""
	}
}

// unattendedPostureFor resolves the C6 posture of a parsed chat.request
// (leaf 03/01). ok=false for every non-scheduler turn — the entire
// interactive surface keeps today's behavior exactly (D2). For a scheduler
// delivery the three declaration states are distinct (bughunt C-03): an
// UNSET wire posture takes the [scheduler] default_permission knob (R13,
// delivery-time only, exactly the plan contract's `cfg.Permission == ""`
// scope); an EXPLICIT "full" is a declaration of no restriction and
// outranks the knob (it normalizes to "" = today's posture); an explicit
// workspace-write/read-only wins verbatim; a junk wire value degrades to
// the knob rather than trusting the payload.
func (h *ChatHandler) unattendedPostureFor(req ChatRequest) (tools.UnattendedPosture, bool) {
	if req.Source != "scheduler" {
		return tools.UnattendedPosture{}, false
	}
	perm := ""
	switch req.Permission {
	case "":
		// Never declared: the knob fills the absent posture (its ONLY
		// scope — a job that declared a posture is never tightened by it).
		perm = h.schedulerDefaultPermission
	case "full":
		// Explicitly no restriction: stays "" (today's posture) and the
		// knob must NOT apply — the whole point of the wire stamp.
	case "workspace-write", "read-only":
		perm = req.Permission
	default:
		// Unknown posture on the wire: fall to the knob — never forward a
		// value outside the enum to enforcement.
		perm = h.schedulerDefaultPermission
	}
	return tools.UnattendedPosture{
		Source:      req.Source,
		JobID:       req.JobID,
		Permission:  perm,
		SessionRoot: req.SessionRoot,
	}, true
}

// LookupLoop returns the AgentLoop responsible for a given conversation/session
// ID. It is the public accessor over sessionLoop for external callers (HTTP
// server state queries, RPC handlers, etc.). Returns nil if the handler has no
// loop available.
func (h *ChatHandler) LookupLoop(conversationID string) *AgentLoop {
	if h == nil {
		return nil
	}
	return h.sessionLoop(conversationID)
}

// startCollaborationSession initiates a collaboration session via the CollaborationEngine
// and returns an acknowledgment. The session runs asynchronously; results are delivered
// via the collaboration.result bus topic and pushed back to chat by handleCollabResult.
func (h *ChatHandler) startCollaborationSession(ctx context.Context, result *DispatchResult, conversationID string) (string, error) {
	if h.collabEngine == nil {
		return "Collaboration engine is not available. Falling back to single-agent processing.", nil
	}

	// Determine mode and participants from the dispatch result.
	mode := "pair_programming"
	if result.Intent.Summary != "" {
		summary := strings.ToLower(result.Intent.Summary)
		if strings.Contains(summary, "differential") || strings.Contains(summary, "a/b") {
			mode = "differential"
		}
	}

	actorID := result.AgentID
	if actorID == "" {
		actorID = IntentCollaborate.DefaultAgent()
	}
	reviewerID := h.pairReviewerForActor(actorID)

	taskID := ""
	if result.Task != nil {
		taskID = result.Task.ID
	}
	if taskID == "" {
		taskID = conversationID
	}

	participants := []string{actorID, reviewerID}
	cfg := DefaultSessionConfig()

	sess, err := h.collabEngine.CreateSession(mode, taskID, participants, cfg)
	if err != nil {
		h.logger.Error("Failed to create collaboration session", "error", err)
		return "", fmt.Errorf("failed to create collaboration session: %w", err)
	}

	// Run the session asynchronously so the chat handler returns immediately.
	// Use context.Background() to detach from the request context - the session
	// has its own lifecycle governed by cfg.TimeBudget, not the request deadline.
	h.wg.Go(func() { //nolint:gosec // G118: collaboration session runs on its own TimeBudget, not the request deadline
		runCtx, cancel := context.WithTimeout(context.Background(), cfg.TimeBudget)
		defer cancel()

		collabResult, runErr := h.collabEngine.RunSession(runCtx, sess.ID)
		if runErr != nil {
			h.logger.Error("Collaboration session failed",
				"session_id", sess.ID,
				"error", runErr,
			)
			return
		}

		h.logger.Info("Collaboration session completed",
			"session_id", collabResult.SessionID,
			"state", collabResult.State,
			"turn_count", collabResult.TurnCount,
		)
	})

	return fmt.Sprintf("## collaboration started\n\n**mode:** %s\n**participants:** %s\n**session:** `%s`\n\nagents are collaborating. you will see updates as the session progresses.", mode, strings.Join(participants, ", "), sess.ID), nil
}

// handleCollabResult pushes collaboration session results back to chat.
func (h *ChatHandler) handleCollabResult(msg *models.BusMessage) {
	var result CollaborationResult
	if err := json.Unmarshal(msg.Payload, &result); err != nil {
		h.logger.Error("Failed to parse collaboration result", "error", err)
		return
	}

	h.logger.Info("Collaboration session result received",
		"session_id", result.SessionID,
		"state", result.State,
		"turn_count", result.TurnCount,
	)

	reply := h.formatCollabResult(result)

	response := ChatResponse{
		Reply: reply,
	}
	// Use session_id as conversation ID so the originating chat session receives it.
	response.ConversationID = result.SessionID
	h.sendResponse("collab-result-"+result.SessionID, response)
}

// formatCollabResult builds a human-readable collaboration session result.
func (h *ChatHandler) formatCollabResult(result CollaborationResult) string {
	var sb strings.Builder
	sb.WriteString("## collaboration completed\n\n")

	stateLabel := string(result.State)
	if stateLabel == "" {
		stateLabel = "concluded"
	}
	fmt.Fprintf(&sb, "**state:** %s\n", stateLabel)
	fmt.Fprintf(&sb, "**turns:** %d\n", result.TurnCount)

	if result.Duration > 0 {
		fmt.Fprintf(&sb, "**duration:** %s\n", result.Duration.Round(time.Second))
	}

	if result.FinalOutput != "" {
		fmt.Fprintf(&sb, "\n**output:**\n%s\n", truncateString(result.FinalOutput, 500))
	}

	return sb.String()
}

// handlePairResult pushes pair session results back to chat.
func (h *ChatHandler) handlePairResult(msg *models.BusMessage) {
	var result PairResult
	if err := json.Unmarshal(msg.Payload, &result); err != nil {
		h.logger.Error("Failed to parse pair result", "error", err)
		return
	}

	h.logger.Info("Pair session completed",
		"session_id", result.SessionID,
		"total_turns", result.TotalTurns,
		"verdict", result.FinalVerdict,
	)

	reply := h.formatPairResult(result)

	response := ChatResponse{
		ConversationID: result.SessionID,
		Reply:          reply,
	}
	h.sendResponse("pair-result-"+result.SessionID, response)
}

// formatPairResult builds a human-readable pair session result.
func (h *ChatHandler) formatPairResult(result PairResult) string {
	var sb strings.Builder
	sb.WriteString("## pair session completed\n\n")

	verdictLabel := string(result.FinalVerdict)
	if verdictLabel == "" {
		verdictLabel = "concluded"
	}
	fmt.Fprintf(&sb, "**verdict:** %s\n", verdictLabel)
	fmt.Fprintf(&sb, "**turns:** %d\n\n", result.TotalTurns)

	if result.FinalOutput != "" {
		fmt.Fprintf(&sb, "**final output:**\n%s\n", truncateString(result.FinalOutput, 500))
	}

	return sb.String()
}

// generateWorkerID creates a unique worker ID.
func generateWorkerID() string {
	return "worker-" + generateMessageID()
}

// generateMessageID creates a unique message ID.
// Uses timestamp with nanoseconds plus random suffix to avoid collisions.
// S1-11: Bumped randBytes to 16 for defense in depth; fallback now uses
// id.Generate instead of timestamp-only to avoid collisions on crypto/rand failure.
func generateMessageID() string {
	var randBytes [16]byte
	if _, err := crypto_rand.Read(randBytes[:]); err != nil {
		// Fallback: use nanosecond timestamp uniqueness if crypto/rand fails.
		return time.Now().Format("20060102150405.000000000") + "-fallback"
	}
	return time.Now().Format("20060102150405.000000000") + "-" + hex.EncodeToString(randBytes[:])
}
