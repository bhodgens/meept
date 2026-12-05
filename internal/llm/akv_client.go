// AKV payload client + capability probe (context-engineering branch 06
// leaf 03, contract C10).
//
// The AKV protocol adds OPTIONAL top-level payload fields beside
// "messages" (zero-based indices into the CURRENT request's messages
// array, recomputed every call):
//
//	"drop_message": {"<trigger_idx>": [<dropped_idx>, ...]}
//	"reposition":   [<trigger_idx>, ...]
//
// Drop executes BEFORE reposition at the same boundary. The client NEVER
// removes messages from the request — the full history is always sent.
// Capable servers echo usage.prompt_tokens_details.drop_skipped_tokens /
// repos_tokens; strict OpenAI-compatible servers REJECT unknown fields
// with HTTP 400 (pydantic) — the common cloud case; lenient servers
// accept and ignore (200 without echo). Outcomes B and C cache
// not-capable for the (host, session) and the fields are NEVER sent
// again. On the strict-400 probe outcome the turn is RETRIED ONCE without
// the fields before caching, so a user's turn never dies to a probe.
//
// Policy v1: drop only tool-role observations older than the last K
// sent-turn boundaries; reposition after drops every RepositionEvery
// boundaries past RepositionStart. Logs once per policy CHANGE, never per
// call.
package llm

import (
	"fmt"
	"sync"
)

// DefaultAKVK / DefaultAKVRepositionStart / DefaultAKVRepositionEvery are
// the AKV README canonical policy defaults, mirrored from
// config.LLMAKVConfig defaults.
const (
	DefaultAKVK               = 12
	DefaultAKVRepositionStart = 4
	DefaultAKVRepositionEvery = 2
)

// AKVConfig is the llm-side mirror of [llm.akv] (internal/llm cannot import
// internal/config — cycle via tools/mcp). Zero value = disabled.
type AKVConfig struct {
	Enabled         bool
	K               int
	RepositionStart int
	RepositionEvery int
}

// normalized fills in the canonical defaults for unset policy knobs.
func (a AKVConfig) normalized() AKVConfig {
	if a.K <= 0 {
		a.K = DefaultAKVK
	}
	if a.RepositionStart < 0 {
		a.RepositionStart = DefaultAKVRepositionStart
	}
	if a.RepositionEvery <= 0 {
		a.RepositionEvery = DefaultAKVRepositionEvery
	}
	return a
}

// akvCapability is the probe verdict per (host, session).
type akvCapability int

const (
	akvUnknown akvCapability = iota
	akvCapable
	akvNotCapable
)

// akvMaxCachedSessions bounds the capability map (reported bound): an LRU
// cap of 256 (host, session) entries. Entries beyond the cap evict the
// oldest session (per-session cleanup: stale sessions fall back to the
// safe default = probe-eligible again, which re-classifies on first use;
// a not-capable verdict is a safe default since it only ever SUPPRESSES
// optional fields).
const akvMaxCachedSessions = 256

// akvOp is one payload decision: drop triggers -> dropped indices, plus
// the reposition trigger list.
type akvOp struct {
	dropMessage map[string][]int
	reposition  []int
}

// empty reports whether the op carries nothing (fields must NOT be
// constructed).
func (o akvOp) empty() bool {
	return len(o.dropMessage) == 0 && len(o.reposition) == 0
}

// akvTurnBoundaries walks the sent messages and returns the zero-based
// index of every USER message (each user message opens a sent-turn
// boundary; tool observations belong to the boundary that follows their
// turn's user message).
func akvTurnBoundaries(messages []ChatMessage) []int {
	var bounds []int
	for i, m := range messages {
		if m.Role == RoleUser {
			bounds = append(bounds, i)
		}
	}
	return bounds
}

// akvBoundaryFor maps a message index to the number of the turn boundary
// it belongs to (1-based; a message at or after boundary i and before
// boundary i+1 belongs to turn i+1; messages before the first boundary
// belong to turn 0 = pre-turn scaffolding, never dropped).
func akvBoundaryFor(boundaries []int, idx int) int {
	turn := 0
	for _, b := range boundaries {
		if b > idx {
			break
		}
		turn++
	}
	return turn
}

// akvIndexMapping builds the zero-based index mapping over the CURRENT
// request's messages array (prefix blocks are messages too — they are
// counted; recomputed every call so history growth can never stale it).
func akvIndexMapping(messages []ChatMessage) []int {
	idxs := make([]int, len(messages))
	for i := range messages {
		idxs[i] = i
	}
	return idxs
}

// akvPolicyOps selects the v1 payload operations for a request.
//
// Drops: tool-role messages whose boundary is OLDER than the last K sent
// boundaries (turn number <= totalTurns-K, turn 0 scaffolding excluded).
// Reposition: when drops occurred AND totalTurns > RepositionStart AND
// (totalTurns-RepositionStart) is a multiple of RepositionEvery, the
// reposition trigger is the LAST user boundary (the current turn's
// anchor — the position the server should treat as the new cache root).
func akvPolicyOps(messages []ChatMessage, cfg AKVConfig) akvOp {
	cfg = cfg.normalized()
	var op akvOp
	boundaries := akvTurnBoundaries(messages)
	totalTurns := len(boundaries)
	if totalTurns <= cfg.RepositionStart {
		return op
	}
	// Drop window: observations older than the last K boundaries.
	cutoff := totalTurns - cfg.K
	dropped := make(map[string][]int)
	// Index source: akvIndexMapping is the single zero-based mapping over
	// the CURRENT request's messages array (identity today; the seam exists
	// so a future reordering/prefix-offset change cannot silently desync
	// payload indices from real positions).
	idxMap := akvIndexMapping(messages)
	for pos, m := range messages {
		i := idxMap[pos]
		if m.Role != RoleTool {
			continue
		}
		turn := akvBoundaryFor(boundaries, i)
		if turn > 0 && turn <= cutoff {
			last := fmt.Sprint(boundaries[len(boundaries)-1])
			dropped[last] = append(dropped[last], i)
		}
	}
	if len(dropped) == 0 {
		return op
	}
	op.dropMessage = dropped
	steps := totalTurns - cfg.RepositionStart
	if steps%cfg.RepositionEvery == 0 {
		op.reposition = []int{boundaries[len(boundaries)-1]}
	}
	return op
}

// akvCacheKey is the (host, session) capability key. Host comes from the
// serving config's base URL; session is the request's accounting session
// id (chatOptions.sessionID — empty sessions share the host entry).
func akvCacheKey(host, session string) string {
	return host + "|" + session
}

// akvState is the client's AKV lane state. mu guards the map; the probe
// HTTP call itself runs OUTSIDE the lock (no-I/O-under-mutex rule).
type akvState struct {
	mu      sync.Mutex
	config  AKVConfig
	caps    map[string]akvCapability
	capsLRU []string // insertion order for the eviction bound
	lastLog string   // last logged policy signature (log-once-per-change)
}

// setConfig stores the resolved config (client-level setter lane).
func (a *akvState) setConfig(cfg AKVConfig) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.config = cfg.normalized()
}

// config snapshots the enabled config under the lock.
func (a *akvState) configSnapshot() AKVConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.config
}

// capability reads the cached verdict (unknown when absent).
func (a *akvState) capability(key string) akvCapability {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.caps[key]
}

// remember caches the verdict with LRU eviction at akvMaxCachedSessions.
func (a *akvState) remember(key string, cap akvCapability) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.caps == nil {
		a.caps = make(map[string]akvCapability)
	}
	if _, seen := a.caps[key]; !seen {
		a.capsLRU = append(a.capsLRU, key)
		if len(a.capsLRU) > akvMaxCachedSessions {
			evict := a.capsLRU[0]
			a.capsLRU = a.capsLRU[1:]
			delete(a.caps, evict)
		}
	}
	a.caps[key] = cap
}

// logPolicyOnce logs the payload decision ONLY when the policy signature
// (drop count + reposition presence + capability) changes.
func (c *Client) logPolicyOnce(sig string, kv ...any) {
	c.akv.mu.Lock()
	changed := c.akv.lastLog != sig
	if changed {
		c.akv.lastLog = sig
	}
	c.akv.mu.Unlock()
	if changed {
		c.logger.Info("akv: policy changed", kv...)
	}
}

// WithAKV stamps the per-call AKV config (the ChatOption surface the gate
// pins; production wiring prefers the client-level SetAKVConfig — the
// SetSessionAffinityConfig pattern — and a stamped call config WINS over
// the client default, mirroring request-scoped selection precedence).

// SetAKVConfig injects the resolved [llm.akv] config onto the client
// (client-level setter per the SetSessionAffinityConfig exemplar).
// Nil-receiver safe; zero value = disabled.
// WithAKV stamps the per-call AKV config (contract C10's option shape).
// Production wiring uses SetAKVConfig (client-level, per the
// SetSessionAffinityConfig exemplar); the option serves per-call
// overrides. The e2e gate pins this exact signature
// (context-engineering akv_test.go), hence the U1000 suppression - the
// function IS referenced, from a build-tagged gate file staticcheck's
// default analysis does not load.
//
// nolint:U1000 // contract shape pinned by the e2e gate (build-tagged)
func WithAKV(cfg AKVConfig) ChatOption {
	return func(o *chatOptions) {
		o.akvConfig = cfg
		o.akvConfigSet = true
	}
}

func (c *Client) SetAKVConfig(cfg AKVConfig) {
	if c == nil {
		return
	}
	c.ensureAKV().setConfig(cfg)
}

// ensureAKV lazily creates the AKV state (keeps NewClient untouched).
func (c *Client) ensureAKV() *akvState {
	c.akvOnce.Do(func() {
		c.akv = &akvState{caps: make(map[string]akvCapability)}
	})
	return c.akv
}

// effectiveAKVConfig resolves the call's AKV config: an explicit WithAKV
// stamp wins over the client-level setter.
func (c *Client) effectiveAKVConfig(chatOpts *chatOptions) AKVConfig {
	st := c.ensureAKV()
	if chatOpts != nil && chatOpts.akvConfigSet {
		return chatOpts.akvConfig.normalized()
	}
	return st.configSnapshot().normalized()
}

// applyAKVToPayload is the ONE attach hunk consumed by buildChatRequest
// (called at the prompt_cache_key attach site's region). It decides the
// payload operations for this request and mutates the payload map ONLY
// when: lane enabled AND capability proven AND policy produced ops.
// Messages are NEVER removed; fields are TOP-LEVEL beside "messages";
// indices are zero-based over the CURRENT request's array (recomputed).
//
// Strict-400 probe retry: when the probe attempt returns APIError(400)
// the CALLER (retry loops) invokes retryWithoutAKVFields to strip the
// fields and re-dispatch once, then the not-capable verdict is cached.
func (c *Client) applyAKVToPayload(payload map[string]any, messages []ChatMessage, chatOpts *chatOptions) {
	cfg := c.effectiveAKVConfig(chatOpts)
	if !cfg.Enabled {
		return // disabled => fields NEVER constructed (gate F19b pin)
	}
	host := akvHostOf(chatOpts.akvBaseURL)
	key := akvCacheKey(host, chatOpts.sessionID)
	st := c.ensureAKV()
	switch st.capability(key) {
	case akvNotCapable:
		return // never send again this (host, session)
	case akvUnknown:
		// PROBE: this eligible call carries ONE trivial reposition so the
		// outcome classifies. The probe rides the real turn (no separate
		// request); outcome B is retried by the caller without fields.
		payload["reposition"] = []int{0}
		c.logPolicyOnce("probe|"+key, "akv_probe", true, "host", host)
		return
	case akvCapable:
	}
	op := akvPolicyOps(messages, cfg)
	if op.empty() {
		return
	}
	payload["drop_message"] = op.dropMessage
	if len(op.reposition) > 0 {
		payload["reposition"] = op.reposition
	}
	c.logPolicyOnce(fmt.Sprintf("ops|%s|%d|%t", key, len(op.dropMessage), len(op.reposition) > 0),
		"akv_drops", len(op.dropMessage), "akv_reposition", len(op.reposition) > 0, "host", host)
}

// akvHostOf extracts the host from a base URL (endpointHost is
// package-internal; this wrapper tolerates empty input).
func akvHostOf(baseURL string) string {
	if baseURL == "" {
		return ""
	}
	return endpointHost(baseURL)
}

// markAKVCapable caches the capable verdict after a response echoed the
// AKV usage keys.
func (c *Client) markAKVCapable(chatOpts *chatOptions) {
	st := c.ensureAKV()
	st.remember(akvCacheKey(akvHostOf(chatOpts.akvBaseURL), chatOpts.sessionID), akvCapable)
}

// markAKVNotCapable caches the not-capable verdict (outcome B or C): the
// fields are NEVER sent again for this (host, session).
func (c *Client) markAKVNotCapable(chatOpts *chatOptions) {
	st := c.ensureAKV()
	st.remember(akvCacheKey(akvHostOf(chatOpts.akvBaseURL), chatOpts.sessionID), akvNotCapable)
}

// probeWasPending reports whether THIS request carried the probe marker
// (reposition on an unknown-capability cache entry).
func (c *Client) probeWasPending(chatOpts *chatOptions) bool {
	cfg := c.effectiveAKVConfig(chatOpts)
	if !cfg.Enabled {
		return false
	}
	st := c.ensureAKV()
	return st.capability(akvCacheKey(akvHostOf(chatOpts.akvBaseURL), chatOpts.sessionID)) == akvUnknown
}

// retryWithoutAKVFields strips the AKV fields from the payload for the
// strict-400 retry (the user's turn survives outcome B) and caches
// not-capable. Returns true when the payload changed (retry once).
func (c *Client) retryWithoutAKVFields(payload map[string]any, chatOpts *chatOptions) bool {
	changed := false
	if _, ok := payload["drop_message"]; ok {
		delete(payload, "drop_message")
		changed = true
	}
	if _, ok := payload["reposition"]; ok {
		delete(payload, "reposition")
		changed = true
	}
	if changed {
		c.markAKVNotCapable(chatOpts)
		c.logPolicyOnce("strict400|"+akvCacheKey(akvHostOf(chatOpts.akvBaseURL), chatOpts.sessionID),
			"akv_capability", "not_capable", "outcome", "strict_400")
	}
	return changed
}

// classifyAKVResponse inspects a successful response's usage echo:
// drop_skipped_tokens or repos_tokens present => capable (A); absent =>
// lenient-ignore (C, not capable, never again).
func (c *Client) classifyAKVResponse(resp *Response, chatOpts *chatOptions) {
	if resp == nil || !c.probeWasPending(chatOpts) {
		return
	}
	if resp.Usage.DropSkippedTokens > 0 || resp.Usage.ReposTokens > 0 {
		c.markAKVCapable(chatOpts)
		c.logPolicyOnce("capable|"+akvCacheKey(akvHostOf(chatOpts.akvBaseURL), chatOpts.sessionID),
			"akv_capability", "capable", "outcome", "echo")
		return
	}
	// Outcome C: 200 but no echo keys => lenient server, not capable.
	c.markAKVNotCapable(chatOpts)
	c.logPolicyOnce("lenient|"+akvCacheKey(akvHostOf(chatOpts.akvBaseURL), chatOpts.sessionID),
		"akv_capability", "not_capable", "outcome", "lenient_silent")
}
