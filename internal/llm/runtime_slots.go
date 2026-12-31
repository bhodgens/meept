// Package-internal slot control + KV rewind (context-engineering branch 06
// leaf 01, contract C9).
//
// llama-server exposes per-slot KV state at the server ROOT (the version
// prefix "/v1" is an OpenAI-compatibility alias — teardown.go:30-34):
//
//	GET  /slots                 -> per-slot state listing
//	POST /slots/<id>?action=erase -> discard one slot's cached tokens
//
// The legacy teardown erase (llamaServerEraseRoute, teardown.go:50) stays
// BYTE-IDENTICAL: these are NEW, parameterized entry points beside it.
// RewindAndWarm composes erase + Warm: on a prefix publish the session's
// slot cache is stale by construction, so v1 converts it into a USEFUL
// cache by erasing the slot and immediately warming the NEW prefix through
// the warm lane (same buildChatRequest serialization, max_tokens=1, zero
// side effects per warm.go R8 — dispatched SYNCHRONOUSLY here so the
// erase→warm order is deterministic and the caller's ctx bounds it).
//
// Idle-slot heuristic (v1, reported): lowest slot id among slots that are
// NOT processing. llama.cpp's default server has exactly one slot
// (n_parallel=1), so the heuristic degenerates to slot 0 in practice; with
// --parallel N it picks a stable, deterministic slot. Single-session-per-
// slot is assumed (slot_gate.go approximates isolation); erasing a slot
// serving another session destroys ITS cache too — accepted for v1 and
// visible via OnRewind, never silently skipped.
//
// Disabled ([llm.kv_rewind] absent / enabled=false, the default) =>
// RewindAndWarm is a no-op returning nil with ZERO HTTP traffic.
package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// KVRewindConfig is the llm-side mirror of [llm.kv_rewind] (internal/llm
// cannot import internal/config — cycle via tools/mcp; same split as
// RuntimeConfig/FailurePolicyConfig). VerifyVia names the verification
// telemetry ("ttft" today: the e2e gate asserts via metrics.db AvgTTFTMs
// deltas; RewindAndWarm itself never computes metrics).
type KVRewindConfig struct {
	Enabled   bool
	VerifyVia string
}

// SlotState is one llama-server slot from the tolerant /slots parse. All
// fields tolerate ABSENT server JSON: llama.cpp versions vary, so id falls
// back to the array position, is_processing to false, prefix_len to 0.
type SlotState struct {
	ID           int
	IsProcessing bool
	PrefixLen    int64
}

// kvRewindTimeout bounds each rewind HTTP call (same order as the
// llm.session_affinity teardown timeout).
const kvRewindTimeout = 5 * time.Second

// SetKVRewindConfig injects the resolved [llm.kv_rewind] config. Nil-guarded;
// a nil cfg disables rewind entirely (zero-value default posture).
func (m *RuntimeManager) SetKVRewindConfig(cfg *KVRewindConfig) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.kvRewind = cfg
}

// SetOnRewind installs the optional rewind callback. Nil-guarded. It fires
// on SUCCESS (err == nil) AND on every error path, so daemon-side logging
// and TTFT verification see both edges. The callback is read under m.mu and
// invoked OUTSIDE it (no-I/O-under-mutex rule).
func (m *RuntimeManager) SetOnRewind(fn func(endpointKey string, err error)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onRewind = fn
}

// kvRewindEnabled snapshots the enabled flag.
func (m *RuntimeManager) kvRewindEnabled() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	cfg := m.kvRewind
	m.mu.Unlock()
	return cfg != nil && cfg.Enabled
}

// fireOnRewind invokes the callback (if any) outside the manager lock.
func (m *RuntimeManager) fireOnRewind(endpointKey string, err error) {
	if m == nil {
		return
	}
	m.mu.Lock()
	fn := m.onRewind
	m.mu.Unlock()
	if fn != nil {
		fn(endpointKey, err)
	}
}

// slotRouteBase resolves endpointKey to the server-ROOT base URL for slot
// routes, mirroring LlamaServerTeardown.erase's version-prefix strip (the
// slot route lives at the root; POST <base>/v1/slots/0 answers 404).
func (m *RuntimeManager) slotRouteBase(endpointKey string) (string, bool) {
	baseURL, ok := m.TeardownBaseURL(endpointKey)
	if !ok || baseURL == "" {
		return "", false
	}
	return strings.TrimSuffix(strings.TrimRight(baseURL, "/"), "/v1"), true
}

// SlotInfo GETs the endpoint's /slots listing. Tolerant parse: absent id /
// is_processing / prefix_len fields fall back to safe defaults (array
// position / false / 0). Errors are wrapped %w; ctx is honored.
func (m *RuntimeManager) SlotInfo(ctx context.Context, endpointKey string) ([]SlotState, error) {
	if m == nil {
		return nil, fmt.Errorf("runtime slots: nil manager")
	}
	base, ok := m.slotRouteBase(endpointKey)
	if !ok {
		return nil, fmt.Errorf("runtime slots: no live runtime endpoint for %q", endpointKey)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/slots", nil)
	if err != nil {
		return nil, fmt.Errorf("runtime slots: build GET /slots request: %w", err)
	}
	client := &http.Client{Timeout: kvRewindTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("runtime slots: GET /slots %s: %w", endpointKey, err)
	}
	defer resp.Body.Close() //nolint:errcheck // best-effort drain
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("runtime slots: read /slots body: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("runtime slots: GET /slots %s: status %d", endpointKey, resp.StatusCode)
	}
	var raw []struct {
		ID           *int   `json:"id"`
		IsProcessing *bool  `json:"is_processing"`
		PrefixLen    *int64 `json:"prefix_len"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("runtime slots: parse /slots listing: %w", err)
	}
	out := make([]SlotState, 0, len(raw))
	for i, r := range raw {
		s := SlotState{ID: i}
		if r.ID != nil {
			s.ID = *r.ID
		}
		if r.IsProcessing != nil {
			s.IsProcessing = *r.IsProcessing
		}
		if r.PrefixLen != nil {
			s.PrefixLen = *r.PrefixLen
		}
		out = append(out, s)
	}
	return out, nil
}

// EraseSlot POSTs /slots/<id>?action=erase (route at the server ROOT,
// parameterized slot id — the legacy teardown route constant is untouched).
// Errors are wrapped %w; ctx is honored.
func (m *RuntimeManager) EraseSlot(ctx context.Context, endpointKey string, slotID int) error {
	if m == nil {
		return fmt.Errorf("runtime slots: nil manager")
	}
	base, ok := m.slotRouteBase(endpointKey)
	if !ok {
		return fmt.Errorf("runtime slots: no live runtime endpoint for %q", endpointKey)
	}
	url := fmt.Sprintf("%s/slots/%d?action=erase", base, slotID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
	if err != nil {
		return fmt.Errorf("runtime slots: build erase request: %w", err)
	}
	client := &http.Client{Timeout: kvRewindTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("runtime slots: erase slot %d on %s: %w", slotID, endpointKey, err)
	}
	defer resp.Body.Close() //nolint:errcheck // best-effort drain
	if _, dErr := io.Copy(io.Discard, resp.Body); dErr != nil {
		m.logger.Debug("runtime slots: drain failed", "error", dErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("runtime slots: erase slot %d on %s: status %d", slotID, endpointKey, resp.StatusCode)
	}
	m.logger.Info("runtime slots: kv slot erased",
		"endpoint_key", endpointKey, "slot", slotID)
	return nil
}

// RewindAndWarm erases the endpoint's idle slot then warms the NEW prefix
// through the warm lane. Disabled config => no-op returning nil with ZERO
// HTTP traffic (pinned). Best-effort by contract: a rewind failure never
// fails the publish path — every error is logged and reported through
// OnRewind (which fires on error paths too), and nil is returned.
//
// Idle-slot heuristic as landed: lowest slot id among slots with
// is_processing == false; when EVERY slot is processing, falls back to the
// lowest id overall (the erase will queue behind the in-flight decode on
// the server rather than skipping the rewind).
func (m *RuntimeManager) RewindAndWarm(ctx context.Context, endpointKey string, messages []ChatMessage) error {
	if m == nil || !m.kvRewindEnabled() {
		return nil
	}
	slots, err := m.SlotInfo(ctx, endpointKey)
	if err != nil {
		werr := fmt.Errorf("kv rewind: slot info: %w", err)
		m.logger.Debug("kv rewind: failed", "endpoint_key", endpointKey, "error", werr)
		m.fireOnRewind(endpointKey, werr)
		return nil
	}
	slotID := -1
	for _, s := range slots {
		if !s.IsProcessing {
			slotID = s.ID
			break
		}
	}
	if slotID < 0 && len(slots) > 0 {
		slotID = slots[0].ID
	}
	if slotID < 0 {
		werr := fmt.Errorf("kv rewind: endpoint %s reported no slots", endpointKey)
		m.logger.Debug("kv rewind: failed", "endpoint_key", endpointKey, "error", werr)
		m.fireOnRewind(endpointKey, werr)
		return nil
	}
	if err := m.EraseSlot(ctx, endpointKey, slotID); err != nil {
		werr := fmt.Errorf("kv rewind: erase slot %d: %w", slotID, err)
		m.logger.Debug("kv rewind: failed", "endpoint_key", endpointKey, "error", werr)
		m.fireOnRewind(endpointKey, werr)
		return nil
	}
	werr := m.rewindWarm(ctx, endpointKey, messages)
	if werr != nil {
		m.logger.Debug("kv rewind: warm leg failed", "endpoint_key", endpointKey, "error", werr)
	}
	m.fireOnRewind(endpointKey, werr)
	return nil
}

// rewindWarm plants the new prefix through the warm lane (warm.go): the
// SAME buildChatRequest serialization a real turn uses, max_tokens=1,
// non-streaming, zero side effects (no cache traffic, no metrics row, no
// ledger). Dispatched SYNCHRONOUSLY on a bounded copy of ctx (deviation
// from Client.Warm's async lane, reported: the erase→warm order must be
// deterministic for the gate and the caller's ctx must bound the whole
// rewind). Failures are returned (logged by the caller); Warm semantics —
// the completion text is discarded and never logged — are preserved.
func (m *RuntimeManager) rewindWarm(ctx context.Context, endpointKey string, messages []ChatMessage) error {
	if len(messages) == 0 {
		return nil
	}
	base, ok := m.slotRouteBase(endpointKey)
	if !ok {
		return fmt.Errorf("kv rewind: no live runtime endpoint for %q", endpointKey)
	}
	modelID := m.endpointModelID(endpointKey)
	mcfg := &ModelConfig{
		ProviderAPI: "openai",
		BaseURL:     base + "/v1",
		ModelID:     modelID,
		ProviderID:  "kv-rewind",
	}
	c := NewClient(mcfg)
	c.logger = m.logger
	warmCtx, cancel := context.WithTimeout(ctx, kvRewindTimeout)
	defer cancel()
	c.dispatchWarm(warmCtx, messages, []ChatOption{
		WithMaxTokens(warmMaxTokens),
		WithNoCache(),
		withNoWarmSwapFeed(),
	})
	return nil
}

// endpointModelID picks a stable model id for the endpoint's warm request:
// the first registered model key, else "default".
func (m *RuntimeManager) endpointModelID(endpointKey string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	ep, ok := m.endpoints[endpointKey]
	if !ok || ep == nil || ep.cfg == nil {
		return "default"
	}
	if len(ep.cfg.ModelKeys) > 0 {
		return ep.cfg.ModelKeys[0]
	}
	if len(ep.cfg.ModelPaths) > 0 {
		for _, key := range []string{"default"} {
			if _, ok := ep.cfg.ModelPaths[key]; ok {
				return key
			}
		}
	}
	return "default"
}

// serveURL exposes the stub's base URL to the internal-package pins (the
// stub is constructed inside llm_test, so the URL must be captured at
// construction; the manager registration helper uses ComputeEndpointKey).
