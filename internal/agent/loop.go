package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/caimlas/meept/internal/agent/contextalloc"
	"github.com/caimlas/meept/internal/agent/prompts"
	"github.com/caimlas/meept/internal/bus"
	"github.com/caimlas/meept/internal/compress"
	"github.com/caimlas/meept/internal/config"
	"github.com/caimlas/meept/internal/groups"
	"github.com/caimlas/meept/internal/learning"
	"github.com/caimlas/meept/internal/llm"
	"github.com/caimlas/meept/internal/memory/memvid"
	"github.com/caimlas/meept/internal/metrics"
	"github.com/caimlas/meept/internal/repomap"
	intsecurity "github.com/caimlas/meept/internal/security"
	"github.com/caimlas/meept/internal/session"
	"github.com/caimlas/meept/internal/shadow"
	"github.com/caimlas/meept/internal/skills"
	"github.com/caimlas/meept/internal/task"
	"github.com/caimlas/meept/internal/tools"
	"github.com/caimlas/meept/pkg/security"
)

// Default values for the agent loop.
const (
	DefaultMaxIterations = 25
	DefaultTimeout       = 5 * time.Minute
)

// Error types for the agent loop.
var (
	ErrMaxIterationsReached        = errors.New("maximum iterations reached")
	ErrContextCancelled            = errors.New("context cancelled")
	ErrNoLLMClient                 = errors.New("no LLM client configured")
	ErrCycleDetected               = errors.New("agent detected a cycle in tool calls")
	ErrConvergenceDetected         = errors.New("agent responses converged without progress")
	ErrConversationBudgetExhausted = errors.New("conversation token budget exhausted")
	ErrNoSkill                     = errors.New("skill is nil")
	// ErrNudgeBudgetExhausted is the F-A3 honest-failure sentinel: a
	// corrective-nudge class spent its per-turn budget and the behaviour
	// persisted, so the step terminalizes with an error instead of
	// appending more nudges to the context ladder. Callers can
	// errors.Is-classify it to distinguish "gave up on repeated
	// unbacked claims" from a transport or guard failure.
	ErrNudgeBudgetExhausted = errors.New("nudge budget exhausted")
	// ErrToolRepeatExhausted is the repeat-error-breaker honest-failure
	// sentinel (tool-boundary-hardening leaf 02): the same tool with the
	// same input failed with the same error maxIdenticalToolErrors times in
	// one logical work scope, so the loop refused further identical calls
	// and terminalized the turn. errors.Is-classifiable, mirroring
	// ErrCycleDetected, so callers distinguish "gave up on a doomed call"
	// from a transport or guard failure.
	ErrToolRepeatExhausted = errors.New("tool repeated identical failures")
	// ErrAgentBlocked is returned by attemptStateRecovery when the state
	// machine is in StateBlocked and requires external action (approval or
	// rate-limit lift). It wraps the triggering error so callers retain the
	// original context.
	ErrAgentBlocked = errors.New("agent blocked awaiting external action")
	// ErrTurnParked is returned by chatWithFailoverRaw when the turn was
	// parked (throttle / endpoint-block) and scheduled for resume by the
	// TurnParker instead of being answered now. It is not a failure: the
	// loop's callers map it to an empty reply with no error, per the parked
	// turn contract ("a parked turn must not surface an error"). Check
	// with errors.Is; errors.As on *llm.Response would match a nil
	// *llm.Response, so the value side is NOT a reliable signal.
	ErrTurnParked = errors.New("turn parked for later resume")
)

// Evidence prompt section instructs agents to substantiate their claims.
const evidenceSection = `## Evidence Requirements

You must substantiate every claim with verifiable evidence. Without evidence, task validation will fail.

Tool calls are how work happens: if a task needs a file read, written, run,
or extracted, call the tool. The evidence below documents work that tools
already performed — it never replaces making the tool call. Do not return
requested data as prose when a tool exists that produces it.

**Claims**: Explicit statements of what was accomplished.
- "Created file config.json at /Users/caimlas/.meept/config.json"
- "Modified the StartServer function in server.go"

**Evidence**: Proof that your claims are true. A tool's own RETURN VALUE
is evidence — cite what the tool result already gave you (paths, sizes,
hashes, exit codes). Do NOT re-invoke a tool to "verify" what its result
already reported: file_write's result IS the existence/size proof for the
write, and re-reading a file you just wrote wastes a turn and trips the
repeat-call cycle detector.
- For file operations: the file_write result's path, size, and hash fields
- For shell commands: exit code, relevant output excerpts
- For API calls: response body or HTTP status code

**Evidence format** (include in your final response, after your tool calls
have returned):

{
  "claims": ["Created config.json at /Users/caimlas/.meept/config.json"],
  "evidence": [
    {"type": "file_exists", "path": "/Users/caimlas/.meept/config.json", "size": 1234},
    {"type": "file_hash", "path": "/Users/caimlas/.meept/config.json", "sha256": "abc123..."}
  ]
}`

// compressionPrompt is injected into the system prompt when compression is active.
// It tells the agent how to handle compressed content and retrieve full results.
const compressionPrompt = `CONTEXT COMPRESSION ACTIVE:
- Large tool outputs are compressed to save context space
- Compressed content shows: [N items compressed to X tokens, hash=abc123]
- To retrieve full content, use: mcc_retrieve(hash="abc123")
- Originals are retained for 1 hour`

// DetectionConfig holds configuration for cycle and convergence detection.
type DetectionConfig struct {
	// CycleDetection: minimum consecutive similar tool calls to trigger
	CycleThreshold int

	// ConvergenceDetection: minimum consecutive similar responses to trigger
	ConvergenceThreshold int

	// HistorySize: how many iterations to keep in history
	HistorySize int
}

// DefaultDetectionConfig returns sensible detection defaults.
func DefaultDetectionConfig() DetectionConfig {
	return DetectionConfig{
		CycleThreshold:       3, // 3 similar tool calls in a row
		ConvergenceThreshold: 3, // 3 similar responses in a row
		HistorySize:          10,
	}
}

// cycleDetector tracks tool calls to detect repeated patterns.
type cycleDetector struct {
	mu       sync.Mutex
	history  []toolCallSignature
	streak   int // trailing run of identical (tool, args) calls
	config   DetectionConfig
	logger   *slog.Logger
	lastWarn time.Time
}

// toolCallSignature represents a simplified tool call for cycle detection.
type toolCallSignature struct {
	tool      string
	argHash   string // hash of arguments
	timestamp time.Time
}

// newCycleDetector creates a new cycle detector.
func newCycleDetector(config DetectionConfig, logger *slog.Logger) *cycleDetector {
	return &cycleDetector{
		history: make([]toolCallSignature, 0, config.HistorySize),
		config:  config,
		logger:  logger,
	}
}

// recordCall records a tool call and reports whether the loop may abort.
// The second return value is the length of the trailing run of identical
// (tool, args) calls, including the call just recorded; any change of tool or
// arguments restarts the run at 1.
func (cd *cycleDetector) recordCall(tool string, argsJSON string) (bool, int) {
	cd.mu.Lock()
	defer cd.mu.Unlock()

	// Create argument signature
	argHash := hashArgs(argsJSON)
	sig := toolCallSignature{
		tool:      tool,
		argHash:   argHash,
		timestamp: time.Now(),
	}

	// Trailing run length. Counted independently of the history window so a
	// small HistorySize can never silently disarm the abort threshold.
	streak := 1
	if n := len(cd.history); n > 0 {
		last := cd.history[n-1]
		if last.tool == tool && last.argHash == argHash {
			streak = cd.streak + 1
		}
	}
	cd.streak = streak

	// Add to history
	cd.history = append(cd.history, sig)
	window := cd.config.HistorySize
	if window <= 0 {
		// Keep the window bounded even when unconfigured: the run length is
		// tracked separately in cd.streak, so the window is only context.
		window = 1
	}
	if len(cd.history) > window {
		cd.history = cd.history[1:]
	}

	// Check for cycles: look for consecutive similar calls
	return cd.detectCycle(tool, argHash, streak)
}

// detectCycle decides whether the trailing run of identical tool calls has
// OUTLASTED the corrective nudge. Returns (abort, repeats).
//
// Ordering contract -- the nudge gets its chance first. A run of
// CycleThreshold identical calls is exactly the point at which the
// no-progress ladder (NoProgressWarnAt, default 3 == CycleThreshold) injects
// its corrective nudge, so it must NOT be the point of abort: aborting there
// preempted the very nudge meant to correct the behaviour, and the turn ended
// with the guard's bare error instead. The abort therefore fires only once
// the model has repeated the identical call AGAIN, i.e. on a run of
// CycleThreshold+1 (default 4).
func (cd *cycleDetector) detectCycle(tool, argHash string, streak int) (bool, int) {
	threshold := cd.config.CycleThreshold
	// Degenerate config: one call is the floor of any run. (The old
	// implementation indexed an empty window here and panicked.)
	threshold = max(threshold, 1)

	if streak < threshold {
		return false, streak
	}

	// Rate limit warnings
	if time.Since(cd.lastWarn) > 30*time.Second {
		// AUDIT FIX (D-C3, bughunt 2026-09-04): hashArgs used to return the
		// 5-char literal "empty" -- firstArgs[:8] panicked with slice
		// bounds out of range on exactly the degenerate cycle detection
		// exists for (a tool called 3x with empty args). The hash is now a
		// real 16-char digest, but keep the clamp: it is the only thing
		// standing between any future short signature and a panic.
		prefix := argHash
		if len(prefix) > 8 {
			prefix = prefix[:8]
		}
		cd.logger.Warn("Cycle detected in tool calls",
			"tool", tool,
			"args_hash", prefix,
			"count", streak,
		)
		cd.lastWarn = time.Now()
	}

	return streak >= threshold+1, streak
}

// Reset clears recorded tool-call history. Same within-turn semantic as
// convergenceDetector.Reset (e2e run 3, 2026-09-10): stale signatures from
// a previous turn on a persistent loop must not veto this turn's first
// legitimate repeated tool calls. Cleared by resetTurnGuards.
func (cd *cycleDetector) Reset() {
	cd.mu.Lock()
	cd.history = cd.history[:0]
	cd.streak = 0
	cd.mu.Unlock()
}

// convergenceDetector tracks LLM responses to detect stagnation.
//
// The history is keyed PER CONVERSATION (usability pin, 2026-11-24): one
// task's step jobs run CONCURRENTLY against the same loop instance (the
// registry hands out one loop per task), and the fake/repeated answers of
// distinct step conversations landed in ONE shared history - three
// identical replies from three different conversations tripped
// "count=3" at iteration 1 and failed the whole approved task
// (approval-wait e2e). Convergence is a within-conversation no-progress
// semantic; a signature recorded under conversation A must never feed
// conversation B's window.
//
// L2 (bughunt 2026-11-24): turn-start hygiene is scoped to the starting
// turn's conversation via ResetConversation — the old whole-map Reset ran
// at every turn start and silently wiped SIBLING conversations' live
// windows on shared loops, undoing the keying above. Stale windows are
// bounded by per-key overwrite, window length (HistorySize), expiry, and
// a map-size cap (pruneStaleWindowsLocked); Reset() remains for the
// conversation-agnostic posture.
type convergenceDetector struct {
	mu        sync.Mutex
	histories map[string][]responseSignature // conversationID -> window
	config    DetectionConfig
	logger    *slog.Logger
	lastWarn  time.Time
}

// responseSignature represents a simplified LLM response for convergence detection.
type responseSignature struct {
	contentHash string // hash of trimmed, lowercased content
	hasTools    bool
	timestamp   time.Time
}

// newConvergenceDetector creates a new convergence detector.
func newConvergenceDetector(config DetectionConfig, logger *slog.Logger) *convergenceDetector {
	return &convergenceDetector{
		histories: make(map[string][]responseSignature),
		config:    config,
		logger:    logger,
	}
}

// recordResponseFor records an LLM response under conversationID's own
// window and checks for convergence. Returns true if convergence was
// detected (without tool calls). Only identical replies WITHIN the same
// conversation count toward the streak (see the struct doc).
func (cd *convergenceDetector) recordResponseFor(conversationID, content string, hasTools bool) bool {
	cd.mu.Lock()
	defer cd.mu.Unlock()

	// Normalize and hash content
	normalized := normalizeContent(content)

	// Blank content is NOT convergence: a degenerating model (reasoning-only
	// replies, cold runtime, tight max_tokens) hashes every blank reply to
	// the same empty string, so three blank turns tripped this detector
	// instantly and aborted the turn before the blank-content nudge ladder
	// (loop.go empty-response handling) could do its job — the guard that
	// exists to catch "same text, no progress" was eating the turn on
	// "no text at all" (e2e T2 2026-09-10). Blank turns belong to the
	// nudge ladder and the reasoning watchdog; don't record them here.
	if normalized == "" {
		return false
	}

	contentHash := hashString(normalized)

	sig := responseSignature{
		contentHash: contentHash,
		hasTools:    hasTools,
		timestamp:   time.Now(),
	}

	// L2: bound storage now that turn-start resets are per-key (the
	// whole-map Reset used to implicitly recycle keys every turn).
	cd.pruneStaleWindowsLocked()

	// Add to THIS conversation's history window.
	history := append(cd.histories[conversationID], sig)
	if window := cd.config.HistorySize; window > 0 && len(history) > window {
		history = history[len(history)-window:]
	}
	cd.histories[conversationID] = history

	// Only check convergence if no tools are being used
	// (responses with tools are expected to vary)
	if hasTools {
		return false
	}

	return cd.detectConvergence(conversationID)
}

// detectConvergence checks conversationID's window for a convergence
// streak. Callers hold cd.mu.
func (cd *convergenceDetector) detectConvergence(conversationID string) bool {
	history := cd.histories[conversationID]
	if len(history) < cd.config.ConvergenceThreshold {
		return false
	}

	// Check last N responses
	recent := history[len(history)-cd.config.ConvergenceThreshold:]

	// All must have no tools and similar content
	firstHash := recent[0].contentHash

	for i := 1; i < len(recent); i++ {
		if recent[i].hasTools || recent[i].contentHash != firstHash {
			return false
		}
	}

	// Rate limit warnings
	if time.Since(cd.lastWarn) > 30*time.Second {
		cd.logger.Warn("Convergence detected in responses",
			"content_hash", firstHash[:8],
			"count", len(recent),
		)
		cd.lastWarn = time.Now()
	}

	return true
}

// Reset clears recorded response history for EVERY conversation. E2E run 3
// (2026-09-10): the detector lived on the session-persistent chat loop, so
// entries from previous turns/tasks carried into the next turn and an
// unrelated fresh response tripped "count=3" convergence at iteration=1 —
// aborting T2's quickplan handoff and cascading into the replan storm.
// Convergence is a within-turn semantic.
//
// L2 (bughunt 2026-11-24): the turn-start hygiene now goes through
// ResetConversation for the current turn's conversation instead of this
// whole-map clear. One loop serves a task's step jobs CONCURRENTLY, each
// under its own step-<task>-<step> key (registry.GetForTask loop + the
// daemon step-job conversation id), and a sibling step starting while
// another step's window was live wiped that window under the whole-map
// reset — the per-conversation keying added by 47977f93 was silently
// undone at every turn boundary. ResetConversation clears only the
// starting turn's own key, which is exactly the within-turn semantic the
// original fix wanted: a fresh turn on conversation X must never inherit
// X's stale window, and it must not touch conversation Y's live window.
// This Reset (whole-map) is kept for the conservative no-conversation
// posture (resetTurnGuards called without a turn id) and for tests.
func (cd *convergenceDetector) Reset() {
	cd.mu.Lock()
	cd.histories = make(map[string][]responseSignature)
	cd.mu.Unlock()
}

// ResetConversation clears ONLY conversationID's recorded window (L2).
// A turn starting on a conversation must not inherit that conversation's
// stale window from a previous turn on the same loop, but it must also
// not wipe the live windows of sibling conversations running concurrently
// on that loop (task step jobs share one loop, each keyed by its own
// step conversation id). Empty conversationID clears everything, same
// posture as Reset.
func (cd *convergenceDetector) ResetConversation(conversationID string) {
	if conversationID == "" {
		cd.Reset()
		return
	}
	cd.mu.Lock()
	delete(cd.histories, conversationID)
	cd.mu.Unlock()
}

// Convergence-window storage bounds (L2): the whole-map Reset used to
// bound the map's lifetime; per-key resets leave keys in place, so the
// map self-bounds instead — stale windows (no reply recorded within the
// TTL) are pruned on write, with a hard count cap as the backstop.
// Windows are already length-bounded per key by HistorySize.
const (
	maxConvergenceWindows   = 256
	convergenceWindowExpiry = time.Hour
)

// pruneStaleWindowsLocked drops windows whose newest entry is older than
// convergenceWindowExpiry; if the map is still over the cap it drops the
// oldest-touch keys down to it. Callers hold cd.mu.
func (cd *convergenceDetector) pruneStaleWindowsLocked() {
	now := time.Now()
	type touch struct {
		key  string
		seen time.Time
	}
	var touches []touch
	for key, window := range cd.histories {
		if len(window) == 0 {
			delete(cd.histories, key)
			continue
		}
		last := window[len(window)-1].timestamp
		if now.Sub(last) > convergenceWindowExpiry {
			delete(cd.histories, key)
			continue
		}
		touches = append(touches, touch{key: key, seen: last})
	}
	if len(cd.histories) <= maxConvergenceWindows {
		return
	}
	// Over the cap even after expiry: evict oldest-touched keys.
	slices.SortFunc(touches, func(a, b touch) int {
		if a.seen.Before(b.seen) {
			return -1
		}
		if b.seen.Before(a.seen) {
			return 1
		}
		return 0
	})
	for _, t := range touches {
		if len(cd.histories) <= maxConvergenceWindows {
			break
		}
		delete(cd.histories, t.key)
	}
}

// hashArgs creates a hash of tool arguments for cycle comparison.
// Accepts the tool-call arguments JSON string directly.
//
// The hash is taken over the EXACT serialized arguments: nothing is
// special-cased and no input is collapsed onto another. The previous
// implementation mapped BOTH "" and "{}" onto the literal "empty", so a tool
// called with no arguments and the same tool called with an empty object
// produced the same cycle signature: three legitimate, distinct-looking calls
// were counted as one cycle and aborted the turn (fresh-rig daemon11.log:
// list_directory repeated with empty args, aborted with args_hash=empty
// count=3).
//
// Byte exactness is deliberate. Cycle detection is the byte-level guard (see
// normalizeArgsJSON / HashToolCall for the normalized companion), so a retry
// whose arguments changed can never trip it; near-duplicates that differ only
// in key order or whitespace belong to the normalized no-progress ladder.
func hashArgs(argsJSON string) string {
	return hashString(argsJSON)
}

// cycleAbortError is the terminal error for a cycle abort. %w keeps
// ErrCycleDetected classifiable (errors.Is) so a caller can still tell a
// guard abort from a real tool failure, while the detail tells the user and
// the next agent WHY the turn stopped: which tool repeated and how many times
// it was repeated identically.
func cycleAbortError(tool string, repeats int) error {
	return fmt.Errorf("%w: tool=%s repeated the identical call %d times in a row",
		ErrCycleDetected, tool, repeats)
}

// repeatBreakerRefusal returns the breaker's honest summary when tc's
// execution result is a pre-execution refusal produced by the repeat-error
// breaker gate in executeToolCalls ("" otherwise). Matched on the refusal
// suffix, not the tool name: only the gate writes it.
func repeatBreakerRefusal(tc llm.ToolCall, results []*ExecutionResult) string {
	for _, r := range results {
		if r == nil || r.ToolCallID != tc.ID || r.Success {
			continue
		}
		return refusalSummaryFromResult(r.Error)
	}
	return ""
}

const repeatBreakerRefusalSuffix = "[refused without execution: this identical input already failed the maximum number of times]"

// refusalSummaryFromResult extracts the breaker's honest summary from a
// refusal result's error text ("" when the result is not a breaker refusal).
func refusalSummaryFromResult(errText string) string {
	if strings.HasSuffix(errText, repeatBreakerRefusalSuffix) {
		return strings.TrimSpace(strings.TrimSuffix(errText, " "+repeatBreakerRefusalSuffix))
	}
	return ""
}

// repeatExhaustedError is the terminal error for a breaker refusal. %w keeps
// ErrToolRepeatExhausted classifiable (errors.Is), mirroring cycleAbortError;
// the detail carries the breaker's full honest summary so the user and the
// next agent see WHY the turn stopped.
func repeatExhaustedError(tool, summary string) error {
	return fmt.Errorf("%w: tool=%s: %s", ErrToolRepeatExhausted, tool, summary)
}

// normalizeContent normalizes response content for comparison.
func normalizeContent(content string) string {
	// Trim, lowercase, remove extra whitespace
	content = strings.TrimSpace(content)
	content = strings.ToLower(content)

	// Collapse multiple spaces
	words := strings.Fields(content)
	return strings.Join(words, " ")
}

// hashString creates a SHA256 hash of a string.
func hashString(s string) string {
	h := sha256.New()
	h.Write([]byte(s))
	return hex.EncodeToString(h.Sum(nil))[:16] // First 16 chars is enough
}

// MemoryRecallMode determines how memory context is retrieved for an agent.
type MemoryRecallMode string

const (
	RecallModeAuto     MemoryRecallMode = "auto"     // Always auto-inject context before LLM calls
	RecallModeOnQuery  MemoryRecallMode = "on-query" // Only fetch when agent calls memory_search tool
	RecallModeHybrid   MemoryRecallMode = "hybrid"   // Auto-inject + tools available
	RecallModeDisabled MemoryRecallMode = "disabled" // No memory injection, tools still available
)

// AgentMemoryConfig holds memory recall configuration for an agent.
type AgentMemoryConfig struct {
	RecallMode MemoryRecallMode `json:"recall_mode"`
	// SnapshotCachingEnabled controls whether memory snapshots are frozen for
	// LLM prefix caching (Hermes pattern). When false, FreezeMemorySnapshot is
	// skipped and the live context is used each turn.
	SnapshotCachingEnabled bool `json:"snapshot_caching_enabled"`
}

// AgentConfig holds configuration for the agent loop.
type AgentConfig struct {
	MaxIterations           int
	Timeout                 time.Duration
	Constitution            string
	Restrictions            string
	Purpose                 string
	Personality             string
	SystemPromptOveride     string
	GlobalRules             string  // Global rules injected into all agent prompts
	MaxConversationTokens   int     // >0 = enforced cap; 0 = unlimited (no implicit default)
	SkillDiscoveryThreshold float64 // Minimum confidence for skill discovery (default 0.5)
	Memory                  AgentMemoryConfig
	// ProactiveCompression enables multi-stage context compression inside the
	// ContextFirewall. When true, the compressor runs before the legacy
	// chunk/summarize/drop pipeline.
	ProactiveCompression bool
	// ModelContextLimit overrides the model's ContextLimit for the compressor.
	// When zero, model.ContextLimit is used.
	ModelContextLimit int
	// Guards configures the loop-safety guards (leaf 07): no-progress
	// ladder, duplicate-search rollback, reasoning watchdog. Zero values
	// normalize to ship-on defaults via GuardConfig.Normalized().
	Guards GuardConfig
	// HierarchicalSummarization enables recursive re-summarization where
	// summaries that exceed SummaryLevelThreshold tokens are themselves
	// summarized at the next level up to MaxSummaryLevel.
	HierarchicalSummarization bool
	// MaxSummaryLevel is the maximum recursion depth for hierarchical
	// summarization (default 3).
	MaxSummaryLevel int
	// SummaryLevelThreshold is the token count at which a summary is
	// re-summarized at the next level (default 500).
	SummaryLevelThreshold int
	// Compaction holds context compaction settings for the agent loop.
	Compaction CompactionAgentConfig
	// AppendOnlyPrompt gates the append-only turn prompt (plan
	// 20261202-context-engineering contract C3): iteration 1 renders once
	// and freezes (freezeTurnPrompt); iterations 2..N append only the new
	// assistant/tool messages and dispatch with llm.WithFrozenPrompt(true).
	// Zero value (Enabled false) keeps every turn on the legacy render path
	// — byte-identical. Wired from config.Agent.AppendOnlyPrompt via
	// SetAppendOnlyPromptConfig (daemon wiring + ConfigSnapshot clones).
	AppendOnlyPrompt AppendOnlyPromptAgentConfig
	// ToolDigest gates digest-at-entry for oversized tool outputs (plan
	// 20261202-context-engineering leaf 03-03). Zero value (Enabled false)
	// keeps the legacy ToolResultMaxTokens truncation path byte-identical.
	// Wired from config.Agent.ToolDigest via SetToolDigestConfig.
	ToolDigest ToolDigestAgentConfig
	// PromptMasking gates break-even observation masking (plan
	// 20261202-context-engineering contract C4, leaf 03-02). Zero value
	// (Enabled false) never calls Decide and keeps the resend view
	// byte-identical. Wired from config.Agent.PromptMasking via
	// SetPromptMaskingConfig.
	PromptMasking PromptMaskingAgentConfig
	// Selection gates scored membership selection (plan
	// 20261202-context-engineering contract C8, leaf 05-01/05-02). Zero
	// value (Enabled false) keeps the windowed path byte-identical.
	// Wired from config.Agent.Selection via SetSelectionConfig /
	// WithSelectionConfig.
	Selection SelectionAgentConfig
	// OverflowStrategy controls what happens when context hits the hard limit.
	// Valid values: "drop", "summarize", "restart". Default: "restart".
	// Threaded into ContextFirewallConfig at firewall construction time.
	OverflowStrategy string
	// StablePrefixDisabled opts out of stable-first system prompt assembly,
	// the [agent] cache_stable_prefix=false equivalent (loop-economics leaf
	// 01). The zero value keeps the feature ENABLED (default true): stable
	// sections are hoisted before volatile ones via AssembleOrdered and
	// LastStablePrefixHash() is updated on every build.
	StablePrefixDisabled bool
	// AgentsContextWholeTree restores the pre-#193 ambient AGENTS.md
	// behavior: a whole-tree LoadAllAgentsMD walk instead of the default
	// root -> workingDir chain scoping. Zero value (false) = chain-scoped.
	// Escape hatch for audits that genuinely need every package's
	// invariant doc in every turn's prompt.
	AgentsContextWholeTree bool
	// SkillContextIndexOnly flips the eager skill-injection default OFF
	// (bughunt H5/A-3, 2026-11-27): the DEFAULT posture loads up to 3
	// matched skills' FULL bodies into the system prompt (bounded by
	// MaxSkillContextTokens) — the pre-#193-increment-2 behavior. The
	// #193 index-only default shipped prompts instructing the model to
	// `file_read` each [load:] path, and every tier path lives OUTSIDE
	// the per-session jail the fence now enforces by default (fence.go
	// refuses out-of-root reads unconditionally) — the default prompt
	// pointed at an action the tool layer denies. Setting this flag
	// restores the index-only posture as an explicit opt-out: surfaced
	// skills ride the prompt as name/description entries with the
	// [load: file_read <SKILL.md path>] pointer. (Do not re-enable as a
	// default without also admitting skill paths through the jail — the
	// two defaults are coupled.)
	SkillContextIndexOnly bool
	// ArtifactContextWholeDoc restores the pre-#193-increment-2 verbatim
	// CLAUDE.md dump: the seam-off path calls BuildFullArtifactContext
	// with no bound. The zero value (false) routes every artifact-context
	// assembly through BuildFullArtifactContextBudgeted instead — the
	// allocator's SystemDynamicDocs share when the context-assembler seam
	// is enabled, else DefaultDocBudgetTokens — so a huge CLAUDE.md can
	// no longer eat the window on the default path.
	ArtifactContextWholeDoc bool
	// OmitEvidenceFormatTemplate slims the Validation & Escalation anchor:
	// the anchor's JSON evidence-format TEMPLATE is dropped (the prose
	// rules stay) for employees with no file/tool that produces evidence.
	// Root cause of defect A (2026-11-10 link recording, transcript b): a
	// tools-LESS voice employee (secretary: tools: []) still received the
	// template in its conversation anchor and echoed it into the SPOKEN
	// reply ("Verified evidence ... tool_call_id ... success=true ...
	// memory_id"), which TTS read to the caller. The voice turn adapter
	// sets this for zero-tool employees (internal/daemon
	// voice_employee.go applyEmployeeDefinition). The zero value keeps the
	// template (text-lane byte-identity).
	OmitEvidenceFormatTemplate bool
}

// CompactionAgentConfig holds per-agent compaction settings.
type CompactionAgentConfig struct {
	Enabled           bool
	ReserveTokens     int
	KeepRecentTokens  int
	MaxResponseTokens int
	SummaryFormat     string
	TrackFileOps      bool
	TimeoutSeconds    int
	TriggerRatio      float64
	// SpillEnabled turns on tool-output spilling in pruneToolOutputs
	// (compaction.spill_enabled; opt-in, default false).
	SpillEnabled bool
	// DecisionEnabled opts the decision-model compaction lane in
	// (compaction.decision_enabled; opt-in, default false — the legacy
	// summarizer stays the default when no decision model is defined).
	DecisionEnabled bool
	// DecisionKeepBar is the score (0-4) an entry must reach to survive
	// decision-model compaction (compaction.decision_keep_bar, default 2).
	DecisionKeepBar int
	// Progressive carries the [compaction.progressive] settings (C6,
	// context-engineering 04-03): the loop-side trigger/apply/epoch lane.
	// Zero value (Enabled false) = the lane is inert, byte-identical.
	Progressive llm.ProgressiveConfig
}

// AppendOnlyPromptAgentConfig is the loop-side mirror of
// config.AppendOnlyPromptConfig (contract C3). Kept as a distinct type so
// the loop does not import the config schema shape directly into its
// AgentConfig surface (mirrors CompactionAgentConfig).
type AppendOnlyPromptAgentConfig struct {
	// Enabled freezes the turn prompt at iteration 1 (loop_snapshot.go).
	Enabled bool
	// OverflowFallback is the would-be-overflow policy: "rerender" (the
	// only supported value) drops the frozen snapshot and re-renders via
	// the legacy path for the rest of the turn (sticky).
	OverflowFallback string
}

// ToolDigestAgentConfig holds the agent-loop copy of [agent.tool_digest]
// (plan 20261202-context-engineering leaf 03-03). Zero value (Enabled false)
// = the legacy ToolResultMaxTokens truncation path, byte-identical.
type ToolDigestAgentConfig struct {
	// Enabled turns on digest-at-entry + spill recall.
	Enabled bool
	// ThresholdTokens is the output size (3 chars/token) above which an
	// output is digested instead of truncated (default 3000).
	ThresholdTokens int
	// VerbatimMaxChars bounds the verbatim rule: outputs at or under this
	// many chars are kept verbatim (default 300).
	VerbatimMaxChars int
}

// Normalized resolves defaults for zero-valued numeric fields so an
// explicitly-enabled but unconfigured block still behaves sanely.
func (c ToolDigestAgentConfig) Normalized() ToolDigestAgentConfig {
	out := c
	if out.ThresholdTokens <= 0 {
		out.ThresholdTokens = 3000
	}
	if out.VerbatimMaxChars <= 0 {
		out.VerbatimMaxChars = 300
	}
	return out
}

// PromptMaskingAgentConfig is the loop-side mirror of the
// [agent.prompt_masking] config block (contract C4, leaf 03-02). It maps
// onto llm.MaskingPolicyConfig at the masking pass (plain struct mapping at
// the loop — the import-cycle rule, like AppendOnlyPromptAgentConfig);
// defaults live in Normalized, not in the policy struct (C4: the zero-value
// policy is inert-by-value).
type PromptMaskingAgentConfig struct {
	// Enabled turns the masking cadence on.
	Enabled bool
	// KeepRecent is K: the newest K tool observations are never masked.
	KeepRecent int
	// CadenceMultiplier defines K' = multiplier*K; the check fires at
	// steps where step mod K' == 0.
	CadenceMultiplier int
	// CachePriceRatio is c (default 0.1); a per-model override > 0 wins.
	CachePriceRatio float64
	// BreakEven gates on the break-even rule (default true).
	BreakEven bool
	// MinSavingsFloorTokens is the minimum B a mask must clear.
	MinSavingsFloorTokens int
	// StaticRemainingCalls is the R fallback estimate (calls, default 4).
	StaticRemainingCalls int
}

// Normalized resolves the C4 defaults for zero-valued numeric fields so an
// explicitly-enabled but unconfigured block still behaves sanely.
func (c PromptMaskingAgentConfig) Normalized() PromptMaskingAgentConfig {
	out := c
	if out.KeepRecent <= 0 {
		out.KeepRecent = 8
	}
	if out.CadenceMultiplier <= 0 {
		out.CadenceMultiplier = 2
	}
	if out.CachePriceRatio <= 0 {
		out.CachePriceRatio = 0.1
	}
	if out.MinSavingsFloorTokens <= 0 {
		out.MinSavingsFloorTokens = 20000
	}
	if out.StaticRemainingCalls <= 0 {
		out.StaticRemainingCalls = 4
	}
	return out
}

// DefaultAgentConfig returns a configuration with sensible defaults.
func DefaultAgentConfig() AgentConfig {
	return AgentConfig{
		MaxIterations: DefaultMaxIterations,
		Timeout:       DefaultTimeout,
		Constitution:  DefaultConstitution,
		Restrictions:  DefaultRestrictions,
		Purpose:       DefaultPurpose,
		Personality:   "",
		Memory: AgentMemoryConfig{
			RecallMode:             RecallModeAuto, // Default to auto for backwards compatibility
			SnapshotCachingEnabled: true,           // Default to enabled for backwards compatibility
		},
	}
}

// shouldAutoInject returns true if memory context should be auto-injected before LLM calls.
func (l *AgentLoop) shouldAutoInject() bool {
	mode := l.config.Memory.RecallMode
	return mode == RecallModeAuto || mode == RecallModeHybrid
}

// AgentLoop orchestrates LLM reasoning interleaved with tool execution.
type AgentLoop struct {
	mu      sync.RWMutex
	modelMu sync.Mutex     // protects SwitchModel calls on shared llmClient
	wg      sync.WaitGroup // tracks best-effort background goroutines (learning, shadow)

	// Core components
	llm             llm.Chatter          // Interface for LLM operations (Client or ProviderManager)
	llmClient       *llm.Client          // Concrete client for config access (may be nil if using ProviderManager)
	contextFirewall *llm.ContextFirewall // Reference to the context firewall wrapper (nil if not enabled)
	// progressiveCompactor is the C6 background summarizer lane handle
	// (context-engineering 04-03): constructed in NewAgentLoop when
	// [compaction.progressive].enabled and a chatter is available; also
	// attachable post-construction via SetProgressiveCompactor (daemon
	// wiring). Nil = lane off, byte-identical legacy.
	progressiveCompactor *llm.ProgressiveCompactor
	// progState is the loop-side trigger/apply/epoch state (04-03 T1-T3).
	// Owned by progMu; see loop_progressive.go for the algorithm (APEC
	// order: apply, then tau_hard sync fallback, then tau_soft start).
	progState progressiveTriggerState
	progMu    sync.Mutex
	// Unit-test injection seams for the epoch rollover (04-03): nil in
	// production — the rollover reaches the firewall's EXISTING compactor
	// and the wired session store. Set only by tests.
	epochTestCompactor epochCompactor
	epochTestLeaf      func(sessionID string) int64
	resolver           *llm.Resolver // Model resolver for alias resolution
	modelRef           string        // Model reference from agent spec (can be alias or direct ref)
	spec               *AgentSpec    // Agent specification (for inference parameter overrides)
	acpExecutor        *ACPExecutor  // external acp turn producer (dim 3A); nil = local loop only. guarded by mu
	executor           *Executor
	registry           ToolRegistry
	// dynamic-tools (branch 03): per-conversation tool-exposure plans. The
	// LLM payload is scoped to the plan's active set and grows append-only
	// on promotion within an episode (the token saving). Owned by
	// exposureMu; a nil map = feature off = byte-identical legacy.
	exposureMu    sync.Mutex
	exposurePlans map[string]*ExposurePlan
	security      *security.PermissionChecker
	securityOrch  *intsecurity.Orchestrator
	// groupResolution is the loop-carried group policy record (agent-groups
	// leaf 04 T1): resolved at loop creation from the daemon's groups
	// resolver, consulted by the executor's call-time gate and stamped into
	// the decision-audit lines. A nil record (ungrouped + default_managed
	// false) is the legacy posture — no group gate applies. Guarded by mu.
	groupResolution *groups.Resolved
	// piiRestore is the PII-unmasking restore lane (pii leaf 02): applied
	// at the ScanOutput choke point before any persistence. Nil = feature
	// off (opt-in), byte-identical behavior.
	piiRestore *PiiRestoreHook
	bus        *bus.MessageBus
	logger     *slog.Logger

	// Tool-schema mode plumbing (loop-economics leaf 02). schemaModeCfg is
	// the [agent.tools] values supplied via SetSchemaModeConfig;
	// schemaModeSet distinguishes "explicitly set" from zero-value config.
	schemaModeCfg config.AgentToolsConfig
	schemaModeSet bool

	// toolDigestSpill is the SpillService the digest entry hook spills
	// oversized originals to (leaf 03-03). Nil = digest lane inert.
	toolDigestSpill *llm.SpillService

	// exposureDowngradeWarned tracks which model refs already emitted the
	// one-time "search downgraded to predicted" warn (dynamic-tools leaf 05,
	// design §5.2.1). Guarded by l.mu.
	exposureDowngradeWarned map[string]struct{}

	// Context-assembler seam (context-memory-engine leaf 03).
	// contextAssemblerCfg is the [agent.context_assembler] values
	// supplied via SetContextAssemblerConfig; contextAssemblerSet
	// distinguishes "explicitly set" from zero-value config. tierProvider
	// is the C1 adapter wired by the daemon (SetTierBudgetProvider);
	// contextSeam is the lazily-materialized LoopSeam. All guarded by mu.
	// A nil contextSeam (or a disabled config) = today's behavior,
	// byte-identical.
	contextAssemblerCfg config.ContextAssemblerConfig
	contextAssemblerSet bool
	tierProvider        contextalloc.TierBudgetProvider
	contextSeam         *contextalloc.LoopSeam

	// Memory for context injection
	memvid    *memvid.Client
	taskStore *task.Store

	// Shadow training for few-shot example injection
	shadowMgr *shadow.Manager

	// Learning pipeline for JUDGE/DISTILL/CONSOLIDATE
	learningPipeline LearningPipeline
	// learningCapture records research trajectories for LoRA training data.
	learningCapture *learning.CaptureRecorder
	// adapterRouter selects domain-specific LoRA adapters at inference time.
	adapterRouter *llm.AdapterRouter
	// reflectionCollector drives immediate per-turn self-reflection
	// (Turbo Thread E). Optional; when nil, no reflection runs.
	reflectionCollector *ReflectionCollector

	// Skill usage tracker for closed-loop skill evolution.
	usageTracker lifecycleUsageTracker
	// reviewVerdicts is the L6 emission seam handed to the adversarial
	// verification hook at registration (nil = the hook stays
	// non-emitting). Registry-created loops inherit it via
	// WithReviewVerdictEmitter.
	reviewVerdicts ReviewVerdictPublisher
	// traceWriter persists an immutable trace for every learning-eligible
	// turn (success AND failure) via the TraceWriter hook (WikiSkill raw
	// layer). Nil when unset; guarded by mu (set via WithTraceWriter).
	traceWriter TraceWriter
	// skillStateRuntime routes SKILL.state-mode skills through the state
	// layer (arXiv:2608.26263) from RunWithSkill. Nil when unset; guarded
	// by mu (set via WithSkillStateRuntime).
	skillStateRuntime *SkillStateRuntime
	// lastInjectedSkills holds skill names surfaced into the system prompt
	// for the current turn. Set synchronously in recordSkillInjections;
	// consumed by triggerLearning.
	lastInjectedSkills []string

	// Result cache for tool outputs
	cache *ResultCache

	// Progress tracking
	progressEnabled bool // Enable/disable progress events

	// Configuration
	config          AgentConfig
	detectionConfig DetectionConfig

	// Cycle and convergence detection
	cycleDetector       *cycleDetector
	convergenceDetector *convergenceDetector

	// Loop guards (loop-economics leaf 07): no-progress ladder, duplicate
	// search rollback ring, reasoning-only watchdog. guards holds config;
	// per-conversation guard state is keyed by conversation ID.
	guards       GuardConfig
	noProgress   *NoProgressLadder
	searchRollbk *SearchRollback
	reasonWatch  *ReasoningWatchdog
	// reasonWatchStreakBreach tracks whether the current reasoning-only
	// streak already breached once (nudge issued); a second breach
	// triggers the disable-thinking rescue turn, and a breach after the
	// rescue terminates the turn gracefully.
	reasonWatchStreakBreach bool
	// reasonWatchRescued marks that the disable-thinking rescue turn was
	// already attempted for this streak; the watchdog terminates instead
	// of rescuing twice.
	reasonWatchRescued bool
	// reasonWatchRescueNext makes the NEXT LLM call in this cycle run with
	// thinking disabled (appends llm.DisableThinking AFTER the agent's
	// reasoning opts in reasoningCycle so it wins the single reasoning
	// pointer — last apply wins; H3 fix), consumed and cleared on use.
	reasonWatchRescueNext bool

	// prefillStash carries a partial assistant message consumed by the NEXT
	// LLM call (appended verbatim after the windowed messages). Set by the
	// unbacked-claims nudge for LFM-family models: the model declined to
	// emit a tool call, so the next call continues from a half-written tool
	// call instead of free-form prose (2026-09-24 prose-answer probes:
	// prefilled continuation produced a valid complete call where
	// tool_choice=required was honored only 2/5). Consumed on use.
	prefillStash string

	// guardFallback carries a session-digest answer for the reply guard:
	// when the model answers a context-bearing question with a platform
	// catalog dump, the guard substitutes this instead of the generic
	// canned line (2026-09-25 A5 — the canned line discarded the digest
	// answer that was already in the prompt). Set by the dispatcher per
	// turn; consumed by applyReplyGuard in the loop's response assembly.
	guardFallback string

	// guardRetried is the reply-guard rewrite-retry flag: when the guard
	// replaces a machine-shaped reply at the loop's response-assembly
	// seam, RunOnceWithParts re-enters reasoningCycle ONCE with a rewrite
	// nudge instead of shipping the canned apology. Tracked so the retry
	// is strictly bounded: a retry reply that trips the guard again (or an
	// errored retry) ships the canned/fallback replacement exactly as
	// before. Reset per turn in resetTurnGuards.
	guardRetried bool

	// turnConversation is the DSH-1 fork-seed handle: the RUNNING turn's
	// live *Conversation, armed by RunOnceWithParts after the conversation
	// resolves and read by executeToolCallsUngated to inject the parent-
	// conversation carrier into the tool context (tools.ContextWithConversation)
	// so delegate_task's fork spawn can slice the REAL parent transcript.
	// Cleared per turn (injectTurnConversation's returned clear func) and
	// on guard reset paths; nil = no carrier (fork degrades to a fresh
	// brief). Guarded by l.mu.
	turnConversation *Conversation

	// turnResponder is the A6-6 per-turn plan-mode responder (bughunt
	// 2026-11-25): the closure built by wireResponseSetters is armed on
	// the LOOP and stamped onto the tool-execution context
	// (tools.ContextWithTurnResponder) so concurrent session loops sharing
	// one exit_plan_mode registry instance can never answer through
	// another loop's router. Re-armed per turn by wireResponseSetters;
	// stale values are unreachable between turns (the stamp only fires
	// inside executeToolCalls). Guarded by l.mu.
	turnResponder tools.TurnResponder

	// terminateGuardRetried is the TERMINATING-TOOL lane's copy of the
	// reply-guard rewrite budget. reasoningCycle short-circuits to
	// buildTerminateResponse the moment a terminating tool's result
	// arrives (reason "tool_requested_termination") — that raw tool dump
	// then bypasses BOTH the LLM layer's empty-completion hardening and
	// the loop seam's guardRetried retry in RunOnceWithParts, so a
	// machine-shaped memory_store/remember/vote payload shipped to the
	// user verbatim. The terminate seam re-enters reasoningCycle once
	// with the same rewrite nudge (budget guarded by this flag, reset
	// per turn alongside guardRetried); if the rewrite also dumps, the
	// canned line ships as before.
	terminateGuardRetried bool

	// --- Append-only turn prompt (plan 20261202-context-engineering C3,
	// loop_snapshot.go). Guarded by l.mu; cleared per turn (turn START in
	// resetTurnGuards AND turn END via reasoningCycle's clearTurnSnapshot
	// defer) — a snapshot never persists across turns.
	// turnPromptSnapshot is the FROZEN iteration-1 render (post-budget,
	// post-window, post-lanes): iterations 2..N dispatch snapshot +
	// appends instead of re-rendering. nil = frozen mode never armed.
	turnPromptSnapshot []llm.ChatMessage
	// turnPromptHash is the sha256 of the rendered snapshot bytes;
	// recomputed on freeze and on every appendTurnMessages.
	turnPromptHash string
	// turnSnapshotSyncLen tracks how many conversation messages the
	// snapshot already carries (snapshot = rendered window + recorded tail;
	// conversation messages include the system-prompt-free history, while
	// the snapshot includes the system render, so the tail diff is by
	// conversation-history length). Cleared with the snapshot per turn.
	turnSnapshotSyncLenCount int
	// turnLegacyMode is the STICKY overflow-fallback flag: once armed
	// (would-be snapshot overflow under overflow_fallback="rerender"),
	// the REST of the turn re-renders via the legacy path — the frozen
	// lane is not revisited this turn.
	turnLegacyMode bool
	// turnStepCount is the TURN-SCOPED masking step counter (contract
	// C4, leaf 03-02): incremented at each tool-result append (the same
	// place the appendTurnMessages sync runs), cleared per turn in
	// resetTurnGuards. The masking cadence fires at steps where
	// turnStepCount mod (CadenceMultiplier*KeepRecent) == 0.
	turnStepCount int
	// turnMaskedFences carries masked bytes FORWARD across legacy-lane
	// iterations (issue #236): key = fence START line
	// (`<<<TOOL_OUTPUT:<call-id>>>`), value = the masked-fence record
	// (exact masked content, pre-mask original bytes, and the recorded
	// beyond-boundary age — the A-MED-2 inputs the carry's age gate and
	// byte-consistency check consume at reapply time). The legacy path
	// re-sources the windowed view from conversation history every
	// iteration, and history keeps ORIGINAL bytes by contract (HISTORY
	// NON-MUTATION, loop.go cloneMessagesForTransform), so without this
	// carry the rewrite re-fired on the same fence each iteration. Frozen
	// lane needs no cache: the snapshot itself persists the masked bytes.
	// Turn-scoped: cleared with the rest of the guard state in
	// resetTurnGuards. Flag
	// off = no writes, no reads = byte-identical.
	turnMaskedFences map[string]maskedFenceRecord

	// Turn tool ledger (anti-hallucination contract, e2e run 7 rkl3Th):
	// per-turn count of tools the model ACTUALLY emitted for execution.
	// The model narrating "Created file X" with zero tool calls is the
	// pure-hallucination failure mode; the ledger lets the final-text
	// return path detect execution-action claims that no execution backs.
	// Guard-state semantics: reset per turn in resetTurnGuards, guarded
	// by mu. Records ATTEMPTS (emission ≠ success) — conservative: it can
	// only undercount the model's tool use, never fabricate a mismatch.
	// turnToolCalls is the per-turn tool-emission ledger (anti-hallucination
	// contract); reset per turn in resetTurnGuards.
	turnToolCalls map[string]int
	// nudgeClassCounts is the F-A3 per-turn nudge budget: nudge class ->
	// number of nudges of that class appended to the conversation this
	// turn. Past maxNudgesPerClassPerTurn of a class the loop stops
	// nudging and terminalizes the step with an honest failure. Reset per
	// turn in resetTurnGuards. Guarded by l.mu.
	nudgeClassCounts map[string]int
	// turnUserPrompt carries the current turn's user prompt so the
	// final-text guards can tell a file-DELIVERABLE turn (whose
	// unbacked side-effect claim is a fabrication — honest failure) from
	// an analyze/answer turn whose narration claims prior file work
	// (labelled delivery, chain-stability phase-2 replay-01/47). Set at
	// turn entry, cleared in resetTurnGuards. Guarded by l.mu.
	turnUserPrompt string
	// turnPosturePrompt is the resolve-time prompt snapshot for the C4
	// data-posture gate (sovereign-router-parity leaf 05): the loop
	// captures the RAW user prompt at turn entry (before sanitization —
	// SanitizeInput normalizes shapes, but a scanner check belongs on the
	// exact outbound text; the voice clock stamp is stripped, matching
	// every other derived field) and hands it to the Resolver through the
	// posture-context closure so the position-1 postureFilter can scan it
	// before any model is chosen.
	//
	// LOCKING (do not regress): this is an ATOMIC pointer, read lock-free
	// by the resolver's posture closure. The resolver calls the closure
	// while holding its OWN r.mu on deep re-entry paths (e.g. refusal
	// handling inside chatWithFailoverRaw); a plain l.mu-guarded field
	// there self-deadlocks against whatever code on the turn goroutine
	// holds l.mu across the resolve (observed live: RWMutex self-deadlock
	// in TestAgentLoop_RefusalPinClearsOnFreshTurn before the atomic
	// swap). Empty (between turns, task lanes that never set it) = the
	// gate fail-opens. Writes go through setTurnPosturePrompt.
	turnPosturePrompt atomic.Pointer[string]

	// armedTurnDifficulty carries THIS turn's classified routing difficulty
	// (sovereign-router-parity leaf 07 / Contract C11, R7). The dispatcher
	// projects the turn's Intent signals (Intent.RequiresPlanning +
	// Intent.SuggestedMode + input length) through llm.DeriveDifficulty and
	// arms it via ArmTurnDifficulty at RouteToAgent / direct-mode entry —
	// the same one-shot seam shape as ApplyRequestModel. reasoningCycle's
	// FIRST alias resolve consumes it via ResolveForAliasDifficulty; zero
	// (unset) keeps R7 fully inert — byte-identical to the pre-leaf
	// resolve. It is a plain field under l.mu (the resolver-facing read is
	// on the turn goroutine only, never from a resolver-held-lock closure,
	// so no atomic is needed — unlike turnPosturePrompt which the resolver
	// reads deep inside its own critical section).
	armedTurnDifficulty int

	// queueAliasIDs carries THIS turn's session-level conversation aliases
	// (identity canonicalization, 20261121-interactive-usability leaf 01,
	// fix 1). Task-dispatched turns execute under the EPHEMERAL
	// step-task-... conversation id, which no session-store lookup can
	// derive — so a chat.steer / chat.followup / chat.queue_status
	// addressed by the session's identity misses the queue registration
	// (the 404 class). The job processor (AgentJobProcessor.Process) knows
	// the task->session linkage and arms the alias HERE before the turn;
	// RunOnceWithParts consumes it at queue-registration time and passes
	// the ids to RegisterActiveQueue as exact-key aliases (same
	// QueueEntry, same generation, unregistered together). Empty (every
	// interactive turn, and task lanes whose processor did not arm) keeps
	// registration byte-identical. Plain field under l.mu: written before
	// the turn starts and read once on the turn goroutine.
	queueAliasIDs []string

	// Conversation management
	conversations *ConversationStore

	// Multi-turn budget tracking
	budgetTracker *TurnBudgetTracker

	// budgetHierarchy provides hierarchical task/phase/turn budgets (Phase 2 of
	// hierarchical budget plan). Runs alongside budgetTracker which continues to
	// drive wrap-up behavior; this field is queried via GetBudgetStatus().
	budgetHierarchy *BudgetHierarchy

	// Prompt building
	promptBuilder *PromptBuilder

	// soul is the optional user-authored persona provider (SOUL.md). When
	// set, effectivePersonality() returns the live soul text, which all
	// system-prompt build sites read into PromptConfig.Personality. The
	// provider owns reload policy; the loop only reads.
	soul *SoulProvider

	// lastStablePrefixHash is the sha256 (hex) of the stable prefix of the
	// most recently assembled system prompt (loop-economics leaf 01).
	// Protected by mu; read via LastStablePrefixHash().
	lastStablePrefixHash string

	// turnSystemPrefix is a one-shot prefix for the next RunOnce on this
	// receiver (routing-funnel C2). Empty means none is armed. Consumed
	// when that RunOnce starts, then cleared. Never written onto
	// config.SystemPromptOveride or any other permanent prompt field.
	turnSystemPrefix string

	// lastTurnTokens is the ACCUMULATED provider TotalTokens for the
	// current/last turn (routing-funnel C3, bughunt M1): every provider
	// response ADDS its TotalTokens here as it arrives, so the per-turn
	// token gate can read the running turn total DURING tool execution
	// (not just at the terminal return). lastTurnUsageSeen is false when
	// the turn's provider sent no usage; LastTurnTokens returns 0 only
	// then. Both guarded by mu.
	lastTurnTokens    int
	lastTurnUsageSeen bool

	// lastTurnCostUSD is the provider dollar cost (llm.Response.CostUSD)
	// accumulated across the turn that just finished (goal-loop budget
	// lane). lastTurnCostSeen is false when that turn's provider reported
	// no cost (unconfigured prices); LastTurnCostUSD returns 0 only then.
	// Both guarded by mu.
	lastTurnCostUSD  float64
	lastTurnCostSeen bool

	// Claude artifacts integration
	artifactManager *ArtifactManager

	// Session identification for per-session isolation
	sessionID string

	// Working directory for artifact scanning
	workingDir string // Explicitly set in NewAgentLoop, no fallback

	// Session worker pool fields (plan 2026-07-07 Task 3.1)
	// detectionContext holds client-side context captured at session creation
	// (CWD, detected project, CLI args). Optional; nil when not provided.
	detectionContext *DetectionContext
	// projectID is the bound project identifier for this loop's session.
	projectID string
	// scopeUserID is the serving session's multiuser identity (OwnerID);
	// empty in single-user installs. Memory-scope resolution input (leaf
	// 03-agent-recall-wiring). Guarded by mu.
	scopeUserID string
	// multiUserEnabled mirrors cfg multiuser.enabled; OR-ed into the
	// memory-scope multiUser bit so a resolution gap under enabled
	// multiuser fails closed (Flag 3). Guarded by mu.
	multiUserEnabled bool
	// workerID identifies which worker slot owns this loop within the pool.
	// Distinct from the watchdog-local workerID variables constructed from
	// agentID + conversationID — this is a stable struct-level identifier.
	workerID int
	// isActive tracks whether this loop has pending work (e.g. an in-flight
	// reasoning cycle). Accessed atomically.
	isActive atomic.Bool
	// closed is set by Close() so tests can verify cleanup was invoked.
	closed atomic.Bool

	// Streaming-delta publish throttle state (see publishStreamDelta).
	// lastStreamPublish is written on the LLM callback goroutine and read
	// from the trailing-flush timer goroutine, hence atomic.
	lastStreamPublish  atomic.Int64 // unix nanos
	streamFlushPending atomic.Bool

	// voiceDeltaSink is the OPTIONAL daemon-voice lane's per-turn collector
	// for assistant TEXT deltas (voice-sentence-streaming branch 02, CT6).
	// The daemon sets it on the per-session clone BEFORE RunOnce and clears
	// it after, so cached clones never leak a sink across turns/sessions.
	// Nil (default) = no voice lane = byte-identical. Guarded by mu.
	// A dead sink must never fail the LLM call, so the callback is
	// nil-guarded and error-swallowing at the publish site.
	//
	// FINAL-REPLY BOUNDARY (bughunt 2026-11-29 V1, regression-fixed V2;
	// H14c open item 2 added the mid-stream early flush): the sink receives
	// deltas from ONE reply GENERATION only — the one producing the
	// authoritative reply. Every reasoning iteration buffers into
	// voiceDeltaBuf; a tool-call iteration discards it BEFORE any sentence
	// terminator can flush, and the authoritative final text iteration
	// early-flushes its FIRST COMPLETE SENTENCE MID-STREAM (the terminator
	// set matches voice.StreamSink's drain: '.', '!', '?', '\n') and
	// commits the remainder as one batch after the stream completes. The
	// early flush lets the daemon talk loop register the first-sentence
	// boundary while the model is still generating, so the token-level
	// retraction (EventRetract) can fire mid-generation. voiceDeltaFlushed
	// latches one early flush per reply GENERATION;
	// RunVoiceSpokenRewriteRetry re-arms it so the corrected reply's clean
	// deltas are flushed instead of being discarded by the first
	// (machine-shaped) reply's consumed latch. A machine-shaped final text
	// RETRACTS its streamed prefix through the sink (voiceDeltaCommit
	// carries the prefix to the adapter, whose clear/gen machinery retires
	// the aired audio) WITHOUT latching, so the rewrite still gets its one
	// flush (see voiceDeltaCommit).
	voiceDeltaSink    func(delta string)
	voiceDeltaBuf     strings.Builder // current iteration's scratch deltas (l.mu)
	voiceDeltaFlushed bool            // latch: one flush per reply generation (l.mu)
	// voiceDeltaStreamed records the prefix the H14c mid-stream early
	// flush already sent to the sink for THIS reply generation (l.mu).
	// Empty = nothing streamed yet. A final-text iteration that trips
	// the SPOKEN guard reads it in voiceDeltaCommit to RETRACT the
	// aired prefix through the sink (the adapter's clear/gen machinery
	// retires the prefix audio) instead of silently dropping already
	// streamed text; a clean commit keeps it as the no-respeak prefix
	// (the remainder commit completes the reply exactly once).
	voiceDeltaStreamed string
	// voiceDeltaAttempt carries the chatWithFailoverRaw attempt index the
	// CURRENT delta stream is being delivered on (atomic: written by the
	// streaming wrapper in chatWithFailoverRaw on the LLM callback
	// goroutine, read under every delta by reasoningCycle's H14c ledger).
	// A change in the index mid-iteration means the transport RESTARTED
	// generation (provider rotation / transient re-dial / B-03 resume) and
	// the fresh attempt re-sends the whole answer — reasoningCycle
	// retracts the dead attempt's streamed first-sentence prefix before
	// the new deltas reach the sink (exactly-once posture).
	voiceDeltaAttempt atomic.Int64

	// Hallucination detection
	hallucinationDetector *HallucinationDetector

	// RepoMap generator for repository context enrichment
	repoMapGen *repomap.RepoMapGenerator

	// Watchdog for stuck/timeout monitoring
	watchdog *Watchdog

	// Agent identity
	agentID string

	// messageDrainer wires turn-start inter-agent message injection
	// (loop-economics leaf 10). Nil (default) disables injection. See
	// loop_messages.go.
	messageDrainer MessageDrainer

	// quotaTracker owns per-provider-key quota episode tracking for this
	// loop. When set, quota-wait errors enter the episode tracker and emit
	// agent.quota_wait bus events. Nil (default) disables quota tracking.
	quotaTracker *QuotaEpisodeTracker

	// turnParker parks ThrottleBackoffError turns for later resume (tree 03
	// leaf 02, D4/D8). The daemon wires the shared parker via SetTurnParker;
	// nil (default) keeps the tree-02 pass-through (throttle error returned
	// unchanged). Guarded by l.mu alongside the other wiring fields.
	turnParker *TurnParker

	// nowFunc injects the clock for parking schedule decisions (SetClock;
	// test seam, nil = time.Now). Guarded by l.mu.
	nowFunc func() time.Time

	// throttleMu/throttleTurnCtx: the per-turn chat dispatch stash used to
	// build the resume payload when a turn parks mid-throttle (loop_park.go,
	// leaf 02 Task 3). Own mutex: written at turn entry/exit on the turn
	// goroutine, read from the parker's resume goroutine.
	throttleMu      sync.Mutex
	throttleTurnCtx *throttleTurnContext

	// throttleResumeHandler is the chat handler the throttle resume path
	// delivers its result through (C-K2 delivery parity, tree 04 leaf 02):
	// persistExchange + client push + turn.terminal, mirroring the quota
	// resume. Stamped by SetThrottleParker (daemon wiring + tests); read by
	// resumeThrottledTurn under l.mu. Nil (bare SetTurnParker wiring) keeps
	// the resume loop-side only — no client delivery.
	throttleResumeHandler *ChatHandler

	// Upload store for resolving image file references (vision pre-flight)
	uploadStore llm.UploadStore

	// Skill discovery (lightweight, metadata-driven)
	capabilityIndex *skills.CapabilityIndex
	skillLoader     *skills.LazySkillLoader

	// capabilitiesBuilder, when wired (SetCapabilitiesBuilder), is attached to
	// each per-turn prompt builder at the turn boundary (assembleSystemPrompt)
	// so a mid-session skill write that marked the shared SkillIndex dirty
	// refreshes on the next turn without a restart (branch 01 #103 / C1).
	// Nil by default: the refresh is a no-op unless the daemon wires it.
	capabilitiesBuilder *CapabilitiesBuilder

	// momentRenderer, when set via SetMomentRenderer, renders the volatile
	// "# Moment" situational block (plan 20261110-situational leaf 01/02).
	// The daemon wires a closure over moment.Provider.Render keyed by the
	// loop's employee id; the agent package stays moment-free (the seam is
	// a plain func() string). nil = inert (D1: byte-identical prompts).
	// Guarded by mu (assemble/voice reads under RLock, like
	// capabilitiesBuilder).
	momentRenderer func() string

	// Prefetch callback for memory context (Hermes pattern)
	// Called at turn completion to prefetch context for next turn
	prefetchCallback func(query string, maxItems int)

	// Steering/follow-up queue for deferred message injection
	queue *MessageQueue

	// Agent registry for queue registration during RunOnce
	agentRegistry *AgentRegistry

	// Notification publisher for desktop notifications
	notificationPublisher NotificationPublisher

	// TT-SR stream rule enforcement (shared with agent registry)
	ttsrManager *TTSRManager

	// Event system
	eventEmitter *EventEmitter
	hookRegistry *HookRegistry

	// File system hooks
	fileWatcher *FileWatcherHook
	// rewake consumer state for hook.async_rewake signals (see
	// loop_rewake.go). rewakeOnce arms the bus subscription + pump
	// goroutine at first turn entry; rewakeStopOnce guards the teardown
	// close (idempotent, separate from arm so stopping never lets a later
	// arm race); rewakeCh carries decoded payloads to the reasoning loop;
	// rewakeSub is retained for teardown; rewakeWG tracks the pump so
	// Close can drain it.
	rewakeOnce     sync.Once
	rewakeStopOnce sync.Once
	rewakeCh       chan RewakePayload
	rewakeSub      *bus.Subscriber
	rewakeWG       sync.WaitGroup
	// Session persistence (wired after construction)
	sessionStore sessionStore

	// sessionReader is a narrow, structural view of the session store for
	// conversation-history restore on cache miss (session-continuity leaf
	// 02). Wired via SetSessionStore when the passed store implements
	// GetMessages; never used for writes.
	sessionReader sessionMessageReader

	// prefixBlocks reader (context-engineering 04-04): the narrow store
	// capability powering restore rehydration of persisted prefix blocks.
	// Wired alongside sessionReader when the store implements
	// GetPrefixBlocks; nil = restore without blocks (unchanged path).
	prefixBlockReader prefixBlockReader

	// messageEdges is the derived dependency-edge store capability
	// (context-engineering leaf 05-03): persisted per session so the
	// one-hop expansion survives restarts. Wired via SetSessionStore
	// when the store implements the narrow interface; nil = selection
	// runs without edges (unchanged pre-leaf-03 behavior).
	messageEdges messageEdgesStore

	// restoreMessageLimit is session.restore_message_limit (0 = restore
	// all). Consumed by conversationRestoreFn to tail-cap restored
	// history.
	restoreMessageLimit int

	// conversationRestoreFn hydrates a conversation from the session store
	// on cache miss (session-continuity leaf 02). Nil until SetSessionStore
	// receives a store implementing sessionMessageReader. Consumed by
	// conversations.GetOrRestore on the turn path (RunOnceWithParts).
	conversationRestoreFn func(id string) ([]llm.ChatMessage, error)

	// restorePrefixBlocks hydrates the persisted prefix blocks for a
	// conversation (context-engineering 04-04). Nil = no block reader
	// wired: restore stays byte-identical to the pre-feature path. Called
	// at GetOrRestore time, alongside conversationRestoreFn, BEFORE the
	// first render so a restarted session keeps its compacted prefix.
	restorePrefixBlocks func(id string) ([]string, error)

	// Branch navigation (wired after construction)
	branchManager branchManager

	// Session refresher for periodic title updates (wired after construction)
	sessionRefresher *session.SessionRefresher

	// Turn counter for periodic title refresh.
	// A2-3 (bughunt 2026-11-25): atomic — readers hold l.mu (triggerTitle-
	// Refresh) and stateMu (GetStateSnapshot.CurrentTurn); an unguarded int
	// raced both. Guarded by neither map, only by its own atomic.
	turnCounter atomic.Int64

	// MCP server awareness for system prompt context
	mcpServerLister func() []MCPServerInfo

	// modelOverride holds a model reference from a user's reassignment directive.
	// Set before reasoningCycle() runs; cleared after application.
	modelOverride string

	// modelOverridePersistent, when true, indicates the override was set via
	// SetPersistentModelOverride (shadow hot-swap) and should NOT auto-clear
	// after one reasoning cycle. It persists until ClearModelOverride is
	// explicitly called (e.g. daemon shutdown, adapter rollback).
	modelOverridePersistent bool

	// pendingModelOverrideConfig caches the *ModelConfig a user-directive
	// override resolved to THIS cycle (reasoningCycle). The dispatcher's
	// user directive must outrank the alias resolution stamped later in
	// chatWithFailoverRaw (option-append order would otherwise let the
	// alias option win) — so instead of mutating a client, the resolved
	// config is carried per-request via llm.WithModelOverride. One-shot
	// for non-persistent overrides: consumed and cleared after the first
	// LLM call of the cycle. Guarded by l.mu (same mutex as modelOverride).
	pendingModelOverrideConfig *llm.ModelConfig

	// --- Loop refusal fallback (refusal-fallback tree 03, loop_refusal.go).
	// All seams nil-safe: nil resolver / nil publisher / nil applier degrade
	// the refusal branch to "surface the original error", never panic.
	// refusalResolver backs the ModelResolver seam (usually the same
	// *llm.Resolver as l.resolver, wired in WithResolver).
	refusalResolver ModelResolver
	// globalRefusalModel mirrors the global models.json5 refusal_model slot
	// (SetGlobalRefusalModel at wiring time); spec.RefusalModel outranks it.
	globalRefusalModel string
	// globalSupervisorModel mirrors the global models.json5 supervisor_model
	// slot (SetGlobalSupervisorModel at wiring time, branch 03 leaf 01);
	// spec.SupervisorModel outranks it in supervisorRefForSpec.
	globalSupervisorModel string
	// refusalServingRef supplies the currently-serving "provider/model" ref
	// for the one-hop comparison (default l.refusalServingModelRef).
	refusalServingRef func() string
	// refusalEventPublisher publishes the agent.model_escalated event
	// (mirrors the verification-escalation bus closure; nil skips events).
	refusalEventPublisher EventPublisher
	// refusalOverrideApplier pins the fallback override for the retry
	// (default l.SetPersistentModelOverride — the request-scoped
	// llm.WithModelOverride seam consumes it within the retry call).
	refusalOverrideApplier func(modelRef string)
	// refusalOverrideClear restores the base model when the retry never
	// consumed the pin (default l.ClearModelOverride).
	refusalOverrideClear func()
	// refusalFailureRecorder lets tests observe any call into an
	// alias-failure-class seam from the refusal path (nil in production).
	refusalFailureRecorder func(where string)
	// refusalFallbackServedModel carries the fact that a refusal-fallback
	// retry was ARMED for this turn (refusal-fallback tree 03 → leaf 04
	// chat-reply disclosure). Set in handleRefusal when the persistent
	// override pin is applied, read at reply assembly by
	// refusalFallbackDisclosure(), cleared at the start of the next turn
	// (clearRefusalFallbackServed, same lifecycle as the override pin).
	// Guarded by l.mu.
	refusalFallbackServedModel string
	// supervisor is the refusal-supervisor judge lane's turn-scoped slot
	// (refusal-supervisor plan branch 01 leaf 02): the armed C-RS1
	// config, the injectable judge seam, and the stored verdict. The
	// fresh-turn sweep clears the verdict beside clearRefusalFreshTurnState
	// (loop.go). Guarded by l.mu. Zero-nil = feature OFF.
	supervisor *supervisorState
	// supervisorRetryBudgetSpent is the D1 supervisor judge-call budget
	// spent THIS turn (branch 01 leaf 03): one judge call per turn by
	// default (config.RefusalSupervisorConfig.ResolvedRetryBudget,
	// per-agent AgentSpec.SupervisorRetryBudget override). Deliberately
	// SEPARATE from refusalFallbackHops (A1/D1) — never the same counter.
	// Reset by the fresh-turn sweep beside clearSupervisorVerdict.
	// Guarded by l.mu.
	supervisorRetryBudgetSpent int
	// refusalFallbackHops is the PERSISTENT one-hop refusal budget
	// (scopes-3 audit finding B): the number of refusal-fallback pins this
	// loop has armed across ALL turn generations. Unlike the turn-scoped
	// disclosure state it is deliberately NOT reset by
	// clearRefusalFreshTurnState — a park/resume cycle re-enters
	// RunOnceWithParts as a fresh turn (which clears the pin, correctly) and
	// would otherwise earn an unlimited sequence of fresh one-hop budgets
	// (refuse → park → resume → refuse → …). handleRefusal refuses to arm
	// once the counter reaches maxRefusalFallbackHops. Guarded by l.mu.
	refusalFallbackHops int
	// refusalFallbackHopsCleared marks that a turn genuinely started FRESH
	// (a new chat dispatch, not a park resume): the fresh-turn sweep sets
	// it, and the NEXT fresh turn's sweep consumes it to reset the hop
	// budget. A resume re-runs RunOnceWithParts under WithResumedTurn, whose
	// clearRefusalFreshTurnState call does NOT set the marker, so the
	// counter survives park/resume cycles. Guarded by l.mu.
	refusalFallbackHopsCleared bool
	// streamAttemptEpoch tags streaming generations (scopes-3 audit finding
	// A): bumped whenever handleRefusal arms a refusal-fallback retry. The
	// streaming accumulator in RunOnceWithParts compares the epoch it was
	// created with and RESETS its accumulated text when the epoch moves —
	// without this, the fallback's full text appends after the refused
	// attempt's partial tokens in the client-visible text_so_far preview
	// (the same duplication the ProviderManager fixed with
	// DeltaCallbackWithAttempt). Atomic: the callback fires on the LLM
	// stream goroutine while the epoch bumps on the loop error path.
	streamAttemptEpoch atomic.Int64

	// pendingHookMessages holds ExtraMessages returned by PrepareNextTurn
	// hooks (applyTurnModification). One-shot: prepended to the next LLM
	// call's messages in reasoningCycle, then cleared. Guarded by l.mu —
	// same mutex that guards modelOverride; written on the loop goroutine,
	// read once per iteration in reasoningCycle.
	pendingHookMessages []llm.ChatMessage

	// Budget scope tracking for per-task/per-session token and cost limits
	currentTaskID    string
	currentSessionID string

	// compressSavedPublished is the cumulative context-firewall
	// CompressionTokensSaved value at the last compress.saved publish
	// (mission-control-foundation C5, leaf 11): each turn publishes only the
	// DELTA since this marker, so the counter's lifetime-cumulative shape
	// never replays on every turn. Reset markers live per-loop, so a loop
	// clone starts a fresh baseline (the clone's firewall counters start at
	// zero too). Guarded by l.mu.
	compressSavedPublished uint64

	// turnAccountingSessionID is the per-turn ACCOUNTING scope for
	// interactive turns (H2, bughunt 2026-09-08): RunOnceWithParts snapshots
	// the turn's conversation id here so chatWithFailoverRaw's WithTaskScope
	// option (budget per-session tracking + metrics.db llm_calls.session_id)
	// still attributes tokens to the conversation. Unlike currentSessionID —
	// which cbf0b775 briefly repurposed to carry the conversation id — this
	// field is consumed ONLY by the token-accounting consumer in
	// chatWithFailoverRaw, so session-identity readers (parkThrottledTurn,
	// session designation, title refresh, executor conversation routing)
	// keep their pre-cbf0b775 semantics: currentSessionID stays empty on
	// interactive turns (AUDIT FIX H11). Guarded by l.mu.
	turnAccountingSessionID string

	// Metrics collection for analytics
	taskCollector    *metrics.TaskCollector
	responseAnalyzer *metrics.ResponseAnalyzer
	retryMetrics     *RetryMetrics

	// promptSectionRecorder is the per-section prompt telemetry sink
	// (issue #193): one Record(name, value, tags) point per section per
	// assembly. Same narrow interface ACPExecutor rides for
	// acp.persona.turns; *metrics.Store satisfies it. Nil = telemetry
	// dark, prompt path unaffected.
	promptSectionRecorder TurnMetricRecorder

	// Compression pipeline for prompt compression (CCR-based)
	compressionPipeline *compress.Pipeline

	// agentReasoning is the per-agent reasoning config from AGENT.md
	// frontmatter (spec §4.4 middle layer of precedence chain).
	agentReasoning *llm.AgentReasoningConfig

	// reasoningOverride is the highest-precedence reasoning directive,
	// typically from a per-turn NL directive like "think hard". Cleared
	// after the turn completes (see ClearReasoningOverride).
	reasoningOverride *llm.ReasoningConfig

	// reasoningForNextTurn is a transient effort suggestion from the
	// dispatcher's intent classifier. Consumed once on the next turn.
	reasoningForNextTurn string

	// contextInjector is the optional enrichment layer that merges standing
	// user instructions and learned patterns into the system prompt. When
	// non-nil, BuildSystemPrompt is invoked from the system-prompt builders
	// to append an "# Active Context" section after the existing content.
	contextInjector *ContextInjector

	// httpHooks is the optional hook batch executor for outbound HTTP
	// notifications (Plan 2.2). When non-nil, lifecycle events trigger
	// payload delivery to configured HTTP destinations.
	httpHooks *HookBatchExecutor

	// verificationTracker counts file-modifying tool calls for adversarial
	// verification auto-trigger (Tree 01 Leaf 03). Nil when verification
	// is disabled for this agent.
	verificationTracker *VerificationTracker

	// toolBreaker vetoes retry storms: repeated identical tool failures
	// (harness-eval leaf 05). Initialized unconditionally; Observe is a
	// no-op cost when everything succeeds.
	toolBreaker *ToolRetryBreaker

	// repeatErr is the repeat-identical-error breaker (tool-boundary-hardening
	// leaf 02): after (tool, canonical-args, error-first-line) fails
	// repeatErrorBudget times within this loop's logical work scope,
	// identical calls are refused WITHOUT executing and the turn
	// terminalizes with the honest summary. Deliberately NOT reset by
	// resetTurnGuards — see the comment there and
	// the struct comment on repeatErrorBreaker for the lifetime proof (it
	// must survive the abort→escalation→replan cycle, which re-enters this
	// same loop instance).
	repeatErr *repeatErrorBreaker

	// repeatErrorBudget is the breaker's per-key failure budget
	// (agent.repeat_error_limit, wired via WithRepeatErrorBudget). 0 keeps
	// the shipped default (maxIdenticalToolErrors); negative values also
	// fall back to the default at breaker construction.
	repeatErrorBudget int

	// rosterGate is the per-agent quality gate from AGENT.md `gate:`
	// (leaf 04-coder-gates). Evaluated after each turn that ran a mutating
	// tool. Nil when the agent spec carries no gate.
	rosterGate *RosterGate

	// speakRouter routes the turn's final text to the harness delivery
	// surface (leaf 11: bubble vs notify vs parent report). Nil = the
	// legacy behavior: the bubble path only, no routed delivery.
	speakRouter *SpeakRouter
	// sessionAttached marks this loop as bound to a watching chat session
	// (bubble path). Defaults TRUE so un-optioned loops keep the legacy
	// chat behavior; detached runners (e.g. employee GoalLoop) set it
	// false. Guarded by mu.
	sessionAttached bool
	// isolatedChild marks this loop as an isolated child (C4): it can
	// never speak to the user. Guarded by mu. Default false.
	isolatedChild bool
	// autonomous marks this loop as AUTONOMOUS execution (job-driven,
	// headless): no human can follow up with an interactive resolve/accept
	// turn, so staging tools (file_write, file_edit) write directly when
	// executing on this loop's context instead of staging a pending change
	// nothing would ever accept (e2e run 8, 2026-09-11: file_write
	// direct:"False" staged into the registry, the step completed, and the
	// file never landed on disk). Guarded by mu. Default false.
	autonomous bool
	// interactiveTurns marks this loop's chat turns INTERACTIVE for
	// model-slot acquisition (tree 04 leaf 03, D11): when model
	// concurrency is capped, the loop's llm.Chat calls jump ahead of
	// waiting background callers (bounded by the gate's starvation
	// guard). Default false (background) — every loop shape that does
	// not explicitly opt in (verifier children, registry specialists,
	// goal loops) keeps today's byte-identical background ordering.
	// Guarded by mu.
	interactiveTurns bool

	// State machine for explicit state tracking
	stateMachine *AgentStateMachine
	// statePersister optionally persists state snapshots for crash recovery
	// (Phase 5). Nil by default; wired via SetStatePersister.
	statePersister AgentStatePersister
	// stateMu protects state-dependent operations during transitions
	stateMu sync.Mutex
}

// sessionStore is the persistence surface AgentLoop needs from the session
// store. Signatures match *session.SQLiteStore (and *session.MemoryStore)
// exactly. Widened Get/SaveMessages (any) made the daemon's real store fail
// the SetSessionStore assert, leaving l.sessionStore nil so
// triggerTitleRefresh never saw DescriptionUserSet and republished a
// generated title over a user rename.
type sessionStore interface {
	SessionStoreReader
	SaveMessages(sessionID string, messages []session.Message) error
	UpdateDesignation(sessionID string, status session.DesignationStatus, reason, priority string) error
	ClearDesignation(sessionID string) error
}

// The production stores must satisfy sessionStore. A signature drift here is
// how a user rename gets overwritten by the periodic title refresh.
var (
	_ sessionStore = (*session.SQLiteStore)(nil)
	_ sessionStore = (*session.MemoryStore)(nil)
)

// branchManager is an interface for branch navigation operations needed by AgentLoop.
type branchManager interface {
	ListBranches(sessionID string) ([]any, error)
}

// sessionMessageReader is a narrow structural interface for reading
// persisted session messages. It is satisfied by session.Store and
// asserted at SetSessionStore time; existing sessionStore fakes are
// unaffected because the assertion is optional. NOTE: the return type is
// session.Message because Go interface satisfaction requires an exact
// return-type match ([]session.Message cannot satisfy []sessionMessage),
// and loop.go already imports internal/session.
type sessionMessageReader interface {
	GetMessages(sessionID string, offset, limit int) ([]session.Message, error)
}

// prefixBlockReader is the narrow structural interface for reading persisted
// prefix blocks (context-engineering 04-04 restore rehydration). Satisfied
// by session.Store (SQLiteStore + MemoryStore GetPrefixBlocks); asserted
// OPTIONALLY at SetSessionStore time so readers without the capability
// restore exactly as before (byte-identical no-blocks path).
type prefixBlockReader interface {
	GetPrefixBlocks(sessionID string) ([]string, error)
}

// messageEdgesStore is the narrow structural interface for the derived
// dependency-edge table (context-engineering leaf 05-03): the loop
// persists DeriveEdges output at freeze and reads the persisted table
// back for the selection expansion pass. Satisfied by session.Store
// (both stores); asserted OPTIONALLY at SetSessionStore time so stores
// without the capability keep selection edge-free (byte-identical).
type messageEdgesStore interface {
	SetMessageEdges(sessionID string, edges []session.MessageEdge) error
	GetMessageEdges(sessionID string) ([]session.MessageEdge, error)
}

// MCPServerInfo describes a connected MCP server for system prompt context.
type MCPServerInfo struct {
	Name      string
	Connected bool
	ToolCount int
}

// LearningPipeline is the interface for the learning pipeline.
type LearningPipeline interface {
	Judge(ctx context.Context, trajectory Trajectory) (*JudgmentResult, error)
	Distill(ctx context.Context, trajectory Trajectory, judgment *JudgmentResult) ([]*LearnedPattern, error)
	StorePattern(ctx context.Context, pattern *LearnedPattern) error
	Retrieve(ctx context.Context, query string, domain string, k int) ([]*LearnedPattern, error)
}

// lifecycleUsageTracker is the local interface for skill usage tracking.
// The lifecycle.UsageTrackerImpl satisfies this interface structurally.
type lifecycleUsageTracker interface {
	RecordInjection(skillName string) error
	RecordOutcome(skillName string, outcome LifecycleOutcome, sessionID string) error
	// RecordLowMatchQuery records a query that matched no skill above threshold.
	// Used by Pass D (gap analysis) to surface unmet needs as new-skill candidates.
	RecordLowMatchQuery(ctx context.Context, query string, bestScore float64) error
}

// LifecycleOutcome mirrors lifecycle.Outcome. Defined locally so the agent
// package does not import skills/lifecycle directly. Exported so the daemon
// adapter can translate between LifecycleOutcome and lifecycle.Outcome.
type LifecycleOutcome int

const (
	// LifecycleOutcomePositive mirrors lifecycle.OutcomePositive.
	LifecycleOutcomePositive LifecycleOutcome = iota
	// LifecycleOutcomeNegative mirrors lifecycle.OutcomeNegative.
	LifecycleOutcomeNegative
	// LifecycleOutcomeNeutral mirrors lifecycle.OutcomeNeutral.
	LifecycleOutcomeNeutral
)

// Trajectory represents a sequence of actions and their outcome (for learning).
type Trajectory struct {
	ID        string
	SessionID string
	Domain    string
	Steps     []TrajectoryStep
	Outcome   TrajectoryOutcome
}

// TrajectoryStep represents a single step in a trajectory.
type TrajectoryStep struct {
	Action  string
	Input   string
	Output  string
	Success bool
}

// TrajectoryOutcome represents the outcome of a trajectory.
type TrajectoryOutcome struct {
	Success       bool
	Quality       float64
	Feedback      string
	TaskCompleted bool
}

// JudgmentResult represents the result of evaluating a trajectory.
type JudgmentResult struct {
	Quality     float64
	ShouldLearn bool
	Reason      string
}

// LearnedPattern represents a pattern extracted from successful trajectories.
type LearnedPattern struct {
	ID          string
	Type        string
	Domain      string
	Description string
	Pattern     string
	Confidence  float64
}

// NotificationPublisher is an interface for publishing task and session notifications.
// This allows the agent to publish notifications without depending on the daemon package.
type NotificationPublisher interface {
	PublishTaskNotification(taskID, agentID string, notifType string, title, message string)
	// PublishSessionNotification publishes a session-scoped notification
	// (e.g., waiting_human, bot_finished, requires_approval).
	PublishSessionNotification(sessionID, agentID string, notifType string, title, message string)
}

// These LoopOption constructors stay in loop.go because the deadcode baseline
// (.githooks/deadcode-baseline*.txt) keys findings as
// "internal/agent/loop.go unreachable func: <name>". Relocating one surfaces it
// as a NEW finding and fails the pre-commit deadcode gate; drop the baseline
// row in the same commit that moves one out.

// WithSessionID sets the session identifier.
func WithSessionID(sessionID string) LoopOption {
	return func(l *AgentLoop) {
		l.currentSessionID = sessionID
	}
}

// WithWorkingDir sets the working directory for agent context.
func WithWorkingDir(dir string) LoopOption {
	return func(l *AgentLoop) {
		l.workingDir = dir
	}
}

// WithDetectionContext sets the client-side detection context captured at
// session creation (CWD, detected project, CLI args). Nil-safe.
func WithDetectionContext(dc *DetectionContext) LoopOption {
	return func(l *AgentLoop) {
		if dc != nil {
			l.detectionContext = dc
		}
	}
}

// WithProjectID sets the bound project identifier for the loop's session.
func WithProjectID(pid string) LoopOption {
	return func(l *AgentLoop) {
		l.projectID = pid
	}
}

// WithWorkerID sets the worker slot identifier within the session pool.
func WithWorkerID(wid int) LoopOption {
	return func(l *AgentLoop) {
		l.workerID = wid
	}
}

// WithSpeakRouter sets the harness speak router (leaf 11). When nil (typed
// nil guard) the loop keeps the legacy bubble-only behavior: no routed
// delivery after the turn.
func WithSpeakRouter(router *SpeakRouter) LoopOption {
	return func(l *AgentLoop) {
		if router != nil {
			l.speakRouter = router
		}
	}
}

// WithGlobalRules sets the global rules content to inject into all prompts.
func WithGlobalRules(rules string) LoopOption {
	return func(l *AgentLoop) {
		l.config.GlobalRules = rules
	}
}

// WithModelOverride sets the model override for the next reasoning cycle.
// This is used by the dispatcher to apply user-specified model reassignment.
func WithModelOverride(modelRef string) LoopOption {
	return func(l *AgentLoop) {
		l.modelOverride = modelRef
	}
}

// buildMCPContextSection builds the MCP server context section for the system prompt.
// Returns an empty string when no MCP server lister is configured or no servers are available.
func (l *AgentLoop) buildMCPContextSection() string {
	if l.mcpServerLister == nil {
		return ""
	}
	servers := l.mcpServerLister()
	if len(servers) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("\n## MCP Servers\n\n")
	totalTools := 0
	for _, srv := range servers {
		status := "disconnected"
		if srv.Connected {
			status = "connected"
		}
		fmt.Fprintf(&sb, "- %s (%d tool(s), %s)\n", srv.Name, srv.ToolCount, status)
		totalTools += srv.ToolCount
	}
	fmt.Fprintf(&sb, "\nTotal: %d tool(s) across %d server(s)\n", totalTools, len(servers))
	sb.WriteString("Use the platform_tools tool to list all available tools.\n")
	sb.WriteString("Use the mcp_servers tool to inspect individual server details.\n")
	return sb.String()
}

// buildSystemPrompt constructs the system prompt.
func (l *AgentLoop) buildSystemPrompt() string {
	// Use override if set
	if l.config.SystemPromptOveride != "" {
		return l.buildSystemPromptWithOverride()
	}

	// Build from components
	builder := NewPromptBuilderFromConfig(PromptConfig{
		Constitution: l.config.Constitution,
		Restrictions: l.config.Restrictions,
		Purpose:      l.config.Purpose,
		Personality:  l.effectivePersonality(),
	})

	// Add baseline capabilities and platform introspection guidelines
	builder.AddSectionWithStability("Platform Capabilities", prompts.BaselineCapabilities, true)
	builder.AddSectionWithStability("Platform Guidelines", prompts.BaselineGuidelines, true)

	// Add global rules if configured
	if l.config.GlobalRules != "" {
		builder.AddSectionWithStability("Global Rules", l.config.GlobalRules, true)
	}

	// Inject project context (artifact, project info, AGENTS.md)
	l.injectProjectContext(builder)

	// Tool descriptions are omitted from the system prompt because they are
	// already sent via the API's tools parameter, avoiding duplication.

	// Evidence requirements apply to all prompt variants
	builder.AddSectionWithStability("Evidence Requirements", evidenceSection, true)

	// Inject compression instructions when compression is active
	if l.compressionPipeline != nil {
		builder.AddSectionWithStability("Context Compression", compressionPrompt, true)
	}

	return l.assembleSystemPrompt(builder)
}

// shouldFetchOnQuery returns true if memory should be fetched when agent calls memory tools.
func (l *AgentLoop) shouldFetchOnQuery() bool {
	mode := l.config.Memory.RecallMode
	return mode == RecallModeOnQuery || mode == RecallModeHybrid
}
