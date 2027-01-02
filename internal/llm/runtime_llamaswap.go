package llm

// llama-swap endpoint classification seams (llama-swap-runtime tree,
// 02-daemon-integration branch, contract C7). The swap proxy is registered
// through the ordinary RuntimeManager path, so the manager needs (a) a
// marker that an endpoint IS the llama-swap proxy and (b) an accessor for
// the model IDs registered under it. Leaf 02 (teardown/status/RPC) consumes
// both; leaf 01 (registration) sets them.

import (
	"slices"
	"sort"
)

// swap markers live ON the RuntimeManager (swapEndpoints / swapEndpointsMu,
// declared in runtime_manager.go): per-manager isolation so a test's
// ephemeral httptest host:port cannot leak into a later test that reuses the
// same port (the daemon owns one manager, so per-manager == process-wide).

// RegisterSwapEndpoint marks endpointKey as the llama-swap proxy endpoint on
// this manager. Idempotent.
func (m *RuntimeManager) RegisterSwapEndpoint(endpointKey string) {
	if m == nil {
		return
	}
	m.swapEndpointsMu.Lock()
	defer m.swapEndpointsMu.Unlock()
	if m.swapEndpoints == nil {
		m.swapEndpoints = make(map[string]struct{})
	}
	m.swapEndpoints[endpointKey] = struct{}{}
}

// IsSwapEndpoint reports whether endpointKey was marked as the llama-swap
// proxy endpoint.
func (m *RuntimeManager) IsSwapEndpoint(endpointKey string) bool {
	if m == nil {
		return false
	}
	m.swapEndpointsMu.RLock()
	defer m.swapEndpointsMu.RUnlock()
	_, ok := m.swapEndpoints[endpointKey]
	return ok
}

// hasSwapEndpoint reports whether ANY endpoint is marked as the llama-swap
// proxy on this manager.
func (m *RuntimeManager) hasSwapEndpoint() bool {
	if m == nil {
		return false
	}
	m.swapEndpointsMu.RLock()
	defer m.swapEndpointsMu.RUnlock()
	return len(m.swapEndpoints) > 0
}

// HasSwapEndpoint is the exported twin of hasSwapEndpoint for daemon wiring
// (the in-use union at boot needs the swap-active predicate).
func (m *RuntimeManager) HasSwapEndpoint() bool {
	return m.hasSwapEndpoint()
}

// SwapEndpointKeys returns the marked swap endpoint keys, sorted.
func (m *RuntimeManager) SwapEndpointKeys() []string {
	if m == nil {
		return nil
	}
	m.swapEndpointsMu.RLock()
	keys := make([]string, 0, len(m.swapEndpoints))
	for k := range m.swapEndpoints {
		keys = append(keys, k)
	}
	m.swapEndpointsMu.RUnlock()
	sort.Strings(keys)
	return keys
}

// PendingSwapLocalModels returns the pulled-GGUF records queued by
// QueueSwapLocalModel (F10): models pulled while llama-swap mode was active,
// to be folded into the generated YAML at the next Generate+Write cycle.
func (m *RuntimeManager) PendingSwapLocalModels() []ModelRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ModelRecord, len(m.pendingSwapLocal))
	copy(out, m.pendingSwapLocal)
	return out
}

// QueueSwapLocalModel appends rec to the pending pulled-GGUF queue consumed
// by the swap-mode regeneration (F10).
func (m *RuntimeManager) QueueSwapLocalModel(rec ModelRecord) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pendingSwapLocal = append(m.pendingSwapLocal, rec)
}

// LlamaSwapModelIDs returns the model IDs registered for the swap endpoint
// with the given key (C7): the union of every registered config's ModelKeys
// whose EndpointKey matches, sorted, deduplicated. A non-swap (or unknown)
// key returns nil — the accessor never fabricates a model list.
func (m *RuntimeManager) LlamaSwapModelIDs(endpointKey string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.swapEndpointsMu.RLock()
	_, isSwap := m.swapEndpoints[endpointKey]
	m.swapEndpointsMu.RUnlock()
	if !isSwap {
		return nil
	}
	seen := map[string]struct{}{}
	var out []string
	for _, cfg := range m.configs {
		if cfg == nil || cfg.EndpointKey != endpointKey {
			continue
		}
		for _, k := range cfg.ModelKeys {
			if _, dup := seen[k]; dup {
				continue
			}
			seen[k] = struct{}{}
			out = append(out, k)
		}
	}
	if out == nil {
		return nil
	}
	sortStrings(out)
	return out
}

// sortStrings is a tiny local helper so this file need not import sort.
func sortStrings(s []string) {
	slices.Sort(s)
}
