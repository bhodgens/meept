package lifecycle

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/selfimprove"
	"github.com/bhodgens/meept/internal/skills"
	"github.com/bhodgens/meept/internal/util/markdown"
)

// patternPromotionRecencyWindow is the maximum age of a learned pattern to be
// considered for promotion to a skill. Patterns older than this are considered
// stale and skipped.
const patternPromotionRecencyWindow = 14 * 24 * time.Hour // 14 days

// maxPendingEvolverPlans caps how many skill-evolution plans may sit in
// pending_approval at once. A machine proposer must never bury the human
// approval surface: once the operator's queue hits this ceiling, further
// proposals are skipped (logged) until the queue is drained. Sized so a
// single cycle's realistic proposal volume (~44 observed live) fits under
// the cap while a multi-cycle pile-up cannot.
const maxPendingEvolverPlans = 50

// llmChatter is the narrow interface the evolver needs for LLM calls. Both
// *llm.Client and llm.Chatter satisfy it; we accept the interface so tests
// can inject a mock without constructing a full *llm.Client.
type llmChatter interface {
	Chat(ctx context.Context, messages []llm.ChatMessage, opts ...llm.ChatOption) (*llm.Response, error)
}

// ReflectionProposal is a skill-change proposal from the agent's per-turn
// reflection system. We define our own copy here (rather than importing
// internal/agent) to avoid an import cycle: the agent package already
// imports internal/skills/lifecycle transitively. The daemon package
// constructs a tiny adapter (reflectionProposerAdapter) that converts
// agent.ReflectionProposal values to this type at the boundary.
type ReflectionProposal struct {
	Type          string  // skill_create | skill_update | n8n_promote (others are ignored)
	Target        string  // skill name (for skill_update) or new skill name (for skill_create)
	Change        string  // full SKILL.md content for the new/updated skill; n8n Workflow SDK code for n8n_promote
	Justification string  // human-readable rationale surfacing in EvolutionProposal.Rationale
	Confidence    float64 // [0,1]; proposals below MinProposalConfidence are filtered
}

// ReflectionProposer drains pending reflection proposals. The daemon wires
// this to *agent.ReflectionCollector via an adapter; tests use a stub.
type ReflectionProposer interface {
	DrainPending() ([]ReflectionProposal, error)
}

// Evolver is the closed-loop skill evolution engine. On each RunCycle it runs
// three passes:
//
//   - Pass A (refine): for each skill with enough injections, ask the LLM how
//     to improve it. Verified improvements are applied (or turned into plans).
//   - Pass B (promote): for each active learned pattern meeting confidence and
//     usage thresholds that is NOT already covered by an existing skill, create
//     a new skill. Verified creates are applied (or planned).
//   - Pass C (prune): for each low-performing skill, propose archiving it.
//     Verified archives are applied (or planned).
//
// Every proposal passes through the Verifier before being applied. When
// AutoApply is false (the default), proposals become plans via the plan manager
// instead of being applied directly.
type Evolver struct {
	usage         UsageTracker
	learning      *selfimprove.LearningPipeline
	writer        *Writer
	registry      *skills.Registry
	capIndex      *skills.CapabilityIndex
	verifier      *Verifier
	llmClient     llmChatter
	planMgr       *plan.PlanManager      // nullable — when nil + AutoApply=false, proposals are just recorded
	proposer      ReflectionProposer     // nullable — when set, Pass A drains it at cycle start
	traceProvider TraceProvider          // nullable — when nil, Pass A prompts carry no execution traces
	wiki          *selfimprove.WikiStore // nullable — when nil, Pass A prompts carry no wiki context and the impact ledger is not written
	cfg           config.SkillsEvolverConfig
	logger        *slog.Logger
}

// EvolverOption configures an Evolver at construction time.
type EvolverOption func(*Evolver)

// WithReflectionProposer injects a proposal source for Pass A consumption. When
// set, Pass A drains pending reflection proposals at the start of each cycle
// and routes each one (above MinProposalConfidence) through the verifier as
// either a ProposalCreate (skill_create) or ProposalRefine (skill_update).
// Unknown types are logged and skipped. Nil is a no-op (graceful degradation).
func WithReflectionProposer(p ReflectionProposer) EvolverOption {
	return func(e *Evolver) {
		if p != nil {
			e.proposer = p
		}
	}
}

// NewEvolver constructs an Evolver from the supplied components. The verifier
// must be non-nil — every proposal passes through it. The learning pipeline,
// writer, registry, capability index, plan manager, and LLM client may be nil
// (the evolver gracefully degrades when a pass's dependencies are missing).
func NewEvolver(
	usage UsageTracker,
	learning *selfimprove.LearningPipeline,
	writer *Writer,
	registry *skills.Registry,
	capIndex *skills.CapabilityIndex,
	verifier *Verifier,
	llmClient llmChatter,
	planMgr *plan.PlanManager,
	cfg config.SkillsEvolverConfig,
	logger *slog.Logger,
	opts ...EvolverOption,
) *Evolver {
	if logger == nil {
		logger = slog.Default()
	}
	e := &Evolver{
		usage:     usage,
		learning:  learning,
		writer:    writer,
		registry:  registry,
		capIndex:  capIndex,
		verifier:  verifier,
		llmClient: llmClient,
		planMgr:   planMgr,
		cfg:       cfg,
		logger:    logger.With("component", "skill-evolver"),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(e)
		}
	}
	return e
}

// RunCycle executes one full evolution cycle: refine, promote, prune. Returns
// an EvolutionReport with per-disposition counts and full proposal details.
// A nil report is never returned — even on total failure a report with zero
// counts is returned alongside the error.
func (e *Evolver) RunCycle(ctx context.Context) (*EvolutionReport, error) {
	report := &EvolutionReport{Details: []EvolutionProposal{}}

	// Pass A: refine existing skills.
	e.passARefine(ctx, report)

	// Pass B: promote learned patterns to skills.
	e.passBPromote(ctx, report)

	// Pass C: prune low-performing skills.
	e.passCPrune(ctx, report)

	// Pass D: fill coverage gaps from low-match queries.
	e.passDFillGap(ctx, report)

	// Retention: age out stale sink plans so the evolver plan store cannot
	// grow unbounded (evolver decision brief 2026-10-22, item 4). Runs after
	// the proposal passes so this cycle's fresh plans (UpdatedAt=now) are
	// never eligible. Best-effort: a retention error is logged, never fails
	// the cycle.
	//
	// The retention pass uses its OWN short-lived context, NOT the cycle's:
	// by the time the proposal passes finish (~9 min of LLM calls), the
	// cycle context has typically expired, so PruneStalePlans' store reads
	// failed with "context deadline exceeded" and the prune never ran
	// (observed live 2026-10-23). A fresh 30s budget is ample for the
	// indexed state scans and bounded deletes.
	if e.planMgr != nil && e.cfg.PlanRetentionDays > 0 {
		rctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		deleted, cancelled, rerr := e.planMgr.PruneStalePlans(rctx, e.cfg.PlanRetentionDays)
		cancel()
		if rerr != nil {
			e.logger.Warn("evolver retention pass reported errors",
				"deleted", deleted, "cancelled", cancelled, "error", rerr)
		} else if deleted > 0 || cancelled > 0 {
			e.logger.Info("evolver retention pass pruned sink plans",
				"deleted", deleted, "cancelled", cancelled,
				"retention_days", e.cfg.PlanRetentionDays)
		}
	}

	e.logger.Info("evolution cycle complete",
		"refined", report.Refined,
		"promoted", report.Promoted,
		"pruned", report.Pruned,
		"gaps", report.Gaps,
		"skipped", report.Skipped,
		"rejected", report.Rejected,
		"planned", report.Planned,
	)

	return report, nil
}

// ---------------------------------------------------------------------------
// Pass A: Refine existing skills
// ---------------------------------------------------------------------------

const refineSystemPrompt = `You are a skill refinement engine for an AI agent platform. Given a skill's current content and its usage statistics, decide whether and how to improve it.

Respond in JSON format:
{
  "action": "improve_skill" | "optimize_description" | "skip",
  "rationale": "brief explanation of why this change is needed",
  "skill": "the full improved SKILL.md content (empty if action is skip)"
}`

// passARefine iterates registered skills and asks the LLM how to improve each
// one that has enough injections to be statistically meaningful. At the very
// start of the pass, it also drains any pending reflection proposals from the
// agent's per-turn reflection queue (when a ReflectionProposer is wired) and
// routes them through the verifier.
func (e *Evolver) passARefine(ctx context.Context, report *EvolutionReport) {
	// Drain reflection proposals first so they are visible in the report even
	// when the LLM-driven refine loop below would skip (e.g., no usage stats).
	if e.proposer != nil {
		pending, err := e.proposer.DrainPending()
		if err != nil {
			e.logger.Warn("pass A: drain reflection proposals failed", "error", err)
		} else {
			for _, p := range pending {
				if p.Confidence < e.cfg.MinProposalConfidence {
					e.logger.Debug("pass A: drop reflection proposal below confidence threshold",
						"target", p.Target,
						"confidence", p.Confidence,
						"threshold", e.cfg.MinProposalConfidence,
					)
					continue
				}
				e.handleReflectionProposal(ctx, report, p)
			}
		}
	}

	if e.usage == nil || e.registry == nil {
		e.logger.Debug("pass A (refine) skipped: usage tracker or registry not configured")
		return
	}

	allStats, err := e.usage.GetAllStats()
	if err != nil {
		e.logger.Warn("pass A: failed to get usage stats", "error", err)
		return
	}

	// Build the shared wiki/trace context ONCE per cycle (not per skill) so
	// every refine prompt in this pass sees the same evidence snapshot. When
	// no wiki and no trace provider are wired the rendered context is empty
	// and prompts stay byte-identical to the pre-wiki behavior.
	wikiCtx := e.loadCycleWikiContext().render()

	for _, skill := range e.registry.List() {
		stats, ok := allStats[skill.Name]
		if !ok || stats == nil {
			continue
		}
		if stats.InjectCount < e.cfg.MinInjections {
			continue
		}

		currentContent := ""
		if skill.Path != "" {
			if content, err := e.writer.ReadSkill(skill.Name); err == nil {
				currentContent = content
			}
		}

		prompt := e.buildRefinePrompt(skill.Name, currentContent, stats, wikiCtx)
		decision, err := e.callLLMJSON(ctx, refineSystemPrompt, prompt)
		if err != nil {
			e.logger.Warn("pass A: LLM call failed for skill",
				"skill", skill.Name, "error", err)
			continue
		}

		action, _ := decision["action"].(string)
		rationale, _ := decision["rationale"].(string)
		improvedContent, _ := decision["skill"].(string)

		if action == "skip" || (action != "improve_skill" && action != "optimize_description") {
			report.Skipped++
			continue
		}

		if improvedContent == "" {
			report.Skipped++
			continue
		}

		proposal := EvolutionProposal{
			Action:           ProposalRefine,
			SkillName:        skill.Name,
			Rationale:        rationale,
			CandidateContent: improvedContent,
		}

		e.processProposal(ctx, report, proposal, currentContent, action, stats)
	}
}

// buildRefinePrompt constructs the user prompt for one Pass A refine call:
// the optional shared wiki/trace context (ledger → index → traces, empty when
// nothing is wired), then the skill's usage stats and current content.
func (e *Evolver) buildRefinePrompt(name, currentContent string, stats *UsageStats, wikiCtx string) string {
	var sb strings.Builder
	if wikiCtx != "" {
		sb.WriteString(wikiCtx)
		if !strings.HasSuffix(wikiCtx, "\n") {
			sb.WriteString("\n")
		}
		sb.WriteString("\n")
	}
	fmt.Fprintf(&sb, "Skill name: %s\n", name)
	fmt.Fprintf(&sb, "Usage stats: inject_count=%d, positive=%d, negative=%d, neutral=%d, effectiveness=%.2f\n",
		stats.InjectCount, stats.PositiveCount, stats.NegativeCount, stats.NeutralCount, stats.Effectiveness)
	sb.WriteString("\n--- Current Skill Content ---\n")
	sb.WriteString(currentContent)
	sb.WriteString("\n\nAnalyze the skill and its usage data. If the effectiveness is low, identify what could be improved. Return the full improved skill content or 'skip' if no change is needed.")
	return sb.String()
}

// handleReflectionProposal converts a drained ReflectionProposal into an
// EvolutionProposal and routes it through processProposal. skill_create
// becomes ProposalCreate (a new skill is written); skill_update becomes
// ProposalRefine (an existing skill is overwritten); n8n_promote becomes
// ProposalPromote (carried to the approval gate; applied by the promotion
// actuator, never by the skill writer — see applyProposal). Other types
// (agent_prompt, project_instruction, prompt_component) are logged and
// skipped — they do not map to skill changes.
//
// The verifyAction passed to processProposal mirrors what Pass A/B/C already
// use: "create_skill" for creates, "improve_skill" for refines.
func (e *Evolver) handleReflectionProposal(ctx context.Context, report *EvolutionReport, p ReflectionProposal) {
	action, verifyAction, ok := mapReflectionType(p.Type)
	if !ok {
		e.logger.Info("pass A: skip reflection proposal with non-skill type",
			"type", p.Type, "target", p.Target)
		return
	}

	// Read current content for the verifier (refines need a baseline to diff
	// against). For creates there is no current content.
	currentContent := ""
	if action == ProposalRefine && e.writer != nil {
		if content, err := e.writer.ReadSkill(p.Target); err == nil {
			currentContent = content
		}
	}

	proposal := EvolutionProposal{
		Action:           action,
		SkillName:        p.Target,
		Rationale:        p.Justification,
		CandidateContent: p.Change,
	}
	e.processProposal(ctx, report, proposal, currentContent, verifyAction, nil)
}

// mapReflectionType converts a reflection proposal type string to the
// corresponding EvolutionProposalAction and verifier action. Returns
// ok=false for types that do not map to skill changes.
func mapReflectionType(reflType string) (action EvolutionProposalAction, verifyAction string, ok bool) {
	switch reflType {
	case "skill_create":
		return ProposalCreate, "create_skill", true
	case "skill_update":
		return ProposalRefine, "improve_skill", true
	case "n8n_promote":
		// Contract C8: promote proposals carry n8n Workflow SDK code in the
		// Change field. The verifier action string "promote_workflow"
		// passes the verifier gate unaltered — no skill-existence
		// verification applies to a workflow promotion (the content rubric
		// judges the code fence as candidate content).
		return ProposalPromote, "promote_workflow", true
	default:
		return "", "", false
	}
}

// ---------------------------------------------------------------------------
// Pass B: Promote learned patterns to skills
// ---------------------------------------------------------------------------

// passBPromote retrieves active learned patterns and promotes those meeting
// confidence and usage thresholds into new skills, provided they are not
// already covered by an existing skill.
func (e *Evolver) passBPromote(ctx context.Context, report *EvolutionReport) {
	if e.learning == nil {
		e.logger.Debug("pass B (promote) skipped: learning pipeline not configured")
		return
	}

	// Pass empty domain string so Retrieve does not filter by domain —
	// "all" is treated as a literal domain match in the Retrieve implementation
	// (internal/selfimprove/learning.go:215), which would exclude patterns from
	// specific domains (code, debugging, planning). Empty string disables the
	// domain filter entirely.
	patterns, err := e.learning.Retrieve(ctx, "", "", 100)
	if err != nil {
		e.logger.Warn("pass B: failed to retrieve patterns", "error", err)
		return
	}

	// Snapshot the set of existing skill names so we can detect collisions
	// when generating candidate names from patterns. Two patterns with similar
	// first 40 chars of description would otherwise produce the same name and
	// the second would silently overwrite the first (or fail dedup). We also
	// track names already proposed in this RunCycle so two novel patterns
	// don't collide with each other within the same pass.
	existingNames := make(map[string]bool)
	if e.registry != nil {
		for _, s := range e.registry.List() {
			existingNames[s.Name] = true
		}
	}
	proposedNames := make(map[string]bool)

	cutoff := time.Now().Add(-patternPromotionRecencyWindow)
	for _, p := range patterns {
		if p.UseCount < e.cfg.PatternPromotionUseCount {
			continue
		}
		if p.Confidence < e.cfg.PatternPromotionConfidence {
			continue
		}
		if p.Status != selfimprove.PatternStatusActive {
			continue
		}
		if p.CreatedAt.Before(cutoff) {
			continue
		}

		// Check if an existing skill already covers this pattern.
		if e.capIndex != nil {
			matches := e.capIndex.MatchWithThreshold(p.Description, 0.7, 1)
			if len(matches) > 0 {
				continue // Already covered.
			}
		}

		skillName := dedupePatternSkillName(patternToSkillName(p), existingNames, proposedNames)
		proposedNames[skillName] = true

		candidateContent := buildSkillFromPatternNamed(p, skillName)
		proposal := EvolutionProposal{
			Action:           ProposalCreate,
			SkillName:        skillName,
			Rationale:        fmt.Sprintf("Promoted from learned pattern (confidence=%.2f, use_count=%d): %s", p.Confidence, p.UseCount, p.Description),
			CandidateContent: candidateContent,
		}

		e.processProposal(ctx, report, proposal, "", "create_skill", nil)
	}
}

// dedupePatternSkillName appends a numeric suffix (-2, -3, ...) to baseName if
// it already exists in existingNames or proposedNames. Cap iterations at 20 to
// avoid pathological loops; if all 20 are taken, returns the last candidate
// (the writer's dedup guard will refuse to overwrite an identical content SHA).
func dedupePatternSkillName(baseName string, existingNames, proposedNames map[string]bool) string {
	if !existingNames[baseName] && !proposedNames[baseName] {
		return baseName
	}
	for i := 2; i <= 20; i++ {
		candidate := fmt.Sprintf("%s-%d", baseName, i)
		if !existingNames[candidate] && !proposedNames[candidate] {
			return candidate
		}
	}
	// All 20 slots taken; return a name that will likely collide and be
	// skipped by the writer's SHA dedup check rather than overwriting.
	return fmt.Sprintf("%s-%d", baseName, 21)
}

// buildSkillFromPatternNamed creates a minimal SKILL.md body from a learned
// pattern using an explicit skill name (typically produced by
// dedupePatternSkillName to avoid collisions). Callers that want the legacy
// behavior of deriving the name from the pattern can call
// patternToSkillName(p) first and pass the result.
func buildSkillFromPatternNamed(p *selfimprove.LearnedPattern, skillName string) string {
	var sb strings.Builder
	sb.WriteString("---\n")
	fmt.Fprintf(&sb, "name: %s\n", skillName)
	sb.WriteString("description: " + p.Description + "\n")
	if len(p.Tags) > 0 {
		sb.WriteString("tags: [" + strings.Join(p.Tags, ", ") + "]\n")
	}
	sb.WriteString("---\n\n")
	sb.WriteString("# " + strings.ToTitle(skillName) + "\n\n")
	sb.WriteString(p.Description + "\n\n")
	sb.WriteString("## Pattern\n\n")
	sb.WriteString(p.Pattern + "\n")
	if len(p.Examples) > 0 {
		sb.WriteString("\n## Examples\n\n")
		for _, ex := range p.Examples {
			sb.WriteString("- " + ex + "\n")
		}
	}
	return sb.String()
}

// patternToSkillName converts a learned pattern into a kebab-case skill name.
func patternToSkillName(p *selfimprove.LearnedPattern) string {
	name := p.Description
	if len(name) > 40 {
		name = name[:40]
	}
	name = strings.ToLower(name)
	name = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, name)
	// Collapse multiple dashes and trim edges.
	for strings.Contains(name, "--") {
		name = strings.ReplaceAll(name, "--", "-")
	}
	name = strings.Trim(name, "-")
	if name == "" {
		name = "promoted-skill"
	}
	if p.Domain != "" {
		name = p.Domain + "-" + name
	}
	return name
}

// ---------------------------------------------------------------------------
// Pass C: Prune low-performing skills
// ---------------------------------------------------------------------------

// passCPrune identifies skills with effectiveness below the configured
// threshold and proposes archiving them.
func (e *Evolver) passCPrune(ctx context.Context, report *EvolutionReport) {
	if e.usage == nil {
		e.logger.Debug("pass C (prune) skipped: usage tracker not configured")
		return
	}

	lowPerformers, err := e.usage.GetLowPerformers(e.cfg.MinEffectiveness, ArchiveMinInjections)
	if err != nil {
		e.logger.Warn("pass C: failed to get low performers", "error", err)
		return
	}

	for _, stats := range lowPerformers {
		// Stale-target guard (evolver decision brief 2026-10-22): the usage
		// tracker can hold stats for skills whose directories are already
		// gone. Proposing an archive for such a skill is guaranteed to fail
		// at apply time with skills.ErrSkillNotFound - this is exactly why
		// every one of the 252 recorded applications failed. Skip before
		// spending a verifier LLM call or minting a doomed plan.
		if e.writer != nil && !e.writer.SkillExists(stats.SkillName) {
			e.logger.Debug("pass C: skipping archive proposal for skill absent from disk",
				"skill", stats.SkillName)
			report.Skipped++
			continue
		}

		currentContent := ""
		if e.writer != nil {
			if content, err := e.writer.ReadSkill(stats.SkillName); err == nil {
				currentContent = content
			}
		}

		proposal := EvolutionProposal{
			Action:           ProposalArchive,
			SkillName:        stats.SkillName,
			Rationale:        fmt.Sprintf("Low effectiveness %.2f over %d injections", stats.Effectiveness, stats.InjectCount),
			CandidateContent: "",
		}

		e.processProposal(ctx, report, proposal, currentContent, "archive_skill", stats)
	}
}

// ---------------------------------------------------------------------------
// Proposal processing (shared by all three passes)
// ---------------------------------------------------------------------------

// processProposal is the central decision-and-apply pipeline shared by all
// three passes. It routes every proposal through the verifier, then either
// applies it (AutoApply=true) or creates a plan (AutoApply=false).
//
// usage carries the skill's aggregate usage statistics. It is REQUIRED for
// archive proposals (the usage gate judges these stats, with the threshold
// single-sourced from e.cfg.MinEffectiveness) and nil for refine/create
// proposals, which the content rubric judges — the content path needs no
// usage input.
func (e *Evolver) processProposal(ctx context.Context, report *EvolutionReport, proposal EvolutionProposal, currentContent, verifyAction string, usage *UsageStats) {
	// bughunt 2026-11-07 agent-fixes F-G: user-locked skills are skipped at
	// proposal time, not merely refused at apply time. The origin guard
	// (config-tools F-4) made overwrite a PERMANENT refusal class, but the
	// retry loop around it was never updated: every cycle re-ran the
	// verifier LLM call, re-refused, and re-wrote the candidate sidecar
	// forever, with no acknowledge path. An on-disk `origin: user` stamp
	// means "user-locked, stop proposing" until a human re-authorizes.
	if e.writer != nil && proposal.SkillName != "" {
		lockContent := currentContent
		if lockContent == "" {
			if disk, err := e.writer.ReadSkill(proposal.SkillName); err == nil {
				lockContent = disk
			}
		}
		if skillFileOrigin([]byte(lockContent)) == OriginUser {
			e.userLocked(report, proposal)
			return
		}
	}

	// Route through the verifier gate.
	verifyReq := VerifyRequest{
		Action:           verifyAction,
		SkillName:        proposal.SkillName,
		CandidateContent: proposal.CandidateContent,
		CurrentContent:   currentContent,
		EvidenceSummary:  proposal.Rationale,
	}
	if verifyAction == "archive_skill" {
		if usage != nil {
			verifyReq.UsageGate = &UsageGateInput{
				Stats:            usage,
				MinEffectiveness: e.cfg.MinEffectiveness,
			}
		}
		// usage == nil here would leave the gate without stats; verifyUsage
		// then degrades to zero stats, which fails the injection minimum —
		// fail-closed, never a silent rubber-stamp.
	}

	vr, err := e.verifier.Verify(ctx, verifyReq)
	if err != nil {
		e.logger.Warn("verifier error, skipping proposal",
			"skill", proposal.SkillName, "error", err)
		report.Skipped++
		proposal.VerifierResult = nil
		report.Details = append(report.Details, proposal)
		return
	}

	proposal.VerifierResult = vr

	// Record the verdict (accept or reject) in the skill-impact ledger. The
	// verifier-error branch above returns before this point, so failed
	// verifications record nothing. Wiki nil ⇒ no-op.
	e.appendSkillImpact(verifyAction, proposal, vr)

	if vr.Action != ActionAccept {
		report.Rejected++
		report.Details = append(report.Details, proposal)
		e.logger.Info("proposal rejected by verifier",
			"skill", proposal.SkillName,
			"action", proposal.Action,
			"score", vr.Score,
			"reasons", vr.Reasons,
		)
		return
	}

	// Verifier accepted — apply or plan.
	if e.cfg.AutoApply {
		if err := e.applyProposal(ctx, proposal); err != nil {
			e.logger.Error("failed to apply proposal",
				"skill", proposal.SkillName, "action", proposal.Action, "error", err)
			report.Skipped++
		} else {
			e.incrementActionCount(report, proposal.Action)
		}
	} else {
		// AutoApply disabled: create a plan (if plan manager is available).
		if e.planMgr != nil {
			planTitle := fmt.Sprintf("Skill evolution: %s %s", proposal.Action, proposal.SkillName)
			// Dedupe against an already-open plan for the SAME proposal
			// (title = action + skill). The evolver re-runs on a schedule
			// and re-proposes the same low-performing skills every cycle;
			// without this check a proposal that sits at the human gate
			// for N cycles produces N duplicate pending plans (observed
			// live: 639 pending copies of ~36 proposals, 2026-10-22).
			if dup, derr := e.planMgr.HasOpenPlanWithTitle(ctx, planTitle); derr != nil {
				e.logger.Warn("evolver dedupe check failed; skipping proposal to be safe",
					"skill", proposal.SkillName, "error", derr)
				report.Skipped++
				return
			} else if dup {
				e.logger.Info("open evolver plan already exists; skipping duplicate proposal",
					"skill", proposal.SkillName, "action", string(proposal.Action))
				report.Skipped++
				report.Details = append(report.Details, proposal)
				return
			}
			// Hard ceiling on the pending queue: a machine proposer must
			// never bury the human approval surface. Once the cap is
			// reached, further proposals are recorded as skipped until
			// the operator drains the queue.
			if pending, cerr := e.planMgr.CountPlansByState(ctx, plan.StatePendingApproval, maxPendingEvolverPlans+1); cerr != nil {
				e.logger.Warn("evolver pending-count check failed; skipping proposal to be safe",
					"skill", proposal.SkillName, "error", cerr)
				report.Skipped++
				return
			} else if pending >= maxPendingEvolverPlans {
				e.logger.Warn("evolver pending-plan cap reached; skipping proposal",
					"skill", proposal.SkillName, "cap", maxPendingEvolverPlans)
				report.Skipped++
				report.Details = append(report.Details, proposal)
				return
			}
			planDesc := proposal.Rationale
			if proposal.CandidateContent != "" {
				planDesc += "\n\nCandidate content:\n" + proposal.CandidateContent
			}
			if created, perr := e.planMgr.CreatePlan(ctx, planTitle, planDesc, "", "", ""); perr != nil {
				e.logger.Error("failed to create plan for proposal",
					"skill", proposal.SkillName, "error", perr)
				report.Skipped++
			} else {
				// Stamp evolver provenance (origin + proposal id + action)
				// so the approval actuator can identify machine-originated
				// plans and dispatch the right skill action.
				StampEvolverPlan(created, evolverProposalID(proposal), string(proposal.Action))
				// Move the plan draft → pending_approval so it actually
				// reaches the human gate: ApprovePlan's conditional
				// transition requires pending_approval, and a plan left in
				// draft is invisible to the approval surface (the plan
				// would sit in draft forever, unapprovable).
				if serr := e.planMgr.SubmitPlan(ctx, created.ID); serr != nil {
					e.logger.Error("failed to submit plan for approval",
						"skill", proposal.SkillName, "plan_id", created.ID, "error", serr)
					report.Skipped++
				} else {
					e.logger.Info("evolver plan submitted for approval",
						"plan_id", created.ID, "skill", proposal.SkillName,
						"action", string(proposal.Action))
					report.Planned++
				}
			}
		} else {
			// No plan manager: record as "would have created plan" without applying.
			e.logger.Info("auto-apply disabled and no plan manager; recording proposal without applying",
				"skill", proposal.SkillName, "action", proposal.Action)
			report.Planned++
		}
	}

	report.Details = append(report.Details, proposal)
}

// ---------------------------------------------------------------------------
// Pass D: Fill coverage gaps
// ---------------------------------------------------------------------------

// passDFillGap mines low-match queries (queries that recurred without matching
// any existing skill) and proposes new skills to cover them. Uses a type
// assertion on the UsageTracker to gracefully degrade when the runtime tracker
// doesn't support low-match recording.
func (e *Evolver) passDFillGap(ctx context.Context, report *EvolutionReport) {
	if e.usage == nil {
		return
	}
	lowMatchTracker, ok := e.usage.(interface {
		GetLowMatchQueries(context.Context, float64, int) ([]LowMatchQuery, error)
	})
	if !ok {
		e.logger.Debug("pass D: usage tracker does not support GetLowMatchQueries; gap analysis skipped")
		return
	}
	gaps, err := lowMatchTracker.GetLowMatchQueries(ctx, 0.5, 50)
	if err != nil {
		e.logger.Warn("pass D: low-match query fetch failed", "error", err)
		return
	}
	if len(gaps) == 0 {
		e.logger.Debug("pass D: no coverage gaps detected")
		return
	}
	analyzer := NewGapAnalyzer()
	for _, p := range analyzer.Propose(ctx, gaps) {
		result, err := e.verifier.Verify(ctx, VerifyRequest{
			Action:           string(p.Action),
			SkillName:        p.SkillName,
			CandidateContent: p.CandidateContent,
			EvidenceSummary:  p.Rationale,
		})
		if err != nil {
			e.logger.Warn("pass D: verifier error", "skill", p.SkillName, "error", err)
			report.Skipped++
			report.Details = append(report.Details, p)
			continue
		}
		p.VerifierResult = result
		if result.Action == ActionAccept {
			if e.cfg.AutoApply {
				if err := e.applyProposal(ctx, p); err != nil {
					e.logger.Error("pass D: failed to apply gap proposal",
						"skill", p.SkillName, "error", err)
					report.Skipped++
				} else {
					report.Gaps++
				}
			} else {
				report.Planned++
			}
		} else {
			report.Rejected++
		}
		report.Details = append(report.Details, p)
	}
}

// userLocked records the F-G skip: a proposal against a skill stamped
// `origin: user` is dropped before the verifier runs. Reported as a skip
// with a detail line so the cycle report shows WHY the skill never
// evolves, without the per-cycle LLM + sidecar churn.
func (e *Evolver) userLocked(report *EvolutionReport, proposal EvolutionProposal) {
	proposal.Rationale = proposal.Rationale + " [skipped: skill is user-locked (origin: user); re-authorize by editing the stamp]"
	proposal.VerifierResult = nil
	report.Skipped++
	report.Details = append(report.Details, proposal)
	e.logger.Info("evolver: proposal skipped for user-locked skill",
		"skill", proposal.SkillName, "action", proposal.Action)
}

// incrementActionCount bumps the appropriate report counter for a
// successfully applied proposal.
func (e *Evolver) incrementActionCount(report *EvolutionReport, action EvolutionProposalAction) {
	switch action {
	case ProposalRefine:
		report.Refined++
	case ProposalCreate:
		report.Promoted++
	case ProposalArchive:
		report.Pruned++
	}
}

// applyProposal writes or archives the skill on disk. For refine and create,
// it calls Writer.WriteSkill (which snapshots + dedup-checks + writes), then
// re-parses and registers the skill so it is immediately discoverable. For
// archive, it calls Writer.ArchiveSkill.
func (e *Evolver) applyProposal(ctx context.Context, proposal EvolutionProposal) error {
	switch proposal.Action {
	case ProposalRefine, ProposalCreate, ProposalFillGap:
		if e.writer == nil {
			return fmt.Errorf("evolver: writer not configured")
		}
		if err := e.writer.WriteSkillWithOrigin(proposal.SkillName, proposal.CandidateContent, OriginEvolver); err != nil {
			return fmt.Errorf("evolver: write skill %s: %w", proposal.SkillName, err)
		}
		// Re-parse and register so the skill is immediately discoverable.
		if e.registry != nil {
			skillPath := e.writer.skillPath(proposal.SkillName)
			if parsed, err := skills.ParseSkillFile(skillPath); err == nil {
				e.registry.Register(parsed)
			} else {
				e.logger.Warn("failed to re-parse written skill",
					"skill", proposal.SkillName, "error", err)
			}
		}
		return nil

	case ProposalArchive:
		if e.writer == nil {
			return fmt.Errorf("evolver: writer not configured")
		}
		if err := e.writer.ArchiveSkill(proposal.SkillName); err != nil {
			return fmt.Errorf("evolver: archive skill %s: %w", proposal.SkillName, err)
		}
		return nil

	case ProposalPromote:
		// Defense (contract C8 / leaf 08): a promote_workflow plan is
		// executed by the n8n promotion actuator
		// (internal/integrations/n8n/promotion, wired in the approval
		// bridge), never by the skill Writer. Reaching this path means
		// the bridge dispatch is missing its promote branch — fail
		// loudly instead of silently writing Workflow SDK code as a
		// SKILL.md file.
		return fmt.Errorf("evolver: action %q is handled by the n8n promotion actuator, not the skill writer; refusing to write a skill file", proposal.Action)

	default:
		return fmt.Errorf("evolver: unknown proposal action %q", proposal.Action)
	}
}

// ---------------------------------------------------------------------------
// Approval actuator (leaf 03): applied evolver plan → skill action
// ---------------------------------------------------------------------------

const (
	// metaKeyApplied is the Meta key recording durable application state on
	// the plan file itself (`- applied: <RFC3339 timestamp>`). Reusing the
	// existing `- key: value` Meta block (leaf 01's provenance encoding)
	// keeps application state in the same durable, human-readable file — no
	// sidecar marker, no parallel format.
	metaKeyApplied = "applied"
)

// reAppliedLine matches the applied marker inside a plan file's Meta section
// (`- applied: ...`), consumed with the Meta-section scoping of
// parseEvolverPlanMeta.
var reAppliedLine = regexp.MustCompile(`^-\s+(applied):\s+(.+)$`)

// appliedEvolverProposals is the in-memory applied-proposal registry keyed by
// proposal id (value: action). It closes the same-process idempotency window
// between an application and its durable marker write. Guarded by appliedMu;
// the mutex also keeps concurrent manual + scheduled approvals serialized.
var (
	appliedMu               sync.Mutex
	appliedEvolverProposals = make(map[string]string)
)

// appliedEvolverPlanFromContent reports the applied marker's timestamp value
// from plan.md content, or "" when the plan carries no applied marker.
func appliedEvolverPlanFromContent(content string) string {
	inMeta := false
	scanner := bufio.NewScanner(strings.NewReader(content))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case strings.HasPrefix(line, "## "):
			inMeta = line == "## Meta"
		case inMeta:
			if m := reAppliedLine.FindStringSubmatch(line); m != nil {
				return strings.TrimSpace(m[2])
			}
		}
	}
	return ""
}

// planEvolverProvenance loads the plan file at path and returns its evolver
// provenance and application state. Errors surface read failures verbatim so
// callers can report the offending path.
func planEvolverProvenance(path string) (evolverPlanMeta, string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // caller-supplied plan path
	if err != nil {
		return evolverPlanMeta{}, "", fmt.Errorf("read plan file %s: %w", path, err)
	}
	content := string(data)
	meta := parseEvolverPlanMeta(content)
	if meta.origin != EvolverPlanOrigin {
		return evolverPlanMeta{}, "", fmt.Errorf(
			"plan %s is not an evolver plan (origin %q != %q); refusing to apply",
			filepath.Base(path), meta.origin, EvolverPlanOrigin)
	}
	if meta.proposalID == "" {
		return evolverPlanMeta{}, "", fmt.Errorf(
			"evolver plan %s carries no proposal_id; refusing to apply", filepath.Base(path))
	}
	if meta.action == "" {
		return evolverPlanMeta{}, "", fmt.Errorf(
			"evolver plan %s carries no action; refusing to apply", filepath.Base(path))
	}
	return meta, appliedEvolverPlanFromContent(content), nil
}

// markPlanApplied appends the durable applied marker (`- applied: <ts>`) to
// the plan file's Meta section. Best-effort: the marker is the idempotency
// guard's durable half, so a write failure is reported — but the in-memory
// registry below still dedupes within the process.
func markPlanApplied(path string) error {
	// Serialize the read-modify-write against other plan.md rewriters —
	// most importantly the plan manager's UpdatePlanStatus, which runs
	// concurrently with this actuator inside the same ApprovePlan call
	// (see plan.LockMarkdownWrite for the lost-update this prevents).
	unlock := plan.LockMarkdownWrite(path)
	defer unlock()

	data, err := os.ReadFile(path) //nolint:gosec // caller-supplied plan path
	if err != nil {
		return fmt.Errorf("read plan file for applied marker: %w", err)
	}
	stamped, err := injectMetaLines(string(data), []string{
		"- " + metaKeyApplied + ": " + time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return fmt.Errorf("record applied marker: %w", err)
	}
	// Atomic write (tmp + rename) so a crash mid-write cannot corrupt the
	// plan file — the marker is metadata, but the file also carries the
	// proposal's provenance and description. The scratch name is UNIQUE
	// per call: ApprovePlan runs Synthesize's plan.md rewrite concurrently
	// with this actuator on the SAME file, and a fixed "<path>.tmp" name
	// let the two writers clobber each other's scratch (one rename consumed
	// the other's tmp, so a "successful" marker write landed without the
	// marker).
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("create applied-marker scratch: %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.WriteString(stamped); err != nil {
		tmp.Close()
		os.Remove(tmpPath) //nolint:errcheck // best-effort cleanup after write failure
		return fmt.Errorf("write applied marker: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath) //nolint:errcheck // best-effort cleanup after close failure
		return fmt.Errorf("write applied marker: %w", err)
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil { //nolint:gosec // plan file, user-readable by design
		os.Remove(tmpPath) //nolint:errcheck // best-effort cleanup after chmod failure
		return fmt.Errorf("write applied marker: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		os.Remove(tmpPath) //nolint:errcheck // best-effort cleanup after rename failure
		return fmt.Errorf("commit applied marker: %w", err)
	}
	return nil
}

// registerAppliedEvolverPlan records (proposalID, action) in the in-memory
// applied-proposal registry. Returns false when the entry already existed.
func registerAppliedEvolverPlan(proposalID, action string) bool {
	appliedMu.Lock()
	defer appliedMu.Unlock()
	if applied, ok := appliedEvolverProposals[proposalID]; ok {
		return applied == action
	}
	appliedEvolverProposals[proposalID] = action
	return true
}

// ApplyApprovedPlan applies an approved evolver-origin plan: reads the plan
// file's provenance (origin/proposal_id/action), dispatches by action to the
// tier-resolved Writer (archive per leaf 02; refine/create via the existing
// applyProposal path), and records the application durably on the plan file
// plus in memory so a repeat approval is a nil-error no-op.
//
// Non-evolver plans (no `origin: skill-evolver` Meta line) are rejected —
// human-authored plans can never trigger application. Idempotency is keyed
// on proposal_id, so double-application of an archive (destructive to a live
// skill dir) is impossible on retry.
//
// Every application attempt emits exactly one audit line:
//
//	applied evolver plan <file> action=<a> proposal=<id> result=<ok|err>
func (e *Evolver) ApplyApprovedPlan(planPath string) error {
	if e == nil || e.logger == nil {
		return fmt.Errorf("evolver: not initialized")
	}
	audit := func(result string, err error) error {
		meta, _, _ := planEvolverProvenanceForAudit(planPath)
		e.logger.Info(fmt.Sprintf(
			"applied evolver plan %s action=%s proposal=%s result=%s",
			filepath.Base(planPath), meta.action, meta.proposalID, result))
		if err != nil {
			return fmt.Errorf("apply evolver plan %s: %w", filepath.Base(planPath), err)
		}
		return nil
	}

	// Provenance + idempotency gate. A missing/unreadable file errors here
	// naming the path, without emitting an audit line (nothing was attempted).
	meta, applied, err := planEvolverProvenance(planPath)
	if err != nil {
		return err
	}
	if applied != "" {
		e.logger.Info("evolver plan already applied; skipping",
			"plan", filepath.Base(planPath), "proposal_id", meta.proposalID)
		return nil
	}
	if !registerAppliedEvolverPlan(meta.proposalID, meta.action) {
		e.logger.Info("evolver plan already applied in this process; skipping",
			"plan", filepath.Base(planPath), "proposal_id", meta.proposalID)
		return nil
	}

	// Dispatch by action through the same proposal-application path the
	// auto-apply flow uses. The candidate content for refine/create lives in
	// the plan's Summary (CreatePlan concatenates rationale + "Candidate
	// content:" + candidate). A content action whose plan carries no
	// candidate is rejected — the actuator never invents creation inputs.
	candidate := evolverPlanCandidateContent(planPath)
	if meta.action != string(ProposalArchive) && candidate == "" {
		return audit("err", fmt.Errorf(
			"evolver plan carries action %q but no candidate content; refusing to write an empty skill",
			meta.action))
	}
	if err := e.applyProposal(context.Background(), EvolutionProposal{
		Action:           EvolutionProposalAction(meta.action),
		SkillName:        evolverSkillNameFromAction(meta.proposalID),
		CandidateContent: candidate,
	}); err != nil {
		return audit("err", err)
	}

	// Record the application durably on the plan file itself.
	if err := markPlanApplied(planPath); err != nil {
		return audit("err", err)
	}
	return audit("ok", nil)
}

// planEvolverProvenanceForAudit reads the plan's provenance for audit-line
// rendering. Read failures degrade to empty fields rather than masking the
// audit line: the line is emitted either way (result=err conveys the
// failure). The action/proposal_id of the attempt under audit are recovered
// from the file when it is readable.
func planEvolverProvenanceForAudit(path string) (evolverPlanMeta, string, bool) {
	meta, applied, err := planEvolverProvenance(path)
	if err != nil {
		return evolverPlanMeta{}, "", false
	}
	return meta, applied, true
}

// evolverPlanCandidateContent extracts the candidate skill content from the
// plan's Summary section: everything after the first "Candidate content:"
// divider, minus the plan-format's trailing "## Notes" section. The
// candidate's own markdown headings are preserved — evolver candidates
// routinely contain "## Phase …" sections. Returns "" when the plan carries
// no candidate (e.g. archive plans), matching CreatePlan's description
// encoding.
func evolverPlanCandidateContent(path string) string {
	data, err := os.ReadFile(path) //nolint:gosec // caller-supplied plan path
	if err != nil {
		return ""
	}
	content := string(data)
	const divider = "Candidate content:"
	_, candidate, found := strings.Cut(content, divider)
	if !found {
		return ""
	}
	// Drop the plan file's trailing Notes section (always the final section
	// per WritePlanMarkdown). Cut at the LAST occurrence so a candidate that
	// itself references "## Notes" in fenced examples keeps its body.
	if notesIdx := strings.LastIndex(candidate, "\n## Notes"); notesIdx >= 0 {
		candidate = candidate[:notesIdx]
	}
	return strings.TrimSpace(candidate)
}

// evolverSkillNameFromAction recovers the target skill name from the proposal
// id the evolver stamped into the plan (`evo-<action>-<sanitized-skill>-<seq>`
// per evolverProposalID + sanitizeIDPart). Sanitization is exactly reversible
// here: skill names are recovered lowercase-hyphenated, which is the same
// normalized form skill discovery resolves.
func evolverSkillNameFromAction(proposalID string) string {
	parts := strings.Split(proposalID, "-")
	if len(parts) < 4 || parts[0] != "evo" {
		return ""
	}
	// [evo, <action>, <skill...>, <seq>]
	return strings.Join(parts[2:len(parts)-1], "-")
}

// ---------------------------------------------------------------------------
// LLM helper
// ---------------------------------------------------------------------------

// callLLMJSON sends a system+user prompt to the LLM and parses the response as
// JSON. Returns nil map (not error) if the LLM client is nil — callers should
// treat nil as "no decision" and skip.
func (e *Evolver) callLLMJSON(ctx context.Context, systemPrompt, userPrompt string) (map[string]any, error) {
	if e.llmClient == nil {
		return nil, nil //nolint:nilnil // documented contract: nil map = "no decision", not an error
	}

	messages := []llm.ChatMessage{
		{Role: llm.RoleSystem, Content: systemPrompt},
		{Role: llm.RoleUser, Content: userPrompt},
	}

	resp, err := e.llmClient.Chat(ctx, messages)
	if err != nil {
		return nil, fmt.Errorf("llm chat: %w", err)
	}

	jsonData := markdown.ExtractJSON(resp.Content)
	if jsonData == nil {
		return nil, fmt.Errorf("no valid JSON in LLM response")
	}

	var result map[string]any
	if err := json.Unmarshal(jsonData, &result); err != nil {
		return nil, fmt.Errorf("unmarshal LLM response: %w", err)
	}

	return result, nil
}
