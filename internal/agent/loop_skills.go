package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/bhodgens/meept/internal/skills"
)

// DiscoveredSkill holds a skill that was found relevant to the input.
type DiscoveredSkill struct {
	Entry      *skills.SkillIndexEntry
	Confidence float64
	Keywords   []string
}

// discoverRelevantSkills finds skills that might help with the current input.
// Uses the CapabilityIndex for metadata-driven matching without loading bodies.
// When no skill matches above threshold, the query is recorded as a low-match
// miss for Pass D gap analysis (provided a usage tracker is wired).
func (l *AgentLoop) discoverRelevantSkills(ctx context.Context, input string, minConfidence float64) []*DiscoveredSkill {
	l.mu.RLock()
	ci := l.capabilityIndex
	l.mu.RUnlock()

	if ci == nil {
		return nil
	}

	matches := ci.MatchWithThreshold(input, minConfidence, 3)

	// Domain-agreement gate (leaf 07): keyword confidence alone lets generic
	// tokens ("save", "fix", "improve") surface wrong-domain skills
	// (observation O1: a water-reminder request matched
	// go-linter-save-hook-revert at 0.72). Require at least one non-stopword
	// query token (len>=4) to appear in the skill's name, tags, or
	// description. Pure pass-through when the query yields no domain tokens,
	// so short/vague inputs are unaffected and threshold semantics are
	// unchanged — the gate is additional filtering, not a replacement.
	if len(matches) > 0 {
		gated := make([]*skills.CapabilityMatch, 0, len(matches))
		for _, match := range matches {
			if domainAgrees(input, SkillEntryView{
				Name:        match.Entry.Name,
				Tags:        match.Entry.Tags,
				Description: match.Entry.Description,
			}) {
				gated = append(gated, match)
			} else {
				l.logger.Debug("Domain gate rejected skill match",
					"skill", match.Entry.Name,
					"confidence", match.Confidence,
					"query", input,
				)
			}
		}
		matches = gated
	}

	if len(matches) == 0 {
		// Record the low-match query so Pass D can surface coverage gaps.
		// Best-effort: failures are logged at debug level and do not break
		// skill discovery.
		if l.usageTracker != nil {
			bestScore := 0.0
			if top := ci.Match(input, 1); len(top) > 0 {
				bestScore = top[0].Confidence
			}
			if err := l.usageTracker.RecordLowMatchQuery(ctx, input, bestScore); err != nil {
				l.logger.Debug("Failed to record low-match query",
					"query", input,
					"best_score", bestScore,
					"error", err,
				)
			}
		}
		return nil
	}

	discovered := make([]*DiscoveredSkill, 0, len(matches))
	for _, match := range matches {
		keywords := make([]string, 0, len(match.Matches))
		for _, km := range match.Matches {
			keywords = append(keywords, km.Keyword)
		}

		discovered = append(discovered, &DiscoveredSkill{
			Entry:      match.Entry,
			Confidence: match.Confidence,
			Keywords:   keywords,
		})

		l.logger.Debug("Discovered relevant skill",
			"skill", match.Entry.Name,
			"confidence", match.Confidence,
			"keywords", keywords,
		)
	}

	return discovered
}

// loadSkillContext loads a skill's body and formats it for context injection.
// Uses the LazySkillLoader to load on-demand with caching.
func (l *AgentLoop) loadSkillContext(ctx context.Context, skillName string) (string, error) {
	l.mu.RLock()
	loader := l.skillLoader
	l.mu.RUnlock()

	if loader == nil {
		return "", fmt.Errorf("skill loader not configured")
	}

	skill, err := loader.Load(ctx, skillName)
	if err != nil {
		return "", err
	}

	// Format skill body for injection
	return formatSkillForPrompt(skill), nil
}

// formatSkillForPrompt formats a skill for inclusion in the system prompt.
func formatSkillForPrompt(skill *skills.Skill) string {
	var sb strings.Builder

	fmt.Fprintf(&sb, "## Skill: %s\n\n", skill.Name)

	if skill.Description != "" {
		sb.WriteString(skill.Description)
		sb.WriteString("\n\n")
	}

	if skill.Body != "" {
		sb.WriteString(skill.Body)
		sb.WriteString("\n")
	}

	return sb.String()
}

// buildSkillContextSection creates the skill context section for the system prompt.
// MaxSkillContextTokens is the approximate token budget for injected skill bodies.
// Skills can be large markdown files; this prevents system prompt bloat.
const MaxSkillContextTokens = 4000

// skillIndexLine renders one surfaced skill in the index-only posture
// (issue #193 increment 2 default): name + description plus the
// [load: file_read <path>] pointer, the same line shape as the C4 skill
// catalog in context_injector.go, so the model can pull the body on
// demand instead of paying for it every turn.
func skillIndexLine(d *DiscoveredSkill) string {
	desc := d.Entry.Description
	if desc == "" {
		desc = "(no description)"
	}
	if d.Entry.Path == "" {
		return fmt.Sprintf("- %s: %s", d.Entry.Name, desc)
	}
	return fmt.Sprintf("- %s: %s [load: file_read %s]", d.Entry.Name, desc, d.Entry.Path)
}

func (l *AgentLoop) buildSkillContextSection(ctx context.Context, discovered []*DiscoveredSkill) string {
	if len(discovered) == 0 {
		return ""
	}

	// Collect the names of all surfaced skills for usage tracking.
	injectedNames := make([]string, 0, len(discovered))
	for _, d := range discovered {
		injectedNames = append(injectedNames, d.Entry.Name)
	}

	// Bughunt H5/A-3 (2026-11-27) — DEFAULT posture is now EAGER BODIES
	// (the flag inverted to SkillContextIndexOnly). The former index-only
	// default surfaced skills as name/description entries pointing at
	// `file_read [load:]` paths, and every skills.DefaultTiers() path
	// lives OUTSIDE the per-session jail the fence enforces by default
	// (internal/security/fence.go refuses out-of-root reads
	// unconditionally) — the default prompt instructed an action the
	// tool layer denies. Eager bodies (bounded by MaxSkillContextTokens)
	// remove the out-of-jail read from the default path entirely.
	// SkillContextIndexOnly restores the index-only posture as an
	// explicit opt-out for deployments that admitted skill paths through
	// the jail or run fence-disabled. Postures are coupled to the fence
	// default: do not flip one back without auditing the other.
	if l.config.SkillContextIndexOnly {
		var sb strings.Builder
		sb.WriteString("## Relevant Skills\n\n")
		sb.WriteString("The following skills are relevant to this request. Their bodies are NOT loaded; ")
		sb.WriteString("read one with file_read at the [load:] path before following it.\n\n")
		for _, d := range discovered {
			sb.WriteString(skillIndexLine(d))
			sb.WriteString("\n")
		}
		l.recordSkillInjections(injectedNames)
		return sb.String()
	}

	var sb strings.Builder
	sb.WriteString("## Relevant Skills\n\n")
	sb.WriteString("The following skills are available and relevant to this request:\n\n")

	// Track approximate token usage (rough estimate: 1 token ≈ 4 chars)
	tokenEstimate := 0

	for _, d := range discovered {
		// Load skill body
		skillContent, err := l.loadSkillContext(ctx, d.Entry.Name)
		if err != nil {
			l.logger.Warn("Failed to load skill for context",
				"skill", d.Entry.Name,
				"error", err,
			)
			// Include metadata even if body fails to load
			fmt.Fprintf(&sb, "### %s\n", d.Entry.Name)
			fmt.Fprintf(&sb, "*%s*\n\n", d.Entry.Description)
			continue
		}

		contentTokens := len(skillContent) / 4
		if tokenEstimate+contentTokens > MaxSkillContextTokens {
			l.logger.Debug("Skill context token budget exceeded, skipping remaining skills",
				"skill", d.Entry.Name,
				"current_tokens", tokenEstimate,
				"would_add", contentTokens,
			)
			// Include metadata-only summary for skipped skills
			fmt.Fprintf(&sb, "### %s (summary only — context budget reached)\n", d.Entry.Name)
			fmt.Fprintf(&sb, "*%s*\n\n", d.Entry.Description)
			continue
		}

		sb.WriteString(skillContent)
		sb.WriteString("\n---\n\n")
		tokenEstimate += contentTokens
	}

	// Record skill injections for usage tracking (closed-loop).
	l.recordSkillInjections(injectedNames)

	return sb.String()
}

// recordSkillInjections stores the injected skill names on the loop for
// outcome tracking and records each injection in the usage tracker. Called
// synchronously from buildSkillContextSection (same goroutine that builds
// the prompt and makes the LLM call).
func (l *AgentLoop) recordSkillInjections(names []string) {
	l.lastInjectedSkills = names
	if l.usageTracker == nil {
		return
	}
	for _, name := range names {
		if err := l.usageTracker.RecordInjection(name); err != nil {
			l.logger.Debug("Failed to record skill injection",
				"skill", name,
				"error", err,
			)
		}
	}
}

// recordSkillOutcomes records the outcome for each skill in the provided list.
// Called from triggerLearning after the learning judgment is obtained. The
// outcome is derived from the judgment quality and ShouldLearn flag:
//   - ShouldLearn && quality >= 0.7 -> positive
//   - !ShouldLearn                 -> negative
//   - otherwise                    -> neutral
func (l *AgentLoop) recordSkillOutcomes(names []string, judgment *JudgmentResult, conversationID string) {
	if l.usageTracker == nil || len(names) == 0 {
		return
	}

	var outcome LifecycleOutcome
	if judgment != nil {
		switch {
		case judgment.ShouldLearn && judgment.Quality >= 0.7:
			outcome = LifecycleOutcomePositive
		case !judgment.ShouldLearn:
			outcome = LifecycleOutcomeNegative
		default:
			outcome = LifecycleOutcomeNeutral
		}
	} else {
		outcome = LifecycleOutcomeNeutral
	}

	for _, name := range names {
		if err := l.usageTracker.RecordOutcome(name, outcome, conversationID); err != nil {
			l.logger.Debug("Failed to record skill outcome",
				"skill", name,
				"outcome", outcome,
				"error", err,
			)
		}
	}
}
