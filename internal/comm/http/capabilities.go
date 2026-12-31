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
//	  {"id": "<gui tool id>", "state": "ready|needs_config|off",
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
// 503), [kanban] enablement + sidecar reachability, and multiuser.enabled are
// real checks. Everything else is served `ready` with the
// capabilityUnknownReason string — never an invented `needs_config`.

import (
	"context"
	"net"
	"net/http"
	"time"

	configCli "github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/services"
)

// capability states — the exact wire vocabulary the tools directory renders.
const (
	capabilityReady       = "ready"
	capabilityNeedsConfig = "needs_config"
	capabilityOff         = "off"
)

// capabilityUnknownReason is served for every tool the daemon has no probe
// for. The GUI renders the state (`ready`) and shows this reason verbatim, so
// the surface says "nobody checked" instead of implying the feature works.
const capabilityUnknownReason = "unknown: no capability probe"

// capabilityCacheTTL is how long one probe pass may be reused. A GUI that
// opens the tools surface (or a handful of panels that ask at once) bursts
// requests; one pass per TTL keeps every check off the request path. Five
// seconds is short enough that the GUI's 15s poll cadence always sees a
// config change by its next-but-one tick, and long enough that a burst is
// one pass. See handleCapabilities for the caching contract.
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
//
// It knows NOTHING about voice (the voice page talks to a local sidecar
// socket, not a daemon service); the registry fills that id with the unknown
// reason instead of inventing a state.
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
}

// probeConfig fills the users and kanban rows from the live config document
// and, for kanban, the sidecar's reachability.
func (p *serverProber) probeConfig(ctx context.Context, out map[string]capabilityResult) {
	text, err := p.readConfig()
	if err != nil {
		// Genuinely unknown: the document could not be read, so neither
		// config-derived tool has a signal. Say so instead of guessing.
		p.markConfigUnknown(out)
		return
	}

	doc := capabilityConfigDoc{}
	if text != "" {
		// Expand env vars first (LoadJSON5 does), so a flag written as
		// ${VAR} reads the same here as it does at boot.
		expanded, expandErr := configCli.ExpandEnvVars(text)
		if expandErr != nil {
			p.markConfigUnknown(out)
			return
		}
		if parseErr := configCli.LoadJSON5Bytes([]byte(expanded), &doc); parseErr != nil {
			p.markConfigUnknown(out)
			return
		}
	}

	if doc.MultiUser.Enabled {
		out["users"] = capabilityResult{State: capabilityReady, Reason: "multiuser.enabled = true"}
	} else {
		out["users"] = capabilityResult{State: capabilityOff, Reason: "multiuser.enabled = false"}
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

// markConfigUnknown keeps both config-derived tools `ready` with a reason
// that says nobody could check — never an invented state.
func (p *serverProber) markConfigUnknown(out map[string]capabilityResult) {
	unknown := capabilityResult{State: capabilityReady, Reason: "unknown: main config unreadable"}
	out["users"] = unknown
	out["kanban"] = unknown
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
// set: every id gets a row; an id the prober did not answer is `ready` with
// capabilityUnknownReason. The result is ordered like capabilityToolIDs.
func (s *Server) capabilitiesSnapshot(ctx context.Context) []capability {
	results := s.capabilityProber().probe(ctx)
	now := time.Now().UTC()
	out := make([]capability, 0, len(capabilityToolIDs))
	for _, id := range capabilityToolIDs {
		r, ok := results[id]
		if !ok || r.State == "" {
			r = capabilityResult{State: capabilityReady, Reason: capabilityUnknownReason}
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

// capabilitiesCached returns the cached snapshot or runs exactly one pass.
//
// Single-flight: the first caller after expiry becomes the leader and runs
// the probes; concurrent callers that arrive while a pass is in flight wait
// for it to finish and then re-check the cache. A burst of GUI opens
// therefore costs ONE pass, never one per request.
func (s *Server) capabilitiesCached(ctx context.Context) []capability {
	for {
		s.capMu.Lock()
		if s.capCache != nil && time.Now().Before(s.capCacheExpires) {
			cached := s.capCache
			s.capMu.Unlock()
			return cached
		}
		if wait := s.capInflight; wait != nil {
			s.capMu.Unlock()
			<-wait
			continue
		}
		wait := make(chan struct{})
		s.capInflight = wait
		s.capMu.Unlock()

		// The pass owns its lifetime: a caller that disconnects mid-probe
		// must not cancel the checks every waiting request depends on.
		probeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), capabilityProbeTimeout)
		caps := s.capabilitiesSnapshot(probeCtx)
		cancel()

		s.capMu.Lock()
		s.capCache = caps
		s.capCacheExpires = time.Now().Add(s.capabilityTTLForLocked())
		s.capInflight = nil
		close(wait)
		s.capMu.Unlock()
		return caps
	}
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
// ready|needs_config|off and `reason` is a short machine-ish string (the
// config flag name, the handler's own 503 text, the sidecar transport error,
// or capabilityUnknownReason when no probe exists).
//
// CACHING: the snapshot is cached for capabilityCacheTTL (5s) and refreshed
// by ONE probe pass at a time (single-flight in capabilitiesCached), so a
// burst of GUI opens costs one pass and a 15s poll costs one pass per tick.
// The pass is deliberately cheap — in-memory service presence, one local
// config read, and one TCP dial bounded by capabilityDialTimeout.
func (s *Server) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	caps := s.capabilitiesCached(r.Context())
	s.writeJSON(w, http.StatusOK, map[string]any{"capabilities": caps})
}
