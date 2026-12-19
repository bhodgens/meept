package intake

// Webhook source (review-hardening HI-6, leaf 15): the second built-in
// intake source after GitHubPoller — a push adapter instead of a poll
// loop. Events arrive via POST /api/v1/intake/events (auth = the
// server's existing HTTP middleware) and are mapped to the same
// provider-agnostic Ticket the GitHub poller emits, so Linker.EnsureGoal
// and the Projector.EnsureProjectionWithSteps path downstream of it are
// ONE projection path for both sources (no parallel copy).
//
// Seam-shape decision (leaf 15 goal 4): a WebhookSource registers as a
// Poller whose Poll() returns empty — the scheduler tick stays a no-op
// for push sources, and the registry can hold every intake source under
// one interface. Push delivery (Ingest) is the real entry point.
//
// Idempotency (HI-6): event_id dedupe is pinned AT THE SOURCE SEAM.
// Ingest reports (tickets, duplicate, err): a repeat event_id yields
// zero tickets and duplicate=true, so the re-post is a no-op regardless
// of what the projection-side effects ledger would also catch. The
// ledger-based crash-window dedupe (IntakeKey in linkage.go) still
// guards goal creation underneath; this in-seam set is what makes the
// HTTP re-post answer "duplicate, single projection" deterministically.

import (
	"context"
	"fmt"
	"sync"
)

// maxSeenEventIDs bounds the source's in-memory dedupe set. Eviction is
// FIFO (oldest inserted first): a re-post older than the window may be
// re-accepted at the seam, where the ledger-level IntakeKey dedupe is
// still the outer guard. 4096 comfortably covers a day of factory-scale
// posts without meaningful memory cost.
const maxSeenEventIDs = 4096

// WebhookEvent is the payload of one intake webhook post. Field names
// are the HTTP contract (docs/workflows/intake.md): {source_id,
// event_id, title, body, labels}. EventID is the dedupe key and becomes
// the Ticket ID (dedupe-key identity: the goal's TriggerRef carries it).
type WebhookEvent struct {
	SourceID string
	EventID  string
	Title    string
	Body     string // becomes the goal mandate (same as a GitHub ticket body)
	Labels   []string
}

// WebhookSource is a push intake source. It satisfies Poller (Poll is a
// no-op; events arrive via Ingest) so the intake.sources registry can
// hold poll and push sources uniformly.
type WebhookSource struct {
	sourceID string

	mu   sync.Mutex
	seen map[string]struct{}
	fifo []string // insertion order of seen, for FIFO eviction
}

// Poller seam: the webhook source IS a Poller (push adapter shape —
// see the file header for the seam decision).
var _ Poller = (*WebhookSource)(nil)

// NewWebhookSource builds a push source identified by sourceID (the
// config intake.sources kind="webhook" entry's source_id). The id tags
// every Ticket's Repo slot, giving TriggerRef "intake:<source_id>#<event_id>"
// — namespaced apart from GitHub repos, which always carry "owner/repo".
func NewWebhookSource(sourceID string) *WebhookSource {
	return &WebhookSource{
		sourceID: sourceID,
		seen:     make(map[string]struct{}),
	}
}

// Poll implements the Poller seam for a push source: there is nothing to
// poll — Ingest is the delivery path. Always (nil, nil), never an error,
// so a registry that schedules every source through one poll tick stays
// harmless for webhooks.
func (w *WebhookSource) Poll(_ context.Context) ([]Ticket, error) {
	return nil, nil
}

// Ingest accepts one webhook event and returns the tickets it maps to
// (exactly 0 or 1 today) plus duplicate: true when the event_id was
// already accepted by this source. Validation failures are errors, not
// duplicates — the caller distinguishes "reject" (400) from "already
// seen" (idempotent 200).
//
// The mapping is verbatim (one projection path): Ticket.ID = event_id,
// Title/Body/Labels copied through, Repo = source id.
func (w *WebhookSource) Ingest(_ context.Context, ev WebhookEvent) (tickets []Ticket, duplicate bool, err error) {
	if ev.EventID == "" {
		return nil, false, fmt.Errorf("intake: webhook event %s: empty event_id (dedupe key required)", w.sourceID)
	}
	if ev.Title == "" && ev.Body == "" {
		return nil, false, fmt.Errorf("intake: webhook event %s/%s: title and body both empty (no mandate to project)", w.sourceID, ev.EventID)
	}

	w.mu.Lock()
	if _, ok := w.seen[ev.EventID]; ok {
		w.mu.Unlock()
		return nil, true, nil
	}
	w.seen[ev.EventID] = struct{}{}
	w.fifo = append(w.fifo, ev.EventID)
	if len(w.fifo) > maxSeenEventIDs {
		drop := w.fifo[0]
		w.fifo = w.fifo[1:]
		delete(w.seen, drop)
	}
	w.mu.Unlock()

	t := Ticket{
		ID:     ev.EventID,
		Repo:   w.sourceID,
		Title:  ev.Title,
		Body:   ev.Body,
		Labels: ev.Labels,
	}
	return []Ticket{t}, false, nil
}
