package http

// Session-scoped route ownership filter (delta-C C-03).
//
// GET /api/v1/sessions/{id} resolves its session through
// GetSessionViewable(viewerFromContext(ctx)), so a session owned by another
// user answers exactly like a missing one. The session-id routes added by the
// session-fidelity wave — /lineage, /export and /usage/session/{id} — read the
// store (or the session.export RPC) straight through and served another
// owner's ids, titles, messages and token/cost totals to any authenticated
// caller. They now consult this guard first and keep their own
// missing-session response shape on refusal, so an invisible session stays
// indistinguishable from an absent one on every route (no existence oracle).
//
// The pre-existing session-id reads took the same gap and are filtered the
// same way (C-03 follow-up): /messages, /tree and /branches answer their
// route's own missing-session shape (a 200 with an empty payload, because the
// store answers empty for an unknown id), and PATCH /sessions/{id} (archive /
// rename) answers its route's 404 through the identical shared call, so the
// two refusals are one body.

import (
	"context"

	"github.com/bhodgens/meept/internal/services"
)

// sessionReadableByViewer reports whether the request's viewer may read the
// session-scoped resource for id. It applies the SAME ownership filter as
// GET /api/v1/sessions/{id} — a session owned by another user reports false,
// identical to a missing one — through the shared GetSessionViewable path.
//
// A server with no session service (degraded boot, or a directly-constructed
// unit-test server) reports true: with no store to consult there is no
// ownership data to filter on, which is how every sibling session handler
// degrades.
func (s *Server) sessionReadableByViewer(ctx context.Context, id string) bool {
	if s.services == nil || s.services.Session == nil {
		return true
	}
	_, err := s.services.Session.GetSessionViewable(ctx,
		services.GetSessionRequest{ID: id}, viewerFromContext(ctx))
	return err == nil
}
