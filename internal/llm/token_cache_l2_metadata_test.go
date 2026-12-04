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

	"github.com/bhodgens/meept/internal/migrate"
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

// #198 pin: an entry expiring MID-SECOND survives a cleanupExpired tick whose
// cutoff lands on that same wall-second. The defect shape: both expires_at
// and the cutoff were written time.Format(time.RFC3339Nano) (variable width),
// so an entry expiring ":10.5" compared lexically '<' against a cutoff ":10Z"
// ('5' < 'Z' bytes) and the row was deleted up to a full second early — while
// still live by every wall-clock check.
//
// RED-PROOF: revert cleanupExpired's cutoff to `l2Now().Format(RFC3339Nano)`
// (and Put's writer likewise) while keeping l2Now pinned to the second
// boundary: the cutoff becomes ":SSZ" (20 chars), the stored expiry ":SS.5Z"
// (22 chars), and this test goes RED with "mid-second entry deleted by
// cleanup tick" — the exact ':10.5' vs ':10Z' byte-wise shape.
func TestL2MidSecondExpirySurvivesCleanupTick(t *testing.T) {
	// Pin the cleanup cutoff to an exact UTC second boundary (:SSZ shape
	// under the old variable-width writer — the maximum-hazard cutoff).
	base := time.Now().Truncate(time.Second).UTC()
	l2Now = func() time.Time { return base }
	t.Cleanup(func() { l2Now = time.Now })
	// Expiry at :SS.5 — inside the same wall-second as the cutoff.
	expiresAt := base.Add(500 * time.Millisecond)

	c := newL2TestCache(t)
	ctx := context.Background()

	key := CacheKey{PromptHash: "p198", ModelID: "model-198"}
	c.Put(ctx, key, &CacheEntry{
		Response:  &Response{Content: "mid-second", Model: "model-198"},
		CreatedAt: base,
		ExpiresAt: expiresAt,
	})

	c.cleanupExpired()

	entry, found := c.Get(ctx, key)
	if !found {
		t.Fatal("mid-second entry deleted by cleanup tick (lexical expires_at compare regressed to variable width?)")
	}
	if entry.Response.Content != "mid-second" {
		t.Fatalf("unexpected content after cleanup: %q", entry.Response.Content)
	}
	// The stored expiry must round-trip through the fixed-width shape
	// byte-identically (the ":SS.500000000Z" the cutoff must sort BELOW).
	if got, want := entry.ExpiresAt.Format(migrate.IsoTimeLayout), expiresAt.UTC().Format(migrate.IsoTimeLayout); got != want {
		t.Fatalf("expires_at round-trip mismatch: %q vs %q", got, want)
	}
}

// #198 pin, legacy-row half: a row written by a PRE-FIX binary (variable-width
// RFC3339Nano expires_at, planted directly in SQL so initDB's padding pass
// never saw it — reopened caches DO get padded, so re-open the cache to prove
// the padding pass repairs the legacy shape before any compare).
func TestL2LegacyVariableWidthRowsPaddedAtOpen(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "l2_legacy.db")
	c, err := NewL2Cache(L2CacheConfig{DBPath: dbPath, DefaultTTL: 5 * time.Minute})
	if err != nil {
		t.Fatalf("NewL2Cache: %v", err)
	}
	ctx := context.Background()

	base := time.Now().Truncate(time.Second).UTC()
	legacyExpiry := base.Add(time.Minute) // :SS.000000000 padded = ":SS.000000000Z"

	// Plant the row bypassing Put: raw variable-width legacy shape (".0Z" —
	// RFC3339Nano trims the trailing zeros), exactly what a pre-fix binary
	// wrote.
	legacyStr := base.Add(time.Minute).Format("2006-01-02T15:04:05.0Z07:00")
	if len(legacyStr) >= migrate.FixedWidthTimeLen {
		t.Fatalf("test setup: %q not a legacy short shape", legacyStr)
	}
	_, err = c.pool.Exec(ctx, `INSERT INTO token_cache
		(cache_key, prompt_hash, model_id, file_hashes_json, response_json, created_at, expires_at, hit_count, last_accessed)
		VALUES (?, ?, ?, '{}', ?, ?, ?, 0, ?)`,
		buildL2Key(CacheKey{PromptHash: "p198legacy", ModelID: "model-198"}),
		"p198legacy", "model-198",
		`{"content":"legacy","usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0},"model":"model-198","finish_reason":"stop"}`,
		migrate.IsoTime(base), legacyStr, legacyStr,
	)
	if err != nil {
		t.Fatalf("plant legacy row: %v", err)
	}
	_ = c.Close()

	// Reopen: the padding pass must repair the legacy shape BEFORE any
	// comparison, and the entry must stay live past its (future) expiry even
	// through a cleanup tick.
	c2, err := NewL2Cache(L2CacheConfig{DBPath: dbPath, DefaultTTL: 5 * time.Minute})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = c2.Close() }()

	c2.cleanupExpired()

	entry, found := c2.Get(ctx, CacheKey{PromptHash: "p198legacy", ModelID: "model-198"})
	if !found {
		t.Fatal("legacy variable-width row deleted by cleanup after reopen (padding pass missing or cutoff compared lexically against padded value?)")
	}
	if entry.Response.Content != "legacy" {
		t.Fatalf("unexpected content: %q", entry.Response.Content)
	}
	_ = legacyExpiry
}
