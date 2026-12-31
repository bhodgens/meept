package agent

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/session"
)

// ArmTurnDifficulty arms THIS turn's classified routing difficulty
// (sovereign-router-parity leaf 07 / Contract C11, R7) on the loop via the
// same one-shot seam shape as ApplyRequestModel: set before the turn's
// reasoning cycle runs, consumed by the FIRST alias resolve, never persisted.
// Zero (or a negative level) is a no-op — an unclassified turn keeps R7
// fully inert (no arm, byte-identical resolve). Thread-safe (l.mu).
func (l *AgentLoop) ArmTurnDifficulty(difficulty int) {
	if difficulty <= 0 {
		return
	}
	l.mu.Lock()
	l.armedTurnDifficulty = difficulty
	l.mu.Unlock()
}

// ArmQueueAliases arms THIS turn's session-level queue alias ids (identity
// canonicalization, 20261121-interactive-usability leaf 01, fix 1) via the
// same one-shot seam shape as ArmTurnDifficulty. The task->session linkage
// lives in the job processor (the task's LinkedSessions), not in the loop —
// so the processor arms the alias before RunOnce, and RunOnceWithParts
// consumes it when RegisterActiveQueue runs, registering the SAME queue
// entry under the session-level conversation id as an exact-key alias.
// Empty ids are dropped; a no-op with nothing left. Thread-safe (l.mu).
func (l *AgentLoop) ArmQueueAliases(aliasIDs []string) {
	filtered := make([]string, 0, len(aliasIDs))
	for _, id := range aliasIDs {
		if id != "" {
			filtered = append(filtered, id)
		}
	}
	if len(filtered) == 0 {
		return
	}
	l.mu.Lock()
	l.queueAliasIDs = filtered
	l.mu.Unlock()
}

// consumeQueueAliases reads and clears the armed session-level queue alias
// ids for this turn's registration. One-shot: RunOnceWithParts consumes the
// arm exactly once at queue-registration time so a stale alias can never
// outlive its turn (the resetTurnGuards class). Callers on the turn
// goroutine only.
func (l *AgentLoop) consumeQueueAliases() []string {
	l.mu.Lock()
	ids := l.queueAliasIDs
	l.queueAliasIDs = nil
	l.mu.Unlock()
	return ids
}

// deriveSessionQueueAliases derives the owning session's identity keys for
// THIS turn's queue registration from the loop's session store
// (direct-dispatch alias arming, 07-bench residual F-STEER-R7). The one-shot
// ArmQueueAliases arm only fires on the async step-job lane (the daemon's
// AgentJobProcessor knows the task->session linkage); chat-lane turns --
// the direct-dispatch shape (ChatHandler.sessionLoop -> GetOrCreateWired
// clone -> RunOnceWithParts) and the interactive dispatch shape alike --
// never armed anything, so the queue registered under exactly ONE
// conversation key and a steer addressed by the session's PRIMARY
// session-... id 404'd (rig runs 3-7, "queue not found").
//
// Resolution mirrors the loop's other session lookups
// (session.ResolveThreadConversationID): the conversation id may be the
// session's OWN conversation id, its PRIMARY id, or a thread-scoped id.
// The derived keys are every stored identity that differs from the
// registration key -- session.ID and session.ConversationID -- so the SAME
// QueueEntry is addressable by any shape the surfaces accept. Read-only
// store reads; a nil store, an unresolvable session, or an empty key arms
// nothing (byte-identical behavior). Runs on the turn goroutine at
// registration time only.
func (l *AgentLoop) deriveSessionQueueAliases(conversationID string) []string {
	if conversationID == "" || l.sessionStore == nil {
		return nil
	}
	sess := session.ResolveThreadConversationID(conversationID,
		l.sessionStore.GetByConversationID, l.sessionStore.Get)
	if sess == nil {
		return nil
	}
	aliases := make([]string, 0, 2)
	for _, id := range []string{sess.ID, sess.ConversationID} {
		if id == "" || id == conversationID {
			continue
		}
		if !slices.Contains(aliases, id) {
			aliases = append(aliases, id)
		}
	}
	if len(aliases) == 0 {
		return nil
	}
	l.logger.Debug("Direct-dispatch queue aliases derived",
		"conversation_id", conversationID,
		"session_id", sess.ID,
		"alias_count", len(aliases),
	)
	return aliases
}

// turnDifficultyCtxKey carries THIS execution's classified routing difficulty
// on the turn context — the ctx twin of the one-shot loop latch. The
// task-scoped loop is SHARED by every concurrent step job of one task, so a
// latch cannot be authoritative for a running step (B-11, the same class as
// the C-01 posture fix): the step-job processor stamps the level per Process
// call and the reader prefers it, so a sibling job's arm/consume never leaks
// in. The latch stays the fallback for the dispatch lanes, which arm it
// one-shot and consume it synchronously at the dispatch clock.
type turnDifficultyCtxKey struct{}

// ContextWithTurnDifficulty stamps a classified difficulty onto the turn ctx.
// A level <= 0 stores nothing (an unclassified turn keeps R7 inert).
func ContextWithTurnDifficulty(ctx context.Context, difficulty int) context.Context {
	if difficulty <= 0 || ctx == nil {
		return ctx
	}
	return context.WithValue(ctx, turnDifficultyCtxKey{}, difficulty)
}

// TurnDifficultyFromContext reads the ctx-carried difficulty for THIS
// execution. ok=false when the turn carried none (interactive lanes, or an
// unclassified dispatch) — the caller then falls back to the loop latch.
func TurnDifficultyFromContext(ctx context.Context) (int, bool) {
	if ctx == nil {
		return 0, false
	}
	d, ok := ctx.Value(turnDifficultyCtxKey{}).(int)
	if !ok || d <= 0 {
		return 0, false
	}
	return d, true
}

// consumeTurnDifficulty reads and clears the armed per-turn difficulty for
// this resolve. The ctx value WINS over the loop latch (B-11): a step-job
// execution carries its own level on ctx, and the shared loop's latch is only
// the fallback for the dispatch lanes, which arm it one-shot per turn
// (dispatcher RouteToAgent) and consume it at the dispatch clock.
func (l *AgentLoop) consumeTurnDifficulty(ctx context.Context) int {
	if d, ok := TurnDifficultyFromContext(ctx); ok {
		return d
	}
	l.mu.Lock()
	d := l.armedTurnDifficulty
	l.armedTurnDifficulty = 0
	l.mu.Unlock()
	return d
}

// ResolveTurnModel runs the session loop's alias resolution at the DISPATCH
// clock (sovereign-router-parity leaf 07, R7): async task dispatch never
// routes through this loop's reasoning cycle (the step job runs on a
// task-scoped loop that may hold no alias), so without this the escalation
// turn's difficulty never reaches the sticky predicate keyed by THIS
// session. The resolve consumes the one-shot armed difficulty and applies
// the frozen C8 semantics — a pin created for an easier turn releases and
// re-pins at the rotation head with reason sticky_difficulty_increase, and
// the updated pin serves the session's NEXT turn. No alias on the loop (or
// no resolver) is a no-op. Resolve errors are DEBUG-logged, never fatal:
// routing observability and pin state must not break the dispatch.
func (l *AgentLoop) ResolveTurnModel() {
	l.mu.RLock()
	ref := l.modelRef
	sid := l.sessionID
	l.mu.RUnlock()
	if ref == "" || l.resolver == nil || !l.resolver.HasAlias(ref) {
		return
	}
	// Dispatch clock carries no turn ctx, so the ctx-carried difficulty is
	// absent and consumeTurnDifficulty falls back to the loop's one-shot
	// latch (the documented dispatch-lane fallback).
	if _, err := l.resolver.ResolveForAliasDifficulty(ref, sid, l.consumeTurnDifficulty(context.Background())); err != nil {
		l.logger.Debug("Dispatch-time turn model resolve failed",
			"alias", ref,
			"session_id", sid,
			"error", err,
		)
	}
}

// applyExposureGate is the warn-once capability-gate downgrade for the
// as-needed tool-exposure mechanism (dynamic-tools leaf 05, design §5.2.1).
// When "search" exposure is configured (per-model > per-agent > global
// resolution chain) but the active model is not frontier-class, the
// effective tier reverts to "predicted" and exactly ONE warn line is emitted
// naming the model. Repeat overrides to the same model ref do not re-log
// (warn-once-per-model, the §5.2.1 contract). No-op when the tier is not
// "search" or the model is frontier-class (byte-identical legacy payload).
// Thread-safe: takes l.mu.
func (l *AgentLoop) applyExposureGate(modelRef string, mc *llm.ModelConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// Gate engages only when "search" is configured somewhere in the
	// resolution chain. The e2e drives it through the global [agent.tools]
	// tier; a per-model or per-agent "search" engages identically.
	searchConfigured := l.schemaModeCfg.ToolExposure == string(ExposureSearch)
	if !searchConfigured && mc != nil {
		searchConfigured = mc.ToolExposure == string(ExposureSearch)
	}
	if !searchConfigured && l.spec != nil {
		searchConfigured = l.spec.ToolExposure == string(ExposureSearch)
	}
	if !searchConfigured {
		return // not the "search" tier: no frontier gate, legacy payload.
	}
	// The capability gate: a frontier model keeps "search" (no downgrade).
	if IsFrontierClass(mc) {
		return
	}
	// warn-once-per-model-ref.
	if l.exposureDowngradeWarned == nil {
		l.exposureDowngradeWarned = make(map[string]struct{})
	}
	if _, seen := l.exposureDowngradeWarned[modelRef]; seen {
		return
	}
	l.exposureDowngradeWarned[modelRef] = struct{}{}
	l.logger.Warn("not frontier-class; search downgraded to predicted",
		"model", modelRef,
		"agent_id", l.agentID,
	)
}

// ensureExposurePlan returns the per-conversation (episode) tool-exposure
// plan, building it on first use. It is a no-op (nil) when the dynamic flag
// is off, so payload scoping and activation never engage. The plan is keyed
// by conversation: a new conversation is a new episode (design §2.2), and the
// active set is frozen for the episode except append-only promotions.
// Thread-safe via exposureMu.
func (l *AgentLoop) ensureExposurePlan(conversationID string) *ExposurePlan {
	if !l.schemaModeSet || !l.schemaModeCfg.DynamicToolExposure {
		return nil
	}
	l.exposureMu.Lock()
	defer l.exposureMu.Unlock()
	if l.exposurePlans == nil {
		l.exposurePlans = make(map[string]*ExposurePlan)
	}
	if p, ok := l.exposurePlans[conversationID]; ok {
		return p
	}
	var mc *llm.ModelConfig
	if l.llmClient != nil {
		mc = l.llmClient.Config()
	}
	agentMode := ""
	if l.spec != nil {
		agentMode = l.spec.ToolExposure
	}
	mode := EffectiveExposureMode(mc, agentMode, l.schemaModeCfg.ToolExposure, true)
	var known []string
	if l.registry != nil {
		for _, t := range l.registry.List() {
			known = append(known, t.Name())
		}
	}
	// bughunt agent-core F-2: the ceiling is the agent's EXECUTABLE view —
	// the per-loop filtered registry (canonical registry names, grant
	// aliases resolved, group intersection already applied by
	// filterTools/ScopedToolNames) — NOT the raw declared grant names
	// (spec.AllTools returns "shell_execute" where the registry serves
	// "shell", so Promote mis-refused every alias'd grant). It also
	// skipped the group denial entirely; a live execution gate (F-1) made
	// that a permission bypass. The meta pair is UNIONed: design §1 layer
	// 3 makes the discoverer+expander always-active in dynamic modes, and
	// most AGENT.md specs never grant them — without the union, agents
	// would have no recovery path under the hard gate.
	var ceiling []string
	if l.registry != nil {
		ceiling = append([]string(nil), known...)
	} else if l.spec != nil {
		ceiling = l.spec.GrantedToolNames()
	}
	if len(ceiling) > 0 {
		seenC := make(map[string]struct{}, len(ceiling)+2)
		for _, c := range ceiling {
			seenC[c] = struct{}{}
		}
		for _, m := range metaTools {
			if _, ok := seenC[m]; !ok {
				ceiling = append(ceiling, m)
			}
		}
	}
	plan := NewExposurePlan(mode, nil, l.schemaModeCfg.PredictedBudget, ceiling, known, l.registry)
	l.exposurePlans[conversationID] = plan
	return plan
}

// exposurePlanFor returns the conversation's armed plan, or nil when the
// feature is off / not yet armed. Read-only; used at the payload site to
// scope the LLM tool definitions to the active set (the token saving).
func (l *AgentLoop) exposurePlanFor(conversationID string) *ExposurePlan {
	l.exposureMu.Lock()
	defer l.exposureMu.Unlock()
	if l.exposurePlans == nil {
		return nil
	}
	return l.exposurePlans[conversationID]
}

// activateViewedTool promotes the tool the model just viewed via tool_view
// into the episode's active set (design §3.2/§6: append-only promotion, one
// bounded prefix re-cache). Loop-side activation: the agent package cannot
// import internal/tools/builtin (import cycle, loop.go:10433), so the shared
// tool_view instance cannot carry per-loop plans; the loop sees every tool
// call and promotes here. No-op when the feature is off or the call did not
// succeed.
func (l *AgentLoop) activateViewedTool(conversationID string, call llm.ToolCall, success bool) {
	if !success {
		return
	}
	plan := l.exposurePlanFor(conversationID)
	if plan == nil {
		return
	}
	var args struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
		return
	}
	if args.Name == "" {
		return
	}
	if err := plan.Promote(args.Name); err != nil {
		l.logger.Warn("dynamic-tools: activation refused",
			"tool", args.Name, "conversation", conversationID, "err", err.Error())
		return
	}
	l.logger.Debug("dynamic-tools: tool activated",
		"tool", args.Name, "conversation", conversationID)
}

// toolsetChatOptions returns the chat option that sends the finalized tool
// definitions to the model (session-fidelity C-C3). It is the single send
// point for tool declarations in the loop: an empty tool set or a
// warning-zone turn (where tools are withheld so the model wraps up in
// text) yields no option, so the llm layer records toolset_hash "" /
// tool_count 0 and stores no blob. Otherwise llm.WithTools stamps the
// sha256 hash of the exact slice passed here — the finalized,
// prefix-stabilized definitions, never re-sorted — so the recorded hash and
// stored blob match the declaration actually offered.
func (l *AgentLoop) toolsetChatOptions(tools []llm.ToolDefinition, warningZone bool) []llm.ChatOption {
	if warningZone || len(tools) == 0 {
		return nil
	}
	return []llm.ChatOption{llm.WithTools(tools)}
}

// assistantTurnMeta is the per-assistant-message metadata the loop captures
// at the response seam so chat persistence can stamp each iteration row with
// its own reasoning and response timestamp (session-fidelity C-C2). It lives
// OUTSIDE llm.ChatMessage deliberately: provider-bound history stays stripped
// of reasoning (llm.StripThinking / conversation history invariant).
type assistantTurnMeta struct {
	Reasoning string
	Timestamp time.Time
}

type assistantMetaLog struct {
	mu      sync.Mutex
	entries map[int]assistantTurnMeta // assistant-message ordinal -> meta
}

// maxAssistantTurnMetaLogs bounds assistantTurnMetaStore. Conversation keys
// are pointers, so an unbounded map retains every *Conversation ever served
// for the life of the process. Metadata is read at turn persistence right
// after the loop records it, so only the newest conversations can still be
// live; evict the least-recently-recorded entry past the cap.
const maxAssistantTurnMetaLogs = 64

// assistantTurnMetaCache maps *Conversation -> *assistantMetaLog with a
// bounded, least-recently-recorded eviction order. Keying on the
// conversation object (not its id) guarantees the persist path, which
// resolves the same *Conversation through the loop store, finds the records
// even when session_id and conversation_id differ.
type assistantTurnMetaCache struct {
	mu    sync.Mutex
	logs  map[*Conversation]*assistantMetaLog
	order []*Conversation // least-recently-recorded first
}

var assistantTurnMetaStore = &assistantTurnMetaCache{
	logs: make(map[*Conversation]*assistantMetaLog),
}

func (c *assistantTurnMetaCache) logFor(conv *Conversation) *assistantMetaLog {
	c.mu.Lock()
	defer c.mu.Unlock()
	if log, ok := c.logs[conv]; ok {
		// Refresh recency: drop the old position, re-append at the tail.
		for i, k := range c.order {
			if k == conv {
				c.order = append(c.order[:i], c.order[i+1:]...)
				break
			}
		}
		c.order = append(c.order, conv)
		return log
	}
	log := &assistantMetaLog{entries: make(map[int]assistantTurnMeta)}
	c.logs[conv] = log
	c.order = append(c.order, conv)
	for len(c.order) > maxAssistantTurnMetaLogs {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.logs, oldest)
	}
	return log
}

func (c *assistantTurnMetaCache) lookup(conv *Conversation) *assistantMetaLog {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.logs[conv]
}

func assistantTurnMetaLogFor(conv *Conversation) *assistantMetaLog {
	return assistantTurnMetaStore.logFor(conv)
}

func countAssistantMessages(conv *Conversation) int {
	if conv == nil {
		return 0
	}
	n := 0
	for _, m := range conv.GetMessages() {
		if m.Role == llm.RoleAssistant {
			n++
		}
	}
	return n
}

// recordAssistantTurnMeta captures the response's reasoning and response
// clock under the assistant-message ordinal its message is about to take.
// Called at the loop seam BEFORE the message is appended to conv.
func recordAssistantTurnMeta(conv *Conversation, response *llm.Response) {
	if conv == nil || response == nil {
		return
	}
	ordinal := countAssistantMessages(conv)
	log := assistantTurnMetaLogFor(conv)
	log.mu.Lock()
	for k := range log.entries {
		if k < ordinal-64 {
			delete(log.entries, k)
		}
	}
	log.entries[ordinal] = assistantTurnMeta{
		Reasoning: response.Reasoning,
		Timestamp: time.Now().UTC(),
	}
	log.mu.Unlock()
}

// lookupAssistantTurnMeta returns the captured metadata for one assistant
// message ordinal (zero value when nothing was recorded, e.g. restored
// conversations or scripted tests).
func lookupAssistantTurnMeta(conv *Conversation, ordinal int) assistantTurnMeta {
	if conv == nil {
		return assistantTurnMeta{}
	}
	log := assistantTurnMetaStore.lookup(conv)
	if log == nil {
		return assistantTurnMeta{}
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	return log.entries[ordinal]
}

// scopeDefinitionsToActive keeps only the tool definitions whose name is in
// active (the per-conversation exposure plan's active set), preserving the
// parent registry's definition order. StabilizeToolPrefix (downstream) sorts
// the surviving set deterministically, so an append-only promotion splices
// into that sorted order and produces exactly ONE bounded prefix-change event
// (design §4.3) - never per-turn churn. Unlisted tools are simply absent from
// the payload. This is the token saving: active tools ship, the rest do not.
func (l *AgentLoop) scopeDefinitionsToActive(defs []llm.ToolDefinition, active []string) []llm.ToolDefinition {
	if len(defs) == 0 || len(active) == 0 {
		return defs
	}
	want := make(map[string]struct{}, len(active))
	for _, n := range active {
		want[n] = struct{}{}
	}
	filtered := make([]llm.ToolDefinition, 0, len(active))
	for _, d := range defs {
		if _, ok := want[d.Function.Name]; ok {
			filtered = append(filtered, d)
		}
	}
	return filtered
}

// maxTransformFixpointPasses caps the transform-context fixpoint loop per
// reasoningCycle iteration (wiring-gap leaf 02). RunTransformContext
// short-circuits on the first Modified=true hook, so composing several
// transforms (secret-obfuscation then pii-restore) requires repeated passes;
// the cap bounds a hook that never reports Modified=false.
const maxTransformFixpointPasses = 5

// cloneMessagesForTransform copies the message slice (including ToolCalls
// slices and Parts slices) so transform hooks that mutate elements in place
// cannot write placeholders into conversation history. GetWindowedMessages
// results feed later turns; the transform lane must only reshape what THIS
// LLM call sees.
//
// R2-3 (regression-review 2026-11-11): the clone previously shared the Parts
// backing array — AddUserMessageWithParts stores Parts in history, and the
// C18 pre-LLM masking (MaskOutboundScoped writes p.Text through &Parts[j])
// then wrote [PII:*] tokens through the shared slice into the stored
// history. Parts are deep-copied here like ToolCalls, so masking a
// provider-bound message leaves the history-stored Parts byte-identical
// (HISTORY NON-MUTATION).
func cloneMessagesForTransform(messages []llm.ChatMessage) []llm.ChatMessage {
	cloned := make([]llm.ChatMessage, len(messages))
	copy(cloned, messages)
	for i := range cloned {
		if len(cloned[i].ToolCalls) > 0 {
			tc := make([]llm.ToolCall, len(cloned[i].ToolCalls))
			copy(tc, cloned[i].ToolCalls)
			cloned[i].ToolCalls = tc
		}
		if len(cloned[i].Parts) > 0 {
			parts := make([]llm.ContentPart, len(cloned[i].Parts))
			copy(parts, cloned[i].Parts)
			cloned[i].Parts = parts
		}
	}
	return cloned
}

// applyTurnModification applies a PrepareNextTurn hook's TurnModification to
// the loop so it takes effect on the next LLM call in reasoningCycle:
//   - ExtraMessages non-empty -> staged in pendingHookMessages; reasoningCycle
//     prepends them to the next call's message slice (one-shot, then clears).
//   - ModelOverride non-empty -> routed through the existing SetModelOverride
//     seam (one-shot); no second override channel is introduced.
//   - Modified false / zero-value modification -> true no-op: no allocations,
//     no override churn, no message duplication.
//
// Hook errors: RunPrepareNextTurn returns no error, so hook failures surface
// as panics; the call site recovers those (see reasoningCycle). This helper
// itself never fails.
func (l *AgentLoop) applyTurnModification(mod TurnModification) {
	if !mod.Modified {
		return
	}
	if len(mod.ExtraMessages) > 0 {
		l.mu.Lock()
		l.pendingHookMessages = append(l.pendingHookMessages, mod.ExtraMessages...)
		l.mu.Unlock()
	}
	if mod.ModelOverride != "" {
		l.SetModelOverride(mod.ModelOverride)
	}
}

// deriveRoutingPath builds a routing context string for shadow training
// capture. It joins all injected skills with commas (e.g. "skill:coding,tests")
// and falls back to the configured model reference / alias (e.g. "alias:default").
// Returns "" when no routing context is available.
func (l *AgentLoop) deriveRoutingPath() string {
	l.mu.RLock()
	defer l.mu.RUnlock()

	if len(l.lastInjectedSkills) > 0 {
		return "skill:" + strings.Join(l.lastInjectedSkills, ",")
	}
	if l.modelRef != "" {
		return "alias:" + l.modelRef
	}
	return ""
}
