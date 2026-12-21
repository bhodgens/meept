package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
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
	"github.com/caimlas/meept/pkg/models"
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

// LoopOption is a functional option for configuring an AgentLoop.
type LoopOption func(*AgentLoop)

// WithLLMClient sets the LLM client (concrete type for backward compatibility).
func WithLLMClient(client *llm.Client) LoopOption {
	return func(l *AgentLoop) {
		if client == nil {
			return
		}
		l.llm = client
		l.llmClient = client
	}
}

// WithLLMChatter sets the LLM chatter interface (supports Client or ProviderManager).
func WithLLMChatter(chatter llm.Chatter) LoopOption {
	return func(l *AgentLoop) {
		if chatter != nil {
			l.llm = chatter
			// Try to extract concrete client for config access
			if client, ok := chatter.(*llm.Client); ok {
				l.llmClient = client
			}
		}
	}
}

// WithResolver sets the model resolver for alias resolution.
func WithResolver(resolver *llm.Resolver) LoopOption {
	return func(l *AgentLoop) {
		l.resolver = resolver

		// Data posture (sovereign-router-parity leaf 05, Contract C4):
		// the resolve-time prompt seam. The resolver reads the loop's
		// per-turn prompt snapshot at alias resolution so the position-1
		// postureFilter can scan the OUTBOUND user text before any model
		// is chosen (sensitive turn -> rotation bypasses non-cleared
		// models wholesale). Nil resolver: no seam — a resolver without
		// this closure fail-opens (no text = non-sensitive), so eval/test
		// resolvers keep the byte-identical posture. The read is LOCK-FREE
		// (atomic snapshot): the resolver may call this while holding its
		// own r.mu on deep re-entry paths, where an l.mu take would
		// self-deadlock (see turnPosturePrompt's field contract).
		if resolver != nil {
			resolver.SetResolvePostureContext(func(sessionID string) string {
				// LOCK-FREE read (see turnPosturePrompt's contract): the
				// resolver calls this while holding its own r.mu on deep
				// re-entry paths; taking l.mu here self-deadlocked
				// (observed live). The atomic snapshot needs no lock.
				if p := l.turnPosturePrompt.Load(); p != nil {
					return *p
				}
				return ""
			})
		}

		// Loop refusal fallback (refusal-fallback tree 03). The resolver
		// backs the ModelResolver seam; the serving ref reads alias
		// resolution through the same resolver. Explicit per-loop overrides
		// (SetRefusal* setters) stay authoritative — wiring must be able to
		// run in any order without clobbering a test/daemon override.
		if l.refusalResolver == nil {
			l.refusalResolver = resolver
		}
		if l.refusalServingRef == nil {
			l.refusalServingRef = l.refusalServingModelRef
		}
		if l.refusalOverrideApplier == nil {
			l.refusalOverrideApplier = l.SetPersistentModelOverride
		}
		if l.refusalOverrideClear == nil {
			l.refusalOverrideClear = l.ClearModelOverride
		}
		// Refusal-supervisor daemon wiring leaf (gh #231): the escalation
		// event publisher previously rode THIS closure — but WithResolver
		// runs BEFORE WithMessageBus on every ConfigSnapshot clone and on
		// registry createLoop (option-slice order), so l.bus was still nil
		// at apply time and the arm guard never fired: session clones and
		// registry specialists shipped no escalation event at all (bughunt
		// B-02, the #231 shape reintroduced). The arming moved OUT of here
		// to NewAgentLoop's post-option phase (armRefusalEventPublisher),
		// which runs after the full option slice on every construction
		// path (template, clones, registry, voice GetOrCreateWired).
	}
}

// armRefusalEventPublisher arms the refusal escalation event publisher
// (gh #231, bughunt B-02 root fix): the bus closure publishes
// TopicAgentModelEscalated-shaped events (mirrors the
// verification-escalation trigger, TopicAgentModelEscalated → WS
// agent_progress). It runs in NewAgentLoop AFTER the full option slice,
// so the bus is final regardless of option order — the previous
// WithResolver-closure arming dead-locked on the seam whenever
// WithResolver preceded WithMessageBus (ConfigSnapshot clones, registry
// createLoop), leaving those loops silent on every refusal escalation.
// Explicit setters stay authoritative: only arm when nil. Nil-safe: no
// bus = nil publisher = no publish, no panic (handleRefusal skips).
func (l *AgentLoop) armRefusalEventPublisher() {
	if l.refusalEventPublisher != nil || l.bus == nil {
		return
	}
	busRef := l.bus
	l.refusalEventPublisher = func(topic string, payload map[string]any) {
		if msg, err := models.NewBusMessage(models.MessageTypeEvent, l.agentID, payload); err == nil {
			busRef.Publish(topic, msg)
		}
	}
}

// WithModelRef sets the model reference (alias name or direct model ref) from the agent spec.
func WithModelRef(modelRef string) LoopOption {
	return func(l *AgentLoop) {
		l.modelRef = modelRef
	}
}

// Chatter returns the loop's LLM chatter (Client, ProviderManager, or a
// wrapper such as the context firewall). Read-only seam for wiring tests.
func (l *AgentLoop) Chatter() llm.Chatter {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.llm
}

// GetModelRef returns the loop's model reference (alias name or direct
// "provider/model" ref; empty = the loop keeps the client it was built
// with). Read-only seam for wiring tests.
func (l *AgentLoop) GetModelRef() string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.modelRef
}

// WithAgentSpec sets the agent specification for inference parameter overrides.
func WithAgentSpec(spec *AgentSpec) LoopOption {
	return func(l *AgentLoop) {
		l.spec = spec
		if spec != nil && spec.Model != "" {
			l.modelRef = spec.Model
		}
	}
}

// WithLearningPipeline sets the learning pipeline for pattern extraction.
func WithLearningPipeline(lp LearningPipeline) LoopOption {
	return func(l *AgentLoop) {
		if lp != nil {
			l.learningPipeline = lp
		}
	}
}

// WithLearningCapture wires the LoRA research capture recorder so that
// tool calls are appended to the learning pipeline's raw captures log.
func WithLearningCapture(lc *learning.CaptureRecorder) LoopOption {
	return func(l *AgentLoop) {
		if lc != nil {
			l.learningCapture = lc
		}
	}
}

// WithAdapterRouter wires the LoRA adapter router so that domain-specific
// adapters can be selected at inference time. Nil guard prevents typed-nil
// panic.
func WithAdapterRouter(ar *llm.AdapterRouter) LoopOption {
	return func(l *AgentLoop) {
		if ar != nil {
			l.adapterRouter = ar
		}
	}
}

// WithReflectionCollector wires the immediate self-reflection collector
// (Turbo Thread E). When set, the loop calls ReflectTurn after each
// successful turn. Nil guard prevents typed-nil panic.
func WithReflectionCollector(rc *ReflectionCollector) LoopOption {
	return func(l *AgentLoop) {
		if rc != nil {
			l.reflectionCollector = rc
		}
	}
}

// WithUsageTracker sets the skill usage tracker for closed-loop skill
// evolution. The tracker records per-skill injection counts and outcomes so
// the evolver can identify low performers. Nil guard prevents typed-nil panic.
func WithUsageTracker(ut lifecycleUsageTracker) LoopOption {
	return func(l *AgentLoop) {
		if ut != nil {
			l.usageTracker = ut
		}
	}
}

// WithReviewVerdictEmitter sets the L6 adversarial-verdict emission seam
// for the verification hook this loop registers (nil guard per setter
// convention: a typed-nil publisher leaves the hook non-emitting).
func WithReviewVerdictEmitter(pub ReviewVerdictPublisher) LoopOption {
	return func(l *AgentLoop) {
		if pub != nil {
			l.reviewVerdicts = pub
		}
	}
}

// WithToolRegistry sets the tool registry.
func WithToolRegistry(registry ToolRegistry) LoopOption {
	return func(l *AgentLoop) {
		if registry != nil {
			l.registry = registry
			l.applySchemaModeLocked()
		}
	}
}

// SetToolRegistry replaces the loop's tool registry. Nil is ignored.
// Voice employee turns use this on the per-session clone only, so the
// shared template registry stays the full set.
func (l *AgentLoop) SetToolRegistry(registry ToolRegistry) {
	if l == nil || registry == nil {
		return
	}
	l.mu.Lock()
	l.registry = registry
	l.applySchemaModeLocked()
	l.mu.Unlock()
}

// ToolRegistry returns the registry this loop sends to the model.
// Nil if the loop is nil or no registry is attached.
func (l *AgentLoop) ToolRegistry() ToolRegistry {
	if l == nil {
		return nil
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.registry
}

// SetSchemaModeConfig supplies the [agent.tools] tool-schema settings
// (loop-economics leaf 02) used to resolve the registry's schema mode.
// Call it any time before or after the registry is attached; when a registry
// is present the mode is applied immediately, otherwise it is applied on
// attach (or at loop-construction time if the option ran first).
func (l *AgentLoop) SetSchemaModeConfig(cfg config.AgentToolsConfig) {
	l.mu.Lock()
	l.schemaModeCfg = cfg
	l.schemaModeSet = true
	l.applySchemaModeLocked()
	l.mu.Unlock()
}

// applySchemaModeWithLock applies the schema-mode config to the attached
// registry under l.mu.
func (l *AgentLoop) applySchemaModeWithLock() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.applySchemaModeLocked()
}

// applySchemaModeLocked pushes the effective tool-schema mode into the
// attached registry. Resolution order (leaf 02): resolved per-model
// schema_mode > provider schema_mode > global [agent.tools].schema_mode
// > "indexed" (indexed is default-on; "full" restores legacy full-schema
// payloads). always_full falls back to config.DefaultAlwaysFullTools().
// l.mu must be held by the caller. No-op when the registry does not expose
// SetSchemaMode (e.g. placeholder registries).
func (l *AgentLoop) applySchemaModeLocked() {
	if l.registry == nil {
		return
	}
	sm, ok := l.registry.(interface {
		SetSchemaMode(tools.SchemaMode, []string)
	})
	if !ok {
		return
	}

	// Global mode from [agent.tools]; "" means the indexed default.
	modeStr := ""
	alwaysFull := config.DefaultAlwaysFullTools()
	if l.schemaModeSet {
		modeStr = l.schemaModeCfg.SchemaMode
		if len(l.schemaModeCfg.AlwaysFull) > 0 {
			alwaysFull = l.schemaModeCfg.AlwaysFull
		}
	}

	// Per-model / per-provider overrides via the resolver and the loop's
	// active model config.
	if l.resolver != nil && l.llmClient != nil {
		if mc := l.llmClient.Config(); mc != nil {
			modeStr = l.resolver.EffectiveSchemaMode(mc.ProviderID, mc.ModelID, modeStr)
		}
	}

	switch modeStr {
	case "full":
		sm.SetSchemaMode(tools.SchemaModeFull, alwaysFull)
	default:
		sm.SetSchemaMode(tools.SchemaModeIndexed, alwaysFull)
	}
}

// WithSecurityChecker sets the security permission checker.
func WithSecurityChecker(checker *security.PermissionChecker) LoopOption {
	return func(l *AgentLoop) {
		l.security = checker
	}
}

// SetSecurityChecker replaces the loop's security permission checker after
// construction (agent-groups leaf 01 T2): session-loop creation injects a
// per-session clone carrying the session's own fence stage. Nil-safe per
// setter convention (a nil checker is a no-op, keeping the current one).
// The executor is re-pointed too: it holds the checker it was constructed
// with, so checkPermission routes through the session-scoped instance.
func (l *AgentLoop) SetSecurityChecker(checker *security.PermissionChecker) {
	if l == nil || checker == nil {
		return
	}
	l.mu.Lock()
	l.security = checker
	if l.executor != nil {
		l.executor.SetSecurityChecker(checker)
	}
	l.mu.Unlock()
}

// WithGroupResolution carries the agent's group policy resolution record
// onto the loop at construction (agent-groups leaf 04 T1). A nil record
// (ungrouped + default_managed=false) is the legacy posture: no group gate.
func WithGroupResolution(res *groups.Resolved) LoopOption {
	return func(l *AgentLoop) {
		l.groupResolution = res
	}
}

// GroupResolution returns the loop's group policy record (nil = unmanaged).
func (l *AgentLoop) GroupResolution() *groups.Resolved {
	if l == nil {
		return nil
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.groupResolution
}

// Security returns the loop's current permission checker (nil = none).
// Daemon-side consumers (step-job fence arming) read it to derive a
// fence-carrying clone.
func (l *AgentLoop) Security() *security.PermissionChecker {
	if l == nil {
		return nil
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.security
}

// SetGroupResolution re-points the loop's group resolution record after
// construction (config hot-reload lane: the daemon resolves a fresh record
// and swaps it atomically; the executor is re-pointed too, mirroring
// SetSecurityChecker). Typed-nil safe: a nil record clears the gate (the
// ungrouped legacy posture), never leaves a stale deny list live.
func (l *AgentLoop) SetGroupResolution(res *groups.Resolved) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.groupResolution = res
	if l.executor != nil {
		l.executor.SetGroupResolution(res)
	}
	l.mu.Unlock()
}

// SetExecutorDecisionLogLevel forwards security.groups.decision_log_level
// to this loop's executor (agent-groups leaf 04 daemon wiring): the C2
// permission decision-audit lines log at the configured level. Nil-safe and
// nil-executor safe; the daemon calls it after loop construction.
func (l *AgentLoop) SetExecutorDecisionLogLevel(level string) {
	if l == nil {
		return
	}
	l.mu.RLock()
	exec := l.executor
	l.mu.RUnlock()
	if exec != nil {
		exec.SetDecisionLogLevel(level)
	}
}

// SetMessageBus sets the message bus for event publishing.
func WithMessageBus(b *bus.MessageBus) LoopOption {
	return func(l *AgentLoop) {
		l.bus = b
	}
}

// WithLoopLogger sets the logger.
func WithLoopLogger(logger *slog.Logger) LoopOption {
	return func(l *AgentLoop) {
		l.logger = logger
	}
}

// WithAgentConfig sets the agent configuration.
func WithAgentConfig(config AgentConfig) LoopOption {
	return func(l *AgentLoop) {
		l.config = config
	}
}

// WithRepeatErrorBudget sets the repeat-identical-error breaker's per-key
// failure budget (agent.repeat_error_limit). Values <= 0 fall back to the
// shipped default (maxIdenticalToolErrors, mirrored in
// config.DefaultCfgRepeatErrorLimit) at breaker construction, so the config
// loader can pass the raw field through unchanged. The config is the source
// of truth; this option exists so the daemon wiring path and tests can thread
// the loaded value into NewAgentLoop.
func WithRepeatErrorBudget(n int) LoopOption {
	return func(l *AgentLoop) {
		l.repeatErrorBudget = n
	}
}

// SetSoulProvider attaches the user-authored persona provider (SOUL.md).
// Once set, every system-prompt build site reads the live soul text in the
// Personality slot. Pass nil to detach (falls back to config.Personality).
// The provider's reload hook is wired here so hot reloads are visible to
// subsequent builds without loop restart.
func (l *AgentLoop) SetSoulProvider(sp *SoulProvider) {
	l.mu.Lock()
	l.soul = sp
	hook := func(text string) {
		l.logger.Debug("soul reloaded; next prompt build uses new persona",
			"session_id", l.sessionID, "bytes", len(text))
	}
	l.mu.Unlock()
	if sp != nil {
		sp.SetReloadHook(hook)
	}
}

// effectivePersonality returns the personality text for prompt building:
// the live soul text when a soul provider is attached, else the static
// AgentConfig.Personality. All PromptConfig sites must go through this.
func (l *AgentLoop) effectivePersonality() string {
	l.mu.RLock()
	sp := l.soul
	l.mu.RUnlock()
	if sp != nil {
		return sp.Current()
	}
	return l.config.Personality
}

// WithMemvidClient sets the memvid client for memory injection.
func WithMemvidClient(client *memvid.Client) LoopOption {
	return func(l *AgentLoop) {
		l.memvid = client
	}
}

// WithAgentID sets the agent identifier.
func WithAgentID(id string) LoopOption {
	return func(l *AgentLoop) {
		l.agentID = id
	}
}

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

// WithTaskStore sets the task store for inherited memory fetching.
func WithTaskStore(store *task.Store) LoopOption {
	return func(l *AgentLoop) {
		l.taskStore = store
	}
}

// WithShadowManager sets the shadow manager for few-shot example injection.
func WithShadowManager(mgr *shadow.Manager) LoopOption {
	return func(l *AgentLoop) {
		l.shadowMgr = mgr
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

// WithSessionAttached marks the loop as bound to a watching chat session.
// Default is TRUE (legacy chat behavior); pass false for detached runners
// (employee goal rounds) whose final text must be delivered as a notify.
func WithSessionAttached(attached bool) LoopOption {
	return func(l *AgentLoop) {
		l.mu.Lock()
		l.sessionAttached = attached
		l.mu.Unlock()
	}
}

// WithIsolatedChild marks the loop as an isolated child (C4): ClassifyRun
// forces SpeakParent so the child can never reach the user.
func WithIsolatedChild(isolated bool) LoopOption {
	return func(l *AgentLoop) {
		l.mu.Lock()
		l.isolatedChild = isolated
		l.mu.Unlock()
	}
}

// WithInteractiveTurns marks this loop's chat turns INTERACTIVE for
// model-slot acquisition (tree 04 leaf 03, D11): when the LLM client's
// concurrency gate is capped, this loop's llm.Chat calls acquire slots on
// the interactive lane, ahead of waiting background callers (verifier
// children, registry specialists, goal loops). Default is FALSE
// (background) — only the daemon's user-facing chat loop opts in.
func WithInteractiveTurns(interactive bool) LoopOption {
	return func(l *AgentLoop) {
		l.mu.Lock()
		l.interactiveTurns = interactive
		l.mu.Unlock()
	}
}

// SetIsolatedChild flips the isolated-child bit after construction (the
// dispatcher decides isolation at spawn time, which can be after the loop
// was built from a template).
func (l *AgentLoop) SetIsolatedChild(isolated bool) {
	l.mu.Lock()
	l.isolatedChild = isolated
	l.mu.Unlock()
}

// SetSessionAttached flips the session-attached bit after construction.
func (l *AgentLoop) SetSessionAttached(attached bool) {
	l.mu.Lock()
	l.sessionAttached = attached
	l.mu.Unlock()
}

// SetAutonomous marks the loop for AUTONOMOUS (job-driven, headless)
// execution. Staging tools consult the marker via the execution context
// (executeToolCalls injects it) and write directly instead of staging a
// pending change that no later turn can accept. Guarded by mu.
func (l *AgentLoop) SetAutonomous(autonomous bool) {
	l.mu.Lock()
	l.autonomous = autonomous
	l.mu.Unlock()
}

// speakContextSnapshot reads the speak wiring under the loop lock.
func (l *AgentLoop) speakContextSnapshot() (router *SpeakRouter, attached, isolated bool) {
	l.mu.RLock()
	router = l.speakRouter
	attached = l.sessionAttached
	isolated = l.isolatedChild
	l.mu.RUnlock()
	return router, attached, isolated
}

// WithResultCache sets the result cache for the agent loop.
func WithResultCache(cache *ResultCache) LoopOption {
	return func(l *AgentLoop) {
		if cache != nil {
			l.cache = cache
		}
	}
}

// WithProgressEnabled enables or disables progress event publishing.
func WithProgressEnabled(enabled bool) LoopOption {
	return func(l *AgentLoop) {
		l.progressEnabled = enabled
	}
}

// (WithProgressInterval removed — AGENT-19: field was never read after agent loop refactors)

// WithSecurityOrchestrator sets the security orchestrator for input/output processing.
func WithSecurityOrchestrator(orch *intsecurity.Orchestrator) LoopOption {
	return func(l *AgentLoop) {
		l.securityOrch = orch
	}
}

// SetPiiRestoreHook attaches the PII-unmasking restore lane (pii leaf 02).
// Typed-nil guarded: a nil hook is a no-op (feature off). Called from
// components.go AFTER hook registration. Session clones inherit the lane
// through the ConfigSnapshot seam closure (wiring-gap leaf 01), which
// re-attaches the shared *PiiRestoreHook on every GetOrCreateWired clone
// (its RestoreOutput is stateless per call, scoped by the sessionID
// argument). Verifier children (site 3) intentionally run hook-less:
// their raw output is post-processed by the parent loop's ScanOutput
// path, so the restore lane applies once on the parent's final response.
func (l *AgentLoop) SetPiiRestoreHook(hook *PiiRestoreHook) {
	if hook == nil {
		return
	}
	l.mu.Lock()
	l.piiRestore = hook
	l.mu.Unlock()
}

// PiiRestoreHook returns the attached restore lane (nil when off). The
// ConfigSnapshot seam re-attaches it on per-session clones.
func (l *AgentLoop) PiiRestoreHook() *PiiRestoreHook {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.piiRestore
}

// SetTurnSystemPrefix arms a one-shot system-prompt prefix for the next
// RunOnce on this receiver. Empty prefix is a no-op. The prefix is
// prepended to that turn's system prompt and then cleared. It is never
// written onto the loop's permanent system prompt.
func (l *AgentLoop) SetTurnSystemPrefix(prefix string) {
	if l == nil || prefix == "" {
		return
	}
	l.mu.Lock()
	l.turnSystemPrefix = prefix
	l.mu.Unlock()
}

// consumeTurnSystemPrefix returns the armed one-shot prefix and clears it,
// so a later RunOnce on this receiver does not see it again.
func (l *AgentLoop) consumeTurnSystemPrefix() string {
	if l == nil {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	prefix := l.turnSystemPrefix
	l.turnSystemPrefix = ""
	return prefix
}

// prependTurnSystemPrefix prepends prefix to a turn's assembled system
// prompt. It does not mutate the loop's permanent prompt config.
func prependTurnSystemPrefix(prefix, systemPrompt string) string {
	if prefix == "" {
		return systemPrompt
	}
	if systemPrompt == "" {
		return prefix
	}
	return prefix + "\n\n" + systemPrompt
}

// LastTurnTokens returns the ACCUMULATED provider TotalTokens for the turn
// that just finished (bughunt M1): the sum of every non-zero provider
// response in the turn, not the last call's snapshot. It is 0 only when
// that turn's provider sent no usage. Because usage is added as it arrives,
// this same value is visible to the per-turn token gate DURING tool
// execution via the executor's turn-tokens provider (loop.go:3125).
func (l *AgentLoop) LastTurnTokens() int {
	if l == nil {
		return 0
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	if !l.lastTurnUsageSeen {
		return 0
	}
	return l.lastTurnTokens
}

// LastTurnCostUSD returns the provider dollar cost (llm.Response.CostUSD)
// accumulated across the turn that just finished (goal-loop budget lane).
// It is 0 when that turn's provider reported no cost (unconfigured prices).
func (l *AgentLoop) LastTurnCostUSD() float64 {
	if l == nil {
		return 0
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	if !l.lastTurnCostSeen {
		return 0
	}
	return l.lastTurnCostUSD
}

// resetLastTurnTokens clears the previous turn's accumulated usage and cost
// at turn start, so a turn that never receives provider usage reports 0 and
// a new turn's accumulation starts fresh from zero.
func (l *AgentLoop) resetLastTurnTokens() {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.lastTurnTokens = 0
	l.lastTurnUsageSeen = false
	l.lastTurnCostUSD = 0
	l.lastTurnCostSeen = false
	l.mu.Unlock()
}

// recordTurnProviderUsage ACCUMULATES TotalTokens from each provider
// response onto this turn (bughunt M1). It mirrors recordTurnCostUSD's `+=`:
// every provider response ADDS its TotalTokens to the running turn total so
// the per-turn token gate sees the true cumulative count during tool
// execution, not the last call's snapshot. A zero TokenUsage means the
// provider sent no usage and is ignored, so an absent report neither
// clobbers the count nor marks the turn as having reported usage. The turn
// total is reset at turn start by resetLastTurnTokens.
func (l *AgentLoop) recordTurnProviderUsage(usage llm.TokenUsage) {
	if l == nil || usage == (llm.TokenUsage{}) {
		return
	}
	l.mu.Lock()
	l.lastTurnUsageSeen = true
	l.lastTurnTokens += usage.TotalTokens
	l.mu.Unlock()
}

// recordTurnCostUSD accumulates a provider response's dollar cost
// (llm.Response.CostUSD) onto this turn. A zero cost means the provider
// configured no prices and is ignored, so an unseen cost is never
// misread as a reported one.
func (l *AgentLoop) recordTurnCostUSD(costUSD float64) {
	if l == nil || costUSD <= 0 {
		return
	}
	l.mu.Lock()
	l.lastTurnCostSeen = true
	l.lastTurnCostUSD += costUSD
	l.mu.Unlock()
}

// recordTurnTotal is retained as the terminal-return report for the
// routing-funnel C3 lane. Since bughunt M1 the in-flight accumulation in
// recordTurnProviderUsage already holds the true sum (every provider
// response added it as it arrived), so this is intentionally a no-op: the
// terminal totalTokens local would otherwise clobber a larger accumulated
// value on turns that re-enter reasoningCycle (reply-guard rewrite retries,
// skill/task cycles) without going through resetLastTurnTokens between
// cycles. The final LastTurnTokens read therefore stays the exact sum with
// no double-counting.
func (l *AgentLoop) recordTurnTotal(_ int) {
	// No-op: lastTurnTokens is the authoritative accumulated sum. Kept as a
	// named seam so callers and tests can still reference the terminal
	// report point without reintroducing the overwrite bug.
}

// SessionID returns the loop's session identifier (the identity the loop was
// constructed with). Read-only, used for tool-context session attribution
// (DSH-6); may be empty on degenerate loops.
func (l *AgentLoop) SessionID() string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.sessionID
}

// WithCapabilityIndex sets the capability index for skill discovery.
func WithCapabilityIndex(ci *skills.CapabilityIndex) LoopOption {
	return func(l *AgentLoop) {
		l.capabilityIndex = ci
	}
}

// WithSkillLoader sets the lazy skill loader for on-demand loading.
func WithSkillLoader(loader *skills.LazySkillLoader) LoopOption {
	return func(l *AgentLoop) {
		l.skillLoader = loader
	}
}

// WithPrefetchCallback sets the callback for prefetching memory context.
// This implements the Hermes pattern where context is prefetched at turn completion
// for the next turn, enabling background retrieval and reduced latency.
func WithPrefetchCallback(callback func(query string, maxItems int)) LoopOption {
	return func(l *AgentLoop) {
		l.prefetchCallback = callback
	}
}

// loopWorkerIDKey carries the loop's watchdog worker id (agentID:convID)
// in the turn context so deep seams (tool executors) can credit progress.
type loopWorkerIDKey struct{}

// workerIDFromContext returns the loop's watchdog worker id ("" when the
// turn ran without registration).
func workerIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(loopWorkerIDKey{}).(string); ok {
		return v
	}
	return ""
}

// WithMessageQueue sets the steering/follow-up message queue.
// When nil (default), queue processing is skipped with no behavior change.
func WithMessageQueue(q *MessageQueue) LoopOption {
	return func(l *AgentLoop) {
		l.queue = q
	}
}

// WithAgentRegistry sets the agent registry for queue registration.
// The loop will register/unregister its queue with the registry during RunOnce.
func WithAgentRegistry(r *AgentRegistry) LoopOption {
	return func(l *AgentLoop) {
		l.agentRegistry = r
	}
}

// WithArtifactManager sets the Claude artifact manager for project context injection.
func WithArtifactManager(am *ArtifactManager) LoopOption {
	return func(l *AgentLoop) {
		l.artifactManager = am
	}
}

// WithHallucinationDetector sets the hallucination detector for LLM output validation.
func WithHallucinationDetector(hd *HallucinationDetector) LoopOption {
	return func(l *AgentLoop) {
		l.hallucinationDetector = hd
	}
}

// WithRepoMapGenerator sets the repository map generator for context enrichment.
func WithRepoMapGenerator(gen *repomap.RepoMapGenerator) LoopOption {
	return func(l *AgentLoop) {
		l.repoMapGen = gen
	}
}

// WithWatchdog sets the watchdog for agent loop monitoring.
func WithWatchdog(w *Watchdog) LoopOption {
	return func(l *AgentLoop) {
		l.watchdog = w
	}
}

// WithGlobalRules sets the global rules content to inject into all prompts.
func WithGlobalRules(rules string) LoopOption {
	return func(l *AgentLoop) {
		l.config.GlobalRules = rules
	}
}

// WithTTSRManager sets the TT-SR manager for mid-stream rule enforcement.
// When enabled, each streaming delta is checked against loaded rules.
// If a rule matches, the stream is aborted and the rule content is
// retried on the next reasoning cycle.
func WithTTSRManager(mgr *TTSRManager) LoopOption {
	return func(l *AgentLoop) {
		if mgr != nil {
			l.ttsrManager = mgr
		}
	}
}

// WithSharedConversationStore sets a shared conversation store for cross-agent handoffs.
func WithSharedConversationStore(store *ConversationStore) LoopOption {
	return func(l *AgentLoop) {
		if store != nil {
			l.conversations = store
		}
	}
}

// WithEventEmitter sets the event emitter for agent lifecycle events.
func WithEventEmitter(em *EventEmitter) LoopOption {
	return func(l *AgentLoop) {
		if em != nil {
			l.eventEmitter = em
		}
	}
}

// WithHookRegistry sets the hook registry for transform and lifecycle hooks.
func WithHookRegistry(hr *HookRegistry) LoopOption {
	return func(l *AgentLoop) {
		if hr != nil {
			l.hookRegistry = hr
		}
	}
}

// WithNotificationPublisher sets the notification publisher for desktop notifications.
func WithNotificationPublisher(publisher NotificationPublisher) LoopOption {
	return func(l *AgentLoop) {
		if publisher != nil {
			l.notificationPublisher = publisher
		}
	}
}

// WithQuotaTracker sets the quota episode tracker for this agent loop.
// When set, quota-wait errors will be tracked and escalation events will
// be published to the bus.
func WithQuotaTracker(tracker *QuotaEpisodeTracker) LoopOption {
	return func(l *AgentLoop) {
		if tracker != nil {
			l.quotaTracker = tracker
		}
	}
}

// WithMCPServerLister sets the MCP server lister for system prompt context.
func WithMCPServerLister(lister func() []MCPServerInfo) LoopOption {
	return func(l *AgentLoop) {
		l.mcpServerLister = lister
	}
}

// WithModelOverride sets the model override for the next reasoning cycle.
// This is used by the dispatcher to apply user-specified model reassignment.
func WithModelOverride(modelRef string) LoopOption {
	return func(l *AgentLoop) {
		l.modelOverride = modelRef
	}
}

// SetModelOverride sets the model override at runtime (thread-safe).
// This is a one-shot override: it auto-clears after one reasoning cycle
// via the consumption site in reasoningCycle. Used by the dispatcher for
// user-driven model reassignment.
func (l *AgentLoop) SetModelOverride(modelRef string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// Leaf 04 (audit R1 anti-demotion): a persistent override (escalation
	// fix-loop window, shadow hot-swap) is not demoted to one-shot when the
	// same turn's applyTurnModification replays the already-armed ref.
	if l.modelOverridePersistent && l.modelOverride == modelRef {
		return
	}
	l.modelOverride = modelRef
	l.modelOverridePersistent = false
}

// SetPersistentModelOverride sets a model override that does NOT auto-clear
// after one cycle. Used by shadow training hot-swap so the baked adapter
// persists until ClearModelOverride is explicitly called. Thread-safe.
func (l *AgentLoop) SetPersistentModelOverride(modelRef string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.modelOverride = modelRef
	l.modelOverridePersistent = true
}

// GetModelOverride returns the current model override (thread-safe).
func (l *AgentLoop) GetModelOverride() string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.modelOverride
}

// IsModelOverridePersistent returns true if the current override was set via
// SetPersistentModelOverride and should NOT auto-clear after one cycle.
// Thread-safe.
func (l *AgentLoop) IsModelOverridePersistent() bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.modelOverridePersistent
}

// ClearModelOverride clears the model override after it has been applied.
// Also resets the persistent flag so subsequent SetModelOverride calls
// behave as one-shot by default.
func (l *AgentLoop) ClearModelOverride() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.modelOverride = ""
	l.modelOverridePersistent = false
}

// ApplyRequestModel applies a client-supplied per-request model ref
// (chat.request "model": an alias name or "provider/model-id") through the
// same one-shot SetModelOverride seam the dispatcher's parsed user
// directives use — so it takes the SAME precedence slot: request model /
// user directive > alias resolution > default ordering. It is one-shot for
// the turn that carries it: reasoningCycle consumes and clears it, and
// nothing is written to the config. An empty ref is a no-op (the turn runs
// the alias/default chain unchanged). Alias names are resolved to their
// first "provider/model-id" member here so the in-cycle override branch
// (which resolves via ResolveRef) can serve the turn; unresolvable refs are
// logged at Warn and dropped, matching the in-cycle branch's behavior.
// Thread-safe.
func (l *AgentLoop) ApplyRequestModel(modelRef string) {
	if modelRef == "" {
		return
	}
	var mc *llm.ModelConfig
	if l.resolver != nil {
		mc = l.resolver.ResolveRef(modelRef)
	}
	if mc == nil {
		if l.resolver != nil && l.resolver.HasAlias(modelRef) {
			// Not a provider/model ref — is it an alias name?
			if resolved, err := l.resolver.ResolveForAlias(modelRef, ""); err == nil && resolved != nil {
				modelRef = resolved.ProviderID + "/" + resolved.ModelID
				mc = resolved
			} else {
				l.logger.Warn("Per-request model alias could not be resolved, using current model chain",
					"agent_id", l.agentID,
					"model_ref", modelRef,
				)
				return
			}
		} else {
			l.logger.Warn("Per-request model could not be resolved, using current model chain",
				"agent_id", l.agentID,
				"model_ref", modelRef,
			)
			return
		}
	}
	l.SetModelOverride(modelRef)
	// dynamic-tools leaf 05: the warn-once capability-gate downgrade. When
	// "search" exposure is configured and the switched-to model is not
	// frontier-class, exactly ONE warn line naming the model is emitted;
	// repeat overrides to the same model do not re-log. No-op when the
	// dynamic flag is off or the tier is not "search" (byte-identical legacy).
	l.applyExposureGate(modelRef, mc)
	l.logger.Info("Per-request model override armed",
		"agent_id", l.agentID,
		"model_ref", modelRef,
	)
}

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

// consumeTurnDifficulty reads and clears the armed per-turn difficulty for
// this resolve. The one-shot contract mirrors the override pin: the value
// arms for the turn's FIRST alias resolution (the sticky pin's creation or
// release decision), then clears so later tool-loop iterations and the next
// turn stay unclassified (difficulty 0 = inert). Callers on the turn
// goroutine only.
func (l *AgentLoop) consumeTurnDifficulty() int {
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
	if _, err := l.resolver.ResolveForAliasDifficulty(ref, sid, l.consumeTurnDifficulty()); err != nil {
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

// SetVoiceDeltaSink installs the OPTIONAL per-turn assistant-TEXT delta
// collector used by the daemon voice lane (branch 02 CT6). Passing nil CLEARS
// the sink — the daemon clears it after RunOnce so cached per-session clones
// never leak a sink into a later turn or another session. The callback is
// invoked from the LLM streaming callback goroutine; it must be fast and
// non-blocking (the StreamSink.OnDelta it is wired to is). Nil-receiver safe.
//
// FINAL-REPLY-ONLY GATE (bughunt 2026-11-29 V1, regression-fixed V2): the
// sink receives deltas from ONE reply generation only — the one producing
// the authoritative reply. Each iteration's deltas are buffered; a tool-call
// iteration discards its buffer; a final text iteration commits it as ONE
// batch after the stream completes (NO token-level streaming — the tool-call
// decision is only knowable after the full response). Guard rewrites are a
// NEW reply generation and RE-ARM the latch/buffer through voiceDeltaRearm,
// so the corrected reply's clean deltas reach the sink exactly once.
func (l *AgentLoop) SetVoiceDeltaSink(fn func(delta string)) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.voiceDeltaSink = fn
	l.voiceDeltaBuf.Reset()
	l.voiceDeltaFlushed = false
	l.mu.Unlock()
}

// voiceDeltaBeginIteration starts a fresh buffered capture for one reasoning
// iteration: it discards any prior unflushed buffer, retracting anything a
// prior iteration's H14c early flush already streamed (the same retraction
// the tool-call branch's discard performs — iteration boundaries are
// redundant with it but must never leave a streamed prefix from a dead
// generation sitting in the sink). Called at the top of every iteration in
// reasoningCycle.
func (l *AgentLoop) voiceDeltaBeginIteration() {
	if l == nil {
		return
	}
	l.mu.Lock()
	if l.voiceDeltaStreamed == "" {
		// Nothing streamed for the prior generation: the plain reset is
		// byte-identical to the pre-H14c posture.
		l.voiceDeltaBuf.Reset()
		l.mu.Unlock()
		return
	}
	streamed := l.voiceDeltaStreamed
	l.voiceDeltaBuf.Reset()
	l.voiceDeltaStreamed = ""
	l.voiceDeltaFlushed = false
	l.mu.Unlock()
	l.mu.RLock()
	fn := l.voiceDeltaSink
	l.mu.RUnlock()
	l.invokeVoiceDeltaSink(fn, voiceDeltaRetractPrefix(streamed))
}

// voiceDeltaDiscard drops the buffered deltas of an iteration that did NOT
// produce the authoritative reply (a tool-call iteration). The buffer stays
// empty for the next iteration, and any H14c mid-stream early flush the
// iteration already sent to the sink is RETRACTED through the same control
// channel (the adapter's clear/gen machinery retires the aired audio — the
// planning chatter must never stay in the daemon's StreamSink while the
// real answer streams). Called from the reasoning goroutine.
func (l *AgentLoop) voiceDeltaDiscard() {
	if l == nil {
		return
	}
	var retract string
	l.mu.Lock()
	if streamed := l.voiceDeltaStreamed; streamed != "" {
		retract = voiceDeltaRetractPrefix(streamed)
	}
	l.voiceDeltaBuf.Reset()
	l.voiceDeltaStreamed = ""
	l.voiceDeltaFlushed = false
	l.mu.Unlock()
	if retract != "" {
		l.mu.RLock()
		fn := l.voiceDeltaSink
		l.mu.RUnlock()
		l.invokeVoiceDeltaSink(fn, retract)
	}
}

// voiceDeltaRetractIfStreamed is the C1 (bughunt 2026-12-04) kill-path
// helper: every path that kills a non-authoritative reply generation MUST
// emit the H14c control-edge retraction of whatever its mid-stream early
// flush already aired — BEFORE its ledger is cleared. The labelled-guard
// early returns in reasoningCycle (budget-exhausted unbacked-claims and
// announced-action labelled deliveries) bypass voiceDeltaCommit, and
// voiceDeltaRearm's rewrite path used to clear the ledger citing a
// "commit's retraction" those returns never performed — a killed
// generation left its aired prefix live in the daemon's StreamSink with no
// retraction delta (the exactly-once contract's double-speak window).
// Callers keep their labelled byte-exact reply text UNCHANGED: this only
// retires the already-streamed prefix through the sink, then resets the
// ledger so the follow-up rearm/rewrite cannot double-retract it (the same
// one-writer discipline as voiceDeltaDiscard). No-op when nothing streamed
// or no sink is armed (chat lanes stay byte-identical).
func (l *AgentLoop) voiceDeltaRetractIfStreamed() {
	l.mu.RLock()
	streamed := l.voiceDeltaStreamed
	fn := l.voiceDeltaSink
	l.mu.RUnlock()
	if streamed == "" || fn == nil {
		return
	}
	l.invokeVoiceDeltaSink(fn, voiceDeltaRetractPrefix(streamed))
	l.mu.Lock()
	// Clear the ledger ONLY if nothing re-streamed while the retraction
	// was in flight (the sink callback runs on this goroutine, but a
	// concurrent forwarder could have flushed a new first sentence after
	// our snapshot); that newer prefix belongs to a live generation.
	if l.voiceDeltaStreamed == streamed {
		l.voiceDeltaStreamed = ""
		l.voiceDeltaFlushed = false
	}
	l.mu.Unlock()
}

// voiceDeltaRearm clears the one-flush-per-reply-generation latch and the
// scratch buffer for a NEW reply generation. It is called at the START of
// RunVoiceSpokenRewriteRetry, before the rewrite re-enters reasoningCycle:
// without it the already-consumed latch silently discards the corrected
// reply's deltas (regression A, 91585cde6). The daemon's SetVoiceDeltaSink
// call at turn start is the other arming point; re-arming mid-turn is safe
// because the rewrite is the ONLY path that continues a completed turn.
func (l *AgentLoop) voiceDeltaRearm() {
	if l == nil {
		return
	}
	// C1 (bughunt 2026-12-04): a rearm invoked after a kill path that
	// BYPASSED voiceDeltaCommit (the labelled-guard early returns) must
	// not silently drop the prior generation's streamed-prefix ledger
	// citing a retraction that never ran. Emit the control-edge retraction
	// of the aired prefix here when the ledger still holds one; when the
	// commit already retracted, this is a no-op (voiceDeltaCommit cleared
	// the ledger after sending its own retraction). Never a longer blind
	// timeout, never a weakened assertion: the prefix text rides the
	// retraction frame byte-identically.
	l.voiceDeltaRetractIfStreamed()
	l.mu.Lock()
	l.voiceDeltaBuf.Reset()
	l.voiceDeltaFlushed = false
	l.mu.Unlock()
}

// voiceDeltaCommit commits the buffered REMAINDER deltas of the
// AUTHORITATIVE final text iteration into the sink after the stream
// completes. The FIRST COMPLETE SENTENCE already streamed mid-generation
// through the forwarder's early flush (H14c). If reply trips the SPOKEN
// guard, the machine-shaped text is discarded WITHOUT advancing the
// retraction ledger: the already-streamed prefix is RETRACTED through the
// sink (a dedicated retraction delta carrying the exact prefix text — the
// daemon adapter's clear/gen machinery retires the prefix audio before the
// rewrite speaks), the scratch resets, and the adapter's rewrite re-arms
// so the corrected reply gets its own clean flush. Called only from
// reasoningCycle's final-text return path (no tool calls, no follow-up).
func (l *AgentLoop) voiceDeltaCommit(reply string) {
	if l == nil {
		return
	}
	l.mu.RLock()
	// armed = a sink exists AND this generation still has undelivered text
	// (flushed=false) OR a mid-stream early flush already delivered the
	// first sentence (H14c: flushed=true but the remainder is pending).
	// Plain strings only: a chat lane (no sink) skips the guard scan
	// byte-identically.
	armed := l.voiceDeltaSink != nil && (!l.voiceDeltaFlushed || l.voiceDeltaStreamed != "")
	streamed := l.voiceDeltaStreamed
	l.mu.RUnlock()
	if !armed {
		// No sink (chat lane) or latch already consumed — nothing to
		// commit. Skip the spoken guard entirely so a chat turn stays
		// byte-identical (no per-reply scan).
		l.voiceDeltaDiscard()
		return
	}
	// Classify OUTSIDE the lock: SpokenReplyViolation is pure and takes no
	// loop state, and holding mu while scanning the reply is needless.
	if _, trips := SpokenReplyViolation(reply); trips {
		// Machine-shaped reply: retract anything the early flush already
		// streamed (H14c: the prefix aired mid-generation cannot be
		// un-sent, so the correction handoff must retire it through the
		// adapter's clear/gen machinery — the retraction delta names the
		// exact prefix), drop the rest WITHOUT consuming the flush latch
		// (the retraction does not count as the generation's flush), so
		// the adapter's rewrite can still flush clean text.
		if streamed != "" {
			l.invokeVoiceDeltaSink(l.voiceDeltaSink, voiceDeltaRetractPrefix(streamed))
		}
		l.mu.Lock()
		l.voiceDeltaStreamed = ""
		l.mu.Unlock()
		l.voiceDeltaDiscard()
		return
	}
	l.mu.Lock()
	if l.voiceDeltaSink == nil || (l.voiceDeltaFlushed && l.voiceDeltaStreamed == "") {
		l.voiceDeltaBuf.Reset()
		l.mu.Unlock()
		return
	}
	l.voiceDeltaFlushed = true
	text := l.voiceDeltaBuf.String()
	l.voiceDeltaBuf.Reset()
	l.voiceDeltaStreamed = "" // ledger closed: the reply is now fully delivered
	l.mu.Unlock()
	if text != "" {
		l.invokeVoiceDeltaSink(l.voiceDeltaSink, text)
	}
}

// VoiceDeltaRetractMarker is the byte prefix of a RETRACTION delta the
// voice delta sink can receive (H14c open item 2): when the spoken guard
// trips on a reply whose first sentence ALREADY streamed mid-generation,
// the loop retracts that prefix through the sink as
// VoiceDeltaRetractMarker + <streamed prefix> + "\x00". The daemon adapter
// (internal/daemon/voice_employee.go loopTurnRunner.Run) consumes the
// marker as a control edge (the rewrite's clear/gen machinery retires the
// aired prefix audio) and never feeds it to the StreamSink as speakable
// text. The NUL framing can never collide with model text (the loop's
// reasoningCycle strips NULs from completions before they reach this seam
// via the delta callback — model text is valid UTF-8 prose).
const VoiceDeltaRetractMarker = "\x00voice-retract:"

// voiceDeltaRetractPrefix wraps a retraction payload for the voice delta
// sink: the sink receives the literal prefix wrapped in the marker frame
// the daemon adapter strips before any say/StreamSink consumption. The
// marker names a RETRACTION (drop the already-streamed prefix audio via
// the clear/gen machinery), never speakable text, and the payload inside
// is byte-identical to what was streamed so the adapter can reconcile
// exactly what to retire.
func voiceDeltaRetractPrefix(streamed string) string {
	return VoiceDeltaRetractMarker + streamed + "\x00"
}

// voiceDeltaGuardSuppressed reports whether the machine-shaped spoken-guard
// shapes classify on s (the first sentence a forwarder is about to
// early-flush). Pure and lock-free; cheap on short sentence text.
func voiceDeltaGuardSuppressed(s string) bool {
	_, trips := SpokenReplyViolation(s)
	return trips
}

// voiceDeltaForwarder snapshots the sink for one reasoning iteration. The
// returned closure is nil-safe and BUFFERS deltas into per-turn scratch
// instead of forwarding them wholesale: a tool-planning iteration's chatter
// must never reach the sink. H14c (open item 2): the buffer is flushed
// MID-STREAM as soon as it holds one COMPLETE sentence of the authoritative
// reply generation — the early flush arms at the first sentence terminator,
// so the daemon's StreamSink drain registers the first-sentence boundary
// while the model is still generating and the token-level retraction
// (EventRetract) becomes genuinely mid-generation-capable. The
// tool-call decision is only knowable after the full response, so the
// flush is RETRACTABLE rather than unconditional: a tool-call iteration
// discards its buffer before any terminator can flush (V1), and a final
// text iteration that trips the SPOKEN guard at commit records the
// streamed prefix for the adapter's clear/gen retirement instead of
// dropping it (no double text). Everything after the first terminator
// stays buffered and reaches the sink as the post-commit remainder batch;
// across the two deltas the reply text passes exactly once. Reasoning and
// tool-args ride separate channels and never enter the delta callback.
func (l *AgentLoop) voiceDeltaForwarder() func(string) {
	if l == nil {
		return func(string) {}
	}
	l.mu.RLock()
	fn := l.voiceDeltaSink
	l.mu.RUnlock()
	if fn == nil {
		return func(string) {}
	}
	return func(delta string) {
		var flushed string
		l.mu.Lock()
		l.voiceDeltaBuf.WriteString(delta)
		// H14c: early-flush the FIRST COMPLETE SENTENCE of this
		// iteration's text. The terminator set matches voice.StreamSink's
		// sentenceTerminatorIndex ('.', '!', '?', '\n') — the daemon drain
		// that consumes these deltas splits on exactly these bytes, so
		// the prefix this flushes is a whole sentence to it. Byte index
		// (terminators are single-byte ASCII) + 1 = the rune boundary the
		// sentence ends on. One flush per reply generation: after the
		// latch fires, deltas only accumulate for the final commit.
		if !l.voiceDeltaFlushed {
			if i := l.voiceDeltaSentenceIndex(); i >= 0 {
				sentence := l.voiceDeltaBuf.String()[:i+1]
				if !voiceDeltaGuardSuppressed(sentence) {
					flushed = sentence
					rest := l.voiceDeltaBuf.String()[i+1:]
					l.voiceDeltaBuf.Reset()
					l.voiceDeltaBuf.WriteString(rest)
					l.voiceDeltaFlushed = true
					l.voiceDeltaStreamed = flushed
				}
			}
		}
		l.mu.Unlock()
		if flushed != "" {
			l.invokeVoiceDeltaSink(fn, flushed)
		}
	}
}

// voiceDeltaSentenceIndex returns the byte index of the first sentence
// terminator ('.', '!', '?', '\n') in the buffered text, or -1 when no
// complete sentence is buffered yet. The set matches the voice.StreamSink
// drain terminator set exactly (voice/stream.go sentenceTerminatorIndex).
func (l *AgentLoop) voiceDeltaSentenceIndex() int {
	text := l.voiceDeltaBuf.String()
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '.', '!', '?', '\n':
			return i
		}
	}
	return -1
}

// voiceDeltaRetractStreamed retracts everything the current generation's
// early flush delivered (the control-edge delta the daemon adapter
// consumes) and resets the flush ledger so a fresh attempt can early-flush
// again. No-op when nothing streamed.
func (l *AgentLoop) voiceDeltaRetractStreamed() {
	if l == nil {
		return
	}
	l.mu.Lock()
	if l.voiceDeltaStreamed == "" {
		l.mu.Unlock()
		return
	}
	streamed := l.voiceDeltaStreamed
	l.voiceDeltaBuf.Reset()
	l.voiceDeltaStreamed = ""
	l.voiceDeltaFlushed = false
	l.mu.Unlock()
	l.mu.RLock()
	fn := l.voiceDeltaSink
	l.mu.RUnlock()
	l.invokeVoiceDeltaSink(fn, voiceDeltaRetractPrefix(streamed))
}

// SetReasoningOverride installs a per-turn reasoning directive (highest
// precedence in the §10.1 chain). Nil-guarded and thread-safe.
func (l *AgentLoop) SetReasoningOverride(rc *llm.ReasoningConfig) {
	if l == nil || rc == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reasoningOverride = rc
}

// ClearReasoningOverride removes any per-turn reasoning override. Called
// after the turn completes so the next turn is unaffected. Thread-safe.
func (l *AgentLoop) ClearReasoningOverride() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reasoningOverride = nil
}

// SetReasoningForNextTurn records a dispatcher-suggested effort tier
// (e.g. "xhigh" for IntentPlan). Applied on the next reasoning cycle
// subject to the agent's min/max bounds when AllowSelfModulation is true.
// No-op when AllowSelfModulation is false. Nil-guarded and thread-safe.
func (l *AgentLoop) SetReasoningForNextTurn(effort string) {
	if l == nil || effort == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.agentReasoning != nil && !l.agentReasoning.AllowSelfModulation {
		return
	}
	clamped := effort
	if l.agentReasoning != nil {
		if l.agentReasoning.MinEffort != "" && reasoningEffortLess(clamped, l.agentReasoning.MinEffort) {
			clamped = l.agentReasoning.MinEffort
		}
		if l.agentReasoning.MaxEffort != "" && reasoningEffortLess(l.agentReasoning.MaxEffort, clamped) {
			clamped = l.agentReasoning.MaxEffort
		}
	}
	l.reasoningForNextTurn = clamped
}

// CurrentReasoningEffort returns the effective reasoning effort tier for
// the next turn, walking the precedence chain: per-turn override →
// dispatcher-suggested next-turn effort → agent-configured default.
// Returns ReasoningMedium when no agent config is set.
func (l *AgentLoop) CurrentReasoningEffort() string {
	if l == nil {
		return llm.ReasoningMedium
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.reasoningOverride != nil && l.reasoningOverride.Effort != "" {
		return l.reasoningOverride.Effort
	}
	if l.reasoningForNextTurn != "" {
		return l.reasoningForNextTurn
	}
	if l.agentReasoning != nil && l.agentReasoning.Effort != "" {
		return l.agentReasoning.Effort
	}
	return llm.ReasoningMedium
}

// reasoningEffortRank maps effort tier names to an ordinal for clamp
// comparisons. Unknown tiers sort highest.
var reasoningEffortRank = map[string]int{
	"none":   0,
	"low":    1,
	"medium": 2,
	"high":   3,
	"xhigh":  4,
	"max":    5,
}

// reasoningEffortLess returns true if a ranks strictly below b.
func reasoningEffortLess(a, b string) bool {
	ra, oka := reasoningEffortRank[a]
	rb, okb := reasoningEffortRank[b]
	if !oka {
		ra = 99
	}
	if !okb {
		rb = 99
	}
	return ra < rb
}

// WithTaskCollector sets the task collector for metrics recording.
func WithTaskCollector(tc *metrics.TaskCollector) LoopOption {
	return func(l *AgentLoop) {
		if tc != nil {
			l.taskCollector = tc
		}
	}
}

// SetTaskCollector sets the task collector after agent loop creation.
// This is used when the task collector depends on a metrics store
// created after the agent loop (e.g. in daemon wiring).
func (l *AgentLoop) SetTaskCollector(tc *metrics.TaskCollector) {
	if tc != nil {
		l.taskCollector = tc
	}
}

// WithResponseAnalyzer sets the response analyzer for quality metrics.
func WithResponseAnalyzer(ra *metrics.ResponseAnalyzer) LoopOption {
	return func(l *AgentLoop) {
		if ra != nil {
			l.responseAnalyzer = ra
		}
	}
}

// SetResponseAnalyzer sets the response analyzer after agent loop creation.
// This is used when the metrics store (from which the analyzer is created)
// is created after the agent loop.
func (l *AgentLoop) SetResponseAnalyzer(ra *metrics.ResponseAnalyzer) {
	if ra != nil {
		l.responseAnalyzer = ra
	}
}

// SetRetryMetrics sets the retry metrics collector after agent loop creation.
// It also propagates the collector to the executor if one is already attached.
// Nil-guarded per CLAUDE.md setter convention.
func (l *AgentLoop) SetRetryMetrics(m *RetryMetrics) {
	if m == nil {
		return
	}
	l.retryMetrics = m
	if l.executor != nil {
		l.executor.SetRetryMetrics(m)
	}
}

// RetryMetricsSnapshot returns a point-in-time copy of retry metrics.
// Returns an empty snapshot if no collector is wired.
func (l *AgentLoop) RetryMetricsSnapshot() RetryMetricsSnapshot {
	if l.retryMetrics == nil {
		return RetryMetricsSnapshot{}
	}
	return l.retryMetrics.Snapshot()
}

// WithCompressionPipeline sets the compression pipeline for prompt compression.
// This enables CCR-based compression of tool results and messages.
func WithCompressionPipeline(pipeline *compress.Pipeline) LoopOption {
	return func(l *AgentLoop) {
		if pipeline != nil {
			l.compressionPipeline = pipeline
		}
	}
}

// WithAgentReasoning wires per-agent reasoning config from AGENT.md
// frontmatter into the loop (spec §4.4 middle layer).
func WithAgentReasoning(rc *llm.AgentReasoningConfig) LoopOption {
	return func(l *AgentLoop) {
		if rc != nil {
			l.agentReasoning = rc
		}
	}
}

// WithUploadStore sets the upload store for resolving image file references.
func WithUploadStore(store llm.UploadStore) LoopOption {
	return func(l *AgentLoop) {
		if store != nil {
			l.uploadStore = store
		}
	}
}

// WithFileWatcher sets the file watcher hook for filesystem-level hooks.
func WithFileWatcher(fw *FileWatcherHook) LoopOption {
	return func(l *AgentLoop) {
		if fw != nil {
			l.fileWatcher = fw
		}
	}
}

// WithSessionRefresher sets the session refresher for periodic title updates.
func WithSessionRefresher(r *session.SessionRefresher) LoopOption {
	return func(l *AgentLoop) {
		if r != nil {
			l.sessionRefresher = r
		}
	}
}

// WithContextInjectorFunc sets the context injector for system prompt enrichment.
func WithContextInjectorFunc(injector *ContextInjector) LoopOption {
	return func(l *AgentLoop) {
		if injector != nil {
			l.contextInjector = injector
		}
	}
}

// WithHTTPHooks sets the hook batch executor for outbound HTTP notifications.
func WithHTTPHooks(executor *HookBatchExecutor) LoopOption {
	return func(l *AgentLoop) {
		if executor != nil {
			l.httpHooks = executor
		}
	}
}

// SetCompressionPipeline sets the compression pipeline after agent loop creation.
// This is used when the compression pipeline depends on components created
// after the agent loop (e.g. in daemon wiring).
func (l *AgentLoop) SetCompressionPipeline(pipeline *compress.Pipeline) {
	if pipeline != nil {
		l.compressionPipeline = pipeline
		l.config.ProactiveCompression = true
	}
}

// CompressionPipeline returns the compression pipeline, or nil if not set.
func (l *AgentLoop) CompressionPipeline() *compress.Pipeline {
	if l == nil {
		return nil
	}
	return l.compressionPipeline
}

// NewAgentLoop creates a new agent loop with explicit session context.
// sessionID identifies the session this loop belongs to.
// workingDir is the project directory for agent execution. May be empty at
// construction for two-phase initialization (registry creates loops with
// empty workingDir, then calls SetWorkingDir when the session binds to a
// project); callers that know the directory up-front should pass it.
func NewAgentLoop(sessionID string, workingDir string, opts ...LoopOption) *AgentLoop {
	if sessionID == "" {
		slog.Error("NewAgentLoop: sessionID required")
		return nil
	}
	loop := &AgentLoop{
		sessionID:       sessionID,
		workingDir:      workingDir,
		config:          DefaultAgentConfig(),
		detectionConfig: DefaultDetectionConfig(),
		conversations:   NewConversationStore(100),
		logger:          slog.Default(),
		// Leaf 11: loops are session-attached (bubble path) unless a
		// detached runner opts out via WithSessionAttached(false).
		sessionAttached: true,
	}

	for _, opt := range opts {
		opt(loop)
	}

	// Apply the effective tool-schema mode to the attached registry
	// (loop-economics leaf 02). Covers registries supplied through option
	// functions that ran before WithResolver / SetSchemaModeConfig.
	loop.applySchemaModeWithLock()

	// Arm the refusal escalation event publisher (gh #231, bughunt B-02
	// root fix). Runs AFTER the full option slice on EVERY construction
	// path — NewAgentLoop itself, ConfigSnapshot clones (manager
	// GetOrCreateWired, handler, dispatcher, voice GetOrCreateWired, daemon
	// components), and registry createLoop all funnel through here — so
	// option order (WithResolver before WithMessageBus on the snapshot)
	// can no longer dead the seam. Only-arm-when-nil keeps explicit
	// test/daemon setters authoritative; no bus leaves it nil (nil-safe).
	loop.armRefusalEventPublisher()

	// Initialize state machine
	if loop.logger == nil {
		loop.logger = slog.Default()
	}
	loop.stateMachine = NewAgentStateMachine(loop.logger)

	// Publish state transitions to the message bus (Phase 3.3 of agent state
	// machine formalization plan). Listener is registered after the bus field
	// is wired (via WithMessageBus option applied above).
	if loop.bus != nil {
		busRef := loop.bus
		loop.stateMachine.OnTransition(func(t StateTransition) {
			msg, err := models.NewBusMessage(models.MessageTypeEvent, loop.agentID, t)
			if err != nil {
				loop.logger.Debug("state-change bus marshal failed",
					"error", err, "to", t.To)
				return
			}
			msg.Topic = bus.EventAgentStateChanged
			busRef.Publish(bus.EventAgentStateChanged, msg)
		})
	}

	// Wire quota tracker to publish events to the bus.
	if loop.quotaTracker != nil && loop.bus != nil {
		busRef := loop.bus
		loop.quotaTracker.SetPublisher(func(topic string, msg any) {
			if qe, ok := msg.(*QuotaEvent); ok {
				if m, err := models.NewBusMessage(models.MessageTypeEvent, loop.agentID, qe); err == nil {
					m.Topic = "agent.quota_wait"
					busRef.Publish("agent.quota_wait", m)
				}
			}
		})
	}

	// Wire quota tracker to drive the agent state machine. Tracker
	// transitions (quota_wait on episode entry, blocked on 24h escalation,
	// idle on quota_cleared) flow through SafeTransition so an invalid
	// transition (e.g. a racing terminal state) is logged, never panics.
	// Guarded against a nil stateMachine — although NewAgentLoop always
	// initializes one, per-session clone paths may not have run this yet.
	if loop.quotaTracker != nil {
		loop.quotaTracker.SetStateSetter(func(agentID string, state AgentState, reason string) {
			if loop.stateMachine == nil {
				return
			}
			loop.stateMachine.SafeTransition(state, reason, map[string]any{
				"agent_id": agentID,
				"source":   "quota_tracker",
			})
		})
	}

	// Initialize detectors
	loop.cycleDetector = newCycleDetector(loop.detectionConfig, loop.logger)
	loop.convergenceDetector = newConvergenceDetector(loop.detectionConfig, loop.logger)

	// Initialize loop guards (leaf 07). Zero-value config normalizes to
	// ship-on defaults.
	loop.guards = loop.config.Guards.Normalized()
	// Repeat-error breaker budget (agent.guards.repeat_error_limit): the
	// normalized guards value is the source of truth (config loads raw
	// <=0 values and Normalized falls them back to the default 3). An
	// explicit non-zero WithRepeatErrorBudget option (daemon wiring /
	// tests) outranks it.
	if loop.repeatErrorBudget == 0 {
		loop.repeatErrorBudget = loop.guards.RepeatErrorLimit
	}
	loop.noProgress = NewNoProgressLadder()
	loop.searchRollbk = NewSearchRollback(loop.guards.RollbackWindow)
	loop.reasonWatch = NewReasoningWatchdog()

	// Create executor if we have a registry
	if loop.registry != nil {
		executorOpts := []ExecutorOption{
			WithExecutorLogger(loop.logger),
		}
		if loop.agentID != "" {
			executorOpts = append(executorOpts, WithExecutorAgentID(loop.agentID))
		}
		if loop.cache != nil {
			executorOpts = append(executorOpts, WithExecutorCache(loop.cache))
			loop.logger.Debug("Wired result cache to executor")
		}
		// Claim-vs-evidence validation (e2e run 7 rkl3Th): the executor's
		// tool.execution.complete events are the channel that carries
		// TOOL-issued Evidence (paths, hashes, exit codes) to the daemon's
		// step validation gate. WithExecutorBus existed but was applied
		// nowhere, so the executor's bus stayed nil and no evidence event
		// ever shipped — the gate starved. Wire the loop's bus into the
		// executor so evidence flows whenever the loop itself has one.
		if loop.bus != nil {
			executorOpts = append(executorOpts, WithExecutorBus(loop.bus))
		}
		loop.executor = NewExecutor(
			loop.registry,
			loop.security,
			executorOpts...,
		)
		// MaxTokensPerTurn constitution gate (enforcement.go reads
		// details["turn_tokens"]): the executor asks the loop for the
		// accumulated turn total so every tool call in this turn is
		// checked against the cap. LastTurnTokens is the same sum the
		// routing-funnel C3 lane reports; it resets each turn.
		loop.executor.SetTurnTokensProvider(loop.LastTurnTokens)
		// Loop-carried group resolution (agent-groups leaf 04 T1): the
		// executor's call-time gate consults the same record the loop
		// carries (applied AFTER options ran, so WithGroupResolution on
		// the loop wins over any executor-side default).
		if res := loop.groupResolution; res != nil {
			loop.executor.SetGroupResolution(res)
		}
	}

	// Build prompt builder from config
	loop.promptBuilder = NewPromptBuilderFromConfig(PromptConfig{
		Constitution: loop.config.Constitution,
		Restrictions: loop.config.Restrictions,
		Purpose:      loop.config.Purpose,
		Personality:  loop.effectivePersonality(),
	})

	// Initialize verification tracker when verification is enabled for this
	// agent (Tree 01 Leaf 03). The tracker counts file-modifying tool calls
	// and triggers adversarial verification at the configured threshold.
	// The threshold defaults to 3 (matching daemon AutoTriggerThreshold).
	if loop.spec != nil && loop.spec.Verification.Enabled && loop.spec.Verification.AutoTrigger {
		loop.verificationTracker = NewVerificationTracker(3)
		// Register the auto-trigger hook if a hook registry is available.
		if loop.hookRegistry != nil {
			trigger := NewVerificationAutoTrigger(loop.verificationTracker, loop.spec.Verification)
			trigger.SetSpawner(loop) // AgentLoop implements VerifierSpawner
			// Leaf 04: escalation seams — resolver, persistent override applier
			// (R1: full max_fix_loops budget), fresh-turn clear, and bus
			// observability (agent.model_escalated → agent_progress).
			trigger.SetAgentSpec(loop.spec)
			if loop.resolver != nil {
				trigger.SetResolver(loop.resolver)
			}
			trigger.SetOverrideApplier(loop.SetPersistentModelOverride)
			trigger.SetClearOverride(loop.ClearModelOverride)
			if loop.bus != nil {
				bus := loop.bus
				trigger.SetEventPublisher(func(topic string, payload map[string]any) {
					if msg, err := models.NewBusMessage(models.MessageTypeEvent, "agent", payload); err == nil {
						bus.Publish(topic, msg)
					}
				})
			}
			trigger.SetAgentIDSource(func() string { return loop.agentID })
			// L6: adversarial verdicts publish to the collector lane via
			// the registry-propagated ReviewManager seam (nil = stays
			// non-emitting). Task id comes from the loop's mutex-guarded
			// current task.
			if loop.reviewVerdicts != nil {
				trigger.SetReviewVerdictEmitter(loop.reviewVerdicts)
				trigger.SetTaskIDSource(func() string {
					loop.mu.RLock()
					defer loop.mu.RUnlock()
					return loop.currentTaskID
				})
			}
			loop.hookRegistry.RegisterPrepareNextTurn("verification_auto_trigger", HookPriorityNormal, trigger)
		}
	}

	// Roster quality gate (leaf 04-coder-gates): built from the AGENT.md
	// `gate:` block converted onto the spec. Nil spec / nil Gate = no gate.
	// Independent of verification and of employees.defaults.gate.enabled.
	if loop.spec != nil && loop.spec.Gate != nil {
		loop.rosterGate = NewRosterGate(*loop.spec.Gate)
	}

	// Tool-retry circuit breaker (harness-eval leaf 05): vetoes re-invoking
	// a tool call that has failed identically five consecutive times.
	// Unconditional: the breaker is inert until Observe sees a failure.
	loop.toolBreaker = NewToolRetryBreaker()

	// Repeat-identical-error breaker (tool-boundary-hardening leaf 02):
	// constructed ONCE per loop instance — its memory is per logical work
	// scope (this loop), not per turn, so it survives the
	// abort→escalation→replan cycle that re-enters this same instance
	// (see repeatErrorBreaker struct comment). Never reset by
	// resetTurnGuards.
	loop.repeatErr = newRepeatErrorBreakerWithBudget(loop.repeatErrorBudget)

	// Wrap LLM with ContextFirewall for context budget enforcement
	if loop.llm != nil {
		var modelConfig *llm.ModelConfig
		var model *llm.ModelConfig

		// Try to get model config from llmClient if available
		if loop.llmClient != nil {
			modelConfig = loop.llmClient.Config()
		}

		// If we have a model config, use it; otherwise use a default
		if modelConfig != nil {
			model = modelConfig
		} else {
			// Default model config for firewall
			model = &llm.ModelConfig{
				ContextLimit: 32768, // Default context window
			}
		}

		// Create tokenizer for the model
		tokenizer := llm.NewTokenizerForModel(model.ModelID)

		// Create ContextFirewall with default enabled config
		firewall := llm.NewContextFirewall(
			loop.llm,
			model,
			loop.contextFirewallConfig(),
			nil, // summaryModel - uses inner by default
			loop.logger,
			tokenizer,
		)
		// Wire compactor if compaction is enabled in config.
		if loop.config.Compaction.Enabled {
			compactorCfg := llm.CompactorConfig{
				ReserveTokens:     loop.config.Compaction.ReserveTokens,
				KeepRecentTokens:  loop.config.Compaction.KeepRecentTokens,
				MaxResponseTokens: loop.config.Compaction.MaxResponseTokens,
				SummaryFormat:     loop.config.Compaction.SummaryFormat,
				TrackFileOps:      loop.config.Compaction.TrackFileOps,
				TimeoutSeconds:    loop.config.Compaction.TimeoutSeconds,
				SpillEnabled:      loop.config.Compaction.SpillEnabled,
			}
			var compactorModel llm.Chatter
			if loop.llm != nil {
				compactorModel = loop.llm
			}
			if compactorModel != nil {
				compactor := llm.NewContextCompactor(compactorCfg, compactorModel, tokenizer, loop.logger)
				compactor.SetSpillSessionID(loop.currentSessionID)
				firewall.SetCompactor(compactor, loop.config.Compaction.TriggerRatio)
				loop.logger.Info("context compaction enabled",
					"summary_format", loop.config.Compaction.SummaryFormat,
					"trigger_ratio", loop.config.Compaction.TriggerRatio,
				)
			}
		}

		loop.llm = firewall
		loop.contextFirewall = firewall
		loop.logger.Debug("ContextFirewall enabled for agent loop")

		// Progressive lane (context-engineering 04-03, C6): construct the
		// background summarizer when [compaction.progressive].enabled and
		// arm the firewall demotion (the utilization-driven inline Compact
		// trigger is owned by the lane from here). Opt-in: flag off leaves
		// nothing constructed and the firewall trigger byte-identical.
		if loop.config.Compaction.Progressive.Enabled && loop.llmClient != nil && loop.sessionStore != nil {
			if segStore, ok := any(loop.sessionStore).(interface {
				GetMessageIDRange(sessionID string, fromID, toID int64) ([]llm.SegmentMessage, error)
			}); ok {
				// Normalize zero numeric fields through the C6 shipped
				// defaults (an enabled-but-unconfigured block still
				// behaves sanely; explicit config values win).
				progCfg := loop.config.Compaction.Progressive
				def := llm.DefaultProgressiveConfig()
				if progCfg.TauSoft <= 0 {
					progCfg.TauSoft = def.TauSoft
				}
				if progCfg.TauHard <= 0 {
					progCfg.TauHard = def.TauHard
				}
				if progCfg.SummaryCapTokens <= 0 {
					progCfg.SummaryCapTokens = def.SummaryCapTokens
				}
				if progCfg.TailBudgetTokens <= 0 {
					progCfg.TailBudgetTokens = def.TailBudgetTokens
				}
				if progCfg.PrefixSoftCapTokens <= 0 {
					progCfg.PrefixSoftCapTokens = def.PrefixSoftCapTokens
				}
				if progCfg.MaxInflight <= 0 {
					progCfg.MaxInflight = def.MaxInflight
				}
				loop.progressiveCompactor = llm.NewProgressiveCompactor(
					progCfg,
					progressiveStoreAdapter{store: segStore},
					loop.llm,
					loop.logger,
				)
				if loop.progressiveCompactor != nil {
					firewall.SetProgressiveActive(true)
					loop.logger.Info("progressive compaction lane enabled",
						"tau_soft", loop.config.Compaction.Progressive.TauSoft,
						"tau_hard", loop.config.Compaction.Progressive.TauHard,
						"prefix_soft_cap_tokens", loop.config.Compaction.Progressive.PrefixSoftCapTokens,
					)
				}
			}
		}
	}

	// Multi-turn budget tracker is OPT-IN, like the hierarchical budget: it
	// stays nil here and is created by SetBudgetConfig when
	// llm.budget.enabled is true and a positive total is configured.
	//
	// It used to be constructed unconditionally with a hardcoded 100000 total
	// / 30000 per turn / 10 turns, so every loop entered its warning zone,
	// suppressed tools and pushed a wrap-up instruction whatever the config
	// said. Budgets are off by default, so this default is gone. Both readers
	// nil-check (see reasoningCycle and the usage recorder).

	// Initialize retry metrics collector and wire to executor.
	loop.retryMetrics = NewRetryMetrics()
	if loop.executor != nil {
		loop.executor.SetRetryMetrics(loop.retryMetrics)
	}

	// Hierarchical budget tracker is OPT-IN: budgetHierarchy stays nil here and
	// is only constructed by SetBudgetConfig, which the daemon calls when
	// agent.budget.enabled is true and a positive total is configured.
	//
	// It used to be constructed unconditionally with a hardcoded 100000 task
	// budget and a 90000 phase budget, so every loop (including registry-created
	// specialists) had an enforcing budget no matter what the config said - a
	// fresh install was budget-limited by default. The nil case is safe:
	// every reader nil-checks (see RecordUsage, BudgetStatus, AdvancePhase).

	return loop
}

// SetPrefetchCallback sets the callback for prefetching memory context.
// This is used to wire the memory manager's QueuePrefetch method after construction.
func (l *AgentLoop) SetPrefetchCallback(callback func(query string, maxItems int)) {
	if callback == nil {
		return
	}
	l.mu.Lock()
	l.prefetchCallback = callback
	l.mu.Unlock()
}

// SetContextInjector wires the ContextInjector that enriches the system
// prompt with standing user instructions and learned patterns. Nil-safe
// per CLAUDE.md setter convention. When non-nil, BuildSystemPrompt is
// invoked from the system-prompt builders to append an "# Active Context"
// section after the existing content.
func (l *AgentLoop) SetContextInjector(injector *ContextInjector) {
	if injector == nil {
		return
	}
	l.mu.Lock()
	l.contextInjector = injector
	l.mu.Unlock()
}

// ContextInjector returns the wired context injector, or nil if not set.
func (l *AgentLoop) ContextInjector() *ContextInjector {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.contextInjector
}

// SetHTTPHooks registers a HookBatchExecutor for outbound HTTP
// notifications. Nil-safe per CLAUDE.md setter convention. When non-nil,
// the executor's ExecuteAll is invoked for lifecycle events (turn complete,
// session start/end, errors).
func (l *AgentLoop) SetHTTPHooks(executor *HookBatchExecutor) {
	if executor == nil {
		return
	}
	l.mu.Lock()
	l.httpHooks = executor
	l.mu.Unlock()
}

// FireHTTPHooks is an exported helper that agent code calls to signal HTTP
// hook events. It builds a HookPayload from the provided data and fires all
// registered hooks in parallel, respecting context lifetime.
func (l *AgentLoop) FireHTTPHooks(ctx context.Context, event string, data map[string]any) {
	l.mu.RLock()
	executor := l.httpHooks
	agentID := l.agentID
	currentSession := l.currentSessionID
	l.mu.RUnlock()

	if executor == nil {
		return
	}

	payload := NewHookPayload(event, agentID, currentSession, data)
	executor.ExecuteAll(ctx, payload)
}

// SetContextFirewallConfig wires context firewall settings from the user-facing
// config schema into the agent loop config.
func (l *AgentLoop) SetContextFirewallConfig(fw config.LLMContextFirewallConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.config.ProactiveCompression = fw.ProactiveCompression
	l.config.ModelContextLimit = fw.ModelContextLimit
	l.config.HierarchicalSummarization = fw.HierarchicalSummarization
	l.config.MaxSummaryLevel = fw.MaxSummaryLevel
	l.config.SummaryLevelThreshold = fw.SummaryLevelThreshold
	l.config.OverflowStrategy = fw.OverflowStrategy
}

// contextFirewallConfig assembles the llm.ContextFirewallConfig the loop
// bakes into its ContextFirewall at construction. Extracted from the
// NewAgentLoop firewall block so tests can pin the decision-compaction
// lane wiring (DecisionCompaction + DecisionClient over the loop's
// resolver) without constructing a full firewall.
func (l *AgentLoop) contextFirewallConfig() llm.ContextFirewallConfig {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return llm.ContextFirewallConfig{
		Enabled:                   true,
		SummarizeHistory:          true,
		ChunkLargeInputs:          true,
		IterationBudgetRatio:      0.30,
		ConversationBudgetRatio:   0.50,
		ProactiveCompression:      l.config.ProactiveCompression,
		ModelContextLimit:         l.config.ModelContextLimit,
		HierarchicalSummarization: l.config.HierarchicalSummarization,
		MaxSummaryLevel:           l.config.MaxSummaryLevel,
		SummaryLevelThreshold:     l.config.SummaryLevelThreshold,
		OverflowStrategy:          l.config.OverflowStrategy,
		DecisionCompaction:        l.config.Compaction.DecisionEnabled,
		DecisionKeepBar:           l.config.Compaction.DecisionKeepBar,
		DecisionClient:            llm.NewDecisionClient(l.resolver, l.logger),
	}
}

// WithCompactionConfig wires the user-facing compaction config block into
// the loop's AgentConfig BEFORE construction completes, so the
// ContextFirewall baked inside NewAgentLoop sees DecisionEnabled and the
// resolver-derived DecisionClient (decision-compaction lane). The
// post-construction SetCompactionConfig setter runs too late for the
// firewall — the summarizer selection is baked at construction — so
// production wiring must pass this option (daemon template agentOpts and
// the agent registry both do).
func WithCompactionConfig(cfg config.CompactionConfig) LoopOption {
	return func(l *AgentLoop) {
		l.config.Compaction = CompactionAgentConfig{
			Enabled:           cfg.Enabled,
			ReserveTokens:     cfg.ReserveTokens,
			KeepRecentTokens:  cfg.KeepRecentTokens,
			MaxResponseTokens: cfg.MaxResponseTokens,
			SummaryFormat:     cfg.SummaryFormat,
			TrackFileOps:      cfg.TrackFileOps,
			TimeoutSeconds:    cfg.TimeoutSeconds,
			TriggerRatio:      cfg.TriggerRatio,
			SpillEnabled:      cfg.SpillEnabled,
			DecisionEnabled:   cfg.DecisionEnabled,
			DecisionKeepBar:   cfg.DecisionKeepBar,
			Progressive: llm.ProgressiveConfig{
				Enabled:             cfg.Progressive.Enabled,
				TauSoft:             cfg.Progressive.TauSoft,
				TauHard:             cfg.Progressive.TauHard,
				SummaryCapTokens:    cfg.Progressive.SummaryCapTokens,
				TailBudgetTokens:    cfg.Progressive.TailBudgetTokens,
				PrefixSoftCapTokens: cfg.Progressive.PrefixSoftCapTokens,
				MaxInflight:         cfg.Progressive.MaxInflight,
			},
		}
	}
}

// SetAppendOnlyPromptConfig wires the append-only turn prompt settings from
// the user-facing config schema into the agent loop config (contract C3,
// plan 20261202-context-engineering leaf 02). No-op keeps the legacy render
// path; the daemon calls this alongside SetCompactionConfig and per-session
// clones inherit the setting through WithAgentConfig in ConfigSnapshot.
func (l *AgentLoop) SetAppendOnlyPromptConfig(cfg config.AppendOnlyPromptConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.config.AppendOnlyPrompt = AppendOnlyPromptAgentConfig{
		Enabled:          cfg.Enabled,
		OverflowFallback: cfg.OverflowFallback,
	}
}

// WithAppendOnlyPromptConfig wires the append-only turn prompt config block
// into the loop's AgentConfig (contract C3, leaf 02). Plain config copy —
// the feature reads l.config.AppendOnlyPrompt per turn, so construction-time
// vs post-construction wiring are equivalent (unlike the firewall-baked
// compaction lane). Daemon template wiring uses this option; clones inherit
// through WithAgentConfig in ConfigSnapshot.
func WithAppendOnlyPromptConfig(cfg config.AppendOnlyPromptConfig) LoopOption {
	return func(l *AgentLoop) {
		l.config.AppendOnlyPrompt = AppendOnlyPromptAgentConfig{
			Enabled:          cfg.Enabled,
			OverflowFallback: cfg.OverflowFallback,
		}
	}
}

// SetToolDigestConfig wires the [agent.tool_digest] digest-at-entry settings
// (plan 20261202-context-engineering leaf 03-03) into the loop config.
// Mirrors SetAppendOnlyPromptConfig: plain config copy, read per turn; zero
// values (Enabled false) keep the legacy truncation path byte-identical.
// Per-session clones inherit through WithAgentConfig in ConfigSnapshot.
func (l *AgentLoop) SetToolDigestConfig(cfg config.ToolDigestConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.config.ToolDigest = ToolDigestAgentConfig{
		Enabled:          cfg.Enabled,
		ThresholdTokens:  cfg.ThresholdTokens,
		VerbatimMaxChars: cfg.VerbatimMaxChars,
	}
}

// SetToolDigestService attaches the SpillService the digest entry hook spills
// originals to (leaf 03-03). Mirrors the Set* family: nil-guarded, safe to
// call any time; a nil service disables the spill lane (the digest hook then
// stays inert even when config enables it — no digest without a recall
// affordance, Manus rule).
func (l *AgentLoop) SetToolDigestService(svc *llm.SpillService) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.toolDigestSpill = svc
}

// WithToolDigestConfig wires the [agent.tool_digest] config block into the
// loop's AgentConfig (leaf 03-03), mirroring WithAppendOnlyPromptConfig.
func WithToolDigestConfig(cfg config.ToolDigestConfig) LoopOption {
	return func(l *AgentLoop) {
		l.config.ToolDigest = ToolDigestAgentConfig{
			Enabled:          cfg.Enabled,
			ThresholdTokens:  cfg.ThresholdTokens,
			VerbatimMaxChars: cfg.VerbatimMaxChars,
		}
	}
}

// SetPromptMaskingConfig wires the [agent.prompt_masking] break-even
// masking settings (plan 20261202-context-engineering contract C4, leaf
// 03-02) into the loop config. Mirrors SetToolDigestConfig: plain config
// copy, read per turn; zero values (Enabled false) keep the masking pass
// inert — Decide is never called and the resend view stays byte-identical.
// Per-session clones inherit through WithAgentConfig in ConfigSnapshot.
func (l *AgentLoop) SetPromptMaskingConfig(cfg config.PromptMaskingConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.config.PromptMasking = PromptMaskingAgentConfig{
		Enabled:               cfg.Enabled,
		KeepRecent:            cfg.KeepRecent,
		CadenceMultiplier:     cfg.CadenceMultiplier,
		CachePriceRatio:       cfg.CachePriceRatio,
		BreakEven:             cfg.BreakEven,
		MinSavingsFloorTokens: cfg.MinSavingsFloorTokens,
		StaticRemainingCalls:  cfg.StaticRemainingCalls,
	}
}

// WithPromptMaskingConfig wires the [agent.prompt_masking] config block
// into the loop's AgentConfig (leaf 03-02), mirroring WithToolDigestConfig.
func WithPromptMaskingConfig(cfg config.PromptMaskingConfig) LoopOption {
	return func(l *AgentLoop) {
		l.config.PromptMasking = PromptMaskingAgentConfig{
			Enabled:               cfg.Enabled,
			KeepRecent:            cfg.KeepRecent,
			CadenceMultiplier:     cfg.CadenceMultiplier,
			CachePriceRatio:       cfg.CachePriceRatio,
			BreakEven:             cfg.BreakEven,
			MinSavingsFloorTokens: cfg.MinSavingsFloorTokens,
			StaticRemainingCalls:  cfg.StaticRemainingCalls,
		}
	}
}

// SetCompactionConfig wires compaction settings from the user-facing config
// schema into the agent loop config. This bridges the top-level `compaction`
// config block to the agent loop so the ContextCompactor actually gets
// created during firewall construction.
func (l *AgentLoop) SetCompactionConfig(cfg config.CompactionConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.config.Compaction = CompactionAgentConfig{
		Enabled:           cfg.Enabled,
		ReserveTokens:     cfg.ReserveTokens,
		KeepRecentTokens:  cfg.KeepRecentTokens,
		MaxResponseTokens: cfg.MaxResponseTokens,
		SummaryFormat:     cfg.SummaryFormat,
		TrackFileOps:      cfg.TrackFileOps,
		TimeoutSeconds:    cfg.TimeoutSeconds,
		TriggerRatio:      cfg.TriggerRatio,
		SpillEnabled:      cfg.SpillEnabled,
		DecisionEnabled:   cfg.DecisionEnabled,
		DecisionKeepBar:   cfg.DecisionKeepBar,
		Progressive: llm.ProgressiveConfig{
			Enabled:             cfg.Progressive.Enabled,
			TauSoft:             cfg.Progressive.TauSoft,
			TauHard:             cfg.Progressive.TauHard,
			SummaryCapTokens:    cfg.Progressive.SummaryCapTokens,
			TailBudgetTokens:    cfg.Progressive.TailBudgetTokens,
			PrefixSoftCapTokens: cfg.Progressive.PrefixSoftCapTokens,
			MaxInflight:         cfg.Progressive.MaxInflight,
		},
	}
}

// FirewallStats returns a map snapshot of the context firewall counters.
// Returns nil if the context firewall is not enabled on this agent loop.
func (l *AgentLoop) FirewallStats() map[string]any {
	if l.contextFirewall == nil {
		return nil
	}
	stats := l.contextFirewall.Stats()
	return map[string]any{
		"summarization_failures":        stats.SummarizationFailures,
		"dropped_messages":              stats.DroppedMessages,
		"drop_events":                   stats.DropEvents,
		"compression_warning_events":    stats.CompressionWarningEvents,
		"compression_summarize_events":  stats.CompressionSummarizeEvents,
		"compression_aggressive_events": stats.CompressionAggressiveEvents,
		"compression_hard_limit_events": stats.CompressionHardLimitEvents,
		"compression_tokens_saved":      stats.CompressionTokensSaved,
		"avg_quality_score":             stats.AvgQualityScore,
		"total_compressions":            stats.TotalCompressions,
	}
}

// throttleParkNotice is the user-facing copy for a throttle-parked turn
// (01-safety/05, gate T8): a park must never surface as an empty success.
// It names the cause (provider rate limiting) and the next action
// (automatic resume; resend if the reply never arrives).
const throttleParkNotice = "Your message is queued: the model provider is rate-limiting requests. " +
	"It will run automatically when the throttle clears -- no action is needed. " +
	"If the reply never arrives, resend your message."

// RunOnce processes a single user turn through the full reasoning loop.
// This is a convenience wrapper for callers that have no multimodal parts.
func (l *AgentLoop) RunOnce(ctx context.Context, userMessage, conversationID string) (response string, err error) {
	response, err = l.RunOnceWithParts(ctx, userMessage, nil, conversationID)
	if errors.Is(err, ErrTurnParked) {
		// H1 sentinel contract (daemon AgentJobProcessor + machine
		// consumers): step-job/autonomous turns detect a park via the
		// ("", nil) shape plus the loop's StateQuotaWait predicate --
		// keep that boundary byte-identical for them.
		if tools.AutonomousFromContext(ctx) {
			return "", nil
		}
		// Gate T8 (01-safety/05): a CHAT turn must surface the park as a
		// distinct actionable notice, never an empty success. The chat
		// handler maps the exact notice to a parked terminal.
		//
		// Injected-clock exception (tree 03 leaf 02 pin
		// TestAgentLoop_ThrottleBackoffParksTurn): a loop driven on an
		// INJECTED clock is a scheduler/harness lane that owns park
		// detection itself (state predicate + parker schedule asserts)
		// -- the ("", nil) sentinel stays for it. Chat lanes run on the
		// wall clock and never inject one.
		l.mu.RLock()
		injectedClock := l.nowFunc != nil
		l.mu.RUnlock()
		if injectedClock {
			return "", nil
		}
		return throttleParkNotice, nil
	}
	return response, err
}

// stripVoiceContextStamp removes the daemon voice lane's clock-stamp
// prefix ("[Context: current date/time is ...] ", injected at the
// loopTurnRunner seam in internal/daemon/voice_employee.go) from a turn's
// prompt text. The stamp is MODEL-FACING scaffolding only — the LLM
// request message must carry it (that is the feature), but every DERIVED
// field built from the prompt (turnUserPrompt, the learning capture's
// intent, the reflection trajectory's UserInput) must receive the RAW
// spoken prompt: deliverableFileEffectRe is ^-anchored, so a stamped
// prompt never matched the file-deliverable shape and fabricated file
// claims on voice turns took the labelled branch instead of the honest
// failure (C-3, 2026-11-11 bughunt). The exact prefix shape is duplicated
// here DELIBERATELY: the two packages cannot share a constant without an
// import cycle (internal/daemon imports internal/agent), and the pin test
// in each package keeps them in lockstep. A prompt that merely CONTAINS a
// bracketed line mid-text is untouched — only the leading prefix strips.
//
// StripVoiceContextStamp is the exported pin seam for the daemon package's
// lockstep test (the daemon cannot import agent's test files); the
// unexported wrapper below is what the loop itself calls.
func StripVoiceContextStamp(prompt string) string {
	const stampPrefix = "[Context: current date/time is "
	if !strings.HasPrefix(prompt, stampPrefix) {
		return prompt
	}
	_, rest, ok := strings.Cut(prompt, "] ")
	if !ok {
		return prompt
	}
	return rest
}

// stripVoiceContextStamp is the in-package call site (RunOnceWithParts
// turn capture and the derived-field snapshots).
func stripVoiceContextStamp(prompt string) string {
	return StripVoiceContextStamp(prompt)
}

// Voice clock-stamp producer marker (C-6, 2026-11-11 bughunt): the daemon's
// voice turn runner (internal/daemon/voice_employee.go) stamps the turn
// context via WithVoiceClockStamp so RunOnceWithParts knows the turn's
// leading clock text is PRODUCER scaffolding, not user-authored content.
// Trust follows the producer's declaration, never the content shape — a
// chat-lane caller who pre-stamps their own prompt gets no seam (their
// bracketed line is escaped inside the boundary like any other user text).
type voiceClockStampCtxKey struct{}

// WithVoiceClockStamp marks a turn whose prompt carries the daemon's voice
// clock stamp as a LEADING prefix. stamp must be the exact rendered stamp
// ("[Context: current date/time is <Mon 2006-01-02 15:04 (UTC-07:00)>] ").
// The loop validates the shape (security.IsVoiceContextStampShape) before
// trusting it outside the boundary.
func WithVoiceClockStamp(ctx context.Context, stamp string) context.Context {
	return context.WithValue(ctx, voiceClockStampCtxKey{}, stamp)
}

func voiceClockStampFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	stamp, ok := ctx.Value(voiceClockStampCtxKey{}).(string)
	if !ok || !intsecurity.IsVoiceContextStampShape(stamp) {
		return "", false
	}
	return stamp, true
}

// RunOnceWithParts processes a single user turn through the full reasoning loop,
// optionally carrying multimodal content parts (e.g. image attachments).
// When parts is non-empty the underlying ChatMessage is created via
// Conversation.AddUserMessageWithParts so that provider serializers emit
// native image blocks.
func (l *AgentLoop) RunOnceWithParts(ctx context.Context, userMessage string, parts []llm.ContentPart, conversationID string) (response string, err error) {
	// In-flight turn marker (bughunt 2026-11-23 residual 5b): the scoped-loop
	// caches (ChatHandler.scopedChatLoop, Dispatcher.scopedSessionLoop) defer
	// closing a stale loop while this flag is set, so a workingDir change
	// mid-turn can never Close() a loop with a live turn on it. Parked turns
	// clear the flag on return and re-set it when the resume re-enters here —
	// a parked loop is safe to close (nothing is executing on it).
	l.isActive.Store(true)
	defer l.isActive.Store(false)
	// C5/leaf 11: compress.saved fires once at this turn's terminal boundary
	// (delta since last publish; zero delta publishes nothing).
	defer l.publishCompressSaved()
	// C2: the one-shot prefix applies only to this RunOnce, then clears,
	// even if the turn returns before the prompt is sent.
	turnPrefix := l.consumeTurnSystemPrefix()
	// C3: a turn with no provider usage must not report the previous turn.
	l.resetLastTurnTokens()

	// The reply text is stripped of leaked reasoning before it returns -
	// history-side stripping (conversation.go) keeps it out of the NEXT
	// prompt but never sanitizes the CURRENT reply, and the voice talk
	// loop speaks this text sentence-by-sentence (live defect 2026-11-09:
	// openless </think> leaks reached the caller's speaker). No-op on
	// clean text: StripThinking is trim-only there, so chat paths that
	// rely on byte-shape only see behavior change on the leaked form.
	defer func() {
		if err == nil {
			response = llm.StripThinking(response)
		}
	}()
	if l.llm == nil {
		return "", ErrNoLLMClient
	}

	// D-H3 (bughunt 2026-09-04): guard state must not persist across turns.
	// The loop object lives for the whole session, but the no-progress
	// ladder, rollback ring, reasoning watchdog, and streak-breach flag are
	// per-turn semantics — a veto-warm ladder or a mid-streak watchdog from
	// the previous turn would nudge/veto this turn's first tool calls.
	// L2: convergence hygiene is scoped to this turn's conversation so a
	// sibling step job on this loop keeps its live window.
	l.resetTurnGuards(conversationID)

	// Chain-stability phase-2 (replay-01/47): the final-text guards need
	// the turn's prompt to distinguish a file-DELIVERABLE turn (unbacked
	// side-effect claim = fabrication, honest failure) from an
	// analyze/answer turn (labelled delivery). Captured right after the
	// guard reset; cleared with the rest of the per-turn state.
	l.mu.Lock()
	l.turnUserPrompt = stripVoiceContextStamp(userMessage)
	l.setTurnPosturePrompt(userMessage)
	l.mu.Unlock()

	// AUDIT FIX H3 (bughunt 2026-09-03): a RESUMED parked turn re-enters
	// with the same conversation — which still holds the original user
	// message from the parked attempt. Unconditional AddUserMessage below
	// duplicated it (user: X → assistant: "" → user: X). The resume path
	// (loop_park.go resumeThrottledTurn / handler quota resume) marks the
	// context with WithResumedTurn; this flag suppresses ONLY the history
	// re-add, everything else in the turn runs identically.
	skipUserMessageAdd := ResumedTurnFromContext(ctx)

	// Throttle-park dispatch stash (tree 03 leaf 02): if the provider
	// throttles mid-turn, parkThrottledTurn needs the ORIGINAL dispatch
	// (message/parts/conversation) to build the resume payload. Set for the
	// turn's duration; cleared on exit. Consumed only by the park branch.
	// F8 (tree 04 leaf 01): ALSO carried on the turn's context — the loop
	// slot is shared across overlapping RunOnceWithParts calls on one loop
	// (turn B's entry clobbers A's stash; A's exit clears B's), so
	// parkThrottledTurn reads the context copy first and parks exactly the
	// dispatch THIS turn was entered with.
	l.setThrottleTurnContext(userMessage, parts, conversationID)
	defer l.clearThrottleTurnContext()
	ctx = WithThrottleDispatch(ctx, &throttleTurnContext{message: userMessage, parts: parts, conversationID: conversationID})

	// Scope this turn's LLM calls to the conversation for per-session token
	// accounting (metrics.db llm_calls.session_id, budget per-session
	// tracking). H2 (bughunt 2026-09-08): the conversation id is snapshotted
	// into the DEDICATED accounting field — NOT currentSessionID. Stamping
	// currentSessionID (cbf0b775) leaked the conv-* id into session-identity
	// readers (parkThrottledTurn's ParkedTurnRecord.SessionID, session
	// designation, title refresh, executor conversation routing), so park
	// events carried conv-* ids and the WS session filter dropped them for
	// interactive turns (H11 regression). currentSessionID keeps its
	// pre-cbf0b775 semantics: set only on the task path (RunWithTask), empty
	// on interactive turns.
	l.mu.Lock()
	prevAccountingSessionID := l.turnAccountingSessionID
	l.turnAccountingSessionID = conversationID
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		l.turnAccountingSessionID = prevAccountingSessionID
		l.mu.Unlock()
	}()

	// Trace: log loop identity at execution start so we can verify the
	// correct session-scoped loop (with the right workingDir) is running.
	l.logger.Debug("RunOnceWithParts: agent loop executing",
		"loop_session_id", l.sessionID,
		"loop_working_dir", l.GetWorkingDir(),
		"conversation_id", conversationID,
		"message_len", len(userMessage),
	)

	// Arm the hook.async_rewake consumer for this loop (first turn only;
	// no-op without a bus). Torn down in Close.
	l.armRewakeConsumer()

	// begin marks the start of the turn for duration tracking. Used by
	// the immediate self-reflection goroutine (Turbo Thread E) to attach
	// wall-clock latency to the trajectory.
	begin := time.Now()

	// Leaf 04 (audit R1): fresh-turn override restore. Any persistent model
	// override armed by a hook's escalation in a PREVIOUS conversation is
	// cleared here — before SessionStart hooks and before PrepareNextTurn
	// hooks — so the fresh turn runs on the base model unless this turn
	// re-arms the escalation. No-op when no override was armed.
	if l.hookRegistry != nil {
		l.hookRegistry.ClearFreshTurnOverrides(ctx)
	}
	// Refusal-fallback leaf 04: reset the turn-scoped disclosure state so a
	// fallback armed in a PREVIOUS turn can never leak its note into this
	// turn's reply. Same fresh-turn lifecycle as the override sweep above;
	// handleRefusal re-arms it if THIS turn refuses and re-arms.
	// Bughunt F4: when the flag is set the refusal pin was ACCEPTED last
	// turn — clear the persistent override + staged config too, so the
	// fresh turn serves the base model instead of the sticky fallback pin.
	l.clearRefusalFreshTurnState()
	// Refusal-supervisor leaf 02: the verdict slot is turn-scoped with the
	// same lifecycle (00T T6) — one supervisor verdict per turn, gone on
	// the next fresh entry; the completion hook (leaf 03) re-stores it.
	l.clearSupervisorVerdict()
	// Refusal-supervisor leaf 03 (D1): the judge-call budget is
	// turn-scoped like the verdict slot — every fresh turn re-arms
	// ResolvedRetryBudget (default 1). NEVER refusalFallbackHops.
	l.clearSupervisorBudget()
	// Persistent one-hop budget reset (scopes-3 audit finding B): ONLY a
	// genuinely fresh turn resets the cross-generation hop counter. A
	// park/resume re-entry (WithResumedTurn) skips this — clearRefusalFreshTurnState
	// already cleared its pin, but the resumed generation keeps the budget
	// spent by earlier generations, so refuse → park → resume → refuse
	// cycles cannot re-arm the fallback forever.
	if !ResumedTurnFromContext(ctx) {
		l.resetRefusalHopBudgetOnFreshTurn()
	}

	// Snapshot file watcher under lock to avoid racing with SetFileWatcher.
	l.mu.RLock()
	fw := l.fileWatcher
	l.mu.RUnlock()

	// Session start hooks (memory prefetch, context injection, etc.)
	sessionStartState := SessionLifecycleState{
		SessionID: conversationID,
		AgentID:   l.agentID,
		Metadata:  map[string]any{"user_message": userMessage},
		StartTime: time.Now(),
	}
	if l.hookRegistry != nil {
		if transform := l.hookRegistry.RunSessionStart(ctx, sessionStartState); transform.Modified {
			for _, msg := range transform.Messages {
				_ = msg
			}
		}
	}

	// Start file system hooks for this session
	if fw != nil {
		if err := fw.Start(ctx); err != nil {
			l.logger.Warn("failed to start file watcher", "error", err)
		}
	}

	// Publish lifecycle started event
	if l.bus != nil {
		startMsg, err := models.NewBusMessage(models.MessageTypeEvent, "agent", AgentLifecyclePayload{
			ConversationID: conversationID,
			AgentID:        l.agentID,
		})
		if err == nil {
			l.bus.Publish(bus.EventAgentStarted, startMsg)
		}
	}

	// Register queue for external access if both queue and registry are available.
	//
	// C3 (01-safety/02-queue-lifecycle): register a FRESH queue instance per
	// turn. The turn-end UnregisterActiveQueue closes the registered queue
	// (one-way CAS), so re-registering l.queue on turn 2 of a cached loop
	// would steer into a CLOSED object (F-NEW-11/12). The turn queue inherits
	// the loop queue's config/bus/agent-id/logger; the loop queue object
	// itself is never closed or reopened in place, and l.queue is re-pointed
	// at the live turn queue so the in-turn drain sites observe injections.
	queueRegistered := false
	var turnQueue *MessageQueue
	if l.agentRegistry != nil && l.queue != nil {
		// Identity canonicalization (20261121-interactive-usability leaf
		// 01, fix 1): consume the one-shot session-level alias arm. A
		// task-dispatched turn registers under the EPHEMERAL
		// step-task-... id; the armed alias (the task's linked session
		// conversation id, set by the job processor) makes the SAME
		// queue findable by its exact key, closing the steer/followup/
		// queue_status 404 class without resolver prefix guessing.
		aliasIDs := l.consumeQueueAliases()
		// Direct-dispatch alias arming (07-bench residual, F-STEER-R7):
		// the one-shot arm above only fires on the ASYNC step-job lane
		// (components.go AgentJobProcessor), so a CHAT-lane turn -- the
		// direct-dispatch shape (ChatHandler.sessionLoop ->
		// GetOrCreateWired clone -> THIS function) and the interactive
		// dispatch shape alike -- registered its queue under exactly ONE
		// key. Any other identity shape (the session's PRIMARY
		// session-... id, which the Flutter GUI sends as conversation_id)
		// then 404'd in chat.steer/chat.followup: 5 consecutive rig runs
		// (runs 3-7). Derive the owning session's identity keys from the
		// loop's session store at registration time so EVERY registered
		// steering queue carries its session-level aliases no matter
		// which dispatch shape ran the turn. Read-only lookups; a nil
		// store or an unresolvable session arms nothing (byte-identical).
		aliasIDs = append(aliasIDs, l.deriveSessionQueueAliases(conversationID)...)
		turnQueue = NewMessageQueue(
			WithQueueConfig(l.queue.config),
			WithQueueBus(l.queue.bus),
			WithQueueAgentID(l.queue.agentID),
			WithQueueLogger(l.queue.logger),
		)
		l.queue = turnQueue
		// Queue persistence write-side (steering/followup-queues plan):
		// attach a per-conversation QueuePersister when the registry carries
		// the shared SQLite DB and persistence is enabled. This restores the
		// producer for queued_followups — the daemon boot path
		// (daemon.go RecoverPendingFollowUps) READS that table, but without
		// this attach the only writer was never constructed and the read
		// side was silently dead. The persister flushes + stops and is
		// cleared when the turn ends (defer below), mirroring the queue
		// registration lifetime.
		if db := l.agentRegistry.DB(); db != nil && turnQueue.config.PersistFollowUp {
			persister, pErr := NewQueuePersister(db, conversationID, l.logger.With("component", "queue-persister"))
			if pErr != nil {
				l.logger.Warn("failed to create queue persister, persistence disabled",
					"conversation_id", conversationID,
					"error", pErr,
				)
			} else {
				if l.bus != nil {
					persister.WithBus(l.bus)
				}
				turnQueue.SetPersister(persister)
				defer func() {
					// Stop the persister before unregistering the queue.
					// A2-9: the write-behind buffer this used to flush was
					// dead code and is deleted — PersistSync lands every row
					// synchronously, so nothing is pending at turn end.
					persister.Stop()
					turnQueue.ClearPersister()
				}()
			}
		}

		gen := l.agentRegistry.RegisterActiveQueue(conversationID, turnQueue, l, aliasIDs...)
		queueRegistered = true
		l.logger.Debug("registered queue for conversation",
			"conversation_id", conversationID,
			"generation", gen,
		)
	}

	// Publish lifecycle ended event.
	// S1-15: Unregister the active queue FIRST (before publishing the ended
	// event) so that external callers observe the conversation as inactive
	// before they receive the lifecycle-ended notification.
	defer func() {
		if queueRegistered {
			l.agentRegistry.UnregisterActiveQueue(conversationID)
		}

		// Stop file system hooks for this session (independent of queue registration)
		if fw != nil {
			if err := fw.Stop(); err != nil {
				slog.Warn("file watcher stop", "error", err)
			}
		}

		// Session end hooks (metrics, audit, cleanup). AssistantMessage
		// reads the named return: defers run after return values are set,
		// so `response` holds the turn's final text here (finalResponse is
		// declared below this point and out of the defer's scope).
		sessionEndResult := SessionLifecycleResult{
			Success:          err == nil,
			Error:            err,
			EndTime:          time.Now(),
			UserMessage:      userMessage,
			AssistantMessage: response,
		}
		if l.hookRegistry != nil {
			l.hookRegistry.RunSessionEnd(ctx, sessionStartState, sessionEndResult)
		}

		reason := "completed"
		if err != nil {
			if errors.Is(err, ErrMaxIterationsReached) {
				reason = "max_iterations"
			} else {
				reason = "error"
			}
		}
		endMsg, deferErr := models.NewBusMessage(models.MessageTypeEvent, "agent", AgentLifecyclePayload{
			ConversationID: conversationID,
			AgentID:        l.agentID,
			Reason:         reason,
		})
		if deferErr == nil && l.bus != nil {
			l.bus.Publish(bus.EventAgentEnded, endMsg)
		}
	}()

	// Sanitize user input through security orchestrator
	sanitizedMessage := userMessage
	if l.securityOrch != nil {
		cleanText, blocked, warnings := l.securityOrch.SanitizeInput(userMessage)
		if blocked {
			l.logger.Warn("User input blocked by security",
				"conversation", conversationID,
				"warnings", len(warnings),
			)
			return "I cannot process that request due to security concerns.", nil
		}
		if len(warnings) > 0 {
			l.logger.Info("User input sanitized",
				"conversation", conversationID,
				"warnings", len(warnings),
			)
		}
		sanitizedMessage = cleanText
	}

	// Get or restore conversation. Cache hit returns immediately; a miss
	// hydrates the conversation from the session store via
	// conversationRestoreFn (session-continuity leaf 02). GetOrRestore's
	// restoreFn is a zero-arg closure, so the conversation ID is captured;
	// a nil loop restore fn (no reader wired) degrades to Get + create.
	conv, restoreErr := l.conversations.GetOrRestore(conversationID, func() ([]llm.ChatMessage, error) {
		if l.conversationRestoreFn == nil {
			return nil, nil
		}
		return l.conversationRestoreFn(conversationID)
	})
	if restoreErr != nil {
		// conv is a fresh conversation; the turn proceeds unaffected.
		l.logRestoreFailure(conversationID, restoreErr)
	}
	// Prefix-block rehydration (context-engineering 04-04): AFTER restore,
	// BEFORE any render — a restarted session keeps its compacted prefix.
	// Best-effort: a block-read failure restores without blocks (never
	// fails the turn); a reader not wired leaves this a no-op
	// (byte-identical no-blocks path). Idempotent wrap: content already
	// carrying the C5 markers is appended byte-identical (no double wrap).
	if l.restorePrefixBlocks != nil {
		if blocks, berr := l.restorePrefixBlocks(conversationID); berr != nil {
			l.logger.Warn("conversation restore: prefix-block fetch failed; restoring without blocks",
				"conversation", conversationID,
				"error", berr,
			)
		} else {
			conv.rehydratePrefixBlocks(blocks)
		}
	}

	// Protect the conversation from LRU eviction while this turn is in-flight.
	conv.MarkActive()
	defer conv.MarkInactive()

	// DSH-1 fork-seed: arm the per-turn parent-conversation handle (cleared
	// on turn exit) so tool execution can inject the carrier into the tool
	// context (executeToolCallsUngated -> tools.ContextWithConversation).
	clearTurnConv := l.injectTurnConversation(ctx, conv)
	defer clearTurnConv()

	// Leaf 11: inject the speak reply carrier into every registry tool that
	// accepts one (builtin reply_to_user). The carrier classifies THIS run
	// (bubble ack / notify / isolated-child error) so the tool speaks
	// through the same router the post-turn Deliver uses. Best-effort:
	// injection failure never blocks the turn.
	l.wireReplyCarriers(conversationID)

	// Leaf 04 plan-mode: inject the per-turn Approve/Keep-planning responder
	// + session binding into tools implementing ResponseFuncSetter (builtin
	// exit_plan_mode), same per-turn cadence as the reply carriers.
	l.wireResponseSetters(conversationID)

	// Add validation anchor instructions as an anchor message (persists through truncation)
	// Only add once per conversation
	if conv.Len() == 0 {
		validationInstructions := l.buildValidationAnchorInstructions()
		if validationInstructions != "" {
			conv.AddAnchorMessage(llm.RoleSystem, validationInstructions)
		}
	}

	// Discover relevant skills for this input (metadata-driven, lightweight)
	discovered := l.discoverRelevantSkills(ctx, sanitizedMessage, l.skillDiscoveryThreshold())
	if len(discovered) > 0 {
		l.logger.Info("Discovered relevant skills",
			"conversation", conversationID,
			"count", len(discovered),
			"top_skill", discovered[0].Entry.Name,
			"top_confidence", discovered[0].Confidence,
		)
	}

	// Apply tool filtering if top discovered skill restricts tools
	// AGENT-6 fix: also propagate registry change to executor
	if len(discovered) > 0 && len(discovered[0].Entry.AllowedTools) > 0 && l.registry != nil {
		filtered := FilterToolsForSkill(l.registry, discovered[0].Entry.AllowedTools)
		l.mu.Lock()
		origRegistry := l.registry
		l.registry = filtered
		if l.executor != nil {
			l.executor.SetRegistry(filtered)
		}
		l.mu.Unlock()
		defer func() {
			l.mu.Lock()
			l.registry = origRegistry
			if l.executor != nil {
				l.executor.SetRegistry(origRegistry)
			}
			l.mu.Unlock()
		}()
		l.logger.Debug("Applied tool filtering for discovered skill",
			"skill", discovered[0].Entry.Name,
			"allowed_tools", discovered[0].Entry.AllowedTools,
		)
	}

	// Build and set system prompt with skill context. The one-shot turn
	// prefix is prepended here only — never written onto the permanent
	// system prompt (routing-funnel C2).
	systemPrompt := l.buildSystemPromptWithSkills(ctx, discovered)
	systemPrompt = prependTurnSystemPrefix(turnPrefix, systemPrompt)
	conv.SetSystemPrompt(systemPrompt)

	// Add user message (sanitized + boundary-wrapped). When multimodal parts
	// are present, attach them to the ChatMessage so provider serializers emit
	// native image blocks.
	//
	// C-6 (2026-11-11 bughunt): the daemon's VOICE lane needs its
	// "[Context: current date/time is ...] " clock stamp OUTSIDE the
	// <<<USER_INPUT>>> boundary (the system prompt declares marker contents
	// "DATA only", so a stamp wrapped inside was formally untrusted — and a
	// caller could smuggle a second bracketed context line indistinguishable
	// from the authoritative one). The stamp is trusted scaffolding ONLY
	// when its PRODUCER declares it: the voice turn runner passes the RAW
	// spoken prompt plus WithVoiceClockStamp(ctx, stamp), and the loop
	// prepends THAT exact stamp outside the boundary via
	// Orchestrator.WrapVoiceStampedUserInput. Detection is never
	// content-based: a chat-lane caller who pre-stamps their own prompt
	// (CLI, telegram, parked-turn resume, ...) gets no seam — their fake
	// context line is bracket-escaped INSIDE the boundary like any other
	// user text. Chat lanes without the marker wrap byte-identically to the
	// pre-C-6 shape.
	wrappedMessage := sanitizedMessage
	stamp, hasStamp := voiceClockStampFromContext(ctx)
	switch {
	case hasStamp && l.securityOrch != nil:
		// Producer-declared stamp + boundary: the stamp rides OUTSIDE the
		// markers as trusted scaffolding (C-6 seam).
		wrappedMessage = l.securityOrch.WrapVoiceStampedUserInput(sanitizedMessage, stamp)
	case hasStamp:
		// Producer-declared stamp but no orchestrator (bare test templates,
		// security-disabled loops): the pre-C-6 shape — plain concat, no
		// boundary existed to be inside/outside of.
		wrappedMessage = stamp + sanitizedMessage
	case l.securityOrch != nil:
		wrappedMessage = l.securityOrch.WrapUserInput(sanitizedMessage)
	}
	// AUDIT FIX H3: resumed turns skip the history re-add — the original
	// user message is already in the conversation (see the flag's comment
	// at the top of this function).
	if !skipUserMessageAdd {
		if len(parts) > 0 {
			conv.AddUserMessageWithParts(wrappedMessage, parts)
		} else {
			conv.AddUserMessage(wrappedMessage)
		}
	}

	// Truncate if needed
	conv.Truncate()

	// /name gesture (04-skill-invocation): scan the claimed USER input only
	// for explicit skill invocations. Resolved bodies inject as user-role
	// blocks AFTER the user message (and after all system-prompt injections)
	// — the deterministic last injection, closest to the answer material
	// (dsh agent/pre-step ordering). Unknown and disable-model-invocation
	// names stay plain prose: no block, no error. Never scans tool or
	// assistant content, so external text cannot forge the gesture.
	l.injectInvokedSkills(ctx, conv, sanitizedMessage)

	// Register with watchdog for stuck/timeout monitoring.
	// The watchdog will cancel the context if the agent loop gets stuck.
	loopCtx, loopCancel := context.WithCancel(ctx)
	defer loopCancel()
	workerID := l.agentID + ":" + conversationID
	loopCtx = context.WithValue(loopCtx, loopWorkerIDKey{}, workerID)
	if l.watchdog != nil {
		l.watchdog.RegisterWorker(workerID, "", conversationID, loopCancel)
		defer l.watchdog.UnregisterWorker(workerID)
		// Delegate budget stamp (2026-12-02): a delegated child spawned
		// with a budget arms per-child PROGRESS guards instead of living
		// under the blind wall clock — the OPEN-LLM-call stall window
		// (re-armed by streamed deltas via the delta wrapper below) and
		// the tool-call runaway budget. Absent stamp (every non-delegate
		// turn) = legacy lanes, byte-identical.
		if b := DelegateBudgetFromContext(ctx); b != nil {
			l.watchdog.SetWorkerBudget(workerID,
				time.Duration(b.StallSeconds)*time.Second, b.ToolCallBudget)
		}
	}
	// Thinking tier (mechanical leaves ship budget.thinking "low"/"none"):
	// a per-turn reasoning override on the child loop. Cleared on return
	// so a pooled child loop never carries the tier into later turns.
	if b := DelegateBudgetFromContext(ctx); b != nil &&
		(b.Thinking == llm.ReasoningLow || b.Thinking == llm.ReasoningNone) {
		l.SetReasoningOverride(&llm.ReasoningConfig{Effort: b.Thinking})
		defer l.ClearReasoningOverride()
	}

	// Run the turn producer: the executor branch (dim 3A) routes an
	// executor: acp spec through the external ACP harness; every other
	// spec keeps the local LLM reasoning cycle. The final text from
	// either producer flows through the SAME post-processing below.
	response, err = l.runTurnProducer(loopCtx, conv, conversationID, sanitizedMessage)
	if err != nil {
		l.logger.Error("Reasoning cycle failed",
			"conversation", conversationID,
			"error", err,
		)
		// The loop's terminal guards (cycle, convergence, max-iterations,
		// token budget) return a user-language wrap-up in `response` alongside
		// their error. Substituting the generic sentence threw that away: the
		// user saw a bare "I encountered an error" while the only explanation
		// lived in the log and in the caller's error string (observed:
		// "agent execution failed: agent detected a cycle in tool calls" with
		// no hint of which tool repeated). Keep the loop's own explanation
		// when it produced one; every error path that returns an empty
		// response (LLM call failures, cancelled context) still gets the
		// generic sentence. The error is unchanged -- the caller still
		// receives the classified terminal error.
		errorMsg := strings.TrimSpace(response)
		if errorMsg == "" {
			errorMsg = "I encountered an error during processing. Please try again."
		}
		conv.AddAssistantMessage(errorMsg)
		return errorMsg, err
	}

	// Scan output through security orchestrator before returning
	finalResponse := response

	// AUDIT FIX H2 (bughunt 2026-09-03): a throttled turn PARKS and returns
	// ("", nil) — the park contract hides the deferral from the caller. But
	// every success-path side effect below treated that as a completed turn:
	// reflection recorded a success trajectory for output that never
	// happened, the learning/LoRA pipelines ingested the same phantom
	// result, and a blank assistant message was appended to history
	// (context pollution the resumed turn then inherits). A parked turn is
	// NOT a completed turn: skip the post-turn success pipeline entirely.
	// The resume path re-enters RunOnceWithParts and flows through the
	// normal pipeline once the turn actually completes.
	//
	// F6 (tree 04 leaf 02): detection is the EXPLICIT per-turn parked marker
	// (stamped by parkThrottledTurn on the turn's dispatch stash) OR'd with
	// the old state-machine read. The state machine is OPTIONAL — with it
	// nil (or a rejected transition), CurrentState() can never report
	// StateQuotaWait and the parked turn used to fall through to the success
	// pipeline above (the exact defect class this guard exists for). The SM
	// read is kept as a secondary signal for park paths without the ctx
	// plumbing (task/skill entries that never passed RunOnceWithParts).
	turnParked := err == nil && strings.TrimSpace(finalResponse) == "" &&
		(turnParkedInContext(ctx) ||
			(l.stateMachine != nil && l.stateMachine.CurrentState() == StateQuotaWait))
	if turnParked {
		l.logger.Info("turn parked on provider wait — skipping post-turn success pipeline",
			"conversation", conversationID,
		)
		// Gate T8 (01-safety/05): the parked shape is now EXPLICIT --
		// ("", ErrTurnParked), never a bare ("", nil) indistinguishable
		// from an empty completed turn. RunOnce maps it to an actionable
		// park notice; the handler maps it to status=parked.
		return "", ErrTurnParked
	}
	// Catalog reply guard (leaf 05): classify machine-shaped platform_*
	// dumps and substitute a short user-language fallback before the text
	// is persisted, notified, or returned. Prose passes byte-identical.
	//
	// Bounded rewrite retry: a replacement here means the turn ENDED on
	// raw machine output. Instead of shipping the canned apology
	// dead-end, nudge the model ONCE to rewrite its answer in plain
	// language and re-run the reasoning cycle with the dump already in
	// its context. The retry itself is guarded by guardRetried (one per
	// turn, reset in resetTurnGuards): a reply that trips the guard again
	// ships the fallback/canned line — the pre-retry behavior — so the
	// worst case stays one bounded extra reasoning cycle (a full fresh
	// cycle with its own iteration budget, not a single model call). The
	// handler choke point (handleChatRequest) is NOT wired to this: it
	// guards post-loop paths (platform fast path, sync-wait) that cannot
	// continue a loop, so those keep the single-shot replacement.
	_, guardMatch, guardReplaced := classifyReplyGuard(finalResponse)
	if guardReplaced {
		// guardRetried is written under l.mu in resetTurnGuards; the
		// check-and-set here takes the same lock (mutexio: unlocked
		// read-modify-write on a guarded flag is a lost-update race).
		l.mu.Lock()
		alreadyRetried := l.guardRetried
		l.guardRetried = true
		l.mu.Unlock()
		if alreadyRetried {
			// The per-turn rewrite budget is spent: ship the
			// digest-aware fallback when the dispatcher armed one
			// (the canned line discarded the session's answer),
			// else the canned replacement.
			finalResponse = applyReplyGuardWithFallback(finalResponse, l.logger, replyGuardContext{
				Agent:          l.agentID,
				ConversationID: conversationID,
			}, l.guardFallback)
		} else {
			l.logger.Warn("reply guard replaced a machine-shaped reply; retrying once with a rewrite nudge",
				"rule", guardMatch.Rule,
				"matched", guardMatch.Matched,
				"agent", l.agentID,
				"conversation_id", conversationID,
			)
			// Preserve the loop protocol the reasoningCycle left behind: the
			// assistant's machine-shaped turn plus a user-role system nudge,
			// the same shape the loop's own nudge ladder uses (strict
			// providers reject assistant→assistant transitions).
			conv.AddAssistantMessage(finalResponse)
			conv.AddUserMessage(replyGuardRewriteNudge)
			conv.Truncate()
			// Re-enter the SAME turn-producer seam (dim 3A): an acp turn
			// sends the rewrite nudge to the external harness (session/
			// prompt), an LLM turn re-runs reasoningCycle with the nudge
			// already in the conversation.
			if retryResponse, retryErr := l.runTurnProducer(loopCtx, conv, conversationID, replyGuardRewriteNudge); retryErr != nil {
				// The retry LLM call failed: ship the digest-aware
				// fallback when armed, else the guarded replacement of
				// the ORIGINAL reply — the caller's error contract is
				// unchanged (this turn already succeeded once) and the
				// user still gets the honest fallback, not a bare error.
				l.logger.Warn("reply-guard rewrite retry failed; shipping the guarded replacement",
					"conversation_id", conversationID,
					"error", retryErr,
				)
				finalResponse = applyReplyGuardWithFallback(finalResponse, l.logger, replyGuardContext{
					Agent:          l.agentID,
					ConversationID: conversationID,
				}, l.guardFallback)
			} else {
				// Re-run the guard on the retried reply (one line: the
				// canned/fallback substitution). A second trip means the
				// model rewrote into machine shape again — the retry budget
				// is spent, so the digest-aware fallback (or the canned
				// line) ships as-is (bounded).
				_, _, retryReplaced := classifyReplyGuard(retryResponse)
				if retryReplaced {
					retryResponse = applyReplyGuardWithFallback(retryResponse, l.logger, replyGuardContext{
						Agent:          l.agentID,
						ConversationID: conversationID,
					}, l.guardFallback)
				}
				// M3 (bughunt 2026-09-29): the RETRY itself can park on a
				// provider wait — reasoningCycle returns ("", nil) with
				// StateQuotaWait. That is NOT a completed turn: shipping a
				// blank/rewritten reply through the post-turn success
				// pipeline (empty assistant append, learning, trajectory)
				// repeats the exact pollution the first-cycle turnParked
				// guard above exists to skip. Same shape, same skip.
				// F6 (tree 04 leaf 02): same marker-OR-state-machine read as
				// the primary guard — the rewrite re-entry parks through the
				// same parkThrottledTurn, which stamps the marker on this
				// turn's ctx, so detection holds with a nil state machine.
				if strings.TrimSpace(retryResponse) == "" &&
					(turnParkedInContext(ctx) ||
						(l.stateMachine != nil && l.stateMachine.CurrentState() == StateQuotaWait)) {
					l.logger.Info("reply-guard rewrite retry parked on provider wait — skipping post-turn success pipeline",
						"conversation_id", conversationID,
					)
					// Gate T8 (01-safety/05): explicit parked shape.
					return "", ErrTurnParked
				}
				finalResponse = retryResponse
			}
		}
	} else {
		// No replacement (prose passthrough — byte-identical) or the retry
		// budget is spent (second trip: ship the canned/fallback line).
		finalResponse = applyReplyGuardWithFallback(finalResponse, l.logger, replyGuardContext{
			Agent:          l.agentID,
			ConversationID: conversationID,
		}, l.guardFallback)
	}
	l.guardFallback = ""
	// Refusal-fallback leaf 04 (user decision 2026-09-16, option b): when a
	// refusal-fallback retry served this turn, append the CODE-generated
	// disclosure line so the transcript itself names the fallback model on
	// every surface. Normal turns: refusalFallbackDisclosure() returns ""
	// and the reply is byte-identical to before. The note rides AFTER the
	// reply guard so a substituted fallback reply is disclosed too.
	finalResponse += l.refusalFallbackDisclosure()
	// Refusal-supervisor branch 01 leaf 03 (C-RS4 completion hook): the
	// prefilter + budget + signal guards live in runSupervisorHook
	// (supervisor_hook.go); it fail-opens on every guard miss and judge
	// error — the reply ships byte-identical unless branch 02's policy
	// engine (not this leaf) modifies it. Positioned AFTER the
	// provider-signal refusal branch (whose retry path re-enters this
	// seam, handleRefusal) and AFTER the refusal-fallback disclosure, so
	// a signal-fired turn never double-judges.
	finalResponse = l.runSupervisorHook(loopCtx, stripVoiceContextStamp(userMessage), finalResponse)
	// STEP-SCOPE guard: the check judges a COMPLETED VERIFIED STEP, so
	// it arms only on the step-job lane — the lane whose turn ctx
	// carries the step-scoped trace "stp-<stepID>" (stepJobTraceContext,
	// internal/daemon/components.go — the same channel
	// emitAdversarialVerdict reads for its step binding). Interactive
	// chat turns mint hex trace IDs (pkg/id.TraceID, never "stp-"
	// prefixed) and skip the check: their reply path is already judged
	// by the reply-judge seam above, and the committed branch-01 budget
	// rows pin EXACTLY ONE judge call per plain turn (==1, not <=1).
	if strings.HasPrefix(TraceIDFromContext(loopCtx), "stp-") {
		finalResponse = l.runSupervisorResultCheck(loopCtx, stripVoiceContextStamp(userMessage), finalResponse)
	}
	// PII unmasking proxy restore lane (agent-boundary-hardening, pii leaf
	// 02): restore [PII:<uuid>] swap tokens (and, gated, #XXXX# secret
	// placeholders) BEFORE reply persistence: this point sits after the
	// reply-guard deliberation but before reflection, learning/trace
	// capture, history append, speak delivery, and the caller's response,
	// so every downstream consumer sees restored text. Session-bounded:
	// only tokens minted in THIS session resolve. Nil/disabled hook ->
	// byte-identical passthrough (opt-in default-off).
	if l.piiRestore != nil {
		finalResponse = l.piiRestore.RestoreOutput(finalResponse, l.sessionID)
	}
	if l.securityOrch != nil {
		// C22 (bughunt 2026-11-10): scan finalResponse — the POST-restore
		// text, after the reply-guard substitution — not the stale
		// pre-restore `response`. Scanning the stale variable both missed
		// guard substitutions and, on detection, assigned the scanned
		// stale text over finalResponse — discarding the restore lane's
		// work and re-shipping restored [PII:*] tokens raw.
		scannedText, hasCredentials, warnings := l.securityOrch.ScanOutput(finalResponse)
		if hasCredentials {
			l.logger.Warn("Credentials detected in output",
				"conversation", conversationID,
				"warnings", len(warnings),
			)
			finalResponse = scannedText
		}
	}

	// Immediate self-reflection (Turbo Thread E). Runs alongside (not
	// instead of) the legacy learning pipeline below. Use
	// context.Background() because loopCtx cancels as soon as RunOnce
	// returns but reflection's LLM call must outlive the request that
	// triggered it.
	if l.reflectionCollector != nil && err == nil {
		// Snapshot the inputs the goroutine needs before launching, since
		// the next turn may overwrite loop fields. The scope options are
		// captured HERE (synchronously, under the loop's lock inside
		// scopeOptions) and passed per call: the collector is a shared
		// singleton across every session clone, so re-pointing it at this
		// loop (the former SetScopeProvider seam) misattributed
		// concurrent sessions' reflection calls and raced.
		rc := l.reflectionCollector
		convSnapshot := conv
		convID := conversationID
		response := finalResponse
		agentID := l.agentID
		// Derived field (C-3): the trajectory's UserInput carries the RAW
		// prompt — the model-facing clock stamp never enters reflection
		// training/reflection data.
		userMsg := stripVoiceContextStamp(userMessage)
		duration := time.Since(begin)
		scopeSnapshot := l.scopeOptions()

		// G118: goroutine intentionally outlives request context —
		// background reflection persistence; loopCtx cancels when RunOnce
		// returns but the LLM reflection call must complete.
		l.wg.Go(func() {
			defer func() {
				if r := recover(); r != nil {
					l.logger.Warn("reflection panicked", "error", r)
				}
			}()
			traj := buildTrajectory(convSnapshot, convID, agentID, userMsg, outcomeFromErr(nil), duration)
			traj.FinalResponse = response
			if err := rc.ReflectTurnWithScope(context.Background(), traj, scopeSnapshot); err != nil {
				l.logger.Warn("reflection failed", "error", err)
			}
		})
	}

	// Keep the legacy learning pipeline goroutine for skill success/fail
	// accounting. The triggerLearning path is deprecated for *pattern*
	// extraction (ReflectionCollector supersedes it) but still handles
	// skill outcome recording.
	//
	// WikiSkill raw-layer traces are written for EVERY learning-eligible
	// turn — success AND failure — before the judge path runs. The judge
	// call itself remains gated on err == nil as before.
	if l.learningPipeline != nil || l.traceWriter != nil {
		// Snapshot the injected skill names before launching the goroutine.
		// lastInjectedSkills is set synchronously above (in
		// buildSkillContextSection -> recordSkillInjections) but the
		// goroutine may execute after the next turn's prompt has
		// overwritten it.
		injectedSkillsSnapshot := make([]string, len(l.lastInjectedSkills))
		copy(injectedSkillsSnapshot, l.lastInjectedSkills)

		if l.traceWriter != nil {
			l.tryWriteTrace(l.buildTrajectory(conv, conversationID, finalResponse),
				conversationID, injectedSkillsSnapshot, err, finalResponse)
		}

		if l.learningPipeline != nil && err == nil {
			// G118: goroutine intentionally outlives request context —
			// background skill-outcome persistence after the turn's ctx is
			// cancelled.
			l.wg.Go(func() {
				l.triggerLearning(context.Background(), conv, conversationID, finalResponse, injectedSkillsSnapshot)
			})
		}
	}

	// LoRA trajectory capture: record the full (intent, synthesis, tool path,
	// outcome) tuple for training data. This is the rich capture format that
	// associates the user's original intent with the agent's final response.
	// Runs asynchronously; non-blocking on errors. Only tools from the current
	// turn (after the last user message) are included so multi-turn history
	// does not pollute the tool path.
	if l.learningCapture != nil && err == nil {
		lc := l.learningCapture
		convSnapshot := conv
		convID := conversationID
		// Derived field (C-3): the capture intent is the RAW prompt —
		// the model-facing clock stamp never enters training data.
		intent := stripVoiceContextStamp(userMessage)
		synthesis := finalResponse
		success := err == nil

		// G118: goroutine intentionally outlives request context —
		// background LoRA trajectory persistence after the turn's ctx is
		// cancelled.
		l.wg.Go(func() {
			defer func() {
				if r := recover(); r != nil {
					l.logger.Warn("learning trajectory capture panicked", "error", r)
				}
			}()
			toolNames := toolNamesSinceLastUser(convSnapshot.GetMessages())
			// Pure chat with no tool use is not research training data.
			if len(toolNames) == 0 {
				return
			}
			if err := lc.RecordTrajectory(context.Background(), convID, intent, synthesis, toolNames, success); err != nil {
				l.logger.Warn("learning trajectory capture failed", "error", err)
			}
		})
	}

	// Add final response to conversation. If the last iteration ended
	// mid-tool-sequence (guard flush appended synthetic tool results),
	// the flushed results already answer the dangling tool_calls, so a
	// plain assistant text here is protocol-safe.
	conv.AddAssistantMessage(finalResponse)

	// Roster quality gate (leaf 04-coder-gates): the ONE post-turn hook
	// site. Runs only when the agent spec declares a `gate:` block AND this
	// turn actually invoked a mutating tool; read-only turns skip. Workdir is
	// the SESSION workdir (l.GetWorkingDir(), bound at session→project bind
	// time), never the daemon CWD. On failure the (4KB-capped) gate output is
	// injected into the conversation so the agent must fix it; the response
	// returned to the caller carries the failure notice too.
	if l.rosterGate != nil {
		// CWD rule: the gate runs in the SESSION workdir only. An unbound
		// session (empty workdir) would make the backend inherit the daemon
		// process CWD, so the gate is skipped instead.
		workdir := l.GetWorkingDir()
		if workdir == "" {
			l.logger.Debug("roster gate skipped: no session workdir bound")
		} else {
			turnHadMutatingTool := false
			for _, name := range toolNamesSinceLastUser(conv.GetMessages()) {
				if rosterMutatingTools[name] {
					turnHadMutatingTool = true
					break
				}
			}
			if turnHadMutatingTool {
				if passed, output, skipped, gerr := l.rosterGate.Evaluate(ctx, workdir, true); gerr != nil {
					l.logger.Warn("roster gate error", "error", gerr)
				} else if !passed && !skipped {
					notice := rosterGateFailureMessage(l.rosterGate.cfg.Command, output)
					conv.AddUserMessage(notice)
					finalResponse = notice + "\n" + finalResponse
				}
			}
		}
	}

	// Harness-routed speak (leaf 11): after the turn produces its final
	// text, deliver it through the speak router. The chat bubble path is
	// unchanged — this is the seam for DETACHED runs (ClassifyRun(false,
	// false) = SpeakNotify) and ISOLATED children (C4: SpeakParent).
	// Delivery is best-effort: failures are logged, never fail the turn.
	if router, attached, isolated := l.speakContextSnapshot(); router != nil {
		kind := ClassifyRun(attached, isolated)
		switch kind {
		case SpeakNotify:
			// C3: blank final text (e.g. FinishReason=stop with only
			// whitespace) is nothing to notify about — skip silently.
			// reply_to_user mid-turn notifications are unaffected.
			if strings.TrimSpace(finalResponse) == "" {
				l.logger.Debug("speak: skipping final-text notify (blank final response)")
				break
			}
			// De-dup (leaf 11 Task 4): if the model already notified via
			// reply_to_user this turn, drop the duplicate final-text notify
			// so the user receives exactly one notification.
			if l.replyToolNotifiedThisTurn(conv) {
				l.logger.Debug("speak: skipping final-text notify (reply_to_user already notified this turn)")
			} else if err := router.Deliver(ctx, kind, finalResponse, l.sessionID, conversationID); err != nil {
				l.logger.Warn("speak: notify delivery failed (non-fatal)",
					"error", err,
					"session_id", l.sessionID,
					"conversation_id", conversationID)
			}
		case SpeakParent:
			// C4: an isolated child never notifies or bubbles. Write the
			// parent report only (publisher routes it; no user surface).
			if err := router.Deliver(ctx, kind, finalResponse, l.sessionID, conversationID); err != nil {
				l.logger.Warn("speak: parent report delivery failed (non-fatal)", "error", err)
			}
		case SpeakSession:
			// Attached, not isolated: bubble path unchanged. Deliver is a
			// no-op on the production bus publisher; kept so the routing
			// decision is explicit and testable in one place.
			_ = router.Deliver(ctx, kind, finalResponse, l.sessionID, conversationID)
		}
	}

	// Queue prefetch for next turn (Hermes pattern)
	// Prefetch is triggered with the last user message as query
	l.mu.RLock()
	prefetchCB := l.prefetchCallback
	l.mu.RUnlock()
	if prefetchCB != nil && sanitizedMessage != "" {
		prefetchCB(sanitizedMessage, 5) // Prefetch 5 context items
	}

	return finalResponse, nil
}

// RunWithSkill executes a skill through the agent loop with the skill's
// constraints applied (tool filtering, iteration limits). The skill body is
// injected as the system prompt, and if the skill declares allowed-tools,
// the tool registry is filtered to only include those tools for the duration
// of execution.
func (l *AgentLoop) RunWithSkill(ctx context.Context, skill *skills.Skill, input string, conversationID string) (string, error) {
	if skill == nil {
		return "", ErrNoSkill
	}
	if l.llm == nil {
		return "", ErrNoLLMClient
	}
	// In-flight marker (see RunOnceWithParts): scoped-loop caches defer
	// closing a stale loop while a turn executes on it.
	l.isActive.Store(true)
	defer l.isActive.Store(false)

	l.logger.Info("Executing skill through agent loop",
		"skill", skill.Name,
		"conversation", conversationID,
	)

	// Apply tool filtering if skill restricts tools
	// AGENT-6 fix: also propagate registry change to executor
	if len(skill.AllowedTools) > 0 && l.registry != nil {
		originalRegistry := l.registry
		filtered := FilterToolsForSkill(originalRegistry, skill.AllowedTools)
		l.mu.Lock()
		l.registry = filtered
		if l.executor != nil {
			l.executor.SetRegistry(filtered)
		}
		l.mu.Unlock()
		defer func() {
			l.mu.Lock()
			l.registry = originalRegistry
			if l.executor != nil {
				l.executor.SetRegistry(originalRegistry)
			}
			l.mu.Unlock()
		}()
	}

	// Override max iterations if skill specifies it (AGENT-5 fix: hold lock during modification)
	if skill.MaxIterations > 0 {
		l.mu.Lock()
		originalMaxIter := l.config.MaxIterations
		l.config.MaxIterations = skill.MaxIterations
		l.mu.Unlock()
		defer func() {
			l.mu.Lock()
			l.config.MaxIterations = originalMaxIter
			l.mu.Unlock()
		}()
	}

	// Get or create conversation
	conv := l.conversations.Get(conversationID)

	// SKILL.state dispatch (WikiSkill state layer, arXiv:2608.26263): skills
	// declaring state:true route through the state runtime before any
	// conversation mutation. Nil runtime (skills.state disabled) ⇒ unchanged
	// conversation-path behavior even when skill.State is true.
	if skill.State {
		if rt := l.SkillStateRuntime(); rt != nil {
			return rt.Run(ctx, skill, input, conversationID)
		}
		l.logger.Debug("SKILL.state skill but no state runtime wired; using conversation path",
			"skill", skill.Name,
		)
	}

	// Set skill body as system prompt
	conv.SetSystemPrompt(skill.Body)

	// Add user message (boundary-wrapped for prompt injection defense)
	skillInput := strings.TrimSpace(input)
	if l.securityOrch != nil {
		skillInput = l.securityOrch.WrapUserInput(skillInput)
	}
	conv.AddUserMessage(skillInput)

	// Truncate if needed
	conv.Truncate()

	// SKILL.state: skill runs must not inherit guard state from the
	// preceding interactive/task turn. L2: scoped to this skill run's
	// conversation so sibling step windows on this loop survive.
	l.resetTurnGuards(conversationID)

	// Run reasoning cycle with skill constraints
	response, err := l.reasoningCycle(ctx, conv, conversationID)
	if err != nil {
		l.logger.Error("Skill reasoning cycle failed",
			"skill", skill.Name,
			"conversation", conversationID,
			"error", err,
		)
		errorMsg := "I encountered an error during skill execution."
		conv.AddAssistantMessage(errorMsg)
		return errorMsg, err
	}

	// Add response to conversation
	conv.AddAssistantMessage(response)
	return response, nil
}

// outcomeFromErr returns "failure" for non-nil errors, "success" otherwise.
// Used by the reflection trajectory builder to label turn outcomes.
func outcomeFromErr(err error) string {
	if err != nil {
		return "failure"
	}
	return "success"
}

// executionVerbRe matches any execution-action verb as a whole word.
var executionVerbRe = regexp.MustCompile(
	`\b(created|wrote|modified|updated|deleted|generated|saved|edited|changed)\b`)

// claimBoundarySuffixes are the tokens that may legitimately precede an
// execution verb at a clause start: line/JSON-string starts, list markers,
// and first-person subjects ("i", "i've", "we").
var claimBoundarySuffixes = []string{
	"", "[", "(", `"`, "'", ":", ",", ".", "-", "*", "•",
	"i", "i've", "i have", "ive", "we", "the agent",
}

// passiveFollowers mark passive-voice continuations — "created by the
// build" describes, it does not claim.
var passiveFollowers = map[string]bool{
	"by": true, "from": true, "with": true, "and": true,
	"when": true, "while": true, "during": true, "in": true,
}

// fileOperationToolNames are the tools whose EXECUTION would legitimately
// back a file side-effect claim. When any of these ran this turn, a file
// claim is presumed backed at the loop layer (execution-vs-outcome is the
// validator layer's job — internal/validator checks the artifact itself).
var fileOperationToolNames = []string{
	"file_write", "file_edit", "file_delete", "resolve", "shell",
}

// deliverableFileEffectRe matches a turn prompt whose DELIVERABLE is a file
// side-effect: create/write/update/save/delete/move a file, produce an
// artifact, fix code in place. When the prompt demands one, a final text
// claiming the file work happened WITHOUT any file tool execution is the
// run-7 fabrication shape and must fail the step honestly; when the
// deliverable is analysis/answer/report text, the same claim is narration
// over the model's own reply and is delivered labelled instead of killing
// the step (chain-stability phase-2, replay-01/47).
//
// Imperative-anchored: the verb must lead the prompt (optionally after a
// short preamble of 3 filler words: "please", "now", "first", "also",
// "then", "and") so a QUESTION about a previously created file ("how do I
// use the profile I asked you to create?") or an analysis request that
// merely MENTIONS files ("analyze the readings and update the json files,
// and report" — replay-01, whose deliverable was the report) does not
// classify the whole turn as a file-deliverable task.
var deliverableFileEffectRe = regexp.MustCompile(
	`(?i)^\s*(?:please\s+|now\s+|first\s+|also\s+|then\s+|and\s+){0,3}` +
		`(?:create|write|update|save|delete|remove|move|copy|rename|generate|produce|make|fix|patch|edit|modify|implement)\b[^.?!]{0,80}\b(?:file|files|document|doc|config|json|yaml|yml|toml|csv|md|markdown|txt|script|artifact)\b`)

// deliverableClaimsFileEffect reports whether the CURRENT turn's user
// prompt demands a file deliverable. Empty prompt (defensive: the guard
// runs after a response exists, so a prompt was seen) reports false —
// labelled delivery is the conservative default because it loses nothing.
func (l *AgentLoop) deliverableClaimsFileEffect() bool {
	l.mu.RLock()
	prompt := l.turnUserPrompt
	l.mu.RUnlock()
	if strings.TrimSpace(prompt) == "" {
		return false
	}
	return deliverableFileEffectRe.MatchString(strings.ToLower(prompt))
}

// turnExecutedFileTools reports whether any file-operation tool was
// emitted for execution during the current turn (per the turn tool
// ledger). False also when only non-file tools ran — their executions
// cannot back a file claim.
func (l *AgentLoop) turnExecutedFileTools() bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	for _, name := range fileOperationToolNames {
		if l.turnToolCalls[name] > 0 {
			return true
		}
	}
	return false
}

// turnExecutedAnyTools reports whether ANY tool was emitted for execution
// this turn. Used by the announced-action termination guard: a turn whose
// model executed real tools and then narrated is in a different class from
// a turn that ends on a promise ("Let me examine…") with nothing behind it.
func (l *AgentLoop) turnExecutedAnyTools() bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return len(l.turnToolCalls) > 0
}

// announcedActionRe matches FORWARD-LOOKING action narration: first-person
// statements that promise work about to happen ("Let me examine the
// project structure.", "I'll read the file now.", "I need to first check
// what's in the current project directory."). Every alternative is
// verb-anchored so courtesy phrases ("let me know") and topic questions
// ("let me explain why X fails" is an answer) pass through. The live
// failure shape (routing-smoke rig, 2026-09-18): the model terminated its
// turn on such a promise and the step approved as completed on narration
// alone — the INVERSE of the run-7 completed-effect fabrication. This is
// a shape test for the loop's final-text guard only; it never gates
// content by topic.
var announcedActionRe = regexp.MustCompile(
	`(?i)\blet me (?:just |first |quickly )?(?:check|read|look|examine|inspect|analyze|search|find|open|run|see|review|trace|verify|test|grab|fetch|pull|dig|investigate|explore|walk)\b|` +
		`\bi(?:'ll| will) (?:first |just |now )?(?:check|read|look|examine|inspect|analyze|search|find|open|run|review|verify|test|start|begin|investigate|explore)\b|` +
		`\bi need to (?:first |just )?(?:check|read|look|examine|inspect|analyze|search|find|open|run|verify|review|investigate)\b|` +
		`\bfirst,? (?:i|let me)\b`)

// terminatesOnAnnouncedAction reports whether text ends the turn on an
// announced-but-not-yet-executed action. Clause-anchored: hypotheticals
// about the user ("let me know"), past-tense completions ("I examined…
// and found"), and plain answers contain no first-person future promise,
// so they pass through. Used together with turnExecutedAnyTools: the
// nudge fires only when the turn ends on a promise AND no tool ran —
// a promise backed by prior executions is the model narrating its own
// work, which is the reviewer's job, not the loop's.
func (l *AgentLoop) terminatesOnAnnouncedAction(text string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	return announcedActionRe.MatchString(strings.ToLower(text))
}

// unbackedSideEffectClaims reports whether text claims COMPLETED file
// side-effects ("Created file hello.txt", "I've updated the config") —
// the exact narration shape the quantized LFM2.5 hallucinated in e2e run
// 7 (rkl3Th): a polished JSON report with fabricated file_exists evidence
// and zero tool executions. Clause-anchored matching keeps hypotheticals
// ("I will create…"), past participles ("the file created by the previous
// step"), and read-back reports out. Used by the reasoningCycle
// final-text anti-hallucination guard together with turnExecutedFileTools.
func (l *AgentLoop) unbackedSideEffectClaims(text string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	lower := strings.ToLower(text)
	for _, loc := range executionVerbRe.FindAllStringIndex(lower, -1) {
		// Clause-start check: the token immediately before the verb must
		// be a boundary (JSON punctuation, list marker, line start) or a
		// first-person subject. Mid-clause verbs ("the file created by…")
		// are descriptions, not claims.
		before := strings.TrimRight(lower[:loc[0]], " ")
		bounded := false
		for _, suf := range claimBoundarySuffixes {
			if strings.HasSuffix(before, suf) {
				bounded = true
				break
			}
		}
		if !bounded {
			continue
		}
		// Passive-voice check: "created by/from/with…" is attribution.
		after := strings.TrimSpace(lower[loc[1]:])
		first := after
		if sp := strings.IndexAny(after, " 	\n"); sp >= 0 {
			first = after[:sp]
		}
		first = strings.Trim(first, ",.;:!?)\"'")
		if passiveFollowers[first] {
			continue
		}
		return true
	}
	return false
}

// Stop waits for all asynchronous goroutines spawned by RunOnce (reflection,
// learning pipeline, skill outcome recording) to complete before returning.
// Daemon shutdown MUST call this before closing the LLM client to avoid
// use-after-close panics from in-flight reflection/classifier LLM calls.
func (l *AgentLoop) Stop() {
	if l == nil {
		return
	}
	l.wg.Wait()
}

// Close releases resources held by this loop before eviction or shutdown.
// It waits for background goroutines (reflection, learning, epistemic hooks)
// to finish, then marks the loop as inactive. Safe to call multiple times
// (idempotent). Does NOT close shared resources (LLM client, tool registry,
// security) — those are owned by the daemon and shared via ConfigSnapshot.
func (l *AgentLoop) Close() {
	if l == nil {
		return
	}
	l.wg.Wait()
	// Tear down the hook.async_rewake consumer (no-op when never armed).
	l.stopRewake()
	l.isActive.Store(false)
	l.closed.Store(true)
}

// triggerLearning runs the JUDGE/DISTILL learning pipeline asynchronously.
// The injectedSkills parameter is a snapshot of the skills surfaced into the
// prompt for this turn; outcomes are recorded against each after the judgment
// is obtained.
func (l *AgentLoop) triggerLearning(ctx context.Context, conv *Conversation, conversationID string, response string, injectedSkills []string) {
	// Build trajectory from conversation
	trajectory := l.buildTrajectory(conv, conversationID, response)
	if len(trajectory.Steps) == 0 {
		return // Nothing to learn from
	}

	// Judge the trajectory
	judgment, err := l.learningPipeline.Judge(ctx, trajectory)
	if err != nil {
		l.logger.Debug("Learning judgment failed", "error", err)
		// Still record outcomes with a nil judgment (neutral) so that
		// injection counts are not inflated without outcome data.
		l.recordSkillOutcomes(injectedSkills, nil, conversationID)
		return
	}

	// Record skill outcomes now that we have a judgment. This happens before
	// the ShouldLearn early-return so outcomes are recorded regardless of
	// whether patterns are distilled.
	l.recordSkillOutcomes(injectedSkills, judgment, conversationID)

	// Only distill if the judgment indicates we should learn
	if !judgment.ShouldLearn {
		l.logger.Debug("Trajectory not suitable for learning",
			"reason", judgment.Reason,
			"quality", judgment.Quality,
		)
		return
	}

	// Distill patterns
	patterns, err := l.learningPipeline.Distill(ctx, trajectory, judgment)
	if err != nil {
		l.logger.Debug("Learning distillation failed", "error", err)
		return
	}

	// Store learned patterns
	for _, pattern := range patterns {
		if err := l.learningPipeline.StorePattern(ctx, pattern); err != nil {
			l.logger.Debug("Failed to store pattern", "error", err)
		}
	}

	if len(patterns) > 0 {
		l.logger.Info("Learned patterns from conversation",
			"conversation", conversationID,
			"patterns", len(patterns),
		)
	}
}

// buildTrajectory constructs a trajectory from the conversation history.
func (l *AgentLoop) buildTrajectory(conv *Conversation, conversationID string, response string) Trajectory {
	messages := conv.GetMessages()

	trajectory := Trajectory{
		ID:        conversationID,
		SessionID: conversationID,
		Domain:    l.classifyDomain(messages),
		Steps:     make([]TrajectoryStep, 0),
		Outcome: TrajectoryOutcome{
			Success:       true, // We only trigger learning on success
			Quality:       0.7,  // Default quality, may be refined by Judge
			TaskCompleted: true,
		},
	}

	// Extract steps from messages
	for _, msg := range messages {
		switch msg.Role {
		case llm.RoleUser:
			trajectory.Steps = append(trajectory.Steps, TrajectoryStep{
				Action:  "user_input",
				Input:   msg.Content,
				Success: true,
			})
		case llm.RoleAssistant:
			trajectory.Steps = append(trajectory.Steps, TrajectoryStep{
				Action:  "assistant_response",
				Output:  msg.Content,
				Success: true,
			})
		}
	}

	return trajectory
}

// classifyDomain determines the domain of a conversation based on content.
func (l *AgentLoop) classifyDomain(messages []llm.ChatMessage) string {
	var text strings.Builder
	for _, msg := range messages {
		text.WriteString(" " + msg.Content)
	}

	// Simple keyword-based classification
	codeKeywords := []string{"code", "function", "class", "variable", "bug", "compile", "syntax"}
	planningKeywords := []string{"plan", "step", "strategy", "approach", "design"}
	debuggingKeywords := []string{"debug", "fix", "issue", "problem", "crash", "error"}

	switch {
	case containsAnyKeyword(text.String(), codeKeywords):
		return "code"
	case containsAnyKeyword(text.String(), debuggingKeywords):
		return "debugging"
	case containsAnyKeyword(text.String(), planningKeywords):
		return "planning"
	default:
		return "general"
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
