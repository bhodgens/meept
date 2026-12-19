package agent

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/bhodgens/meept/internal/agent/prompts"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/tools"
)

const verificationNudge = `NOTE: You just made 3+ file-modifying changes. Before writing your final summary, verify your work: run the tests, execute the code, check the output. You cannot self-assign PARTIAL by listing caveats — either verify or report what could not be verified.`

// Compile-time interface check.
var _ PrepareNextTurnHook = (*VerificationAutoTrigger)(nil)

// VerifierSpawner is the interface the hook needs to spawn an independent
// verifier subagent. AgentLoop implements this.
type VerifierSpawner interface {
	SpawnVerifier(ctx context.Context, prompt string, modelRef string) (string, error)
}

// VerificationAutoTrigger is a PrepareNextTurnHook that injects a verification
// nudge message when the tracked file-modifying tool call count reaches the
// configured threshold. When a VerifierSpawner is available, it also spawns an
// independent adversarial verifier and handles FAIL verdicts with a fix loop.
type VerificationAutoTrigger struct {
	tracker  *VerificationTracker
	config   VerificationConfig
	spawner  VerifierSpawner // nil = nudge-only mode
	fixCount int             // tracks fix loop iterations within a session

	// spec is the owning AgentSpec; its EscalationModel drives the
	// fix-loop-exhaustion escalation decision (D1: per-agent config).
	// Nil until SetAgentSpec is called; nil means escalation disabled.
	spec *AgentSpec
	// resolver resolves the escalation target to a usable model ref.
	// Nil until SetResolver is called; nil with a configured target
	// degrades to the legacy user-escalation path.
	resolver ModelResolver
	// pendingEscalation holds the most recent Escalate=true decision from
	// fix-loop exhaustion (leaf 04's consumption seam).
	pendingEscalation *EscalationDecision

	// baseModelRef mirrors the last non-escalated verifier model ref seen
	// (h.config.EffectiveModel), used as the bus payload's from_model so
	// the event reports the model the agent was running BEFORE escalation.
	baseModelRef string
	// --- Leaf 04 seams (set at the loop wiring site; all nil-safe) ---
	// overrideApplier arms the loop's SetPersistentModelOverride (R1: the
	// escalated model gets the FULL max_fix_loops budget; one-shot would
	// grant exactly one turn).
	overrideApplier func(modelRef string)
	// escalatedModelRef mirrors the persistent override this hook armed, so
	// ClearEscalation only clears/logs what it actually set.
	escalatedModelRef string
	// clearOverride clears the loop's model override (AgentLoop.
	// ClearModelOverride) on fresh-turn detection; nil (unset) skips.
	clearOverride func()
	// publishEvent publishes one bus event (TopicAgentModelEscalated);
	// nil (unset) skips the bus event — escalation still functions.
	publishEvent EventPublisher
	// agentIDSource supplies the agent id for bus payloads; nil → "".
	agentIDSource AgentIDSource

	// --- L6 verdict-emission seams (set at the loop wiring site; nil =
	// the hook stays non-emitting, byte-identical to the pre-L6 posture) ---
	// verdicts publishes the adversarial PASS/FAIL/PARTIAL verdict onto
	// the collector's step.review_completed lane.
	verdicts ReviewVerdictPublisher
	// taskIDSource supplies the parent task id when the loop runs a task
	// turn (currentTaskID); nil → "" (the row rides trace/step only).
	taskIDSource func() string
}

// NewVerificationAutoTrigger wires a tracker and verification config into a
// hook ready for registration with the HookRegistry.
func NewVerificationAutoTrigger(tracker *VerificationTracker, config VerificationConfig) *VerificationAutoTrigger {
	return &VerificationAutoTrigger{tracker: tracker, config: config}
}

// SetSpawner sets the verifier spawner for full adversarial verification.
// When nil, the hook operates in nudge-only mode.
func (h *VerificationAutoTrigger) SetSpawner(s VerifierSpawner) {
	if s != nil {
		h.spawner = s
	}
}

// SetAgentSpec attaches the owning AgentSpec so the hook can consult
// EscalationModel at fix-loop exhaustion. Nil (or typed-nil) input is a
// no-op per repo setter rules.
func (h *VerificationAutoTrigger) SetAgentSpec(spec *AgentSpec) {
	if h != nil && spec != nil {
		h.spec = spec
	}
}

// SetResolver attaches the model resolver used to resolve the escalation
// target. Nil (or a typed-nil carrier) is a no-op per repo setter rules;
// without a resolver the escalation decision degrades to the legacy
// user-escalation path.
func (h *VerificationAutoTrigger) SetResolver(resolver ModelResolver) {
	if h != nil && resolver != nil {
		h.resolver = resolver
	}
}

// SetOverrideApplier attaches the loop seam that arms the PERSISTENT model
// override (AgentLoop.SetPersistentModelOverride) when an escalation
// applies (R1). Nil/typed-nil is a no-op per repo setter rules.
func (h *VerificationAutoTrigger) SetOverrideApplier(applier func(modelRef string)) {
	if h != nil && applier != nil {
		h.overrideApplier = applier
	}
}

// SetClearOverride attaches the loop seam that clears the model override
// (AgentLoop.ClearModelOverride) on fresh-turn detection. Nil/typed-nil is
// a no-op per repo setter rules.
func (h *VerificationAutoTrigger) SetClearOverride(clear func()) {
	if h != nil && clear != nil {
		h.clearOverride = clear
	}
}

// SetEventPublisher attaches the bus publisher used for
// TopicAgentModelEscalated events. Nil/typed-nil is a no-op per repo setter
// rules; without a publisher the escalation still applies, just without the
// bus event.
func (h *VerificationAutoTrigger) SetEventPublisher(publish EventPublisher) {
	if h != nil && publish != nil {
		h.publishEvent = publish
	}
}

// SetAgentIDSource attaches the agent-id source used in bus payloads.
// Nil/typed-nil is a no-op per repo setter rules.
func (h *VerificationAutoTrigger) SetAgentIDSource(source AgentIDSource) {
	if h != nil && source != nil {
		h.agentIDSource = source
	}
}

// SetReviewVerdictEmitter attaches the L6 verdict-emission seam (the
// daemon's ReviewManager, propagated registry -> loops -> hook).
// Nil/typed-nil is a no-op per repo setter rules; unset means parsed
// adversarial verdicts stay unpublished (byte-identical pre-L6).
func (h *VerificationAutoTrigger) SetReviewVerdictEmitter(pub ReviewVerdictPublisher) {
	if h != nil && pub != nil {
		h.verdicts = pub
	}
}

// SetTaskIDSource attaches the loop seam supplying the parent task id for
// emitted verdict payloads (AgentLoop.currentTaskID under its mutex).
// Nil/typed-nil is a no-op; unset emits task_id "".
func (h *VerificationAutoTrigger) SetTaskIDSource(source func() string) {
	if h != nil && source != nil {
		h.taskIDSource = source
	}
}

// adversarialJudgeAgentID is the stable identity of the ephemeral verifier
// subloop on the verdict lane. It is NOT a registry agent (SpawnVerifier
// builds a throwaway child loop), so the judge-agent id names the role
// rather than pretending a registry agent graded the work; the judge
// MODEL is the real serving ref, carried separately.
const adversarialJudgeAgentID = "adversarial-verifier"

// emitAdversarialVerdict publishes one parsed adversarial verdict to the
// collector lane (L6). Identities reflect the ACTUAL judging context:
// judge = the ephemeral verifier (agent role id + the real verifier model
// ref passed to SpawnVerifier), reviewed = the executing agent's loop
// (agent id from the loop seam, model ref from the turn state, blame
// join through the step-job trace when the ctx carries one). Unknown
// verdicts never emit (nothing was graded). A FAIL inside the fix budget
// is non-final — the fix loop's re-verification supersedes it (L7
// final-only rollups must not double-count); PASS/PARTIAL and an
// exhausted-fix FAIL are final for the hook lane.
func (h *VerificationAutoTrigger) emitAdversarialVerdict(ctx context.Context, state TurnState, verdict Verdict, checks []CheckResult, verifierModelRef string, failTerminal bool) {
	if h == nil || h.verdicts == nil {
		return
	}
	if verdict != VerdictPass && verdict != VerdictPartial && verdict != VerdictFail {
		return // VerdictUnknown grades nothing — honesty over invented rows.
	}
	var agentID string
	if h.agentIDSource != nil {
		agentID = h.agentIDSource()
	}
	var taskID string
	if h.taskIDSource != nil {
		taskID = h.taskIDSource()
	}
	// The step-job lane stamps "stp-"+stepID on the turn ctx
	// (stepJobTraceContext); recover the step id from it so the row
	// binds to the step the way the step-review lane's rows do. An
	// interactive turn's trace is NOT step-scoped — keep it on the
	// payload's trace_id only (never a fabricated step binding).
	trace := TraceIDFromContext(ctx)
	stepID := ""
	if strings.HasPrefix(trace, "stp-") {
		stepID = strings.TrimPrefix(trace, "stp-")
	}
	var status ReviewStatus
	switch verdict {
	case VerdictPass:
		status = ReviewApproved
	case VerdictPartial:
		status = ReviewApproved // pass-with-warning: defect rows, no pass row
	default:
		status = ReviewRejected
	}
	result := &ReviewResult{
		Status:     status,
		Feedback:   fmt.Sprintf("adversarial verification verdict: %s (%d checks)", verdict, len(checks)),
		Confidence: adversarialVerdictConfidence(verdict, checks),
		ReviewerID: adversarialJudgeAgentID,
		Verdicts:   adversarialReviewVerdicts(verdict, checks, adversarialVerdictConfidence(verdict, checks)),
	}
	h.verdicts.PublishReviewVerdictFromProducer(stepID, taskID, result, 0, ReviewVerdictSource{
		Source:          ReviewSourceVerificationHook,
		ReviewedAgentID: agentID,
		ReviewedModelID: state.ModelRef,
		JudgeModelID:    verifierModelRef,
		TraceID:         trace,
		NonFinal:        verdict == VerdictFail && !failTerminal,
	})
}

// adversarialVerdictConfidence derives the row confidence: the share of
// executed checks that agreed with the verdict (a PASS with 5/5 checks
// is 1.0; a PARTIAL with 1 of 5 failing is 0.8). No checks parsed =>
// 0.5 — the verdict line alone is weaker evidence than a check matrix.
func adversarialVerdictConfidence(verdict Verdict, checks []CheckResult) float64 {
	if len(checks) == 0 {
		return 0.5
	}
	failed := 0
	for _, c := range checks {
		if !c.Passed {
			failed++
		}
	}
	switch verdict {
	case VerdictPass:
		return float64(len(checks)-failed) / float64(len(checks))
	default: // FAIL / PARTIAL: the failed share backs the defect row
		return float64(failed) / float64(len(checks))
	}
}

// PrepareNextTurn implements PrepareNextTurnHook. It returns a nudge message
// when verification is enabled, auto-trigger is on, and the threshold is met.
// When a spawner is available, it also runs the verifier and handles FAIL.
func (h *VerificationAutoTrigger) PrepareNextTurn(ctx context.Context, state TurnState) TurnModification {
	// Leaf 04: a pending escalation is consumed HERE, before every other
	// gate — the escalated iteration arrives with an already-snapshotted
	// tracker (Snapshot() reset it at exhaustion), so the ShouldTrigger
	// gate below would never fire again and the escalation would never
	// apply. ApplyEscalation is idempotent; pending==nil falls through.
	// D3: the switch lives in the hook; loop.go only gains wiring.
	if h.pendingEscalation != nil {
		mod := TurnModification{}
		if ApplyEscalation(h, &mod) {
			return mod
		}
	}

	if !h.config.Enabled || !h.config.AutoTrigger {
		return TurnModification{}
	}
	if !h.tracker.ShouldTrigger() {
		return TurnModification{}
	}
	filesChanged := h.tracker.Snapshot()

	// Nudge-only mode (no spawner available).
	if h.spawner == nil {
		nudge := fmt.Sprintf("%s\n\nFiles changed:\n%s", verificationNudge, formatFileList(filesChanged))
		return TurnModification{
			Modified: true,
			ExtraMessages: []llm.ChatMessage{{
				Role:    llm.RoleUser,
				Content: nudge,
			}},
			Reason: "verification auto-trigger (nudge)",
		}
	}

	// Full adversarial verification: spawn verifier, parse verdict, handle FAIL.
	verifierPrompt := prompts.BuildVerifierPrompt(
		"", // agentRole — derived from state if available
		extractTaskDescription(state),
		filesChanged,
		"", // approach — not tracked yet
	)

	// Leaf 04 (D3): during an escalated window the WHOLE fix loop runs
	// escalated — the verifier spawn included (leaf contract: the override
	// applies to the next SpawnVerifier call AND the agent's own fix turn,
	// consistently). Outside the window (fresh turn cleared it) the base
	// ref applies.
	modelRef := h.escalatedModelRef
	if modelRef == "" {
		// Leaf 07 (gate F7/T3): tier-aware resolution — v.Model ->
		// supervisor/judge tier (AgentSpec.SupervisorModel when
		// configured) -> agent model. h.spec is nil until SetAgentSpec,
		// and SupervisorModel is empty unless the agent's AGENT.md
		// frontmatter carries supervisor_model: both cases collapse to
		// the old EffectiveModel behavior (fallback strictly opt-in).
		supervisorTier := ""
		if h.spec != nil {
			supervisorTier = h.spec.SupervisorModel
		}
		modelRef = h.config.EffectiveModelWithTier(state.ModelRef, supervisorTier)
		// Track the base ref so the bus payload's from_model reports the
		// model the agent actually ran before escalation (Contract 4).
		h.baseModelRef = modelRef
	}
	result, err := h.spawner.SpawnVerifier(ctx, verifierPrompt, modelRef)
	if err != nil {
		slog.Warn("verification spawn failed", "error", err)
		// Fall back to nudge on spawn failure.
		nudge := fmt.Sprintf("%s\n\nFiles changed:\n%s", verificationNudge, formatFileList(filesChanged))
		return TurnModification{
			Modified:      true,
			ExtraMessages: []llm.ChatMessage{{Role: llm.RoleUser, Content: nudge}},
			Reason:        "verification auto-trigger (spawn failed, nudge fallback)",
		}
	}

	verdict, checks := ParseVerdict(result)
	switch verdict {
	case VerdictPass:
		slog.Info("verification passed", "checks", len(checks))
		h.fixCount = 0
		h.emitAdversarialVerdict(ctx, state, verdict, checks, modelRef, false)
		return TurnModification{} // continue normally

	case VerdictPartial:
		slog.Info("verification partial", "checks", len(checks))
		h.fixCount = 0
		h.emitAdversarialVerdict(ctx, state, verdict, checks, modelRef, false)
		return TurnModification{} // treat as pass with warning

	case VerdictFail:
		// L6: emit BEFORE handleFail mutates fixCount, computing the
		// terminal flag from the SAME budget handleFail applies, so the
		// row's finality matches whether the fix loop consumes it
		// (non-final, superseded by the re-verify) or exhausts on it
		// (final).
		maxLoops := h.config.MaxFixLoops
		if maxLoops < 1 {
			maxLoops = 3
		}
		h.emitAdversarialVerdict(ctx, state, verdict, checks, modelRef, h.fixCount+1 > maxLoops)
		return h.handleFail(result, checks)

	default: // VerdictUnknown
		slog.Warn("could not parse verification verdict", "output_len", len(result))
		return TurnModification{}
	}
}

// handleFail implements the fix loop: inject verifier findings, loop up to
// MaxFixLoops, then escalate to user.
func (h *VerificationAutoTrigger) handleFail(verifierOutput string, checks []CheckResult) TurnModification {
	maxLoops := h.config.MaxFixLoops
	if maxLoops < 1 {
		maxLoops = 3
	}

	h.fixCount++

	if h.fixCount > maxLoops {
		// Fix loops exhausted — decide escalation (D2: same max_fix_loops
		// variable triggers escalation).
		decision := DecideEscalation(h.spec, h.resolver)
		if decision.Escalate {
			h.pendingEscalation = &decision
			// Q2 (DECISIONS.md): reset fixCount — the escalated model gets
			// its own full max_fix_loops budget.
			h.fixCount = 0
			// Leaf 04: apply the escalation to THIS returned modification —
			// arms the persistent override (R1: full budget), emits the bus
			// event, and tags ModelOverride so applyTurnModification routes
			// it through the loop's SetModelOverride seam this same
			// iteration. The hook's early path above is the second consumer
			// (harnesses that never apply the returned mod).
			mod := TurnModification{
				Modified: true,
				ExtraMessages: []llm.ChatMessage{{
					Role: llm.RoleUser,
					Content: fmt.Sprintf(
						"Adversarial verification failed after %d fix attempts. All fix attempts are exhausted; this next attempt runs on the escalation model (%s). Treat the verifier findings below as authoritative and resolve them with a fresh approach.\n\nLast verifier output:\n%s",
						maxLoops, decision.ModelRef, verifierOutput,
					),
				}},
				Reason: "verification model escalation",
			}
			ApplyEscalation(h, &mod)
			return mod
		}
		// No escalation model (or resolution failed) — legacy user
		// escalation, byte-identical to the pre-escalation behavior.
		h.fixCount = 0
		return TurnModification{
			Modified: true,
			ExtraMessages: []llm.ChatMessage{{
				Role: llm.RoleUser,
				Content: fmt.Sprintf(
					"Adversarial verification failed after %d fix attempts. Manual review needed.\n\nLast verifier output:\n%s",
					maxLoops, verifierOutput,
				),
			}},
			Reason: "verification escalation",
		}
	}

	// Build fix instruction with check details.
	var checkSummary strings.Builder
	for _, c := range checks {
		if !c.Passed {
			fmt.Fprintf(&checkSummary, "- FAIL: %s\n", c.Name)
			if c.Command != "" {
				fmt.Fprintf(&checkSummary, "  command: %s\n", c.Command)
			}
			if c.Output != "" {
				fmt.Fprintf(&checkSummary, "  output: %s\n", c.Output)
			}
		}
	}

	fixInstruction := fmt.Sprintf(
		"Adversarial verification FAILED (iteration %d/%d). Fix the following issues:\n\n%s\n\nFailed checks:\n%s\nAfter fixing, the verifier will re-check your work.",
		h.fixCount, maxLoops, verifierOutput, checkSummary.String(),
	)

	return TurnModification{
		Modified: true,
		ExtraMessages: []llm.ChatMessage{{
			Role:    llm.RoleUser,
			Content: fixInstruction,
		}},
		Reason: fmt.Sprintf("verification fix loop (%d/%d)", h.fixCount, maxLoops),
	}
}

// extractTaskDescription pulls a task description from the turn state messages.
func extractTaskDescription(state TurnState) string {
	// Use the last user message as the task description.
	for _, msg := range slices.Backward(state.Messages) {
		if msg.Role == llm.RoleUser && msg.Content != "" {
			content := msg.Content
			if len(content) > 500 {
				return content[:500] + "..."
			}
			return content
		}
	}
	return "unknown task"
}

func formatFileList(files []string) string {
	if len(files) == 0 {
		return "  (none tracked)"
	}
	var b strings.Builder
	for _, f := range files {
		b.WriteString("- " + f + "\n")
	}
	return b.String()
}

// -----------------------------------------------------------------------
// SpawnVerifier — AgentLoop implementation of VerifierSpawner
// -----------------------------------------------------------------------

// verifierAllowedTools is the restricted tool set for the verifier subagent.
var verifierAllowedTools = map[string]bool{
	"shell_execute":  true,
	"file_read":      true,
	"file_grep":      true,
	"file_find":      true,
	"list_directory": true,
	"web_fetch":      true,
}

// filteredToolRegistry wraps a ToolRegistry and only exposes allowed tools.
type filteredToolRegistry struct {
	parent  ToolRegistry
	allowed map[string]bool
}

func (r *filteredToolRegistry) Get(name string) tools.Tool {
	if !r.allowed[name] {
		return nil
	}
	return r.parent.Get(name)
}

func (r *filteredToolRegistry) List() []tools.Tool {
	var result []tools.Tool
	for _, t := range r.parent.List() {
		if r.allowed[t.Name()] {
			result = append(result, t)
		}
	}
	return result
}

func (r *filteredToolRegistry) GetDefinitions() []llm.ToolDefinition {
	var result []llm.ToolDefinition
	for _, def := range r.parent.GetDefinitions() {
		if r.allowed[def.Function.Name] {
			result = append(result, def)
		}
	}
	return result
}

// verifierChildOptions builds the LoopOption set for the verifier child
// loop (restricted tools + the adversarial verifier prompt + the parent's
// inherited wiring). Extracted from SpawnVerifier so the inheritance
// contract (hook registry, resolver, refusal slot) is directly testable.
func (l *AgentLoop) verifierChildOptions(modelRef string) []LoopOption {
	// Create a filtered registry with only read-only tools.
	filtered := &filteredToolRegistry{
		parent:  l.registry,
		allowed: verifierAllowedTools,
	}

	// Build verifier config: no verification on the verifier itself,
	// limited iterations, system prompt override.
	verifierConfig := l.config // shallow copy
	verifierConfig.MaxIterations = 20

	// Create child loop with restricted tools.
	// Scopes-3 audit (2026-09-18): the hand-rolled opts list must carry the
	// global refusal_model slot AND the parent's spec, exactly like the
	// bughunt-F5 fix on the session-clone path — otherwise verifier children
	// run with refusal fallback silently off (spec nil + global slot "").
	childOpts := []LoopOption{
		WithLLMChatter(l.llm),
		WithResolver(l.resolver),
		WithToolRegistry(filtered),
		WithSecurityChecker(l.security),
		WithSecurityOrchestrator(l.securityOrch),
		WithLoopLogger(l.logger),
		WithAgentConfig(verifierConfig),
		WithAgentSpec(l.spec),
		WithGlobalRefusalModel(l.globalRefusalModel),
	}
	// Loop-carried group resolution (agent-groups leaf 04 T1, three-site
	// rule site 3: verifier children). The child executes tools and must
	// inherit the parent's group gates exactly like session clones do.
	if res := l.GroupResolution(); res != nil {
		childOpts = append(childOpts, WithGroupResolution(res))
	}
	// Context-assembler seam inheritance (wiring-gap leaf 01-snapshot-seams,
	// three-site rule site 3: verifier children). The child runs its own
	// reasoning cycle over the filtered registry, so it must budget from the
	// same seam as its parent: propagating the armed assembler config plus
	// the tier provider is sufficient -- contextSeamIfEnabled() materializes
	// lazily from that pair, and the LoopSeam pointer itself stays per-loop.
	// Without this the child silently reverted to the static token budgets.
	if l.contextAssemblerSet {
		assemblerCfg := l.contextAssemblerCfg
		childOpts = append(childOpts, func(c *AgentLoop) {
			c.SetContextAssemblerConfig(assemblerCfg)
		})
	}
	if prov := l.tierProvider; prov != nil {
		childOpts = append(childOpts, func(c *AgentLoop) {
			c.SetTierBudgetProvider(prov)
		})
	}
	// piiRestore is deliberately NOT propagated here (documented N/A for
	// site 3, wiring-gap leaf 01): (a) RestoreOutput is session-bounded --
	// tokens were minted under the parent's sessionID and cannot resolve
	// under the child's "verifier-<id>" session; (b) the child's raw output
	// is machine-consumed by ParseVerdict and never reaches the user, so
	// the unmasking lane has no user-facing surface to protect. The parent
	// loop's post-turn pipeline applies the restore lane once on the final
	// response (loop.go ScanOutput choke point).
	// Hook registry inheritance: the verifier child executes tools (the
	// filtered read-only set) and must enforce the same security
	// before-tool-call denies, decision gate, and transform hooks as its
	// parent loop. Without it the child ran tools with hookRegistry == nil.
	if l.hookRegistry != nil {
		childOpts = append(childOpts, WithHookRegistry(l.hookRegistry))
	}

	// Use the verifier model if specified.
	if modelRef != "" {
		childOpts = append(childOpts, WithModelRef(modelRef))
	} else {
		childOpts = append(childOpts, WithModelRef(l.modelRef))
	}
	return childOpts
}

// SpawnVerifier implements VerifierSpawner. It creates a child AgentLoop with
// a restricted tool set and the adversarial verifier prompt, runs it, and
// returns the raw output.
func (l *AgentLoop) SpawnVerifier(ctx context.Context, prompt string, modelRef string) (string, error) {
	if l.registry == nil {
		return "", fmt.Errorf("no tool registry available for verifier")
	}

	childOpts := l.verifierChildOptions(modelRef)
	// The adversarial verifier prompt rides the config's system-prompt
	// override slot (verifierChildOptions builds the base config).
	childOpts = append(childOpts, func(c *AgentLoop) {
		c.config.SystemPromptOveride = prompt
	})

	child := NewAgentLoop("verifier-"+l.sessionID, l.workingDir, childOpts...)
	if child == nil {
		return "", fmt.Errorf("failed to create verifier agent loop")
	}

	// Run the verifier with a simple prompt that triggers the system prompt.
	result, err := child.RunOnce(ctx, "Verify the implementation described in your system prompt.", "verifier")
	if err != nil {
		return "", fmt.Errorf("verifier run failed: %w", err)
	}

	return result, nil
}
