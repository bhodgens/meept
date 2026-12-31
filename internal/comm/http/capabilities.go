package http

// GET /api/v1/capabilities: the daemon's own answer to "which GUI tools are
// usable right now".
//
// The Flutter tools directory used to derive per-tool availability itself
// from three ad-hoc probes in `tools_availability.dart` (the calendar 503,
// kanban's config flags + a listBoards refusal, and multiuser.enabled). Ten
// of the directory's tools had no signal at all and were painted `ready` by
// construction. This endpoint MOVES that answer to the daemon, whose probes
// are the authoritative ones (it owns the service registry, the config
// document and the sidecar bind), and the client now renders what it is told.
//
// Wire shape:
//
//	{"capabilities": [
//	  {"id": "<gui tool id>", "state": "ready|needs_config|off|unknown",
//	   "reason": "<short machine-ish string>", "checked_at": "<RFC3339>"}
//	]}
//
// The served id set is the GUI directory's own id list (kToolEntries in
// ui/flutter_ui/lib/features/home/tools_dropdown.dart). The Go side pins it
// in capabilities_test.go by PARSING that file — the same disk-parse pattern
// internal/tui/parity_test.go and theme_registry_guard_test.go use for their
// cross-language contracts — so the two sides cannot drift.
//
// HONESTY RULE: a state is served only when a real check produced it.
// Service presence (the exact nil guard the tool's handler uses to answer
// 503), [kanban] enablement + sidecar reachability, multiuser.enabled, and
// [voice.local].enabled (the local voice leg's master switch) are real
// checks. Everything else is served `unknown` with the
// capabilityUnknownReason string — never an invented `ready` or `needs_config`.
// A config document that cannot be read or parsed is `unknown` too, for the
// tools that depend on it: guessing `ready` there contradicted the users
// panel, which renders the same flag as default-off.
//
// REFRESH: the snapshot is served from a TTL cache. Once a snapshot exists a
// request never waits on a probe — an expired cache is served as last-good
// while ONE background pass refreshes it. Only the very first request (no
// snapshot yet) runs a pass inline, bounded by capabilityProbeTimeout.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	configCli "github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/services"
)

// capability states — the exact wire vocabulary the tools directory renders.
//
// `unknown` is a first-class state, not a flavour of `ready`: it means no real
// check produced an answer (the config document could not be read, the pass
// panicked, or the daemon has no probe for this tool at all). It exists so the
// surface can say "nobody knows" instead of confidently painting a broken
// daemon `ready`.
const (
	capabilityReady       = "ready"
	capabilityNeedsConfig = "needs_config"
	capabilityOff         = "off"
	capabilityUnknown     = "unknown"
)

// capabilityUnknownReason is served for every tool the daemon has no probe
// for, alongside the `unknown` state. The GUI renders both, so the surface
// says "nobody checked" instead of implying the feature works.
const capabilityUnknownReason = "unknown: no capability probe"

// capabilityCacheTTL is how long one probe pass may be reused. A GUI that
// opens the tools surface (or a handful of panels that ask at once) bursts
// requests; one pass per TTL keeps every check off the request path. Five
// seconds is short enough that the GUI's 15s poll cadence sees a config change
// by its next-but-one tick (the first request after expiry serves last-good and
// triggers the refresh; the next one reads it), and long enough that a burst is
// one pass. See capabilitiesCached for the caching contract.
const capabilityCacheTTL = 5 * time.Second

// capabilityDialTimeout bounds the one network check (kanban sidecar
// reachability) so a probe pass can never wedge the handler.
const capabilityDialTimeout = 400 * time.Millisecond

// capabilityProbeTimeout bounds a whole pass. The pass is detached from the
// triggering request (context.WithoutCancel) so a client that hangs up
// mid-probe cannot abort it half-way and cache a half-observed snapshot; this
// deadline is the only thing that stops it.
const capabilityProbeTimeout = 3 * time.Second

// capabilityToolIDs is the served id set, in tools-directory order. This is
// the Go half of the cross-language contract; capabilities_test.go parses
// kToolEntries out of the Flutter directory and fails when the two differ
// (add a tool to the GUI directory and this test names the missing id).
var capabilityToolIDs = []string{
	"memory",
	"search",
	"reflection",
	"prompts",
	"calendar",
	"skills",
	"metrics",
	"voice",
	"users",
	"kanban",
}

// capability is one row of the wire snapshot. checked_at is the time the
// probe pass that produced the row ran — not the request time — so a cached
// answer is still honest about its age (bounded by capabilityCacheTTL).
type capability struct {
	ID        string    `json:"id"`
	State     string    `json:"state"`
	Reason    string    `json:"reason"`
	CheckedAt time.Time `json:"checked_at"`
}

// capabilityResult is one probe's answer.
type capabilityResult struct {
	State  string
	Reason string
}

// capabilityProber performs ONE pass of per-tool checks, keyed by tool id.
// It is an interface only so handler tests can count passes (the TTL cache
// and single-flight pins) without dialling anything.
type capabilityProber interface {
	probe(ctx context.Context) map[string]capabilityResult
}

// serverProber derives availability from the daemon's live state. Every
// check here is one the daemon can actually perform:
//
//   - service presence: the same `services.X == nil` guard each tool's
//     handler uses before answering 503 (memory, search, reflection, prompts,
//     skills, calendar; metrics uses the server's metrics service).
//   - kanban: [kanban].enabled / sidecar_enabled read off the live
//     meept.json5 document, plus a bounded TCP dial of [kanban].sidecar_bind
//     when both are on.
//   - users: multiuser.enabled read off the same document (default FALSE,
//     exactly the flag the users panel reports).
//   - voice: [voice.local].enabled read off the same document (the local
//     voice leg's opt-in master switch, default false; the voice page's
//     voice.local.* RPC refuses opens with "voice: local leg is disabled"
//     when it is off).
type serverProber struct {
	services   *services.ServiceRegistry
	metrics    MetricsService
	readConfig func() (string, error)
	dialTCP    func(ctx context.Context, addr string) error
}

func newServerProber(s *Server) *serverProber {
	return &serverProber{
		services: s.services,
		metrics:  s.metricsService,
		readConfig: func() (string, error) {
			text, _, err := configCli.ReadMainConfig()
			return text, err
		},
		dialTCP: capabilityDialTCP,
	}
}

func (p *serverProber) probe(ctx context.Context) map[string]capabilityResult {
	out := make(map[string]capabilityResult, len(capabilityToolIDs))
	reg := p.services

	set := func(id, service string, present bool) {
		if present {
			out[id] = capabilityResult{State: capabilityReady, Reason: service + " service available"}
			return
		}
		out[id] = capabilityResult{State: capabilityNeedsConfig, Reason: service + " service not available"}
	}
	set("memory", "memory", reg != nil && reg.Memory != nil)
	set("search", "search", reg != nil && reg.Search != nil)
	set("reflection", "reflection", reg != nil && reg.Reflection != nil)
	set("prompts", "prompts", reg != nil && reg.Prompt != nil)
	set("skills", "skills", reg != nil && reg.Skills != nil)
	set("calendar", "calendar", reg != nil && reg.Calendar != nil)
	set("metrics", "metrics", p.metrics != nil)

	p.probeConfig(ctx, out)
	return out
}

// capabilityConfigDoc is the slice of meept.json5 the capability probes read.
// Pointer booleans distinguish "absent" from an explicit false because kanban
// is default-ON opt-out.
type capabilityConfigDoc struct {
	MultiUser struct {
		Enabled bool `json:"enabled"`
	} `json:"multiuser"`
	Kanban struct {
		Enabled        *bool  `json:"enabled"`
		SidecarEnabled *bool  `json:"sidecar_enabled"`
		SidecarBind    string `json:"sidecar_bind"`
	} `json:"kanban"`
	Voice struct {
		Local struct {
			Enabled bool `json:"enabled"`
		} `json:"local"`
	} `json:"voice"`
}

// probeConfig fills the users, kanban and voice rows from the live config
// document and, for kanban, the sidecar's reachability.
func (p *serverProber) probeConfig(ctx context.Context, out map[string]capabilityResult) {
	text, err := p.readConfig()
	if err != nil {
		// Genuinely unknown: the document could not be read, so neither
		// config-derived tool has a signal. Say so instead of guessing.
		p.markConfigUnknown(out, err.Error())
		return
	}

	doc := capabilityConfigDoc{}
	if text != "" {
		// Expand env vars first (LoadJSON5 does), so a flag written as
		// ${VAR} reads the same here as it does at boot.
		expanded, expandErr := configCli.ExpandEnvVars(text)
		if expandErr != nil {
			p.markConfigUnknown(out, expandErr.Error())
			return
		}
		if parseErr := configCli.LoadJSON5Bytes([]byte(expanded), &doc); parseErr != nil {
			p.markConfigUnknown(out, parseErr.Error())
			return
		}
	}

	if doc.MultiUser.Enabled {
		out["users"] = capabilityResult{State: capabilityReady, Reason: "multiuser.enabled = true"}
	} else {
		out["users"] = capabilityResult{State: capabilityOff, Reason: "multiuser.enabled = false"}
	}

	if doc.Voice.Local.Enabled {
		out["voice"] = capabilityResult{State: capabilityReady, Reason: "voice.local.enabled = true"}
	} else {
		out["voice"] = capabilityResult{State: capabilityNeedsConfig, Reason: "voice.local.enabled = false"}
	}

	enabled := doc.Kanban.Enabled == nil || *doc.Kanban.Enabled
	sidecar := doc.Kanban.SidecarEnabled == nil || *doc.Kanban.SidecarEnabled
	switch {
	case !enabled:
		out["kanban"] = capabilityResult{
			State:  capabilityNeedsConfig,
			Reason: "kanban is switched off (kanban.enabled = false)",
		}
		return
	case !sidecar:
		out["kanban"] = capabilityResult{
			State:  capabilityNeedsConfig,
			Reason: "kanban sidecar is switched off (kanban.sidecar_enabled = false)",
		}
		return
	}

	bind := doc.Kanban.SidecarBind
	if bind == "" {
		// The default lives in one place; never re-type the literal here.
		bind = configCli.DefaultConfig().Kanban.SidecarBind
	}
	if err := p.dialTCP(ctx, capabilityDialAddr(bind)); err != nil {
		out["kanban"] = capabilityResult{
			State:  capabilityNeedsConfig,
			Reason: "kanban sidecar not reachable: " + err.Error(),
		}
		return
	}
	out["kanban"] = capabilityResult{State: capabilityReady, Reason: "kanban sidecar reachable"}
}

// markConfigUnknown answers the config-derived tools with an explicit
// `unknown` state plus the reason that carried it, never a guess.
//
// This used to answer `ready` with an "unknown:" reason, which the GUI paints
// as a confident ready row: a daemon with an unreadable meept.json5 looked
// healthy while the users panel rendered the same (default-off) flag as off.
// `unknown` is now a wire state, so the surface can say nobody knows.
func (p *serverProber) markConfigUnknown(out map[string]capabilityResult, detail string) {
	reason := "unknown: main config unreadable"
	if detail != "" {
		reason += ": " + detail
	}
	unknown := capabilityResult{State: capabilityUnknown, Reason: reason}
	out["users"] = unknown
	out["kanban"] = unknown
	out["voice"] = unknown
}

// capabilityDialTCP is the sidecar reachability check: a TCP connect bounded
// by capabilityDialTimeout. Any error (refused, timeout) is "not reachable";
// the reason carries the transport error for the operator.
func capabilityDialTCP(ctx context.Context, addr string) error {
	d := net.Dialer{Timeout: capabilityDialTimeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	return conn.Close()
}

// capabilityDialAddr maps a listen address to a dial address. A wildcard bind
// (empty host, 0.0.0.0, ::) is reachable on loopback, which is where the
// daemon-spawned sidecar listens by default.
func capabilityDialAddr(bind string) string {
	host, port, err := net.SplitHostPort(bind)
	if err != nil {
		return bind
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

// capabilitiesSnapshot runs ONE probe pass and joins it against the served id
// set: every id gets a row; an id the prober did not answer is `unknown` with
// capabilityUnknownReason (no probe exists, so no state was observed). The
// result is ordered like capabilityToolIDs, and every row carries the pass's
// own timestamp — not the request's, so a cached or last-good answer still
// says how old it is.
func (s *Server) capabilitiesSnapshot(ctx context.Context) []capability {
	results := s.capabilityProber().probe(ctx)
	now := time.Now().UTC()
	out := make([]capability, 0, len(capabilityToolIDs))
	for _, id := range capabilityToolIDs {
		r, ok := results[id]
		if !ok || r.State == "" {
			r = capabilityResult{State: capabilityUnknown, Reason: capabilityUnknownReason}
		}
		out = append(out, capability{
			ID:        id,
			State:     r.State,
			Reason:    r.Reason,
			CheckedAt: now,
		})
	}
	return out
}

// capabilityUnknownSnapshot builds the "nobody could check" answer: every
// served id `unknown` with reason. Served when a pass died (panic) or a
// waiting request lost its leader — never an empty list, which a client would
// read as "this daemon has no tools".
func (s *Server) capabilityUnknownSnapshot(reason string) []capability {
	now := time.Now().UTC()
	out := make([]capability, 0, len(capabilityToolIDs))
	for _, id := range capabilityToolIDs {
		out = append(out, capability{
			ID:        id,
			State:     capabilityUnknown,
			Reason:    reason,
			CheckedAt: now,
		})
	}
	return out
}

// safeCapabilitySnapshot runs one pass and turns a probe panic into an
// explicit unknown snapshot.
//
// Without this, a panicking probe kills the goroutine that holds the
// single-flight gate: capInflight is never cleared and never closed, so every
// later request blocks on the wait channel forever and the tools surface is
// dead until the daemon restarts. A probe is third-party-ish code (config
// parsing, a dial) — it must not be able to wedge the endpoint.
func (s *Server) safeCapabilitySnapshot(ctx context.Context) (caps []capability) {
	defer func() {
		if r := recover(); r != nil {
			caps = s.capabilityUnknownSnapshot(
				fmt.Sprintf("unknown: capability probe panicked: %v", r))
		}
	}()
	return s.capabilitiesSnapshot(ctx)
}

// capabilityProber returns the prober for this server: the test seam when
// one is installed, the production prober otherwise.
func (s *Server) capabilityProber() capabilityProber {
	s.capMu.Lock()
	p := s.capProber
	s.capMu.Unlock()
	if p != nil {
		return p
	}
	return newServerProber(s)
}

// capabilitiesCached returns the snapshot to serve for THIS request.
//
// Contract, in order:
//
//   - fresh (inside the TTL): serve the cached rows as-is. Their checked_at
//     keeps the pass's own timestamp, so a cached answer is visibly older
//     than the request instead of pretending to be current.
//   - stale (cache exists, TTL expired): serve the last good rows IMMEDIATELY
//     and refresh in the background. A probe that hangs or is slow therefore
//     costs a stale answer, never a slow response.
//   - no snapshot at all (the first request after boot): run the pass on this
//     request, bounded by capabilityProbeTimeout — the documented bound for
//     that one caller. Concurrent requests wait for it via single-flight.
//
// A burst of GUI opens therefore costs ONE pass, and no request after the
// first ever waits on a probe.
func (s *Server) capabilitiesCached(ctx context.Context) []capability {
	s.capMu.Lock()
	if s.capCache != nil {
		out := s.capCache
		fresh := time.Now().Before(s.capCacheExpires)
		s.capMu.Unlock()
		if !fresh {
			s.refreshCapabilitiesInBackground()
		}
		return out
	}
	wait, leader := s.beginCapabilityPassLocked()
	s.capMu.Unlock()

	if leader {
		return s.runCapabilityPass(ctx)
	}

	// Another request owns the first pass. Wait for its answer (it is bounded
	// by capabilityProbeTimeout and always publishes), but do not outlive a
	// client that hung up.
	select {
	case <-wait:
	case <-ctx.Done():
	}
	s.capMu.Lock()
	out := s.capCache
	s.capMu.Unlock()
	if out == nil {
		return s.capabilityUnknownSnapshot("unknown: capability probe in flight")
	}
	return out
}

// beginCapabilityPassLocked claims the single-flight gate for one pass and
// reports whether this caller is the leader. Callers must hold capMu.
func (s *Server) beginCapabilityPassLocked() (chan struct{}, bool) {
	if s.capInflight != nil {
		return s.capInflight, false
	}
	wait := make(chan struct{})
	s.capInflight = wait
	return wait, true
}

// refreshCapabilitiesInBackground starts ONE pass without making the caller
// wait for it. A pass already in flight makes this a no-op, so a burst of
// stale reads still costs one pass.
func (s *Server) refreshCapabilitiesInBackground() {
	s.capMu.Lock()
	_, leader := s.beginCapabilityPassLocked()
	s.capMu.Unlock()
	if !leader {
		return
	}
	// The pass owns its lifetime: the triggering request may finish first.
	go s.runCapabilityPass(context.Background())
}

// runCapabilityPass runs one probe pass, publishes it with the TTL window, and
// releases the single-flight gate. It ALWAYS publishes — a panic becomes an
// explicit unknown snapshot — so the gate is never left closed and no waiter
// blocks on a dead pass.
func (s *Server) runCapabilityPass(ctx context.Context) []capability {
	// The pass owns its lifetime: a caller that disconnects mid-probe must
	// not cancel the checks every waiting request depends on.
	probeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), capabilityProbeTimeout)
	caps := s.safeCapabilitySnapshot(probeCtx)
	cancel()

	s.capMu.Lock()
	s.capCache = caps
	s.capCacheExpires = time.Now().Add(s.capabilityTTLForLocked())
	if s.capInflight != nil {
		close(s.capInflight)
		s.capInflight = nil
	}
	s.capMu.Unlock()
	return caps
}

// capabilityTTLForLocked returns the cache freshness window for callers
// already holding capMu (the test override wins over the constant).
func (s *Server) capabilityTTLForLocked() time.Duration {
	if s.capTestTTL > 0 {
		return s.capTestTTL
	}
	return capabilityCacheTTL
}

// handleCapabilities handles GET /api/v1/capabilities.
//
// Response shape: {"capabilities":[{id,state,reason,checked_at}]}, one row
// per GUI directory tool id in directory order. `state` is one of
// ready|needs_config|off|unknown and `reason` is a short machine-ish string
// (the config flag name, the handler's own 503 text, the sidecar transport
// error, or an `unknown: ...` explanation). `unknown` means no real check
// produced an answer — an unreadable config, a probe panic, or no probe at
// all — and is never a softer `ready`.
//
// CACHING: one pass per capabilityCacheTTL (5s), single-flight, refreshed off
// the request path once a snapshot exists (see capabilitiesCached). `checked_at`
// is the time the pass ran, so a last-good answer is visibly stale rather than
// silently current.
func (s *Server) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	caps := s.capabilitiesCached(r.Context())
	s.writeJSON(w, http.StatusOK, map[string]any{"capabilities": caps})
}
