//go:build e2e && harden_intake_pending

// TestPollerSeam_* are the G-INTK F12 pins for HI-6 (leaf 15): non-GitHub
// objective intake reaches the SAME plan projection path as the GitHub
// poller. Seam frozen by the master contract:
//   - intake.Poller stays the named exported interface (already exists in
//     poller.go) and the new webhook source must SATISFY it — the type
//     assertion below is the pinned compile-RED today (intake.WebhookSource
//     is undefined).
//   - config intake.sources: registry list of {kind, ...params} entries
//     driving daemon wiring (config.IntakeSource undefined = compile-RED).
//   - a webhook event {source_id, event_id, title, body, labels} maps to
//     the provider-agnostic intake.Ticket the Projector already consumes
//     (projector EnsureProjectionWithSteps is the shared target — this pin
//     asserts the webhook source feeds Ticket-shaped work, not a parallel
//     path), with event_id dedupe: re-post = single projection.
//
// Projection-side dedupe runs behind the effects ledger, so this gate
// pins the dedupe at the source seam (Ingest returns duplicate=true /
// zero tickets on a repeat event id), the hermetic equivalent of the
// gate doc's "no real HTTP — call handler funcs" rule.
package harden_intake

import (
	"context"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/intake"
)

func TestPollerSeam_Webhook(t *testing.T) {
	// The webhook source must exist and satisfy the exported Poller seam.
	var src any = intake.NewWebhookSource("wh-main")
	if _, ok := src.(intake.Poller); !ok {
		t.Fatalf("intake.NewWebhookSource(...) value does not satisfy intake.Poller (HI-6: one seam, push or poll)")
	}

	ws := src.(*intake.WebhookSource)
	event := intake.WebhookEvent{
		SourceID: "wh-main",
		EventID:  "evt-0001",
		Title:    "calibrate the warp core",
		Body:     "objective: reach 9.2 cochrane; constraints: no dilithium reshuffle",
		Labels:   []string{"factory"},
	}

	tickets, duplicate, err := ws.Ingest(context.Background(), event)
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if duplicate {
		t.Fatalf("first ingest of a fresh event_id reported duplicate")
	}
	if len(tickets) != 1 {
		t.Fatalf("Ingest tickets = %d, want 1", len(tickets))
	}
	got := tickets[0]
	// Ticket-shape contract: the projector consumes Title/Body/Labels
	// verbatim (Body becomes the goal mandate).
	if got.Title != event.Title || got.Body != event.Body {
		t.Errorf("ticket = {Title:%q Body:%q}, want the posted title/body (same Ticket the GitHub poller emits — one projection path)", got.Title, got.Body)
	}
	if got.ID != "evt-0001" {
		t.Errorf("ticket ID = %q, want the event_id %q (dedupe key identity)", got.ID, "evt-0001")
	}

	// event_id dedupe: re-post is a no-op, never a second projection.
	tickets2, duplicate2, err := ws.Ingest(context.Background(), event)
	if err != nil {
		t.Fatalf("re-Ingest: %v", err)
	}
	if !duplicate2 {
		t.Errorf("re-post of event_id %q: duplicate=false, want true (idempotent 200, single projection)", event.EventID)
	}
	if len(tickets2) != 0 {
		t.Errorf("re-post emitted %d tickets, want 0", len(tickets2))
	}
	// Distinct event_id passes.
	other := event
	other.EventID = "evt-0002"
	if _, dup, err := ws.Ingest(context.Background(), other); err != nil || dup {
		t.Errorf("distinct event_id: dup=%v err=%v, want fresh accept", dup, err)
	}
}

func TestPollerSeam_Registry(t *testing.T) {
	// config seam: intake.sources is a list of kind-bearing entries; kind
	// "github" carries repo (+required labels), kind "webhook" carries a
	// source id. Validation rides the existing IntakeConfig.ValidateEnabled
	// gate (leaf 15 extends it with per-kind checks). Compile-RED until
	// leaf 15 adds Sources/IntakeSource.
	cfg := config.IntakeConfig{
		Enabled:         true,
		DefaultEmployee: "intaker",
		WatchRepo:       "octo/forge",
		Sources: []config.IntakeSource{
			{Kind: "github", Repo: "octo/forge", RequiredLabels: []string{"factory"}},
			{Kind: "webhook", SourceID: "wh-main"},
		},
	}

	if len(cfg.Sources) != 2 {
		t.Fatalf("intake.sources round-trip = %d entries, want 2", len(cfg.Sources))
	}
	// Two sources coexist; the enabled-config gate must accept the pair
	// (github + webhook) and reject an unknown kind.
	if err := cfg.ValidateEnabled(); err != nil {
		t.Errorf("ValidateEnabled(github+webhook sources): %v, want accepted", err)
	}
	bad := cfg
	bad.Sources = []config.IntakeSource{{Kind: "jira"}}
	if err := bad.ValidateEnabled(); err == nil {
		t.Errorf("ValidateEnabled(kind=jira): accepted, want rejection (registry knows only shipped kinds)")
	}
}
