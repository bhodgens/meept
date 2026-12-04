package llm

// Pins for issue #222: the L2 token cache must round-trip Response.Metadata
// (tier signaling keys llm_tier / llm_tier_degraded / llm_tier_depth), which
// the public Response type carries with json:"-" and therefore loses through
// a direct json.Marshal/unmarshal round-trip. The fix marshals through the
// package-internal cachedResponseWire struct; the PUBLIC Response JSON shape
// is unchanged.

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// newL2TestCache builds an L2Cache over a throwaway SQLite file in t.TempDir.
func newL2TestCache(t *testing.T) *L2Cache {
	t.Helper()
	c, err := NewL2Cache(L2CacheConfig{
		DBPath:     filepath.Join(t.TempDir(), "l2_test.db"),
		DefaultTTL: 5 * time.Minute,
	})
	if err != nil {
		t.Fatalf("NewL2Cache: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// Pin (a): a direct L2 Put -> Get round-trip restores ToolCalls AND
// Metadata (tier key/value equality asserted).
func TestL2RoundTripRestoresMetadataAndToolCalls(t *testing.T) {
	c := newL2TestCache(t)
	ctx := context.Background()

	key := CacheKey{PromptHash: "p222", ModelID: "model-222"}
	resp := &Response{
		Content: "answer",
		ToolCalls: []ToolCall{
			{ID: "call_1", Type: "function", Function: ToolCallFunction{Name: "get_weather", Arguments: `{"city":"Denver"}`}},
		},
		Usage:        TokenUsage{PromptTokens: 11, CompletionTokens: 7, TotalTokens: 18},
		Model:        "model-222",
		FinishReason: "tool_calls",
		CostUSD:      0.0123,
		Reasoning:    "because",
		Metadata: map[string]any{
			MetaKeyLLMTier:         "medium",
			MetaKeyLLMTierDegraded: true,
			// The fresh-path type stampMetadata writes (bughunt B-05): an
			// int, not the float64 a JSON round-trip would produce.
			MetaKeyLLMTierDepth: 2,
		},
	}

	c.Put(ctx, key, &CacheEntry{
		Response:  resp,
		CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(5 * time.Minute),
	})

	entry, found := c.Get(ctx, key)
	if !found {
		t.Fatal("L2 Get: expected hit, got miss")
	}

	got := entry.Response
	if got.Content != resp.Content {
		t.Errorf("Content = %q, want %q", got.Content, resp.Content)
	}
	if len(got.ToolCalls) != len(resp.ToolCalls) {
		t.Fatalf("ToolCalls len = %d, want %d", len(got.ToolCalls), len(resp.ToolCalls))
	}
	for i, want := range resp.ToolCalls {
		if got.ToolCalls[i] != want {
			t.Errorf("ToolCalls[%d] = %+v, want %+v", i, got.ToolCalls[i], want)
		}
	}
	if len(got.Metadata) != len(resp.Metadata) {
		t.Fatalf("Metadata len = %d, want %d (round-trip dropped tier metadata?)",
			len(got.Metadata), len(resp.Metadata))
	}
	for k, wantV := range resp.Metadata {
		gotV, ok := got.Metadata[k]
		if !ok {
			t.Errorf("Metadata missing tier key %q", k)
			continue
		}
		if gotV != wantV {
			t.Errorf("Metadata[%q] = %v (%T), want %v (%T)", k, gotV, gotV, wantV, wantV)
		}
		if gotV != nil && wantV != nil {
			if gt, wt := reflect.TypeOf(gotV), reflect.TypeOf(wantV); gt != wt {
				t.Errorf("Metadata[%q] type = %s, want %s (bughunt B-05: cache-hit Metadata must be type-identical to a fresh call's)",
					k, gt, wt)
			}
		}
	}
	// The consumer contract (client.go / internal/agent/loop.go
	// tierMetadataFromResponse): depth must survive the exact `.(int)`
	// assertion the consumers use.
	if depth, ok := got.Metadata[MetaKeyLLMTierDepth].(int); !ok || depth != 2 {
		t.Errorf("llm_tier_depth = %v (%T), want int 2 via .(int)", got.Metadata[MetaKeyLLMTierDepth], got.Metadata[MetaKeyLLMTierDepth])
	}
}

// Pin (a) coordinator variant: TokenCacheCoordinator.Put writes through to
// L2; with L1 drained, Get must serve from L2 with ToolCalls AND Metadata
// intact — identical shapes AND Go types from both tiers. The depth key
// goes in as int (the fresh-path type stampMetadata writes) and must come
// back as int, NOT the float64 encoding/json produces (bughunt B-05).
func TestCoordinatorL2HitRestoresMetadataAfterL1Eviction(t *testing.T) {
	cfg := CacheConfig{
		Enabled:      true,
		L1MaxEntries: 10000,
		L2Enabled:    true,
		L2DBPath:     filepath.Join(t.TempDir(), "l2_coord_test.db"),
		DefaultTTL:   5 * time.Minute,
		CleanupFreq:  time.Minute,
	}
	coord, err := NewTokenCacheCoordinator(cfg)
	if err != nil {
		t.Fatalf("NewTokenCacheCoordinator: %v", err)
	}
	ctx := context.Background()

	key := CacheKey{PromptHash: "coord222", ModelID: "model-222"}
	wantMeta := map[string]any{
		MetaKeyLLMTier:         "thinkhard",
		MetaKeyLLMTierDegraded: false,
		MetaKeyLLMTierDepth:    1,
	}
	coord.Put(ctx, key, &Response{
		Content: "coord answer",
		ToolCalls: []ToolCall{
			{ID: "call_c", Type: "function", Function: ToolCallFunction{Name: "list_files", Arguments: `{"path":"."}`}},
		},
		Model:    "model-222",
		Metadata: wantMeta,
	})

	// Sanity: L1 hit carries the metadata.
	l1Entry, ok := coord.Get(ctx, key)
	if !ok || len(l1Entry.Response.Metadata) != len(wantMeta) {
		t.Fatalf("L1 hit missing metadata: ok=%v metaLen=%d", ok, len(l1Entry.Response.Metadata))
	}

	// Force the L2 path: drain L1 so the next Get must fall through to L2
	// (and re-promote from the SQLite row). Entries are keyed by hash, so
	// Invalidate on the exact key removes it from both tiers via the
	// coordinator — instead drain L1 directly through its own Clear.
	coord.l1Cache.Clear()

	entry, found := coord.Get(ctx, key)
	if !found {
		t.Fatal("expected L2 hit after L1 drain, got miss")
	}
	got := entry.Response
	if len(got.ToolCalls) != 1 || got.ToolCalls[0].Function.Name != "list_files" {
		t.Errorf("ToolCalls not restored from L2: %+v", got.ToolCalls)
	}
	if len(got.Metadata) != len(wantMeta) {
		t.Fatalf("L2-hit Metadata len = %d, want %d (issue #222: L2 drops tier metadata)",
			len(got.Metadata), len(wantMeta))
	}
	for k, wantV := range wantMeta {
		gotV, ok := got.Metadata[k]
		if !ok || gotV != wantV {
			t.Errorf("L2-hit Metadata[%q] = %v, want %v", k, gotV, wantV)
		}
		if gotV != nil && wantV != nil {
			if gt, wt := reflect.TypeOf(gotV), reflect.TypeOf(wantV); gt != wt {
				t.Errorf("L2-hit Metadata[%q] type = %s, want %s (bughunt B-05: L2 hit must be type-identical to a fresh call)",
					k, gt, wt)
			}
		}
	}
	// Explicit pin of the consumer contract: the depth key must survive the
	// exact type assertion every consumer performs (client.go /
	// internal/agent/loop.go tierMetadataFromResponse).
	if depth, ok := got.Metadata[MetaKeyLLMTierDepth].(int); !ok || depth != 1 {
		t.Errorf("L2-hit llm_tier_depth = %v (%T), want int 1 via .(int) — consumers would record the -1 sentinel",
			got.Metadata[MetaKeyLLMTierDepth], got.Metadata[MetaKeyLLMTierDepth])
	}
}

// Pin (b): the PUBLIC JSON shape of Response is unchanged — marshaling a
// Response directly still omits Metadata (guards against "fixing" this by
// flipping the public tag).
func TestResponsePublicJSONOmitsMetadata(t *testing.T) {
	resp := &Response{
		Content:  "hello",
		Model:    "m",
		Metadata: map[string]any{MetaKeyLLMTier: "medium"},
	}
	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	if strings.Contains(s, "metadata") || strings.Contains(s, "medium") {
		t.Fatalf("public Response JSON leaked Metadata: %s", s)
	}
	// The shape guard: the wire must still carry the canonical fields.
	for _, want := range []string{`"content":"hello"`, `"model":"m"`, `"usage"`, `"finish_reason"`} {
		if !strings.Contains(s, want) {
			t.Errorf("public Response JSON missing %s: %s", want, s)
		}
	}
}

// Pin (c) red-proof helper: this test documents the exact mutation that
// makes pin (a) fail — delete the `Metadata map[string]any` field from
// cachedResponseWire (token_cache_l2.go) and
// TestL2RoundTripRestoresMetadataAndToolCalls goes RED with
// "Metadata len = 0, want 3 (round-trip dropped tier metadata?)"
// (TestCoordinatorL2HitRestoresMetadataAfterL1Eviction fails the same way).
// The compile-time assertion below keeps toCacheWireResponse/toResponse the
// ONLY projection points: if Metadata is removed from the wire struct these
// field references fail to compile, and the round-trip pin above fails at
// runtime if the projection drops it.
func TestCachedResponseWireCarriesMetadata(t *testing.T) {
	src := &Response{Metadata: map[string]any{"k": "v"}, Content: "x"}
	wire := toCacheWireResponse(src)
	if wire.Metadata == nil {
		t.Fatal("toCacheWireResponse dropped Metadata (red-proof mutation present)")
	}
	back := wire.toResponse()
	if back.Metadata["k"] != "v" {
		t.Fatalf("wire->Response lost Metadata: %+v", back.Metadata)
	}
}
