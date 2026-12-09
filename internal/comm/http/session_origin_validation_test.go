package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/session"
)

// Pins for bughunt 2026-12-08 D F1 (HTTP surface): an unknown ?origin= value
// on GET /api/v1/sessions is a 400 naming the valid set, never a silent
// zero-row/unfiltered listing. Valid values pass through; absent stays ALL.

func TestSessionListOriginInvalidIs400(t *testing.T) {
	srv := newArchiveTestServer(t)

	r := httptest.NewRequest(http.MethodGet, "/api/v1/sessions?origin=nonsense", nil)
	rr := httptest.NewRecorder()
	srv.handleSessionList(rr, r)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("unknown origin: expected 400, got %d: %s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	if !strings.Contains(body, "nonsense") {
		t.Fatalf("400 body must name the bad value, got: %s", body)
	}
	if !strings.Contains(body, "valid origins") || !strings.Contains(body, session.ValidOriginsList) {
		t.Fatalf("400 body must carry the valid origin list, got: %s", body)
	}
}

func TestSessionListOriginValidStillPasses(t *testing.T) {
	srv := newArchiveTestServer(t)

	// Valid value passes validation (200 from the handler; the store may
	// legitimately hold zero rows of that bucket).
	r := httptest.NewRequest(http.MethodGet, "/api/v1/sessions?origin=tui", nil)
	rr := httptest.NewRecorder()
	srv.handleSessionList(rr, r)
	if rr.Code != http.StatusOK {
		t.Fatalf("valid origin must pass validation, got %d: %s", rr.Code, rr.Body.String())
	}

	// Absent ?origin= stays the ALL-rows legacy identity.
	r = httptest.NewRequest(http.MethodGet, "/api/v1/sessions", nil)
	rr = httptest.NewRecorder()
	srv.handleSessionList(rr, r)
	if rr.Code != http.StatusOK {
		t.Fatalf("absent origin must stay valid, got %d: %s", rr.Code, rr.Body.String())
	}

	// Parsing still splits valid comma lists into the allow-list.
	r = httptest.NewRequest(http.MethodGet, "/api/v1/sessions?origin=tui,cli", nil)
	opts := parseSessionListQuery(r)
	if strings.Join(opts.OriginAny, ",") != "tui,cli" || opts.OriginError != nil {
		t.Fatalf("parseSessionListQuery origin=tui,cli: OriginAny=%v err=%v", opts.OriginAny, opts.OriginError)
	}
}
