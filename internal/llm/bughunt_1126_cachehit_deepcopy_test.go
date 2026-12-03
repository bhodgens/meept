package llm

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// storedCacheResponse builds a shared cache entry with one mutable slice
// (ToolCalls, cap > len so an append writes the shared backing array) and
// one mutable map (Metadata). bughunt 2026-11-24 P4: cacheHitResponse was a
// shallow copy, so a consumer that appended to or mutated a cache-hit
// response corrupted the STORED entry for every later hit.
func storedCacheResponse() *Response {
	toolCalls := make([]ToolCall, 1, 4) // cap 4: three slots shared with the copy
	toolCalls[0] = ToolCall{
		ID:       "call-1",
		Type:     "function",
		Function: ToolCallFunction{Name: "read_file", Arguments: `{"path":"a.txt"}`},
	}
	metadata := map[string]any{
		"llm_tier":         float64(1),
		"llm_tier_serving": "medium",
	}
	return &Response{
		Content:      "stored answer",
		ToolCalls:    toolCalls,
		Usage:        TokenUsage{PromptTokens: 11, CompletionTokens: 7, TotalTokens: 18},
		Model:        "model-under-test",
		FinishReason: "stop",
		CostUSD:      0.25,
		Metadata:     metadata,
	}
}

// TestCacheHitResponseDoesNotShareToolCallBackingArray pins that an append
// to a cache-hit response's ToolCalls cannot write through to the stored
// entry. The stored slice is built with cap 4 and len 1, so the copy's first
// append lands in the SHARED slots and the stored entry's element changes.
func TestCacheHitResponseDoesNotShareToolCallBackingArray(t *testing.T) {
	stored := storedCacheResponse()

	first := cacheHitResponse(stored)
	if first == stored {
		t.Fatal("cacheHitResponse returned the stored pointer itself")
	}

	// Mutate only the copy: append a second call, then rewrite element 0.
	first.ToolCalls = append(first.ToolCalls, ToolCall{ID: "call-extra"})
	first.ToolCalls[0] = ToolCall{ID: "call-mutated", Function: ToolCallFunction{Name: "mutated"}}

	if got := len(stored.ToolCalls); got != 1 {
		t.Errorf("stored ToolCalls grew to %d; the cache-hit copy shares the backing array: %v",
			got, stored.ToolCalls)
	}
	if got := stored.ToolCalls[0].ID; got != "call-1" {
		t.Errorf("stored ToolCalls[0].ID = %q, want %q (the copy overwrote the stored element)",
			got, "call-1")
	}
	if got := first.ToolCalls[0].ID; got != "call-mutated" {
		t.Errorf("copy ToolCalls[0].ID = %q, want %q (the copy must own its elements)",
			got, "call-mutated")
	}
}

// TestCacheHitResponseDoesNotShareMetadataMap pins that a write to a
// cache-hit response's Metadata map cannot write through to the stored entry.
func TestCacheHitResponseDoesNotShareMetadataMap(t *testing.T) {
	stored := storedCacheResponse()

	first := cacheHitResponse(stored)
	first.Metadata["llm_tier"] = float64(9)
	delete(first.Metadata, "llm_tier_serving")

	if got := stored.Metadata["llm_tier"]; got != float64(1) {
		t.Errorf("stored Metadata[llm_tier] = %v, want %v (the copy shares the stored map)",
			got, float64(1))
	}
	if _, ok := stored.Metadata["llm_tier_serving"]; !ok {
		t.Error("stored Metadata lost llm_tier_serving; the copy deleted through the shared map")
	}
	if got := first.Metadata["llm_tier"]; got != float64(9) {
		t.Errorf("copy Metadata[llm_tier] = %v, want 9", got)
	}
}

// TestCacheHitResponseTwoCopiesAreIndependent proves two sequential cache
// hits of the same entry do not see each other's mutations. This is the
// production shape: the cache is read by every later call.
func TestCacheHitResponseTwoCopiesAreIndependent(t *testing.T) {
	stored := storedCacheResponse()

	first := cacheHitResponse(stored)
	second := cacheHitResponse(stored)

	first.ToolCalls[0].Function.Name = "first-writer"
	first.Metadata["writer"] = "first"

	if got := second.ToolCalls[0].Function.Name; got != "read_file" {
		t.Errorf("second copy ToolCalls[0].Function.Name = %q, want %q (copies alias each other)",
			got, "read_file")
	}
	if _, ok := second.Metadata["writer"]; ok {
		t.Error("second copy sees first copy's Metadata write; the copies share one map")
	}
}

// TestCacheHitResponseKeepsScalarSemantics pins the existing contract the
// shallow copy already satisfied: CostUSD zeroed, tokens and text intact,
// nil passes through nil, and a nil slice/map stays nil (callers may assert
// nil, so the deep copy must not allocate empty where nil was).
func TestCacheHitResponseKeepsScalarSemantics(t *testing.T) {
	if got := cacheHitResponse(nil); got != nil {
		t.Errorf("cacheHitResponse(nil) = %v, want nil", got)
	}

	stored := &Response{
		Content: "plain",
		Model:   "m",
		CostUSD: 1.5,
		Usage:   TokenUsage{PromptTokens: 3, CompletionTokens: 4, TotalTokens: 7},
	}
	cp := cacheHitResponse(stored)
	if cp.CostUSD != 0 {
		t.Errorf("copy CostUSD = %v, want 0 (cache hits must not re-charge the budget)", cp.CostUSD)
	}
	if stored.CostUSD != 1.5 {
		t.Errorf("stored CostUSD = %v, want 1.5 (the stored entry keeps its own cost)", stored.CostUSD)
	}
	if cp.Content != "plain" || cp.Usage.TotalTokens != 7 || cp.Model != "m" {
		t.Errorf("scalar fields changed: %+v", cp)
	}
	if cp.ToolCalls != nil {
		t.Errorf("nil ToolCalls became %+v; the copy must preserve nil", cp.ToolCalls)
	}
	if cp.Metadata != nil {
		t.Errorf("nil Metadata became %+v; the copy must preserve nil", cp.Metadata)
	}
}

// --- Cache-level integration pins (issue #192 acceptance) ---
//
// The unit tests above pin cacheHitResponse directly. These drive the real
// client paths end-to-end: a response is stored in the cache, two separate
// Chat() calls read it, and the FIRST hit is mutated (append to ToolCalls,
// write a Metadata key, rewrite an element) before the second read. With the
// old shallow copy the stored entry would carry the first consumer's
// mutations into every later hit.

func newPinnedCacheCoordinator(t *testing.T) *TokenCacheCoordinator {
	t.Helper()
	coord, err := NewTokenCacheCoordinator(CacheConfig{
		L1MaxEntries: 100,
		L2Enabled:    false,
		DefaultTTL:   5 * time.Minute,
		CleanupFreq:  time.Minute,
		Enabled:      true,
	})
	if err != nil {
		t.Fatalf("NewTokenCacheCoordinator: %v", err)
	}
	t.Cleanup(func() { _ = coord.Close() })
	return coord
}

// TestCacheHitResponseIsolated pins the exact-token-cache path: after a
// consumer mutates its cache-hit response, a LATER cache hit of the same
// entry must still see exactly the stored tool calls and metadata.
func TestCacheHitResponseIsolated(t *testing.T) {
	var serverCalls atomic.Int64
	server := newMockChatServer(t, &serverCalls)
	defer server.Close()

	coord := newPinnedCacheCoordinator(t)
	client := NewClient(&ModelConfig{
		BaseURL: server.URL,
		ModelID: "test-model",
	}, WithTokenCache(coord))

	messages := []ChatMessage{{Role: RoleUser, Content: "deep-copy isolation probe"}}
	key := NewCacheKeyBuilder(true).
		BuildPrefixAwareKeyWithFiles("test-model", SystemPromptSections(SystemPromptOf(messages)), messages)

	// (a) store N=2 tool calls + metadata in the cache.
	stored := storedCacheResponse()
	stored.ToolCalls = append(stored.ToolCalls,
		ToolCall{ID: "call-2", Type: "function", Function: ToolCallFunction{Name: "write_file"}})
	coord.Put(context.Background(), key, stored)

	// (b) first cache hit.
	first, err := client.Chat(context.Background(), messages)
	if err != nil {
		t.Fatalf("Chat (first hit): %v", err)
	}
	if len(first.ToolCalls) != 2 {
		t.Fatalf("first hit ToolCalls = %d, want 2", len(first.ToolCalls))
	}

	// (c) mutate the hit: append a tool call, write a Metadata key, rewrite
	//     element 0 — every shape a consumer might legally perform on its
	//     own response.
	first.ToolCalls = append(first.ToolCalls, ToolCall{ID: "call-mutant"})
	first.ToolCalls[0] = ToolCall{ID: "call-rewritten"}
	first.Metadata["mutant_key"] = "mutant_value"

	// (d) second cache hit must be pristine.
	second, err := client.Chat(context.Background(), messages)
	if err != nil {
		t.Fatalf("Chat (second hit): %v", err)
	}
	if n := serverCalls.Load(); n != 0 {
		t.Fatalf("cache hits dispatched %d live requests; both must short-circuit", n)
	}
	if len(second.ToolCalls) != 2 {
		t.Errorf("second hit ToolCalls len = %d, want 2 (stored entry corrupted by first hit's append): %+v",
			len(second.ToolCalls), second.ToolCalls)
	}
	if got := second.ToolCalls[0].ID; got != "call-1" {
		t.Errorf("second hit ToolCalls[0].ID = %q, want %q (stored entry element overwritten through shared array)",
			got, "call-1")
	}
	if got := second.ToolCalls[1].ID; got != "call-2" {
		t.Errorf("second hit ToolCalls[1].ID = %q, want %q", got, "call-2")
	}
	if _, ok := second.Metadata["mutant_key"]; ok {
		t.Error("second hit sees first hit's Metadata write; the copies share the stored map")
	}
	if got := second.Metadata["llm_tier"]; got != float64(1) {
		t.Errorf("second hit Metadata[llm_tier] = %v, want 1", got)
	}
	// The stored entry itself must be untouched too (the coordinator hands
	// out the shared pointer; only the COPY may be mutable).
	if len(stored.ToolCalls) != 2 || stored.Metadata["mutant_key"] != nil {
		t.Errorf("stored cache entry mutated: ToolCalls=%+v Metadata=%v", stored.ToolCalls, stored.Metadata)
	}
}

// TestSemanticCacheHitResponseIsolated pins the semantic-cache path, which
// shares cacheHitResponse: a mutation through one semantic hit must not reach
// the next. The served response carries no tool calls (the leaf-02 serve-side
// exemption), so this pins the Metadata half end-to-end plus Content scalars.
func TestSemanticCacheHitResponseIsolated(t *testing.T) {
	var serverCalls atomic.Int64
	server := newMockChatServer(t, &serverCalls)
	defer server.Close()

	emb := &stubEmbedder{vectors: map[string][]float32{
		"test-model\nuser: semantic deep-copy probe": {1, 0.98, 0, 0},
	}}
	sem := NewSemanticCache(emb, SemanticCacheConfig{Enabled: true, Threshold: 0.95})
	// Store a text response carrying the mutable Metadata map.
	stored := &Response{Content: "Paris", Model: "test-model", Metadata: map[string]any{"llm_tier": float64(1)}}
	sem.Store(context.Background(), "test-model", "user: semantic deep-copy probe", stored)

	coord := newPinnedCacheCoordinator(t)
	client := NewClient(&ModelConfig{
		BaseURL: server.URL,
		ModelID: "test-model",
	}, WithTokenCache(coord), WithSemanticCache(sem))

	messages := []ChatMessage{{Role: RoleUser, Content: "semantic deep-copy probe"}}

	first, err := client.Chat(context.Background(), messages)
	if err != nil {
		t.Fatalf("Chat (first semantic hit): %v", err)
	}
	if first.Content != "Paris" {
		t.Fatalf("first semantic hit served %q, want the cached answer", first.Content)
	}
	first.Metadata["mutant_key"] = "mutant_value"
	first.Metadata["llm_tier"] = float64(9)

	second, err := client.Chat(context.Background(), messages)
	if err != nil {
		t.Fatalf("Chat (second semantic hit): %v", err)
	}
	if n := serverCalls.Load(); n != 0 {
		t.Fatalf("semantic hits dispatched %d live requests", n)
	}
	if _, ok := second.Metadata["mutant_key"]; ok {
		t.Error("second semantic hit sees first hit's Metadata write; copies share the stored map")
	}
	if got := second.Metadata["llm_tier"]; got != float64(1) {
		t.Errorf("second semantic hit Metadata[llm_tier] = %v, want 1", got)
	}
	if stored.Metadata["mutant_key"] != nil || stored.Metadata["llm_tier"] != float64(1) {
		t.Errorf("stored semantic entry mutated: %v", stored.Metadata)
	}
}
