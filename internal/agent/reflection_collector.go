package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/pkg/id"
)

// classifierClient is the minimal LLM interface ReflectionCollector needs.
// *llm.Client satisfies this via its Chat method.
type classifierClient interface {
	Chat(ctx context.Context, messages []llm.ChatMessage, opts ...llm.ChatOption) (*llm.Response, error)
}

// ReflectionCollector runs immediate self-reflection after each agent turn,
// extracting 0-1 operational lessons per turn and queuing them as proposals.
type ReflectionCollector struct {
	cfg         config.ReflectionCollectorConfig
	classifier  classifierClient
	templateReg *plannerTemplateLoader
	queue       *proposalQueue
	logger      *slog.Logger

	// classifierRunOnce, if non-nil, overrides the classifier call for tests.
	// The test substitutes a function returning a canned LLM output string.
	classifierRunOnce func(ctx context.Context, prompt, convID string) (string, error)
}

// NOTE: the collector is a daemon-wide singleton SHARED by every session
// clone (ConfigSnapshot propagates it). It must therefore hold NO
// per-session mutable state: the owning loop's task/session scope is
// captured at turn end and passed PER CALL to ReflectTurnWithScope. The
// former SetScopeProvider seam re-pointed the shared collector at
// whichever loop finished a turn last — an unsynchronized write read back
// by a background goroutine, which misattributed session A's reflection
// LLM call to session B's scope (and was a plain data race under -race).

// NewReflectionCollector constructs a collector wired to the given classifier,
// template loader, and proposal queue path. logger MUST be non-nil.
func NewReflectionCollector(
	cfg config.ReflectionCollectorConfig,
	classifier classifierClient,
	classifierModel string,
	templateReg *plannerTemplateLoader,
	queuePath string,
	logger *slog.Logger,
) *ReflectionCollector {
	if logger == nil {
		logger = slog.Default()
	}
	_ = classifierModel // accepted for API stability; model override not yet supported
	return &ReflectionCollector{
		cfg:         cfg,
		classifier:  classifier,
		templateReg: templateReg,
		queue:       newProposalQueue(queuePath),
		logger:      logger.With("component", "reflection"),
	}
}

// ReflectTurn runs per-turn reflection with no caller scope (see
// ReflectTurnWithScope for the scoped form the loop uses). Builds a
// prompt from the trajectory, calls the classifier, validates
// confidence, and queues proposals.
func (rc *ReflectionCollector) ReflectTurn(ctx context.Context, traj ReflectionTrajectory) error {
	return rc.ReflectTurnWithScope(ctx, traj, nil)
}

// ReflectTurnWithScope is ReflectTurn with the owning loop's task/session
// scope CAPTURED BY THE CALLER at turn end and passed per call. The
// collector is shared across every session clone, so the scope must never
// live on the collector: each concurrent turn carries its own.
func (rc *ReflectionCollector) ReflectTurnWithScope(ctx context.Context, traj ReflectionTrajectory, scope []llm.ChatOption) error {
	if !rc.cfg.Enabled {
		return nil
	}
	if rc.templateReg == nil {
		return fmt.Errorf("reflection collector: templateReg not wired")
	}
	trajJSON, err := traj.JSON()
	if err != nil {
		return fmt.Errorf("trajectory JSON: %w", err)
	}
	prompt, err := rc.templateReg.render("reflection/turn.md", map[string]any{
		"AgentID":        traj.AgentID,
		"UserInput":      traj.UserInput,
		"Outcome":        traj.Outcome,
		"TrajectoryJSON": string(trajJSON),
	})
	if err != nil {
		return fmt.Errorf("render turn.md: %w", err)
	}
	convID := fmt.Sprintf("reflect-%s-%s", traj.SessionID, id.Generate(""))

	var output string
	var runErr error
	if rc.classifierRunOnce != nil {
		output, runErr = rc.classifierRunOnce(ctx, prompt, convID)
		if runErr != nil {
			return fmt.Errorf("classifier run once failed: %w", runErr)
		}
	} else if rc.classifier != nil {
		// Call classifier via the Chat interface. Scope options are the
		// caller-captured per-call scope (never shared collector state).
		opts := append(append([]llm.ChatOption(nil), scope...),
			llm.WithMaxTokens(500),
			llm.WithTemperature(0.2),
		)
		messages := []llm.ChatMessage{
			{Role: llm.RoleSystem, Content: "You are a self-reflection assistant. Output ONLY valid JSON."},
			{Role: llm.RoleUser, Content: prompt},
		}
		resp, callErr := rc.classifier.Chat(ctx, messages, opts...)
		if callErr != nil {
			return fmt.Errorf("classifier call failed: %w", callErr)
		}
		if resp == nil {
			return fmt.Errorf("classifier returned nil response")
		}
		output = resp.Content
	} else {
		return fmt.Errorf("reflection collector: no classifier configured")
	}

	// Parse response
	jsonStr := ExtractJSON(output)
	if jsonStr == "" {
		return nil // nothing to do — no JSON in output
	}
	var resp struct {
		Proposal *struct {
			Type          string  `json:"type"`
			Target        string  `json:"target"`
			Change        string  `json:"change"`
			Justification string  `json:"justification"`
			Confidence    float64 `json:"confidence"`
		} `json:"proposal"`
	}
	if err := json.Unmarshal([]byte(jsonStr), &resp); err != nil {
		rc.logger.Warn("Failed to parse reflection output", "error", err, "output_prefix", truncStr(output, 200))
		return nil
	}
	if resp.Proposal == nil {
		return nil
	}
	if resp.Proposal.Confidence < rc.cfg.TurnConfidenceMin {
		rc.logger.Debug("Dropping low-confidence proposal",
			"confidence", resp.Proposal.Confidence,
			"threshold", rc.cfg.TurnConfidenceMin,
			"target", resp.Proposal.Target,
		)
		return nil
	}
	// Authorization: agent_prompt / project_instruction / prompt_component
	// types always land in improvements.md (propose-only) regardless of
	// auto_apply_all setting. Skill creates under auto_skill_under may be
	// auto-applied when auto_apply_all=true. For MVP, always queue —
	// the CLI/HTTP layer enforces authorization at apply time.
	proposal := ReflectionProposal{
		Type:          resp.Proposal.Type,
		Target:        resp.Proposal.Target,
		Change:        resp.Proposal.Change,
		Justification: resp.Proposal.Justification,
		Confidence:    resp.Proposal.Confidence,
		Source:        fmt.Sprintf("turn:%s", traj.SessionID),
	}
	if err := rc.queue.Append(proposal); err != nil {
		return fmt.Errorf("append proposal: %w", err)
	}
	rc.logger.Info("Reflection proposal queued",
		"type", proposal.Type,
		"target", proposal.Target,
		"confidence", proposal.Confidence,
	)
	return nil
}

// ReflectInactiveSessions is the periodic-timer entry point. For MVP it is
// a stub: deeper session-level reflection requires SessionStore integration
// (finding sessions inactive >= InactivityMinutes and gathering their
// trajectories). Logged at debug level so operators can see the timer firing.
func (rc *ReflectionCollector) ReflectInactiveSessions(ctx context.Context) {
	if !rc.cfg.Enabled {
		return
	}
	rc.logger.Debug("ReflectInactiveSessions scheduled (MVP stub: needs SessionStore integration)")
}

// DrainPendingProposals returns all pending reflection proposals and marks
// them consumed (rewrites the queue file to remove pending entries; applied
// and skipped entries are preserved for audit). Intended to be called by the
// skill evolver at the start of each cycle so that per-turn reflections flow
// into skill refinement as an additional input stream alongside the learned
// pattern promotion in Pass B.
//
// Returns nil, nil when the collector is disabled or no queue is configured
// (e.g., test constructs that bypass NewReflectionCollector).
func (rc *ReflectionCollector) DrainPendingProposals() ([]ReflectionProposal, error) {
	if rc.queue == nil {
		return nil, nil
	}
	return rc.queue.DrainPending()
}

// IsAlwaysProposeOnly is an exported wrapper around isAlwaysProposeOnly for
// external callers (CLI, HTTP handlers).
func IsAlwaysProposeOnly(target string) bool {
	return isAlwaysProposeOnly(target)
}

// Ensure strings import is used (truncStr helper is in handoff.go; this
// placeholder keeps the import if future refactors move helpers). The
// reference is intentional, not dead code.
var _ = strings.TrimSpace
