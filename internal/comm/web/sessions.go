package web

import (
	"net/http"

	"github.com/bhodgens/meept/internal/session"
)

// handleSessionsList handles GET /api/v1/sessions.
//
// Origin parity with the modern HTTP surface (bughunt 2026-12-08 D F3):
// ?origin= is parsed through the same validation (session.ValidOrigin; the
// empty string is the legacy bucket) and, when the session manager supports
// it (SessionOriginFilterer), applied with the same store predicate the
// modern path uses. An unknown origin is a 400-shaped error naming the
// valid values, never a silent unfiltered listing.
func (s *Server) handleSessionsList(w http.ResponseWriter, r *http.Request) {
	if s.sessionManager == nil {
		s.writeJSON(w, http.StatusOK, map[string]any{
			"sessions": []any{},
			KeyCount:   0,
			KeyMessage: "session management not configured",
		})
		return
	}

	var originAny []string
	if raw := r.URL.Query().Get("origin"); raw != "" {
		originAny = session.SplitOriginQuery(raw)
		if err := session.ValidateOrigins(originAny); err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	var (
		sessions []SessionInfo
		err      error
	)
	switch fm := s.sessionManager.(type) {
	case SessionOriginFilterer:
		sessions, err = fm.ListSessionsByOrigin(r.Context(), originAny)
	default:
		// No origin filtering available: an absent ?origin= keeps the
		// legacy identity; a present ?origin= without filtering support
		// is a 501-shaped gap rather than silently ignoring the filter.
		if originAny != nil {
			s.writeError(w, http.StatusNotImplemented,
				"origin filtering not supported by this session manager")
			return
		}
		sessions, err = s.sessionManager.ListSessions(r.Context())
	}
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "failed to list sessions: "+err.Error())
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"sessions": sessions,
		KeyCount:   len(sessions),
	})
}

// handleSessionsCreate handles POST /api/v1/sessions.
func (s *Server) handleSessionsCreate(w http.ResponseWriter, r *http.Request) {
	if s.sessionManager == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session management not configured")
		return
	}

	var req struct {
		Name string `json:"name"`
	}
	if err := readJSON(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Name == "" {
		req.Name = "unnamed session"
	}

	session, err := s.sessionManager.CreateSession(r.Context(), req.Name)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "failed to create session: "+err.Error())
		return
	}

	s.writeJSON(w, http.StatusCreated, session)
}

// handleSessionsGet handles GET /api/v1/sessions/{id}.
func (s *Server) handleSessionsGet(w http.ResponseWriter, r *http.Request) {
	if s.sessionManager == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session management not configured")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	session, err := s.sessionManager.GetSession(r.Context(), id)
	if err != nil {
		s.writeError(w, http.StatusNotFound, "session not found: "+id)
		return
	}

	s.writeJSON(w, http.StatusOK, session)
}

// handleSessionsDelete handles DELETE /api/v1/sessions/{id}.
func (s *Server) handleSessionsDelete(w http.ResponseWriter, r *http.Request) {
	if s.sessionManager == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session management not configured")
		return
	}

	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	if err := s.sessionManager.DeleteSession(r.Context(), id); err != nil {
		s.writeError(w, http.StatusNotFound, "session not found: "+id)
		return
	}

	s.writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
