package agent

import (
	"fmt"
	"math"
	"strings"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/memory/memvid"
	"github.com/bhodgens/meept/internal/repomap"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/skills"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/tools"
)

// SetMemvidClient sets the memvid client after construction.
// This allows wiring the client after the loop is created when
// dependencies are initialized in a specific order.
func (l *AgentLoop) SetMemvidClient(client *memvid.Client) {
	if client == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.memvid = client
}

// SetSessionRefresher sets the session refresher for periodic title updates.
// This allows wiring the refresher after the loop is created when
// dependencies are initialized in a specific order.
func (l *AgentLoop) SetSessionRefresher(r *session.SessionRefresher) {
	if r == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sessionRefresher = r
}

// SetTaskStore sets the task store after construction.
// This allows wiring the store after the loop is created when
// dependencies are initialized in a specific order.
func (l *AgentLoop) SetTaskStore(store *task.Store) {
	if store == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.taskStore = store
}

// SetNotificationEmitter sets the notification emitter for desktop notifications.
func (l *AgentLoop) SetNotificationPublisher(publisher NotificationPublisher) {
	if publisher == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.notificationPublisher = publisher
}

// SetRepoMapGenerator sets the repository map generator for context enrichment.
// This is called by the daemon after the RepoMapGen is created.
func (l *AgentLoop) SetRepoMapGenerator(gen *repomap.RepoMapGenerator) {
	if gen == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.repoMapGen = gen
}

// SetCapabilityIndex sets the capability index for skill discovery.
// This allows wiring the index after the loop is created when
// skills are initialized in a specific order.
func (l *AgentLoop) SetCapabilityIndex(ci *skills.CapabilityIndex) {
	if ci == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.capabilityIndex = ci
}

// SetCapabilitiesBuilder wires the refresh-capable capabilities builder whose
// skill index the per-turn prompt build settles (branch 01 #103 / C1). The
// loop attaches it to each per-turn PromptBuilder at the turn boundary
// (assembleSystemPrompt), so a skill the agent authored mid-session (index
// marked dirty by the write-path notifier) is visible next turn without a
// restart. Nil is guarded: a nil argument leaves the loop unwired and the
// refresh is a no-op (the default), flipping no new default.
func (l *AgentLoop) SetCapabilitiesBuilder(cb *CapabilitiesBuilder) {
	if cb == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.capabilitiesBuilder = cb
}

// SetMomentRenderer installs the per-turn moment-block renderer on the
// lane-neutral seam (plan 20261110-situational leaf 01/02; pinned by gate
// 00T-moment §3/§4). nil fn = inert: prompts stay byte-for-byte identical
// to the pre-tree shape (D1). Both lanes consume the SAME func: the chat
// lane via the assembleSystemPrompt "moment" volatile section, the voice
// lane via the buildSystemPromptWithOverride append. The daemon builds this
// closure over moment.Provider.Render (internal/daemon/awareness_wiring.go);
// the agent package does NOT import internal/moment — the seam is a plain
// func() string. Unlike SetCapabilitiesBuilder, nil ACCEPTS: it explicitly
// clears a previously installed renderer (the gate pins nil = inert, and
// daemon reload paths can turn awareness off on a live loop).
func (l *AgentLoop) SetMomentRenderer(fn func() string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.momentRenderer = fn
}

// SetSkillLoader sets the lazy skill loader for on-demand loading.
// This allows wiring the loader after the loop is created when
// skills are initialized in a specific order.
func (l *AgentLoop) SetSkillLoader(loader *skills.LazySkillLoader) {
	if loader == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.skillLoader = loader
}

// SetUploadStore sets the upload store used to resolve image file references
// for the vision pre-flight step. Nil is safely ignored.
func (l *AgentLoop) SetUploadStore(store llm.UploadStore) {
	if store == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.uploadStore = store
}

// SetFileWatcher wire a file watcher for filesystem-level hooks.
// Nil is safely ignored.
func (l *AgentLoop) SetFileWatcher(fw *FileWatcherHook) {
	if fw == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fileWatcher = fw
}

// SetSessionStore wires a session store and config for persistence.
// When the store implements sessionMessageReader (GetMessages), it is
// additionally wired as the conversation-history restore source and the
// restore limit is extracted from sessionCfg (config.SessionConfig).
func (l *AgentLoop) SetSessionStore(store any, sessionCfg any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// Config first: buildConversationRestoreFn captures the restore limit
	// at construction time, so it must be extracted before wiring.
	if cfg, ok := sessionCfg.(config.SessionConfig); ok {
		l.restoreMessageLimit = cfg.RestoreMessageLimit
	}
	if store != nil {
		if ss, ok := store.(sessionStore); ok {
			l.sessionStore = ss
		} else if l.logger != nil {
			// A non-nil store that misses the interface is a wiring
			// mismatch, not "no store". Do not return: the
			// sessionMessageReader wiring below still applies.
			l.logger.Warn("SetSessionStore: store does not implement sessionStore",
				"store_type", fmt.Sprintf("%T", store))
		}
		// Narrow, optional assertion: stores that can read persisted
		// messages also power conversation restore on cache miss
		// (session-continuity leaf 02). Existing sessionStore fakes that
		// lack GetMessages simply skip this branch.
		if mr, ok := store.(sessionMessageReader); ok {
			l.sessionReader = mr
			l.conversationRestoreFn = l.buildConversationRestoreFn()
		}
		// Optional capability (04-04): stores exposing GetPrefixBlocks
		// power restore rehydration of persisted prefix blocks. Absent =
		// restore without blocks, byte-identical to the pre-feature path.
		if pbr, ok := store.(prefixBlockReader); ok {
			l.prefixBlockReader = pbr
			l.restorePrefixBlocks = l.buildPrefixBlockRestoreFn()
		}
		// Optional capability (leaf 05-03): stores exposing the edge
		// table power freeze-time persistence + expansion reads. Absent
		// = selection runs edge-free (pre-leaf-03 behavior).
		if mes, ok := store.(messageEdgesStore); ok {
			l.messageEdges = mes
		}
	}
}

// sessionToolCallReader is the narrow structural interface for reading
// persisted tool calls (wiring-followups-final leaf 02). Satisfied by
// session.SQLiteStore (and session.Store); asserted OPTIONALLY at restore
// time so readers without the capability restore exactly as before.
// MemoryStore satisfies it structurally too, returning empty (tool calls
// are only persisted in SQLite).
type sessionToolCallReader interface {
	GetToolCallsForMessages(messageIDs []int64) (map[int64][]session.ToolCall, error)
}

// buildConversationRestoreFn returns the restore function handed to
// ConversationStore.GetOrRestore on cache miss. It reads persisted
// messages, filters to user/assistant entries, sorts ascending by
// timestamp, and tail-caps to restoreMessageLimit (0 = all). Unknown IDs
// and empty histories return an empty (non-nil) slice with a nil error so
// GetOrRestore yields a fresh conversation.
//
// Leaf 02 (wiring-followups-final): when the reader ALSO satisfies
// sessionToolCallReader, the rebuild loop re-attaches persisted tool calls
// to assistant ChatMessages (message_id join, seq order, llm.ToolCalls
// shape) - a restored session no longer loses its tool-call record. The
// fetch is best-effort: any join failure logs a Warn and restores without
// tool calls, never failing the restore.
func (l *AgentLoop) buildConversationRestoreFn() func(id string) ([]llm.ChatMessage, error) {
	reader := l.sessionReader
	limit := l.restoreMessageLimit
	var toolReader sessionToolCallReader
	if tr, ok := reader.(sessionToolCallReader); ok {
		toolReader = tr
	}
	return func(id string) ([]llm.ChatMessage, error) {
		if reader == nil || id == "" {
			return []llm.ChatMessage{}, nil
		}
		// Both production stores treat limit<=0 as "no rows" (SQLite
		// LIMIT 0; MemoryStore min(offset+0, len)), so limit 0 must be
		// translated to a fetch-all sentinel. The reader has no count
		// API, so restore always fetches all rows (ascending store order)
		// and applies restoreMessageLimit as an in-memory TAIL cap below —
		// fetching only `limit` rows would return the OLDEST N.
		fetchLimit := math.MaxInt32
		rows, err := reader.GetMessages(id, 0, fetchLimit)
		if err != nil {
			// GetOrRestore falls back to a fresh conversation on error;
			// the error is logged by the caller (see logRestoreFailure).
			return nil, err
		}
		// Leaf 02: collect the user/assistant rows first so the join can
		// batch ONE GetToolCallsForMessages call over all assistant IDs
		// (never per-row store I/O).
		type kept struct {
			row  session.Message
			want bool // true = may carry tool calls (assistant row)
		}
		keptRows := make([]kept, 0, len(rows))
		var assistantIDs []int64
		for _, row := range rows {
			// User/assistant "message" rows plus C-C2 per-iteration assistant
			// rows (entry_type "tool_iteration") rebuild model-visible
			// history; system/anchor/summary/compaction rows must not leak
			// (leaf Notes). Stored reasoning never enters history - the
			// restored ChatMessage carries role/content/tool calls only.
			if row.EntryType != "message" && row.EntryType != entryTypeToolIteration {
				continue
			}
			if row.Role != string(llm.RoleUser) && row.Role != string(llm.RoleAssistant) {
				continue
			}
			isAssistant := row.Role == string(llm.RoleAssistant)
			if isAssistant && row.ID > 0 {
				assistantIDs = append(assistantIDs, row.ID)
			}
			keptRows = append(keptRows, kept{row: row, want: isAssistant})
		}
		// Best-effort tool-call join: one batched fetch keyed by message_id.
		// Any failure shape degrades to restore-without-tool-calls (Warn,
		// never an error -- the messages themselves already loaded fine).
		var callsByID map[int64][]session.ToolCall
		if toolReader != nil && len(assistantIDs) > 0 {
			fetched, ferr := toolReader.GetToolCallsForMessages(assistantIDs)
			if ferr != nil {
				l.logger.Warn("conversation restore: tool-call fetch failed; restoring without tool calls",
					"conversation", id,
					"error", ferr,
				)
			} else {
				callsByID = fetched
			}
		}
		out := make([]llm.ChatMessage, 0, len(keptRows))
		for _, k := range keptRows {
			msg := llm.ChatMessage{
				Role:    llm.Role(k.row.Role),
				Content: k.row.Content,
			}
			var toolMsgs []llm.ChatMessage
			if k.want && callsByID != nil {
				for _, tc := range callsByID[k.row.ID] {
					// B-06: only re-attach a call whose tool RESULT was
					// persisted, and rebuild the matching tool message beside
					// it. C-C2 persists the result on the tool-call row but
					// never a tool-role message row, so replaying a call that
					// carries no result produced an assistant tool_call with
					// no tool message — a dangling pair the model (and a
					// strict provider) can reject. An orphan call is dropped
					// instead.
					if strings.TrimSpace(tc.Result) == "" {
						continue
					}
					msg.ToolCalls = append(msg.ToolCalls, llm.ToolCall{
						ID:   tc.ToolCallID,
						Type: "function",
						Function: llm.ToolCallFunction{
							Name:      tc.ToolName,
							Arguments: tc.Arguments,
						},
					})
					toolMsgs = append(toolMsgs, llm.ChatMessage{
						Role:       llm.RoleTool,
						Content:    tc.Result,
						ToolCallID: tc.ToolCallID,
					})
				}
			}
			// An iteration row whose body and calls are both gone would replay
			// as an empty assistant message; drop it rather than ship a blank
			// turn artifact.
			if k.row.EntryType == entryTypeToolIteration &&
				strings.TrimSpace(msg.Content) == "" && len(msg.ToolCalls) == 0 {
				continue
			}
			out = append(out, msg)
			out = append(out, toolMsgs...)
		}
		// GetMessages returns ascending (SQLite ORDER BY id; memory store
		// is append-ordered). Rows were appended in store order, which the
		// contract treats as ascending timestamp; the tail cap below
		// preserves relative order. (Role/Content filtering already
		// happened above; the tail cap takes the MOST RECENT N, i.e. the
		// END of the ascending list.)
		if limit > 0 && len(out) > limit {
			out = out[len(out)-limit:]
		}
		// B-06 (reverse direction): the tail cap can slice a rebuilt
		// (assistant tool_call, tool result) pair in half, leaving a leading
		// tool-role message whose originating call is outside the retained
		// window — an orphan result, the mirror of an orphan call. Drop the
		// leading results so the restored history always starts on a call.
		for len(out) > 0 && out[0].Role == llm.RoleTool {
			out = out[1:]
		}
		return out, nil
	}
}

// buildPrefixBlockRestoreFn returns the block-rehydration half of the
// restore path (context-engineering 04-04): a closure over the store's
// GetPrefixBlocks read. The persisted compaction rows are NOT message rows
// (the message filter in buildConversationRestoreFn correctly excludes
// them), so the block TEXTS load through this separate reader and rehydrate
// onto the conversation BEFORE the first render. Nil when no block reader
// is wired (restore without blocks, byte-identical to the pre-feature path).
func (l *AgentLoop) buildPrefixBlockRestoreFn() func(id string) ([]string, error) {
	blocks := l.prefixBlockReader
	if blocks == nil {
		return nil
	}
	return func(id string) ([]string, error) {
		return blocks.GetPrefixBlocks(id)
	}
}

// logRestoreFailure logs a restore failure exactly once per turn-path
// acquisition. The conversation is already a fresh instance at this point,
// so the turn proceeds unaffected.
func (l *AgentLoop) logRestoreFailure(id string, err error) {
	l.logger.Warn("conversation restore failed; starting fresh",
		"conversation", id,
		"error", err,
	)
}

// SetBranchManager wires a branch manager for in-memory cache coordination.
// Stub implementation: the branch manager reference is retained for future use.
func (l *AgentLoop) SetBranchManager(mgr any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if mgr != nil {
		if bm, ok := mgr.(branchManager); ok {
			l.branchManager = bm
		}
	}
}

// SetMCPServerLister wires a callback that returns current MCP server info.
// Used by the system prompt builder to include available MCP tools.
func (l *AgentLoop) SetMCPServerLister(lister func() []MCPServerInfo) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if lister != nil {
		l.mcpServerLister = lister
	}
}

// SetWorkingDir updates the working directory for artifact scanning.
// Safe to call concurrently. Nil-safe: a nil receiver is a no-op.
func (l *AgentLoop) SetWorkingDir(path string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.workingDir = path
}

// GetWorkingDir returns the current working directory.
// Safe to call concurrently. Returns "" for a nil receiver.
func (l *AgentLoop) GetWorkingDir() string {
	if l == nil {
		return ""
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.workingDir
}

// SetUnattendedPosture updates the loop's C6 unattended-posture identity
// (leaf 03/01). The chat handler stamps it before a scheduler-delivered
// turn and clears it (zero value) after, so an interactive turn on the
// same session loop never inherits a stale posture. Safe to call
// concurrently. Nil-safe: a nil receiver is a no-op.
func (l *AgentLoop) SetUnattendedPosture(p tools.UnattendedPosture) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.unattendedPosture = p
}

// GetUnattendedPosture returns the loop's current unattended posture.
// Safe to call concurrently. Returns the zero value for a nil receiver.
func (l *AgentLoop) GetUnattendedPosture() tools.UnattendedPosture {
	if l == nil {
		return tools.UnattendedPosture{}
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.unattendedPosture
}

// GetSessionID returns the session identifier this loop belongs to.
// Safe to call concurrently.
func (l *AgentLoop) GetSessionID() string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.sessionID
}

// GetAgentID returns the agent identity this loop was built for
// (WithAgentID; registry createLoop stamps spec.ID). Empty for loops
// constructed without an identity — the daemon template loop, whose
// sessions clone it via ConfigSnapshot and stamp the template's own id.
// Safe to call concurrently; returns "" for a nil receiver.
func (l *AgentLoop) GetAgentID() string {
	if l == nil {
		return ""
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.agentID
}

// SetAgentID rebinds the agent identity on a live loop and forwards it to
// the loop's executor (the WithExecutorAgentID lane, snapshotted into
// details["agent_id"] at every permission check). The voice turn runner
// (caller-authz leaf 02, O5) stamps per-session VOICE clones with the
// bound employee id so the PreExecChecker routes the employee
// constitution gate; loops built without an identity or turned with no
// employee keep their construction-time id. Rebinding does NOT touch the
// Manager cache key — that derives from the TEMPLATE's agentID, and the
// template is never mutated here (the voice lane clones, the daemon
// template stays "default"). Nil-safe; empty id is a no-op.
func (l *AgentLoop) SetAgentID(id string) {
	if l == nil || id == "" {
		return
	}
	l.mu.Lock()
	if l.agentID == id {
		l.mu.Unlock()
		return
	}
	l.agentID = id
	exec := l.executor
	l.mu.Unlock()
	// Executor forward outside the loop lock (lock order l.mu -> e.mu is
	// the ConfigSnapshot precedent; never held together here).
	if exec != nil {
		exec.SetAgentID(id)
	}
}

// SetDetectionContext wires the client-side detection context (CWD, detected
// project, CLI args) captured at session creation. Nil-safe per CLAUDE.md
// setter convention.
func (l *AgentLoop) SetDetectionContext(dc *DetectionContext) {
	if dc == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.detectionContext = dc
}

// GetDetectionContext returns the detection context, or nil if not set.
// Safe to call concurrently.
func (l *AgentLoop) GetDetectionContext() *DetectionContext {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.detectionContext
}

// SetProjectID sets the bound project identifier for this loop's session.
// Safe to call concurrently.
func (l *AgentLoop) SetProjectID(pid string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.projectID = pid
}

// GetProjectID returns the bound project identifier (empty string if unset).
// Safe to call concurrently.
func (l *AgentLoop) GetProjectID() string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.projectID
}

// SetWorkerID sets the worker slot identifier within the session pool.
// Safe to call concurrently.
func (l *AgentLoop) SetWorkerID(wid int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.workerID = wid
}

// GetWorkerID returns the worker slot identifier (zero if unset).
// Safe to call concurrently.
func (l *AgentLoop) GetWorkerID() int {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.workerID
}

// SetActive atomically sets the has-pending-work flag.
func (l *AgentLoop) SetActive(v bool) {
	l.isActive.Store(v)
}

// SetBudgetConfig overrides the hierarchical budget totals. When total > 0,
// the BudgetHierarchy is rebuilt with the new task budget and the provided
// options (reserved ratio, warning thresholds, carryover/borrowing toggles).
// opts is a BudgetHierarchyOptions struct; zero-valued fields fall back to
// sensible defaults. Nil-guarded per CLAUDE.md.
func (l *AgentLoop) SetBudgetConfig(total int, opts BudgetHierarchyOptions) {
	if l == nil || total <= 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	reservedRatio := opts.effectiveReservedRatio()
	reserved := max(int(float64(total)*reservedRatio), 0)
	phaseBudget := total - reserved
	if phaseBudget < 1 {
		phaseBudget = total // no meaningful phase budget; use full total
	}
	l.budgetHierarchy = NewBudgetHierarchyWithConfig(total, []string{"default"}, []int{phaseBudget}, opts)
	if err := l.budgetHierarchy.SelectPhaseBudget("default"); err != nil {
		if l.logger != nil {
			l.logger.Warn("SetBudgetConfig: failed to select default phase", "error", err)
		}
	}
	// The multi-turn tracker is part of the same opt-in budget: create it here
	// (never in the constructor) so a loop without a configured budget has
	// neither a hierarchy nor a wrap-up nudge. The per-turn and max-turn split
	// is derived from the configured total because meept.json5 carries one
	// number; a quarter of the task budget per turn across ten turns keeps the
	// wrap-up roughly one turn before the phase budget would run out.
	if l.budgetTracker == nil {
		l.budgetTracker = NewTurnBudgetTracker(total, total/4, 10)
	}
}

// SetParallelismConfig proxies parallelism settings to the executor's
// AdaptiveParallelismLimiter. Profiles map keys: "io_bound", "cpu_bound",
// "stateful", "exclusive". Nil-guarded per CLAUDE.md.
func (l *AgentLoop) SetParallelismConfig(baseParallelism int, profiles map[string]int) {
	if l == nil {
		return
	}
	l.mu.RLock()
	executor := l.executor
	l.mu.RUnlock()
	if executor == nil {
		return
	}
	executor.SetParallelismConfig(baseParallelism, profiles)
}

// IsActive atomically returns whether this loop has pending work.
func (l *AgentLoop) IsActive() bool {
	return l.isActive.Load()
}

// HookRegistry returns the agent loop's hook registry.
// Returns nil if the hook registry was not wired via WithHookRegistry.
func (l *AgentLoop) HookRegistry() *HookRegistry {
	if l == nil {
		return nil
	}
	return l.hookRegistry
}

// SetBeforeToolCallHook registers a BeforeToolCallHook on the loop's hook
// registry under the given name (decision-model leaf 03 wiring seam; follows
// the nil-guarded Set* injection pattern). Nil-safe on both the loop and the
// registry and the hook: any nil is a silent no-op, so wiring the gate on a
// loop without a registry (or with the feature disabled) never panics and
// never alters behavior.
func (l *AgentLoop) SetBeforeToolCallHook(name string, priority HookPriority, hook BeforeToolCallHook) {
	if l == nil || l.hookRegistry == nil || hook == nil {
		return
	}
	l.hookRegistry.RegisterBeforeToolCall(name, priority, hook)
}
