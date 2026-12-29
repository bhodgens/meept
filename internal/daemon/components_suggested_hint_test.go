package daemon

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/queue"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/pkg/security"
)

// reportHintChatter answers every turn with the given final-report JSON —
// the scripted stand-in for a finished step turn whose report carries the
// model's advisory suggested_next_hint (agent-routing tree leaf 03).
type reportHintChatter struct {
	response string
}

func (c *reportHintChatter) Chat(_ context.Context, _ []llm.ChatMessage, _ ...llm.ChatOption) (*llm.Response, error) {
	return &llm.Response{Content: c.response}, nil
}

func (c *reportHintChatter) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, cb llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.Chat(ctx, msgs, opts...)
}

func (c *reportHintChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "report-hint"}
}

func newReportHintLoop(t *testing.T, response string) *agent.AgentLoop {
	t.Helper()
	return agent.NewAgentLoop("sess-hint-env-test", t.TempDir(),
		agent.WithMessageBus(bus.New(nil, slog.New(slog.DiscardHandler))),
		agent.WithLLMChatter(&reportHintChatter{response: response}),
		agent.WithSecurityChecker(security.NewPermissionChecker(security.Config{})),
	)
}

// hintReport wraps a completed report JSON in the fenced code block the
// loop's ExtractReport parser expects.
func hintReport(hintJSON string) string {
	return "```json\n" + hintJSON + "\n```\nDone."
}

// TestAgentJobProcessor_EnvelopeCarriesSuggestedNextHint pins the
// successor-hints envelope contract (agent-routing tree leaf 03): the
// step-job result envelope produced by Process (the buildStepResult region)
// projects the finished turn's report-level suggested_next_hint onto the
// envelope, truncated defensively to 64 chars (model output), and omits the
// key entirely when the report carries none — an absent hint must not
// serialize as an empty string, or every completion would look hinted.
func TestAgentJobProcessor_EnvelopeCarriesSuggestedNextHint(t *testing.T) {
	t.Run("report hint lands on envelope", func(t *testing.T) {
		p, _, _ := newTestAgentJobProcessor(t)
		p.agentLoop = newReportHintLoop(t, hintReport(
			`{"status":"completed","accomplished":["did the thing"],"suggested_next_hint":"debugger"}`))

		job := &queue.Job{
			ID:      "job-hint-env-1",
			TaskID:  "task-hint-env-1",
			AgentID: "coder",
			Type:    queue.JobTypeProjectTask,
			Payload: stepJobPayload(t, "step-hint-env-1", "task-hint-env-1", "do the step work"),
		}
		result, err := p.Process(context.Background(), job)
		if err != nil {
			t.Fatalf("Process: %v", err)
		}

		env, ok := result.(map[string]any)
		if !ok {
			t.Fatalf("Process result type %T, want map[string]any", result)
		}
		if got, ok := env["suggested_next_hint"].(string); !ok || got != "debugger" {
			t.Errorf("envelope suggested_next_hint = %v (present=%v), want \"debugger\"", env["suggested_next_hint"], ok)
		}
	})

	t.Run("long hint truncates to 64 chars", func(t *testing.T) {
		p, _, _ := newTestAgentJobProcessor(t)
		p.agentLoop = newReportHintLoop(t, hintReport(
			`{"status":"completed","accomplished":["x"],"suggested_next_hint":"`+strings.Repeat("a", 100)+`"}`))

		job := &queue.Job{
			ID:      "job-hint-env-2",
			TaskID:  "task-hint-env-2",
			AgentID: "coder",
			Type:    queue.JobTypeProjectTask,
			Payload: stepJobPayload(t, "step-hint-env-2", "task-hint-env-2", "do the step work"),
		}
		result, err := p.Process(context.Background(), job)
		if err != nil {
			t.Fatalf("Process: %v", err)
		}

		env := result.(map[string]any)
		got, _ := env["suggested_next_hint"].(string)
		if len(got) != 64 {
			t.Errorf("envelope suggested_next_hint length = %d, want 64 (defensive truncation)", len(got))
		}
		if got != strings.Repeat("a", 64) {
			t.Errorf("truncated hint = %q, want the first 64 chars", got)
		}
	})

	t.Run("absent hint omits the envelope key", func(t *testing.T) {
		p, _, _ := newTestAgentJobProcessor(t)
		p.agentLoop = newReportHintLoop(t, hintReport(
			`{"status":"completed","accomplished":["plain work"]}`))

		job := &queue.Job{
			ID:      "job-hint-env-3",
			TaskID:  "task-hint-env-3",
			AgentID: "coder",
			Type:    queue.JobTypeProjectTask,
			Payload: stepJobPayload(t, "step-hint-env-3", "task-hint-env-3", "do the step work"),
		}
		result, err := p.Process(context.Background(), job)
		if err != nil {
			t.Fatalf("Process: %v", err)
		}

		env := result.(map[string]any)
		if _, present := env["suggested_next_hint"]; present {
			t.Errorf("envelope carries suggested_next_hint = %v, want the key absent (omitempty semantics)", env["suggested_next_hint"])
		}

		// And the serialized envelope must not carry an empty key either:
		// the tactical adoption triggers on non-empty after decode.
		wire, err := json.Marshal(env)
		if err != nil {
			t.Fatalf("marshal envelope: %v", err)
		}
		if strings.Contains(string(wire), "suggested_next_hint") {
			t.Errorf("serialized envelope contains suggested_next_hint: %s", wire)
		}
	})
}

// usageStepChatter answers every turn with a scripted response carrying
// provider usage + dollar cost — the stand-in for a finished step turn whose
// LLM call reported usage (the C-D2 / F75 envelope producer input).
type usageStepChatter struct {
	response *llm.Response
}

func (c *usageStepChatter) Chat(_ context.Context, _ []llm.ChatMessage, _ ...llm.ChatOption) (*llm.Response, error) {
	return c.response, nil
}

func (c *usageStepChatter) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, _ llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.Chat(ctx, msgs, opts...)
}

func (c *usageStepChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "usage-step"}
}

// TestAgentJobProcessor_EnvelopeCarriesTokenUsage pins the C-D2 / F75 step-job
// envelope producer: the result envelope carries the structured token_usage
// object {input_tokens,output_tokens,cached_tokens,reasoning_tokens,cost_usd}
// built from the loop's accumulated turn usage (the exact shape
// agent.stepEnvelopeTokenUsage decodes), and omits the key entirely when the
// turn reported no usage (legacy behavior: the scheduler then falls back to
// the step's llm_calls ledger rows).
func TestAgentJobProcessor_EnvelopeCarriesTokenUsage(t *testing.T) {
	t.Run("accumulated turn usage lands on envelope in C-D2 shape", func(t *testing.T) {
		p, _, _ := newTestAgentJobProcessor(t)
		loop := agent.NewAgentLoop("sess-usage-env-test", t.TempDir(),
			agent.WithMessageBus(bus.New(nil, slog.New(slog.DiscardHandler))),
			agent.WithLLMChatter(&usageStepChatter{response: &llm.Response{
				Content: "step done",
				Usage:   llm.TokenUsage{PromptTokens: 8, CompletionTokens: 9, TotalTokens: 17},
				CostUSD: 0.0123,
			}}),
			agent.WithSecurityChecker(security.NewPermissionChecker(security.Config{})),
		)
		p.agentLoop = loop

		job := &queue.Job{
			ID:      "job-usage-env-1",
			TaskID:  "task-usage-env-1",
			AgentID: "coder",
			Type:    queue.JobTypeProjectTask,
			Payload: stepJobPayload(t, "step-usage-env-1", "task-usage-env-1", "do the step work"),
		}
		result, err := p.Process(context.Background(), job)
		if err != nil {
			t.Fatalf("Process: %v", err)
		}

		env, ok := result.(map[string]any)
		if !ok {
			t.Fatalf("Process result type %T, want map[string]any", result)
		}
		if _, present := env["token_usage"]; !present {
			t.Fatalf("envelope missing token_usage key: %v", env)
		}

		wire, err := json.Marshal(env)
		if err != nil {
			t.Fatalf("marshal envelope: %v", err)
		}
		var generic map[string]any
		if err := json.Unmarshal(wire, &generic); err != nil {
			t.Fatalf("unmarshal envelope: %v", err)
		}
		obj, ok := generic["token_usage"].(map[string]any)
		if !ok {
			t.Fatalf("envelope token_usage = %T, want a JSON object", generic["token_usage"])
		}
		for _, k := range []string{"input_tokens", "output_tokens", "cached_tokens", "reasoning_tokens", "cost_usd"} {
			if _, present := obj[k]; !present {
				t.Errorf("envelope token_usage missing contract key %q (got %v)", k, obj)
			}
		}
		if len(obj) != 5 {
			t.Errorf("envelope token_usage has %d keys (%v), want exactly the 5 contract keys", len(obj), obj)
		}

		var typed struct {
			TokenUsage task.TokenUsage `json:"token_usage"`
		}
		if err := json.Unmarshal(wire, &typed); err != nil {
			t.Fatalf("decode envelope into task.TokenUsage: %v", err)
		}
		if typed.TokenUsage.Total() != 17 {
			t.Errorf("envelope token_usage total = %d, want 17 (loop's accumulated turn tokens)", typed.TokenUsage.Total())
		}
		if math.Abs(typed.TokenUsage.CostUSD-0.0123) > 1e-12 {
			t.Errorf("envelope token_usage cost_usd = %v, want 0.0123", typed.TokenUsage.CostUSD)
		}
	})

	t.Run("unknown usage omits token_usage", func(t *testing.T) {
		p, _, _ := newTestAgentJobProcessor(t)
		p.agentLoop = newReportHintLoop(t, "step done")

		job := &queue.Job{
			ID:      "job-usage-env-2",
			TaskID:  "task-usage-env-2",
			AgentID: "coder",
			Type:    queue.JobTypeProjectTask,
			Payload: stepJobPayload(t, "step-usage-env-2", "task-usage-env-2", "do the step work"),
		}
		result, err := p.Process(context.Background(), job)
		if err != nil {
			t.Fatalf("Process: %v", err)
		}

		env := result.(map[string]any)
		if _, present := env["token_usage"]; present {
			t.Errorf("envelope carries token_usage = %v for a usage-less turn, want the key absent", env["token_usage"])
		}
		wire, err := json.Marshal(env)
		if err != nil {
			t.Fatalf("marshal envelope: %v", err)
		}
		if strings.Contains(string(wire), "token_usage") {
			t.Errorf("serialized envelope contains token_usage: %s", wire)
		}
	})
}
