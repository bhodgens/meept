package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/agent/turnjournal"
	"github.com/bhodgens/meept/internal/agents"
	authpkg "github.com/bhodgens/meept/internal/auth"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/comm/web"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/memory"
	"github.com/bhodgens/meept/internal/project"
	"github.com/bhodgens/meept/internal/queue"
	"github.com/bhodgens/meept/internal/scheduler"
	intsecurity "github.com/bhodgens/meept/internal/security"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/skills"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/internal/tools/builtin"
	"github.com/bhodgens/meept/internal/worker"
	"github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/models"
	"github.com/bhodgens/meept/pkg/security"
)

// persistenceStatus maps the DegradedPersistence flag to the status key
// value (HI-2): "degraded" when the session store is the in-memory
// fallback (sessions do not survive restart), "durable" for the normal
// SQLite-backed store.
func persistenceStatus(degraded bool) string {
	if degraded {
		return "degraded"
	}
	return "durable"
}

// StatusHandler handles status.request messages on the bus.
type StatusHandler struct {
	bus           *bus.MessageBus
	logger        *slog.Logger
	startTime     time.Time
	cancel        context.CancelFunc
	budgetTracker *llm.Budget
	// deterministicTools mirrors the [agent.tools].deterministic_tools
	// gate (OR'd with the MEEPT_DETERMINISTIC_TOOLS env override) so the
	// `status` payload can disclose cached-fetch mode to meept-bench.
	deterministicTools bool
	// degradedPersistence mirrors Components.DegradedPersistence (HI-2):
	// the bus status.response payload (what the RPC proxy's "status"
	// method returns) carries "persistence":"degraded" when the session
	// store fell back to in-memory after an explicit
	// daemon.allow_in_memory opt-in.
	degradedPersistence bool
}

// StatusHandlerOption is a functional option for configuring StatusHandler.
type StatusHandlerOption func(*StatusHandler)

// WithBudgetTracker sets the budget tracker for status reporting.
func WithBudgetTracker(budget *llm.Budget) StatusHandlerOption {
	return func(h *StatusHandler) {
		h.budgetTracker = budget
	}
}

// NewStatusHandler creates a new status handler.
func NewStatusHandler(msgBus *bus.MessageBus, logger *slog.Logger, opts ...StatusHandlerOption) *StatusHandler {
	h := &StatusHandler{
		bus:       msgBus,
		logger:    logger,
		startTime: time.Now(),
	}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

// Start begins listening for status requests.
func (h *StatusHandler) Start(ctx context.Context) error {
	ctx, h.cancel = context.WithCancel(ctx)
	sub := h.bus.Subscribe("status-handler", "status.request")

	go func() {
		for {
			select {
			case <-ctx.Done():
				h.bus.Unsubscribe(sub)
				return
			case msg, ok := <-sub.Channel:
				if !ok {
					return
				}
				h.handleStatusRequest(msg)
			}
		}
	}()

	return nil
}

// Stop stops the handler.
func (h *StatusHandler) Stop(ctx context.Context) error {
	if h.cancel != nil {
		h.cancel()
	}
	return nil
}

// handleStatusRequest responds to a status request.
func (h *StatusHandler) handleStatusRequest(msg *models.BusMessage) {
	uptime := time.Since(h.startTime).Seconds()

	response := map[string]any{
		KeyStatus:         StateRunning,
		"uptime_seconds":  uptime,
		"version":         "0.2.0-go",
		"bus_subscribers": len(h.bus.Stats()),
		// Deterministic (cached-fetch) tool mode, for meept-bench suite
		// preflight (phase-2-3 P2.3).
		"deterministic_tools": h.deterministicTools,
		// HI-2: durability state. Always explicit so a degraded boot
		// (in-memory session fallback via daemon.allow_in_memory) can
		// never be mistaken for a durable one by clients.
		"persistence": persistenceStatus(h.degradedPersistence),
	}

	// Include token usage from budget tracker if available
	if h.budgetTracker != nil {
		budgetStatus := h.budgetTracker.GetStatus()
		response["tokens_used"] = budgetStatus.HourlyUsed
		response["budget"] = map[string]any{
			"hourly_used":        budgetStatus.HourlyUsed,
			"hourly_limit":       budgetStatus.HourlyLimit,
			"hourly_remaining":   budgetStatus.HourlyRemaining,
			"daily_used":         budgetStatus.DailyUsed,
			"daily_limit":        budgetStatus.DailyLimit,
			"daily_remaining":    budgetStatus.DailyRemaining,
			"rpm_current":        budgetStatus.RPMCurrent,
			"rpm_limit":          budgetStatus.RPMLimit,
			"within_budget":      budgetStatus.WithinBudget,
			"within_cost_budget": budgetStatus.WithinCostBudget,
		}
	} else {
		response["tokens_used"] = 0
	}

	payload, _ := json.Marshal(response)

	respMsg := &models.BusMessage{
		ID:        id.Generate("status-resp-"),
		Type:      models.MessageTypeResponse,
		Topic:     "status.response",
		Source:    "status-handler",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
		ReplyTo:   msg.ID,
	}

	h.bus.Publish("status.response", respMsg)
}

// AgentJobProcessor processes jobs using the agent loop, with optional
// multi-agent dispatch via the agent registry.
type AgentJobProcessor struct {
	agentLoop    *agent.AgentLoop
	registry     *agent.AgentRegistry
	taskStore    *task.Store
	sessionStore session.Store
	logger       *slog.Logger
	// orchestrator (optional, via WithOrchestrator) is the per-phase
	// worktree consumption surface (phase-frontier-parallel Contract C):
	// resolveStepWorkingDirFor prefers orchestrator.PhaseWorktree over the
	// session precedence. Nil = phase worktrees never participate (all
	// pre-leaf-04 behavior).
	orchestrator *agent.Orchestrator
	// fenceFactory (issue #137, via WithSessionFenceFactory) mints the
	// per-session fence stage carrying the #138 path jail. The step-job
	// lane previously armed ONLY the additive group fence, so a task-
	// scoped step loop (the bench lane) wrote anywhere the daemon-wide
	// allowed_paths globs reached — a hallucinated $RIG/repo path sailed
	// through while the intended narrow jail is the per-task worktree.
	// Nil (default/tests) leaves the pre-#137 group-only posture byte-
	// identical.
	fenceFactory func(rootPath string, noFence bool, sessionID string) security.FenceStage
	// bus carries job-level quota surfacing (leaf 06): step jobs that fail
	// terminal on a provider quota block publish the EXISTING agent.quota_wait
	// event so the user hears the real cause. Nil (the default for processors
	// built without WithBus) keeps publishing silent.
	bus *bus.MessageBus
	// toolEvidence captures TOOL-issued evidence from tool.execution.complete
	// bus events, keyed by conversation ID (claim-vs-evidence validation,
	// e2e run 7 rkl3Th): the step-job result can then carry a tool_evidence
	// envelope the tactical validation gate can ACTUALLY check against the
	// filesystem -- the model's narrated report was never evidence.
	toolEvidence *toolEvidenceCollector
	// evidenceSub is the tool.execution.complete subscription opened by
	// WithBus; kept on the processor so the subscription goroutine has a
	// stable owner. Nil when no bus was provided.
	evidenceSub *bus.Subscriber
	// turnContextObserver, when non-nil, is called with the EXACT context the
	// queued job's turn is about to run under, immediately before the RunOnce
	// call. Tests only; production never sets it. It exists because the
	// autonomous-marker wiring (stepJobTurnContext -> Process -> RunOnce) was
	// otherwise only pinned by a test that calls stepJobTurnContext in
	// isolation: dropping the assignment anywhere between the marker and the
	// loop left every test green. With this seam a pin sees what the loop
	// actually receives (F14 follow-up).
	turnContextObserver func(ctx context.Context)
	// turnJournal, when non-nil, journals every step-job turn's
	// boundaries into turnjournal.db (turn-journal tree leaf 02, master
	// contracts C2/C4): run_started before the turn, step_started /
	// step_completed around it, run_closed at the terminal state; and
	// restores a journaled completed step's result without re-invoking
	// the LLM (skip seam). Nil (flag off, store failed to open, or a
	// non-step-job lane) keeps the legacy path byte-identical. All calls
	// are best-effort: the writer never fails the turn.
	turnJournal *agent.TurnJournalHooks
}

// NewAgentJobProcessor creates a new agent job processor.
func NewAgentJobProcessor(agentLoop *agent.AgentLoop, logger *slog.Logger) *AgentJobProcessor {
	return &AgentJobProcessor{
		agentLoop: agentLoop,
		logger:    logger,
	}
}

// WithRegistry sets the agent registry for multi-agent job dispatch.
func (p *AgentJobProcessor) WithRegistry(registry *agent.AgentRegistry) *AgentJobProcessor {
	p.registry = registry
	return p
}

// WithSessionStore sets the session store used to resolve step-job working
// directories from session project bindings.
func (p *AgentJobProcessor) WithSessionStore(ss session.Store) *AgentJobProcessor {
	p.sessionStore = ss
	return p
}

// WithTaskStore sets the task store used to look up a step job's linked
// sessions when resolving the working directory.
func (p *AgentJobProcessor) WithTaskStore(ts *task.Store) *AgentJobProcessor {
	p.taskStore = ts
	return p
}

// WithSessionFenceFactory wires the #137 step-job fence arm (issue #137):
// the same mint the ChatHandler/Dispatcher sites receive (the daemon
// routes it through agent.NewSessionFenceStage so the #138 jail engages).
// Nil keeps the group-only posture.
func (p *AgentJobProcessor) WithSessionFenceFactory(f func(rootPath string, noFence bool, sessionID string) security.FenceStage) *AgentJobProcessor {
	p.fenceFactory = f
	return p
}

// WithBus sets the message bus used for job-level quota surfacing (leaf 06):
// a step job failing terminal on a provider quota block publishes the
// EXISTING agent.quota_wait event. Nil bus (the default) keeps the event
// silent -- processors built without a bus must stay fully functional.
func (p *AgentJobProcessor) WithBus(b *bus.MessageBus) *AgentJobProcessor {
	p.bus = b
	// Claim-vs-evidence validation (run 7): subscribe to the executor's
	// tool-completion events and collect tool-issued Evidence per
	// conversation. The collector drains per step job in Process.
	if p.toolEvidence == nil {
		p.toolEvidence = newToolEvidenceCollector()
	}
	if p.evidenceSub == nil {
		sub := b.Subscribe("agent-job-processor-evidence", "tool.execution.complete")
		p.evidenceSub = sub
		p.toolEvidence.wg.Add(1)
		p.toolEvidence.wg.Go(func() {
			for msg := range sub.Channel {
				p.toolEvidence.absorb(msg.Payload)
			}
		})
	}
	return p
}

// evidenceSub is the tool.execution.complete subscription opened by
// WithBus; kept on the processor for unsubscribe symmetry.
// (Declared separately so the zero-value processor stays usable without
// a bus -- every use is nil-guarded.)

// toolEvidenceCollector accumulates tool-issued evidence payloads per
// conversation ID. absorb() is best-effort: malformed payloads are
// dropped, never fatal. Drained by the daemon job processor at step-job
// completion time. Not safe for concurrent drain -- Process calls drain
// on its own worker goroutine while absorb() runs on the subscription
// goroutine, so a mutex guards the map.
type toolEvidenceCollector struct {
	invocations map[string]map[string]toolInvocation
	mu          sync.Mutex
	byConv      map[string][]map[string]any
	// toolCalls is the ordered per-conversation IC1 tool-call ledger,
	// fed from the same tool.execution.complete subscription as the
	// evidence/invocation maps and drained into the step-job result.
	toolCalls map[string][]stepToolCallRecord
	// lastRecord is the absorb time of the most recent ledger record per
	// conversation; the DM-12 settle barrier (settleToolCalls) polls it to
	// tell whether the async subscriber is still delivering for the job.
	// Cleared alongside toolCalls on drain/discard so it never outlives the
	// ledger entry it tracks.
	lastRecord map[string]time.Time
	wg         sync.WaitGroup
}

func newToolEvidenceCollector() *toolEvidenceCollector {
	return &toolEvidenceCollector{
		byConv:     make(map[string][]map[string]any),
		toolCalls:  make(map[string][]stepToolCallRecord),
		lastRecord: make(map[string]time.Time),
	}
}

// absorb parses one tool.execution.complete payload and files any
// evidence entries under the payload's conversation_id.
func (c *toolEvidenceCollector) absorb(payload json.RawMessage) {
	var invocation toolInvocation
	if err := json.Unmarshal(payload, &invocation); err == nil {
		c.recordInvocation(invocation)
	}
	var ev struct {
		ConversationID string            `json:"conversation_id"`
		ToolName       string            `json:"tool_name"`
		Success        bool              `json:"success"`
		ArgsSummary    string            `json:"args_summary"`
		ResultSize     int               `json:"result_size"`
		DurationMS     int64             `json:"duration_ms"`
		Error          string            `json:"error"`
		Timestamp      string            `json:"timestamp"`
		Evidence       []models.Evidence `json:"evidence"`
		// Cached is set by the executor on BOTH result-cache hits and
		// idempotent replays (replayedExecutionResult sets Cached=true).
		// Either way the tool did NOT execute this turn, so the record is
		// skipped (UAC DM-7: unmarked zero-duration duplicate rows).
		Cached bool `json:"cached"`
	}
	if err := json.Unmarshal(payload, &ev); err != nil {
		return
	}
	if ev.ConversationID == "" {
		return
	}
	// IC1: every well-formed completion (success or failure) contributes
	// one ordered tool-call record to the conversation's ledger, EXCEPT
	// cached hits and idempotent replays (ev.Cached): those returned a
	// recorded result without executing, so a ledger row would be an
	// unmarked zero-duration duplicate of the original call (UAC DM-7).
	if ev.ToolName != "" && !ev.Cached {
		c.recordToolCall(ev.ConversationID, stepToolCallRecord{
			Tool:        ev.ToolName,
			ArgsSummary: ev.ArgsSummary,
			ResultSize:  ev.ResultSize,
			DurationMS:  ev.DurationMS,
			Error:       ev.Error,
			Timestamp:   ev.Timestamp,
		})
	}
	if !ev.Success {
		return
	}
	if len(ev.Evidence) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range ev.Evidence {
		c.byConv[ev.ConversationID] = append(c.byConv[ev.ConversationID], map[string]any{
			"type":    string(e.Type),
			"subject": e.Subject,
			"value":   e.Value,
			"source":  e.Source,
			"tool":    ev.ToolName,
		})
	}
}

// drain takes (and clears) the evidence collected for one conversation.
func (c *toolEvidenceCollector) drain(conversationID string) []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	got := c.byConv[conversationID]
	delete(c.byConv, conversationID)
	return got
}

// WithOrchestrator sets the orchestrator reference used for per-phase
// worktree consumption (phase-frontier-parallel Contract C). Nil-guarded:
// a nil orchestrator leaves resolution entirely on the session precedence.
func (p *AgentJobProcessor) WithOrchestrator(o *agent.Orchestrator) *AgentJobProcessor {
	if o != nil {
		p.orchestrator = o
	}
	return p
}

// WithTurnJournal installs the turn-journal hooks (turn-journal tree
// leaf 02, master C6). Nil hooks (flag off / store failed to open)
// keeps the legacy path byte-identical: every call site nil-checks.
func (p *AgentJobProcessor) WithTurnJournal(hooks *agent.TurnJournalHooks) *AgentJobProcessor {
	if hooks != nil {
		p.turnJournal = hooks
	}
	return p
}

// restoreJournaledStep implements the skip seam (master C4): when the
// journal already holds a step_completed row for (taskID, stepID), the
// recorded result envelope is returned WITHOUT re-invoking the LLM
// (research F3/D2 -- a journaled result is reused, never re-executed),
// and the empty-response parked-turn probe still runs so a park
// recorded before the crash keeps routing through the provider-wait
// requeue. Best-effort: a journal read failure logs and reports
// ok=false -- the step then executes normally (fail-open toward doing
// the work; the queue's own dedup stays authoritative per research F4).
func (p *AgentJobProcessor) restoreJournaledStep(ctx context.Context, job *queue.Job, taskID, stepID, conversationID string) (any, bool) {
	skip, _, err := p.turnJournal.PlanResume(ctx, taskID, []turnjournal.StepRef{{StepID: stepID, StepIndex: 0}})
	if err != nil {
		p.logger.Warn("turn journal: resume plan read failed; executing step normally",
			"task_id", taskID,
			"step_id", stepID,
			"error", err,
		)
		return nil, false
	}
	payload, ok := skip[stepID]
	if !ok {
		return nil, false
	}
	p.logger.Info("turn journal: restoring journaled step result without LLM re-invocation",
		"job_id", job.ID,
		"task_id", taskID,
		"step_id", stepID,
	)
	// The parked-turn sentinel check rides along: if the loop is STILL
	// parked from an earlier attempt on this conversation, prefer the
	// provider-wait requeue over reporting a restored result.
	if agentLoop := p.agentLoop; agentLoop != nil && agentLoop.GetState() == agent.StateQuotaWait {
		if parkedErr := p.parkedTurnQuotaError(agentLoop, job); parkedErr != nil {
			return parkedErr, true
		}
	}
	var envelope map[string]any
	if err := json.Unmarshal(payload, &envelope); err != nil || envelope == nil {
		// An unparseable blob cannot safely stand in for a step result:
		// log and re-execute (fail-open), never fabricate.
		p.logger.Warn("turn journal: recorded step result unparseable; re-executing step",
			"task_id", taskID,
			"step_id", stepID,
			"error", err,
		)
		return nil, false
	}
	return envelope, true
}

// resolveStepWorkingDirFor resolves the working directory for a step job,
// preferring the step's provisioned per-phase worktree (Contract C) over
// the session precedence chain. stepID (may be "") selects the phase via
// the step record; when no phase worktree applies -- no step/phase, serial
// mode, provisioner never cached a path -- resolution falls back to
// resolveStepWorkingDir, extended with the payload's SessionID hint
// (finding: the dispatch step lane never injected the session working dir
// into the tool context because LinkedSessions held a conversation id the
// store could not always resolve; the payload now carries the origin
// session explicitly, mirroring the inline chat lane's injection).
//
// Mutex scope: PhaseWorktree reads a sync.Map (lock-free); the store read
// happens WITHOUT holding any lock, matching mutexio constraints.
func (p *AgentJobProcessor) resolveStepWorkingDirFor(job *queue.Job, stepID, sessionID string) string {
	if p.orchestrator != nil && stepID != "" && p.taskStore != nil {
		if step, err := p.taskStore.StepStore().GetByID(stepID); err == nil && step != nil && step.Phase != "" {
			if wt := p.orchestrator.PhaseWorktree(job.TaskID, step.Phase); wt != "" {
				return wt
			}
		}
	}
	if wd := p.resolveStepWorkingDir(job); wd != "" {
		return wd
	}
	// Payload-hinted origin session: the step job payload carries the
	// session provenance (audit R4) resolved at schedule time. Look it up
	// by primary ID and conversation ID (LinkedSessions may hold either
	// form -- same dual lookup as resolveStepWorkingDir's link chain).
	// Thread-scoped hints ("conv-...-thread-<topic>-<n>", the thread
	// router's live output shape) unwrap back to the owning session the
	// same way the LinkedSessions chain does (usability 02-routing/04
	// T3, R4/A4 -- the payload-hint path used to miss them).
	if sessionID != "" && p.sessionStore != nil {
		if sess := session.ResolveThreadConversationID(sessionID,
			p.sessionStore.GetByConversationID, p.sessionStore.Get); sess != nil {
			if wd, _ := session.ResolveWorkingDir(sess); wd != "" {
				return wd
			}
		}
	}
	return ""
}

// resolveStepWorkingDir finds the working directory for a step job:
//
//  1. task -> LinkedSessions -> session.WorktreePath
//  2. task -> LinkedSessions -> session.ProjectPath
//  3. task -> LinkedSessions -> session CWD (DetectionContext.CWD,
//     recorded from `meept chat --cwd`)
//  4. fallback: session whose ConversationID or ID equals the task's
//     linked session id, using the same WorktreePath > ProjectPath > CWD
//     order
//
// The daemon's own working directory is never consulted (AGENTS.md:
// os.Getwd() is not a sanctioned fallback in daemon code). Returns ""
// when nothing resolvable; callers fall back to the loop default.
func (p *AgentJobProcessor) resolveStepWorkingDir(job *queue.Job) string {
	if p.sessionStore == nil || job.TaskID == "" {
		return ""
	}

	var projectPath string
	var cwdPath string
	if p.taskStore != nil {
		if t, err := p.taskStore.GetByID(job.TaskID); err == nil && t != nil {
			for _, sessID := range t.LinkedSessions {
				// LinkedSessions store conversation IDs (conv-…), not primary
				// session IDs (session-…) -- tasks are linked from the chat
				// path, which keys on conversation. Try both lookups
				// (meept-bench: project.set bound the worktree to the
				// session, but Get() missed it and step jobs ran in the
				// daemon's cwd). ResolveThreadConversationID additionally
				// unwraps thread-scoped conv ids ("conv-…-thread-…") back to
				// the owning session: the thread router used to hand those
				// to task links, and a plain dual lookup missed them
				// (task-state-04 e2e).
				sess := session.ResolveThreadConversationID(sessID,
					p.sessionStore.GetByConversationID, p.sessionStore.Get)
				if sess == nil {
					continue
				}
				if sess.WorktreePath != "" {
					return sess.WorktreePath
				}
				if sess.ProjectPath != "" && projectPath == "" {
					projectPath = sess.ProjectPath
				}
				if sess.DetectionContext != nil && sess.DetectionContext.CWD != "" && cwdPath == "" {
					cwdPath = sess.DetectionContext.CWD
				}
			}
		}
	}
	if projectPath != "" {
		return projectPath
	}
	if cwdPath != "" {
		return cwdPath
	}

	// Fallback: job.TaskID doubling as a session/conversation key.
	for _, key := range []string{job.TaskID} {
		if sess := p.sessionStore.GetByConversationID(key); sess != nil {
			if sess.WorktreePath != "" {
				return sess.WorktreePath
			}
			if sess.ProjectPath != "" {
				return sess.ProjectPath
			}
			if sess.DetectionContext != nil {
				return sess.DetectionContext.CWD
			}
			return ""
		}
		if sess := p.sessionStore.Get(key); sess != nil {
			if sess.WorktreePath != "" {
				return sess.WorktreePath
			}
			if sess.ProjectPath != "" {
				return sess.ProjectPath
			}
			if sess.DetectionContext != nil {
				return sess.DetectionContext.CWD
			}
			return ""
		}
	}
	return ""
}

// stepJobTurnContext returns the execution context for a queued job's turn.
//
// Step jobs run headless -- no human sees their intermediate state and no later
// interactive turn belongs to the task -- so their turn carries the AUTONOMOUS
// marker and staging tools (file_write, file_edit) write directly instead of
// staging a pending change that would silently expire unaccepted (e2e run 8,
// 2026-09-11).
//
// The marker goes on the JOB'S CONTEXT, never on the loop. The loop selection
// in Process can hand us the process-wide interactive loop that ChatHandler
// serves (agent id absent from the registry, or step job without an agent id),
// and the old `agentLoop.SetAutonomous(true)` was a one-way latch: after a
// single step job every later interactive chat turn wrote files directly,
// bypassing the pending-change preview/accept workflow (audit 2026-09-12,
// F14). Nothing on the loop is mutated, so no cleanup can be missed.
func stepJobTurnContext(ctx context.Context, isStepJob bool) context.Context {
	if !isStepJob {
		return ctx
	}
	return tools.ContextWithAutonomous(ctx)
}

// stepJobTraceContext stamps the STEP-SCOPED trace id onto a step job's turn
// context -- leaf 02 of model-rating-metrics-plan (contract C3, the stamping
// half of the serving-model join). The trace is exactly "stp-"+stepID: the
// loop's existing seam (internal/agent/loop.go, TraceIDFromContext ->
// llm.WithTraceID) threads it onto every implementer LLM call, and
// ReviewManager.enrichedReviewPayload joins the blame rule
// (metrics.Store.ResolveReviewedModel) against the same id.
//
// Request-scoped like its sibling above: the value lives on the JOB'S
// CONTEXT (agent.WithTraceContext, the same channel the turn mint seam in
// handler.go uses), never on the loop -- the loop object is shared by
// concurrent turns and jobs. An empty step id returns ctx unchanged (the
// tracectx guard: no scope = no sentinel value), mirroring the
// pre-leaf posture for non-step jobs and payload-less dispatches.
func stepJobTraceContext(ctx context.Context, stepID string) context.Context {
	if stepID == "" {
		return ctx
	}
	return agent.WithTraceContext(ctx, "stp-"+stepID)
}

// persistFailedStepToolCalls drains the step conversation's IC1 tool-call
// ledger on a failed-attempt return (UAC DM-6) and writes it onto the step
// row directly: a step whose job failed after running tools used to show an
// empty ledger because the success-path drain never ran. Drain-then-persist
// keeps DM-4 semantics: the records belong to THIS failed attempt (cleared
// from the collector), and the next attempt's start-discard is then a no-op
// because the deterministic step conversation id is reused. Best-effort: a
// persist failure logs a Warn and never changes the job's error. Every
// pointer is nil-guarded (tests build a processor without a store/bus).
func (p *AgentJobProcessor) persistFailedStepToolCalls(stepID, conversationID string) {
	if p.toolEvidence == nil || conversationID == "" {
		return
	}
	// Drain even when there is nowhere to persist: leaving the records in the
	// collector would leak them into the retry's ledger (DM-4).
	records := p.toolEvidence.drainToolCalls(conversationID)
	if len(records) == 0 || stepID == "" || p.taskStore == nil {
		return
	}
	stepStore := p.taskStore.StepStore()
	if stepStore == nil {
		return
	}
	calls := make([]task.StepToolCall, 0, len(records))
	for _, r := range records {
		calls = append(calls, task.StepToolCall{
			Tool:        r.Tool,
			ArgsSummary: r.ArgsSummary,
			ResultSize:  r.ResultSize,
			DurationMS:  r.DurationMS,
			Error:       r.Error,
			Timestamp:   r.Timestamp,
		})
	}
	if err := stepStore.SetToolCalls(stepID, calls); err != nil {
		if p.logger != nil {
			p.logger.Warn("Failed to persist failed-attempt step tool calls",
				"step_id", stepID,
				"call_count", len(calls),
				"error", err,
			)
		}
	}
}

// stepJobTokenUsage projects the executing loop's accumulated turn usage
// into the C-D2 structured token_usage envelope object
// {input_tokens,output_tokens,cached_tokens,reasoning_tokens,cost_usd}
// (the exact shape agent.stepEnvelopeTokenUsage decodes and
// task.TokenUsage marshals). The per-field breakdown comes from
// LastTurnUsage (issue #492: prompt/completion/cached/reasoning sums over
// every response in the turn) and the dollar cost from LastTurnCostUSD.
// When the provider reported only a total (PromptTokens+CompletionTokens
// == 0) but LastTurnTokens > 0, the legacy fallback carries the total as
// input_tokens so task.TokenUsage.Total() (input+output) stays equal to
// the true turn total persisted into task_steps.token_usage /
// tasks.token_usage. ok=false when the turn reported no usage at all: the
// envelope then omits token_usage entirely (legacy behavior — the tactical
// completion path falls back to the step's own llm_calls ledger rows).
func stepJobTokenUsage(loop *agent.AgentLoop) (map[string]any, bool) {
	if loop == nil {
		return nil, false
	}
	tokens := loop.LastTurnTokens()
	costUSD := loop.LastTurnCostUSD()
	usage := loop.LastTurnUsage()
	inputTokens := usage.PromptTokens
	outputTokens := usage.CompletionTokens
	cachedTokens := usage.CachedTokens
	reasoningTokens := usage.ReasoningTokens
	if inputTokens+outputTokens == 0 && tokens > 0 {
		// Legacy producers/turns carrying only TotalTokens: keep the
		// total-as-input_tokens projection so Total() is exact.
		inputTokens = tokens
		outputTokens = 0
	}
	if inputTokens+outputTokens == 0 && cachedTokens == 0 && reasoningTokens == 0 && costUSD <= 0 {
		return nil, false
	}
	return map[string]any{
		"input_tokens":     inputTokens,
		"output_tokens":    outputTokens,
		"cached_tokens":    cachedTokens,
		"reasoning_tokens": reasoningTokens,
		"cost_usd":         costUSD,
	}, true
}

// Process executes a job using the appropriate agent loop.
// If the job has an AgentID and a registry is configured, it dispatches to
// the agent-specific loop. Otherwise it falls back to the main loop.
func (p *AgentJobProcessor) Process(ctx context.Context, job *queue.Job) (any, error) {
	// Try step-based payload first (from orchestrator)
	var stepPayload struct {
		StepID             string   `json:"step_id"`
		TaskID             string   `json:"task_id"`
		Description        string   `json:"description"`
		ToolHint           string   `json:"tool_hint,omitempty"`
		MemoryRefs         []string `json:"memory_refs,omitempty"`
		AccumulatedContext string   `json:"accumulated_context,omitempty"`
		SessionID          string   `json:"session_id,omitempty"`
	}

	// Try legacy payload format
	var legacyPayload struct {
		Prompt    string `json:"prompt"`
		SessionID string `json:"session_id,omitempty"`
	}

	isStepJob := false
	if err := json.Unmarshal(job.Payload, &stepPayload); err == nil && stepPayload.StepID != "" {
		isStepJob = true
	}

	if !isStepJob {
		if err := json.Unmarshal(job.Payload, &legacyPayload); err != nil {
			return nil, fmt.Errorf("failed to parse job payload: %w", err)
		}
	}

	// Determine which agent loop to use. Use GetForTask so two concurrent
	// task-scoped jobs for the same agent get distinct loops with isolated
	// conversation state. Empty taskID defaults to "_default" inside GetForTask,
	// preserving the previous single-loop behavior for non-task jobs.
	var agentLoop *agent.AgentLoop
	fallbackLoop := false // GetForTask unavailable: the shared-loop fallback
	if job.AgentID != "" && p.registry != nil {
		loop, err := p.registry.GetForTask(job.AgentID, job.TaskID)
		if err != nil {
			p.logger.Warn("Agent not found, falling back to main loop",
				"agent_id", job.AgentID,
				"task_id", job.TaskID,
				"job_id", job.ID,
				"error", err,
			)
			agentLoop = p.agentLoop
			fallbackLoop = true
		} else {
			// Resolve the working directory from the task's linked session's
			// project binding (set via project.set). Without this, step-job
			// loops run in the daemon's default cwd instead of the caller's
			// project -- found by meept-bench: file writes landed outside the
			// benchmark worktree. Per-phase worktrees (phase-frontier-parallel
			// Contract C) take precedence over the session chain when the
			// orchestrator provisioned one for this step's phase.
			if wd := p.resolveStepWorkingDirFor(job, stepPayload.StepID, stepPayload.SessionID); wd != "" {
				loop.SetWorkingDir(wd)
				// Memory-scope identity (leaf 03-agent-recall-wiring): the
				// step job's origin session binds the loop's project +
				// multiuser identity the memory tools stamp/filter with —
				// task-scoped loops would otherwise stay scope-blind while
				// session loops are filtered (three-site rule).
				// (#137: hoisted out of the inner block — the fence arm
				// below reads the session's per-session --nofence flag.)
				var sess *session.Session
				if p.sessionStore != nil && stepPayload.SessionID != "" {
					sess = p.sessionStore.Get(stepPayload.SessionID)
					if sess == nil {
						sess = p.sessionStore.GetByConversationID(stepPayload.SessionID)
					}
					if sess != nil {
						loop.SetProjectID(sess.ProjectID)
						loop.SetScopeUserID(sess.OwnerID)
					}
				}
				// Session path jail (issue #137) + group fence roots
				// (agent-groups leaf 04 F6): the step-job lane is the
				// bench/step lane the #137 transcripts ran on, and it
				// previously armed ONLY the additive group fence, so a
				// hallucinated path inside the daemon-wide allowed_paths
				// glob (e.g. $RIG/repo instead of the per-task worktree)
				// was written silently. ComposeSessionFence arms the
				// #138 jail rooted at the resolved per-task worktree
				// (in-jail short-circuits, out-of-jail refused even when
				// the glob admits) AND keeps the group fs_roots additive
				// (D1). nil factory (tests, fence disabled) falls back to
				// the exact pre-#137 group-only posture.
				var stepNoFence bool
				if sess != nil {
					stepNoFence = sess.NoFence
				}
				// #137 follow-on: the mint keys the per-session scratch
				// root on the resolved session's PRIMARY id (falls back
				// to the payload hint when no row resolved — an odd/empty
				// id arms nothing, worktree-only posture).
				stepFenceSessionID := stepPayload.SessionID
				if sess != nil {
					stepFenceSessionID = sess.ID
				}
				gf := agent.ComposeSessionFence(loop.Security(), p.fenceFactory, wd, stepNoFence, stepFenceSessionID, loop.GroupResolution())
				if gf == nil {
					gf = agent.InjectGroupFence(loop.Security(), loop.GroupResolution())
				}
				if gf != nil && gf != loop.Security() {
					loop.SetSecurityChecker(gf)
				}
				p.logger.Info("Step job working dir resolved",
					"job_id", job.ID,
					"task_id", job.TaskID,
					"working_dir", wd,
					"phase_worktree", wd != p.resolveStepWorkingDir(job),
				)
			}
			agentLoop = loop
		}
	} else {
		agentLoop = p.agentLoop
		fallbackLoop = true
	}

	if agentLoop == nil {
		return nil, fmt.Errorf("no agent loop available")
	}

	// Step-job dir binding on the shared-loop fallback (usability
	// remediation 02-routing/04 T3, R5/A3/A4): dir injection used to live
	// ONLY inside the GetForTask success branch, so a fallback step job
	// ran in whatever dir the process-wide interactive loop happened to
	// carry -- the daemon CWD in production -- writing artifacts outside
	// the user's project. Three rules, all BEFORE the loop boundary:
	//  1. the resolved session dir rides the turn context
	//     (tools.ContextWithWorkingDir);
	//  2. the turn runs on a per-job scoped loop cloned from the shared
	//     loop, because executeToolCalls re-injects the LOOP's own dir
	//     into every tool context -- a ctx-only bind would be overwritten
	//     at the tool boundary; the shared loop is never mutated;
	//  3. when the job carries session provenance but NOTHING resolves a
	//     dir, refuse with the actionable ErrNoWorkingDir sentinel
	//     instead of silently running unbound.
	if isStepJob && fallbackLoop {
		if wd := p.resolveStepWorkingDirFor(job, stepPayload.StepID, stepPayload.SessionID); wd != "" {
			ctx = tools.ContextWithWorkingDir(ctx, wd)
			stepConvID := fmt.Sprintf("step-%s-%s", stepPayload.TaskID, stepPayload.StepID)
			if scoped := agent.NewAgentLoop(stepConvID, wd, agentLoop.ConfigSnapshot()...); scoped != nil {
				if p.sessionStore != nil && stepPayload.SessionID != "" {
					sess := session.ResolveThreadConversationID(stepPayload.SessionID,
						p.sessionStore.GetByConversationID, p.sessionStore.Get)
					if sess != nil {
						scoped.SetProjectID(sess.ProjectID)
						scoped.SetScopeUserID(sess.OwnerID)
					}
					// Issue #137: the fallback scoped loop carries the
					// same per-task worktree jail as the GetForTask
					// branch — it runs the step's tools, so it must be
					// fenced to the same root.
					var noFence bool
					if sess != nil {
						noFence = sess.NoFence
					}
					// #137 follow-on: same scratch-keying rule as the
					// GetForTask branch (primary id when resolved).
					fenceSessionID := stepPayload.SessionID
					if sess != nil {
						fenceSessionID = sess.ID
					}
					if gf := agent.ComposeSessionFence(scoped.Security(), p.fenceFactory, wd, noFence, fenceSessionID, scoped.GroupResolution()); gf != nil && gf != scoped.Security() {
						scoped.SetSecurityChecker(gf)
					}
				}
				defer scoped.Close()
				p.logger.Info("Step job fallback bound to session dir",
					"job_id", job.ID,
					"task_id", job.TaskID,
					"working_dir", wd,
				)
				agentLoop = scoped
			}
		} else if stepPayload.SessionID != "" {
			return nil, fmt.Errorf("step job %s (task %s, session hint %s) has no resolvable working directory: %w (bind a project to this session with project.set, or re-dispatch from the project directory)",
				job.ID, stepPayload.TaskID, stepPayload.SessionID, tools.ErrNoWorkingDir)
		}
	}

	// Autonomous marker for step jobs (e2e run 8, 2026-09-11): a step job
	// runs headless -- no human sees its intermediate state and no later
	// interactive turn belongs to this task -- so the preview/accept
	// workflow can never complete. Mark the JOB's turn context autonomous so
	// staging tools (file_write, file_edit) write directly instead of
	// staging a pending change that silently expires unaccepted (run 8: the
	// write staged, the step reported success with fabricated file evidence,
	// and the artifact never existed).
	//
	// The marker MUST NOT be applied to the loop: `agentLoop` above can be
	// p.agentLoop -- the same pointer ChatHandler serves interactive turns on
	// -- and a loop-level latch stayed set forever, silently disabling the
	// pending-change preview for every later chat turn (audit 2026-09-12,
	// F14). Context scope is per-turn and cannot leak.
	ctx = stepJobTurnContext(ctx, isStepJob)

	// Step-scoped trace (leaf 02, model-rating-metrics-plan C3): stamp
	// "stp-"+stepID on the JOB'S ctx so the loop's seam threads it onto
	// every implementer LLM call (llm.WithTraceID -> llm_calls.trace_id)
	// and the review emitter's blame join resolves the serving model from
	// the same id. Empty step id leaves the ctx unchanged. MUST sit before
	// the RunOnce below and beside (not inside) stepJobTurnContext: the
	// judge lane (ReviewStep) never receives this ctx, so its calls stay
	// structurally excluded from the blame join by agent_id + trace.
	ctx = stepJobTraceContext(ctx, stepPayload.StepID)

	// Build prompt and conversation ID with context
	var prompt, conversationID string
	if isStepJob {
		// Build context section from step's MemoryRefs and AccumulatedContext
		var contextSection string
		if len(stepPayload.MemoryRefs) > 0 || stepPayload.AccumulatedContext != "" {
			var sb strings.Builder
			sb.WriteString("## Context for this Step\n\n")
			if len(stepPayload.MemoryRefs) > 0 {
				sb.WriteString("**Available Memories:**\n")
				for i, ref := range stepPayload.MemoryRefs {
					fmt.Fprintf(&sb, "%d. Memory: `%s`\n", i+1, ref)
				}
				sb.WriteString("\n")
			}
			if stepPayload.AccumulatedContext != "" {
				sb.WriteString("**Results from Prior Steps:**\n\n")
				sb.WriteString(stepPayload.AccumulatedContext)
				sb.WriteString("\n\n")
			}
			contextSection = sb.String()
		}

		// Prepend context to the step description
		if contextSection != "" {
			prompt = contextSection + "\n## Your Task\n\n" + stepPayload.Description
		} else {
			prompt = stepPayload.Description
		}

		conversationID = fmt.Sprintf("step-%s-%s", stepPayload.TaskID, stepPayload.StepID)
		p.logger.Info("Processing step job",
			"job_id", job.ID,
			"step_id", stepPayload.StepID,
			"task_id", stepPayload.TaskID,
			"agent_id", job.AgentID,
			"memory_refs", len(stepPayload.MemoryRefs),
			"has_context", stepPayload.AccumulatedContext != "",
		)
	} else {
		prompt = legacyPayload.Prompt
		if prompt == "" {
			return nil, fmt.Errorf("job payload missing prompt")
		}
		conversationID = legacyPayload.SessionID
		if conversationID == "" {
			conversationID = job.ID
		}
		p.logger.Info("Processing job",
			"job_id", job.ID,
			"prompt_len", len(prompt),
			"agent_id", job.AgentID,
		)
	}

	// DM-4 (UAC 2026-12-27): the step conversation id is deterministic
	// ("step-<taskID>-<stepID>") and reused across retries/requeues of the
	// same step. Discard any ledger left behind by a prior attempt BEFORE
	// this attempt's tools run so stale records can never leak into this
	// attempt's drained tool_calls (the success-path drain below then sees
	// only this attempt's calls).
	if isStepJob && p.toolEvidence != nil {
		p.toolEvidence.discardToolCalls(conversationID)
	}

	// Execute
	if p.turnContextObserver != nil {
		// Test seam: observe the context the loop is about to receive. Placed
		// HERE (not next to stepJobTurnContext) on purpose -- the pin must fail
		// if the marker assignment is moved below the RunOnce call.
		p.turnContextObserver(ctx)
	}

	// Turn-journal boundaries (turn-journal tree leaf 02, master C2/C4):
	// run_started before the turn (idempotent per writer), then the skip
	// seam -- a journaled step_completed row for THIS step restores its
	// recorded result WITHOUT re-invoking the LLM (research F3/D2), so a
	// daemon killed after the journal write but before the queue
	// completion resumes at the recorded value instead of re-executing.
	// Skip restoration returns the journaled result envelope directly;
	// the queue's own completion dedup (CompleteAttempt/CompletionIsFresh)
	// stays authoritative for the queue side (research F4). Best-effort
	// everywhere: nil hooks (flag off) skip all of this byte-identically.
	if isStepJob && p.turnJournal != nil {
		p.turnJournal.OnRunStart(ctx, stepPayload.TaskID, conversationID, job.Payload)
		if restored, ok := p.restoreJournaledStep(ctx, job, stepPayload.TaskID, stepPayload.StepID, conversationID); ok {
			return restored, nil
		}
		p.turnJournal.OnStepStart(ctx, stepPayload.TaskID, conversationID, stepPayload.StepID, 0)
	}

	// Per-turn routing difficulty (sovereign-router-parity leaf 07,
	// R7): the dispatch's classified level rides the task's
	// turn_difficulty metadata (written by StrategicPlanner.Plan from
	// the plan request). Stamp it on THIS EXECUTION's context — never a
	// latch on the loop: the task-scoped loop is shared by every
	// concurrent step job of one task (GetForTask returns the same
	// *AgentLoop), so a latch armed or consumed by a sibling silently
	// zeroed a running step's level (B-11, the same class as the C-01
	// posture fix below). The async twin of the dispatcher's
	// RouteToAgent arm; unset metadata or a level <= 0 stamps nothing
	// (R7 inert). Read failure is warn-and-continue: routing difficulty
	// must never block a step job.
	if isStepJob && p.taskStore != nil {
		if tk, tkErr := p.taskStore.GetByID(job.TaskID); tkErr == nil && tk != nil && len(tk.Metadata) > 0 {
			var meta map[string]any
			if mErr := json.Unmarshal(tk.Metadata, &meta); mErr == nil {
				if dAny, ok := meta["turn_difficulty"]; ok {
					switch dVal := dAny.(type) {
					case float64:
						ctx = agent.ContextWithTurnDifficulty(ctx, int(dVal))
					case int:
						ctx = agent.ContextWithTurnDifficulty(ctx, dVal)
					}
				}
				// C6 multi-lane posture (leaf 03-unattended-perms
				// follow-up): the scheduler dispatch's posture rides the
				// task's unattended_posture metadata (written by
				// StrategicPlanner.Plan from the plan request — the same
				// channel as turn_difficulty above). It rides THIS
				// EXECUTION's context, never a latch on the loop: the
				// task-scoped loop is shared by every concurrent step job
				// of one task (GetForTask returns the same *AgentLoop), so
				// a sibling job's arm or deferred clear silently
				// (dis)armed a running step (bughunt 2026-12-27 C-01).
				// executeToolCallsUngated threads the ctx value onto the
				// tool context (ctx wins over the loop latch), where the
				// executor posture gate reads it — per call, per job, with
				// no shared mutable state. No block / a malformed block
				// (fail-closed reader) stamps nothing: every interactive
				// task step runs byte-identically (D2).
				if p, ok := agent.UnattendedPostureFromTaskMetadata(tk.Metadata); ok {
					ctx = tools.ContextWithUnattendedPosture(ctx, p)
				}
			} else {
				p.logger.Warn("Failed to parse task metadata for turn difficulty",
					"task_id", job.TaskID, "error", mErr)
			}
		}
	}

	// Identity canonicalization (20261121-interactive-usability leaf 01,
	// fix 1): arm the turn's session-level queue aliases BEFORE RunOnce.
	// The step job executes under the EPHEMERAL step-task-... conversation
	// id, which no session-store lookup can derive, so chat.steer /
	// chat.followup / chat.queue_status addressed by the session's identity
	// missed the queue registration (the 404 class). The task's linked
	// session(s) are the canonical alias keys: RunOnceWithParts consumes
	// the arm at RegisterActiveQueue time and registers the SAME queue
	// entry under them, unregistered with the primary at turn end.
	// Read-only store lookups; failures are warn-and-continue (steering
	// must never block a step job).
	if isStepJob && p.sessionStore != nil && p.taskStore != nil {
		if tk, tkErr := p.taskStore.GetByID(job.TaskID); tkErr == nil && tk != nil && len(tk.LinkedSessions) > 0 {
			aliases := make([]string, 0, len(tk.LinkedSessions))
			for _, link := range tk.LinkedSessions {
				if link == "" || link == conversationID {
					continue
				}
				aliases = append(aliases, link)
			}
			agentLoop.ArmQueueAliases(aliases)
			if len(aliases) > 0 {
				p.logger.Debug("Step job queue aliases armed",
					"job_id", job.ID,
					"task_id", job.TaskID,
					"conversation_id", conversationID,
					"alias_count", len(aliases),
				)
			}
		} else if tkErr != nil {
			p.logger.Warn("Step job queue alias lookup failed; steering aliases not armed",
				"job_id", job.ID,
				"task_id", job.TaskID,
				"error", tkErr,
			)
		}
	}

	// llama-swap dispatch scope (llama-swap-runtime 03-verification/01):
	// step jobs dispatch under the step-* conversation id; the origin
	// session scope must ride the LLM dispatch so the dispatch registry
	// keys the session→endpoint binding on an id the teardown coordinator
	// can resolve. Restore after the turn.
	if isStepJob && stepPayload.SessionID != "" {
		restore := agentLoop.PushTurnScope(stepPayload.TaskID, stepPayload.SessionID)
		defer restore()
	}
	response, err := agentLoop.RunOnce(ctx, prompt, conversationID)
	if err != nil {
		// Job-level quota surfacing (leaf 06): the primary loop parks quota
		// waits via QuotaResumeWatcher and the goal loop has its own parker,
		// but a step job whose RunOnce still escapes a *llm.QuotaResetError
		// (every rotation candidate blocked) previously surfaced as a bare
		// "agent execution failed" -- the user never heard the word quota
		// (finding F6). Classify, publish the EXISTING agent.quota_wait
		// event (WS-classified agent_progress per AGENTS.md), and stamp the
		// error text with the user-facing sentence -- TacticalScheduler.
		// OnJobFailed stores the returned error string verbatim as the step
		// Result (tactical.go SetResult), so the chat reply quotes it.
		// Quota is NOT an alias failure: no RecordAliasFailure, no retry or
		// block mutation here -- the loop already did its rotation/parking
		// before the error escaped.
		if quotaErr, ok := errors.AsType[*llm.QuotaResetError](err); ok {
			p.publishQuotaWait(job, stepPayload.TaskID, quotaErr)
			unblockAt := quotaErr.ResetAt
			if unblockAt.IsZero() {
				unblockAt = time.Now().Add(quotaErr.RetryAfter)
			}
			// Append ONLY the sentence here: the legacy
			// "agent execution failed: %w" wrap below stays the single
			// prefix source (non-quota errors byte-identical, no doubled
			// prefix on the quota path).
			err = fmt.Errorf("%w (quota wait: %s/%s is rate-limited until %s. your request is saved and will need a re-ask once the limit resets.)",
				err, quotaErr.ProviderID, quotaErr.ModelID, unblockAt.Format(time.RFC3339))
		}
		p.logger.Error("Agent execution failed",
			"job_id", job.ID,
			"agent_id", job.AgentID,
			"error", err,
		)
		// DM-6: persist this failed attempt's own ledger onto the step row
		// (draining it from the collector, so the retried/requeued attempt
		// on the same step conversation id still starts clean — DM-4).
		if isStepJob {
			p.persistFailedStepToolCalls(stepPayload.StepID, conversationID)
		}
		return nil, fmt.Errorf("agent execution failed: %w", err)
	}
	// Defense in depth: a no-op turn (LLM failure previously surfaced as
	// ("", nil)) must not be reported as a completed job -- the planner
	// would advance past a step that never did any work.
	//
	// H1 (daemon audit 2026-09-08): ("", nil) with err==nil is ALSO the
	// loop's PARKED-TURN sentinel -- a ThrottleBackoffError the loop parked
	// on its TurnParker (StateQuotaWait, parkThrottledTurn) returns exactly
	// that shape. Treating a parked turn as a hard failure failed the step,
	// discarded the output, and left the parker to re-run the turn later --
	// side effects re-executed hours after the step was marked failed
	// (violates D9 "queue jobs PARK"). The parked case must ride the
	// provider-wait path instead: return a quota-shaped error the worker's
	// requeueOnProviderWait already honors (requeue at the parker's resume
	// time, no retry consumed, no failure recorded, single completion).
	if strings.TrimSpace(response) == "" {
		// DM-6: parked/quota requeues and empty responses are early returns;
		// persist THIS attempt's ledger onto the step row (draining it, so
		// the requeued attempt on the deterministic step conversation id
		// still starts clean — DM-4).
		if isStepJob {
			p.persistFailedStepToolCalls(stepPayload.StepID, conversationID)
		}
		if parkedErr := p.parkedTurnQuotaError(agentLoop, job); parkedErr != nil {
			return nil, parkedErr
		}
		p.logger.Error("Agent execution produced empty response",
			"job_id", job.ID,
			"agent_id", job.AgentID,
		)
		return nil, fmt.Errorf("agent execution produced empty response (job %s, agent %s)", job.ID, job.AgentID)
	}

	result := map[string]any{
		"job_id":   job.ID,
		"response": response,
		KeyStatus:  "completed",
		// ralph-loop evidence contract: a completed job with a non-empty
		// response counts as evidence (ralph_loop.go checks Evidence).
		"success":  true,
		"evidence": []string{fmt.Sprintf("job %s completed by agent %s: %s", job.ID, job.AgentID, truncateEvidence(response))},
	}
	// Claim-vs-evidence validation (e2e run 7 rkl3Th): project the
	// TOOL-issued evidence collected from tool.execution.complete events
	// into the step-job result. The tactical validation gate reads
	// tool_evidence (not the model's narrated evidence array, which run 7
	// proved can be fabricated wholesale) and checks every
	// file_exists/file_hash entry against the real filesystem. A
	// successful file-tool turn yields entries; the run-7 hallucination
	// (zero tool calls) yields none -- exactly the contrast the gate needs.
	if isStepJob && p.toolEvidence != nil {
		// DM-12 settle barrier: tool.execution.complete delivery is async
		// (subscriber goroutine + buffered channel + non-blocking publish),
		// so wait briefly for the ledger to go quiet before draining
		// (25ms quiet window, 250ms cap; immediate no-op when the
		// conversation has no absorbed records).
		p.toolEvidence.settleToolCalls(ctx, conversationID, toolCallSettleQuiet, toolCallSettleMaxWait)
		result["execution_conversation_id"] = conversationID
		result["tool_invocations"] = p.toolEvidence.drainInvocations(conversationID)
		// IC1 per-step tool-call ledger: ordered call records drained
		// alongside the invocations (all from the same subscription).
		result["tool_calls"] = p.toolEvidence.drainToolCalls(conversationID)
		if tev := p.toolEvidence.drain(conversationID); len(tev) > 0 {
			result["tool_evidence"] = tev
		}
		// Parsed REPORT claims (the model's own accomplished/evidence
		// narration), for the gate's claim-vs-evidence contrast. Parse
		// failure leaves claims empty -- narration without a parseable
		// report is just prose, not structured claims.
		// (Successor-hint projection lives below, ungated -- leaf 03.)
		if report := agent.ExtractReport(response); report != nil {
			claims := make([]string, 0, len(report.Accomplished))
			claims = append(claims, report.Accomplished...)
			result["claims"] = claims
		}
	}
	if isStepJob {
		result["step_id"] = stepPayload.StepID
		result["task_id"] = stepPayload.TaskID
		// Token usage producer (C-D2 / F75): the completion envelope carries
		// the structured token_usage object from the turn's accumulated usage
		// so tactical.OnJobCompleted can feed task_steps/tasks token_usage.
		// Unknown usage omits the key (legacy behavior). Stamped BEFORE the
		// journal write so a journal-restored envelope carries it too.
		if usage, ok := stepJobTokenUsage(agentLoop); ok {
			result["token_usage"] = usage
		}
		// Journal the step's completed boundary with the serialized
		// envelope (research F3: the memoized replay value). Per-step
		// replay rows stay HERE and stay load-bearing for PlanResume --
		// but the run CLOSE does NOT live on the per-job success path
		// anymore (issue #257): the journal's run maps 1:1 to a TURN,
		// not a step-job round, so TacticalScheduler.closeTurnRun owns
		// the single close row at task terminalization. The old
		// round-keyed close left a run_closed after the FIRST job, and a
		// crash mid-job-2 made the turn invisible to OpenRuns (the K2
		// checkpoint gap). The quota-park and error returns above leave
		// the run open (leaf T4); park paths never reach the
		// turn-terminal closer either.
		if p.turnJournal != nil {
			p.turnJournal.OnStepComplete(ctx, stepPayload.TaskID, conversationID,
				stepPayload.StepID, 0, agent.MarshalTurnResult(result))
		}
		// Successor hint projection (agent-routing tree leaf 03): the
		// finished turn's report-level ADVISORY suggested_next_hint rides
		// the envelope so tactical.OnJobCompleted can persist it and emit
		// routing.telemetry. Trimmed and defensively truncated to 64
		// chars -- it is model output, and the envelope must not become a
		// channel for unbounded prose. Extracted ONLY from the structured
		// report field, never from nested response prose; an unparseable
		// or hint-less report omits the key entirely. NOTE: this lives
		// OUTSIDE the toolEvidence gate above -- the hint must survive even
		// when the processor runs without a bus/evidence collector wired.
		if report := agent.ExtractReport(response); report != nil {
			if hint := strings.TrimSpace(report.SuggestedNextHint); hint != "" {
				// Rune-safe truncation: byte-slicing hint[:64] can split a
				// multi-byte rune and put invalid UTF-8 in the envelope.
				if runes := []rune(hint); len(runes) > 64 {
					hint = string(runes[:64])
				}
				result["suggested_next_hint"] = hint
			}
		}
	}

	return result, nil
}

// Ensure AgentJobProcessor implements worker.JobProcessor
var _ worker.JobProcessor = (*AgentJobProcessor)(nil)

// parkedTurnRequeueFallbackDelay is the requeue gate used when the loop is
// parked but its TurnParker exposes no schedulable resume time (nil parker,
// empty queue, or a record already due). Short by design: the job comes
// back, finds the turn still parked, and re-sentinels at the (then known)
// resume time. Mirrors the worker's claim-poll cadence rather than the
// quota-reset horizon -- it bounds staleness, not the wait itself.
const parkedTurnRequeueFallbackDelay = time.Minute

// parkedTurnQuotaError converts a parked turn into the provider-wait error
// the worker's requeue machinery already honors (H1, daemon audit
// 2026-09-08). Called from Process when RunOnce returned ("", nil): that
// shape is the loop's parked-turn sentinel -- the loop hit a
// ThrottleBackoffError, parked the turn on its TurnParker (StateQuotaWait /
// "throttle_wait"), and will re-run it via RunOnceWithParts at the resume
// time. Failing the job here would mark the step failed, discard the
// eventual output, and still let the parker re-execute the turn later.
//
// The returned *llm.QuotaResetError is a SENTINEL, not a provider report:
// internal/worker.requeueOnProviderWait reads ResetAt (the parker's
// scheduled resume), requeues the job at that time WITHOUT consuming a
// retry, and returns before any Complete/Fail -- so the job can never
// double-complete. internal/agent.tactical's isQuotaClassFailure also
// classifies the rendered text quota-class ("quota limit exceeded"), so any
// consumer that bypasses the worker's requeue still routes through the
// existing quota-deferral machinery instead of failing the step. Give-up
// semantics stay intact: when the resume time exceeds the worker's
// failure-policy horizon (24h default) the requeue is refused and the
// legacy fail path runs unchanged -- with a message that names the park
// instead of a bare empty-response error.
//
// Returns nil when the loop is NOT in StateQuotaWait: a genuinely empty
// response keeps the existing hard-failure defense (planner must not
// advance past a step that never did work).
func (p *AgentJobProcessor) parkedTurnQuotaError(loop *agent.AgentLoop, job *queue.Job) error {
	if loop == nil {
		return nil
	}
	if loop.GetState() != agent.StateQuotaWait {
		// Same predicate the loop itself uses to distinguish a parked
		// ("", nil) from a real empty turn (loop.go turnParked check):
		// state, not string shape, is the source of truth.
		return nil
	}
	now := time.Now()
	resetAt := now.Add(parkedTurnRequeueFallbackDelay)
	if parker := loop.TurnParker(); parker != nil {
		if at, ok := parker.Next(llm.FailureThrottle); ok && at.After(now) {
			resetAt = at
		}
	}
	return &llm.QuotaResetError{
		ProviderID: "daemon",
		ModelID:    "loop-parked-turn",
		Code:       "parked_turn_requeued",
		Message: fmt.Sprintf("agent turn parked on provider wait (job %s, agent %s); the loop's turn parker "+
			"resumes it -- job requeued at the parked resume time instead of failing",
			job.ID, job.AgentID),
		ResetAt: resetAt,
		// Matches the daemon's default quota MaxWait posture; the worker
		// compares ResetAt against ITS failure-policy horizon, so this
		// field only bounds the sentinel's own rendering.
		MaxWait: 24 * time.Hour,
	}
}

// publishQuotaWait emits the job-level quota event (leaf 06) on the EXISTING
// agent.quota_wait topic -- the same topic the loop parkers use, so the WS
// "agent.quota" prefix classification keeps treating it as agent_progress
// (AGENTS.md invariant; zero new topics). Payload follows the leaf contract:
// class="quota_wait", conversation_id/session_id from the task's linked
// sessions (empty keys omitted), agent_id/task_id, RFC3339 unblock_at
// (ResetAt, else now+RetryAfter), lowercase user-facing message, plus
// provider_id/model_id (the QuotaNotifier consumer reads both). Best-effort
// like every parker side channel: a task-store or marshal failure logs at
// warn and never alters the failure itself. Nil-receiver-safe on the bus:
// processors built without WithBus stay silent.
func (p *AgentJobProcessor) publishQuotaWait(job *queue.Job, taskID string, quotaErr *llm.QuotaResetError) {
	if p == nil || p.bus == nil || quotaErr == nil {
		return
	}

	payload := map[string]any{
		"class":       "quota_wait",
		"agent_id":    job.AgentID,
		"provider_id": quotaErr.ProviderID,
		"model_id":    quotaErr.ModelID,
	}
	if taskID != "" {
		payload["task_id"] = taskID
	} else if job.TaskID != "" {
		payload["task_id"] = job.TaskID
	}

	// Address via the task's linked sessions (same lookup pattern as
	// resolveStepWorkingDir: LinkedSessions hold conversation IDs, so try
	// the conversation lookup first, then the bare ID).
	if p.sessionStore != nil {
		linkedID := taskID
		if linkedID == "" {
			linkedID = job.TaskID
		}
		if linkedID != "" && p.taskStore != nil {
			if t, err := p.taskStore.GetByID(linkedID); err == nil && t != nil {
				for _, sessID := range t.LinkedSessions {
					sess := p.sessionStore.GetByConversationID(sessID)
					if sess == nil {
						sess = p.sessionStore.Get(sessID)
					}
					if sess == nil {
						continue
					}
					if sess.ConversationID != "" {
						payload["conversation_id"] = sess.ConversationID
					}
					if sess.ID != "" {
						payload["session_id"] = sess.ID
					}
					break
				}
			}
		}
	}

	unblockAt := quotaErr.ResetAt
	if unblockAt.IsZero() {
		unblockAt = time.Now().Add(quotaErr.RetryAfter)
	}
	if !unblockAt.IsZero() {
		payload["unblock_at"] = unblockAt.Format(time.RFC3339)
	}
	payload["message"] = fmt.Sprintf("quota wait: %s/%s is rate-limited until %s. your request is saved and will need a re-ask once the limit resets.",
		quotaErr.ProviderID, quotaErr.ModelID, unblockAt.Format(time.RFC3339))

	msg, err := models.NewBusMessage(models.MessageTypeEvent, job.AgentID, payload)
	if err != nil {
		p.logger.Warn("quota_wait event marshal failed -- event dropped",
			"job_id", job.ID,
			"agent_id", job.AgentID,
			"error", err,
		)
		return
	}
	msg.Topic = "agent.quota_wait"
	p.bus.Publish("agent.quota_wait", msg)
	p.logger.Info("Published job-level quota_wait event",
		"job_id", job.ID,
		"agent_id", job.AgentID,
		"provider", quotaErr.ProviderID,
		"model", quotaErr.ModelID,
		"unblock_at", unblockAt.Format(time.RFC3339),
	)
}

// webHandlerAdapter adapts AgentLoop and StatusHandler to the web.Handler interface.
type webHandlerAdapter struct {
	agentLoop      *agent.AgentLoop
	statusHandler  *StatusHandler
	runtimeManager *llm.RuntimeManager
}

// Chat handles a chat request via the web handler.
func (h *webHandlerAdapter) Chat(ctx context.Context, message string) (string, error) {
	if h.agentLoop == nil {
		return "", fmt.Errorf("agent loop not available")
	}
	// Use AgentLoop.RunOnce for synchronous chat
	conversationID := id.Generate("web-")
	return h.agentLoop.RunOnce(ctx, message, conversationID)
}

// Status returns the daemon status via the web handler.
func (h *webHandlerAdapter) Status(ctx context.Context) (map[string]any, error) {
	status := map[string]any{
		KeyStatus: StateRunning,
		"version": "0.3.0-go",
		// HI-2: durability state on GET /api/v1/status (same key/value
		// shape as the RPC status payload).
		"persistence": persistenceStatus(h.statusHandler != nil && h.statusHandler.degradedPersistence),
	}

	if h.statusHandler != nil {
		uptime := time.Since(h.statusHandler.startTime).Seconds()
		status["uptime_seconds"] = uptime
		status["bus_subscribers"] = len(h.statusHandler.bus.Stats())

		if h.statusHandler.budgetTracker != nil {
			budgetStatus := h.statusHandler.budgetTracker.GetStatus()
			status["tokens_used"] = budgetStatus.HourlyUsed
			status["budget"] = map[string]any{
				"hourly_used":        budgetStatus.HourlyUsed,
				"hourly_limit":       budgetStatus.HourlyLimit,
				"hourly_remaining":   budgetStatus.HourlyRemaining,
				"daily_used":         budgetStatus.DailyUsed,
				"daily_limit":        budgetStatus.DailyLimit,
				"daily_remaining":    budgetStatus.DailyRemaining,
				"rpm_current":        budgetStatus.RPMCurrent,
				"rpm_limit":          budgetStatus.RPMLimit,
				"within_budget":      budgetStatus.WithinBudget,
				"within_cost_budget": budgetStatus.WithinCostBudget,
			}
		}
	}

	// Add runtime health info if available
	if h.runtimeManager != nil {
		runtimeStatuses := h.runtimeManager.Status()
		if len(runtimeStatuses) > 0 {
			runtimeInfo := make(map[string]any)
			for _, rs := range runtimeStatuses {
				runtimeInfo[rs.ProviderID] = map[string]any{
					"running": rs.Running,
					"healthy": rs.Healthy,
					"pid":     rs.PID,
				}
			}
			status["runtimes"] = runtimeInfo
		}
	}

	return status, nil
}

// memorySearcherAdapter wraps memory.Manager to implement web.MemorySearcher.
type memorySearcherAdapter struct {
	mgr *memory.Manager
}

// Search implements web.MemorySearcher.
func (a *memorySearcherAdapter) Search(ctx context.Context, query string, limit int) ([]web.MemorySearchResult, error) {
	results, err := a.mgr.Search(ctx, memory.MemoryQuery{
		Query: query,
		Limit: limit,
	})
	if err != nil {
		return nil, err
	}

	webResults := make([]web.MemorySearchResult, len(results))
	for i, r := range results {
		createdAt := ""
		if !r.Memory.CreatedAt.IsZero() {
			createdAt = r.Memory.CreatedAt.Format(time.RFC3339)
		}

		webResults[i] = web.MemorySearchResult{
			ID:        r.Memory.ID,
			Content:   r.Memory.Content,
			Type:      string(r.Memory.Type),
			Category:  r.Memory.Category,
			CreatedAt: createdAt,
			Score:     r.RelevanceScore,
			Metadata:  r.Memory.Metadata,
		}
	}

	return webResults, nil
}

// skillsListerAdapter wraps skills.Registry to implement web.SkillsLister.
type skillsListerAdapter struct {
	registry *skills.Registry
}

// List implements web.SkillsLister.
func (a *skillsListerAdapter) List() []web.SkillInfo {
	skillList := a.registry.List()
	webSkills := make([]web.SkillInfo, len(skillList))

	for i, s := range skillList {
		webSkills[i] = web.SkillInfo{
			Name:        s.Name,
			Description: s.Description,
			Tags:        s.Tags,
			Priority:    s.Priority,
		}
	}

	return webSkills
}

// jobsListerAdapter wraps scheduler.Scheduler to implement web.JobsLister.
type jobsListerAdapter struct {
	scheduler *scheduler.Scheduler
}

// ListJobs implements web.JobsLister.
func (a *jobsListerAdapter) ListJobs() ([]web.JobInfo, error) {
	jobs := a.scheduler.ListJobs()
	webJobs := make([]web.JobInfo, len(jobs))

	for i, j := range jobs {
		nextRun := ""
		if j.NextRun != nil {
			nextRun = j.NextRun.Format(time.RFC3339)
		}

		lastRun := ""
		if j.LastRun != nil {
			lastRun = j.LastRun.Format(time.RFC3339)
		}

		status := "active"
		if !j.Enabled {
			status = "paused"
		} else if j.IsRunning {
			status = StateRunning
		}

		webJobs[i] = web.JobInfo{
			ID:       j.ID,
			Name:     j.Name,
			Schedule: j.Schedule,
			NextRun:  nextRun,
			LastRun:  lastRun,
			Status:   status,
			Paused:   !j.Enabled,
		}
	}

	return webJobs, nil
}

// agentListerAdapter wraps agent.AgentRegistry to implement web.AgentLister.
// It exposes the live registry-driven agent roster to the web API so that
// GET /api/v1/agents returns the same set that the dispatcher routes to,
// instead of the static fallback in defaultAgentList().
type agentListerAdapter struct {
	registry *agent.AgentRegistry
}

// ListAgents implements web.AgentLister.
func (a *agentListerAdapter) ListAgents(ctx context.Context) ([]web.AgentEntry, error) {
	if a.registry == nil {
		return nil, fmt.Errorf("agent registry not available")
	}

	specs := a.registry.ListSpecs()
	out := make([]web.AgentEntry, 0, len(specs))
	for _, spec := range specs {
		if spec == nil {
			continue
		}
		// Skip disabled specs -- they are not part of the active roster.
		if !spec.Enabled {
			continue
		}
		out = append(out, web.AgentEntry{
			ID:          spec.ID,
			Name:        spec.Name,
			Role:        string(spec.Role),
			Description: spec.Description,
			Enabled:     spec.Enabled,
		})
	}

	// Stable order by agent ID for deterministic API output.
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// DelegateTask implements web.AgentLister by routing through the agent
// registry's synchronous RunAgent path.
func (a *agentListerAdapter) DelegateTask(ctx context.Context, agentID, message string) (web.DelegateResult, error) {
	if a.registry == nil {
		return web.DelegateResult{AgentID: agentID, Status: "error", Error: "agent registry not available"}, nil
	}

	if _, ok := a.registry.GetSpec(agentID); !ok {
		return web.DelegateResult{AgentID: agentID, Status: "error", Error: "agent not found: " + agentID}, nil
	}

	conversationID := id.Generate("web-delegate-")
	response, err := a.registry.RunAgent(ctx, agentID, message, conversationID)
	if err != nil {
		// Contract of web.DelegateTask: agent-side failures are reported in
		// the DelegateResult.Status/Error fields for the web client, not as
		// a transport error (only registry absence is a hard error above).
		return web.DelegateResult{AgentID: agentID, Status: "error", Error: err.Error()}, nil //nolint:nilerr // error is surfaced via DelegateResult.Status per the web.DelegateTask contract
	}

	return web.DelegateResult{AgentID: agentID, Status: "ok", Response: response}, nil
}

// Ensure adapters implement their interfaces.
var (
	_ web.MemorySearcher = (*memorySearcherAdapter)(nil)
	_ web.SkillsLister   = (*skillsListerAdapter)(nil)
	_ web.JobsLister     = (*jobsListerAdapter)(nil)
	_ web.AgentLister    = (*agentListerAdapter)(nil)
	_ web.Handler        = (*webHandlerAdapter)(nil)
)

// ttsrSkillsDirs returns the skills directories to scan for TT-SR rules,
// in priority order (system-wide -> user-global -> project-local).
// Non-existent directories are silently skipped by LoadRulesFromDirs.
func ttsrSkillsDirs() []string {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		homeDir = "~"
	}

	return []string{
		filepath.Join(homeDir, ".config", "meept", "skills"),
		filepath.Join(homeDir, ".meept", "skills"),
		".meept/skills",
	}
}

// notificationAdapter wraps EventEmitter to implement agent.NotificationPublisher.
type notificationAdapter struct {
	emitter *EventEmitter
}

func (a *notificationAdapter) PublishTaskNotification(taskID, agentID string, notifType string, title, message string) {
	// Convert string to NotificationType
	var nType NotificationType
	switch notifType {
	case "success":
		nType = NotificationTypeSuccess
	case "warning":
		nType = NotificationTypeWarning
	case "error":
		nType = NotificationTypeError
	default:
		nType = NotificationTypeInfo
	}
	a.emitter.PublishTaskNotification(taskID, agentID, nType, title, message)
}

func (a *notificationAdapter) PublishSessionNotification(sessionID, agentID string, notifType string, title, message string) {
	// Convert string to NotificationType
	var nType NotificationType
	switch notifType {
	case "success":
		nType = NotificationTypeSuccess
	case "warning":
		nType = NotificationTypeWarning
	case "error":
		nType = NotificationTypeError
	default:
		nType = NotificationTypeInfo
	}
	a.emitter.PublishNotification(sessionID, agentID, nType, title, message)
}

// discoverProjectFiles walks the base directory and returns a list of tracked source files.
// It prefers git ls-files output when available, otherwise falls back to a directory walk.
func discoverProjectFiles(baseDir string, logger *slog.Logger) []string {
	// Try git ls-files first (respects .gitignore)
	if files, err := gitLsFiles(baseDir); err == nil && len(files) > 0 {
		logger.Debug("discovered project files via git", "count", len(files))
		return files
	}

	// Fallback: walk directory for common source extensions
	var files []string
	exts := map[string]bool{
		".go": true, ".rs": true, ".ts": true, ".tsx": true, ".js": true,
		".jsx": true, ".py": true, ".java": true, ".cpp": true, ".hpp": true,
		".c": true, ".h": true, ".kt": true, ".swift": true, ".m": true,
		".scala": true, ".rb": true, ".elixir": true,
	}
	err := filepath.WalkDir(baseDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			// Unreadable entries are skipped: discovery is best-effort and a
			// single inaccessible path must not fail the whole listing.
			return nil //nolint:nilerr // intentional skip of unreadable walk entries (best-effort discovery)
		}
		if d.IsDir() {
			return nil
		}
		if exts[filepath.Ext(path)] {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		logger.Warn("failed to discover project files", "error", err)
		return nil
	}
	logger.Debug("discovered project files via directory walk", "count", len(files))
	return files
}

// gitLsFiles runs git ls-files in the given directory.
func gitLsFiles(dir string) ([]string, error) {
	cmd := exec.CommandContext(context.Background(), "git", "ls-files", "-z")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var files []string
	for f := range strings.SplitSeq(string(out[:len(out)-1]), "\x00") {
		if f != "" {
			files = append(files, filepath.Join(dir, f))
		}
	}
	return files, nil
}

// loadAgentModelRefs loads the default agent definitions and returns a slice
// of AgentModelRef values suitable for BuildModelsInUse. Best-effort: on
// failure, returns nil (the in-use gate degrades to "start everything").
func loadAgentModelRefs(cfg *config.Config, logger *slog.Logger) []llm.AgentModelRef {
	discovery := agents.NewDiscovery(
		agents.WithDiscoveryLogger(logger),
		agents.WithBundledPath("config/agents"),
	)
	defs, err := discovery.Discover()
	if err != nil {
		logger.Debug("Failed to discover agent definitions for in-use computation", "error", err)
		return nil
	}
	if len(defs) == 0 {
		return nil
	}
	out := make([]llm.AgentModelRef, 0, len(defs))
	for _, def := range defs {
		if def == nil {
			continue
		}
		out = append(out, llm.AgentModelRef{Model: def.Model, Enabled: def.IsEnabled()})
	}
	return out
}

// generateRandomSecretKey generates a random hex-encoded secret key of the
// specified byte length. Returns the key string and any error encountered.
func generateRandomSecretKey(byteLen int) (string, error) {
	b := make([]byte, byteLen)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// truncateEvidence bounds an agent response for the ralph-loop evidence
// field: ralph_loop only checks non-emptiness, but full responses can be
// kilobytes and they end up in task metadata.
func truncateEvidence(s string) string {
	const max = 300
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// sessionProjectResolver adapts *project.ProjectManager onto the narrow
// session.ProjectResolver surface the RPC session.create handler needs to
// bind a new session to its OWN project. Package session must not import
// package project, so the adapter lives here.
//
// Binding is per-session by construction: GetProject resolves an explicit
// project id, CreateOrResolveProject resolves the client's detection-context
// CWD. Neither ever consults the global active project.
type sessionProjectResolver struct {
	pm *project.ProjectManager
}

// GetProject returns the binding for an explicit project id, or nil when the
// manager is absent or the project is unknown.
func (r sessionProjectResolver) GetProject(ctx context.Context, id string) (*session.ProjectBinding, error) {
	if r.pm == nil {
		return nil, nil //nolint:nilnil // absent manager is the documented "no binding" contract, not an error
	}
	p, err := r.pm.Get(ctx, id)
	if err != nil || p == nil {
		return nil, err
	}
	return &session.ProjectBinding{ID: p.ID, Path: p.LocalPath, GitRoot: p.GitRoot, Branch: p.Branch}, nil
}

// CreateOrResolveProject resolves a filesystem path into a project binding,
// registering the project when it is unknown. This is what lets the RPC
// session.create path bind exactly like the services path.
func (r sessionProjectResolver) CreateOrResolveProject(ctx context.Context, path string) (*session.ProjectBinding, error) {
	if r.pm == nil {
		return nil, nil //nolint:nilnil // absent manager is the documented "no binding" contract, not an error
	}
	p, err := r.pm.CreateOrResolve(ctx, path)
	if err != nil || p == nil {
		return nil, err
	}
	return &session.ProjectBinding{ID: p.ID, Path: p.LocalPath, GitRoot: p.GitRoot, Branch: p.Branch}, nil
}

// listAutoProjectCandidates adapts the project store's List onto the
// session package's relevance-match candidate slice (auto-project mint,
// project-model proposal §3). A nil manager or a failed list degrades to
// no candidates (mint-only); never an error the create path must handle.
func (r sessionProjectResolver) listAutoProjectCandidates(ctx context.Context) ([]*session.AutoProjectCandidate, error) {
	if r.pm == nil {
		return nil, nil
	}
	projects, err := r.pm.List(ctx)
	if err != nil {
		return nil, err
	}
	candidates := make([]*session.AutoProjectCandidate, 0, len(projects))
	for _, p := range projects {
		if p == nil {
			continue
		}
		candidates = append(candidates, &session.AutoProjectCandidate{ID: p.ID, Name: p.Name, LocalPath: p.LocalPath})
	}
	return candidates, nil
}

// MintProject implements session.AutoProjectMinter: provision a NEW project
// at path (mkdir + git init + sidecar + register via MintGitProject — the
// shared mint implementation, not a fork) and return its binding. The auto-
// project mint needs provisioning, which CreateOrResolve's absolute lane
// deliberately does not do for unknown directories. A nil manager errors
// (the mint path treats it as a failed mint → session stays UNBOUND).
func (r sessionProjectResolver) MintProject(ctx context.Context, path string) (*session.ProjectBinding, error) {
	if r.pm == nil {
		return nil, fmt.Errorf("project mint: project manager unavailable (cannot mint %s)", path)
	}
	p, err := r.pm.MintGitProject(ctx, path, filepath.Base(path))
	if err != nil {
		return nil, err
	}
	return &session.ProjectBinding{ID: p.ID, Path: p.LocalPath, GitRoot: p.GitRoot, Branch: p.Branch}, nil
}

// compile-time proof the adapter carries both the resolver surface and the
// optional auto-project mint capability.
var _ session.ProjectResolver = sessionProjectResolver{}
var _ session.AutoProjectMinter = sessionProjectResolver{}

// sessionImportBindings adapts the daemon's stores onto the narrow
// session.ImportBindings surface session.import validates an untrusted
// document's binding fields against (finding A-1: an import must not bind a
// session to an arbitrary local directory, unknown project worktree, owner,
// employee or goal). Package session must not import package project, auth or
// employee, so the adapter lives here.
//
// Fields are concrete pointers (not interfaces) on purpose: a nil check on a
// concrete pointer is a REAL nil check, whereas a typed-nil boxed into an
// interface field would pass a != nil guard and panic on the first call.
// A nil field means that store is not reachable in this daemon, and the
// matching method reports session.ErrImportBindingsUnavailable (default deny).
type sessionImportBindings struct {
	pm        *project.ProjectManager
	users     *authpkg.Store
	employees *employee.Manager
	goals     *employee.GoalStore
}

// ProjectExists reports whether id names a registered project. An absent
// manager reports false (default deny: without the project store no binding
// can be proven legitimate).
func (b sessionImportBindings) ProjectExists(ctx context.Context, id string) (bool, error) {
	if b.pm == nil || id == "" {
		return false, nil
	}
	p, err := b.pm.Get(ctx, id)
	if err != nil {
		if errors.Is(err, project.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return p != nil, nil
}

// BindRoots returns the absolute roots an imported session carrying
// projectID may bind inside: the named project's local path and git root
// (plus its worktree dir), or every registered project's equivalents when no
// project id was carried. Worktrees live under <project>/.git-worktrees by
// default and under <hygiene.worktree_root>/<projectID> when that knob is
// set, so both shapes are listed.
func (b sessionImportBindings) BindRoots(ctx context.Context, projectID string) ([]string, error) {
	if b.pm == nil {
		return nil, nil
	}
	var projects []*project.Project
	if projectID != "" {
		p, err := b.pm.Get(ctx, projectID)
		if err != nil {
			if errors.Is(err, project.ErrNotFound) {
				return nil, nil
			}
			return nil, err
		}
		if p != nil {
			projects = []*project.Project{p}
		}
	} else {
		list, err := b.pm.List(ctx)
		if err != nil {
			return nil, err
		}
		projects = list
	}
	worktreeRoot := b.pm.WorktreeRoot()
	roots := make([]string, 0, 3*len(projects))
	for _, p := range projects {
		if p == nil {
			continue
		}
		if p.LocalPath != "" {
			roots = append(roots, p.LocalPath, filepath.Join(p.LocalPath, ".git-worktrees"))
		}
		if p.GitRoot != "" {
			roots = append(roots, p.GitRoot)
		}
		if worktreeRoot != "" && p.ID != "" {
			roots = append(roots, filepath.Join(worktreeRoot, p.ID))
		}
	}
	return roots, nil
}

// compile-time proof the adapter satisfies the import binding surface.
var _ session.ImportBindings = sessionImportBindings{}

// WorktreeExists reports whether worktreeID names a worktree the project
// store records FOR projectID.
func (b sessionImportBindings) WorktreeExists(ctx context.Context, projectID, worktreeID string) (bool, error) {
	if b.pm == nil {
		return false, session.ErrImportBindingsUnavailable
	}
	return b.pm.WorktreeExists(ctx, projectID, worktreeID)
}

// OwnerExists reports whether ownerID names a user in the multi-user identity
// store. Without that store (multiuser disabled) no owner can be proven, so
// the field is refused rather than trusted.
func (b sessionImportBindings) OwnerExists(_ context.Context, ownerID string) (bool, error) {
	if b.users == nil {
		return false, session.ErrImportBindingsUnavailable
	}
	return b.users.UserExists(ownerID), nil
}

// EmployeeExists reports whether employeeID names a registered employee.
func (b sessionImportBindings) EmployeeExists(ctx context.Context, employeeID string) (bool, error) {
	if b.employees == nil {
		return false, session.ErrImportBindingsUnavailable
	}
	emp, err := b.employees.GetEmployee(ctx, employeeID)
	if err != nil {
		if errors.Is(err, employee.ErrEmployeeNotFound) {
			return false, nil
		}
		return false, err
	}
	return emp != nil, nil
}

// GoalExists reports whether goalID names a goal the goal store records.
func (b sessionImportBindings) GoalExists(ctx context.Context, goalID string) (bool, error) {
	if b.goals == nil {
		return false, session.ErrImportBindingsUnavailable
	}
	g, err := b.goals.Get(ctx, goalID)
	if err != nil {
		if errors.Is(err, employee.ErrGoalNotFound) {
			return false, nil
		}
		return false, err
	}
	return g != nil, nil
}

// wireSessionImportBindings arms session.import's binding validation with the
// stores a document's fields resolve against: projects (worktrees, paths),
// the multi-user identity store (owners), and the employee framework
// (employees, goals). It is called at the END of boot, once every store
// exists — import RPCs are only served after NewComponents returns, so arming
// there still precedes the first possible import. Stores without the
// capability (a memory store, or a facade that does not forward it) keep the
// unwired default-deny posture, and a nil dependency makes its OWN fields
// default-deny without weakening the others.
func wireSessionImportBindings(store session.Store, pm *project.ProjectManager, users *authpkg.Store, employees *employee.Manager, goals *employee.GoalStore) {
	if store == nil {
		return
	}
	if pm == nil && users == nil && employees == nil && goals == nil {
		return
	}
	if binder, ok := store.(session.ImportBindingWriter); ok && binder != nil {
		binder.SetImportBindings(sessionImportBindings{pm: pm, users: users, employees: employees, goals: goals})
	}
}

// jobShellGuardClassifier adapts the registered builtin shell tool's exported
// risk accessor to the shared guard's classifier seam. Both the agent-dispatched
// shell tool and scheduler-fired shell jobs therefore classify a command with
// the SAME logic — the execution-time check cannot drift from the tool's.
func jobShellGuardClassifier(tool *builtin.ShellExecuteTool) intsecurity.ShellGuardClassifier {
	if tool == nil {
		return nil
	}
	return func(command string) (intsecurity.RiskLevel, string) {
		switch tool.GetRiskLevel(command) {
		case security.RiskCritical:
			return intsecurity.RiskCritical, command
		case security.RiskHigh:
			return intsecurity.RiskHigh, command
		default:
			return intsecurity.RiskMedium, command
		}
	}
}

// shellRulesFromConfig converts the JSON5 [security.shell_permissions].rules
// map (prefix -> "allow"|"ask"|"deny") to the security-package rule type.
func shellRulesFromConfig(rules map[string]string) map[string]intsecurity.ShellRule {
	out := make(map[string]intsecurity.ShellRule, len(rules))
	for prefix, action := range rules {
		out[prefix] = intsecurity.ShellRule{Action: action}
	}
	return out
}
