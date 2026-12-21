package agent

import (
	"context"
	"strings"

	"github.com/bhodgens/meept/internal/llm"
)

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
