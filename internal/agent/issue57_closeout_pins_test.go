package agent

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/pkg/security"
)

// Issue #57 close-out pins (2026-12-24): the LFM2.5-8B prose-answer fixes
// landed in ce6dfbdda (sampling config, pinned in internal/llm) and
// 6bf9b3ca2 (loop-side exemplar + prefill retry). These pins drive the
// PRODUCTION seams at HEAD:
//
//	1. buildSystemPromptWithSkills — the step-job lane's builder (RunOnce
//	   -> loop_turn.go -> this function): the exemplar section must reach
//	   the real system prompt for executor + LFM loops.
//	2. nudge -> prefillStash -> next-request messages: after an
//	   unbacked-claims nudge, the retried request must continue from the
//	   half-written tool call (the measured 1/1 recovery shape).
//	3. convergence-abort guard behavior: a model whose repeated claims
//	   VARY per iteration must die on the nudge budget (honest failure),
//	   never on ErrConvergenceDetected — the abort only fires on the
//	   byte-identical streak the 09-22 runs recorded.

// lfmClientConfig is the shipped resolved identity (the models.json5
// local-gguf entry the config pins in internal/llm assert).
func lfmClientConfig() *llm.ModelConfig {
	return &llm.ModelConfig{
		ModelID:     "LFM2.5-8B-A1B-Q4_K_M.gguf",
		ProviderID:  "local-gguf",
		Temperature: 0.1,
		ToolChoice:  llm.ToolChoiceRequired,
	}
}

// recordingClaimChatter varies its prose every call (defeats the
// byte-hash convergence streak) while claiming file effects with zero
// tool executions (drives the unbacked-claims nudge class), and records
// the messages each request carried.
type recordingClaimChatter struct {
	mu    sync.Mutex
	calls int
	// messagesPerCall[i] = the messages of request i+1.
	messagesPerCall [][]llm.ChatMessage
}

func (c *recordingClaimChatter) Chat(_ context.Context, messages []llm.ChatMessage, _ ...llm.ChatOption) (*llm.Response, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	cp := make([]llm.ChatMessage, len(messages))
	copy(cp, messages)
	c.messagesPerCall = append(c.messagesPerCall, cp)
	return &llm.Response{
		Content: "Created file hello_" + itoa(c.calls) + ".txt with the contents.",
		Usage:   llm.TokenUsage{TotalTokens: 1},
	}, nil
}

func (c *recordingClaimChatter) ChatWithProgress(ctx context.Context, messages []llm.ChatMessage, _ llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.Chat(ctx, messages, opts...)
}

func (c *recordingClaimChatter) Config() *llm.ModelConfig { return lfmClientConfig() }

func newIssue57Loop(t *testing.T, chatter llm.Chatter, spec *AgentSpec) *AgentLoop {
	t.Helper()
	reg := NewPlaceholderToolRegistry()
	reg.Register(NewMockTool("file_write", "Creates a new file on disk", func(context.Context, map[string]any) (any, error) {
		return "ok", nil
	}))
	reg.Register(NewMockTool("file_read", "reads", func(context.Context, map[string]any) (any, error) {
		return "", nil
	}))
	loop := NewAgentLoop("issue57-session", "/tmp",
		WithLLMChatter(chatter),
		WithMessageBus(bus.New(nil, slog.New(slog.DiscardHandler))),
		WithAgentConfig(AgentConfig{
			MaxIterations: 20,
			Guards:        DefaultGuardConfig(),
		}),
	)
	// Direct field wiring mirrors newNudgeCapLoop (same package). The
	// chatter seam never sets the concrete client, and production
	// currentModelInfo reads it — inject the LFM identity exactly like the
	// single-provider daemon wiring does (WithLLMClient's effect), while
	// keeping the RECORDING chatter on the call seam.
	loop.llmClient = llm.NewClient(lfmClientConfig())
	loop.registry = reg
	loop.security = security.NewPermissionChecker(security.Config{})
	if spec != nil {
		loop.spec = spec
	}
	return loop
}

// Pin 1: the worked tool-call exemplar reaches the REAL step-prompt
// builder (buildSystemPromptWithSkills — what RunOnceWithParts uses for
// the T1-shaped executor step), gated executor+LFM.
func TestIssue57_ExemplarReachesProductionStepPrompt(t *testing.T) {
	loop := newIssue57Loop(t, &recordingClaimChatter{}, &AgentSpec{ID: "coder", Role: RoleExecutor})
	prompt := loop.buildSystemPromptWithSkills(context.Background(), nil)
	if !strings.Contains(prompt, "How to act with tools") {
		t.Fatal("executor + LFM client config: exemplar section missing from the production step prompt (6bf9b3ca2 seam not wired)")
	}
	if !strings.Contains(prompt, "file_write") {
		t.Fatalf("exemplar must name the real registry tools, got prompt tail:\n%.500s", prompt)
	}

	// Gate twin: a non-LFM model must NOT get the section (operator
	// decision — tool-tuned models don't pay the example's tokens).
	plain := newIssue57Loop(t, &recordingClaimChatter{}, &AgentSpec{ID: "coder", Role: RoleExecutor})
	plain.llmClient = llm.NewClient(&llm.ModelConfig{ModelID: "agnes-3.0-flash", ProviderID: "agnes"})
	if p2 := plain.buildSystemPromptWithSkills(context.Background(), nil); strings.Contains(p2, "How to act with tools") {
		t.Fatal("non-LFM model received the exemplar — gating broken")
	}

	// Gate twin: executor role only.
	reviewer := newIssue57Loop(t, &recordingClaimChatter{}, &AgentSpec{ID: "reviewer", Role: RoleReviewer})
	if p3 := reviewer.buildSystemPromptWithSkills(context.Background(), nil); strings.Contains(p3, "How to act with tools") {
		t.Fatal("non-executor role received the exemplar — gating broken")
	}
}

// Pin 2: the nudge -> prefill-retry wiring runs END TO END: iteration 1's
// unbacked claim stashes the half-written file_write call (LFM gate), and
// iteration 2's request messages carry it as the final assistant message —
// the exact llama.cpp continuation shape measured 1/1 on the live 8B.
func TestIssue57_PrefillRetryReachesNextRequest(t *testing.T) {
	chatter := &recordingClaimChatter{}
	loop := newIssue57Loop(t, chatter, &AgentSpec{ID: "coder", Role: RoleExecutor})
	loop.config.MaxIterations = 10

	_, _ = loop.RunOnce(context.Background(), "create a file named hello.txt containing the word hello, then tell me the full path", "conv-issue57-prefill")

	chatter.mu.Lock()
	defer chatter.mu.Unlock()
	if len(chatter.messagesPerCall) < 2 {
		t.Fatalf("expected at least 2 LLM calls (claim -> nudge -> retry), got %d", len(chatter.messagesPerCall))
	}
	req2 := chatter.messagesPerCall[1]
	if len(req2) == 0 {
		t.Fatal("iteration-2 request carried no messages")
	}
	last := req2[len(req2)-1]
	if last.Role != llm.RoleAssistant || !strings.Contains(last.Content, `"file_write"`) {
		t.Fatalf("iteration-2 request must END with the assistant prefill continuing file_write, got role=%q content=%.120q", last.Role, last.Content)
	}
	if !strings.HasPrefix(last.Content, `{"name": "file_write"`) {
		t.Fatalf("prefill shape drifted (hint = half-written call): %.120q", last.Content)
	}
	// Consumed-on-use: the stash field is empty at terminalization (the
	// second nudge RE-ARMS a fresh stash for the third call — same
	// continue-shape — and iteration 3's consume cleared it; the exhausted
	// cap terminalizes without a re-arm).
	if len(chatter.messagesPerCall) < 3 {
		t.Fatalf("expected the nudge cycle to reach iteration 3, got %d calls", len(chatter.messagesPerCall))
	}
	if loop.prefillStash != "" {
		t.Fatalf("prefillStash must be consumed on use; leftover %.80q", loop.prefillStash)
	}
}

// Pin 3 (guard behavior): the convergence-abort must NOT fire while the
// model's repeated prose varies — the failing runs' shape is the
// byte-identical repeat, and varying retries terminalize on the nudge
// budget with the honest failure instead.
func TestIssue57_ConvergenceAbortNotFiredOnVaryingClaims(t *testing.T) {
	chatter := &recordingClaimChatter{}
	loop := newIssue57Loop(t, chatter, &AgentSpec{ID: "coder", Role: RoleExecutor})
	loop.config.MaxIterations = 20

	_, err := loop.RunOnce(context.Background(), "create a file named hello.txt containing the word hello", "conv-issue57-convergence")
	if err == nil {
		t.Fatal("varying unbacked claims delivered success; the nudge cap must terminalize")
	}
	if containsError(err, ErrConvergenceDetected) {
		t.Fatalf("convergence abort fired on VARYING replies (streak must reset on any difference): %v", err)
	}
	if !containsError(err, ErrNudgeBudgetExhausted) {
		t.Fatalf("err = %v, want the honest nudge-budget failure", err)
	}
}

// Pin 3b (detector boundary): two identical replies then a distinct one
// must not converge — the self-similarity the abort needs survives even
// the model echoing the nudge-rejected prose once; one difference breaks
// the streak. (The 6bf9b3ca2 nudge text makes the model SEE the
// repetition; this pins that visibility alone cannot trip the guard.)
func TestIssue57_ConvergenceStreakBreaksOnFirstDifference(t *testing.T) {
	cd := newConvergenceDetector(DetectionConfig{
		CycleThreshold:       3,
		ConvergenceThreshold: 3,
		HistorySize:          10,
	}, slog.New(slog.DiscardHandler))
	if cd.recordResponseFor("c", "I created hello.txt.", false) {
		t.Fatal("premature convergence")
	}
	if cd.recordResponseFor("c", "I created hello.txt.", false) {
		t.Fatal("premature convergence")
	}
	if cd.recordResponseFor("c", "I created hello_2.txt.", false) {
		t.Fatal("identical-identical-DISTINCT tripped convergence; streak must break")
	}
	// Re-forming the streak needs the full threshold again.
	if cd.recordResponseFor("c", "I created hello_2.txt.", false) {
		t.Fatal("premature convergence after streak break")
	}
	if !cd.recordResponseFor("c", "I created hello_2.txt.", false) {
		t.Fatal("3 identical replies after the break did not converge — guard must stay armed")
	}
}

// Pin 4 (RESIDUAL — the wiring gap found at close-out 2026-12-24, filed
// as a follow-up on issue #57): the loop-side executor gates all key on
// l.spec (Role == RoleExecutor) and currentModelInfo reads the CONCRETE
// client. Production registry createLoop (internal/agent/registry.go)
// builds task-scoped loops WITHOUT WithAgentSpec(spec) — no production
// caller of WithAgentSpec exists at all — so l.spec is nil on every
// dispatched step job: the tool_choice=required executor mark, the LFM
// exemplar section, and the iteration-1 prefill are unreachable in the
// daemon. Second-order: under the multi-provider wiring the chatter is
// the ProviderManager (not a *llm.Client), so l.llmClient stays nil,
// currentModelInfo reports "unknown", and even the nudge-time prefill
// RETRY gate (isLFMFamilyModel) never fires. Only the config-tier fix
// (temperature 0.1 on the resolved ModelConfig) reaches the wire.
// This test pins the CURRENT behavior so the follow-up fix must
// consciously flip it rather than silently change shape.
func TestIssue57_LFMGatingGapUnderProductionWiring(t *testing.T) {
	// (a) registry-created loops carry NO spec today.
	reg := NewAgentRegistry(RegistryConfig{Logger: slog.New(slog.DiscardHandler)})
	if err := reg.RegisterSpec(&AgentSpec{ID: "issue57-coder", Name: "c", Role: RoleExecutor, Enabled: true}); err != nil {
		t.Fatalf("RegisterSpec: %v", err)
	}
	loop, err := reg.Get("issue57-coder")
	if err != nil {
		t.Fatalf("registry Get: %v", err)
	}
	if loop.spec != nil {
		t.Fatalf("FIX-AFTER-WIRING: registry loops now carry the spec (role %v) — the #57 executor gates can fire; update this pin and the follow-up issue", loop.spec.Role)
	}
	// The exemplar gate is dead for exactly this reason even with a
	// concrete LFM client configured:
	loop.llmClient = llm.NewClient(lfmClientConfig())
	loop.registry = func() *PlaceholderToolRegistry {
		r := NewPlaceholderToolRegistry()
		r.Register(NewMockTool("file_write", "w", func(context.Context, map[string]any) (any, error) { return "", nil }))
		return r
	}()
	if loop.buildToolExemplarSectionForCurrentModel() != "" {
		t.Fatal("FIX-AFTER-WIRING: exemplar fired with nil spec — gate semantics changed; update this pin")
	}

	// (b) multi-provider chatter shape: a Chatter whose Config() reports
	// LFM but is not a *llm.Client (the ProviderManager shape) leaves
	// currentModelInfo at the unknown identity.
	var chatter llm.Chatter = &recordingClaimChatter{}
	if _, isConcrete := chatter.(*llm.Client); isConcrete {
		t.Fatal("test double unexpectedly IS a *llm.Client")
	}
	pmLoop := NewAgentLoop("issue57-pm", "/tmp", WithLLMChatter(chatter))
	modelID, providerID := pmLoop.currentModelInfo()
	if modelID != "unknown" || providerID != "unknown" {
		t.Fatalf("expected the pinned unknown-identity shape under chatter-only wiring, got %q/%q — if FIXED, update this pin and the follow-up", modelID, providerID)
	}
}
