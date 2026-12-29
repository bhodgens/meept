package daemon

// Issue #492: the step-job token_usage envelope projection carries the
// loop's per-field turn breakdown (not just the total-as-input fallback).

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/queue"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/pkg/security"
)

func newUsageEnvelopeLoop(t *testing.T, usage llm.TokenUsage, costUSD float64) *agent.AgentLoop {
	t.Helper()
	return agent.NewAgentLoop("sess-usage-breakdown-test", t.TempDir(),
		agent.WithMessageBus(bus.New(nil, slog.New(slog.DiscardHandler))),
		agent.WithLLMChatter(&usageStepChatter{response: &llm.Response{
			Content: "step done",
			Usage:   usage,
			CostUSD: costUSD,
		}}),
		agent.WithSecurityChecker(security.NewPermissionChecker(security.Config{})),
	)
}

func decodeEnvelopeTokenUsage(t *testing.T, env map[string]any) task.TokenUsage {
	t.Helper()
	wire, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}
	var typed struct {
		TokenUsage task.TokenUsage `json:"token_usage"`
	}
	if err := json.Unmarshal(wire, &typed); err != nil {
		t.Fatalf("decode envelope token_usage: %v", err)
	}
	return typed.TokenUsage
}

func TestStepJobTokenUsage_BreakdownEnvelope(t *testing.T) {
	t.Run("per-field breakdown populates envelope fields", func(t *testing.T) {
		p, _, _ := newTestAgentJobProcessor(t)
		p.agentLoop = newUsageEnvelopeLoop(t, llm.TokenUsage{
			PromptTokens:     100,
			CompletionTokens: 40,
			TotalTokens:      140,
			CachedTokens:     20,
			ReasoningTokens:  5,
		}, 0.02)

		job := &queue.Job{
			ID:      "job-usage-breakdown-1",
			TaskID:  "task-usage-breakdown-1",
			AgentID: "coder",
			Type:    queue.JobTypeProjectTask,
			Payload: stepJobPayload(t, "step-usage-breakdown-1", "task-usage-breakdown-1", "do the step work"),
		}
		result, err := p.Process(context.Background(), job)
		if err != nil {
			t.Fatalf("Process: %v", err)
		}
		env, ok := result.(map[string]any)
		if !ok {
			t.Fatalf("Process result type %T, want map[string]any", result)
		}
		got := decodeEnvelopeTokenUsage(t, env)
		if got.InputTokens != 100 || got.OutputTokens != 40 ||
			got.CachedTokens != 20 || got.ReasoningTokens != 5 {
			t.Errorf("envelope token_usage = %+v, want input=100 output=40 cached=20 reasoning=5", got)
		}
		if math.Abs(got.CostUSD-0.02) > 1e-12 {
			t.Errorf("envelope cost_usd = %v, want 0.02", got.CostUSD)
		}
		if got.Total() != 140 {
			t.Errorf("envelope Total() = %d, want 140", got.Total())
		}
	})

	t.Run("total-only usage keeps legacy total-as-input fallback", func(t *testing.T) {
		p, _, _ := newTestAgentJobProcessor(t)
		p.agentLoop = newUsageEnvelopeLoop(t, llm.TokenUsage{TotalTokens: 17}, 0)

		job := &queue.Job{
			ID:      "job-usage-breakdown-2",
			TaskID:  "task-usage-breakdown-2",
			AgentID: "coder",
			Type:    queue.JobTypeProjectTask,
			Payload: stepJobPayload(t, "step-usage-breakdown-2", "task-usage-breakdown-2", "do the step work"),
		}
		result, err := p.Process(context.Background(), job)
		if err != nil {
			t.Fatalf("Process: %v", err)
		}
		env, ok := result.(map[string]any)
		if !ok {
			t.Fatalf("Process result type %T, want map[string]any", result)
		}
		got := decodeEnvelopeTokenUsage(t, env)
		if got.InputTokens != 17 || got.OutputTokens != 0 {
			t.Errorf("envelope token_usage = %+v, want input=17 output=0 (legacy total-as-input fallback)", got)
		}
		if got.Total() != 17 {
			t.Errorf("envelope Total() = %d, want 17", got.Total())
		}
	})
}
