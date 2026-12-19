package daemon

// intake_webhook_wiring.go is the HI-6 (leaf 15) push-source seam: the
// WebhookSource registry built from config intake.sources
// (kind="webhook" entries) and the bridge that mounts
// POST /api/v1/intake/events on the HTTP server.
//
// Pattern: WithWebhookRoute (routing-funnel C6) — the daemon hands the
// Server a mount closure, so the route is served through the normal mux
// and inherits the standard rate-limit + auth middleware chain exactly
// like every other protected /api/v1 endpoint. Unlike the Telnyx voice/
// messaging webhooks this is NOT a provider callback with a signature
// exemption: intake events are operator/GUI posts authenticated with
// the server's bearer key (leaf 15 checklist: "route registered behind
// existing auth middleware" — the general chain is the existing one).
//
// One projection path (leaf 15 review checklist): an accepted event is
// mapped by intake.WebhookSource.Ingest to the SAME provider-agnostic
// intake.Ticket the GitHub poller emits, then routed through the same
// Linker.EnsureGoal the poll tick uses. The plan->GitHub-Projects
// projection (Projector.EnsureProjectionWithSteps, project.go:144) then
// rides the EXISTING plan.executing / plan.phase_state bus
// subscriptions untouched — the handler never calls the projector
// directly, so there is no parallel copy.
//
// Seam shape decision (leaf 15 goal 4, documented): push sources
// register as Pollers whose Poll() returns empty, so the source list
// stays one interface; Ingest is the real delivery path and the poll
// tick costs nothing for webhooks.
//
// Timing: the HTTP options block in daemon Run is built BEFORE
// Components.Start runs (transports start early — daemon lifecycle
// invariant), so EmployeeManager/EffectsLedger may still be nil at
// wiring time. The bridge therefore captures the Components pointer and
// resolves config + linker LAZILY per request; requests only arrive
// after Start completed, where both fields are populated.

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/intake"
)

// intakeWebhookMaxBody bounds the POST body: factory-scale objectives
// with generous prose, still far below what a flood could amortize.
const intakeWebhookMaxBody = 64 << 10 // 64 KiB

// wireIntakeWebhookSources builds the kind="webhook" sources from the
// intake.sources registry and returns the mounted bridge (nil = no
// route). Called from the HTTP options region of daemon Run; the
// caller appends http.WithIntakeWebhookRoute(bridge.RegisterRoutes).
// Fail-closed posture mirrors wireIntakePoller: validation error or no
// webhook entries -> log + nil (no route, no half-wiring). Empty
// Sources (legacy single-poller config) returns nil — the webhook
// surface is purely opt-in via the registry.
func wireIntakeWebhookSources(c *Components, logger *slog.Logger) *intakeWebhookBridge {
	if logger == nil {
		logger = slog.Default()
	}
	if c == nil || c.Config == nil {
		return nil
	}
	cfg := c.Config.Intake
	if !cfg.Enabled {
		return nil
	}
	if err := cfg.ValidateEnabled(); err != nil {
		logger.Warn("intake sources registry invalid; intake webhook route not mounted", "error", err)
		return nil
	}

	sources := map[string]*intake.WebhookSource{}
	for _, src := range cfg.Sources {
		if src.Kind != "webhook" {
			continue
		}
		if _, dup := sources[src.SourceID]; dup {
			logger.Warn("intake.sources lists a duplicate webhook source_id; keeping the first",
				"source_id", src.SourceID)
			continue
		}
		sources[src.SourceID] = intake.NewWebhookSource(src.SourceID)
	}
	if len(sources) == 0 {
		logger.Debug("intake webhook route not mounted: intake.sources has no kind=\"webhook\" entries")
		return nil
	}

	bridge := newIntakeWebhookBridge(c, sources, logger)
	logger.Info("intake webhook route enabled",
		"path", "POST /api/v1/intake/events",
		"sources", strings.Join(webhookSourceIDs(sources), ","),
	)
	return bridge
}

// webhookSourceIDs returns a sorted-free but stable-enough id list for
// the log line (map iteration order is fine for logging).
func webhookSourceIDs(sources map[string]*intake.WebhookSource) []string {
	ids := make([]string, 0, len(sources))
	for id := range sources {
		ids = append(ids, id)
	}
	return ids
}

// intakeWebhookBridge serves POST /api/v1/intake/events over the wired
// webhook sources.
type intakeWebhookBridge struct {
	sources map[string]*intake.WebhookSource

	comp   *Components
	logger *slog.Logger

	linkerMu sync.Mutex
	linker   *intake.Linker
}

// newIntakeWebhookBridge builds the bridge over the Components handle
// (lazy config/linker resolution — see the file header timing note).
func newIntakeWebhookBridge(c *Components, sources map[string]*intake.WebhookSource, logger *slog.Logger) *intakeWebhookBridge {
	return &intakeWebhookBridge{sources: sources, comp: c, logger: logger}
}

// RegisterRoutes mounts the intake events route on mux. Nil receiver,
// nil mux, or an empty source set is a no-op (same posture as
// employee.Manager.RegisterWebhookRoute). The path is a string literal
// so the connectivity-graph scanner sees it.
func (b *intakeWebhookBridge) RegisterRoutes(mux *http.ServeMux) {
	if b == nil || mux == nil || len(b.sources) == 0 {
		return
	}
	mux.HandleFunc("POST /api/v1/intake/events", b.handleEvent)
}

// intakeWebhookPayload is the wire shape of one intake event:
// {source_id, event_id, title, body, labels?}.
type intakeWebhookPayload struct {
	SourceID string   `json:"source_id"`
	EventID  string   `json:"event_id"`
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	Labels   []string `json:"labels"`
}

// handleEvent is the whole HTTP contract (the Ingest seam answers
// dedupe; the handler only maps status codes):
//
//	body > 64KiB / malformed JSON / missing event_id -> 400
//	unknown source_id                                -> 404 (fail closed:
//	                                                   only intake.sources
//	                                                   kind="webhook" ids answer)
//	intake disabled at request time (reload)         -> 503
//	new event, goal mapping ok                       -> 202 {accepted, ticket_id}
//	new event, goal mapping failed                   -> 500 (the event id
//	                                                   stays deduped at the seam —
//	                                                   fix routing, re-post under
//	                                                   a fresh event_id; documented
//	                                                   in docs/workflows/intake.md)
//	repeat event_id                                  -> 200 {duplicate:true}
//	                                                   (idempotent no-op,
//	                                                   single projection ever)
func (b *intakeWebhookBridge) handleEvent(w http.ResponseWriter, r *http.Request) {
	cfg := b.currentConfig()
	if !cfg.Enabled {
		b.httpError(w, http.StatusServiceUnavailable, "intake service not available")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, intakeWebhookMaxBody)
	dec := json.NewDecoder(r.Body)
	var p intakeWebhookPayload
	if err := dec.Decode(&p); err != nil {
		b.httpError(w, http.StatusBadRequest, "invalid intake event payload: "+err.Error())
		return
	}
	if strings.TrimSpace(p.EventID) == "" {
		b.httpError(w, http.StatusBadRequest, "event_id is required (dedupe key)")
		return
	}

	sourceID := strings.TrimSpace(p.SourceID)
	if sourceID == "" {
		// Single webhook source: source_id may be omitted (the common
		// factory deployment). With several sources it is required.
		if len(b.sources) == 1 {
			for id := range b.sources {
				sourceID = id
			}
		} else {
			b.httpError(w, http.StatusBadRequest, "source_id is required (multiple webhook sources are wired)")
			return
		}
	}
	src, ok := b.sources[sourceID]
	if !ok {
		b.httpError(w, http.StatusNotFound, "unknown intake webhook source")
		return
	}

	tickets, duplicate, err := src.Ingest(r.Context(), intake.WebhookEvent{
		SourceID: sourceID,
		EventID:  p.EventID,
		Title:    p.Title,
		Body:     p.Body,
		Labels:   p.Labels,
	})
	if err != nil {
		b.httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if duplicate {
		b.httpJSON(w, http.StatusOK, map[string]any{"duplicate": true})
		return
	}

	// Same mapping as the poll tick (pollIntakeTickets): ticket ->
	// exactly one live goal via the shared Linker. Projection to a
	// GitHub Projects board, when armed, rides the existing bus
	// subscriptions — one path for every source.
	linker := b.getLinker()
	if linker == nil {
		b.httpError(w, http.StatusServiceUnavailable, "intake goal linker not wired")
		return
	}
	var gate *employee.GoalGateSpec
	if cfg.GateCommand != "" {
		gate = &employee.GoalGateSpec{Command: cfg.GateCommand}
	}
	for _, t := range tickets {
		if _, err := linker.EnsureGoal(r.Context(), t, cfg.DefaultEmployee, gate); err != nil {
			b.logger.Warn("intake webhook: goal mapping failed",
				"source", sourceID, "ticket", t.ID, "error", err)
			b.httpError(w, http.StatusInternalServerError, "intake goal mapping failed: "+err.Error())
			return
		}
	}
	b.logger.Info("intake webhook accepted event", "source", sourceID, "event_id", p.EventID, "tickets", len(tickets))
	b.httpJSON(w, http.StatusAccepted, map[string]any{
		"accepted":  true,
		"ticket_id": p.EventID,
	})
}

// currentConfig reads the live [intake] block fresh per request so a
// config reload changes routing without re-registering the route (the
// intakeStatusViewFromConfig snapshot posture).
func (b *intakeWebhookBridge) currentConfig() config.IntakeConfig {
	if b.comp == nil || b.comp.Config == nil {
		return config.IntakeConfig{}
	}
	return b.comp.Config.Intake
}

// getLinker lazily builds the shared ticket->goal Linker over the
// Components' employee manager + effects ledger (both land during
// Components.Start, before any request can arrive). A still-missing
// dependency returns nil -> the handler answers 503, never a panic —
// the same fail-closed posture as wireIntakePoller's nil-ledger branch.
// The build is mutex-guarded and never holds the lock across I/O.
func (b *intakeWebhookBridge) getLinker() *intake.Linker {
	b.linkerMu.Lock()
	defer b.linkerMu.Unlock()
	if b.linker != nil {
		return b.linker
	}
	if b.comp == nil || b.comp.EmployeeManager == nil || b.comp.EffectsLedger == nil {
		return nil
	}
	b.linker = intake.NewLinker(b.comp.EmployeeManager, b.comp.EffectsLedger, b.logger.Handler())
	return b.linker
}

func (b *intakeWebhookBridge) httpError(w http.ResponseWriter, code int, msg string) {
	b.httpJSON(w, code, map[string]any{"error": msg})
}

func (b *intakeWebhookBridge) httpJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		b.logger.Debug("intake webhook: response encode failed", "error", err)
	}
}
