// Package http provides the unified HTTP server for the Meept daemon (REST API, WebSocket, MCP).
package http

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/auditlog"
	"github.com/bhodgens/meept/internal/auth"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/mcp"
	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/internal/sanitize"
	"github.com/bhodgens/meept/internal/services"
	sessionpkg "github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/strictjson"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/tools/builtin"
	"github.com/bhodgens/meept/pkg/constants"
	"github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/models"

	"golang.org/x/net/websocket"
)

const maxRequestBodySize = 1 << 20 // 1 MB

var defaultWSOrigins = []string{"localhost", "127.0.0.1", "::1"}

// bannedPublicAPIKeys are legacy hardcoded keys from early releases. They
// appear in public documentation and old client binaries, so they must never
// authenticate. NewServer refuses to start when one is configured.
var bannedPublicAPIKeys = []string{
	"meept_dev_default_key_CHANGE_ME",
	"d@ng3r_NOT_A_Secure_key_REGENERATE_M3",
}

// ServerConfig holds configuration for the HTTP server.
// TLS is always enabled; there is no option to disable HTTPS.
type ServerConfig struct {
	Addr                    string                // Listen address (default: 127.0.0.1:8081)
	ReadTimeout             time.Duration         // Read timeout
	WriteTimeout            time.Duration         // Write timeout
	MaxHeaderBytes          int                   // Max header size
	EnableCORS              bool                  // Enable CORS headers
	APIKeys                 []string              // Valid API keys for authentication
	RequireAuth             bool                  // Require API key authentication (default: true)
	TLSCertFile             string                // TLS certificate file path
	TLSKeyFile              string                // TLS key file path
	RESTEnabled             bool                  // Enable REST API at /api/v1/* (default: true)
	WebSocketAllowedOrigins []string              // Allowed origins for WebSocket (default: localhost, 127.0.0.1, ::1)
	SecurityHeaders         SecurityHeadersConfig // HSTS, CSP, X-Frame-Options, etc.
	TLSMinVersion           uint16                // Floor: tls.VersionTLS13 (BuildTLSConfig raises any lower value)
	TLSClientAuth           tls.ClientAuthType    // Default: tls.NoClientCert
	FingerprintFile         string                // Path to write cert fingerprint for client discovery
	RateLimitPerMinute      int                   // Per-identity request rate limit; 0 = default 1200 req/min, negative DISABLES the limiter
	RateLimitBurst          int                   // Per-identity burst size; 0 = default 200
	TrustXForwardedFor      bool                  // When true, key the IP rate limiter on X-Forwarded-For/X-Real-IP (only behind a trusted proxy); default false keys on RemoteAddr. Loopback callers are exempt from the limiter either way.
	AuthStore               AuthStore             // Multi-user auth store; nil = legacy single-key mode
}

// DefaultServerConfig returns sensible defaults for the unified HTTP server.
// TLS is always enabled; a self-signed cert is auto-generated if needed.
func DefaultServerConfig() ServerConfig {
	homeDir, _ := os.UserHomeDir()
	defaultCertFile := filepath.Join(homeDir, ".meept", "tls", "cert.pem")
	defaultKeyFile := filepath.Join(homeDir, ".meept", "tls", "key.pem")

	return ServerConfig{
		Addr:            "127.0.0.1:8081", // Bind localhost only (security fix)
		ReadTimeout:     30 * time.Second,
		WriteTimeout:    30 * time.Second,
		MaxHeaderBytes:  1 << 20, // 1 MB
		EnableCORS:      true,    // Enable CORS for local HTTP clients
		RequireAuth:     true,    // Enabled by default for security
		APIKeys:         []string{},
		TLSCertFile:     defaultCertFile,
		TLSKeyFile:      defaultKeyFile,
		RESTEnabled:     true, // REST API enabled by default
		SecurityHeaders: DefaultSecurityHeaders(),
		// TLS 1.3 floor (issue #230): the daemon maps config values in
		// daemon.go ("tls1.3" vs default), but any value below 1.3 is
		// floored again in BuildTLSConfig; see tls_floor_pin_test.go.
		TLSMinVersion:   tls.VersionTLS13,
		TLSClientAuth:   tls.NoClientCert,
		FingerprintFile: filepath.Join(homeDir, ".meept", "tls", "fingerprint.txt"),
	}
}

// DaemonController provides daemon lifecycle control.
type DaemonController interface {
	IsRunning() bool
	PID() int
	Uptime() time.Duration
	Restart(ctx context.Context) error
}

// MetricsService provides metrics access.
type MetricsService interface {
	GetLiveMetrics() (*metrics.LiveMetricsSnapshot, error)
	GetHistoricalMetrics(ctx context.Context, from, to time.Time, resolution string) ([]metrics.MetricPoint, error)
	SubscribeMetrics() (<-chan *metrics.LiveMetricsSnapshot, func())
}

// Server is the unified HTTP API server for the Meept daemon.
type Server struct {
	mu sync.RWMutex

	config         ServerConfig
	configService  *ConfigService
	daemonCtrl     DaemonController
	metricsService MetricsService
	services       *services.ServiceRegistry
	logger         *slog.Logger
	server         *http.Server
	listener       net.Listener
	running        bool
	// FirewallStatsGetter is an optional callback that returns firewall stats.
	FirewallStatsGetter func() map[string]any

	// RateLimitSummaryGetter is an optional callback that returns rate limit summary.
	RateLimitSummaryGetter func(ctx context.Context, recentLimit int) (map[string]any, error)

	// BudgetStatusGetter is an optional callback that returns budget stats.
	// Used by the status handler to report actual token and cost usage.
	// Legacy shape: preferred is BudgetStatusSnapshotGetter below; when only
	// this tuple is wired the status handler bridges it through
	// llm.LegacyTupleBudgetSnapshot (budget-status-consistency tree, leaf 02).
	BudgetStatusGetter func() (hourlyUsed int, hourlyRemaining int, dailyUsed int, dailyRemaining int, rpmCurrent int, rpmLimit int, dailyCostUsed float64, dailyCostLimit float64, hourlyCostUsed float64, hourlyCostLimit float64, perTaskCost float64, perSessionCost float64, perTaskBudget int, perSessionBudget int)

	// BudgetStatusSnapshotGetter is the preferred budget callback: it
	// returns a flat pass-through snapshot of the authoritative
	// Budget.GetStatus() (budget-status-consistency tree, leaf 02 — mirrors
	// rpc.Server's leaf-01 shape), so the status handler never recomputes
	// the within-budget booleans from raw counters.
	BudgetStatusSnapshotGetter func() llm.BudgetStatusSnapshot

	// TokenLimitGetter is an optional callback returning the configured
	// hourly and daily TOKEN limits (0 = disabled/unlimited). The legacy
	// tuple bridge mirrors rpc.Server: when only BudgetStatusGetter is
	// wired, the bridge consults this getter so a limited budget's
	// within-budget booleans match the RPC surface instead of treating the
	// configured limit as disabled.
	TokenLimitGetter func() (hourlyLimit int, dailyLimit int)

	// CompressionStatsGetter is an optional callback that returns compression
	// pipeline statistics. Used by the compression stats handler.
	CompressionStatsGetter func() map[string]any

	// AgentStateGetter is an optional callback that returns a state snapshot
	// for a given session ID. Used by the agent state endpoint.
	AgentStateGetter func(sessionID string) (agent.AgentStateSnapshot, error)

	// HierarchicalBudgetGetter returns hierarchical budget status for a given
	// session. Used by the budget status endpoint.
	HierarchicalBudgetGetter func(sessionID string) (*agent.BudgetStatus, error)

	// ClusterMetricsGetter is an optional callback that returns a snapshot
	// of gossip-engine observability counters (Task 4.8). Renders nil/empty
	// when cluster is disabled or metrics aren't wired.
	ClusterMetricsGetter func() map[string]any

	wsHub *WebSocketHub

	// wsSubscribers holds bus subscribers created in WithWebSocket so they can be
	// unsubscribed during Shutdown. Without this, goroutines forwarding bus events
	// to WebSocket clients leak permanently (Bug C6).
	wsSubscribers []*bus.Subscriber
	wsSubMu       sync.Mutex
	wsBus         *bus.MessageBus // stored for unsubscribe during Shutdown

	// progressRateLimiter prevents spamming WebSocket clients with rapid progress updates.
	progressRateLimiter *progressRateLimiter

	// Capabilities snapshot cache (GET /api/v1/capabilities, capabilities.go).
	//
	// capMu guards ONLY this block: the cached snapshot, its expiry, the
	// single-flight channel a concurrent request waits on, and the test seams
	// (capProber, capTestTTL). It is deliberately separate from mu (listener /
	// running state) so a probe pass never blocks server lifecycle reads.
	capMu           sync.Mutex
	capCache        []capability
	capCacheExpires time.Time
	capInflight     chan struct{}
	// capProber overrides the production prober in tests (counting passes /
	// scripting states); nil means newServerProber.
	capProber capabilityProber
	// capTestTTL overrides capabilityCacheTTL in tests (0 = the constant).
	capTestTTL time.Duration

	// Agent API handler (optional, set via WithAgentHandlers).
	// Replaces the former botWebhookHandler; the webhook trigger endpoint
	// now lives under /api/v1/agents/{id}/trigger (spec line 506).
	// Uses an interface to avoid an import cycle (employee -> bot -> comm/http).
	agentAPIHandler RouteRegistrar

	// MCP over HTTP+SSE support
	mcpServices *services.ServiceRegistry
	mcpSessions sync.Map // map[string]*MCPSession
	mcpPath     string
	wsPath      string

	// rpcCall dispatches RPC-style method calls to the RPC handler registry.
	// When set, the POST /api/v1/bus/call route is registered and forwards
	// {"method": "...", "params": {...}} requests through this callback.
	rpcCall func(ctx context.Context, method string, params json.RawMessage) (any, error)

	// modelsReload re-applies a freshly written models.json5 to the live
	// daemon's LLM consumers (issue #598 models.json5 hot reload). Wired by
	// the daemon through WithModelsReload; nil in standalone/test servers =
	// no-op (write succeeds, reload skipped).
	modelsReload func(ctx context.Context) error

	// slackInteractions serves POST /api/v1/slack/interactions (hitl
	// notifications leaf 01). Registered only when the daemon wires it
	// (slack channel enabled); exempt from bearer auth (Slack cannot send
	// an API key - the v0 request signature is the credential, enforced
	// inside the handler).
	slackInteractions http.Handler
	// Notification handler (optional)
	// voiceRoutes serves the two Telnyx endpoints (POST /api/v1/voice/
	// webhook, GET media websocket; voice-sidecar leaf 10) plus the SMS
	// messaging webhook (contact-channels leaf 12). Registered only when
	// the daemon wires it via WithVoiceRoutes (voice.enabled + a telnyx
	// public key); exempt from bearer auth (Telnyx cannot send a meept
	// API key - the mandatory Ed25519 signatures are the credential,
	// enforced inside the handlers; key-unset fail-closes to 503).
	voiceRoutes     *VoiceRoutes
	messagingRoutes *MessagingRoutes
	notifHandler    *NotificationHandler
	// PTY session handler (optional, set via WithPTY)
	ptyHandler *PTYHandler
	// Instructions handler (optional, set via WithInstructions)
	instructionsHandler *InstructionsHandler
	// Eval handler (optional, set via WithEval)
	evalHandler *EvalHandler
	// webhookRoute mounts the bot webhook trigger (routing-funnel C6).
	// Nil means the route is not registered.
	webhookRoute func(mux *http.ServeMux)
	// intakeWebhookRoute mounts POST /api/v1/intake/events (HI-6,
	// leaf 15): the intake webhook source bridge from daemon wiring.
	// Nil means the route is not registered.
	intakeWebhookRoute func(mux *http.ServeMux)
	// dispatchSubmitter handles cross-daemon task dispatch (optional).
	// When nil, dispatch endpoints return 503.
	dispatchSubmitter DispatchSubmitter

	// chatSubmitter serves POST /api/v1/chat/submit (async-turn migration
	// leaf 04). It wraps the SAME shared validation+publish+ack function
	// the chat.submit RPC handler uses, so the two surfaces cannot drift.
	// When nil the route returns 503.
	chatSubmitter ChatSubmitter

	// Change review API (optional, set via WithChangesAPI): exposes the
	// pending changes registry and change journal under /api/v1/* for
	// human review (TUI modal, Flutter panel). Nil registry means the
	// routes answer 503.
	changesRegistry *builtin.PendingChangesRegistry
	changesResolve  *builtin.ResolveTool
	changesJournal  *builtin.Journal

	// metricsUsage optionally supplies the model/agent usage extension for
	// GET /api/v1/metrics/live (set via WithMetricsUsageProvider). When nil
	// the handler falls back to the MetricsService and then to a read-only
	// <meept home>/metrics.db handle.
	metricsUsage ModelAgentUsageProvider
	usageDBMu    sync.Mutex
	usageDB      *metrics.ReadOnlyStore

	// reviewVerdicts supplies the review-verdict aggregates for
	// GET /api/v1/metrics/reviews (set via WithReviewVerdictProvider,
	// model-rating-metrics-plan C5). When nil the endpoint degrades to 200
	// with empty rows.
	reviewVerdicts ReviewVerdictProvider

	// toolSchemas supplies content-addressed tool-schema blobs for
	// GET /api/v1/metrics/toolsets/{hash} (set via WithToolSchemaProvider,
	// session-fidelity C-C3). When nil the provider falls back to
	// MetricsService, then the read-only metrics.db handle; unknown hashes
	// answer 404.
	toolSchemas ToolSchemaProvider

	// pairing is the optional first-run pairing handshake (WithPairing).
	// When nil the /api/v1/pair/* routes do not exist and the middleware
	// chain is byte-identical to the pre-pairing behavior.
	pairing *PairingService

	// kanbanPairing is the optional browser-facing kanban pairing
	// exchange (WithKanbanPairing), armed only when the kanban
	// subsystem's pairing store exists. When nil the
	// POST /kanban/pair/exchange route does not exist and the chain is
	// byte-identical (root AGENTS.md: "Two wiring debts stay open" —
	// now closed).
	kanbanPairing *kanbanPairingHandler

	// setupAudit is the setup-plane audit sink (WithSetupAudit, design C5).
	// Nil means setup mutations emit no audit record (tests / unwired).
	setupAudit func(ctx context.Context, rec auditlog.Record)

	// setupPairingSvc holds the lazy local-plane device-pairing state
	// (outstanding single-use code, per-peer exchange rate limiter, device
	// created_at records). Built on first use by setupPairing().
	setupPairingSvc  *setupPairingService
	setupPairingOnce sync.Once
}

// AgentInfo describes an agent for listing.
type AgentInfo struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Enabled       bool   `json:"enabled"`
	Role          string `json:"role"`
	CanDelegate   bool   `json:"can_delegate"`
	ReviewsDomain string `json:"reviews_domain,omitempty"`
}

// Agent describes a full agent configuration.
type Agent struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Prompt      string         `json:"prompt"`
	Frontmatter map[string]any `json:"frontmatter,omitempty"`
	Enabled     bool           `json:"enabled"`
}

// NewServer creates a new HTTP API server.
func NewServer(cfg ServerConfig, configSvc *ConfigService, daemonCtrl DaemonController, metricsSvc MetricsService, svcRegistry *services.ServiceRegistry, logger *slog.Logger, opts ...ServerOption) *Server {
	if cfg.Addr == "" {
		cfg.Addr = "127.0.0.1:8081"
	}
	if logger == nil {
		logger = slog.Default()
	}

	if cfg.RequireAuth && len(cfg.APIKeys) == 0 {
		// Use the per-installation dev key. DevAPIKey() reads (or creates)
		// ~/.meept/dev_key, so the server and CLI client resolve to the
		// SAME unique key on this machine for local development.
		cfg.APIKeys = []string{constants.DevAPIKey()}
		logger.Warn("using development API key",
			"hint", "replace with a generated key via `meept token generate --save` for production",
			"default_key_visible", false) // key is never logged
	}

	// SECURITY: refuse to accept any known-public legacy default key.
	// These values shipped in old releases and are printed in public docs;
	// accepting them would let anyone on the network authenticate.
	for i, k := range cfg.APIKeys {
		for _, banned := range bannedPublicAPIKeys {
			if subtle.ConstantTimeCompare([]byte(k), []byte(banned)) == 1 {
				logger.Error("refusing to start with a publicly-known default API key",
					"index", i,
					"hint", "generate a real key via `meept token generate --save`")
				return nil
			}
		}
	}

	s := &Server{
		config:         cfg,
		configService:  configSvc,
		daemonCtrl:     daemonCtrl,
		metricsService: metricsSvc,
		services:       svcRegistry,
		logger:         logger,
	}

	for _, opt := range opts {
		opt(s)
	}

	return s
}

// wsConn wraps a *websocket.Conn with a per-connection mutex serializing
// writes. golang.org/x/net/websocket.Conn.Write is NOT safe for concurrent
// use, so all sends must go through write/sendJSON. This is the documented
// "safeConnSend" exception to the CLAUDE.md mutex-scope rule: the lock's
// purpose IS to serialize I/O.
type wsConn struct {
	conn *websocket.Conn
	mu   sync.Mutex

	// identity is the authenticated principal captured from the upgrade
	// request context in handleWebSocket (store-backed multi-user mode:
	// StoreAuth stashes an *auth.Identity under ctxIdentityKey{}). It is
	// nil in legacy single-key mode and for unidentified upgrades.
	// IMPORTANT (owner-decision seam, subscription authorization): a nil
	// identity or an identity with an empty UserID means the connection is
	// UNRESTRICTED — exactly the legacy behavior. Ownership enforcement in
	// handleWSSubscribe only applies to connections carrying a real user
	// id, so this field can never deny-open legacy clients.
	identity *auth.Identity
}

// wsIdentityUserID returns the owning user id recorded on the connection,
// or "" when the connection is unidentified (legacy mode / no stashed
// identity). Unidentified connections are unrestricted by design.
func (w *wsConn) wsIdentityUserID() string {
	if w == nil || w.identity == nil {
		return ""
	}
	return w.identity.UserID
}

// write writes a pre-marshaled payload under the per-connection mutex.
func (w *wsConn) write(payload []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, err := w.conn.Write(payload)
	return err
}

// sendJSON marshals v and writes it under the per-connection mutex.
func (w *wsConn) sendJSON(v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return w.write(payload)
}

// WebSocketHub manages WebSocket client connections and broadcasts messages.
type WebSocketHub struct {
	mu      sync.RWMutex
	clients map[*wsConn]struct{}
	logger  *slog.Logger

	// sessionSubs tracks each connection's session filter set, used for
	// session-scoped event filtering. See wsConnSubs for the shape: the
	// session grants are channel-agnostic and the OPT-OUTS are keyed by
	// (channel, session), so a client's `unsubscribeFromChat(session)` frame
	// stops chat for that session without silencing the progress/terminal
	// streams the same connection subscribed to under `progress`.
	sessionSubs map[*wsConn]*wsConnSubs
	sessMu      sync.RWMutex
}

// wsConnSubs is one connection's session filter set.
//
// sessions is the set of session ids the connection subscribed to (via any
// channel). An ABSENT wsConnSubs (no map entry) is broadcast mode — a
// connection that never subscribed receives every session's events.
//
// suppressed is the per-(channel, session) opt-out ledger: every explicit
// unsubscribe frame records one entry, and an entry whose channel is
// wsChannelAll suppresses that session on EVERY channel. This is what keeps
// the ws-filter-05 contract (an explicit unsubscribe leaves the connection
// suppressed for non-subscribed sessions) intact while making an unsubscribe
// channel-scoped instead of connection-wide.
type wsConnSubs struct {
	sessions   map[string]struct{}
	suppressed map[wsSuppression]struct{}

	// suppressedAll is the CONNECTION-WIDE opt-out: a client that unsubscribed
	// a channel without naming a session wants nothing from that connection
	// any more.
	//
	// It is a flag, not a bulk delete of the maps (bughunt H3). The handler
	// used to `delete(h.sessionSubs, wc)` on this input, which dropped every
	// granted session on every channel and returned the connection to BROADCAST
	// mode — re-delivering exactly the events the client had opted out of, the
	// failure this whole filter exists to prevent. A flag suppresses delivery
	// while KEEPING the grants, so a later re-subscribe restores delivery
	// without the client re-subscribing every session by hand.
	suppressedAll bool
}

// wsSuppression is one (channel, session) opt-out. channel is one of the
// wsChannel* constants below; wsChannelAll means "every channel".
type wsSuppression struct {
	channel string
	session string
}

// Subscription channels the WS relay understands. The Flutter client labels
// its subscriptions `chat` and `progress` (ui/flutter_ui/lib/services/
// websocket_service.dart); wsChannelAll is the legacy default a subscribe
// frame falls back to when it names no channel, and the catch-all channel for
// event types that are not chat- or progress-scoped.
const (
	wsChannelAll      = "all"
	wsChannelChat     = "chat"
	wsChannelProgress = "progress"
)

// wsEventChannel maps a frontend WS event type to the subscription channel
// that scopes it. Types outside the chat/progress split (job_update,
// metrics_update, plan_update, the generic "event") are scoped by the session
// set alone, so they resolve to wsChannelAll.
//
// board_event rides wsChannelProgress per master.md C8 ("relayed like
// progress"): a connection that armed `progress` for a session also gets
// that session's board frames, and an unsubscribeFromChat cannot mute the
// board feed. Kanban payloads carry no session_id, so the relay's
// empty-session broadcast bypass dominates in practice — the channel choice
// only pins the (channel, session) opt-out semantics should board payloads
// ever grow a session scope. No new "board" subscription channel is added:
// the Flutter client's subscribe frames name only chat/progress, and C8
// mandates progress-style relay, not a new lane.
func wsEventChannel(eventType string) string {
	switch eventType {
	case "chat_message":
		return wsChannelChat
	case "agent_progress", "board_event":
		return wsChannelProgress
	default:
		return wsChannelAll
	}
}

// normalizeChannel maps a client-supplied channel onto the internal set.
// An empty/missing channel is the legacy default (wsChannelAll).
func normalizeChannel(channel string) string {
	if channel == "" {
		return wsChannelAll
	}
	return channel
}

// progressRateLimiter prevents spamming WebSocket clients with rapid progress updates.
// It uses a simple interval-based approach: only one progress event per connection
// per interval is sent; excess events are dropped.
type progressRateLimiter struct {
	mu       sync.RWMutex
	lastSent map[*wsConn]time.Time // last send time per connection
	interval time.Duration         // minimum interval between sends
}

// newProgressRateLimiter creates a rate limiter with the specified interval.
func newProgressRateLimiter(interval time.Duration) *progressRateLimiter {
	if interval <= 0 {
		interval = 100 * time.Millisecond // default: 100ms
	}
	return &progressRateLimiter{
		lastSent: make(map[*wsConn]time.Time),
		interval: interval,
	}
}

// shouldSend reports whether enough time has passed since the last send for this connection.
func (r *progressRateLimiter) shouldSend(wc *wsConn) bool {
	r.mu.RLock()
	last, ok := r.lastSent[wc]
	r.mu.RUnlock()
	if !ok {
		return true // no previous send, allow
	}
	return time.Since(last) >= r.interval
}

// recordSend updates the last send time for this connection.
func (r *progressRateLimiter) recordSend(wc *wsConn) {
	r.mu.Lock()
	r.lastSent[wc] = time.Now()
	r.mu.Unlock()
}

// remove drops the entry for a single connection. Intended to be called
// from WebSocketHub.Unregister so the map does not grow unbounded.
func (r *progressRateLimiter) remove(wc *wsConn) {
	r.mu.Lock()
	delete(r.lastSent, wc)
	r.mu.Unlock()
}

// NewWebSocketHub creates a new WebSocket hub.
func NewWebSocketHub(logger *slog.Logger) *WebSocketHub {
	if logger == nil {
		logger = slog.Default()
	}
	return &WebSocketHub{
		clients:     make(map[*wsConn]struct{}),
		sessionSubs: make(map[*wsConn]*wsConnSubs),
		logger:      logger,
	}
}

// Register adds a WebSocket client connection.
func (h *WebSocketHub) Register(wc *wsConn) {
	h.mu.Lock()
	h.clients[wc] = struct{}{}
	h.mu.Unlock()
	h.logger.Debug("ws client registered", "remote", wc.conn.RemoteAddr())
}

// Unregister removes a WebSocket client connection and closes it.
func (h *WebSocketHub) Unregister(wc *wsConn, progressRateLimiter *progressRateLimiter) {
	h.mu.Lock()
	delete(h.clients, wc)
	h.mu.Unlock()

	h.sessMu.Lock()
	delete(h.sessionSubs, wc)
	h.sessMu.Unlock()

	// Clean up rate limiter entry to prevent memory leak
	if progressRateLimiter != nil {
		progressRateLimiter.remove(wc)
	}

	wc.conn.Close()
	h.logger.Debug("ws client unregistered", "remote", wc.conn.RemoteAddr())
}

// SubscribeSession records that this websocket connection is interested
// in events for the given session ID on the given channel.
//
// The GRANT is channel-agnostic on purpose: the session set is shared by every
// stream the connection subscribed to (chat, progress, turn-terminal), because
// delivery is decided per event type — a chat_message only consults the chat
// channel's opt-outs, an agent_progress frame only the progress channel's
// (see ShouldSend). That is what lets `subscribeToAgentProgress(session)` and
// `subscribeToTurnTerminal(session)`, which the Flutter client issues as two
// separate `progress`-channel frames, keep working as one grant.
//
// A subscribe is an explicit opt-IN, so it clears this channel's suppression
// for the session (and the catch-all one, which is a connection-wide opt-out
// any re-subscribe reverses) — that is what makes the GUI's dispose ->
// re-subscribe cycle restore delivery instead of leaving the session muted
// forever. It deliberately does NOT clear ANOTHER channel's suppression:
// re-subscribing progress must not silently re-arm chat.
func (h *WebSocketHub) SubscribeSession(wc *wsConn, sessionID, channel string) {
	if sessionID == "" {
		return
	}
	channel = normalizeChannel(channel)
	h.sessMu.Lock()
	defer h.sessMu.Unlock()
	subs := h.sessionSubs[wc]
	if subs == nil {
		subs = &wsConnSubs{}
		h.sessionSubs[wc] = subs
	}
	if subs.sessions == nil {
		subs.sessions = make(map[string]struct{})
	}
	if subs.suppressed == nil {
		subs.suppressed = make(map[wsSuppression]struct{})
	}
	subs.sessions[sessionID] = struct{}{}
	delete(subs.suppressed, wsSuppression{channel: channel, session: sessionID})
	delete(subs.suppressed, wsSuppression{channel: wsChannelAll, session: sessionID})
	// A subscribe is an explicit opt back IN, so it also lifts a
	// connection-wide opt-out (bughunt H3). Without this the flag would mute
	// the connection permanently: the client unsubscribed channel-wide, then
	// re-subscribed one session to resume work, and delivery never returned.
	subs.suppressedAll = false
}

// UnsubscribeSession records a per-(channel, session) opt-out for the given
// connection.
//
// An explicit unsubscribe means "stop sending me this session's events on
// this channel": the grant is never REMOVED from the session set, because
// doing so silently returned the connection to broadcast mode for every
// stream and delivered events the client explicitly opted out of (2026-10-01
// fix-wave: the pin test asserting broadcast-restore failed exactly this
// scenario and the cleanup was reverted). Instead the pair lands in the
// suppression ledger, so the connection stays suppressed for that session —
// on this channel — which is the ws-filter-05 contract.
//
// Channel scoping is the point (bughunt wave H6): the Flutter client's
// unsubscribeFromChat(session) frame names `chat`, and it must NOT silence the
// `progress` stream the same connection armed through subscribeToAgentProgress
// / subscribeToTurnTerminal. Passing no channel records a wsChannelAll
// suppression, which suppresses the session on every channel (the
// connection-wide opt-out an old channel-less client meant).
func (h *WebSocketHub) UnsubscribeSession(wc *wsConn, sessionID, channel string) {
	if sessionID == "" {
		return
	}
	h.sessMu.Lock()
	defer h.sessMu.Unlock()
	subs := h.sessionSubs[wc]
	if subs == nil {
		// Deliberately CREATE the entry: an unsubscribe from a connection
		// that never subscribed must still leave it suppressed rather than
		// silently in broadcast mode (least-surprise opt-out).
		subs = &wsConnSubs{}
		h.sessionSubs[wc] = subs
	}
	if subs.suppressed == nil {
		subs.suppressed = make(map[wsSuppression]struct{})
	}
	subs.suppressed[wsSuppression{channel: normalizeChannel(channel), session: sessionID}] = struct{}{}
}

// SuppressAll records a connection-wide opt-out: every session, every channel,
// nothing delivered (bughunt H3).
//
// This replaces the handler's previous behaviour on the same input — an
// `unsubscribe` frame naming a CHANNEL but no session — which deleted the
// connection's whole sessionSubs entry. Deleting the entry does not suppress
// delivery: ShouldSend treats an absent entry as BROADCAST mode, so the
// connection received every session's events again, including the ones it had
// explicitly unsubscribed from. A flag suppresses delivery and keeps the grants,
// so a later SubscribeSession re-arms without the client re-enrolling every
// session by hand.
func (h *WebSocketHub) SuppressAll(wc *wsConn) {
	h.sessMu.Lock()
	defer h.sessMu.Unlock()
	subs := h.sessionSubs[wc]
	if subs == nil {
		subs = &wsConnSubs{}
		h.sessionSubs[wc] = subs
	}
	subs.suppressedAll = true
}

// ShouldSend reports whether this connection should receive an event of
// eventType for sessionID. Returns true when the connection has no session
// filters (broadcast mode) or explicitly subscribed to this session on this
// event's channel.
//
// Channel scoping (bughunt wave H6): a chat_message only consults the `chat`
// channel's opt-outs and an agent_progress frame only the `progress` one's, so
// unsubscribing from one stream leaves the others delivering for the same
// session. Event types outside the chat/progress split (job_update,
// metrics_update, the generic "event") resolve to wsChannelAll, which is the
// channel a channel-less client unsubscribes — unchanged behavior for them.
//
// This is a pure filter query and deliberately does NOT special-case an empty
// sessionID: the session-less broadcast bypass lives at the two relay call
// sites (`eventSessionID == "" || h.ShouldSend(...)`), mirroring each other,
// so the rule is visible where the decision is made instead of hidden in a
// helper whose contract then differs from what its callers read.
func (h *WebSocketHub) ShouldSend(wc *wsConn, eventType, sessionID string) bool {
	channel := wsEventChannel(eventType)

	h.sessMu.RLock()
	defer h.sessMu.RUnlock()
	subs := h.sessionSubs[wc]
	if subs == nil {
		return true // no filters = broadcast to all
	}
	// Connection-wide opt-out: deliver nothing, whatever the grants say.
	if subs.suppressedAll {
		return false
	}
	if _, ok := subs.sessions[sessionID]; !ok {
		return false
	}
	if _, blocked := subs.suppressed[wsSuppression{channel: channel, session: sessionID}]; blocked {
		return false
	}
	if channel != wsChannelAll {
		// A catch-all unsubscribe (no channel named) is the connection-wide
		// opt-out: it suppresses the session on every channel.
		if _, blocked := subs.suppressed[wsSuppression{channel: wsChannelAll, session: sessionID}]; blocked {
			return false
		}
	}
	return true
}

// ShouldSendProgress reports whether this connection should receive a progress
// event for the given session ID. Returns true when the connection has no
// session filters (broadcast mode) or explicitly subscribed to this session.
//
// The relay call sites apply the empty-session broadcast bypass themselves, so
// this helper answers the filter question alone: a session that was never
// subscribed is not matched, an empty session id matches nothing either.
func (h *WebSocketHub) ShouldSendProgress(wc *wsConn, sessionID string) bool {
	return h.ShouldSend(wc, "agent_progress", sessionID)
}

// WithWebSocket enables WebSocket support.
func WithWebSocket(msgBus *bus.MessageBus, wsPath string) ServerOption {
	return func(s *Server) {
		if msgBus == nil {
			return
		}
		if wsPath == "" {
			wsPath = "/ws"
		}
		s.wsPath = wsPath
		s.wsHub = NewWebSocketHub(s.logger)
		s.progressRateLimiter = newProgressRateLimiter(100 * time.Millisecond) // default: 100ms
		s.wsBus = msgBus

		// Subscribe to all bus topic patterns that produce frontend events.
		// The bus wildcard "*" only matches single-segment topics, so we
		// subscribe to multiple prefixes used by the agent system.
		// terminal.*/daemon.* are single-segment events; collaboration.* covers
		// the two-segment collaboration lifecycle events (collaboration.turn_completed,
		// collaboration.phase_completed, ...). Dynamic per-session collaboration
		// traffic uses the separate team.{sessionID}.* namespace, which stays
		// point-to-point. pair.* covers static pair lifecycle events
		// (pair.round_completed, pair.session_created, ...); pair.*.* is
		// intentionally NOT subscribed: the only 3-segment pair topic is the
		// dynamic pair.{sessionID}.turn RPC channel between pair agents.
		topics := []string{"*", "agent.*", "agent.*.*", "task.*", "task.*.*", "step.*", "step.*.*", "orchestrator.*",
			"chat.*", "chat.*.*", "tool.*", "llm.*", "review.*",
			"queue.*", "queue.*.*", "plan.*", "plan.*.*",
			"turn.*",
			"terminal.*", "daemon.*", "collaboration.*", "pair.*",
			// acp.*.* (acp-human-permission-relay leaf 03, Contract C):
			// the human relay's acp.permission.requested/.resolved are
			// 3-segment typed topics; the leading "*" matches only
			// single-segment topics (bus.matchWildcard compares segment
			// counts), so without this pattern the WS relay drops every
			// permission frame and the TUI/GUI surfaces (leaf 04/05)
			// never see a pending request. Frames classify via the
			// wsclass marker path (typedPayloadDecoders) as
			// agent_progress — never chat_message.
			"acp.*.*",
			// agent.turn.state (inter-agent-coordination leaf 04-01, C6):
			// the inter-agent turn-state edges (delegate spawn/settle,
			// pair phase transitions, ACP prompt boundaries) ride the
			// typed Topic[agent.TurnStateEvent] — 3 segments, so neither
			// the single-segment "*" nor "agent.*" matches. Classified
			// as agent_progress via the wsclass marker path
			// (typedPayloadDecoders) — never chat_message.
			"agent.turn.state",
			// bot.result + employee.result (issue #140, bot-employee
			// execution observability): execution-result frames are
			// 2-segment typed topics (Topic[agent.ExecutionResultEvent]);
			// the single-segment "*" above never matches them
			// (matchWildcard compares segment counts). Both classify as
			// agent_progress via the wsclass marker path
			// (typedPayloadDecoders) — never chat_message.
			"bot.result", "employee.result",
			// Employee notify (leaf 11, harness-routed speak):
			// employee.notify carries detached goal-round notifications.
			// Forwarded as the generic "event" type — NEVER classified as
			// chat_message (AGENTS.md invariant: only chat_message and
			// chat.response produce it).
			//
			// turn.* (scopes-2 audit HIGH, 2026-09-18): turn lifecycle
			// events (turn.terminal) are 2-segment topics; the leading "*"
			// above is single-segment and never matches them
			// (bus.matchWildcard compares segment counts). Without an
			// explicit pattern the WS relay drops every terminal event and
			// HTTP/WS clients (Flutter GUI) hang in pending forever.
			"employee.*",
			// storage.* (dsh DSH-2 consumer residual): the durable-domain
			// record-change events (storage.record.changed, contract S4
			// typed Topic[storage.RecordChanged]) are 2-segment topics the
			// single-segment "*" never matches. They are data-change
			// events: no prefix case in transformBusEventToWS matches, so
			// they classify through the default generic "event" bucket —
			// never chat_message (AGENTS.md invariant). Without this
			// pattern the WS relay drops every record change and diffing
			// WS consumers never see session-message writes/deletes.
			//
			// kanban.* + kanban.*.* (kanban-board C8, leaf 05/07
			// 'ws-event-class'): the board-event feed. kanban.card.moved
			// and kanban.board.changed are 2-segment typed topics (matched
			// by kanban.*); the five kanban.event.*.state work-item
			// transitions are 4-segment typed topics (matched by
			// kanban.*.* — matchWildcard compares segment counts, so one
			// pattern cannot cover both shapes). Frames classify via the
			// wsclass marker path (typedPayloadDecoders -> kanban.WSBoard)
			// as board_event — relayed like progress, NEVER chat_message
			// (blank-bubble invariant). The payloads carry no session_id,
			// so the relay's empty-session bypass delivers them to every
			// connection, exactly like the progress path does for
			// session-less frames.
			"kanban.*", "kanban.*.*", "storage.*"}
		// The bus delivers a message to ALL matching subscriptions. An
		// exact pattern AND a wildcard that both match one topic (e.g.
		// "employee.result" + "employee.*", or "agent.turn.state" +
		// "agent.*.*") produce TWO WS frames for a single bus event.
		// The wildcard patterns are already in the list and cover those
		// topics, so the redundant exact entries are intentionally NOT
		// subscribed here. Dropping only the exact duplicates keeps every
		// wildcard's other topics (employee.notify, agent.status, ...).
		for _, topic := range topics {
			if topic == "employee.result" || topic == "agent.turn.state" {
				continue
			}
			sub := msgBus.Subscribe("http-ws-"+topic, topic)
			s.wsSubMu.Lock()
			s.wsSubscribers = append(s.wsSubscribers, sub)
			s.wsSubMu.Unlock()
			go func(sub *bus.Subscriber) {
				for msg := range sub.Channel {
					s.handleWSEvent(msg)
				}
			}(sub)
		}

		// Subscribe to synthesized progress events for session-scoped broadcast.
		progSub := msgBus.Subscribe("http-ws-agent.progress.synthesized", "agent.progress.synthesized")
		s.wsSubMu.Lock()
		s.wsSubscribers = append(s.wsSubscribers, progSub)
		s.wsSubMu.Unlock()
		go func() {
			for msg := range progSub.Channel {
				s.handleWSProgress(msg)
			}
		}()
	}
}

// wsRelayFrame is the WebSocket relay envelope: {type, data}.
type wsRelayFrame struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

// wsProgressFrame is the synthesized agent_progress WebSocket frame.
type wsProgressFrame struct {
	Type        string `json:"type"`
	SessionID   string `json:"session_id"`
	AgentID     string `json:"agent_id"`
	Message     string `json:"message"`
	Tier        int    `json:"tier"`
	SourceEvent string `json:"source_event"`
	Timestamp   string `json:"timestamp"`
}

// wsSubscribeFrame is the enveloped subscribe/unsubscribe payload
// ({"channel":..., "session_id":...}) parsed under the http.server seam.
type wsSubscribeFrame struct {
	Channel   string `json:"channel"`
	SessionID string `json:"session_id"`
}

// handleWSEvent transforms a bus message into a frontend-friendly WebSocket event
// and broadcasts it to all subscribed clients.
func (s *Server) handleWSEvent(msg *models.BusMessage) {
	if s.wsHub == nil || msg == nil {
		return
	}

	frontendData := transformBusEventToWS(msg)
	if frontendData == nil {
		return // unrecognized topic, skip
	}
	eventType, ok := frontendData["type"].(string)
	if !ok || eventType == "" {
		return
	}

	// Extract session_id for per-connection filtering (defense-in-depth).
	// Prefer session_id (the client-facing session key); fall back to
	// conversation_id for events that only carry the internal conversation
	// identifier (agent.progress, tool.execution.progress, agent.event.*).
	// Events with neither are broadcast to all connections (backward compat).
	eventSessionID, _ := frontendData["session_id"].(string)
	if eventSessionID == "" {
		if convID, ok := frontendData["conversation_id"].(string); ok {
			eventSessionID = convID
		}
	}

	h := s.wsHub
	payload, err := json.Marshal(wsRelayFrame{
		Type: eventType,
		Data: frontendData,
	})
	if err != nil {
		return
	}

	h.mu.RLock()
	conns := make([]*wsConn, 0, len(h.clients))
	for wc := range h.clients {
		// eventSessionID == "" broadcasts to every connection (backward
		// compat with pre-filter clients); ShouldSend applies the
		// per-(channel, session) opt-outs on top of the session set.
		if eventSessionID == "" || h.ShouldSend(wc, eventType, eventSessionID) {
			conns = append(conns, wc)
		}
	}
	h.mu.RUnlock()

	for _, wc := range conns {
		if err := wc.write(payload); err != nil {
			s.logger.Warn("ws event write error, removing client", "error", err)
			h.Unregister(wc, s.progressRateLimiter)
		}
	}
}

// handleWSProgress forwards a synthesized progress event to WebSocket
// connections that are subscribed to the relevant session.
func (s *Server) handleWSProgress(msg *models.BusMessage) {
	if s.wsHub == nil || msg == nil {
		return
	}

	var event agent.SynthesizedProgressEvent
	if err := json.Unmarshal(msg.Payload, &event); err != nil {
		s.logger.Warn("ws progress unmarshal error", "error", err)
		return
	}

	// Validate event fields to prevent malformed events from reaching WebSocket clients.
	if event.AgentID == "" {
		s.logger.Warn("handleWSProgress: skipping event with empty agent_id", "session_id", event.SessionID)
		return
	}

	if event.Message == "" {
		s.logger.Warn("handleWSProgress: skipping event with empty message", "agent_id", event.AgentID)
		return
	}

	tier := int(event.Tier)
	if tier < 0 {
		tier = 1 // default to Normal
	}

	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}

	payload, err := json.Marshal(wsProgressFrame{
		Type:        "agent_progress",
		SessionID:   event.SessionID,
		AgentID:     event.AgentID,
		Message:     event.Message,
		Tier:        tier,
		SourceEvent: string(event.SourceEvent),
		Timestamp:   event.Timestamp.Format(time.RFC3339),
	})
	if err != nil {
		s.logger.Warn("ws progress marshal error", "error", err)
		return
	}

	h := s.wsHub
	h.mu.RLock()
	conns := make([]*wsConn, 0, len(h.clients))
	for wc := range h.clients {
		// Empty session id broadcasts to every connection, mirroring the
		// generic wildcard relay (bughunt wave H7): event.SessionID derives
		// from the AgentEvent's ConversationID, which is empty for a
		// session-less event, and filtering on "" matched no filter set —
		// the progress line then vanished for every armed client while
		// every other relay path broadcast it. A session that IS present
		// stays session-filtered (and channel-scoped on `progress`).
		if event.SessionID == "" || h.ShouldSend(wc, "agent_progress", event.SessionID) {
			conns = append(conns, wc)
		}
	}
	h.mu.RUnlock()

	for _, wc := range conns {
		// Apply rate limiting to prevent UI spam
		if s.progressRateLimiter != nil && !s.progressRateLimiter.shouldSend(wc) {
			continue // skip this event for this connection
		}
		if err := wc.write(payload); err != nil {
			s.logger.Warn("ws progress write error, removing client", "error", err)
			h.Unregister(wc, s.progressRateLimiter)
		} else if s.progressRateLimiter != nil {
			s.progressRateLimiter.recordSend(wc)
		}
	}
}

// transformBusEventToWS converts a bus event into a frontend-compatible flat map.
// Returns nil if the event should not be sent to the frontend.
func transformBusEventToWS(msg *models.BusMessage) map[string]any {
	topic := msg.Topic
	if topic == "" {
		return nil
	}

	// agent.progress.synthesized is relayed exclusively by the dedicated
	// handleWSProgress subscription at :571, which emits the typed
	// agent_progress frame; the generic wildcard relay (agent.*.* at :540)
	// emitting it again here as type "event" would double-deliver the same
	// event on the same connection, so drop it before classification.
	if topic == "agent.progress.synthesized" {
		return nil
	}

	// Unmarshal the payload once for inspection (best-effort; payload stays nil on failure)
	var payload map[string]any
	if len(msg.Payload) > 0 {
		if jErr := json.Unmarshal(msg.Payload, &payload); jErr != nil {
			// payload stays nil; default event type classification is used
			_ = jErr
		}
	}

	var eventType string
	// chat.response is an RPC reply topic consumed by ChatService for the
	// HTTP body — it is deliberately NOT relayed to WS clients. The prefix
	// match below would classify it as agent_progress and re-deliver the
	// reply to HTTP+WS clients (double delivery, AGENTS.md invariant), so
	// drop it before classification.
	if topic == "chat.response" {
		return nil
	}
	// Marker-first classification: topics migrated to typed Topic[T]
	// declarations carry payloads implementing wsclass.WSClassified. On a
	// successful typed decode the marker decides the event type.
	if wsClass, ok := classifyTypedPayload(msg); ok {
		eventType = wsClass.String()
	} else {
		// legacy fallback - remove when all WS-visible topics are typed (see internal/comm/wsclass).
		switch {
		case topic == "chat_message" || topic == "chat.message.received":
			// Actual chat messages → chat_message
			// Note: chat.response is deliberately excluded — it is an RPC reply
			// topic consumed by ChatService for the HTTP body. Relaying it to WS
			// clients duplicates the reply for HTTP+WS clients (Flutter GUI).
			// WS push notifications use the separate chat_message topic, published
			// by ChatHandler.publishChatMessage alongside sendResponse.
			eventType = "chat_message"
		case strings.HasPrefix(topic, "chat."):
			// Lifecycle events (chat.progress, chat.processing,
			// chat.worker.started, chat.worker.completed) are NOT chat
			// messages. Label them as progress so the client can update
			// indicators without creating blank message bubbles.
			eventType = "agent_progress"
		case strings.HasPrefix(topic, "agent.quota"):
			// Quota-state events (agent.quota_wait from the episode tracker,
			// leaf 07 quota-reset-resilience) carry agent state transitions.
			// Tree 03 leaf 04 (universal parking, D9) publishes throttle
			// park/resume/give-up events on the SAME agent.quota_wait topic
			// (ParkTurnEvent payloads with class="throttle"), precisely so this
			// prefix match keeps classifying them: they MUST render as progress
			// indicators — never chat_message (a chat bubble would appear
			// blank; AGENTS.md WS classification invariant).
			eventType = "agent_progress"
		case strings.HasPrefix(topic, "agent.model_escalated"):
			// Model-escalation events (tree 01 leaf 04: verification fix-loop
			// exhaustion switches the fix loop to the escalation model) are
			// agent state transitions. They MUST render as progress — never
			// chat_message (AGENTS.md WS classification invariant).
			eventType = "agent_progress"
		case topic == "agent.delegate.result" && payload["kind"] == "workflow":
			// Background workflow-run settlements (delegate_workflow.go
			// RunBackground delivery, DSH-8) ride the child-settlement topic
			// with a distinct "kind". They are run lifecycle, not child
			// records: classify as agent_progress so clients see the
			// background run's completion without a job_update shape.
			eventType = "agent_progress"
		case topic == "agent.progress":
			// Raw agent.progress frames (internal/agent/loop.go
			// publishProgress/publishStreamDelta and acp_executor.go
			// publishACPUpdate, stage=acp) are lifecycle progress, not
			// generic events. Before 2026-10-24 they fell through to the
			// default "event" bucket, which put them on the catch-all WS
			// channel and forced the GUI's subscribeToAgentProgress to
			// hand-pass stage=acp frames (TUI/GUI-parity leaf
			// observation). Exact match, not prefix: the only sibling is
			// agent.progress.synthesized, which is dropped above so the
			// dedicated handleWSProgress path stays the single surface for
			// it (no double-delivery; ws-filter-06 pin).
			eventType = "agent_progress"
		case strings.HasPrefix(topic, "turn."):
			// Turn lifecycle events (turn.terminal, leaf
			// 01-turn-terminal-event of the turn-lifecycle tree): the frozen
			// payload reports a chat turn's final outcome with provenance.
			// They are lifecycle signals and MUST classify as
			// agent_progress — never chat_message (AGENTS.md WS
			// classification invariant: blank bubbles otherwise).
			eventType = "agent_progress"
		case strings.HasPrefix(topic, "kanban."):
			// Kanban board deltas (kanban.card.moved, kanban.board.changed,
			// kanban.event.*.state — kanban-board C8, leaf 05/07). The typed
			// marker path normally decides this (board_event); this prefix
			// match is the corrupt-payload fallback, mirroring the turn.*
			// posture. Board events are NEVER chat_message (blank-bubble
			// invariant).
			eventType = "board_event"
		// task.error and the review_completed pair are mid-turn chat-visible
		// task events: the Flutter GUI renders them via _handleTaskEventFrame
		// (chat_provider.dart) on the agent_progress stream ONLY — the legacy
		// prefix table's job_update classification made them unreachable in
		// the GUI while the TUI rendered them (parity break, bughunt wave2).
		// Exact match BEFORE the task./step. prefix case, mirroring the
		// agent.progress exact-match posture. agent_progress is the correct
		// class: these must never become chat_message bubbles.
		case topic == "task.error" || topic == "task.review_completed" || topic == "step.review_completed":
			eventType = "agent_progress"
		case strings.HasPrefix(topic, "metrics."):
			eventType = "metrics_update"
		case strings.HasPrefix(topic, "task.") || strings.HasPrefix(topic, "step.") || strings.HasPrefix(topic, "job.") ||
			strings.HasPrefix(topic, "queue."):
			eventType = "job_update"
		case strings.HasPrefix(topic, "plan."):
			eventType = "plan_update"
		default:
			// Generic fallback instead of mislabeling as job_update
			eventType = "event"
		}
	}

	if payload == nil {
		payload = make(map[string]any)
	}

	// Normalize chat response fields so Flutter's WebSocketService can
	// route by session_id and display content as a chat message.
	if eventType == "chat_message" {
		// Prefer the explicit session_id (the client-facing session primary
		// key) over conversation_id (the internal conversation identifier).
		// The Flutter client subscribes with the session ID, so the WS
		// filter must match against it. Only fall back to conversation_id
		// when session_id is absent (legacy responses).
		if _, hasSessionID := payload["session_id"]; !hasSessionID {
			if convID, ok := payload["conversation_id"].(string); ok && convID != "" {
				payload["session_id"] = convID
			}
		}
		if reply, ok := payload["reply"].(string); ok {
			payload["content"] = reply
		}
		if _, ok := payload["role"]; !ok {
			payload["role"] = "assistant"
		}
		if _, ok := payload["id"]; !ok {
			payload["id"] = msg.ID
		}
	}

	// Add the source topic as metadata
	payload["source_topic"] = topic

	// If there's no timestamp, add one
	if _, hasTS := payload["timestamp"]; !hasTS && !msg.Timestamp.IsZero() {
		payload["timestamp"] = msg.Timestamp.Format(time.RFC3339)
	}

	payload["type"] = eventType
	return payload
}

// mcpEventRecord stores a buffered bus event for MCP polling.
type mcpEventRecord struct {
	Topic     string    `json:"topic"`
	Type      string    `json:"type"`
	Source    string    `json:"source"`
	Timestamp time.Time `json:"timestamp"`
	Payload   any       `json:"payload"`
}

// MCPSession represents an MCP over HTTP+SSE client session.
type MCPSession struct {
	mu        sync.RWMutex
	sessionID string
	eventChan chan *SSEEvent
	done      chan struct{}
	events    []mcpEventRecord // buffered events for meept_events polling
}

// SSEEvent represents a Server-Sent Event.
type SSEEvent struct {
	ID   string
	Type string
	Data []byte
}

// RouteRegistrar is the interface for HTTP handlers that register their own
// routes on the server's mux. Used by WithAgentHandlers to avoid an import
// cycle (internal/comm/http cannot import internal/employee because employee
// -> bot -> comm/http would create a cycle).
type RouteRegistrar interface {
	RegisterRoutes(mux *http.ServeMux)
}

// WithAgentHandlers registers the AI Employee HTTP handlers for
// /api/v1/agents/*. The handler dispatches through the RPC callback (set via
// WithRPCCall) so the employee.Manager has a single owner. When rpcCall is
// nil, the routes return 503.
//
// This option replaces the former WithBotWebhook: the webhook trigger
// endpoint moves from /api/v1/bot/{id}/trigger to
// /api/v1/agents/{id}/trigger (spec line 506).
// WithVoiceRoutes enables the Telnyx voice endpoints (webhook + media WS,
// voice-sidecar leaf 10). The two routes are exempt from bearer-key auth
// (enforced in Server.middleware) because Telnyx authenticates with
// mandatory Ed25519 signatures inside the handlers; a missing public key
// fail-closes them to 503, never signature-optional.
func WithVoiceRoutes(v *VoiceRoutes) ServerOption {
	return func(s *Server) {
		if v != nil {
			s.voiceRoutes = v
		}
	}
}

// WithMessagingRoutes enables the Telnyx SMS messaging webhook
// (contact-channels leaf 12). The route shares the voice routes'
// bearer-auth exemption (it lives under the /api/v1/voice/ prefix) and
// is gated by mandatory Ed25519 signature verification inside the
// handler: a bad signature is a 401 before the body is parsed. A nil
// verifier is a construction error at NewMessagingRoutes - the route is
// never registered signature-optional.
func WithMessagingRoutes(m *MessagingRoutes) ServerOption {
	return func(s *Server) {
		if m != nil {
			s.messagingRoutes = m
		}
	}
}

func WithAgentHandlers(h RouteRegistrar) ServerOption {
	return func(s *Server) {
		if h != nil {
			s.agentAPIHandler = h
		}
	}
}

// WithMCP enables MCP over HTTP+SSE support.
func WithMCP(services *services.ServiceRegistry, mcpPath string) ServerOption {
	return func(s *Server) {
		if services == nil {
			return
		}
		s.mcpServices = services
		if mcpPath == "" {
			mcpPath = "/mcp"
		}
		s.mcpPath = mcpPath
	}
}

// WithRPCCall enables the POST /api/v1/bus/call route that dispatches RPC-style
// method calls through the given callback.
//
// WithModelsReload injects the daemon's models.json5 reload seam (issue #598):
// the POST /api/v1/config/models and PUT /api/v1/config/models/structured
// handlers invoke it after a successful write so live LLM consumers pick up
// the new config without a daemon restart. A reload error fails the request
// with 500 — a write never reports success when the reload failed.
func WithRPCCall(fn func(ctx context.Context, method string, params json.RawMessage) (any, error)) ServerOption {
	return func(s *Server) {
		if fn != nil {
			s.rpcCall = fn
		}
	}
}

// WithModelsReload wires the daemon's models-config reload seam into the
// models config write handlers (issue #598). Nil fn is ignored (no-op).
func WithModelsReload(fn func(ctx context.Context) error) ServerOption {
	return func(s *Server) {
		if fn != nil {
			s.modelsReload = fn
		}
	}
}

// WithNotification enables the notification event system.
func WithNotification(emitter NotificationEmitter) ServerOption {
	return func(s *Server) {
		if emitter == nil {
			return
		}
		s.notifHandler = NewNotificationHandler(emitter, s.logger)
	}
}

// WithPTY enables PTY session endpoints under /api/v1/pty/*.
// Routes inherit the server's authentication middleware when RequireAuth is enabled.
func WithPTY(h *PTYHandler) ServerOption {
	return func(s *Server) {
		if h != nil {
			s.ptyHandler = h
		}
	}
}

// WithEval enables eval-run endpoints under /api/v1/eval/*.
// Routes inherit the server's authentication middleware when RequireAuth is enabled.
func WithEval(h *EvalHandler) ServerOption {
	return func(s *Server) {
		if h != nil {
			s.evalHandler = h
		}
	}
}

// WithWebhookRoute mounts the bot webhook trigger route. register is
// typically employee.Manager.RegisterWebhookRoute. Nil is ignored.
// The route inherits the server's auth middleware.
func WithWebhookRoute(register func(mux *http.ServeMux)) ServerOption {
	return func(s *Server) {
		if register == nil {
			return
		}
		s.webhookRoute = register
	}
}

// WithIntakeWebhookRoute mounts the intake webhook source bridge route
// (HI-6, leaf 15): POST /api/v1/intake/events. register is typically
// (*daemon bridge).RegisterRoutes. Nil is ignored. The route is served
// through the normal mux: it inherits the server's rate-limit + auth
// middleware chain exactly like every other /api/v1 endpoint.
func WithIntakeWebhookRoute(register func(mux *http.ServeMux)) ServerOption {
	return func(s *Server) {
		if register == nil {
			return
		}
		s.intakeWebhookRoute = register
	}
}

// WithInstructions enables user instructions endpoints under /api/v1/instructions/*.
// Routes inherit the server's authentication middleware when RequireAuth is enabled.
func WithInstructions(h *InstructionsHandler) ServerOption {
	return func(s *Server) {
		if h != nil {
			s.instructionsHandler = h
		}
	}
}

// WithDispatchSubmitter enables cross-daemon dispatch endpoints under
// /api/v1/dispatch/*. The submitter is typically wired by the daemon as
// an adapter around the RPC DispatchSubmitter interface.
func WithDispatchSubmitter(ds DispatchSubmitter) ServerOption {
	return func(s *Server) {
		if ds != nil {
			s.dispatchSubmitter = ds
		}
	}
}

// ChatSubmitter is the seam the HTTP chat-submit endpoint calls through.
// Defined locally to avoid an import cycle (the rpc package adapts
// *rpc.SubmitHandler to it in the daemon wiring). Params are the raw JSON
// body marshaled from services.ChatSubmitRequest; the ack is the shared
// chat.submit ack map.
type ChatSubmitter interface {
	// Submit validates, publishes chat.request, and returns the ack —
	// never blocking on agent work.
	Submit(ctx context.Context, params json.RawMessage) (any, error)
}

// WithChatSubmitter enables the POST /api/v1/chat/submit endpoint. Routes
// inherit the server's authentication middleware when RequireAuth is
// enabled. Nil-guarded per the setter convention (typed-nil included: the
// nil check runs on the concrete interface value here).
func WithChatSubmitter(cs ChatSubmitter) ServerOption {
	return func(s *Server) {
		if cs != nil {
			s.chatSubmitter = cs
		}
	}
}

// WithChangesAPI enables the change-review endpoints under /api/v1/*
// (pending change list/accept/reject and journal list/revert). The
// registry holds staged writes, resolveTool supplies the shared accept
// path (fence + drift check + journal record), and journal backs the
// journal routes; a nil journal disables only the journal routes.
// Routes inherit the server's authentication middleware when RequireAuth
// is enabled. Typed-nil guards per the setter convention.
func WithChangesAPI(registry *builtin.PendingChangesRegistry, resolveTool *builtin.ResolveTool, journal *builtin.Journal) ServerOption {
	return func(s *Server) {
		if registry != nil {
			s.changesRegistry = registry
		}
		if resolveTool != nil {
			s.changesResolve = resolveTool
		}
		if journal != nil {
			s.changesJournal = journal
		}
	}
}

// WithMetricsUsageProvider wires the model/agent usage source used by
// GET /api/v1/metrics/live. When unset (or nil) the server falls back to the
// MetricsService when it implements ModelAgentUsageProvider, then to a
// read-only <meept home>/metrics.db handle. Nil-guarded per the setter
// convention.
func WithMetricsUsageProvider(p ModelAgentUsageProvider) ServerOption {
	return func(s *Server) {
		if p != nil {
			s.metricsUsage = p
		}
	}
}

// SetDispatchSubmitter sets the dispatch submitter at runtime. Nil-guarded
// per CLAUDE.md setter convention.
func (s *Server) SetDispatchSubmitter(ds DispatchSubmitter) {
	if s == nil {
		return
	}
	if ds != nil {
		s.dispatchSubmitter = ds
	}
}

// ServerOption is a functional option for configuring a Server.
type ServerOption func(*Server)

// ChatSubmitter returns the handler serving POST /api/v1/chat/submit, or nil
// when the endpoint is disabled. Exposed for composition self-checks (the
// daemon pins that an HTTP-only config — Unix RPC disabled — still wires the
// shared chat.submit handler; week bughunt 2026-09-17 finding 17).
func (s *Server) ChatSubmitter() ChatSubmitter {
	return s.chatSubmitter
}

// Start starts the HTTP server.
func (s *Server) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return fmt.Errorf("server is already running")
	}
	s.running = true
	s.mu.Unlock()

	mux := http.NewServeMux()
	s.setupRoutes(mux)

	// Arm the first-run pairing handshake (if wired): mint the one-time
	// code and print it to the console BEFORE the listener comes up, so a
	// fresh GUI can pair as soon as the daemon answers.
	if s.pairing != nil {
		s.pairing.Activate()
	}

	// Chain middleware: security headers first (always applied), then auth/CORS/logging
	handler := s.middleware(SecurityHeadersMiddleware(s.config.SecurityHeaders)(mux))

	// Generate TLS cert if needed — TLS is mandatory, fail hard if we can't create one
	if err := s.ensureTLSCert(); err != nil {
		return fmt.Errorf("failed to ensure TLS certificate: %w", err)
	}

	// Compute and persist fingerprint so clients can pin this certificate
	if err := s.ensureFingerprint(); err != nil {
		s.logger.Warn("failed to write certificate fingerprint", "error", err)
	}

	// Build hardened TLS config
	tlsConfig := BuildTLSConfig(s.config.TLSMinVersion, s.config.TLSClientAuth)

	// Build server object outside lock (I/O and initialization), then assign under lock
	server := &http.Server{
		Addr:        s.config.Addr,
		Handler:     handler,
		ReadTimeout: s.config.ReadTimeout,
		// WriteTimeout is intentionally set to 0 (no global write deadline).
		// A non-zero WriteTimeout breaks SSE streams (/mcp/sse, /api/v1/chat/stream)
		// and WebSocket upgrades because Go's http.Server applies the deadline
		// to the entire response body write, not just the headers. Long-running
		// streaming endpoints would be killed after WriteTimeout elapses.
		// Instead, per-handler deadlines are enforced via r.Context().Done()
		// and explicit heartbeat/keepalive logic in SSE handlers.
		WriteTimeout:   0,
		IdleTimeout:    120 * time.Second, // Reap idle keep-alive connections
		MaxHeaderBytes: s.config.MaxHeaderBytes,
		TLSConfig:      tlsConfig,
	}
	// Disable HTTP/2 — the golang.org/x/net/websocket handler does not
	// support HTTP/2 and Flutter's dart:io WebSocket expects HTTP/1.1
	// upgrade.  Without this, TLS-enabled servers get PROTOCOL_ERROR on
	// every request because Go enables HTTP/2 automatically with TLS.
	server.TLSNextProto = make(map[string]func(*http.Server, *tls.Conn, http.Handler))

	// Assign under lock to prevent race with Shutdown() reading s.server
	s.mu.Lock()
	s.server = server
	s.running = true
	s.mu.Unlock()

	s.logger.Info("unified HTTP server starting with TLS",
		"addr", s.config.Addr,
		"cert_file", s.config.TLSCertFile,
		"tls_min_version", s.config.TLSMinVersion,
		"client_auth", s.config.TLSClientAuth,
	)

	errCh := make(chan error, 1)
	go func() {
		ln, listenErr := net.Listen("tcp", s.config.Addr)
		if listenErr != nil {
			s.logger.Error("failed to listen on TCP", "addr", s.config.Addr, "error", listenErr)
			errCh <- listenErr
			return
		}
		s.mu.Lock()
		// Wrap the listener to detect plain HTTP and return 426
		s.listener = &tlsDetectListener{Listener: ln, logger: s.logger}
		s.mu.Unlock()

		if err := s.server.ServeTLS(s.listener, s.config.TLSCertFile, s.config.TLSKeyFile); err != nil && err != http.ErrServerClosed {
			s.logger.Error("HTTP server TLS error", "error", err, "addr", s.config.Addr, "cert_file", s.config.TLSCertFile)
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		return s.Shutdown(context.Background())
	}
}

// tlsDetectListener wraps a net.Listener to detect plain HTTP connections.
// When a connection starts with an ASCII letter (likely an HTTP method name),
// it returns 426 Upgrade Required and closes the connection.
type tlsDetectListener struct {
	net.Listener
	logger *slog.Logger
}

func (l *tlsDetectListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		// Peek at the first byte with a short timeout
		// 10 second timeout for TLS handshake - gives Flutter/Dart time to complete
		// certificate verification. Shorter timeouts (2s) cause EOF errors when
		// the client's cert validation takes longer than expected.
		if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
			conn.Close()
			continue
		}
		var first [1]byte
		n, readErr := conn.Read(first[:])
		if err := conn.SetReadDeadline(time.Time{}); err != nil {
			conn.Close()
			continue
		}
		if readErr != nil || n == 0 {
			conn.Close()
			continue
		}
		// HTTP methods start with a letter (G, P, D, H, O, T, C, ...).
		// TLS ClientHello starts with 0x16; SSL 2.0 starts with 0x80.
		b := first[0]
		if (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') {
			l.logger.Warn("plain HTTP detected on TLS port",
				"remote", conn.RemoteAddr(),
				"first_byte", string(rune(b)),
				"hint", "client must use HTTPS")
			resp := []byte("HTTP/1.1 426 Upgrade Required\r\nContent-Type: application/json\r\nConnection: close\r\nContent-Length: 68\r\n\r\n{\"error\":\"upgrade required\",\"message\":\"use HTTPS for this endpoint\"}")
			// Best-effort 426 response; the client may already be gone.
			_, _ = conn.Write(resp)
			conn.Close()
			continue
		}
		// Restore the peeked byte so the TLS stack sees the full ClientHello.
		return &peekConn{Conn: conn, peeked: first[:n]}, nil
	}
}

// peekConn wraps a net.Conn, prepending peeked bytes before normal reads.
type peekConn struct {
	net.Conn
	peeked []byte
}

func (c *peekConn) Read(b []byte) (int, error) {
	if len(c.peeked) > 0 {
		n := copy(b, c.peeked)
		c.peeked = c.peeked[n:]
		if n == len(b) || len(c.peeked) > 0 {
			return n, nil
		}
		m, err := c.Conn.Read(b[n:])
		return n + m, err
	}
	return c.Conn.Read(b)
}

// Shutdown gracefully shuts down the server.
func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return nil
	}
	s.running = false
	srv := s.server
	s.mu.Unlock()

	// Unsubscribe all bus-to-WebSocket forwarding goroutines to prevent leaks (Bug C6).
	s.wsSubMu.Lock()
	if s.wsBus != nil {
		for _, sub := range s.wsSubscribers {
			s.wsBus.Unsubscribe(sub)
		}
	}
	s.wsSubscribers = nil
	s.wsSubMu.Unlock()

	s.logger.Info("unified HTTP server shutting down")
	if srv != nil {
		shutdownCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
	return nil
}

// setupRoutes configures the HTTP routes.
func (s *Server) setupRoutes(mux *http.ServeMux) {
	// Health check (always available)
	mux.HandleFunc("GET /health", s.handleHealth)

	// First-run pairing handshake (optional, loopback-only, exempt from
	// bearer auth — the one-time pairing code is the credential). When no
	// PairingService is wired the routes do not exist at all.
	if s.pairing != nil {
		mux.HandleFunc("GET /api/v1/pair/status", s.pairing.handleStatus)
		mux.HandleFunc("POST /api/v1/pair/exchange", s.pairing.handleExchange)
	}
	// Kanban browser pairing (follow-up gap: literal mux hook). Armed
	// only when the daemon's kanban pairing store exists
	// ([kanban].enabled); the middleware intercepts this path after the
	// rate limiter and before bearer auth — the single-use code IS the
	// credential (precedent posture, kanban_pairing.go header).
	if s.kanbanPairing != nil {
		// Literal path (mirrors the pairing precedent) so the
		// connectivity-graph generator sees the route; the const is
		// pinned-equal in kanban_pairing_test.go.
		mux.HandleFunc("POST /kanban/pair/exchange", s.kanbanPairing.ServeHTTP)
	}

	if s.config.RESTEnabled {
		s.setupRESTRoutes(mux)
	}

	// WebSocket endpoint (if enabled)
	if s.wsHub != nil {
		mux.HandleFunc(fmt.Sprintf("GET %s", s.wsPath), s.handleWebSocket)
	}

	// Notification endpoints (if enabled)
	if s.notifHandler != nil {
		mux.HandleFunc("/ws/notifications", s.notifHandler.ServeWebSocket)
		mux.HandleFunc("/api/v1/notifications", s.notifHandler.ServeHTTP)
	}

	// MCP over HTTP+SSE endpoints (if enabled)
	if s.mcpServices != nil {
		mux.HandleFunc(fmt.Sprintf("POST %s", s.mcpPath), s.handleMCPPost)
		mux.HandleFunc(fmt.Sprintf("GET %s/sse", s.mcpPath), s.handleMCPSSE)
	}

	// Slack interaction callback (hitl notifications leaf 01): registered
	// only when the daemon wired the handler (channel enabled).
	s.RegisterSlackInteractions(mux)
}

// setupRESTRoutes registers all /api/v1/* REST API endpoints.
func (s *Server) setupRESTRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/health", s.handleHealth)

	// Capability surface: the daemon's own per-tool availability answer for
	// the Flutter tools directory (capabilities.go).
	mux.HandleFunc("GET /api/v1/capabilities", s.handleCapabilities)

	// Setup endpoints (setup-onboarding C4/C5): all authorize via
	// RequireSetupAdmin and delegate to services.SetupService.
	mux.HandleFunc("GET /api/v1/setup/status", s.handleSetupStatus)
	mux.HandleFunc("GET /api/v1/setup/catalog", s.handleSetupCatalog)
	mux.HandleFunc("POST /api/v1/setup/plan", s.handleSetupPlan)
	mux.HandleFunc("POST /api/v1/setup/apply", s.handleSetupApply)
	mux.HandleFunc("GET /api/v1/setup/runs/{id}", s.handleSetupRun)
	mux.HandleFunc("POST /api/v1/setup/verify", s.handleSetupVerify)
	// Setup credentials (write-only) and local-plane device pairing/roster.
	mux.HandleFunc("GET /api/v1/setup/credentials/{provider}", s.handleSetupCredentialGet)
	mux.HandleFunc("PUT /api/v1/setup/credentials/{provider}", s.handleSetupCredentialPut)
	mux.HandleFunc("DELETE /api/v1/setup/credentials/{provider}", s.handleSetupCredentialDelete)
	mux.HandleFunc("POST /api/v1/setup/pair/code", s.handleSetupPairCode)
	mux.HandleFunc("POST /api/v1/setup/pair/exchange", s.handleSetupPairExchange)
	mux.HandleFunc("GET /api/v1/setup/devices", s.handleSetupDevices)
	mux.HandleFunc("DELETE /api/v1/setup/devices/{id}", s.handleSetupDeviceRevoke)

	// Config endpoints
	mux.HandleFunc("GET /api/v1/config/client", s.handleGetClientConfig)
	mux.HandleFunc("POST /api/v1/config/client", s.handleSaveClientConfig)
	mux.HandleFunc("PATCH /api/v1/config/client", s.handleClientConfigPatch)
	mux.HandleFunc("GET /api/v1/config/ui-state", s.handleGetUIState)
	mux.HandleFunc("PUT /api/v1/config/ui-state", s.handleSaveUIState)
	mux.HandleFunc("GET /api/v1/config/models", s.handleGetModelsConfig)
	mux.HandleFunc("POST /api/v1/config/models", s.handleSaveModelsConfig)
	mux.HandleFunc("GET /api/v1/config/models/structured", s.handleGetModelsStructured)
	mux.HandleFunc("PUT /api/v1/config/models/structured", s.handlePutModelsStructured)
	mux.HandleFunc("GET /api/v1/config/menubar", s.handleGetMenubarConfig)
	mux.HandleFunc("POST /api/v1/config/menubar", s.handleSaveMenubarConfig)
	mux.HandleFunc("POST /api/v1/config/normalize", s.handleNormalizeConfig)
	mux.HandleFunc("GET /api/v1/config/orchestrator", s.handleGetOrchestratorConfig)
	mux.HandleFunc("PUT /api/v1/config/orchestrator", s.handlePutOrchestratorConfig)
	mux.HandleFunc("GET /api/v1/config/agents", s.handleListAgents)
	mux.HandleFunc("GET /api/v1/config/agents/{id}", s.handleGetAgent)
	mux.HandleFunc("POST /api/v1/config/agents/{id}", s.handleSaveAgent)
	mux.HandleFunc("DELETE /api/v1/config/agents/{id}", s.handleDeleteAgent)

	// Theme endpoints (user variants in <MEEPT_HOME>/theme.json5)
	mux.HandleFunc("GET /api/v1/themes", s.handleThemesGet)
	mux.HandleFunc("POST /api/v1/themes", s.handleThemesPost)

	// Daemon control
	mux.HandleFunc("GET /api/v1/daemon/status", s.handleDaemonStatus)
	mux.HandleFunc("POST /api/v1/daemon/restart", s.handleDaemonRestart)
	mux.HandleFunc("POST /api/v1/daemon/start", s.handleDaemonStart)
	mux.HandleFunc("POST /api/v1/daemon/stop", s.handleDaemonStop)

	// Model endpoints
	mux.HandleFunc("GET /api/v1/models", s.handleModelsList)
	mux.HandleFunc("GET /api/v1/models/providers", s.handleModelsProviders)
	mux.HandleFunc("GET /api/v1/models/default", s.handleModelsGetDefault)
	mux.HandleFunc("POST /api/v1/models/default", s.handleModelsSetDefault)
	mux.HandleFunc("DELETE /api/v1/models/{provider}/{model}", s.handleModelsRemove)
	mux.HandleFunc("GET /api/v1/models/credentials/{provider}", s.handleModelsGetCredential)
	mux.HandleFunc("POST /api/v1/models/credentials/{provider}", s.handleModelsSetCredential)
	mux.HandleFunc("DELETE /api/v1/models/credentials/{provider}", s.handleModelsDeleteCredential)

	// Metrics
	mux.HandleFunc("GET /api/v1/metrics/live", s.handleLiveMetrics)
	mux.HandleFunc("GET /api/v1/metrics/historical", s.handleHistoricalMetrics)
	mux.HandleFunc("GET /api/v1/metrics/reviews", s.handleReviewsMetrics)
	mux.HandleFunc("GET /api/v1/metrics/toolsets/{hash}", s.handleToolsetGet)
	mux.HandleFunc("GET /api/v1/metrics/stream", s.handleMetricsStream)
	mux.HandleFunc("GET /api/v1/metrics/rate-limits", s.handleRateLimitSummary)
	mux.HandleFunc("GET /api/v1/cluster/metrics", s.handleClusterMetrics)

	// Main daemon config (meept.json5): read + loopback-only write
	mux.HandleFunc("GET /api/v1/config/main", s.handleGetMainConfig)
	mux.HandleFunc("POST /api/v1/config/main", s.handleSaveMainConfig)

	// Runtime management endpoints
	mux.HandleFunc("GET /api/v1/runtime/status", s.handleRuntimeStatus)
	mux.HandleFunc("GET /api/v1/runtime/status/{provider}", s.handleRuntimeStatusProvider)
	mux.HandleFunc("POST /api/v1/runtime/start/{provider}", s.handleRuntimeStart)
	mux.HandleFunc("POST /api/v1/runtime/stop/{provider}", s.handleRuntimeStop)
	mux.HandleFunc("POST /api/v1/runtime/restart/{provider}", s.handleRuntimeRestart)

	// Chat endpoints
	mux.HandleFunc("POST /api/v1/chat", s.handleChat)
	mux.HandleFunc("POST /api/v1/chat/submit", s.handleChatSubmit)
	mux.HandleFunc("GET /api/v1/chat/stream", s.handleChatStream)
	mux.HandleFunc("GET /api/v1/chat/queue/{id}", s.handleChatQueueStatus)
	mux.HandleFunc("POST /api/v1/chat/with-agent", s.handleChatWithAgent)
	mux.HandleFunc("POST /api/v1/chat/steer", s.handleChatSteer)
	mux.HandleFunc("POST /api/v1/chat/steer-explicit", s.handleChatSteerExplicit)
	mux.HandleFunc("POST /api/v1/chat/followup", s.handleChatFollowUp)

	// Upload endpoints
	mux.HandleFunc("POST /api/v1/uploads", s.handleUploadCreate)
	mux.HandleFunc("GET /api/v1/uploads/{id}", s.handleUploadGet)
	mux.HandleFunc("GET /api/v1/uploads/{id}/metadata", s.handleUploadMetadata)
	mux.HandleFunc("DELETE /api/v1/uploads/{id}", s.handleUploadDelete)

	// Memory endpoints
	mux.HandleFunc("POST /api/v1/memory/query", s.handleMemoryQuery)
	mux.HandleFunc("GET /api/v1/memory/recent", s.handleMemoryRecent)
	mux.HandleFunc("POST /api/v1/memory/export", s.handleMemoryExport)
	mux.HandleFunc("GET /api/v1/memory/facts", s.handleMemoryFacts)

	// Memory Vector endpoints
	mux.HandleFunc("POST /api/v1/memory/vector/search", s.handleMemoryVectorSearch)
	mux.HandleFunc("POST /api/v1/memory/vector/store", s.handleMemoryVectorStore)
	mux.HandleFunc("DELETE /api/v1/memory/vector/{id}", s.handleMemoryVectorDelete)
	mux.HandleFunc("GET /api/v1/memory/vector/stats", s.handleMemoryVectorStats)

	// Queue endpoints
	mux.HandleFunc("POST /api/v1/queue/jobs", s.handleQueueEnqueue)
	mux.HandleFunc("GET /api/v1/queue/jobs", s.handleQueueList)
	mux.HandleFunc("GET /api/v1/queue/jobs/{id}", s.handleQueueGet)
	mux.HandleFunc("POST /api/v1/queue/jobs/{id}/claim", s.handleQueueClaim)
	mux.HandleFunc("POST /api/v1/queue/jobs/{id}/complete", s.handleQueueComplete)
	mux.HandleFunc("POST /api/v1/queue/jobs/{id}/fail", s.handleQueueFail)
	mux.HandleFunc("POST /api/v1/queue/jobs/{id}/retry", s.handleQueueRetry)
	mux.HandleFunc("GET /api/v1/queue/stats", s.handleQueueStats)
	// Queue steering/follow-up convenience aliases
	mux.HandleFunc("POST /api/v1/queue/steer", s.handleQueueSteerRoute)
	mux.HandleFunc("POST /api/v1/queue/followup", s.handleQueueFollowUpRoute)
	mux.HandleFunc("GET /api/v1/queue/status/{id}", s.handleQueueStatusRoute)

	// Task endpoints
	mux.HandleFunc("POST /api/v1/tasks", s.handleTaskCreate)
	mux.HandleFunc("GET /api/v1/tasks", s.handleTaskList)
	mux.HandleFunc("GET /api/v1/tasks/{id}", s.handleTaskGet)
	mux.HandleFunc("PUT /api/v1/tasks/{id}", s.handleTaskUpdate)
	mux.HandleFunc("DELETE /api/v1/tasks/{id}", s.handleTaskDelete)
	mux.HandleFunc("POST /api/v1/tasks/{id}/cancel", s.handleTaskCancel)
	// C2 HTTP twins (01-safety leaf 01): same TaskApprovalHandler seams as
	// the task.approve / task.reject RPC methods, via rpcCall.
	mux.HandleFunc("POST /api/v1/tasks/{id}/approve", s.handleTaskApprove)
	mux.HandleFunc("POST /api/v1/tasks/{id}/reject", s.handleTaskReject)
	// plan.draft / plan.seal HTTP twins (06-planning leaf 02 T2): the GUI
	// seal surface drives the same RPC seams via rpcCall; seal is only
	// ever an explicit POST (never auto-sealed by a GET).
	mux.HandleFunc("GET /api/v1/tasks/{id}/draft", s.handleTaskDraft)
	mux.HandleFunc("POST /api/v1/tasks/{id}/seal", s.handleTaskSeal)
	mux.HandleFunc("GET /api/v1/tasks/{id}/steps", s.handleTaskSteps)
	mux.HandleFunc("GET /api/v1/tasks/steps/{step_id}/tool-calls", s.handleStepToolCalls)
	mux.HandleFunc("POST /api/v1/tasks/{id}/link-session", s.handleTaskLinkSession)
	mux.HandleFunc("POST /api/v1/tasks/{id}/unlink-session", s.handleTaskUnlinkSession)

	// Activity endpoints (leaf 04 T1)
	mux.HandleFunc("GET /api/v1/activity", s.handleActivityQuery)
	mux.HandleFunc("GET /api/v1/activity/recent", s.handleActivityRecent)
	mux.HandleFunc("GET /api/v1/activity/overview", s.handleActivityOverview)
	mux.HandleFunc("GET /api/v1/activity/findings", s.handleActivityFindings)
	mux.HandleFunc("GET /api/v1/agents/{id}/review", s.handleAgentsReview)

	// Execution-run history (issue #160 follow-up): durable, poll-based
	// runs + per-agent token histogram; roster bridge for active counts.
	mux.HandleFunc("GET /api/v1/executions", s.handleExecutionRuns)
	mux.HandleFunc("GET /api/v1/executions/histogram", s.handleExecutionHistogram)
	mux.HandleFunc("GET /api/v1/agents/roster", s.handleAgentsRoster)

	// Intake status endpoint (issue #109 GUI parity; bridge to the
	// intake.status RPC, read-only, no params).
	mux.HandleFunc("GET /api/v1/intake/status", s.handleIntakeStatus)

	// Session endpoints
	mux.HandleFunc("POST /api/v1/sessions", s.handleSessionCreate)
	mux.HandleFunc("GET /api/v1/sessions", s.handleSessionList)
	mux.HandleFunc("GET /api/v1/sessions/most-recent", s.handleSessionMostRecent)
	mux.HandleFunc("GET /api/v1/sessions/designated", s.handleSessionsDesignated)
	mux.HandleFunc("PUT /api/v1/sessions/designated/{id}", s.handleSessionDesignatedAcknowledge)
	mux.HandleFunc("GET /api/v1/sessions/{id}", s.handleSessionGet)
	mux.HandleFunc("PATCH /api/v1/sessions/{id}", s.handleSessionArchive)
	mux.HandleFunc("DELETE /api/v1/sessions/{id}", s.handleSessionDelete)
	mux.HandleFunc("POST /api/v1/sessions/{id}/attach", s.handleSessionAttach)
	mux.HandleFunc("POST /api/v1/sessions/{id}/detach", s.handleSessionDetach)
	mux.HandleFunc("POST /api/v1/sessions/{id}/resume", s.handleSessionResume)
	mux.HandleFunc("POST /api/v1/sessions/{id}/branch", s.handleSessionBranch)
	mux.HandleFunc("GET /api/v1/sessions/{id}/branches", s.handleSessionBranches)
	mux.HandleFunc("POST /api/v1/sessions/{id}/fork", s.handleSessionFork)
	mux.HandleFunc("GET /api/v1/sessions/{id}/tree", s.handleSessionTree)
	mux.HandleFunc("GET /api/v1/sessions/{id}/lineage", s.handleSessionLineage)
	mux.HandleFunc("GET /api/v1/sessions/{id}/export", s.handleSessionExport)
	mux.HandleFunc("GET /api/v1/sessions/{id}/messages", s.handleSessionMessages)
	mux.HandleFunc("POST /api/v1/sessions/{id}/compact", s.handleSessionCompact)
	mux.HandleFunc("GET /api/v1/sessions/{id}/designation", s.handleSessionDesignationGet)
	mux.HandleFunc("POST /api/v1/sessions/{id}/acknowledge", s.handleSessionAcknowledge)
	// Dispatch-trace bridge (09-cli-affordances task 6): same
	// session.dispatch_trace RPC the TUI sessions view (key `t`) and the
	// CLI `meept session trace` drive, via rpcCall.
	mux.HandleFunc("GET /api/v1/sessions/{id}/trace", s.handleSessionTrace)
	// C5 name alias (05-navigation contract): the GUI (sdk_client.dart
	// getDispatchTrace) and e2e/suites/dispatch-trace pin the
	// dispatch-trace spelling of the same route. Same handler, two names.
	mux.HandleFunc("GET /api/v1/sessions/{id}/dispatch-trace", s.handleSessionTrace)

	// Session collection endpoints (session-collections C4): named retention
	// groups over sessions; handlers live in collections_handlers.go.
	mux.HandleFunc("GET /api/v1/session-collections", s.handleSessionCollectionList)
	mux.HandleFunc("POST /api/v1/session-collections", s.handleSessionCollectionCreate)
	mux.HandleFunc("GET /api/v1/session-collections/{id}", s.handleSessionCollectionGet)
	mux.HandleFunc("PATCH /api/v1/session-collections/{id}", s.handleSessionCollectionUpdate)
	mux.HandleFunc("DELETE /api/v1/session-collections/{id}", s.handleSessionCollectionDelete)
	mux.HandleFunc("POST /api/v1/session-collections/{id}/members", s.handleSessionCollectionAddMember)
	mux.HandleFunc("DELETE /api/v1/session-collections/{id}/members/{session_id}", s.handleSessionCollectionRemoveMember)

	// Change review endpoints (containment leaf 07): pending changes staged
	// by write tools for human review, and the journal of applied changes.
	mux.HandleFunc("GET /api/v1/sessions/{sid}/pending-changes", s.handleListPendingChanges)
	mux.HandleFunc("POST /api/v1/pending-changes/{id}/accept", s.handleAcceptPendingChange)
	mux.HandleFunc("POST /api/v1/pending-changes/{id}/reject", s.handleRejectPendingChange)
	mux.HandleFunc("GET /api/v1/changes/journal", s.handleListJournal)
	mux.HandleFunc("POST /api/v1/changes/journal/{id}/revert", s.handleRevertJournalEntry)

	// Worker endpoints
	mux.HandleFunc("GET /api/v1/workers", s.handleWorkerList)
	mux.HandleFunc("GET /api/v1/workers/stats", s.handleWorkerStats)
	mux.HandleFunc("POST /api/v1/workers", s.handleWorkerAdd)
	mux.HandleFunc("DELETE /api/v1/workers/{id}", s.handleWorkerRemove)
	mux.HandleFunc("POST /api/v1/workers/scale", s.handleWorkerScale)

	// Skills endpoints
	mux.HandleFunc("GET /api/v1/skills", s.handleSkillsList)
	mux.HandleFunc("GET /api/v1/skills/{slug}", s.handleSkillsGet)
	mux.HandleFunc("POST /api/v1/skills/{slug}/execute", s.handleSkillsExecute)

	// Skills lifecycle endpoints (dispatched via rpcCall to skills.* handlers)
	if s.rpcCall != nil {
		mux.HandleFunc("GET /api/v1/skills/stats", s.handleSkillsStats)
		mux.HandleFunc("GET /api/v1/skills/{slug}/history", s.handleSkillsHistory)
		mux.HandleFunc("POST /api/v1/skills/{slug}/archive", s.handleSkillsArchive)
		mux.HandleFunc("POST /api/v1/skills/{slug}/restore", s.handleSkillsRestore)
		mux.HandleFunc("POST /api/v1/skills/evolve", s.handleSkillsEvolve)
	}

	// Template endpoints
	mux.HandleFunc("GET /api/v1/templates", s.handleTemplatesList)
	mux.HandleFunc("GET /api/v1/templates/{name}", s.handleTemplatesGet)
	mux.HandleFunc("POST /api/v1/templates/{name}/invoke", s.handleTemplatesInvoke)
	mux.HandleFunc("DELETE /api/v1/templates/{name}", s.handleTemplatesClear)

	// Self-improve endpoints
	mux.HandleFunc("GET /api/v1/selfimprove/status", s.handleSelfImproveStatus)
	mux.HandleFunc("POST /api/v1/selfimprove/trigger", s.handleSelfImproveTrigger)
	mux.HandleFunc("POST /api/v1/selfimprove/analyze", s.handleSelfImproveAnalyze)
	mux.HandleFunc("POST /api/v1/selfimprove/generate", s.handleSelfImproveGenerate)
	mux.HandleFunc("POST /api/v1/selfimprove/validate", s.handleSelfImproveValidate)
	mux.HandleFunc("POST /api/v1/selfimprove/apply", s.handleSelfImproveApply)
	mux.HandleFunc("POST /api/v1/selfimprove/reject", s.handleSelfImproveReject)

	// Cache endpoints
	mux.HandleFunc("GET /api/v1/cache/stats", s.handleCacheStats)
	mux.HandleFunc("POST /api/v1/cache/clear", s.handleCacheClear)
	mux.HandleFunc("POST /api/v1/cache/invalidate", s.handleCacheInvalidate)
	mux.HandleFunc("GET /api/v1/cache/inspect", s.handleCacheInspect)

	// Security endpoints
	mux.HandleFunc("POST /api/v1/security/check", s.handleSecurityCheck)

	// Scheduler endpoints
	mux.HandleFunc("GET /api/v1/scheduler/jobs", s.handleSchedulerListJobs)
	mux.HandleFunc("POST /api/v1/scheduler/jobs", s.handleSchedulerAddJob)
	mux.HandleFunc("DELETE /api/v1/scheduler/jobs/{id}", s.handleSchedulerRemoveJob)
	mux.HandleFunc("POST /api/v1/scheduler/jobs/{id}/enable", s.handleSchedulerEnableJob)
	mux.HandleFunc("POST /api/v1/scheduler/jobs/{id}/pause", s.handleSchedulerPauseJob)
	mux.HandleFunc("POST /api/v1/scheduler/jobs/{id}/resume", s.handleSchedulerResumeJob)
	mux.HandleFunc("GET /api/v1/scheduler/jobs/{id}", s.handleSchedulerGetJob)
	mux.HandleFunc("POST /api/v1/scheduler/jobs/{id}/run", s.handleSchedulerRunJob)
	mux.HandleFunc("GET /api/v1/scheduler/jobs/{id}/history", s.handleSchedulerJobHistory)

	// Calendar endpoints
	mux.HandleFunc("GET /api/v1/calendar/events", s.handleCalendarList)
	mux.HandleFunc("GET /api/v1/calendar/events/{id}", s.handleCalendarGet)
	mux.HandleFunc("POST /api/v1/calendar/events", s.handleCalendarCreate)
	mux.HandleFunc("PUT /api/v1/calendar/events/{id}", s.handleCalendarUpdate)
	mux.HandleFunc("DELETE /api/v1/calendar/events/{id}", s.handleCalendarDelete)
	mux.HandleFunc("GET /api/v1/calendar/today", s.handleCalendarToday)
	mux.HandleFunc("GET /api/v1/calendar/upcoming", s.handleCalendarUpcoming)
	mux.HandleFunc("POST /api/v1/calendar/quickadd", s.handleCalendarQuickAdd)

	// Terminal endpoints
	mux.HandleFunc("GET /api/v1/terminal/history", s.handleTerminalHistory)
	mux.HandleFunc("POST /api/v1/terminal/exec", s.handleTerminalExec)
	mux.HandleFunc("GET /api/v1/terminal/sessions", s.handleTerminalSessions)
	mux.HandleFunc("POST /api/v1/terminal/clear", s.handleTerminalClear)

	// Reasoning endpoints (require RPC wiring)
	if s.rpcCall != nil {
		mux.HandleFunc("GET /api/v1/reasoning/tiers", s.handleReasoningListTiers)
		mux.HandleFunc("GET /api/v1/reasoning/budgets", s.handleReasoningGetBudgets)
		mux.HandleFunc("POST /api/v1/reasoning/budgets", s.handleReasoningSetBudgets)
		mux.HandleFunc("GET /api/v1/reasoning/agents", s.handleReasoningListAgents)
	}

	// Notification (DND) endpoints
	if s.rpcCall != nil {
		mux.HandleFunc("GET /api/v1/notifications/dnd", s.handleNotificationsGetDND)
		mux.HandleFunc("POST /api/v1/notifications/dnd", s.handleNotificationsSetDND)
	}

	// Bus endpoints
	if s.rpcCall != nil {
		mux.HandleFunc("POST /api/v1/bus/call", s.handleBusCall)
	}
	mux.HandleFunc("POST /api/v1/bus/publish", s.handleBusPublish)
	mux.HandleFunc("GET /api/v1/bus/stats", s.handleBusStats)

	// Agent state endpoint
	mux.HandleFunc("GET /api/v1/sessions/{id}/state", s.handleGetAgentState)

	// Hierarchical budget status endpoint
	mux.HandleFunc("GET /api/v1/sessions/{id}/budget", s.handleGetBudgetStatus)

	// Firewall stats endpoint
	mux.HandleFunc("GET /api/v1/metrics/firewall", s.handleFirewallStats)

	// Project endpoints
	mux.HandleFunc("GET /api/v1/projects", s.handleProjectList)

	// Filesystem browse endpoint (daemon-side directory listing for remote clients)
	mux.HandleFunc("GET /api/v1/filesystem/browse", s.handleFilesystemBrowse)
	mux.HandleFunc("GET /api/v1/projects/{id}", s.handleProjectGet)
	mux.HandleFunc("POST /api/v1/projects", s.handleProjectRegister)
	mux.HandleFunc("DELETE /api/v1/projects/{id}", s.handleProjectUnregister)
	mux.HandleFunc("POST /api/v1/projects/{id}/sync", s.handleProjectSync)
	mux.HandleFunc("GET /api/v1/projects/{id}/status", s.handleProjectStatus)
	mux.HandleFunc("GET /api/v1/projects/{id}/branches", s.handleProjectBranches)
	mux.HandleFunc("POST /api/v1/projects/{id}/checkout", s.handleProjectCheckout)
	mux.HandleFunc("POST /api/v1/projects/{id}/rename", s.handleProjectRename)
	mux.HandleFunc("POST /api/v1/projects/{id}/rebind", s.handleProjectRebind)
	mux.HandleFunc("POST /api/v1/projects/mkdir", s.handleProjectMkdir)
	mux.HandleFunc("GET /api/v1/projects/{id}/missions", s.handleProjectMissions)
	mux.HandleFunc("GET /api/v1/missions", s.handleMissionsAll)
	mux.HandleFunc("GET /api/v1/attention", s.handleAttentionList)
	mux.HandleFunc("POST /api/v1/projects/detect", s.handleProjectDetect)

	// Search endpoint
	mux.HandleFunc("POST /api/v1/search", s.handleSearch)
	mux.HandleFunc("POST /api/v1/search/semantic", s.handleSearchSemantic)

	// Plan endpoints
	mux.HandleFunc("GET /api/v1/plans", s.handlePlanList)
	mux.HandleFunc("GET /api/v1/usage/rollup", s.handleUsageRollup)
	mux.HandleFunc("GET /api/v1/usage/session/{id}", s.handleUsageSession)
	mux.HandleFunc("POST /api/v1/plans", s.handlePlanCreate)
	mux.HandleFunc("GET /api/v1/plans/{id}", s.handlePlanGet)
	mux.HandleFunc("GET /api/v1/plans/{id}/phases", s.handlePlanPhases)
	mux.HandleFunc("GET /api/v1/plans/{id}/handoffs", s.handlePlanHandoffs)
	mux.HandleFunc("POST /api/v1/plans/{id}/approve", s.handlePlanApprove)
	mux.HandleFunc("POST /api/v1/plans/{id}/reject", s.handlePlanReject)
	mux.HandleFunc("POST /api/v1/plans/{id}/confirm", s.handlePlanConfirm)
	mux.HandleFunc("POST /api/v1/plans/{id}/revise", s.handlePlanRevise)
	mux.HandleFunc("GET /api/v1/sessions/{id}/plans", s.handleSessionPlans)

	// Skill UI endpoint
	mux.HandleFunc("GET /api/v1/skills/{slug}/ui", s.handleSkillUI)

	// AI Employee (agents) endpoints under /api/v1/agents/*.
	// Routes inherit the server's auth middleware. All dispatch through
	// rpcCall to the agents.* RPC handlers registered by the employee
	// package (spec lines 508-524).
	if s.agentAPIHandler != nil {
		s.agentAPIHandler.RegisterRoutes(mux)
	}
	if s.webhookRoute != nil {
		s.webhookRoute(mux)
	}
	// Intake webhook source bridge (HI-6, leaf 15): POST
	// /api/v1/intake/events, mounted on the protected mux so the route
	// inherits the rate-limit + auth chain (no provider-signature
	// exemption — operator/GUI posts authenticate with the bearer key).
	if s.intakeWebhookRoute != nil {
		s.intakeWebhookRoute(mux)
	}

	// PTY session endpoints (optional, depends on WithPTY option)
	if s.ptyHandler != nil {
		s.ptyHandler.RegisterRoutes(mux)
	}

	// User instructions endpoints (optional, depends on WithInstructions option)
	if s.instructionsHandler != nil {
		s.instructionsHandler.RegisterRoutes(mux)
	}

	// Eval run endpoints (optional, depends on WithEval option)
	if s.evalHandler != nil {
		s.evalHandler.RegisterRoutes(mux)
	}

	// MCP server management endpoints (mcp.list + mcp.set_enabled + CRUD).
	// Dispatched via rpcCall so the MCPManager has a single owner.
	if s.rpcCall != nil {
		mux.HandleFunc("GET /api/v1/mcp/servers", s.handleMCPServersList)
		mux.HandleFunc("POST /api/v1/mcp/servers", s.handleMCPServersCreate)
		mux.HandleFunc("PUT /api/v1/mcp/servers/{name}", s.handleMCPServerUpdate)
		mux.HandleFunc("DELETE /api/v1/mcp/servers/{name}", s.handleMCPServerDelete)
		mux.HandleFunc("PUT /api/v1/mcp/servers/{name}/enabled", s.handleMCPServerSetEnabled)
		mux.HandleFunc("GET /api/v1/acp/agents", s.handleACPAgentsList)
		mux.HandleFunc("GET /api/v1/acp/permissions", s.handleACPPermissionsList)
		mux.HandleFunc("POST /api/v1/acp/permissions/resolve", s.handleACPPermissionsResolve)

		// Epistemic memory endpoints (dispatched via rpcCall to memory.* handlers)
		mux.HandleFunc("POST /api/v1/memory/claims", s.handleEpistemicRetainClaim)
		mux.HandleFunc("POST /api/v1/memory/claims/{id}/promote", s.handleEpistemicPromoteClaim)
		mux.HandleFunc("POST /api/v1/memory/claims/{id}/reject", s.handleEpistemicRejectClaim)
		mux.HandleFunc("POST /api/v1/memory/decisions", s.handleEpistemicRetainDecision)
		mux.HandleFunc("POST /api/v1/memory/decisions/{id}/review", s.handleEpistemicRecordReview)
		mux.HandleFunc("POST /api/v1/memory/predictions", s.handleEpistemicRetainPrediction)
		mux.HandleFunc("POST /api/v1/memory/predictions/{id}/resolve", s.handleEpistemicMarkResolved)
		mux.HandleFunc("POST /api/v1/memory/supersede", s.handleEpistemicMarkSuperseded)
		mux.HandleFunc("GET /api/v1/memory/canonical", s.handleEpistemicFindCanonical)
		mux.HandleFunc("GET /api/v1/memory/review-queue", s.handleEpistemicReviewQueue)
		mux.HandleFunc("GET /api/v1/memory/auto-claims", s.handleEpistemicListAutoClaims)
		mux.HandleFunc("POST /api/v1/memory/auto-claims/purge", s.handleEpistemicPurgeAutoClaims)
	}

	// Compression endpoints
	if s.CompressionStatsGetter != nil {
		mux.HandleFunc("GET /api/v1/compression/stats", s.handleCompressionStats)
	}

	// Reflection proposal endpoints
	mux.HandleFunc("GET /api/v1/reflection/proposals", s.handleReflectionList)
	mux.HandleFunc("POST /api/v1/reflection/proposals/{id}/apply", s.handleReflectionApply)
	mux.HandleFunc("POST /api/v1/reflection/proposals/{id}/skip", s.handleReflectionSkip)
	mux.HandleFunc("POST /api/v1/reflection/remember", s.handleReflectionRemember)

	// Prompt template endpoints (4-tier discovery: list, get, put, delete)
	mux.HandleFunc("GET /api/v1/prompts", s.handlePromptsList)
	mux.HandleFunc("GET /api/v1/prompts/{path}", s.handlePromptsGet)
	mux.HandleFunc("PUT /api/v1/prompts/{path}", s.handlePromptsPut)
	mux.HandleFunc("DELETE /api/v1/prompts/{path}", s.handlePromptsDelete)
	mux.HandleFunc("POST /api/v1/prompts/validate", s.handlePromptsValidate)

	// Dispatch endpoints (cross-daemon task dispatch)
	mux.HandleFunc("POST /api/v1/dispatch", s.handleDispatchSubmit)
	mux.HandleFunc("GET /api/v1/dispatch/{id}/status", s.handleDispatchStatus)
	mux.HandleFunc("GET /api/v1/dispatch/{id}/results", s.handleDispatchResults)
}

// middleware applies common middleware (rate limiting, CORS, logging, auth).
func (s *Server) middleware(next http.Handler) http.Handler {
	// Create rate-limit middleware once (outside the per-request closure).
	// Defaults: 1200 req/min per identity with burst of 200; rate_limit_rpm: 0
	// means "use the default" and a NEGATIVE value disables the limiter. Bucket
	// keys are the hashed bearer credential when present, else the client IP;
	// loopback callers and health endpoints are exempted inside the middleware.
	limitPerMinute, burst := resolveRateLimit(s.config.RateLimitPerMinute, s.config.RateLimitBurst)
	rateLimitMiddleware := rateLimitMiddleware(limitPerMinute, burst, s.config.TrustXForwardedFor, s.logger)

	// Create auth middleware: multi-user store-backed validation REPLACES
	// the legacy flat-key path when an AuthStore is configured; otherwise
	// the legacy API-key list applies exactly as before.
	var authMiddleware func(http.Handler) http.Handler
	if s.config.AuthStore != nil {
		// Multi-user mode: StoreAuth replaces legacy key auth, but the
		// per-installation dev key stays valid for /api/v1/setup/* from a
		// loopback peer (setup-onboarding C5, withSetupLoopbackDevKey).
		// Every other request/path runs the unchanged StoreAuth chain.
		authMiddleware = withSetupLoopbackDevKey(NewStoreAuth(s.config.AuthStore).Middleware)
	} else if s.config.RequireAuth && len(s.config.APIKeys) > 0 {
		authMiddleware = NewAPIKeyAuth(s.config.APIKeys).Middleware
	}

	// Wrap the auth link with the failed-auth throttle: inside the rate limiter
	// (order stays rate limit → auth) so repeated auth rejections from one IP
	// short-circuit to 429 once the token-bucket budget is generous enough that
	// it no longer stops brute force.
	if authMiddleware != nil {
		authMiddleware = withAuthThrottle(authMiddleware, newFailedAuthThrottle(s.logger), s.config.TrustXForwardedFor)
	}

	// Compose the chain once: rate limit runs after CORS preflight handling
	// (OPTIONS short-circuits above before reaching it, so preflights are not
	// throttled) and before auth, so unauthenticated floods cannot reach the
	// auth path.
	handler := next
	if authMiddleware != nil {
		handler = authMiddleware(next)
	}
	handler = rateLimitMiddleware(handler)

	// The pairing handshake is exempt from bearer auth AND rate limiting:
	// its credential is the one-time pairing code, enforced inside the
	// handlers together with the loopback restriction. The exemption is
	// applied HERE (branching before the rate-limit+auth chain) so the
	// ordinary chain stays byte-identical. When pairing is not wired this
	// branch does not exist at all.
	var pairingHandler *PairingService
	if s.pairing != nil {
		pairingHandler = s.pairing
	}

	// Kanban browser pairing: EXEMPT from bearer auth (the one-time code
	// is the credential, same lane shape as the dev-key precedent) but
	// NOT from the rate limiter — kanban codes are ~40 bits vs the dev
	// key code's 48, and this route hands out board grants, so brute-
	// force throttling stays on. Built once outside the closure; nil
	// when the subsystem is disabled (byte-identical chain).
	var kanbanPairHandler http.Handler
	if s.kanbanPairing != nil {
		kanbanPairHandler = rateLimitMiddleware(s.kanbanPairing)
	}

	// Webhook early-dispatch branches (slack / voice / messaging) below are
	// bearer-auth exempt but MUST carry the rate limiter (bughunt H3/A1-3):
	// they used to dispatch the raw handlers and return before `handler`,
	// so the comments claiming "Rate limiting still applies" were false —
	// unauthenticated floods reached the HMAC/Ed25519 verification at full
	// speed. Wrap each at compose time (kanbanPairHandler precedent); nil
	// when the subsystem is disabled, so the branch does not exist at all.
	var slackInteractionHandler http.Handler
	if s.slackInteractions != nil {
		slackInteractionHandler = rateLimitMiddleware(s.slackInteractions)
	}
	var voiceRouteHandler http.Handler
	if s.voiceRoutes != nil {
		voiceRouteHandler = rateLimitMiddleware(http.HandlerFunc(s.voiceRoutes.serveVoiceRoute))
	}
	var messagingRouteHandler http.Handler
	if s.messagingRoutes != nil {
		messagingRouteHandler = rateLimitMiddleware(http.HandlerFunc(s.messagingRoutes.serveMessagingRoute))
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		// CORS headers
		if s.config.EnableCORS {
			origin := r.Header.Get("Origin")
			// Never emit wildcard. Echo localhost origins only to prevent
			// cross-origin access (both authenticated and non-authenticated modes).
			if origin == "" || isLocalOrigin(origin) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				if origin != "" {
					w.Header().Set("Access-Control-Allow-Credentials", "true")
				}
			}
			// PATCH is required by the browser GUI: client config writes use
			// PATCH /api/v1/config/client (merge-patch), and a Chrome/flutter
			// web build behind a localhost origin gets blocked in preflight
			// when PATCH is missing from this list.
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Requested-With")
			w.Header().Set("Access-Control-Expose-Headers", "X-Request-ID")
			w.Header().Set("Vary", "Origin") // D13: Prevent cache poisoning via CDN/proxy

			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusOK)
				return
			}
		}

		// Wrap response writer to capture status code
		lrw := &loggingResponseWriter{ResponseWriter: w, statusCode: http.StatusOK}

		if pairingHandler != nil && strings.HasPrefix(r.URL.Path, pairingPathPrefix) {
			// Loopback-only pairing handshake: no bearer auth, no rate
			// limit (the one-time code + single-use consumption bound the
			// risk; remote callers are rejected inside the handlers).
			pairingHandler.ServeHTTPForPath(lrw, r)
			return
		}

		if s.config.RESTEnabled && r.Method == http.MethodPost && r.URL.Path == setupPairExchangePath {
			// Setup device pairing exchange: the ONE unauthenticated setup
			// route (the one-time code is the credential). Dispatched
			// BEFORE the auth middleware; loopback-only enforcement and the
			// per-peer rate limiter live INSIDE the handler.
			s.handleSetupPairExchange(lrw, r)
			return
		}

		if kanbanPairHandler != nil && r.URL.Path == KanbanPairExchangePath {
			// Kanban browser pairing: rate-limited through its OWN
			// per-IP bucket (a second limiter instance at the same
			// limit/burst — pairing traffic cannot spend the general
			// bucket and normal traffic cannot starve pairing), bearer-
			// auth exempt (the one-time code is the credential), loop-
			// back enforced INSIDE the handler. POST-only is the
			// handler's own check.
			kanbanPairHandler.ServeHTTP(lrw, r)
			return
		}

		if slackInteractionHandler != nil && r.Method == http.MethodPost && r.URL.Path == "/api/v1/slack/interactions" {
			// Slack interaction callback: Slack cannot present a bearer
			// API key, so the credential is the verified v0 request
			// signature + allowed_user_ids check enforced INSIDE the
			// handler (research-notes.md A.1/A.2). Rate limiting applies
			// via the wrapper (bughunt H3/A1-3: the raw dispatch skipped
			// the limiter the comment promised).
			slackInteractionHandler.ServeHTTP(lrw, r)
			return
		}

		if voiceRouteHandler != nil && s.voiceRoutes.HandlesPath(r.URL.Path) {
			// Telnyx voice endpoints (leaf 10): Telnyx cannot present a
			// bearer API key, so the credential is the mandatory Ed25519
			// signature verified INSIDE the handlers (webhook body /
			// stream_url). Never signature-optional: an unset public key
			// fail-closes to 503 inside the handlers. Rate limiting
			// applies via the wrapper (bughunt H3/A1-3).
			voiceRouteHandler.ServeHTTP(lrw, r)
			return
		}

		if messagingRouteHandler != nil && s.messagingRoutes.HandlesPath(r.URL.Path) {
			// Telnyx SMS messaging webhook (contact-channels leaf 12):
			// same posture - the mandatory Ed25519 signature verified
			// inside the handler is the credential; a bad signature is a
			// 401 before the body is parsed. Rate limiting applies via
			// the wrapper (bughunt H3/A1-3).
			messagingRouteHandler.ServeHTTP(lrw, r)
			return
		}

		handler.ServeHTTP(lrw, r)

		duration := time.Since(start)

		// Log client connections and errors for observability.
		switch {
		case lrw.statusCode >= 400:
			// Log all errors at Warn level for diagnosis.
			s.logger.Warn("HTTP error response",
				"method", r.Method,
				"path", r.URL.Path,
				"status", lrw.statusCode,
				"remote", r.RemoteAddr,
				"duration", duration)
		default:
			s.logger.Debug("HTTP request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", lrw.statusCode,
				"duration", duration)
		}
	})
}

// loggingResponseWriter wraps http.ResponseWriter to capture the status code.
// It delegates http.Hijacker and http.Flusher to the underlying writer so
// that WebSocket upgrade and SSE streaming work through the logging middleware.
type loggingResponseWriter struct {
	http.ResponseWriter
	statusCode int
}

func (lrw *loggingResponseWriter) WriteHeader(code int) {
	lrw.statusCode = code
	lrw.ResponseWriter.WriteHeader(code)
}

func (lrw *loggingResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hj, ok := lrw.ResponseWriter.(http.Hijacker); ok {
		return hj.Hijack()
	}
	return nil, nil, http.ErrNotSupported
}

func (lrw *loggingResponseWriter) Flush() {
	if fl, ok := lrw.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

// writeJSON writes a JSON response.
func (s *Server) writeJSON(w http.ResponseWriter, status int, data any) {
	// Gate C-5 (07-scaffolding-payload-strip): this is the ONE choke point
	// every HTTP JSON response funnels through, so task payloads leaving
	// over HTTP get the same display strip the RPC surface applies - step
	// descriptions lose the planner's session-context block + "## Your
	// Task" header, step results lose the claims/evidence or executor-
	// report envelope. StripTaskResponseSteps is shape-matched and inert on
	// every non-task payload (chat replies, session data, kanban events),
	// and the service layer's step rows come fresh from the store per
	// call, so the strip is display-only: the STORE keeps the raw text
	// for the planner. The already-clean chat card paths (which strip at
	// the loop boundary, internal/agent) are unaffected: their payloads
	// carry no task-step rows and the strip is a no-op for them.
	task.StripTaskResponseSteps(data)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		s.logger.Error("failed to encode response", "error", err)
	}
}

// writeError writes an error response.
//
// The message is lightly sanitized to avoid leaking internal Go file paths,
// package paths, and runtime stack snippets to clients. Internal messages
// like "open /Users/foo/go/src/github.com/.../file.go: permission denied"
// become "open: permission denied" so clients get actionable errors without
// learning the server's filesystem layout.
//
// Sanitization is conservative: only paths and Go package paths are stripped.
// Sentinel error messages (e.g. "job not found: foo") pass through unchanged
// because they typically contain operator-controlled IDs.
func (s *Server) writeError(w http.ResponseWriter, status int, message string) {
	s.writeJSON(w, status, map[string]string{"error": sanitizeErrMessage(message)})
}

// sanitizeErrMessage strips filesystem paths and Go package/import paths from
// error messages before sending them to HTTP clients. The regexes and the
// length cap live in internal/sanitize (issue #20), shared with
// internal/employee to end the copy-for-cycle duplication.
func sanitizeErrMessage(msg string) string {
	return sanitize.ErrMessage(msg)
}

// isLocalOrigin checks whether an Origin header value is a trusted local host.
// Empty and "null" origins are not considered local — they are spoofable by
// sandboxed browser contexts (data: URLs, sandboxed iframes) and must be
// handled explicitly by callers if non-browser clients need access.
func isLocalOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := u.Hostname()
	return slices.Contains(defaultWSOrigins, host)
}

// readJSON reads and decodes a JSON request body with a size limit.
func (s *Server) readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodySize)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid request body")
		return false
	}
	return true
}

// handleHealth handles health check requests.
func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "ok"})
}

// handleGetClientConfig handles GET /api/v1/config/client.
func (s *Server) handleGetClientConfig(w http.ResponseWriter, _ *http.Request) {
	if s.configService == nil {
		s.writeError(w, http.StatusServiceUnavailable, "config service not available")
		return
	}

	content, err := s.configService.LoadClientConfig()
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{"content": content})
}

// handleSaveClientConfig handles POST /api/v1/config/client.
func (s *Server) handleSaveClientConfig(w http.ResponseWriter, r *http.Request) {
	if s.configService == nil {
		s.writeError(w, http.StatusServiceUnavailable, "config service not available")
		return
	}

	var body struct {
		Content string `json:"content"`
	}
	if !s.readJSON(w, r, &body) {
		return
	}

	if err := s.configService.SaveClientConfig(body.Content); err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: KeySaved})
}

// handleClientConfigPatch handles PATCH /api/v1/config/client.
//
// Body: any JSON object — merged into client.json5 per RFC 7396
// (null deletes key, objects recurse, scalars/arrays replace).
// Response: 200 with the merged config as JSON.
//
// Unlike strict-field PATCH handlers, merge-patch intentionally accepts
// arbitrary keys — DisallowUnknownFields is NOT set. The whole point is
// forward-compatible partial updates.
func (s *Server) handleClientConfigPatch(w http.ResponseWriter, r *http.Request) {
	if s.configService == nil {
		s.writeError(w, http.StatusServiceUnavailable, "config service not available")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodySize)
	var patch map[string]any
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		// Distinguish "empty body" (io.EOF) from "malformed JSON" so the
		// client can tell the difference between "forgot to send a body"
		// and "sent garbage".
		if errors.Is(err, io.EOF) {
			s.writeError(w, http.StatusBadRequest, "empty body")
			return
		}
		s.writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	// Reject non-object payloads. json.Decode into a map succeeds for some
	// edge cases but the resulting map is nil for `null`, `[]`, scalars.
	if patch == nil {
		s.writeError(w, http.StatusBadRequest, "request body must be a JSON object")
		return
	}

	merged, err := s.configService.PatchClientConfig(patch)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.writeJSON(w, http.StatusOK, merged)
}

// handleGetUIState handles GET /api/v1/config/ui-state.
//
// Returns the machine-owned ui-state.json5 content (issue #299 fix A):
// {"last_view": {"tui": "...", "flutter": "..."}}. "{}" when the store is
// empty. This endpoint is the Flutter side's read path; the TUI writes the
// same file directly (same directory, MEEPT_HOME-shared).
func (s *Server) handleGetUIState(w http.ResponseWriter, _ *http.Request) {
	if s.configService == nil {
		s.writeError(w, http.StatusServiceUnavailable, "config service not available")
		return
	}

	content, err := s.configService.LoadUIState()
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{"content": content})
}

// handleSaveUIState handles PUT /api/v1/config/ui-state.
//
// Body: {"content": "<json5 text>"} — the whole state file, replaced
// atomically (last-writer-wins; the file is machine-owned volatile state,
// so blind PUT is the contract). Invalid JSON5 or a non-object root is
// rejected before any write.
func (s *Server) handleSaveUIState(w http.ResponseWriter, r *http.Request) {
	if s.configService == nil {
		s.writeError(w, http.StatusServiceUnavailable, "config service not available")
		return
	}

	var body struct {
		Content string `json:"content"`
	}
	if !s.readJSON(w, r, &body) {
		return
	}

	if err := s.configService.SaveUIState(body.Content); err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: KeySaved})
}

// handleGetModelsConfig handles GET /api/v1/config/models.
func (s *Server) handleGetModelsConfig(w http.ResponseWriter, r *http.Request) {
	if s.configService == nil {
		s.writeError(w, http.StatusServiceUnavailable, "config service not available")
		return
	}

	content, err := s.configService.LoadModelsConfig()
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{"content": content})
}

// handleSaveModelsConfig handles POST /api/v1/config/models.
func (s *Server) handleSaveModelsConfig(w http.ResponseWriter, r *http.Request) {
	if s.configService == nil {
		s.writeError(w, http.StatusServiceUnavailable, "config service not available")
		return
	}

	var body struct {
		Content string `json:"content"`
	}
	if !s.readJSON(w, r, &body) {
		return
	}

	if err := s.configService.SaveModelsConfig(body.Content); err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// models.json5 hot reload (issue #598): apply the freshly saved config to
	// the live daemon. Reload failure makes the request fail (never claim
	// success on a failed reload).
	if s.modelsReload != nil {
		if err := s.modelsReload(r.Context()); err != nil {
			s.writeError(w, http.StatusInternalServerError,
				fmt.Sprintf("models config saved but reload failed: %v", err))
			return
		}
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: KeySaved})
}

// agentsListResponse is the GET /api/v1/config/agents body.
type agentsListResponse struct {
	Agents []AgentInfo `json:"agents"`
	Count  int         `json:"count"`
}

// handleListAgents handles GET /api/v1/config/agents.
func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	if s.configService == nil {
		s.writeError(w, http.StatusServiceUnavailable, "config service not available")
		return
	}

	agents, err := s.configService.ListAgents()
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.writeJSON(w, http.StatusOK, agentsListResponse{
		Agents: agents,
		Count:  len(agents),
	})
}

// handleGetAgent handles GET /api/v1/config/agents/{id}.
func (s *Server) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	if s.configService == nil {
		s.writeError(w, http.StatusServiceUnavailable, "config service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "agent id is required")
		return
	}

	agent, err := s.configService.GetAgent(id)
	if err != nil {
		s.writeError(w, http.StatusNotFound, "agent not found: "+id)
		return
	}

	s.writeJSON(w, http.StatusOK, agent)
}

// handleSaveAgent handles POST /api/v1/config/agents/{id}.
func (s *Server) handleSaveAgent(w http.ResponseWriter, r *http.Request) {
	if s.configService == nil {
		s.writeError(w, http.StatusServiceUnavailable, "config service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "agent id is required")
		return
	}

	var agent Agent
	if !s.readJSON(w, r, &agent) {
		return
	}

	if err := s.configService.SaveAgent(id, &agent); err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: KeySaved})
}

// handleDeleteAgent handles DELETE /api/v1/config/agents/{id}.
func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	if s.configService == nil {
		s.writeError(w, http.StatusServiceUnavailable, "config service not available")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "agent id is required")
		return
	}

	if err := s.configService.DeleteAgent(id); err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "deleted"})
}

// daemonStatusResponse is the GET /api/v1/daemon/status body.
type daemonStatusResponse struct {
	Running  bool                           `json:"running"`
	PID      int                            `json:"pid"`
	Uptime   string                         `json:"uptime"`
	State    string                         `json:"state"`
	Runtimes map[string]daemonRuntimeStatus `json:"runtimes,omitempty"`
	Budget   *daemonBudgetStatus            `json:"budget,omitempty"`
}

// daemonRuntimeStatus is one provider entry in daemonStatusResponse.Runtimes.
type daemonRuntimeStatus struct {
	Running bool   `json:"running"`
	Healthy bool   `json:"healthy"`
	PID     int    `json:"pid"`
	Runtime string `json:"runtime"`
}

// daemonBudgetStatus is the budget block in daemonStatusResponse.
type daemonBudgetStatus struct {
	HourlyUsed       int     `json:"hourly_used"`
	HourlyRemaining  int     `json:"hourly_remaining"`
	DailyUsed        int     `json:"daily_used"`
	DailyRemaining   int     `json:"daily_remaining"`
	RPMCurrent       int     `json:"rpm_current"`
	RPMLimit         int     `json:"rpm_limit"`
	DailyCostUsed    float64 `json:"daily_cost_used"`
	DailyCostLimit   float64 `json:"daily_cost_limit"`
	HourlyCostUsed   float64 `json:"hourly_cost_used"`
	HourlyCostLimit  float64 `json:"hourly_cost_limit"`
	PerTaskCost      float64 `json:"per_task_cost"`
	PerSessionCost   float64 `json:"per_session_cost"`
	PerTaskBudget    int     `json:"per_task_budget"`
	PerSessionBudget int     `json:"per_session_budget"`
	WithinBudget     bool    `json:"within_budget"`
	WithinCostBudget bool    `json:"within_cost_budget"`
}

// handleDaemonStatus handles GET /api/v1/daemon/status.
func (s *Server) handleDaemonStatus(w http.ResponseWriter, r *http.Request) {
	if s.daemonCtrl == nil {
		s.writeError(w, http.StatusServiceUnavailable, "daemon controller not available")
		return
	}

	running := s.daemonCtrl.IsRunning()
	state := "offline"
	if running {
		state = "idle"
		// Check for active work via metrics
		if s.metricsService != nil {
			if liveMetrics, err := s.metricsService.GetLiveMetrics(); err == nil {
				if liveMetrics.ActiveAgents > 0 || liveMetrics.QueueDepth > 0 {
					state = "working"
				} else if liveMetrics.ModelFailovers > 0 {
					state = "error"
				}
			}
		}
	}

	status := daemonStatusResponse{
		Running: running,
		PID:     0,
		Uptime:  "",
		State:   state,
	}

	if s.daemonCtrl.IsRunning() {
		status.PID = s.daemonCtrl.PID()
		status.Uptime = s.daemonCtrl.Uptime().String()
	}

	// Add runtime health info if available
	if s.services != nil && s.services.Runtime != nil {
		if resp, err := s.services.Runtime.Status(r.Context()); err == nil && len(resp.Runtimes) > 0 {
			runtimes := make(map[string]daemonRuntimeStatus, len(resp.Runtimes))
			for _, rt := range resp.Runtimes {
				runtimes[rt.ProviderID] = daemonRuntimeStatus{
					Running: rt.Running,
					Healthy: rt.Healthy,
					PID:     rt.PID,
					Runtime: rt.Runtime,
				}
			}
			status.Runtimes = runtimes
		}
	}

	// Add budget status if a budget getter is available. The booleans are a
	// pure pass-through of the authoritative Budget.GetStatus()
	// (budget-status-consistency tree, leaf 02 — mirrors the rpc/server.go
	// leaf-01 pattern): the snapshot getter is preferred; the legacy
	// 14-value tuple is bridged through llm.LegacyTupleBudgetSnapshot so
	// the booleans keep the authoritative disabled-limits semantics (limit
	// 0 = unconstrained) without any recompute in this handler.
	if s.BudgetStatusSnapshotGetter != nil || s.BudgetStatusGetter != nil {
		var snap llm.BudgetStatusSnapshot
		if s.BudgetStatusSnapshotGetter != nil {
			snap = s.BudgetStatusSnapshotGetter()
		} else {
			hu, hr, du, dr, rc, rl, dcu, dcl, hcu, hcl, ptc, psc, ptb, psb := s.BudgetStatusGetter()
			// Mirror the rpc/server.go:635 bridge: pull the configured
			// hourly/daily token limits from the same llm.Budget the tuple
			// getter closes over (via llm.SnapshotFromStatus's source), so a
			// limited budget's booleans match the RPC surface. Zero here
			// means unwired, and stays disabled = unconstrained.
			var hl, dl int
			if s.TokenLimitGetter != nil {
				hl, dl = s.TokenLimitGetter()
			}
			snap = llm.LegacyTupleBudgetSnapshot(hu, hr, du, dr, rc, rl, dcu, dcl, hcu, hcl, ptc, psc, ptb, psb, hl, dl)
		}
		status.Budget = &daemonBudgetStatus{
			HourlyUsed:       snap.HourlyUsed,
			HourlyRemaining:  snap.HourlyRemaining,
			DailyUsed:        snap.DailyUsed,
			DailyRemaining:   snap.DailyRemaining,
			RPMCurrent:       snap.RPMCurrent,
			RPMLimit:         snap.RPMLimit,
			DailyCostUsed:    snap.DailyCostUsed,
			DailyCostLimit:   snap.DailyCostLimit,
			HourlyCostUsed:   snap.HourlyCostUsed,
			HourlyCostLimit:  snap.HourlyCostLimit,
			PerTaskCost:      snap.PerTaskCost,
			PerSessionCost:   snap.PerSessionCost,
			PerTaskBudget:    snap.PerTaskBudget,
			PerSessionBudget: snap.PerSessionBudget,
			WithinBudget:     snap.WithinBudget,
			WithinCostBudget: snap.WithinCostBudget,
		}
	}

	s.writeJSON(w, http.StatusOK, status)
}

// handleDaemonRestart handles POST /api/v1/daemon/restart.
func (s *Server) handleDaemonRestart(w http.ResponseWriter, r *http.Request) {
	if s.daemonCtrl == nil {
		s.writeError(w, http.StatusServiceUnavailable, "daemon controller not available")
		return
	}

	if err := s.daemonCtrl.Restart(r.Context()); err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: "restarted"})
}

// handleDaemonStart handles POST /api/v1/daemon/start.
func (s *Server) handleDaemonStart(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Daemon == nil {
		s.writeError(w, http.StatusServiceUnavailable, "daemon service not available")
		return
	}

	if err := s.services.Daemon.Start(r.Context()); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{"status": "started"})
}

// handleDaemonStop handles POST /api/v1/daemon/stop.
func (s *Server) handleDaemonStop(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Daemon == nil {
		s.writeError(w, http.StatusServiceUnavailable, "daemon service not available")
		return
	}

	if err := s.services.Daemon.Stop(r.Context()); err != nil {
		s.handleServiceError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{"status": "stopped"})
}

// handleLiveMetrics handles GET /api/v1/metrics/live.
func (s *Server) handleLiveMetrics(w http.ResponseWriter, r *http.Request) {
	if s.metricsService == nil {
		s.writeError(w, http.StatusServiceUnavailable, "metrics service not available")
		return
	}

	liveMetrics, err := s.metricsService.GetLiveMetrics()
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	resp := s.buildLiveMetricsResponse(r.Context(), liveMetrics)
	s.writeLiveMetrics(w, resp, r.URL.Query().Get("session"))
}

// writeLiveMetrics serializes the enriched live-metrics body, appending the
// optional per-session "cache" block when a ?session= query param is present.
func (s *Server) writeLiveMetrics(w http.ResponseWriter, resp liveMetricsResponse, sessionID string) {
	body := map[string]any{
		"models": resp.Models,
		"agents": resp.Agents,
		"totals": resp.Totals,
	}
	for k, v := range metricsFields(resp.LiveMetricsSnapshot) {
		body[k] = v
	}
	s.appendSessionCache(body, sessionID)
	s.writeJSON(w, http.StatusOK, body)
}

// historicalMetricsResponse is the GET /api/v1/metrics/historical body.
type historicalMetricsResponse struct {
	Points []metrics.MetricPoint `json:"points"`
	Count  int                   `json:"count"`
}

// handleHistoricalMetrics handles GET /api/v1/metrics/historical.
func (s *Server) handleHistoricalMetrics(w http.ResponseWriter, r *http.Request) {
	if s.metricsService == nil {
		s.writeError(w, http.StatusServiceUnavailable, "metrics service not available")
		return
	}

	fromStr := r.URL.Query().Get("from")
	toStr := r.URL.Query().Get("to")
	resolution := r.URL.Query().Get("resolution")

	if fromStr == "" || toStr == "" {
		s.writeError(w, http.StatusBadRequest, "from and to parameters are required")
		return
	}

	from, err := time.Parse(time.RFC3339, fromStr)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid from parameter: "+err.Error())
		return
	}

	to, err := time.Parse(time.RFC3339, toStr)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid to parameter: "+err.Error())
		return
	}

	if resolution == "" {
		resolution = "hour"
	}

	points, err := s.metricsService.GetHistoricalMetrics(r.Context(), from, to, resolution)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.writeJSON(w, http.StatusOK, historicalMetricsResponse{
		Points: points,
		Count:  len(points),
	})
}

// handleMetricsStream handles GET /api/v1/metrics/stream (WebSocket).
func (s *Server) handleMetricsStream(w http.ResponseWriter, r *http.Request) {
	if s.metricsService == nil {
		s.writeError(w, http.StatusServiceUnavailable, "metrics service not available")
		return
	}

	// WebSocket upgrade would be handled here
	// For now, return a simple SSE-style response
	s.writeJSON(w, http.StatusOK, map[string]string{
		KeyStatus: "websocket_not_implemented",
		"message": "use polling as fallback",
	})
}

// handleGetMenubarConfig handles GET /api/v1/config/menubar.
func (s *Server) handleGetMenubarConfig(w http.ResponseWriter, r *http.Request) {
	if s.configService == nil {
		s.writeError(w, http.StatusServiceUnavailable, "config service not available")
		return
	}
	content, err := s.configService.LoadMenubarConfig()
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"content": content})
}

// handleSaveMenubarConfig handles POST /api/v1/config/menubar.
func (s *Server) handleSaveMenubarConfig(w http.ResponseWriter, r *http.Request) {
	if s.configService == nil {
		s.writeError(w, http.StatusServiceUnavailable, "config service not available")
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	if !s.readJSON(w, r, &body) {
		return
	}
	if err := s.configService.SaveMenubarConfig(body.Content); err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: KeySaved})
}

// handleNormalizeConfig handles POST /api/v1/config/normalize.
func (s *Server) handleNormalizeConfig(w http.ResponseWriter, r *http.Request) {
	if s.configService == nil {
		s.writeError(w, http.StatusServiceUnavailable, "config service not available")
		return
	}

	var body struct {
		Content string `json:"content"`
	}
	if !s.readJSON(w, r, &body) {
		return
	}

	normalized, err := s.configService.NormalizeJSON5(body.Content)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]string{"normalized": normalized})
}

// ensureTLSCert ensures TLS certificate and key files exist, generating self-signed if needed.
func (s *Server) ensureTLSCert() error {
	certExists := fileExists(s.config.TLSCertFile)
	keyExists := fileExists(s.config.TLSKeyFile)

	if certExists && keyExists {
		s.logger.Debug("TLS certificate files already exist")
		return nil
	}

	s.logger.Info("Generating self-signed TLS certificate...",
		"cert", s.config.TLSCertFile,
		"key", s.config.TLSKeyFile)

	// Ensure directory exists
	certDir := filepath.Dir(s.config.TLSCertFile)
	if err := os.MkdirAll(certDir, 0o700); err != nil {
		return fmt.Errorf("failed to create cert directory: %w", err)
	}

	// Generate private key
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return fmt.Errorf("failed to generate private key: %w", err)
	}

	// Generate certificate template
	notBefore := time.Now()
	notAfter := notBefore.Add(365 * 24 * time.Hour) // Valid for 1 year

	serialNumber, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return fmt.Errorf("failed to generate serial number: %w", err)
	}

	template := x509.Certificate{
		SerialNumber: serialNumber,
		Subject: pkix.Name{
			Organization: []string{"Meept Development"},
			CommonName:   "localhost",
		},
		NotBefore: notBefore,
		NotAfter:  notAfter,
		KeyUsage:  x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{
			x509.ExtKeyUsageServerAuth,
		},
		IPAddresses: []net.IP{
			net.ParseIP("127.0.0.1"),
			net.ParseIP("::1"),
		},
		DNSNames: []string{
			"localhost",
			"*.localhost",
		},
	}

	// Generate certificate
	certDER, err := x509.CreateCertificate(rand.Reader, &template, &template, &priv.PublicKey, priv)
	if err != nil {
		return fmt.Errorf("failed to create certificate: %w", err)
	}

	// Write certificate file
	certOut, err := os.Create(s.config.TLSCertFile)
	if err != nil {
		return fmt.Errorf("failed to create cert file: %w", err)
	}
	defer certOut.Close()

	if err := pem.Encode(certOut, &pem.Block{Type: "CERTIFICATE", Bytes: certDER}); err != nil {
		return fmt.Errorf("failed to write cert: %w", err)
	}

	// Write key file
	keyOut, err := os.Create(s.config.TLSKeyFile)
	if err != nil {
		return fmt.Errorf("failed to create key file: %w", err)
	}
	defer keyOut.Close()

	privBytes, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return fmt.Errorf("failed to marshal key: %w", err)
	}

	if err := pem.Encode(keyOut, &pem.Block{Type: "EC PRIVATE KEY", Bytes: privBytes}); err != nil {
		return fmt.Errorf("failed to write key: %w", err)
	}

	// Set restrictive permissions
	if err := os.Chmod(s.config.TLSCertFile, 0o600); err != nil {
		s.logger.Warn("Failed to set cert permissions", "error", err)
	}
	if err := os.Chmod(s.config.TLSKeyFile, 0o600); err != nil {
		s.logger.Warn("Failed to set key permissions", "error", err)
	}

	s.logger.Info("Self-signed TLS certificate generated",
		"cert", s.config.TLSCertFile,
		"key", s.config.TLSKeyFile,
		"valid_until", notAfter.Format(time.RFC3339))

	return nil
}

// fileExists checks if a file exists.
func fileExists(path string) bool {
	//nolint:gosec // G703: paths come from trusted server config, not user input
	_, err := os.Stat(path)
	return err == nil
}

// ensureFingerprint computes the server certificate fingerprint and writes it
// to disk so clients can discover and pin it.
func (s *Server) ensureFingerprint() error {
	if s.config.FingerprintFile == "" {
		return nil
	}
	if !fileExists(s.config.TLSCertFile) {
		return nil
	}
	certFP, spkiFP, err := LoadCertFingerprint(s.config.TLSCertFile)
	if err != nil {
		return err
	}
	return SaveFingerprint(s.config.FingerprintFile, certFP, spkiFP)
}

// handleWebSocket handles GET /ws WebSocket connections.
func (s *Server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	if s.wsHub == nil {
		s.writeError(w, http.StatusServiceUnavailable, "WebSocket not enabled")
		return
	}

	// Auth is enforced by the APIKeyAuth middleware (registered via
	// s.middleware). The middleware extracts the key from the Authorization
	// header (Bearer <key>), or — for WebSocket upgrade requests — from the
	// Sec-WebSocket-Protocol header ("bearer.<key>" subprotocol), validates
	// it, and stashes it in the request context. We only need to confirm it
	// ran.
	//
	// Multi-user note (hosted-portal leaf 06 finding, verified live): the
	// store-backed StoreAuth middleware (identity.go) validates the same
	// bearer.<key> subprotocol but stashes an *auth.Identity under
	// ctxIdentityKey — it never writes apiKeyContextKey. Gate on EITHER
	// marker so multi-user WS upgrades authenticate exactly like REST
	// calls; legacy single-key mode keeps the original check.
	if s.config.RequireAuth {
		_, hasLegacyKey := r.Context().Value(apiKeyContextKey).(string)
		identity, _ := r.Context().Value(ctxIdentityKey{}).(*auth.Identity)
		if !hasLegacyKey && identity == nil {
			s.writeError(w, http.StatusUnauthorized, "unauthorized: missing API token")
			return
		}
	}

	allowedOrigins := s.config.WebSocketAllowedOrigins
	if len(allowedOrigins) == 0 {
		allowedOrigins = defaultWSOrigins
	}
	// Build the origin allowlist as a set for O(1) lookup. Both the raw host
	// (e.g. "localhost") and full origin URLs (e.g. "https://meept.local")
	// are accepted; entries are compared case-insensitively.
	allowedOriginSet := make(map[string]struct{}, len(allowedOrigins)+len(defaultWSOrigins))
	for _, o := range allowedOrigins {
		allowedOriginSet[strings.ToLower(o)] = struct{}{}
	}
	// Always include the default local origins so that loopback browser
	// clients continue to work even when the operator only configures
	// non-local origins.
	for _, o := range defaultWSOrigins {
		allowedOriginSet[strings.ToLower(o)] = struct{}{}
	}
	originAllowed := func(origin string) bool {
		if origin == "" {
			return true // non-browser clients
		}
		if _, ok := allowedOriginSet[strings.ToLower(origin)]; ok {
			return true
		}
		// Also accept by hostname so that callers can put either
		// "localhost" or "https://localhost" in the allowlist.
		if u, err := url.Parse(origin); err == nil && u.Host != "" {
			if _, ok := allowedOriginSet[strings.ToLower(u.Hostname())]; ok {
				return true
			}
		}
		return false
	}

	wsServer := &websocket.Server{
		Handler: websocket.Handler(func(conn *websocket.Conn) {
			wc := &wsConn{conn: conn}
			// Capture the authenticated principal stashed by whichever auth
			// middleware ran on the upgrade request (identity.go: StoreAuth
			// stashes *auth.Identity under ctxIdentityKey{}; the legacy
			// middleware stashes only the raw key string). Nil in legacy
			// single-key mode — the connection is then unrestricted (see the
			// wsConn.identity owner-decision seam comment).
			if identity, ok := IdentityFromContext(r.Context()); ok {
				wc.identity = identity
			}
			s.wsHub.Register(wc)
			// Use r.RemoteAddr instead of conn.RemoteAddr() because x/net/websocket's
			// RemoteAddr() returns config.Origin which is nil for server-side conns
			// when the client doesn't send an Origin header, causing a nil pointer
			// panic in url.URL.String().
			s.logger.Info("WebSocket client connected", "remote", r.RemoteAddr)
			welcome := WSMessage{Type: "status", Data: []byte(`{"connected":true}`)}
			if err := wc.sendJSON(welcome); err != nil {
				s.logger.Debug("ws welcome send failed", "remote", r.RemoteAddr, "error", err)
			}
			defer func() {
				s.wsHub.Unregister(wc, s.progressRateLimiter)
				s.logger.Info("WebSocket client disconnected", "remote", r.RemoteAddr)
			}()

			for {
				var msg WSMessage
				if err := websocket.JSON.Receive(conn, &msg); err != nil {
					return
				}
				s.handleWSMessage(wc, &msg)
			}
		}),
		Handshake: func(config *websocket.Config, request *http.Request) error {
			origin := request.Header.Get("Origin")
			// Non-browser clients (Dart io.WebSocket, curl, CLI tools) may not
			// send an Origin header. Allow empty/absent Origin since auth is
			// already enforced by the middleware. For browser clients, enforce
			// the configured allowlist.
			if origin != "" && !originAllowed(origin) {
				return fmt.Errorf("origin not allowed: %s", origin)
			}
			// RFC 6455 §4.2.2: if the client offered subprotocols, echo one
			// back. Browser WebSocket APIs cannot set custom headers, so auth
			// is carried via Sec-WebSocket-Protocol: bearer.<key>. We must
			// echo the offered protocol verbatim or the browser will abort
			// the upgrade.
			if proto := request.Header.Get("Sec-WebSocket-Protocol"); proto != "" {
				picked := ""
				for p := range strings.SplitSeq(proto, ",") {
					p = strings.TrimSpace(p)
					if strings.HasPrefix(p, "bearer.") {
						picked = p
						break
					}
					if picked == "" {
						picked = p
					}
				}
				if picked != "" {
					config.Protocol = []string{picked}
				}
			}
			return nil
		},
	}

	wsServer.ServeHTTP(w, r)
}

// WSMessage represents a message sent/received over WebSocket.
type WSMessage struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data,omitempty"`
	// Flat-frame aliases: the Flutter client (ui/flutter_ui
	// /lib/services/websocket_service.dart) sends subscribe/unsubscribe
	// WITHOUT a {data:{...}} envelope, e.g.
	//   {"type":"subscribe","channel":"chat","session_id":"..."}
	// The read loop decodes the frame into WSMessage, so capturing these
	// top-level keys lets handleWSSubscribe/handleWSUnsubscribe arm the
	// session-side filter for BOTH shapes. The enveloped shape keeps
	// working unchanged (backward compatible).
	Channel   string `json:"channel,omitempty"`
	SessionID string `json:"session_id,omitempty"`
}

// handleWSMessage processes incoming WebSocket messages.
func (s *Server) handleWSMessage(wc *wsConn, msg *WSMessage) {
	switch msg.Type {
	case "ping":
		if err := wc.sendJSON(WSMessage{Type: "pong"}); err != nil {
			s.logger.Debug("ws pong send failed", "error", err)
		}
	case "subscribe":
		s.handleWSSubscribe(wc, msg)
	case "unsubscribe":
		s.handleWSUnsubscribe(wc, msg)
	default:
		s.logger.Debug("ws unknown message type", "type", msg.Type)
	}
}

// handleWSSubscribe handles subscribe messages from WebSocket clients.
// Clients can subscribe to channels: chat, jobs, metrics.
func (s *Server) handleWSSubscribe(wc *wsConn, msg *WSMessage) {
	if s.wsHub == nil {
		if err := wc.sendJSON(WSMessage{Type: "error", Data: json.RawMessage(`{"message":"WebSocket not enabled"}`)}); err != nil {
			s.logger.Debug("ws error send failed", "error", err)
		}
		return
	}

	// Extract channel from msg.Data (enveloped shape) or from the flat
	// top-level frame aliases (Flutter client shape).
	var channel string
	var sessionID string
	if msg.Data != nil {
		var parsed wsSubscribeFrame
		if _, err := strictjson.Decode(msg.Data, &parsed, strictjson.Policy("http.server")); err == nil {
			channel = parsed.Channel
			sessionID = parsed.SessionID
		}
	}
	if channel == "" {
		channel = msg.Channel
	}
	if sessionID == "" {
		sessionID = msg.SessionID
	}
	if channel == "" {
		// Default channel
		channel = wsChannelAll
	}
	channel = normalizeChannel(channel)

	// Subscription authorization (owner decision (a), 2026-12-08 — REJECT).
	//
	// An identified connection (store-backed multi-user mode) may subscribe
	// only to sessions it owns or to unowned legacy rows. Anything else —
	// a foreign-owned session OR an unknown session id — is rejected with
	// the SAME error frame and no grant, so the frame cannot reveal whether
	// a foreign id exists. Connections without an identity (legacy
	// single-key mode) and stores without ownership support are
	// unrestricted: flipping this on can never deny-open existing legacy
	// clients.
	//
	// Seam: this decision function also gates unsubscribe and any future
	// WS-reachable session resource (MCP surfaces); the privileged-observe
	// bypass lever is identity.Role.
	if sessionID != "" {
		if userID := wc.wsIdentityUserID(); userID != "" {
			if denied := s.wsSubscribeOwnershipViolation(sessionID, userID); denied {
				s.logger.Warn("ws subscribe ownership violation (rejected)",
					"remote", wc.conn.RemoteAddr(),
					"user", userID,
					"session", sessionID,
					"channel", channel)
				if err := wc.sendJSON(WSMessage{Type: "error", Data: json.RawMessage(`{"message":"forbidden: session not owned by you"}`)}); err != nil {
					s.logger.Debug("ws error send failed", "error", err)
				}
				// No grant AND an explicit suppression: a connection with no
				// filter entry is in BROADCAST mode (ShouldSend), so merely
				// skipping SubscribeSession would still deliver the foreign
				// session's events. UnsubscribeSession records the opt-out
				// (and flips the connection off broadcast), making the deny
				// real on the relay path — and observationally identical to
				// a probe of a nonexistent id.
				s.wsHub.UnsubscribeSession(wc, sessionID, channel)
				return
			}
		}
	}

	// Register session filter for progress event filtering BEFORE the ack:
	// a client that fires a turn on "subscribed" receipt must have its
	// early events evaluated with the filter already armed, or they are
	// dropped (ack/filter-arm race).
	if sessionID != "" {
		s.wsHub.SubscribeSession(wc, sessionID, channel)
	}

	subscribeData, _ := json.Marshal(map[string]string{"channel": channel})
	if err := wc.sendJSON(WSMessage{
		Type: "subscribed",
		Data: subscribeData,
	}); err != nil {
		s.logger.Debug("ws subscribed send failed", "error", err)
	}

	s.logger.Debug("ws client subscribed", "remote", wc.conn.RemoteAddr(), "channel", channel, "session", sessionID)
}

// handleWSUnsubscribe handles unsubscribe messages from WebSocket clients.
// Clients send this to remove session filters so they no longer receive
// progress events for a specific session.
func (s *Server) handleWSUnsubscribe(wc *wsConn, msg *WSMessage) {
	if s.wsHub == nil {
		if err := wc.sendJSON(WSMessage{Type: "error", Data: json.RawMessage(`{"message":"WebSocket not enabled"}`)}); err != nil {
			s.logger.Debug("ws error send failed", "error", err)
		}
		return
	}

	// Extract channel and session_id from msg.Data (enveloped shape) or
	// from the flat top-level frame aliases (Flutter client shape).
	var channel string
	var sessionID string
	if msg.Data != nil {
		var parsed wsSubscribeFrame
		if _, err := strictjson.Decode(msg.Data, &parsed, strictjson.Policy("http.server")); err == nil {
			channel = parsed.Channel
			sessionID = parsed.SessionID
		}
	}
	if channel == "" {
		channel = msg.Channel
	}
	if sessionID == "" {
		sessionID = msg.SessionID
	}

	if sessionID != "" {
		s.wsHub.UnsubscribeSession(wc, sessionID, channel)
		s.logger.Debug("ws client unsubscribed", "remote", wc.conn.RemoteAddr(), "channel", normalizeChannel(channel), "session", sessionID)
	} else if channel != "" {
		// Channel-level frame with no session_id: the client wants nothing
		// more from this connection. Record a CONNECTION-WIDE opt-out.
		//
		// It used to `delete(s.wsHub.sessionSubs, wc)` here, which is the
		// regression bughunt H3 closed: deleting the entry does not suppress
		// delivery, it ENABLES broadcast mode (ShouldSend returns true for a
		// connection with no filter set), so the client immediately started
		// receiving every session's events again — including the ones it had
		// explicitly unsubscribed from. The grants are now kept and a flag
		// suppresses delivery, so a re-subscribe re-arms cleanly.
		s.wsHub.SuppressAll(wc)
		s.logger.Debug("ws connection-wide unsubscribe", "remote", wc.conn.RemoteAddr(), "channel", channel)
	}
}

// wsSubscribeOwnershipViolation reports whether the identified user is
// forbidden from subscribing to the named session. The session store is
// OPTIONAL here: when no store is wired (bare test servers, minimal
// deployments) the check is unrestricted, matching the legacy surface.
// Resolution mirrors session.VisibleTo for EXISTING rows:
//   - no wired store                          → not a violation
//   - unowned session (owner_id == "" legacy) → not a violation
//   - owner == the subscriber                 → not a violation
//   - owner != the subscriber                 → violation
//
// UNKNOWN session ids are a violation by decision (owner decision (a),
// 2026-12-08, indistinguishability pair): with a store wired, an id that
// resolves to nothing is denied with the SAME frame as a foreign-owned id,
// so the subscribe response never reveals whether a probed id exists.
// (Unowned rows still resolve to a real row, so the legacy-unrestricted
// surface stays reachable; only existence-probing is denied.)
//
// Callers gate on an identified connection (wsIdentityUserID() != ""), so
// legacy unidentified connections never reach the ownership comparison at
// all. OBSERVABILITY CONTRACT: the deny decision is the ONLY observable —
// callers send one fixed error frame for every deny.
//
// Seam: this same decision gates unsubscribe and any future WS-reachable
// session resource (MCP surfaces); the privileged-observe bypass lever is
// identity.Role.
func (s *Server) wsSubscribeOwnershipViolation(sessionID, userID string) bool {
	if s.mcpServices == nil || s.mcpServices.SessionStore == nil {
		return false
	}
	if ownerStore, ok := s.mcpServices.SessionStore.(sessionpkg.OwnerStore); ok {
		sess := ownerStore.GetForViewer(context.Background(), nil, sessionID)
		if sess == nil {
			// Unknown id: deny identically to foreign-owned (see header).
			return true
		}
		if sess.OwnerID == "" || sess.OwnerID == userID {
			return false
		}
		return true
	}
	return false
}

// handleMCPPost handles POST /mcp - JSON-RPC requests over HTTP.
func (s *Server) handleMCPPost(w http.ResponseWriter, r *http.Request) {
	if s.mcpServices == nil {
		s.writeError(w, http.StatusServiceUnavailable, "MCP not enabled")
		return
	}

	// Verify Content-Type
	ct := r.Header.Get("Content-Type")
	if !strings.Contains(ct, "application/json") {
		s.writeError(w, http.StatusBadRequest, "Content-Type must be application/json")
		return
	}

	// Read body with limit (10 MB — higher than 1 MB REST limit to accommodate MCP tool payloads)
	body, err := io.ReadAll(io.LimitReader(r.Body, 10*1024*1024))
	if err != nil {
		s.logger.Error("MCP POST: read body", "error", err)
		s.writeError(w, http.StatusInternalServerError, "failed to read body")
		return
	}

	// Parse JSON-RPC request
	var req mcp.JSONRPCRequest
	if err := json.Unmarshal(body, &req); err != nil {
		s.logger.Error("MCP POST: parse JSON-RPC", "error", err)
		s.writeError(w, http.StatusBadRequest, "invalid JSON-RPC request")
		return
	}

	// Process JSON-RPC request
	resp := s.processMCPRequest(r.Context(), &req)

	// Notifications (e.g., notifications/initialized) return nil — respond with 204 No Content
	if resp == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		s.logger.Error("MCP POST: encode response", "error", err)
	}
}

// processMCPRequest routes and processes MCP JSON-RPC requests.
func (s *Server) processMCPRequest(ctx context.Context, req *mcp.JSONRPCRequest) *mcp.JSONRPCResponse {
	switch req.Method {
	case "initialize":
		return s.handleMCPInitialize(req)
	case "notifications/initialized":
		return nil
	case "tools/list":
		return s.handleMCPToolsList(req)
	case "tools/call":
		return s.handleMCPToolsCall(ctx, req)
	default:
		return &mcp.JSONRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error: &mcp.JSONRPCError{
				Code:    -32601,
				Message: fmt.Sprintf("method not found: %s", req.Method),
			},
		}
	}
}

// handleMCPInitialize handles MCP initialize request.
func (s *Server) handleMCPInitialize(req *mcp.JSONRPCRequest) *mcp.JSONRPCResponse {
	result, _ := json.Marshal(map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"serverInfo": map[string]any{
			"name":    "meept",
			"version": "0.2.0",
		},
	})
	return &mcp.JSONRPCResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result:  result,
	}
}

// handleMCPToolsList handles MCP tools/list request.
func (s *Server) handleMCPToolsList(req *mcp.JSONRPCRequest) *mcp.JSONRPCResponse {
	tools := mcp.ToolDefinitions()
	result, _ := json.Marshal(map[string]any{
		"tools": tools,
	})
	return &mcp.JSONRPCResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result:  result,
	}
}

// handleMCPToolsCall handles MCP tools/call request.
func (s *Server) handleMCPToolsCall(ctx context.Context, req *mcp.JSONRPCRequest) *mcp.JSONRPCResponse {
	var params struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if len(req.Params) > 0 {
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return &mcp.JSONRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &mcp.JSONRPCError{Code: -32602, Message: "invalid params"},
			}
		}
	}

	// Validate tool name
	switch params.Name {
	case "meept_sessions", "meept_send", "meept_events", "meept_status", "meept_session_history":
		// known tools
	default:
		if params.Name == "" {
			return &mcp.JSONRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &mcp.JSONRPCError{Code: -32602, Message: "missing tool name"},
			}
		}
		return &mcp.JSONRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &mcp.JSONRPCError{Code: -32601, Message: fmt.Sprintf("unknown tool: %s", params.Name)},
		}
	}

	if s.mcpServices == nil {
		return &mcp.JSONRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &mcp.JSONRPCError{Code: -32000, Message: "services not available"},
		}
	}

	var result any
	var err error

	switch params.Name {
	case "meept_sessions":
		result, err = s.mcpToolSessions(params.Arguments)
	case "meept_send":
		result, err = s.mcpToolSend(ctx, params.Arguments)
	case "meept_events":
		result, err = s.mcpToolEvents(params.Arguments)
	case "meept_status":
		result, err = s.mcpToolStatus(ctx)
	case "meept_session_history":
		result, err = s.mcpToolSessionHistory(params.Arguments)
	}

	if err != nil {
		return &mcp.JSONRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  mustMarshalMCP(map[string]any{"content": []map[string]any{{"type": "text", "text": fmt.Sprintf("error: %v", err)}}}),
		}
	}

	var text string
	switch v := result.(type) {
	case string:
		text = v
	case json.RawMessage:
		text = string(v)
	default:
		data, err := json.Marshal(result)
		if err != nil {
			text = fmt.Sprintf("error marshaling result: %v", err)
		} else {
			text = string(data)
		}
	}

	return &mcp.JSONRPCResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result:  mustMarshalMCP(map[string]any{"content": []map[string]any{{"type": "text", "text": text}}}),
	}
}

// handleMCPSSE handles GET /mcp/sse - Server-Sent Events for async MCP notifications.
func (s *Server) handleMCPSSE(w http.ResponseWriter, r *http.Request) {
	if s.mcpServices == nil || s.mcpServices.Bus == nil {
		s.writeError(w, http.StatusServiceUnavailable, "MCP or bus service not enabled")
		return
	}

	// Set SSE headers
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no") // Disable nginx buffering

	flusher, ok := w.(http.Flusher)
	if !ok {
		s.writeError(w, http.StatusInternalServerError, "SSE not supported")
		return
	}

	// Create session for this client with a random, unpredictable ID
	var sidBytes [16]byte
	if _, err := rand.Read(sidBytes[:]); err != nil {
		s.writeError(w, http.StatusInternalServerError, "failed to generate session ID")
		return
	}
	session := &MCPSession{
		sessionID: "mcp-" + hex.EncodeToString(sidBytes[:]),
		eventChan: make(chan *SSEEvent, 100),
		done:      make(chan struct{}),
	}
	s.mcpSessions.Store(session.sessionID, session)
	defer s.mcpSessions.Delete(session.sessionID)
	defer close(session.done)

	// Subscribe to bus events for MCP clients
	// Topics: chat messages, agent events, worker events
	sub, cleanup := s.mcpServices.Bus.Subscribe(session.sessionID, "*")
	defer cleanup()

	// Forward bus events to SSE channel and buffer for polling
	go func() {
		defer close(session.eventChan)
		for msg := range sub.Channel {
			event := &SSEEvent{
				ID:   id.Generate("mcp-sse-"),
				Type: msg.Topic,
				Data: msg.Payload,
			}
			// Buffer for meept_events polling
			var payload any
			if len(msg.Payload) > 0 {
				if err := json.Unmarshal(msg.Payload, &payload); err != nil {
					s.logger.Debug("mcp event payload unmarshal failed", "error", err)
				}
			}
			session.mu.Lock()
			session.events = append(session.events, mcpEventRecord{
				Topic:     msg.Topic,
				Type:      string(msg.Type),
				Source:    msg.Source,
				Timestamp: msg.Timestamp,
				Payload:   payload,
			})
			// Cap buffer at 200 events
			if len(session.events) > 200 {
				session.events = session.events[len(session.events)-200:]
			}
			session.mu.Unlock()

			select {
			case session.eventChan <- event:
			case <-session.done:
				return
			}
		}
	}()

	// Send initial session id
	sessionData, _ := json.Marshal(map[string]string{"session_id": session.sessionID})
	fmt.Fprintf(w, "event: session\n")
	fmt.Fprintf(w, "data: %s\n", sessionData)
	fmt.Fprintf(w, "\n")
	flusher.Flush()

	// Stream events until client disconnects
	for {
		select {
		case <-r.Context().Done():
			return
		case <-session.done:
			return
		case event, ok := <-session.eventChan:
			if !ok {
				return
			}
			fmt.Fprintf(w, "id: %s\n", event.ID)
			fmt.Fprintf(w, "event: %s\n", event.Type)
			fmt.Fprintf(w, "data: %s\n", string(event.Data))
			fmt.Fprintf(w, "\n")
			flusher.Flush()
		}
	}
}

// mustMarshalMCP marshals a value to json.RawMessage for MCP responses.
func mustMarshalMCP(v any) json.RawMessage {
	data, _ := json.Marshal(v)
	return data
}

// mcpToolSessions handles MCP meept_sessions tool.
func (s *Server) mcpToolSessions(args map[string]any) (any, error) {
	if s.mcpServices.SessionStore == nil {
		return nil, fmt.Errorf("session store not available")
	}

	action, _ := args["action"].(string)
	switch action {
	case "list":
		sessions, err := s.mcpServices.SessionStore.List()
		if err != nil {
			return nil, err
		}
		return sessions, nil
	case "create":
		name, _ := args["name"].(string)
		if name == "" {
			name = "mcp-session"
		}
		// C-A2 create surface: one atomic INSERT carries the mcp origin and
		// the stable name label.
		sess, err := sessionpkg.CreateSession(context.Background(), s.mcpServices.SessionStore, sessionpkg.CreateParams{
			Name:                 name,
			Origin:               sessionpkg.OriginMCP,
			CreateConversationID: true,
		})
		if err != nil {
			return nil, err
		}
		return sess, nil
	case "attach":
		sessionID, _ := args["session_id"].(string)
		sess := s.mcpServices.SessionStore.Get(sessionID)
		if sess == nil {
			return nil, fmt.Errorf("session not found: %s", sessionID)
		}
		messages, _ := s.mcpServices.SessionStore.GetMessages(sessionID, 0, 50)
		return map[string]any{
			"status":     "attached",
			"session_id": sessionID,
			"history":    messages,
		}, nil
	default:
		return nil, fmt.Errorf("unknown action: %s", action)
	}
}

// mcpToolSend handles MCP meept_send tool.
func (s *Server) mcpToolSend(ctx context.Context, args map[string]any) (any, error) {
	sessionID, _ := args["session_id"].(string)
	message, _ := args["message"].(string)
	if sessionID == "" || message == "" {
		return nil, fmt.Errorf("session_id and message are required")
	}

	if s.mcpServices.Bus == nil {
		return nil, fmt.Errorf("bus service not available")
	}

	err := s.mcpServices.Bus.Publish(ctx, services.PublishRequest{
		Topic:  "chat.request",
		Type:   "request",
		Source: "mcp-http",
		Payload: map[string]any{
			"message":         message,
			"conversation_id": sessionID,
			"source_client":   "mcp-http",
		},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to publish message: %w", err)
	}

	return map[string]any{
		"response": fmt.Sprintf("Message queued for session %s", sessionID),
	}, nil
}

// mcpToolEvents handles MCP meept_events tool.
func (s *Server) mcpToolEvents(args map[string]any) (any, error) {
	subID, _ := args["subscription_id"].(string)
	if subID == "" {
		return nil, fmt.Errorf("subscription_id is required")
	}

	sessVal, ok := s.mcpSessions.Load(subID)
	if !ok {
		return nil, fmt.Errorf("subscription not found: %s", subID)
	}
	sess := sessVal.(*MCPSession)

	since, _ := args["since"].(string)
	sess.mu.RLock()
	defer sess.mu.RUnlock()

	var events []mcpEventRecord
	if since != "" {
		sinceTime, err := time.Parse(time.RFC3339Nano, since)
		if err != nil {
			// Try RFC3339 as fallback; if that also fails, sinceTime stays zero
			st2, fbErr := time.Parse(time.RFC3339, since)
			if fbErr != nil {
				s.logger.Debug("failed to parse 'since' param", "since", since, "error", fbErr)
			} else {
				sinceTime = st2
			}
		}
		if !sinceTime.IsZero() {
			for _, e := range sess.events {
				if e.Timestamp.After(sinceTime) {
					events = append(events, e)
				}
			}
		} else {
			events = make([]mcpEventRecord, len(sess.events))
			copy(events, sess.events)
		}
	} else {
		events = make([]mcpEventRecord, len(sess.events))
		copy(events, sess.events)
	}

	if events == nil {
		events = []mcpEventRecord{}
	}
	return map[string]any{"events": events}, nil
}

// mcpToolStatus handles MCP meept_status tool.
func (s *Server) mcpToolStatus(ctx context.Context) (any, error) {
	if s.mcpServices.Daemon == nil {
		return nil, fmt.Errorf("daemon service not available")
	}
	return s.mcpServices.Daemon.Status(ctx)
}

// mcpToolSessionHistory handles MCP meept_session_history tool.
func (s *Server) mcpToolSessionHistory(args map[string]any) (any, error) {
	if s.mcpServices.SessionStore == nil {
		return nil, fmt.Errorf("session store not available")
	}

	sessionID, _ := args["session_id"].(string)
	if sessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}
	limit := 50
	if l, ok := args["limit"].(float64); ok {
		limit = int(l)
	}
	if limit < 0 {
		limit = 0
	}
	if limit > 1000 {
		limit = 1000
	}
	return s.mcpServices.SessionStore.GetMessages(sessionID, 0, limit)
}

// handleRuntimeStatus handles GET /api/v1/runtime/status.
func (s *Server) handleRuntimeStatus(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Runtime == nil {
		s.writeError(w, http.StatusServiceUnavailable, "runtime service not available")
		return
	}
	resp, err := s.services.Runtime.Status(r.Context())
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, resp)
}

// handleRuntimeStatusProvider handles GET /api/v1/runtime/status/{provider}.
func (s *Server) handleRuntimeStatusProvider(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Runtime == nil {
		s.writeError(w, http.StatusServiceUnavailable, "runtime service not available")
		return
	}
	provider := r.PathValue("provider")
	if provider == "" {
		provider = "local"
	}
	resp, err := s.services.Runtime.StatusForProvider(r.Context(), provider)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, resp)
}

// handleRuntimeStart handles POST /api/v1/runtime/start/{provider}.
func (s *Server) handleRuntimeStart(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Runtime == nil {
		s.writeError(w, http.StatusServiceUnavailable, "runtime service not available")
		return
	}
	provider := r.PathValue("provider")
	if provider == "" {
		provider = "local"
	}
	if err := s.services.Runtime.StartProvider(r.Context(), provider); err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"status": "started"})
}

// handleRuntimeStop handles POST /api/v1/runtime/stop/{provider}.
func (s *Server) handleRuntimeStop(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Runtime == nil {
		s.writeError(w, http.StatusServiceUnavailable, "runtime service not available")
		return
	}
	provider := r.PathValue("provider")
	if provider == "" {
		provider = "local"
	}
	if err := s.services.Runtime.StopProvider(r.Context(), provider); err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"status": "stopped"})
}

// handleRuntimeRestart handles POST /api/v1/runtime/restart/{provider}.
func (s *Server) handleRuntimeRestart(w http.ResponseWriter, r *http.Request) {
	if s.services == nil || s.services.Runtime == nil {
		s.writeError(w, http.StatusServiceUnavailable, "runtime service not available")
		return
	}
	provider := r.PathValue("provider")
	if provider == "" {
		provider = "local"
	}
	if err := s.services.Runtime.RestartProvider(r.Context(), provider); err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"status": "restarted"})
}

// handleGetAgentState handles GET /api/v1/sessions/{id}/state.
func (s *Server) handleGetAgentState(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	if sessionID == "" {
		s.writeError(w, http.StatusBadRequest, "session id required")
		return
	}

	if s.AgentStateGetter == nil {
		s.writeError(w, http.StatusServiceUnavailable, "agent state getter not configured")
		return
	}

	// Ownership filter (R3-02 / G-01 sibling): same viewer guard as the other
	// session-id routes. Refusal answers the getter's own missing-session
	// shape (404 "no agent loop ...") rather than a distinct body, so a
	// foreign session stays indistinguishable from an unknown one.
	if !s.sessionReadableByViewer(r.Context(), sessionID) {
		s.writeError(w, http.StatusNotFound, fmt.Sprintf("no agent loop for session %q", sessionID))
		return
	}

	snapshot, err := s.AgentStateGetter(sessionID)
	if err != nil {
		s.writeError(w, http.StatusNotFound, err.Error())
		return
	}

	s.writeJSON(w, http.StatusOK, snapshot)
}

// handleGetBudgetStatus handles GET /api/v1/sessions/{id}/budget.
func (s *Server) handleGetBudgetStatus(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	if sessionID == "" {
		s.writeError(w, http.StatusBadRequest, "session id required")
		return
	}

	if s.HierarchicalBudgetGetter == nil {
		s.writeError(w, http.StatusServiceUnavailable, "budget status not configured")
		return
	}

	// Ownership filter (R3-02 / G-01 sibling): same viewer guard as the other
	// session-id routes; refusal mirrors the getter's missing-session body so
	// a foreign session has no existence oracle.
	if !s.sessionReadableByViewer(r.Context(), sessionID) {
		s.writeError(w, http.StatusNotFound, fmt.Sprintf("no agent loop for session %q", sessionID))
		return
	}

	status, err := s.HierarchicalBudgetGetter(sessionID)
	if err != nil {
		s.writeError(w, http.StatusNotFound, err.Error())
		return
	}

	s.writeJSON(w, http.StatusOK, status)
}
