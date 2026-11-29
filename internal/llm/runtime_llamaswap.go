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
	"sync"
)

// swapEndpointsMu guards swapEndpoints. It is a separate mutex from m.mu so
// the marker can be set before/around RegisterConfig without ordering
// questions.
var (
	swapEndpointsMu sync.RWMutex
	swapEndpoints   = map[string]struct{}{}
)

// RegisterSwapEndpoint marks endpointKey as the llama-swap proxy endpoint.
// Idempotent.
func (m *RuntimeManager) RegisterSwapEndpoint(endpointKey string) {
	swapEndpointsMu.Lock()
	defer swapEndpointsMu.Unlock()
	swapEndpoints[endpointKey] = struct{}{}
}

// IsSwapEndpoint reports whether endpointKey was marked as the llama-swap
// proxy endpoint.
func (m *RuntimeManager) IsSwapEndpoint(endpointKey string) bool {
	swapEndpointsMu.RLock()
	defer swapEndpointsMu.RUnlock()
	_, ok := swapEndpoints[endpointKey]
	return ok
}

// hasSwapEndpoint reports whether ANY endpoint is marked as the llama-swap
// proxy. Package-level marker state means this is process-wide rather than
// per-manager, which matches the daemon's process-singleton reality.
func (m *RuntimeManager) hasSwapEndpoint() bool {
	swapEndpointsMu.RLock()
	defer swapEndpointsMu.RUnlock()
	return len(swapEndpoints) > 0
}

// HasSwapEndpoint is the exported twin of hasSwapEndpoint for daemon wiring
// (the in-use union at boot needs the swap-active predicate).
func (m *RuntimeManager) HasSwapEndpoint() bool {
	return m.hasSwapEndpoint()
}

// SwapEndpointKeys returns the marked swap endpoint keys, sorted.
func (m *RuntimeManager) SwapEndpointKeys() []string {
	swapEndpointsMu.RLock()
	keys := make([]string, 0, len(swapEndpoints))
	for k := range swapEndpoints {
		keys = append(keys, k)
	}
	swapEndpointsMu.RUnlock()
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
	swapEndpointsMu.RLock()
	_, isSwap := swapEndpoints[endpointKey]
	swapEndpointsMu.RUnlock()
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
