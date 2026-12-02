package llm

// Swap-proxy baseURL rewrite with an ORIGINAL dial-target memory (bughunt
// 2026-11-30 RG1-H1, the reload twin of the H13 boot rewrite).
//
// H13 (a2b060e22) rewrote resolver baseURLs to the llama-swap proxy at BOOT
// only. The SIGHUP reload path (regenerateLlamaSwapConfig) re-ran Generate +
// WriteLlamaSwapConfig but never re-ran (or reverted) the rewrite, and
// RewriteProviderBaseURL overwrites mc.BaseURL in place - the ORIGINAL dial
// target survived nowhere. A swap-disable reload left every resolver model
// dialing the dead proxy port until restart; a swap-enable via reload never
// rewrote at all.
//
// The fix keeps the ORIGINAL (pre-rewrite) baseURL per resolver model config
// (Resolver.swapOriginalBaseURLs, recorded at first rewrite). The enabled
// path re-resolves every rewritten entry from that ORIGINAL (an entry
// already carrying the proxy base is re-pointed from its original, never
// double-proxied); the disabled path restores the ORIGINAL exactly. Both
// survive any number of enable/disable cycles.

import "sync"

// swapBaseMu guards Resolver.swapOriginalBaseURLs. A package-level mutex
// next to a per-resolver field: the Resolver's own .mu cannot be reused
// because the rewrite/restore helpers run WHILE r.mu is held by the caller
// (rewrite reads/writes model configs under it), and a second resolver-side
// lock would be redundant anyway - swapBaseMu is only ever taken inside an
// r.mu critical section, never the reverse (no inversion is possible; no
// other code takes swapBaseMu).
var swapBaseMu sync.Mutex

// originalBaseURLKey builds the identity key for a model config.
func originalBaseURLKey(providerID, modelID string) string {
	return providerID + "\x00" + modelID
}

// RewriteProviderBaseURLForSwap re-points every resolver model config of
// providerID at proxyBase, remembering the ORIGINAL dial target at first
// rewrite. IDEMPOTENT: a model config already carrying proxyBase is
// re-resolved from its recorded ORIGINAL before being rewritten, so N
// consecutive enabled passes leave exactly the boot-enable state (no
// double-proxy hop). Returns the number of model configs rewritten
// (RewriteProviderBaseURL's contract, unchanged).
func (r *Resolver) RewriteProviderBaseURLForSwap(providerID, proxyBase string) int {
	if r == nil || providerID == "" || proxyBase == "" {
		return 0
	}
	r.mu.Lock()
	n := 0
	rewrite := func(mc *ModelConfig) {
		if mc == nil || mc.ProviderID != providerID {
			return
		}
		key := originalBaseURLKey(providerID, mc.ModelID)
		swapBaseMu.Lock()
		original, recorded := r.swapOriginalBaseURLs[key]
		if !recorded {
			// First rewrite of this identity: capture the current dial
			// target as the ORIGINAL.
			if r.swapOriginalBaseURLs == nil {
				r.swapOriginalBaseURLs = map[string]string{}
			}
			r.swapOriginalBaseURLs[key] = mc.BaseURL
			original = mc.BaseURL
		}
		swapBaseMu.Unlock()
		if original != proxyBase {
			mc.BaseURL = proxyBase
		}
		n++
	}
	rewrite(r.defaultModel)
	rewrite(r.smallModel)
	rewrite(r.decisionModel)
	for _, mc := range r.allModels {
		rewrite(mc)
	}
	for _, entry := range r.aliases {
		for _, mc := range entry.Models {
			rewrite(mc)
		}
	}
	r.mu.Unlock()
	return n
}

// RestoreProviderBaseURLs reverts every rewritten resolver model config of
// providerID back to its ORIGINAL (pre-rewrite) dial target. Returns the
// number of model configs restored. Identities never rewritten keep their
// current baseURL byte-identically (nothing to restore). Safe after ANY
// number of enable/disable cycles: each pass re-reads the ORIGINAL memory,
// never the possibly-rewritten live value.
func (r *Resolver) RestoreProviderBaseURLs(providerID string) int {
	if r == nil || providerID == "" {
		return 0
	}
	r.mu.Lock()
	n := 0
	restore := func(mc *ModelConfig) {
		if mc == nil || mc.ProviderID != providerID {
			return
		}
		swapBaseMu.Lock()
		original, recorded := r.swapOriginalBaseURLs[originalBaseURLKey(providerID, mc.ModelID)]
		swapBaseMu.Unlock()
		if recorded {
			mc.BaseURL = original
			n++
		}
	}
	restore(r.defaultModel)
	restore(r.smallModel)
	restore(r.decisionModel)
	for _, mc := range r.allModels {
		restore(mc)
	}
	for _, entry := range r.aliases {
		for _, mc := range entry.Models {
			restore(mc)
		}
	}
	r.mu.Unlock()
	return n
}
