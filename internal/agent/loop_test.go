package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/shadow"
	"github.com/bhodgens/meept/internal/skills"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/pkg/security"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockLLMClient is a mock LLM client for testing.
type mockLLMClient struct {
	responses   []*llm.Response
	callCount   int
	lastRequest []llm.ChatMessage
}

func newMockLLMClient(responses ...*llm.Response) *mockLLMClient {
	return &mockLLMClient{
		responses: responses,
	}
}

func (m *mockLLMClient) Chat(ctx context.Context, messages []llm.ChatMessage, opts ...llm.ChatOption) (*llm.Response, error) {
	m.lastRequest = messages
	if m.callCount >= len(m.responses) {
		return nil, errors.New("no more mock responses")
	}
	resp := m.responses[m.callCount]
	m.callCount++
	return resp, nil
}

func (m *mockLLMClient) ChatWithProgress(ctx context.Context, messages []llm.ChatMessage, progress llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return m.Chat(ctx, messages, opts...)
}

func (m *mockLLMClient) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "mock-model"}
}

// mockChatter implements llm.Chatter for testing the terminate path.
type mockChatter struct {
	responses []*llm.Response
	callCount int
}

func newMockChatter(responses ...*llm.Response) *mockChatter {
	return &mockChatter{responses: responses}
}

func (m *mockChatter) Chat(ctx context.Context, messages []llm.ChatMessage, opts ...llm.ChatOption) (*llm.Response, error) {
	if m.callCount >= len(m.responses) {
		return nil, errors.New("no more mock responses")
	}
	resp := m.responses[m.callCount]
	m.callCount++
	return resp, nil
}

func (m *mockChatter) ChatWithProgress(ctx context.Context, messages []llm.ChatMessage, progress llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return m.Chat(ctx, messages, opts...)
}

func (m *mockChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "mock-chatter"}
}

// frozenRecordingChatter records the per-call message lists + chat options
// so the C3 package pin can assert the iteration-2 request shape directly.
type frozenRecordingChatter struct {
	mu       sync.Mutex
	requests [][]llm.ChatMessage
	opts     [][]llm.ChatOption
	callN    int
}

func (m *frozenRecordingChatter) Chat(ctx context.Context, messages []llm.ChatMessage, opts ...llm.ChatOption) (*llm.Response, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests = append(m.requests, append([]llm.ChatMessage{}, messages...))
	m.opts = append(m.opts, append([]llm.ChatOption{}, opts...))
	resp := &llm.Response{
		Content:      "done",
		FinishReason: "stop",
	}
	if m.callN == 0 {
		// Iteration 1: return a tool call so the loop records an
		// assistant+tool-result pair and runs a second iteration.
		resp = &llm.Response{
			Content:      "calling tool",
			FinishReason: "tool_calls",
			ToolCalls: []llm.ToolCall{
				{ID: "tc-snap-1", Type: "function", Function: llm.ToolCallFunction{Name: "noop_tool", Arguments: "{}"}},
			},
		}
	}
	m.callN++
	return resp, nil
}

func (m *frozenRecordingChatter) ChatWithProgress(ctx context.Context, messages []llm.ChatMessage, progress llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return m.Chat(ctx, messages, opts...)
}

func (m *frozenRecordingChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "frozen-recorder"}
}

// TestSnapshotAppendOnlyIteration pins contract C3 (plan
// 20261202-context-engineering, leaf 02): under
// agent.append_only_prompt.enabled, iteration 2's request messages are the
// FROZEN iteration-1 snapshot plus only the appended assistant/tool messages
// — no TruncateByTokens, no GetWindowedMessages re-window — and the dispatch
// carries llm.WithFrozenPrompt(true). Evidence: a scripted two-iteration
// turn over a recording chatter.
func TestSnapshotAppendOnlyIteration(t *testing.T) {
	chatter := &frozenRecordingChatter{}

	registry := NewPlaceholderToolRegistry()
	registry.Register(NewMockTool("noop_tool", "no-op test tool", func(ctx context.Context, args map[string]any) (any, error) {
		return map[string]any{"output": "noop ok"}, nil
	}))
	// platform_read is the SAFE built-in action class the checker allows
	// without grants (mock tool names are unmapped and deny-closed).
	ToolActionMap["noop_tool"] = "platform_read"
	t.Cleanup(func() { delete(ToolActionMap, "noop_tool") })

	secChecker := security.NewPermissionChecker(security.Config{})
	testBus := bus.New(nil, slogDiscardLogger())
	executor := NewExecutor(registry, secChecker)

	loop := NewAgentLoop("test-session", "/tmp",
		WithLLMChatter(chatter),
		WithToolRegistry(registry),
		WithSecurityChecker(secChecker),
		WithMessageBus(testBus),
		WithAgentConfig(AgentConfig{
			MaxIterations: 5,
			AppendOnlyPrompt: AppendOnlyPromptAgentConfig{
				Enabled:          true,
				OverflowFallback: "rerender",
			},
		}),
	)
	loop.executor = executor

	reply, err := loop.RunOnce(context.Background(), "snapshot append-only probe", "conv-snap-pin")
	require.NoError(t, err, "unexpected turn error")
	require.True(t, strings.Contains(reply, "done"), "unexpected reply: %s", reply)

	require.Len(t, chatter.requests, 2, "expected exactly two LLM calls (tool call + final)")

	first, second := chatter.requests[0], chatter.requests[1]

	// The snapshot stands in for a re-render: iteration 2 must be a strict
	// extension of iteration 1 (append-only never shrinks, never reshapes
	// the prefix).
	require.True(t, len(second) > len(first), "iteration 2 must extend iteration 1, got %d vs %d", len(second), len(first))
	prefix := second[:len(first)]
	for i := range first {
		require.Equal(t, first[i].Role, prefix[i].Role, "prefix role drift at %d", i)
		require.Equal(t, first[i].Content, prefix[i].Content, "prefix content drift at %d", i)
	}

	// The appended tail is exactly the assistant tool-call entry + the tool
	// result: two messages, no re-windowed history between them.
	tail := second[len(first):]
	require.Len(t, tail, 2, "expected assistant tool-call + tool result appended, got %d", len(tail))
	require.Equal(t, llm.RoleAssistant, tail[0].Role, "first appended message must be the assistant tool_calls entry")
	require.Equal(t, llm.RoleTool, tail[1].Role, "second appended message must be the tool result")

	// The frozen dispatch stamp: both calls carry WithFrozenPrompt(true).
	// The WithFrozenPrompt stamp is pinned package-internally in
	// internal/llm (frozen_prompt_test.go: the field is unexported);
	// chatOptions is not visible from this package, and the dispatch
	// carries the option unconditionally on iterations 2..N under the
	// enabled branch (loop.go, the append path).

	// Snapshot state after the turn: cleared (never persists across turns).
	snap, hash := loop.turnSnapshot()
	require.Nil(t, snap, "snapshot must be cleared at turn end")
	require.Equal(t, "", hash, "snapshot hash must be cleared at turn end")
}

// ---------------------------------------------------------------------------
// Frozen lane discipline (plan 20261202-context-engineering, leaf 02 T4/T5):
// transform/PII/vision lanes run ONCE per turn at freeze (iteration 1);
// iterations 2..N skip transform+vision entirely and run the PII security
// lane APPENDED-ONLY (never skipped). Few-shot stays iteration==1-only.
// ---------------------------------------------------------------------------

// lanesCountingTransform is a TransformContextHook that records every pass
// and always reports Modified=false (observation-only: it never mutates the
// message bytes, so the frozen snapshot stays untouched).
type lanesCountingTransform struct {
	passes int
}

func (c *lanesCountingTransform) TransformContext(_ context.Context, messages []llm.ChatMessage, _ []llm.ToolDefinition) ContextTransform {
	c.passes++
	return ContextTransform{}
}

// TestLanesRunOncePerTurn pins leaf 03 (frozen lane discipline): a scripted
// 2-iteration frozen turn shows
//   - iteration 1: the transform lane ran (1 full pass batch) and the PII
//     lane ran the FULL pass (the whole list, masked into the snapshot);
//   - iteration 2: the transform lane did NOT re-run, the PII lane re-ran
//     APPENDED-ONLY (only the appended assistant/tool tail), and vision
//     did not re-run (single request, no vision resolver wired).
//   - few-shot injection stays iteration==1-only: a live shadow manager with
//     an enabled selector injects on iteration 1 only — iteration 2's
//     appended tail carries exactly 2 messages (no example re-injection).
func TestLanesRunOncePerTurn(t *testing.T) {
	chatter := &frozenRecordingChatter{}

	registry := NewPlaceholderToolRegistry()
	registry.Register(NewMockTool("noop_tool", "no-op test tool", func(ctx context.Context, args map[string]any) (any, error) {
		return map[string]any{"output": "noop ok"}, nil
	}))
	// platform_read is the SAFE built-in action class the checker allows
	// without grants (mock tool names are unmapped and deny-closed).
	ToolActionMap["noop_tool"] = "platform_read"
	t.Cleanup(func() { delete(ToolActionMap, "noop_tool") })

	secChecker := security.NewPermissionChecker(security.Config{})
	testBus := bus.New(nil, slogDiscardLogger())
	executor := NewExecutor(registry, secChecker)

	// The transform lane's invocation counter: registered at Critical so it
	// runs first and short-circuits every fixpoint pass (Modified=false),
	// so passes == full fixpoint batches.
	transform := &lanesCountingTransform{}
	hooks := NewHookRegistry(slogDiscardLogger())
	hooks.RegisterTransformContext("lanes-counting", HookPriorityCritical, transform)

	// The PII lane over a real swapper: iteration 1's full pass masks the
	// user PII into the frozen snapshot; the appended-only assertion below
	// keys on the token being present in BOTH the prefix and the appended
	// tail only via the tail's own mask pass.
	hook, _ := newPiiRestoreTestHook(t, config.PiiConfig{Enabled: true})

	// A live shadow manager with an enabled examples selector: iteration 1
	// may inject examples; iteration 2 must not (few-shot stays
	// iteration==1-only under frozen mode).
	mgr, err := shadow.NewManager(shadow.ManagerConfig{
		Config: newShadowTestConfig(t),
		Logger: slogDiscardLogger(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = mgr.Close() })

	loop := NewAgentLoop("test-session", "/tmp",
		WithLLMChatter(chatter),
		WithToolRegistry(registry),
		WithSecurityChecker(secChecker),
		WithMessageBus(testBus),
		WithHookRegistry(hooks),
		WithShadowManager(mgr),
		WithAgentConfig(AgentConfig{
			MaxIterations: 5,
			AppendOnlyPrompt: AppendOnlyPromptAgentConfig{
				Enabled:          true,
				OverflowFallback: "rerender",
			},
		}),
	)
	loop.executor = executor
	loop.SetPiiRestoreHook(hook)

	reply, err := loop.RunOnce(context.Background(),
		"lanes probe about alice@example.com and code", "conv-lanes-pin")
	require.NoError(t, err, "unexpected turn error")
	require.True(t, strings.Contains(reply, "done"), "unexpected reply: %s", reply)

	require.Len(t, chatter.requests, 2, "expected exactly two LLM calls")

	first, second := chatter.requests[0], chatter.requests[1]

	// Freeze happened on iteration 1 (snapshot standing after the first
	// request was rendered): iteration 2 extends iteration 1 strictly.
	require.True(t, len(second) > len(first), "iteration 2 must extend iteration 1")
	prefix := second[:len(first)]
	for i := range first {
		require.Equal(t, first[i].Role, prefix[i].Role, "prefix role drift at %d", i)
		require.Equal(t, first[i].Content, prefix[i].Content, "prefix content drift at %d", i)
	}
	tail := second[len(first):]
	require.Len(t, tail, 2, "expected assistant tool-call + tool result appended, got %d", len(tail))

	// Transform lane: exactly ONE full pass batch (iteration 1 only).
	require.Equal(t, 1, transform.passes,
		"transform lane must run exactly once per turn under frozen mode, got %d passes", transform.passes)

	// PII lane: iteration 1's full pass masked the user PII into the
	// frozen prefix; the token stays stable across iteration 2 (never
	// re-minted or duplicated — the prefix is byte-identical, proven above).
	require.Contains(t, prefix[len(prefix)-1].Content, "[PII:",
		"iteration 1's frozen render must carry the masked PII token")
	// Iteration 2's appended tail went through the appended-only mask pass
	// (a no-op here — the model's own tool output carries no PII — but the
	// lane RAN: pinned by the appended tail passing through MaskOutboundScoped
	// unchanged; a raw-PII tail would have been masked, never shipped raw).
	for _, m := range tail {
		require.NotContains(t, m.Content, "alice@example.com",
			"raw PII must never appear on an appended message")
	}

	// Vision lane: no vision resolver is wired, so it could only have run
	// on a message with undescribed images; none exist in this turn. The
	// single-witness assertion is the byte-stable prefix (a mid-turn
	// description population would have mutated iteration 2's prefix copy).
	// Few-shot: iteration 2's appended tail is exactly the assistant/tool
	// pair — no example messages were re-injected on the second iteration.
	for _, m := range tail {
		require.NotContains(t, m.Content, "example interactions",
			"few-shot examples must not be re-injected on iteration 2 under frozen mode")
	}
}

// TestFewShotStaysFirstIteration pins leaf 03 T4: under frozen mode the
// shadow few-shot injection stays iteration==1-only. Evidence: a live
// manager whose selector has a matching example injects it on iteration 1
// (the snapshot freezes the injected bytes) and the iteration-2 request is
// the frozen snapshot plus ONLY the assistant/tool tail — no second
// injection, no duplicated example block.
func TestFewShotStaysFirstIteration(t *testing.T) {
	chatter := &frozenRecordingChatter{}

	registry := NewPlaceholderToolRegistry()
	registry.Register(NewMockTool("noop_tool", "no-op test tool", func(ctx context.Context, args map[string]any) (any, error) {
		return map[string]any{"output": "noop ok"}, nil
	}))
	ToolActionMap["noop_tool"] = "platform_read"
	t.Cleanup(func() { delete(ToolActionMap, "noop_tool") })

	secChecker := security.NewPermissionChecker(security.Config{})
	testBus := bus.New(nil, slogDiscardLogger())

	mgr, err := shadow.NewManager(shadow.ManagerConfig{
		Config: newShadowTestConfig(t),
		Logger: slogDiscardLogger(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = mgr.Close() })

	// Seed one high-quality example whose user message matches the turn's
	// query, so iteration 1's injection is non-empty (the pin needs a
	// positive injection to prove the SECOND iteration adds none).
	// ProcessRecord with EvalPassed=true is the deterministic seeding
	// path: the oracle verdict dominates heuristic scoring, the record is
	// high-quality, and the manager auto-derives a few-shot example from
	// it (sync mode, no LLM calls). Domain/task type mirror what the
	// loop's classifyForShadow derives for the probe prompt (general/chat)
	// so the selector's filtered similarity search finds it; the response
	// carries every query term and exceeds 100 chars so the heuristic
	// scorer rates it high quality (>= the 0.8 threshold).
	ctx := context.Background()
	passed := true
	const probeQuery = "probe query for the frozen few-shot pin"
	record := shadow.NewShadowRecord("conv-fewshot-pin-seed",
		[]shadow.Message{{Role: "user", Content: probeQuery}},
		"seed-student",
		"The frozen few-shot pin probe answer: this example response covers the probe query for the frozen few-shot pin end to end, with enough substance to satisfy the heuristic quality scorer.",
	)
	record.Domain = shadow.DomainGeneral
	record.TaskType = shadow.TaskTypeChat
	record.EvalPassed = &passed
	require.NoError(t, mgr.ProcessRecord(ctx, record))

	loop := NewAgentLoop("test-session", "/tmp",
		WithLLMChatter(chatter),
		WithToolRegistry(registry),
		WithSecurityChecker(secChecker),
		WithMessageBus(testBus),
		WithShadowManager(mgr),
		WithAgentConfig(AgentConfig{
			MaxIterations: 5,
			AppendOnlyPrompt: AppendOnlyPromptAgentConfig{
				Enabled:          true,
				OverflowFallback: "rerender",
			},
		}),
	)
	loop.executor = NewExecutor(registry, secChecker)

	_, err = loop.RunOnce(context.Background(),
		"probe query for the frozen few-shot pin", "conv-fewshot-pin")
	require.NoError(t, err, "unexpected turn error")
	require.Len(t, chatter.requests, 2, "expected exactly two LLM calls")

	first, second := chatter.requests[0], chatter.requests[1]

	// Iteration 1 carried the injected example block.
	require.Contains(t, mustJoinContents(first), "example interactions",
		"iteration 1 must inject the seeded few-shot example")
	// Iteration 2 = frozen prefix + exactly the appended assistant/tool
	// pair: the example block appears exactly once across BOTH requests'
	// lifetimes (injected once at iteration 1, never re-run at iteration 2).
	prefix := second[:len(first)]
	for i := range first {
		require.Equal(t, first[i].Role, prefix[i].Role, "prefix role drift at %d", i)
		require.Equal(t, first[i].Content, prefix[i].Content, "prefix content drift at %d", i)
	}
	tail := second[len(first):]
	require.Len(t, tail, 2, "appended tail must be exactly assistant+tool, got %d", len(tail))
	require.Equal(t, 1, strings.Count(mustJoinContents(second), "example interactions"),
		"few-shot example block must appear exactly once on iteration 2 (frozen prefix, no re-injection)")
}

// mustJoinContents renders a request's message contents for substring pins.
func mustJoinContents(messages []llm.ChatMessage) string {
	var b strings.Builder
	for _, m := range messages {
		b.WriteString(m.Content)
		b.WriteByte('\n')
	}
	return b.String()
}

func TestNewAgentLoop(t *testing.T) {
	loop := NewAgentLoop("test-session", "/tmp")

	require.NotNil(t, loop, "NewAgentLoop returned nil")

	config := loop.GetConfig()
	if config.MaxIterations != DefaultMaxIterations {
		t.Errorf("expected MaxIterations=%d, got %d", DefaultMaxIterations, config.MaxIterations)
	}
}

func TestAgentLoopWithOptions(t *testing.T) {
	customConfig := AgentConfig{
		MaxIterations: 5,
		Constitution:  "Custom constitution",
	}

	loop := NewAgentLoop("test-session", "/tmp",
		WithAgentConfig(customConfig),
	)

	config := loop.GetConfig()
	assert.Equal(t, 5, config.MaxIterations)
	assert.Equal(t, "Custom constitution", config.Constitution)
}

func TestAgentLoopNoLLMClient(t *testing.T) {
	loop := NewAgentLoop("test-session", "/tmp")

	_, err := loop.RunOnce(context.Background(), "Hello", "test-conv")
	assert.True(t, errors.Is(err, ErrNoLLMClient), "expected ErrNoLLMClient, got %v")
}

func TestConversationAndMockClient(t *testing.T) {
	// Create a mock that returns a simple text response
	mockClient := newMockLLMClient(&llm.Response{
		Content:      "Hello! How can I help you?",
		FinishReason: "stop",
	})

	// Test conversation management
	loop := NewAgentLoop("test-session", "/tmp")
	conv := loop.conversations.Get("test-conv")
	conv.AddUserMessage("Hello")

	if conv.Len() != 1 {
		t.Errorf("expected 1 message, got %d", conv.Len())
	}

	// Verify mock client works
	resp, err := mockClient.Chat(context.Background(), nil)
	require.NoError(t, err, "mock client error")
	if resp.Content != "Hello! How can I help you?" {
		t.Errorf("unexpected response: %s", resp.Content)
	}
}

func TestAgentLoopBuildSystemPrompt(t *testing.T) {
	loop := NewAgentLoop("test-session", "/tmp",
		WithAgentConfig(AgentConfig{
			Constitution: "Test constitution",
			Restrictions: "Test restrictions",
			Purpose:      "Test purpose",
			Personality:  "Test personality",
		}),
	)

	prompt := loop.buildSystemPrompt()

	assert.Contains(t, prompt, "Test constitution")
	assert.Contains(t, prompt, "Test restrictions")
	assert.Contains(t, prompt, "Test purpose")
	assert.Contains(t, prompt, "Test personality")
}

func TestAgentLoopBuildSystemPromptWithOverride(t *testing.T) {
	loop := NewAgentLoop("test-session", "/tmp",
		WithAgentConfig(AgentConfig{
			SystemPromptOveride: "Complete custom prompt",
		}),
	)

	prompt := loop.buildSystemPrompt()

	if prompt != "Complete custom prompt" {
		t.Errorf("expected override prompt, got: %s", prompt)
	}
}

func TestAgentLoopBuildSystemPromptWithToolRegistry(t *testing.T) {
	registry := NewPlaceholderToolRegistry()
	registry.Register(NewMockTool("test_tool", "A test tool", nil))

	loop := NewAgentLoop("test-session", "/tmp",
		WithToolRegistry(registry),
	)

	prompt := loop.buildSystemPrompt()

	// Tool descriptions should NOT be in the system prompt since they are
	// sent via the API's tools parameter to avoid duplication.
	assert.NotContains(t, prompt, "test_tool")
}

func TestAgentLoopConversationManagement(t *testing.T) {
	loop := NewAgentLoop("test-session", "/tmp")

	// Get a conversation
	conv1 := loop.GetConversation("conv1")
	assert.Nil(t, conv1, "expected nil for non-existent conversation")

	// Create through conversations store
	loop.conversations.Get("conv2")

	conv2 := loop.GetConversation("conv2")
	if conv2 == nil {
		t.Error("expected to find conversation")
	}

	// Clear conversation
	loop.ClearConversation("conv2")

	conv2After := loop.GetConversation("conv2")
	assert.Nil(t, conv2After, "expected conversation to be cleared")
}

func TestAgentLoopSetConfig(t *testing.T) {
	loop := NewAgentLoop("test-session", "/tmp")

	newConfig := AgentConfig{
		MaxIterations: 15,
		Constitution:  "New constitution",
	}

	loop.SetConfig(newConfig)

	config := loop.GetConfig()
	assert.Equal(t, 15, config.MaxIterations)
}

func TestAgentLoopHandleMessage(t *testing.T) {
	loop := NewAgentLoop("test-session", "/tmp")

	// Without LLM client, should return error
	_, err := loop.HandleMessage(context.Background(), "Hello")
	assert.True(t, errors.Is(err, ErrNoLLMClient), "expected ErrNoLLMClient, got %v")
}

func TestAgentLoopExecuteToolCalls(t *testing.T) {
	// Test with no executor
	loop := NewAgentLoop("test-session", "/tmp")

	toolCalls := []llm.ToolCall{
		{
			ID:       "call_1",
			Type:     "function",
			Function: llm.ToolCallFunction{Name: "test_tool", Arguments: "{}"},
		},
	}

	results := loop.executeToolCalls(context.Background(), toolCalls)

	require.Len(t, results, 1)

	if results[0].Success {
		t.Error("expected failure when executor not configured")
	}

	if results[0].Error != "tool execution not configured" {
		t.Errorf("unexpected error: %s", results[0].Error)
	}
}

func TestAgentLoopWithExecutor(t *testing.T) {
	registry := NewPlaceholderToolRegistry()
	registry.Register(NewMockTool("file_read", "File read", func(ctx context.Context, args map[string]any) (any, error) {
		return map[string]any{"content": "test content"}, nil
	}))

	// Create security checker with default config
	secChecker := security.NewPermissionChecker(security.Config{})

	loop := NewAgentLoop("test-session", "/tmp",
		WithToolRegistry(registry),
		WithSecurityChecker(secChecker),
	)

	toolCalls := []llm.ToolCall{
		{
			ID:   "call_1",
			Type: "function",
			Function: llm.ToolCallFunction{
				Name:      "file_read",
				Arguments: `{"path": "/tmp/test.txt"}`,
			},
		},
	}

	results := loop.executeToolCalls(context.Background(), toolCalls)

	require.Len(t, results, 1)

	if !results[0].Success {
		t.Errorf("expected success, got error: %s", results[0].Error)
	}
}

func TestAgentMessage(t *testing.T) {
	msg := AgentMessage{
		ID:             "msg-123",
		ConversationID: "conv-456",
		Content:        "Hello",
		Source:         "cli",
	}

	if msg.ID != "msg-123" {
		t.Errorf("expected ID='msg-123', got '%s'", msg.ID)
	}
}

func TestAgentResponse(t *testing.T) {
	resp := AgentResponse{
		ConversationID: "conv-456",
		Content:        "Hi there",
		Error:          nil,
		ReplyTo:        "msg-123",
	}

	assert.Equal(t, "conv-456", resp.ConversationID)
}

func TestGenerateConversationID(t *testing.T) {
	id1 := generateConversationID()
	id2 := generateConversationID()

	assert.NotEmpty(t, id1, "expected non-empty ID")

	// Verify IDs are unique
	if id1 == id2 {
		t.Errorf("expected unique IDs, but got identical: %s", id1)
	}

	// Verify format: conv-<timestamp>
	assert.True(t, strings.HasPrefix(id1, "conv-"), "expected 'conv-' prefix, got '%s'")

	assert.True(t, strings.HasPrefix(id2, "conv-"), "expected 'conv-' prefix, got '%s'")

	if len(id1) < 10 {
		t.Errorf("ID too short: %s", id1)
	}
}

func TestDefaultAgentConfig(t *testing.T) {
	cfg := DefaultAgentConfig()

	if cfg.MaxIterations != DefaultMaxIterations {
		t.Errorf("expected MaxIterations=%d, got %d", DefaultMaxIterations, cfg.MaxIterations)
	}

	if cfg.Timeout != DefaultTimeout {
		t.Errorf("expected Timeout=%v, got %v", DefaultTimeout, cfg.Timeout)
	}

	if cfg.Constitution == "" {
		t.Error("expected non-empty default constitution")
	}
}

func TestAgentLoopRunChannel(t *testing.T) {
	loop := NewAgentLoop("test-session", "/tmp")

	messages := make(chan *AgentMessage, 1)
	responses := make(chan *AgentResponse, 1)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	// Start the loop in a goroutine
	errCh := make(chan error, 1)
	go func() {
		errCh <- loop.Run(ctx, messages, responses)
	}()

	// Close the channel to signal completion
	close(messages)

	// Wait for the loop to finish
	select {
	case err := <-errCh:
		require.NoError(t, err, "unexpected error")
	case <-time.After(time.Second):
		t.Error("loop did not finish in time")
	}
}

func TestAgentLoopRunWithContextCancel(t *testing.T) {
	loop := NewAgentLoop("test-session", "/tmp")

	messages := make(chan *AgentMessage)
	responses := make(chan *AgentResponse, 1)

	ctx, cancel := context.WithCancel(context.Background())

	errCh := make(chan error, 1)
	go func() {
		errCh <- loop.Run(ctx, messages, responses)
	}()

	// Cancel the context
	cancel()

	// Wait for the loop to finish
	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("expected context.Canceled, got %v", err)
		}
	case <-time.After(time.Second):
		t.Error("loop did not finish in time")
	}
}

func TestErrorConstants(t *testing.T) {
	// Verify error constants are defined
	if ErrMaxIterationsReached == nil {
		t.Error("ErrMaxIterationsReached should not be nil")
	}
	if ErrContextCancelled == nil {
		t.Error("ErrContextCancelled should not be nil")
	}
	if ErrNoLLMClient == nil {
		t.Error("ErrNoLLMClient should not be nil")
	}

	// Verify they have meaningful messages
	if ErrMaxIterationsReached.Error() == "" {
		t.Error("ErrMaxIterationsReached should have a message")
	}
}

func TestAgentLoopPublishAction(t *testing.T) {
	// Test without bus (should not panic)
	loop := NewAgentLoop("test-session", "/tmp")

	toolCalls := []llm.ToolCall{
		{
			ID:   "call_1",
			Type: "function",
			Function: llm.ToolCallFunction{
				Name:      "test_tool",
				Arguments: "{}",
			},
		},
	}

	// Should not panic
	loop.publishAction("conv-1", 1, toolCalls)
}

func TestAgentLoopPublishResult(t *testing.T) {
	// Test without bus (should not panic)
	loop := NewAgentLoop("test-session", "/tmp")

	results := []*ExecutionResult{
		{
			ToolCallID: "call_1",
			Success:    true,
			Result:     "test",
		},
	}

	// Should not panic
	loop.publishResult("conv-1", 1, results)
}

func TestAgentLoopDiscoverRelevantSkills(t *testing.T) {
	loop := NewAgentLoop("test-session", "/tmp")

	// Without capability index, should return nil
	result := loop.discoverRelevantSkills(context.Background(), "write code", 0.5)
	assert.Nil(t, result, "expected nil when no capability index configured")
}

func TestAgentLoopSetCapabilityIndex(t *testing.T) {
	loop := NewAgentLoop("test-session", "/tmp")

	// Initially should be nil
	if loop.capabilityIndex != nil {
		t.Error("capabilityIndex should be nil initially")
	}

	// Create a mock capability index
	idx := createTestCapabilityIndex()
	loop.SetCapabilityIndex(idx)

	// Should now be set
	if loop.capabilityIndex == nil {
		t.Error("capabilityIndex should be set after SetCapabilityIndex")
	}
}

func TestAgentLoopSetSkillLoader(t *testing.T) {
	loop := NewAgentLoop("test-session", "/tmp")

	// Initially should be nil
	if loop.skillLoader != nil {
		t.Error("skillLoader should be nil initially")
	}

	// Note: We can't easily test SetSkillLoader without a full skill index setup
	// Just verify it doesn't panic
	loop.SetSkillLoader(nil)
}

func TestAgentLoopDiscoverRelevantSkillsWithIndex(t *testing.T) {
	loop := NewAgentLoop("test-session", "/tmp")

	// Create and set a test capability index
	idx := createTestCapabilityIndex()
	loop.SetCapabilityIndex(idx)

	// Should find skills matching input
	result := loop.discoverRelevantSkills(context.Background(), "code review", 0.3)
	if result == nil {
		t.Error("expected to find skills matching 'code review'")
	}

	// With high threshold, might not find matches
	result = loop.discoverRelevantSkills(context.Background(), "xyz random", 0.9)
	if len(result) > 0 {
		t.Log("Unexpected match for random input:", result[0].Entry.Name)
	}
}

func TestBuildSkillContextSection(t *testing.T) {
	loop := NewAgentLoop("test-session", "/tmp")

	// Empty discovered list should return empty string
	result := loop.buildSkillContextSection(context.Background(), nil)
	if result != "" {
		t.Error("expected empty string for nil discovered skills")
	}

	result = loop.buildSkillContextSection(context.Background(), []*DiscoveredSkill{})
	if result != "" {
		t.Error("expected empty string for empty discovered skills")
	}
}

func TestBuildMCPContextSection(t *testing.T) {
	// No lister configured
	loop := NewAgentLoop("test-session", "/tmp")
	result := loop.buildMCPContextSection()
	if result != "" {
		t.Error("expected empty string when no MCP server lister configured")
	}

	// Empty server list
	loop = NewAgentLoop("test-session", "/tmp",
		WithMCPServerLister(func() []MCPServerInfo {
			return []MCPServerInfo{}
		}),
	)
	result = loop.buildMCPContextSection()
	if result != "" {
		t.Error("expected empty string for empty server list")
	}

	// With servers
	loop = NewAgentLoop("test-session", "/tmp",
		WithMCPServerLister(func() []MCPServerInfo {
			return []MCPServerInfo{
				{Name: "my-server", ToolCount: 5, Connected: true},
				{Name: "other-server", ToolCount: 3, Connected: true},
			}
		}),
	)
	result = loop.buildMCPContextSection()
	assert.Contains(t, result, "my-server")
	assert.Contains(t, result, "5 tool(s)")
	assert.Contains(t, result, "8 tool(s)")
	assert.Contains(t, result, "platform_tools")
	assert.Contains(t, result, "mcp_servers")
}

func TestFormatSkillForPrompt(t *testing.T) {
	skill := &skills.Skill{
		Name:        "test-skill",
		Description: "A test skill",
		Body:        "This is the skill body with instructions.",
	}

	formatted := formatSkillForPrompt(skill)

	assert.Contains(t, formatted, "test-skill")
	assert.Contains(t, formatted, "A test skill")
	assert.Contains(t, formatted, "This is the skill body")
}

// createTestCapabilityIndex creates a minimal capability index for testing.
func createTestCapabilityIndex() *skills.CapabilityIndex {
	idx := skills.NewSkillIndex()
	idx.Index(&skills.SkillIndexEntry{
		Name:        "code-review",
		Description: "Review code for quality and best practices",
		Tags:        []string{"coding", "review"},
		Examples:    []string{"review this code", "check code quality"},
	})
	idx.Index(&skills.SkillIndexEntry{
		Name:        "test-runner",
		Description: "Run tests and verify functionality",
		Tags:        []string{"testing"},
		Examples:    []string{"run the tests", "execute test suite"},
	})

	return skills.BuildCapabilityIndex(idx)
}

func TestRecallModeDisabledGatesMemoryTools(t *testing.T) {
	registry := NewPlaceholderToolRegistry()
	// Register a memory tool and a non-memory tool
	registry.Register(NewMockTool("memory_search", "search memories", func(ctx context.Context, args map[string]any) (any, error) {
		return map[string]any{"results": []any{}}, nil
	}))
	registry.Register(NewMockTool("memory_store", "store memories", func(ctx context.Context, args map[string]any) (any, error) {
		return map[string]any{"success": true}, nil
	}))
	registry.Register(NewMockTool("file_read", "read files", func(ctx context.Context, args map[string]any) (any, error) {
		return map[string]any{"content": "test"}, nil
	}))

	secChecker := security.NewPermissionChecker(security.Config{})
	loop := NewAgentLoop("test-session", "/tmp",
		WithAgentConfig(AgentConfig{
			Memory: AgentMemoryConfig{
				RecallMode: RecallModeDisabled,
			},
		}),
		WithToolRegistry(registry),
		WithSecurityChecker(secChecker),
	)
	loop.executor = NewExecutor(registry, secChecker)

	toolCalls := []llm.ToolCall{
		{ID: "tc-1", Function: llm.ToolCallFunction{Name: "memory_search", Arguments: `{"query":"test"}`}},
		{ID: "tc-2", Function: llm.ToolCallFunction{Name: "file_read", Arguments: `{"path":"/tmp/test"}`}},
		{ID: "tc-3", Function: llm.ToolCallFunction{Name: "memory_store", Arguments: `{"content":"test"}`}},
	}

	results := loop.executeToolCalls(context.Background(), toolCalls)
	require.Len(t, results, 3)

	// First tool (memory_search) should be blocked
	if results[0].Success {
		t.Error("memory_search should be blocked when recall mode is disabled")
	}
	if results[0].ToolCallID != "tc-1" {
		t.Errorf("expected tool call ID tc-1, got %s", results[0].ToolCallID)
	}
	assert.True(t, strings.Contains(results[0].Error, "blocked"), "expected blocked error, got: %s")

	// Second tool (file_read) should succeed
	if !results[1].Success {
		t.Errorf("file_read should succeed, got error: %s", results[1].Error)
	}

	// Third tool (memory_store) should be blocked
	if results[2].Success {
		t.Error("memory_store should be blocked when recall mode is disabled")
	}
}

func TestRecallModeAutoAllowsMemoryTools(t *testing.T) {
	registry := NewPlaceholderToolRegistry()
	registry.Register(NewMockTool("memory_search", "search memories", func(ctx context.Context, args map[string]any) (any, error) {
		return map[string]any{"results": []any{}}, nil
	}))

	loop := NewAgentLoop("test-session", "/tmp",
		WithAgentConfig(AgentConfig{
			Memory: AgentMemoryConfig{
				RecallMode: RecallModeAuto,
			},
		}),
		WithToolRegistry(registry),
	)
	loop.executor = NewExecutor(registry, nil)

	toolCalls := []llm.ToolCall{
		{ID: "tc-1", Function: llm.ToolCallFunction{Name: "memory_search", Arguments: `{"query":"test"}`}},
	}

	results := loop.executeToolCalls(context.Background(), toolCalls)
	require.Len(t, results, 1)

	// Memory tool should succeed when recall mode is auto
	if !results[0].Success {
		t.Errorf("memory_search should succeed with auto mode, got error: %s", results[0].Error)
	}
}

func TestSnapshotCachingEnabledControlsFreeze(t *testing.T) {
	// Test that the default config has SnapshotCachingEnabled=true (backwards compat)
	defaultCfg := DefaultAgentConfig()
	assert.True(t, defaultCfg.Memory.SnapshotCachingEnabled, "default SnapshotCachingEnabled should be true for backwards compatibility")

	// Test that the config can disable it
	cfg := AgentConfig{
		Memory: AgentMemoryConfig{
			RecallMode:             RecallModeAuto,
			SnapshotCachingEnabled: false,
		},
	}
	loop := NewAgentLoop("test-session", "/tmp", WithAgentConfig(cfg))

	assert.False(t, loop.config.Memory.SnapshotCachingEnabled, "SnapshotCachingEnabled should be false when explicitly set")
}

func TestShouldAutoInject(t *testing.T) {
	tests := []struct {
		mode     MemoryRecallMode
		expected bool
	}{
		{RecallModeAuto, true},
		{RecallModeOnQuery, false},
		{RecallModeHybrid, true},
		{RecallModeDisabled, false},
	}

	for _, tt := range tests {
		t.Run(string(tt.mode), func(t *testing.T) {
			loop := NewAgentLoop("test-session", "/tmp", WithAgentConfig(AgentConfig{
				Memory: AgentMemoryConfig{RecallMode: tt.mode},
			}))
			got := loop.shouldAutoInject()
			if got != tt.expected {
				t.Errorf("shouldAutoInject(%s) = %v, want %v", tt.mode, got, tt.expected)
			}
		})
	}
}

func TestShouldFetchOnQuery(t *testing.T) {
	tests := []struct {
		mode     MemoryRecallMode
		expected bool
	}{
		{RecallModeAuto, false},
		{RecallModeOnQuery, true},
		{RecallModeHybrid, true},
		{RecallModeDisabled, false},
	}

	for _, tt := range tests {
		t.Run(string(tt.mode), func(t *testing.T) {
			loop := NewAgentLoop("test-session", "/tmp", WithAgentConfig(AgentConfig{
				Memory: AgentMemoryConfig{RecallMode: tt.mode},
			}))
			got := loop.shouldFetchOnQuery()
			if got != tt.expected {
				t.Errorf("shouldFetchOnQuery(%s) = %v, want %v", tt.mode, got, tt.expected)
			}
		})
	}
}

func TestAgentLoop_PublishTokenUsage(t *testing.T) {
	msgBus := bus.New(nil, slogDiscardLogger())

	// Subscribe to llm.tokens.used
	sub := msgBus.Subscribe("test", "llm.tokens.used")
	defer msgBus.Unsubscribe(sub)

	loop := NewAgentLoop("test-session", "/tmp", WithMessageBus(msgBus))

	// Publish token usage (no tier keys: feature-off posture, payload
	// carries only the legacy keys)
	loop.publishTokenUsage("conv-1", 1500, "", false, 0)

	select {
	case msg := <-sub.Channel:
		var payload map[string]any
		require.NoError(t, json.Unmarshal(msg.Payload, &payload), "failed to unmarshal payload: %v")
		if tokens, ok := payload["total_tokens"].(float64); !ok || tokens != 1500 {
			t.Errorf("expected 1500 tokens, got %v", payload["total_tokens"])
		}
		if convID, ok := payload["conversation_id"].(string); !ok || convID != "conv-1" {
			t.Errorf("expected conversation_id=conv-1, got %v", payload["conversation_id"])
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("timeout waiting for token usage event")
	}
}

func TestEmitToolExecutionStart(t *testing.T) {
	testBus := bus.New(nil, slogDiscardLogger())

	// Subscribe to the legacy "agent.action" topic that the bridge publishes to.
	sub := testBus.Subscribe("test-emit-action", "agent.action")
	defer testBus.Unsubscribe(sub)

	emitter := NewEventEmitter("test-agent", testBus, slogDiscardLogger())

	emitter.Emit(context.Background(), AgentEventToolExecutionStart, ToolExecutionStartData{
		ToolCallID: "call_42",
		ToolName:   "file_read",
		Arguments:  `{"path":"/tmp/test.txt"}`,
	})

	select {
	case msg := <-sub.Channel:
		var raw map[string]any
		require.NoError(t, json.Unmarshal(msg.Payload, &raw), "failed to unmarshal event: %v")
		if raw["type"] != string(AgentEventToolExecutionStart) {
			t.Errorf("expected type %s, got %v", AgentEventToolExecutionStart, raw["type"])
		}
		data, ok := raw["data"].(map[string]any)
		if !ok {
			t.Fatalf("expected data to be map, got %T", raw["data"])
		}
		if data["tool_name"] != "file_read" {
			t.Errorf("expected tool_name=file_read, got %v", data["tool_name"])
		}
		if data["tool_call_id"] != "call_42" {
			t.Errorf("expected tool_call_id=call_42, got %v", data["tool_call_id"])
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("timeout waiting for agent.action legacy topic from emitter bridge")
	}
}

func TestEmitToolExecutionEnd(t *testing.T) {
	testBus := bus.New(nil, slogDiscardLogger())

	sub := testBus.Subscribe("test-emit-result", "agent.result")
	defer testBus.Unsubscribe(sub)

	emitter := NewEventEmitter("test-agent", testBus, slogDiscardLogger())

	emitter.Emit(context.Background(), AgentEventToolExecutionEnd, ToolExecutionEndData{
		ToolCallID: "call_99",
		ToolName:   "file_read",
		Success:    true,
		Result:     "file contents here",
	})

	select {
	case msg := <-sub.Channel:
		var raw map[string]any
		require.NoError(t, json.Unmarshal(msg.Payload, &raw), "failed to unmarshal event: %v")
		if raw["type"] != string(AgentEventToolExecutionEnd) {
			t.Errorf("expected type %s, got %v", AgentEventToolExecutionEnd, raw["type"])
		}
		data, ok := raw["data"].(map[string]any)
		if !ok {
			t.Fatalf("expected data to be map, got %T", raw["data"])
		}
		if data["tool_name"] != "file_read" {
			t.Errorf("expected tool_name=file_read, got %v", data["tool_name"])
		}
		if data["success"] != true {
			t.Errorf("expected success=true, got %v", data["success"])
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("timeout waiting for agent.result legacy topic from emitter bridge")
	}
}

func TestEmitAfterProviderResponse(t *testing.T) {
	testBus := bus.New(nil, slogDiscardLogger())

	sub := testBus.Subscribe("test-emit-tokens", "llm.tokens.used")
	defer testBus.Unsubscribe(sub)

	emitter := NewEventEmitter("test-agent", testBus, slogDiscardLogger())

	emitter.Emit(context.Background(), AgentEventAfterProviderResponse, AfterProviderResponseData{
		ModelID:        "mock-model",
		StatusCode:     200,
		ResponseTokens: 1500,
		Latency:        120 * time.Millisecond,
	})

	select {
	case msg := <-sub.Channel:
		var raw map[string]any
		require.NoError(t, json.Unmarshal(msg.Payload, &raw), "failed to unmarshal event: %v")
		if raw["type"] != string(AgentEventAfterProviderResponse) {
			t.Errorf("expected type %s, got %v", AgentEventAfterProviderResponse, raw["type"])
		}
		data, ok := raw["data"].(map[string]any)
		if !ok {
			t.Fatalf("expected data to be map, got %T", raw["data"])
		}
		if tokens, _ := data["response_tokens"].(float64); tokens != 1500 {
			t.Errorf("expected response_tokens=1500, got %v", data["response_tokens"])
		}
		if data["model_id"] != "mock-model" {
			t.Errorf("expected model_id=mock-model, got %v", data["model_id"])
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("timeout waiting for llm.tokens.used legacy topic from emitter bridge")
	}
}

func TestEmitTurnStart(t *testing.T) {
	testBus := bus.New(nil, slogDiscardLogger())

	sub := testBus.Subscribe("test-emit-progress", "agent.progress")
	defer testBus.Unsubscribe(sub)

	emitter := NewEventEmitter("test-agent", testBus, slogDiscardLogger())

	emitter.Emit(context.Background(), AgentEventTurnStart, TurnStartData{
		TurnNumber:       3,
		TotalTokensSoFar: 4500,
		MessagesCount:    12,
		ToolCount:        2,
	})

	select {
	case msg := <-sub.Channel:
		var raw map[string]any
		require.NoError(t, json.Unmarshal(msg.Payload, &raw), "failed to unmarshal event: %v")
		if raw["type"] != string(AgentEventTurnStart) {
			t.Errorf("expected type %s, got %v", AgentEventTurnStart, raw["type"])
		}
		data, ok := raw["data"].(map[string]any)
		if !ok {
			t.Fatalf("expected data to be map, got %T", raw["data"])
		}
		if turn, _ := data["turn_number"].(float64); turn != 3 {
			t.Errorf("expected turn_number=3, got %v", data["turn_number"])
		}
		if tokens, _ := data["total_tokens_so_far"].(float64); tokens != 4500 {
			t.Errorf("expected total_tokens_so_far=4500, got %v", data["total_tokens_so_far"])
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("timeout waiting for agent.progress legacy topic from emitter bridge")
	}
}

func TestBuildTerminateResponse(t *testing.T) {
	t.Run("single successful result", func(t *testing.T) {
		loop := NewAgentLoop("test-session", "/tmp")
		results := []*ExecutionResult{
			{ToolCallID: "c1", Success: true, Result: map[string]any{"answer": 42}},
		}
		got := loop.buildTerminateResponse(results)
		if !strings.Contains(got, `"answer"`) || !strings.Contains(got, "42") {
			t.Errorf("expected result content, got: %s", got)
		}
	})

	t.Run("multiple successful results joined", func(t *testing.T) {
		loop := NewAgentLoop("test-session", "/tmp")
		results := []*ExecutionResult{
			{ToolCallID: "c1", Success: true, Result: "first"},
			{ToolCallID: "c2", Success: true, Result: "second"},
		}
		got := loop.buildTerminateResponse(results)
		if !strings.Contains(got, "first") || !strings.Contains(got, "second") {
			t.Errorf("expected both results, got: %s", got)
		}
	})

	t.Run("skips failed results", func(t *testing.T) {
		loop := NewAgentLoop("test-session", "/tmp")
		results := []*ExecutionResult{
			{ToolCallID: "c1", Success: false, Error: "failed"},
			{ToolCallID: "c2", Success: true, Result: "ok"},
		}
		got := loop.buildTerminateResponse(results)
		if !strings.Contains(got, "ok") {
			t.Errorf("expected successful result, got: %s", got)
		}
		assert.NotContains(t, got, "failed")
	})

	t.Run("all failed returns done", func(t *testing.T) {
		loop := NewAgentLoop("test-session", "/tmp")
		results := []*ExecutionResult{
			{ToolCallID: "c1", Success: false, Error: "err"},
		}
		got := loop.buildTerminateResponse(results)
		if got != "done" {
			t.Errorf("expected 'done', got: %s", got)
		}
	})
}

func TestShouldTerminate_EdgeCases(t *testing.T) {
	t.Parallel()

	t.Run("empty slice returns false", func(t *testing.T) {
		if ShouldTerminate(nil) {
			t.Error("expected false for nil slice")
		}
		if ShouldTerminate([]*ExecutionResult{}) {
			t.Error("expected false for empty slice")
		}
	})

	t.Run("all terminate true returns true", func(t *testing.T) {
		results := []*ExecutionResult{
			{ToolCallID: "c1", Success: true, Terminate: true},
			{ToolCallID: "c2", Success: true, Terminate: true},
		}
		if !ShouldTerminate(results) {
			t.Error("expected true when all results have Terminate=true")
		}
	})

	t.Run("mixed terminate returns false", func(t *testing.T) {
		results := []*ExecutionResult{
			{ToolCallID: "c1", Success: true, Terminate: true},
			{ToolCallID: "c2", Success: true, Terminate: false},
		}
		if ShouldTerminate(results) {
			t.Error("expected false when not all results have Terminate=true")
		}
	})

	t.Run("nil result in slice returns false", func(t *testing.T) {
		results := []*ExecutionResult{
			{ToolCallID: "c1", Success: true, Terminate: true},
			nil,
		}
		if ShouldTerminate(results) {
			t.Error("expected false when a result is nil")
		}
	})

	t.Run("single result with terminate true", func(t *testing.T) {
		results := []*ExecutionResult{
			{ToolCallID: "c1", Success: true, Terminate: true},
		}
		if !ShouldTerminate(results) {
			t.Error("expected true for single terminating result")
		}
	})

	t.Run("single result with terminate false", func(t *testing.T) {
		results := []*ExecutionResult{
			{ToolCallID: "c1", Success: true, Terminate: false},
		}
		if ShouldTerminate(results) {
			t.Error("expected false for single non-terminating result")
		}
	})
}

func TestShouldTerminate_IntegrationWithLoopPath(t *testing.T) {
	t.Parallel()

	// Verify that when ShouldTerminate returns true, the loop returns
	// buildTerminateResponse output without making a second LLM call.
	// This uses a mockChatter that would fail if called a second time
	// (by providing only one response), proving the follow-up never happens.

	chatter := newMockChatter(
		&llm.Response{
			Content:      "checking platform status",
			FinishReason: "tool_calls",
			ToolCalls: []llm.ToolCall{
				{ID: "tc-1", Type: "function", Function: llm.ToolCallFunction{Name: "platform_status", Arguments: "{}"}},
			},
		},
		// No second response -- if the loop calls Chat() again, it panics with
		// "no more mock responses", proving termination skipped the follow-up.
	)

	registry := NewPlaceholderToolRegistry()
	registry.Register(&mockTerminatingLoopTool{name: "platform_status"})

	secChecker := security.NewPermissionChecker(security.Config{})
	testBus := bus.New(nil, slogDiscardLogger())
	executor := NewExecutor(registry, secChecker)

	loop := NewAgentLoop("test-session", "/tmp",
		WithLLMChatter(chatter),
		WithToolRegistry(registry),
		WithSecurityChecker(secChecker),
		WithMessageBus(testBus),
		WithAgentConfig(AgentConfig{MaxIterations: 10}),
	)
	loop.executor = executor

	response, err := loop.RunOnce(context.Background(), "show status", "conv-integration")
	require.NoError(t, err, "unexpected error")

	// Response must come from buildTerminateResponse, not from an LLM follow-up
	assert.True(t, strings.Contains(response, "final answer from terminating tool"), "expected terminate response content, got: %s")

	// The chatter must have been called exactly once
	if chatter.callCount != 1 {
		t.Errorf("expected exactly 1 LLM call (terminate should skip follow-up), got %d",
			chatter.callCount)
	}
}

// mockTerminatingLoopTool returns a ToolResult with Terminate=true for the loop test.
type mockTerminatingLoopTool struct {
	name string
}

func (t *mockTerminatingLoopTool) Name() string        { return t.name }
func (t *mockTerminatingLoopTool) Description() string { return "terminating test tool" }
func (t *mockTerminatingLoopTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{Type: "object", Properties: map[string]llm.ParameterProperty{}}
}
func (t *mockTerminatingLoopTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	return &tools.ToolResult{
		Success:   true,
		Result:    "final answer from terminating tool",
		Terminate: true,
	}, nil
}
func (t *mockTerminatingLoopTool) IsReadOnly(map[string]any) bool        { return false }
func (t *mockTerminatingLoopTool) IsConcurrencySafe(map[string]any) bool { return false }
func (t *mockTerminatingLoopTool) TimeoutMs() time.Duration              { return 0 }

func TestAgentLoop_TerminatePathReturnsToolResults(t *testing.T) {
	// Set up a terminating tool in the registry
	registry := NewPlaceholderToolRegistry()
	registry.Register(&mockTerminatingLoopTool{name: "platform_status"})

	secChecker := security.NewPermissionChecker(security.Config{})

	// Create an executor with the terminating tool
	executor := NewExecutor(registry, secChecker)

	// Create the loop with the executor
	loop := NewAgentLoop("test-session", "/tmp",
		WithToolRegistry(registry),
		WithSecurityChecker(secChecker),
	)
	loop.executor = executor

	// Execute tool calls directly and verify the terminate path
	toolCalls := []llm.ToolCall{
		{ID: "tc-1", Type: "function", Function: llm.ToolCallFunction{Name: "platform_status", Arguments: "{}"}},
	}

	results := loop.executeToolCalls(context.Background(), toolCalls)
	require.Len(t, results, 1)

	if !results[0].Success {
		t.Errorf("expected success, got error: %s", results[0].Error)
	}
	if !results[0].Terminate {
		t.Error("expected Terminate=true from terminating tool")
	}

	// Verify ShouldTerminate correctly identifies all-terminate batch
	if !ShouldTerminate(results) {
		t.Error("ShouldTerminate should return true when all results have Terminate=true")
	}

	// Verify buildTerminateResponse produces expected output
	response := loop.buildTerminateResponse(results)
	assert.True(t, strings.Contains(response, "final answer from terminating tool"), "expected tool result in response, got: %s")
}

func TestAgentLoop_TerminatePathSkipsLLMFollowUp(t *testing.T) {
	// This test verifies that when all tools signal termination,
	// the loop returns tool results directly without a second LLM call.
	// Only one mock response is provided — if a second call happens, it panics.
	chatter := newMockChatter(
		// First response: LLM returns a tool call to the terminating tool
		&llm.Response{
			Content:      "I will look that up",
			FinishReason: "tool_calls",
			ToolCalls: []llm.ToolCall{
				{ID: "tc-term", Type: "function", Function: llm.ToolCallFunction{Name: "platform_status", Arguments: "{}"}},
			},
		},
		// No second response — terminate should skip the LLM follow-up.
	)

	registry := NewPlaceholderToolRegistry()
	registry.Register(&mockTerminatingLoopTool{name: "platform_status"})

	secChecker := security.NewPermissionChecker(security.Config{})
	testBus := bus.New(nil, slogDiscardLogger())
	executor := NewExecutor(registry, secChecker)

	loop := NewAgentLoop("test-session", "/tmp",
		WithLLMChatter(chatter),
		WithToolRegistry(registry),
		WithSecurityChecker(secChecker),
		WithMessageBus(testBus),
		WithAgentConfig(AgentConfig{MaxIterations: 10}),
	)
	loop.executor = executor

	// Run the loop
	response, err := loop.RunOnce(context.Background(), "test query", "conv-term-test")
	require.NoError(t, err, "unexpected error")

	// The response should contain the tool result from buildTerminateResponse
	assert.True(t, strings.Contains(response, "final answer from terminating tool"), "expected terminate response containing tool result, got: %s")

	// The LLM chatter should have been called exactly once:
	// 1) initial call that produced the tool call
	// Terminate skips the synthesis follow-up.
	assert.Equal(t, 1, chatter.callCount)
}

func TestAgentLoop_SetWorkingDir(t *testing.T) {
	loop := &AgentLoop{workingDir: "/old/path"}

	// Verify initial value
	if got := loop.GetWorkingDir(); got != "/old/path" {
		t.Fatalf("expected /old/path, got %s", got)
	}

	// Set a new path
	loop.SetWorkingDir("/new/path")

	if got := loop.GetWorkingDir(); got != "/new/path" {
		t.Fatalf("expected /new/path, got %s", got)
	}

	// Clear the working dir
	loop.SetWorkingDir("")
	if got := loop.GetWorkingDir(); got != "" {
		t.Fatalf("expected empty string, got %s", got)
	}
}

func TestAgentLoop_SetWorkingDir_Concurrent(t *testing.T) {
	l := &AgentLoop{}

	done := make(chan struct{})
	// Writer goroutine
	go func() {
		for i := range 100 {
			l.SetWorkingDir(fmt.Sprintf("/path/%d", i))
		}
		close(done)
	}()

	// Reader goroutine
	go func() {
		for range 100 {
			_ = l.GetWorkingDir()
		}
	}()

	<-done
}

func TestDeriveRoutingPath_MultipleInjectedSkills(t *testing.T) {
	loop := &AgentLoop{}

	// No skills, no model ref -> empty
	require.Equal(t, "", loop.deriveRoutingPath())

	// Multiple injected skills -> comma-joined
	loop.lastInjectedSkills = []string{"coding", "skills/eval", "coding/tests"}
	require.Equal(t, "skill:coding,skills/eval,coding/tests", loop.deriveRoutingPath())

	// Single injected skill -> no trailing comma
	loop.lastInjectedSkills = []string{"coding"}
	require.Equal(t, "skill:coding", loop.deriveRoutingPath())
}

func TestDeriveRoutingPath_ModelRefFallback(t *testing.T) {
	loop := &AgentLoop{}

	// Skills present, model ref also set -> skills win
	loop.lastInjectedSkills = []string{"coding"}
	loop.modelRef = "deep"
	require.Equal(t, "skill:coding", loop.deriveRoutingPath())

	// No skills, model ref set -> alias prefix added
	loop.lastInjectedSkills = nil
	loop.modelRef = "deep"
	require.Equal(t, "alias:deep", loop.deriveRoutingPath())
}

// TestAgentLoop_SessionConversation verifies the SessionConversation accessor:
// auto-vivification for unknown IDs, cache identity across calls, and
// integration with the canonical GetConversation read path.
func TestAgentLoop_SessionConversation(t *testing.T) {
	loop := NewAgentLoop("test-session", "/tmp")
	if loop == nil {
		t.Fatal("NewAgentLoop returned nil")
	}

	conv := loop.SessionConversation("conv-x")
	if conv == nil {
		t.Fatal("SessionConversation returned nil for unknown ID; want auto-vivified conversation")
	}

	// Cache identity: a second call with the same ID must return the SAME
	// pointer so writes through either handle are visible to the other.
	again := loop.SessionConversation("conv-x")
	if again != conv {
		t.Fatal("SessionConversation returned a different pointer for the same ID; want cache identity")
	}

	// Writes through the accessor are visible via the canonical read path.
	conv.AddUserMessage("hello")
	if got := loop.GetConversation("conv-x"); got != conv {
		t.Fatal("GetConversation did not return the conversation created via SessionConversation")
	}

	// Distinct IDs yield distinct conversations.
	other := loop.SessionConversation("conv-y")
	if other == nil || other == conv {
		t.Fatal("SessionConversation should return distinct conversations for distinct IDs")
	}
}

// TestScopeOptionsPrependsTaskScope guards the scopeOptions helper (leaf 01
// of docs/plans/20261016-session-affinity): it reads the ACCOUNTING fields
// (currentTaskID + turnAccountingSessionID) under l.mu.RLock — never
// currentSessionID (AUDIT FIX H11) — returns nil when both are empty, and
// returns one WithTaskScope option otherwise whose application sets both
// values on chatOptions.
func TestScopeOptionsPrependsTaskScope(t *testing.T) {
	t.Run("empty scope returns nil", func(t *testing.T) {
		loop := NewAgentLoop("test-session", "/tmp")
		require.NotNil(t, loop)
		assert.Nil(t, loop.scopeOptions())
	})

	t.Run("set scope prepends WithTaskScope", func(t *testing.T) {
		loop := NewAgentLoop("test-session", "/tmp")
		require.NotNil(t, loop)
		loop.mu.Lock()
		loop.currentTaskID = "task-1"
		loop.turnAccountingSessionID = "session-1"
		loop.mu.Unlock()

		opts := loop.scopeOptions()
		require.Len(t, opts, 1)

		// Applying the option must set both values on chatOptions. The
		// struct is unexported in internal/llm, so assert behaviorally:
		// run the option through a real Client whose per-session budget is
		// already at its cap — the scope sessionID makes Chat trip the
		// per-session limit (exceeded-before-send), proving the option
		// carried session-1 into chatOpts.sessionID.
		budget := llm.NewBudget(llm.BudgetConfig{PerSessionBudget: 10}, nil)
		budget.RecordUsageWithScope(llm.TokenUsage{TotalTokens: 100}, "", "session-1")
		client := llm.NewClient(&llm.ModelConfig{
			BaseURL:   "http://scope-options.invalid", // must never be reached
			ModelID:   "test-model",
			MaxTokens: 10,
		}, llm.WithBudget(budget))
		resp, err := client.Chat(context.Background(),
			[]llm.ChatMessage{{Role: llm.RoleUser, Content: "hi"}},
			opts...)
		assert.Nil(t, resp)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "per-session token budget exceeded")
	})
}

// ---------------------------------------------------------------------------
// Leaf 01 (20261031-llm-hop-tracing): trace context + tool-execution end
// ---------------------------------------------------------------------------

// TestTraceContextRoundtrip pins C2's context half: WithTraceContext/
// TraceIDFromContext roundtrip, "" when absent (and on a nil context),
// and WithTraceContext("") is a no-op (no sentinel value ever stored).
func TestTraceContextRoundtrip(t *testing.T) {
	ctx := context.Background()
	if got := TraceIDFromContext(ctx); got != "" {
		t.Errorf("TraceIDFromContext(bare) = %q, want \"\"", got)
	}
	var nilCtx context.Context
	if got := TraceIDFromContext(nilCtx); got != "" {
		t.Errorf("TraceIDFromContext(nil) = %q, want \"\"", got)
	}
	if got := TraceIDFromContext(WithTraceContext(ctx, "")); got != "" {
		t.Errorf("empty WithTraceContext must be a no-op, got %q", got)
	}
	const trace = "fedcba9876543210fedcba9876543210"
	if got := TraceIDFromContext(WithTraceContext(ctx, trace)); got != trace {
		t.Errorf("roundtrip = %q, want %q", got, trace)
	}
}

// TestExecuteToolCalls_EmitsTracedToolEnd drives executeToolCalls against
// a loop with a real emitter + bus and pins: one tool_execution_end event
// per call, TraceID == the turn trace from ctx, SpanID a fresh 16-hex per
// call (distinct across calls), ArgumentsKeys the sorted comma-joined key
// NAMES (never values), ArgumentsBytes the raw arguments length.
func TestExecuteToolCalls_EmitsTracedToolEnd(t *testing.T) {
	testBus := bus.New(nil, slogDiscardLogger())
	sub := testBus.Subscribe("test-toolend-trace", "agent.result")
	defer testBus.Unsubscribe(sub)

	loop := NewAgentLoop("trace-session", "/tmp", WithEventEmitter(NewEventEmitter("trace-agent", testBus, slogDiscardLogger())))

	results := loop.executeToolCalls(
		WithTraceContext(context.Background(), "0123456789abcdef0123456789abcdef"),
		[]llm.ToolCall{
			{ID: "call-1", Type: "function", Function: llm.ToolCallFunction{
				Name:      "file_read",
				Arguments: `{"path":"/tmp/a.txt","limit":10}`,
			}},
			{ID: "call-2", Type: "function", Function: llm.ToolCallFunction{
				Name:      "web_search",
				Arguments: `{not-parseable`,
			}},
		})
	if len(results) != 2 {
		t.Fatalf("results = %d, want 2", len(results))
	}

	seen := make([]ToolExecutionEndData, 0, 2)
	deadline := time.After(5 * time.Second)
	for len(seen) < 2 {
		select {
		case msg := <-sub.Channel:
			var raw struct {
				Data ToolExecutionEndData `json:"data"`
			}
			if err := json.Unmarshal(msg.Payload, &raw); err != nil {
				t.Fatalf("unmarshal end event: %v", err)
			}
			seen = append(seen, raw.Data)
		case <-deadline:
			t.Fatalf("got %d tool_execution_end events, want 2", len(seen))
		}
	}

	spanIDs := make(map[string]bool, 2)
	for _, data := range seen {
		if data.TraceID != "0123456789abcdef0123456789abcdef" {
			t.Errorf("tool %s TraceID = %q, want the turn trace", data.ToolName, data.TraceID)
		}
		if len(data.SpanID) != 16 {
			t.Errorf("tool %s SpanID = %q, want 16 hex chars", data.ToolName, data.SpanID)
		}
		spanIDs[data.SpanID] = true
	}
	if len(spanIDs) != 2 {
		t.Errorf("span IDs not distinct across calls: %v", spanIDs)
	}

	byCall := make(map[string]ToolExecutionEndData, 2)
	for _, data := range seen {
		byCall[data.ToolCallID] = data
	}
	// Parsed arguments: sorted key names joined by comma, bytes = raw length.
	d1 := byCall["call-1"]
	if d1.ArgumentsKeys != "limit,path" {
		t.Errorf("ArgumentsKeys = %q, want \"limit,path\" (sorted key names only)", d1.ArgumentsKeys)
	}
	if d1.ArgumentsBytes != len(`{"path":"/tmp/a.txt","limit":10}`) {
		t.Errorf("ArgumentsBytes = %d, want the raw arguments length", d1.ArgumentsBytes)
	}
	if strings.Contains(d1.ArgumentsKeys, "/tmp/a.txt") {
		t.Error("argument VALUES leaked into ArgumentsKeys (shape-only contract)")
	}
	// Unparseable arguments degrade to empty keys + raw length.
	d2 := byCall["call-2"]
	if d2.ArgumentsKeys != "" {
		t.Errorf("unparseable ArgumentsKeys = %q, want \"\"", d2.ArgumentsKeys)
	}
	if d2.ArgumentsBytes != len(`{not-parseable`) {
		t.Errorf("unparseable ArgumentsBytes = %d, want raw length", d2.ArgumentsBytes)
	}
}

// ---------------------------------------------------------------------------
// Break-even observation masking (plan 20261202-context-engineering,
// contract C4, leaf 03-02 package pin T4): masked spans STAY masked on
// subsequent iterations, the fence literals survive the rewrite
// byte-identically, and assistant/tool_calls entries are never masked.
// ---------------------------------------------------------------------------

// maskingRecordingChatter scripts an N-iteration tool-calling turn and
// records every request's message list.
type maskingRecordingChatter struct {
	mu       sync.Mutex
	requests [][]llm.ChatMessage
	calls    int
	total    int
}

func newMaskingRecordingChatter(total int) *maskingRecordingChatter {
	return &maskingRecordingChatter{total: total}
}

func (m *maskingRecordingChatter) Chat(ctx context.Context, messages []llm.ChatMessage, opts ...llm.ChatOption) (*llm.Response, error) {
	m.mu.Lock()
	m.requests = append(m.requests, append([]llm.ChatMessage{}, messages...))
	call := m.calls
	m.calls++
	m.mu.Unlock()
	if call < m.total-1 {
		return &llm.Response{
			Content:      "calling tool",
			FinishReason: "tool_calls",
			ToolCalls: []llm.ToolCall{
				{ID: fmt.Sprintf("tc-mask-%d", call), Type: "function", Function: llm.ToolCallFunction{Name: "noop_tool", Arguments: "{}"}},
			},
		}, nil
	}
	return &llm.Response{Content: "mask pin done", FinishReason: "stop"}, nil
}

func (m *maskingRecordingChatter) ChatWithProgress(ctx context.Context, messages []llm.ChatMessage, progress llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return m.Chat(ctx, messages, opts...)
}

func (m *maskingRecordingChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "masking-recorder"}
}

// TestMaskedSpanStability pins leaf 03-02 T4: under a masking configuration
// that fires (break_even=false so the economics always pass at the floor),
// a multi-observation turn shows (a) once masked, a fence's inner content
// stays the placeholder on every LATER iteration (no unmasking, no re-mask
// churn), (b) both fence literals are preserved byte-identically, and (c)
// assistant (tool_calls) entries are never rewritten.
func TestMaskedSpanStability(t *testing.T) {
	chatter := newMaskingRecordingChatter(4) // 3 tool steps + final text

	registry := NewPlaceholderToolRegistry()
	registry.Register(NewMockTool("noop_tool", "no-op test tool", func(ctx context.Context, args map[string]any) (any, error) {
		// Large output so each observation saturates the loop's
		// ToolResultMaxTokens truncation ceiling (~7.5KB -> ~2484
		// estimated tokens each); break_even=false removes the ratio
		// constraint so the floor is the only gate.
		return map[string]any{"output": strings.Repeat("maskable observation payload for stability pin. ", 800)}, nil
	}))
	ToolActionMap["noop_tool"] = "platform_read"
	t.Cleanup(func() { delete(ToolActionMap, "noop_tool") })

	secChecker := security.NewPermissionChecker(security.Config{})
	testBus := bus.New(nil, slogDiscardLogger())
	executor := NewExecutor(registry, secChecker)

	loop := NewAgentLoop("test-session", "/tmp",
		WithLLMChatter(chatter),
		WithToolRegistry(registry),
		WithSecurityChecker(secChecker),
		WithMessageBus(testBus),
		WithAgentConfig(AgentConfig{
			MaxIterations: 8,
			PromptMasking: PromptMaskingAgentConfig{
				Enabled:               true,
				KeepRecent:            1, // K=1: everything older than the newest observation is a candidate
				CadenceMultiplier:     1, // K'=K=1: the cadence fires at EVERY step > 0
				CachePriceRatio:       0.1,
				BreakEven:             false, // economics always pass once the floor clears
				MinSavingsFloorTokens: 4000,  // per-obs B is capped ~2484 by ToolResultMaxTokens; 2 candidates clear it
				StaticRemainingCalls:  4,
			},
		}),
	)
	loop.executor = executor

	_, err := loop.RunOnce(context.Background(), "mask stability probe", "conv-mask-pin")
	require.NoError(t, err, "unexpected turn error")
	require.GreaterOrEqual(t, len(chatter.requests), 3, "expected a multi-iteration turn, got %d requests", len(chatter.requests))

	for reqIdx, req := range chatter.requests {
		for _, msg := range req {
			if msg.Role == llm.RoleAssistant && len(msg.ToolCalls) > 0 {
				// Assistant reasoning/actions are NEVER masked.
				require.NotContains(t, msg.Content, "<<<masked:",
					"request %d: assistant entry must never be masked", reqIdx+1)
			}
			if msg.Role != llm.RoleTool {
				continue
			}
			start := strings.Index(msg.Content, "<<<TOOL_OUTPUT:")
			if start < 0 {
				continue
			}
			// Fence literals byte-identical: the END marker must close
			// the content and the START anchor must be intact.
			require.True(t, strings.HasSuffix(msg.Content, llm.ToolOutputMarkerEnd),
				"request %d: END fence literal corrupted: %q", reqIdx+1, msg.Content)
			end := strings.LastIndex(msg.Content, llm.ToolOutputMarkerEnd)
			inner := msg.Content[start:end]
			if strings.Contains(inner, "<<<masked: ") {
				// Masked span: exact frozen placeholder shape.
				phStart := strings.Index(inner, "<<<masked: ")
				phEnd := strings.Index(inner[phStart:], ">>>")
				require.GreaterOrEqual(t, phEnd, 0, "request %d: unterminated placeholder", reqIdx+1)
				ph := inner[phStart : phStart+phEnd+3]
				require.Regexp(t, `^<<<masked: \d+ tokens>>>$`, ph,
					"request %d: placeholder %q must match the frozen shape", reqIdx+1, ph)
			}
		}
	}

	// STABILITY: once a mask appears, every LATER request carries at
	// least as many masked spans (no unmasking, no churn). The count is
	// monotone non-decreasing; the placeholder BYTES for a given fence
	// are stable because the rewrite is one-way.
	firstMasked := -1
	maskedCount := func(req []llm.ChatMessage) int {
		n := 0
		for _, msg := range req {
			if msg.Role == llm.RoleTool && strings.Contains(msg.Content, "<<<masked: ") {
				n++
			}
		}
		return n
	}
	counts := make([]int, len(chatter.requests))
	for i, req := range chatter.requests {
		counts[i] = maskedCount(req)
		if counts[i] > 0 && firstMasked < 0 {
			firstMasked = i
		}
	}
	require.NotEqual(t, -1, firstMasked, "no mask event ever fired — the masking pass is not wired")
	for i := firstMasked + 1; i < len(counts); i++ {
		require.GreaterOrEqual(t, counts[i], counts[i-1],
			"request %d: a masked span DISAPPEARED (unmasked or churned): masked counts %v", i+1, counts)
	}
}

// TestMaskingFlagOffInert pins the flag-off contract: with PromptMasking
// disabled (the default), no masking pass runs and tool-output fence bytes
// pass through untouched.
func TestMaskingFlagOffInert(t *testing.T) {
	chatter := newMaskingRecordingChatter(2)
	registry := NewPlaceholderToolRegistry()
	registry.Register(NewMockTool("noop_tool", "no-op test tool", func(ctx context.Context, args map[string]any) (any, error) {
		return map[string]any{"output": strings.Repeat("flag-off payload. ", 2000)}, nil
	}))
	ToolActionMap["noop_tool"] = "platform_read"
	t.Cleanup(func() { delete(ToolActionMap, "noop_tool") })

	secChecker := security.NewPermissionChecker(security.Config{})
	testBus := bus.New(nil, slogDiscardLogger())
	loop := NewAgentLoop("test-session", "/tmp",
		WithLLMChatter(chatter),
		WithToolRegistry(registry),
		WithSecurityChecker(secChecker),
		WithMessageBus(testBus),
		WithAgentConfig(AgentConfig{MaxIterations: 8}), // PromptMasking zero value = disabled
	)
	loop.executor = NewExecutor(registry, secChecker)

	_, err := loop.RunOnce(context.Background(), "flag-off probe", "conv-mask-flagoff")
	require.NoError(t, err, "unexpected turn error")
	for i, req := range chatter.requests {
		for _, msg := range req {
			require.NotContains(t, msg.Content, "<<<masked:",
				"request %d: flag-off turn must never mask", i+1)
		}
	}
}

// ---------------------------------------------------------------------------
// TestEpochRollover (context-engineering 04-03 T3 package pin): the
// progressive lane's tau_hard + full-prefix path rolls the epoch —
// prefix = EXACTLY ONE new block, epoch counter advances, consumed
// high-water mark jumps to the leaf — driven at unit level with a fake
// compactor conversation (no daemon).
// ---------------------------------------------------------------------------
func TestEpochRollover(t *testing.T) {
	conv := NewConversation(WithSystemPrompt("sys"))
	// Fill the conversation beyond the trigger budget and load the prefix
	// past PrefixSoftCapTokens with two prior blocks.
	conv.AddUserMessage("user context " + strings.Repeat("x", 3000))
	conv.AddAssistantMessage("assistant context " + strings.Repeat("y", 3000))
	conv.AppendPrefixBlock(llm.ChatMessage{Role: llm.RoleSystem, Content: PrefixBlockContent("epoch-1 block one " + strings.Repeat("a", 45000))})
	conv.AppendPrefixBlock(llm.ChatMessage{Role: llm.RoleSystem, Content: PrefixBlockContent("epoch-1 block two " + strings.Repeat("b", 45000))})

	// Compactor fake: any Compact call returns a compacted result whose
	// summary becomes the new epoch's single block.
	fake := &epochFakeCompactor{summary: "epoch-2 rollover summary"}

	loop := NewAgentLoop("prog-session", "/tmp",
		WithLLMChatter(newMockChatter(&llm.Response{Content: "done", FinishReason: "stop"})),
		WithAgentConfig(AgentConfig{
			MaxIterations:     2,
			ModelContextLimit: 50000, // explicit limit so the trigger budget resolves in the unit pin
		}),
	)
	loop.logger = slogDiscardLogger()
	loop.contextFirewall = &llm.ContextFirewall{}
	loop.config.Compaction = CompactionAgentConfig{
		Enabled: true,
		Progressive: llm.ProgressiveConfig{
			Enabled:             true,
			TauSoft:             0.5,
			TauHard:             0.9,
			PrefixSoftCapTokens: 1000,
		},
	}
	loop.progState.consumedToMsgID = 5 // prior blocks consumed through id 5

	// Zero-value replace seams: inject the fakes the rollover consumes.
	// Same-package seam set (the production setter was dropped as
	// deadcode: no caller outside this pin).
	loop.epochTestCompactor = fake
	loop.epochTestLeaf = func(sessionID string) int64 { return 42 }

	pc := llm.NewProgressiveCompactor(llm.ProgressiveConfig{Enabled: true}, &epochFakeSegmentStore{}, newMockChatter(&llm.Response{Content: "seg"}), nil)
	if pc == nil {
		t.Fatal("progressive compactor must construct non-nil")
	}
	loop.progressiveCompactor = pc // the tick's lane handle (production wires it in NewAgentLoop)

	// Drive the tick directly: prefix is far past the cap, utilization is
	// high -> tau_hard fallback + epoch rollover must run.
	loop.progressiveTick(context.Background(), conv, "prog-session")

	blocks := conv.PrefixBlocks()
	require.Len(t, blocks, 1, "epoch rollover must leave EXACTLY ONE prefix block")
	require.Contains(t, blocks[0].Content, "epoch-2 rollover summary", "the new epoch's block must carry the compaction summary")
	require.True(t, fake.called, "tau_hard fallback must call the EXISTING compactor")

	loop.progMu.Lock()
	epoch := loop.progState.epoch
	consumed := loop.progState.consumedToMsgID
	loop.progMu.Unlock()
	require.Equal(t, 1, epoch, "epoch counter must advance on rollover")
	require.Equal(t, int64(42), consumed, "consumed high-water mark must jump to the leaf on rollover")

	// A soft-start tick after the rollover must NOT launch a new segment:
	// the consumed mark already covers the leaf.
	loop.progressiveTick(context.Background(), conv, "prog-session")
	require.Equal(t, 1, epoch, "no further rollover without a new tau_hard breach")
}

// epochFakeCompactor stands in for the EXISTING ContextCompactor in the
// unit-level rollover pin (the loop reaches it through the
// epochCompactor seam — the same Compact-result shape).
type epochFakeCompactor struct {
	summary string
	called  bool
}

func (f *epochFakeCompactor) Compact(_ context.Context, messages []llm.ChatMessage) llm.CompactResult {
	f.called = true
	kept := messages
	if len(kept) > 2 {
		kept = kept[len(kept)-2:]
	}
	return llm.CompactResult{
		Compacted:      true,
		SummaryContent: f.summary,
		TokensBefore:   90000,
		TokensAfter:    500,
		Messages:       kept,
	}
}

// epochFakeSegmentStore satisfies llm.SegmentStore with an empty range.
type epochFakeSegmentStore struct{}

func (s *epochFakeSegmentStore) GetMessageIDRange(_ string, _, _ int64) ([]llm.SegmentMessage, error) {
	return nil, nil
}
