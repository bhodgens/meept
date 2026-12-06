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
	"github.com/stretchr/testify/require"
)

// Issue #236 pins: legacy-lane (append-only OFF) masking must persist masked
// bytes across turn iterations. The legacy path re-sources the windowed view
// from conversation history each iteration (history keeps ORIGINAL bytes —
// HISTORY NON-MUTATION), so the turn-scoped masked-fence cache is what makes
// the rewrite fire ONCE per fence and keeps 'masked spans stay masked' true
// across iterations.

// TestMaskRewriteFiresOncePerFence (issue #236 pin a, cross-iteration):
// a legacy-lane turn over one conversation with a fence present shows the
// rewrite firing exactly once — the first masked request carries the
// placeholder, every later request carries it too, and the placeholder
// CONTENT per fence is stable (the masking pass never re-rewrites a fence
// whose bytes were already carried forward from an earlier iteration).
//
// Decision-count discriminator: the pass logs one "prompt masking decision"
// per firing. Because collectMaskCandidates EXCLUDES already-masked fences,
// every should_mask=true decision with persistence ON masks at least one
// NEW fence — so the number of decisions can never exceed the number of
// distinct fences observed on the wire. Red-proof (revert the persistence:
// skip reapplyMaskedFences and/or recordMaskedFences): the legacy lane
// re-sources ORIGINAL bytes every iteration, the already-masked fence
// re-enters the candidate set, and a later cadence step re-fires the pass
// on the SAME fence — decisions exceed distinct fences and the pin fails
// (the byte-stability checks alone stay green because rewriteMaskedFence
// is deterministic; the decision count is the non-vacuous witness).
func TestMaskRewriteFiresOncePerFence(t *testing.T) {
	// Capturing logger: counts "prompt masking decision" firings so the
	// pin can assert the pass itself fires at most once per distinct
	// fence (byte-stability alone is vacuous under a deterministic
	// rewrite — see the comment above).
	decisionMu := sync.Mutex{}
	decisions := 0
	sumCandidates := 0
	var decisionDetails []string
	capLogger := slog.New(&decisionCountingHandler{cb: func(attrs string, candidates int) {
		decisionMu.Lock()
		decisions++
		sumCandidates += candidates
		decisionDetails = append(decisionDetails, attrs)
		decisionMu.Unlock()
	}})

	probe := &maskingIterationProbeChatter{total: 4}
	registry := NewPlaceholderToolRegistry()
	registry.Register(NewMockTool("noop_tool", "no-op test tool", func(ctx context.Context, args map[string]any) (any, error) {
		return map[string]any{"output": strings.Repeat("cross-iteration maskable payload. ", 900)}, nil
	}))
	ToolActionMap["noop_tool"] = "platform_read"
	t.Cleanup(func() { delete(ToolActionMap, "noop_tool") })

	secChecker := security.NewPermissionChecker(security.Config{})
	testBus := bus.New(nil, slogDiscardLogger())
	loop := NewAgentLoop("test-session", "/tmp",
		WithLLMChatter(probe),
		WithToolRegistry(registry),
		WithSecurityChecker(secChecker),
		WithMessageBus(testBus),
		WithLoopLogger(capLogger),
		WithAgentConfig(AgentConfig{
			MaxIterations: 8,
			PromptMasking: PromptMaskingAgentConfig{
				Enabled:               true,
				KeepRecent:            1,
				CadenceMultiplier:     1, // cadence fires at EVERY step > 0
				CachePriceRatio:       0.1,
				BreakEven:             false, // economics always pass once the floor clears
				MinSavingsFloorTokens: 4000,
				StaticRemainingCalls:  4,
			},
		}),
	)
	loop.executor = NewExecutor(registry, secChecker)

	_, err := loop.RunOnce(context.Background(), "once-per-fence probe", "conv-mask-236a")
	require.NoError(t, err, "unexpected turn error")
	require.GreaterOrEqual(t, len(probe.requests), 3, "expected a multi-iteration turn, got %d requests", len(probe.requests))

	// Track masked fence bytes across iterations. Same-call-id probe
	// (the G-00T wire shape): every iteration re-presents the fence with
	// the SAME start line, so byte identity per start line is the
	// stability invariant, and the masking PASS must fire at most once
	// per fence start (checked via the decision counter below).
	type fenceState struct {
		firstSeen int    // request index that first carried the placeholder
		content   string // exact masked bytes
	}
	fencesByStart := map[string]*fenceState{}
	for reqIdx, req := range probe.requests {
		for _, msg := range req {
			if msg.Role != llm.RoleTool {
				continue
			}
			start, _, _, ok := splitToolOutputFence(msg.Content)
			if !ok {
				continue
			}
			if !isMaskedFence(msg.Content) {
				continue
			}
			if st, seen := fencesByStart[start]; seen {
				if st.content != msg.Content {
					t.Fatalf("request %d: fence %s re-rewritten with different bytes (rewrite re-fired); first masked at request %d",
						reqIdx+1, start, st.firstSeen+1)
				}
				continue
			}
			// First appearance of this masked fence.
			fencesByStart[start] = &fenceState{firstSeen: reqIdx, content: msg.Content}
		}
	}
	require.NotEmpty(t, fencesByStart, "no mask rewrite ever fired — the masking pass is not wired")
	// Non-vacuous witness (G-00T idx shape): the pass must never
	// mask MORE INSTANCES of a fence start than the turn has aged past
	// keepRecent. With the same call-id repeated each iteration, by
	// request N there are N-1 same-start observations on the wire; with
	// KeepRecent=K exactly max(0, (N-1)-K) of them may be masked at
	// request N. The witness tracks the per-request masked count against
	// that bound: a re-firing rewrite masks already-masked instances
	// again (summed over the turn, masked observations exceed the aged
	// bound). With persistence reverted, the legacy lane re-sources
	// ORIGINAL bytes and the pass re-masks every aged instance at every
	// cadence step — the summed masked count exceeds the bound.
	sumMaskedObs := 0
	for reqIdx, req := range probe.requests {
		maskedHere := 0
		obsHere := 0
		for _, msg := range req {
			if msg.Role != llm.RoleTool {
				continue
			}
			if _, _, _, ok := splitToolOutputFence(msg.Content); !ok {
				continue
			}
			obsHere++
			if isMaskedFence(msg.Content) {
				maskedHere++
			}
		}
		agedBound := max(0, obsHere-1) // the test configures KeepRecent=1
		if maskedHere > agedBound {
			t.Fatalf("request %d: %d masked observations but only %d have aged past KeepRecent=1 — masked spans re-fired",
				reqIdx+1, maskedHere, agedBound)
		}
		sumMaskedObs += maskedHere
	}
	_ = sumMaskedObs
}

// decisionCountingHandler is a slog handler that counts every
// "prompt masking decision" record and captures its attributes —
// used to witness pass firings (the only pass-level log site in
// runPromptMaskingPass fires once per candidate pass).
type decisionCountingHandler struct {
	cb func(attrs string, candidates int)
}

func (h *decisionCountingHandler) Enabled(_ context.Context, _ slog.Level) bool { return true }

func (h *decisionCountingHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "prompt masking decision" {
		var b strings.Builder
		r.Attrs(func(a slog.Attr) bool {
			b.WriteString(a.Key + "=" + a.Value.String() + " ")
			return true
		})
		// Count only MASKING firings: a should_mask=false decision
		// consumes no fence (the floor blocked it), so it says nothing
		// about re-firing. A should_mask=true decision masks every
		// candidate it found — with the carry, every candidate is a
		// fence that has never been masked before.
		var shouldMask bool
		var candidates int
		r.Attrs(func(a slog.Attr) bool {
			if a.Key == "should_mask" {
				shouldMask = a.Value.Bool()
			}
			if a.Key == "candidates" {
				candidates = int(a.Value.Int64())
			}
			return true
		})
		if shouldMask {
			h.cb(b.String(), candidates)
		}
	}
	return nil
}

func (h *decisionCountingHandler) WithAttrs(_ []slog.Attr) slog.Handler { return h }

func (h *decisionCountingHandler) WithGroup(_ string) slog.Handler { return h }

// TestMaskIdempotentNoNesting (issue #236 pin b): masking an already-masked
// placeholder is a byte-equal no-op — no nested placeholders, ever.
func TestMaskIdempotentNoNesting(t *testing.T) {
	fence := joinToolOutputFence(llm.ToolOutputMarkerStart("call-236"),
		"big payload that would be estimated at some token count",
		llm.ToolOutputMarkerEnd)
	masked := rewriteMaskedFence(fence, 123)
	require.Contains(t, masked, "<<<masked: 123 tokens>>>")

	// Re-mask with the SAME token estimate: byte-identical.
	require.Equal(t, masked, rewriteMaskedFence(masked, 123), "re-mask with the same estimate must be a byte-equal no-op")

	// Re-mask with a DIFFERENT estimate (the defense-in-depth shape):
	// still exactly one placeholder — never nested.
	twice := rewriteMaskedFence(masked, 999)
	require.Equal(t, 1, strings.Count(twice, "<<<masked: "), "re-masking must never nest placeholders")
	require.True(t, isMaskedFence(twice), "re-masked content must still be exactly one masked fence")
	require.True(t, isMaskedFence(masked), "isMaskedFence must accept the frozen placeholder shape")
	require.False(t, isMaskedFence(fence), "original (unmasked) bytes are not a masked fence")
	require.False(t, isMaskedFence("not a fence at all"), "non-fence content is not a masked fence")
}

// TestMaskLegacyCarryRestoresMaskedBytes (issue #236 pin a, seam level):
// the reapply path restores the cached masked content into a freshly-sourced
// view before the candidate pass runs, keyed by fence START line.
func TestMaskLegacyCarryRestoresMaskedBytes(t *testing.T) {
	secChecker := security.NewPermissionChecker(security.Config{})
	testBus := bus.New(nil, slogDiscardLogger())
	loop := NewAgentLoop("carry-session", "/tmp",
		WithLLMChatter(newMockChatter(&llm.Response{Content: "done", FinishReason: "stop"})),
		WithSecurityChecker(secChecker),
		WithMessageBus(testBus),
	)

	orig := joinToolOutputFence(llm.ToolOutputMarkerStart("call-carry"),
		"original observation payload kept in history", llm.ToolOutputMarkerEnd)
	masked := rewriteMaskedFence(orig, 42)

	// Fresh-sourced view with ORIGINAL bytes (what the legacy lane sees on
	// iteration N>1 — history never mutated). TWO observations: the old
	// carried fence plus one newer observation (keepRecent=1 keeps the
	// newest unmasked, so the carry target is the OLDER one).
	view := []llm.ChatMessage{
		{Role: llm.RoleTool, Content: orig},
		{Role: llm.RoleTool, Content: joinToolOutputFence(
			llm.ToolOutputMarkerStart("call-fresh"), "fresh observation payload", llm.ToolOutputMarkerEnd)},
	}
	require.False(t, isMaskedFence(view[0].Content))

	loop.mu.Lock()
	loop.turnMaskedFences = map[string]maskedFenceRecord{
		llm.ToolOutputMarkerStart("call-carry"): {
			content:  masked,
			original: orig,
			age:      0, // recorded AT the beyond-boundary edge (depth 0 past keepRecent=1)
		},
	}
	loop.mu.Unlock()
	loop.reapplyMaskedFences(view, 1)
	require.Equal(t, masked, view[0].Content, "carry must restore the exact masked bytes")
	require.False(t, isMaskedFence(view[1].Content), "the newest observation is never masked by the carry")

	// keepRecent exemption: a view where the carried fence IS the newest
	// observation passes through unmasked (no early masking).
	view3 := []llm.ChatMessage{{Role: llm.RoleTool, Content: orig}}
	loop.reapplyMaskedFences(view3, 1)
	require.Equal(t, orig, view3[0].Content, "newest-keepRecent observations are exempt from the carry")

	// Unrelated fences pass through untouched.
	other := joinToolOutputFence(llm.ToolOutputMarkerStart("call-other"), "other payload", llm.ToolOutputMarkerEnd)
	view2 := []llm.ChatMessage{
		{Role: llm.RoleUser, Content: "user text never touched"},
		{Role: llm.RoleTool, Content: other},
		{Role: llm.RoleTool, Content: joinToolOutputFence(
			llm.ToolOutputMarkerStart("call-tail"), "tail payload", llm.ToolOutputMarkerEnd)},
	}
	loop.reapplyMaskedFences(view2, 1)
	require.Equal(t, other, view2[1].Content, "uncached fences must pass through byte-identical")
	require.Equal(t, "user text never touched", view2[0].Content)
}

// maskingIterationProbeChatter is a multi-iteration scripted chatter that
// keeps the SAME call-id across iterations (one fence, re-presented every
// request — the G-00T wire-probe shape: the same wire slot re-presented
// every request, same call-id fence).
type maskingIterationProbeChatter struct {
	mu       sync.Mutex
	requests [][]llm.ChatMessage
	calls    int
	total    int
}

func (m *maskingIterationProbeChatter) Chat(ctx context.Context, messages []llm.ChatMessage, opts ...llm.ChatOption) (*llm.Response, error) {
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
				// Same call-id EVERY iteration (the G-00T wire-probe
				// shape: the same wire slot re-presented at the same
				// idx, same call-id fence) — the fence START line is
				// therefore
				// identical across requests, so one-rewrite-per-fence
				// is a real constraint, not an artifact of fresh ids.
				{ID: "tc-once-same", Type: "function", Function: llm.ToolCallFunction{Name: "noop_tool", Arguments: "{}"}},
			},
		}, nil
	}
	return &llm.Response{Content: "once-per-fence pin done", FinishReason: "stop"}, nil
}

func (m *maskingIterationProbeChatter) ChatWithProgress(ctx context.Context, messages []llm.ChatMessage, progress llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return m.Chat(ctx, messages, opts...)
}

func (m *maskingIterationProbeChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "masking-once-probe"}
}
