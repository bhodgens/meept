package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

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
