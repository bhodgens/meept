// teardown_llamaswap.go is the llama-swap half of the session-affinity
// teardown (llama-swap-runtime tree, 02-daemon-integration leaf 02,
// contract C4). The swap proxy is itself a llama-server-shaped HTTP server,
// so LlamaServerTeardown.Handles already claims its endpoint key; what this
// file adds is the ROUTE and TARGET difference:
//
//   - the erase goes through llama-swap's /upstream/<model_id>/ passthrough
//     (POST <proxy>/upstream/<model_id>/slots/0?action=erase). The proxy
//     path is a ROOT-level passthrough route, NOT a versioned llama-server
//     route — the /v1 strip the direct path applies must NOT run here.
//   - the erase TARGET is not the endpoint's own slot 0: behind the proxy
//     every registered model id has its own upstream llama-server and slot
//     space, so the model to erase is resolved from the endpoint's
//     registered ModelKeys (C7 accessor) — the first key the session was
//     actually using (the in-use set), falling back to the first key in
//     sorted order. An unresolvable target (no keys registered) skips the
//     erase entirely: a blind POST against the proxy could erase another
//     session's model.
//   - a 404 on the /upstream/ route (an older llama-swap without the
//     passthrough) falls back to the DIRECT upstream erase: the proxy's
//     /running payload carries the upstream's port, so the classic
//     POST <discovered-upstream>/slots/0?action=erase runs against it.
//     When the payload exposes no port the erase is marked skipped for
//     swap endpoints and ONE Warn is logged per endpoint — never per
//     session, or every archive spams the log.
//
// Everything here stays best-effort exactly like the direct path: no error
// from this file can fail a turn, an archive, or a shutdown.
package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// swapEraseRouteTemplate is the C4 erase route through the proxy's
// /upstream/ passthrough, with %s the llama-swap model id. The path is
// appended to the PROXY base URL verbatim — no /v1 strip (unlike the
// direct llamaServerEraseRoute path in teardown.go, the swap route lives
// at the proxy root and forwards to the upstream's own /slots/ endpoint).
const swapEraseRouteTemplate = "/upstream/%s/slots/0?action=erase"

// swapRunningTimeout bounds the /running GETs (the model-target probe and
// the upstream-port discovery). Deliberately tighter than the teardown
// adapter's per-call timeout: a hung proxy must not consume the whole
// erase window on a status read.
const swapRunningTimeout = 2 * time.Second

// swapEraseSkippedWarn tracks the endpoints that already had their
// "erase skipped" Warn emitted, so the fallback-less case (404 on
// /upstream/ AND no upstream port in /running) warns ONCE per endpoint
// rather than once per session teardown. Process-global like the swap
// endpoint marker it mirrors (llama-swap is a process-singleton reality).
var (
	swapEraseSkippedWarn   = map[string]struct{}{}
	swapEraseSkippedWarnMu sync.Mutex
)

// warnSwapFallbackOnce logs the /upstream/-404 fallback Warn at most once
// per endpoint (the once-per-endpoint record IS the map entry).
func warnSwapFallbackOnce(logger *slog.Logger, endpointKey, modelID string) {
	swapEraseSkippedWarnMu.Lock()
	_, dup := swapEraseSkippedWarn[endpointKey]
	if !dup {
		swapEraseSkippedWarn[endpointKey] = struct{}{}
	}
	swapEraseSkippedWarnMu.Unlock()
	if dup {
		return
	}
	logger.Warn("teardown: llama-swap /upstream/ passthrough unavailable (404); falling back to the direct upstream erase",
		"endpoint_key", endpointKey,
		"model_id", modelID)
}

// swapModelTargetLocked resolves the model id an erase on the swap endpoint
// targets, under m.mu: the DISPATCH-REGISTRY model the ending session
// actually served against when that key is registered on this endpoint
// (issue #202 — a session whose in-use row was already evicted must erase
// ITS model, not another session's in-use row), else the first in-use
// ModelKey of the endpoint, falling back to the first registered key in
// sorted order (pre-registry sessions keep the old fallback). dispatchModel
// is the session's dispatch-time record ("" when absent). No keys
// registered (or the endpoint is not the swap endpoint) -> "" and the
// caller skips the erase with a Debug log.
//
// NOTE: callers hold m.mu — this body must not call LlamaSwapModelIDs (it
// takes m.mu; non-reentrant). The key-collection logic mirrors it minus the
// swap-marker re-check (the erase path already established swap-ness via
// IsSwapEndpoint before dispatching here). dispatchModel is resolved by the
// caller BEFORE taking m.mu (the registry read takes swapDispatchMu; no
// path takes swapDispatchMu under m.mu).
func (m *RuntimeManager) swapModelTargetLocked(endpointKey, dispatchModel string) string {
	seen := make(map[string]struct{})
	var ids []string
	for _, cfg := range m.configs {
		if cfg == nil || cfg.EndpointKey != endpointKey {
			continue
		}
		for _, k := range cfg.ModelKeys {
			if _, dup := seen[k]; dup {
				continue
			}
			seen[k] = struct{}{}
			ids = append(ids, k)
		}
	}
	if len(ids) == 0 {
		return ""
	}
	sort.Strings(ids)
	// The session's OWN dispatch record wins when it names a model this
	// endpoint registered (issue #202): the in-use rows describe OTHER
	// sessions' models and say nothing about an ending session whose row
	// was evicted. An unregistered dispatch model (a stale record against
	// a since-deregistered key) falls through to the legacy order below.
	if dispatchModel != "" {
		if _, registered := seen[dispatchModel]; registered {
			return dispatchModel
		}
	}
	// Legacy order: in-use keys come first (the session being torn down
	// used one of them); a session whose in-use row was already evicted
	// erases the first registered model.
	for _, id := range ids {
		for providerID, cfg := range m.configs {
			if cfg == nil || cfg.EndpointKey != endpointKey {
				continue
			}
			if _, inUse := m.inUseModels[providerID+"/"+id]; inUse {
				return id
			}
		}
	}
	return ids[0]
}

// eraseSwap performs the C4 teardown of a llama-swap-served session: the
// /upstream/<model_id>/slots/0?action=erase POST against the PROXY, with
// the 404 fallback to the discovered direct upstream. Shared by the live
// and sweep paths (the caller resolved baseURL via TeardownBaseURL like
// the direct erase does).
func (t *LlamaServerTeardown) eraseSwap(ctx context.Context, sessionID, endpointKey, baseURL string) error {
	m, ok := t.manager.(*RuntimeManager)
	if !ok || m == nil {
		return nil
	}
	// Dispatch-registry model read BEFORE m.mu (the registry read takes
	// swapDispatchMu; swapModelTargetLocked is m.mu-only). Issue #202:
	// the erase target is the model this session actually dispatched
	// against, not the first in-use/registered key.
	dispatchModel := m.swapDispatchModelForSession(sessionID)
	m.mu.Lock()
	modelID := m.swapModelTargetLocked(endpointKey, dispatchModel)
	m.mu.Unlock()
	if modelID == "" {
		// Unknown model: skip + Debug (C4). A blind POST could erase
		// another session's upstream slot.
		t.logger.Debug("teardown: llama-swap erase skipped, no registered model ids for the endpoint",
			"session_id", sessionID,
			"endpoint_key", endpointKey)
		return nil
	}

	url := strings.TrimRight(baseURL, "/") + fmt.Sprintf(swapEraseRouteTemplate, modelID)
	resp, err := t.erasePost(ctx, url)
	if err != nil {
		return fmt.Errorf("teardown: swap erase %s: %w", endpointKey, err)
	}
	if resp.StatusCode == http.StatusNotFound {
		// Older llama-swap without the /upstream/ passthrough: discover
		// the upstream address from /running and erase DIRECTLY.
		if cErr := resp.Body.Close(); cErr != nil {
			t.logger.Debug("teardown: swap erase response close failed", "error", cErr)
		}
		return t.eraseSwapFallback(ctx, sessionID, endpointKey, baseURL, modelID)
	}
	body, bodyErr := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if cErr := resp.Body.Close(); cErr != nil {
		t.logger.Debug("teardown: swap erase response close failed", "error", cErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("teardown: swap erase %s: status %d: %s", endpointKey, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if bodyErr != nil {
		t.logger.Debug("teardown: swap erase response read truncated", "error", bodyErr)
	}
	t.logger.Info("teardown: llama-swap upstream kv cache erased",
		"session_id", sessionID,
		"endpoint_key", endpointKey,
		"model_id", modelID)
	return nil
}

// eraseSwapFallback handles the /upstream/ 404 (an older llama-swap without
// the passthrough): it logs the fallback Warn ONCE per endpoint, then
// retries the classic /slots/0?action=erase route — against the DISCOVERED
// upstream (the /running payload's port for the model, when the payload
// exposes one) or, when discovery yields nothing, against the same base URL
// (the registered proxy base is then also the direct upstream base, the
// pre-passthrough llama-swap topology). The frozen gate
// (TestLlamaSwapTeardownFallbackRoute) pins exactly this shape: 404 first,
// direct POST afterwards, Warn once per endpoint.
func (t *LlamaServerTeardown) eraseSwapFallback(ctx context.Context, sessionID, endpointKey, proxyBaseURL, modelID string) error {
	warnSwapFallbackOnce(t.logger, endpointKey, modelID)
	upstreamBase := proxyBaseURL
	if port, ok := fetchSwapUpstreamPort(ctx, proxyBaseURL, modelID, t.logger); ok {
		upstreamBase = swapBaseForPort(proxyBaseURL, port)
	}
	url := strings.TrimRight(upstreamBase, "/") + llamaServerEraseRoute
	resp, err := t.erasePost(ctx, url)
	if err != nil {
		return fmt.Errorf("teardown: swap fallback erase %s (upstream %s): %w", endpointKey, upstreamBase, err)
	}
	if dErr := drainAndCloseBody(resp.Body); dErr != nil {
		t.logger.Debug("teardown: swap fallback erase body close failed", "error", dErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("teardown: swap fallback erase %s: status %d", endpointKey, resp.StatusCode)
	}
	t.logger.Info("teardown: llama-swap upstream kv cache erased (direct fallback)",
		"session_id", sessionID,
		"endpoint_key", endpointKey,
		"model_id", modelID,
		"upstream", upstreamBase)
	return nil
}

// erasePost issues one bounded POST for the swap erase paths. The adapter's
// client already carries the teardown timeout; the request carries the
// caller's context (the coordinator's budget).
func (t *LlamaServerTeardown) erasePost(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
	if err != nil {
		return nil, fmt.Errorf("build erase request: %w", err)
	}
	return t.client.Do(req)
}

// drainAndCloseBody drains a bounded slice of an erase response body and
// closes it, reporting the close error. The bounded-drain read error is
// deliberately not returned: the response is discarded by contract, so a
// truncated drain carries no caller-actionable signal. It is still
// observed - a read that fails before draining anything is Debug-logged
// through the package-level slog default, never dropped on the floor.
func drainAndCloseBody(body io.ReadCloser) error {
	if body == nil {
		return nil
	}
	drained, drainErr := io.Copy(io.Discard, io.LimitReader(body, 4096))
	if drainErr != nil {
		slog.Debug("teardown: erase response drain incomplete",
			"drained_bytes", drained, "error", drainErr)
	}
	return body.Close()
}

// swapRunningModelsFrom fetches llama-swap's GET /running and returns the
// model ids the proxy currently has running (the documented payload is a
// JSON object keyed by model id with per-model state; see parseSwapRunning).
// Plain http.Client, bounded timeout, ANY error -> empty list + Debug log:
// a status read must never fail Status(). MUST be called with m.mu NOT held
// (network I/O).
func (m *RuntimeManager) swapRunningModelsFrom(endpointKey, baseURL string) []string {
	if baseURL == "" {
		return []string{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), swapRunningTimeout)
	defer cancel()
	models, err := fetchSwapRunning(ctx, baseURL)
	if err != nil {
		m.logger.Debug("llama-swap: /running fetch failed; RunningModels empty",
			"endpoint_key", endpointKey, "error", err)
		return []string{}
	}
	return models
}

// EndpointBaseURLForEndpoint resolves an ENDPOINT key (not a provider id)
// to its registered base URL. The status/running path keys on endpoints
// while EndpointBaseURL keys on providers.
func (m *RuntimeManager) EndpointBaseURLForEndpoint(endpointKey string) (string, bool) {
	if m == nil || endpointKey == "" {
		return "", false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	ep, ok := m.endpoints[endpointKey]
	if !ok || ep == nil || ep.hc == nil || ep.hc.baseURL == "" {
		return "", false
	}
	return ep.hc.baseURL, true
}

// fetchSwapRunning GETs <base>/running and extracts the running model ids
// via parseSwapRunning.
func fetchSwapRunning(ctx context.Context, baseURL string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/running", nil)
	if err != nil {
		return nil, fmt.Errorf("build /running request: %w", err)
	}
	client := &http.Client{Timeout: swapRunningTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET /running: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // best-effort drain
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read /running body: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("GET /running: status %d", resp.StatusCode)
	}
	return parseSwapRunning(body), nil
}

// parseSwapRunning extracts the running model ids from a /running payload.
// Accepted shapes (the documented variants the gate pins): an object keyed
// by model id with per-model state entries ({"m": {"state": "ready"}}),
// the single-model object ({"model": "x", "state": "ready"}), and a bare
// JSON array of ids. Anything else -> nil.
func parseSwapRunning(body []byte) []string {
	var raw any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil
	}
	switch v := raw.(type) {
	case []any:
		var out []string
		for _, item := range v {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	case map[string]any:
		// Single-model form: the payload names the model in a "model" key.
		if s, ok := v["model"].(string); ok && s != "" {
			return []string{s}
		}
		// Keyed multi-model form: model id -> state entry. Presence in the
		// /running map IS "running" (llama-swap lists only loaded models);
		// an explicit `"state": "stopped"` entry is the one documented
		// not-running marker and is filtered.
		var out []string
		for id, entry := range v {
			if id == "" {
				continue
			}
			if entryMap, ok := entry.(map[string]any); ok {
				if state, ok := entryMap["state"].(string); ok && strings.EqualFold(state, "stopped") {
					continue
				}
				out = append(out, id)
				continue
			}
			if b, ok := entry.(bool); ok && !b {
				continue
			}
			out = append(out, id)
		}
		return out
	default:
		return nil
	}
}

// fetchSwapUpstreamPort discovers the upstream address of modelID from the
// proxy's /running payload. The payload exposes ports only in the keyed
// per-model form ({"m": {"port": 5801, ...}}); every other shape yields
// ok=false — the caller records the erase-skip deviation.
func fetchSwapUpstreamPort(ctx context.Context, proxyBaseURL, modelID string, logger *slog.Logger) (int, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(proxyBaseURL, "/")+"/running", nil)
	if err != nil {
		return 0, false
	}
	client := &http.Client{Timeout: swapRunningTimeout}
	resp, err := client.Do(req)
	if err != nil {
		if logger != nil {
			logger.Debug("teardown: llama-swap /running discovery failed",
				"error", err)
		}
		return 0, false
	}
	defer resp.Body.Close() //nolint:errcheck // best-effort drain
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, false
	}
	var payload map[string]any
	if json.Unmarshal(body, &payload) != nil {
		return 0, false
	}
	entry, ok := payload[modelID].(map[string]any)
	if !ok {
		return 0, false
	}
	return swapPortFromEntry(entry)
}

// swapPortFromEntry extracts the upstream port from one /running model
// entry. Accepted key spellings: "port", "upstream_port", "upstream-port"
// (float64 from JSON, or an int-convertible string).
func swapPortFromEntry(entry map[string]any) (int, bool) {
	for _, key := range []string{"port", "upstream_port", "upstream-port"} {
		switch v := entry[key].(type) {
		case float64:
			p := int(v)
			if p > 0 && p < 65536 {
				return p, true
			}
		case string:
			var p int
			if _, err := fmt.Sscanf(v, "%d", &p); err == nil && p > 0 && p < 65536 {
				return p, true
			}
		}
	}
	// Some builds carry the full upstream URL instead of a bare port.
	if u, ok := entry["url"].(string); ok {
		if p := portFromUpstreamURL(u); p > 0 {
			return p, true
		}
	}
	return 0, false
}

// portFromUpstreamURL extracts the port from "http://127.0.0.1:5801/v1"-style
// upstream URLs.
func portFromUpstreamURL(u string) int {
	idx := strings.LastIndex(u, ":")
	if idx < 0 {
		return 0
	}
	tail := u[idx+1:]
	end := 0
	for end < len(tail) && tail[end] >= '0' && tail[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0
	}
	var p int
	if _, err := fmt.Sscanf(tail[:end], "%d", &p); err != nil {
		return 0
	}
	if p > 0 && p < 65536 {
		return p
	}
	return 0
}

// swapBaseForPort builds the direct upstream base URL for a discovered
// port, keeping the proxy's host (llama-swap binds upstreams on loopback).
func swapBaseForPort(proxyBaseURL string, port int) string {
	base := strings.TrimRight(proxyBaseURL, "/")
	if i := strings.Index(base, "://"); i >= 0 {
		rest := base[i+3:]
		if j := strings.Index(rest, "/"); j >= 0 {
			rest = rest[:j]
		}
		if k := strings.LastIndex(rest, ":"); k > 0 {
			rest = rest[:k]
		}
		return base[:i+3] + rest + fmt.Sprintf(":%d", port)
	}
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}
