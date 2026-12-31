package http

import (
	"errors"
	"net/http"
	"strings"

	"github.com/bhodgens/meept/internal/session"
)

// Session collections HTTP surface (session-collections C4).
//
// Routes live under /api/v1/session-collections and reach the session store
// directly through s.services.SessionStore (the registry field already exposed
// for MCP handler access and wired in the daemon), so no new service type is
// introduced. Owner scoping mirrors the sessions API: when
// IdentityFromContext yields a principal its UserID scopes the list and stamps
// create-time ownership; legacy mode (no identity) leaves owner_id "" (list
// returns every owner's collections).
//
// Error mapping: ErrCollectionNotFound -> 404, ErrCollectionNameTaken -> 409,
// empty/whitespace name -> 400; everything else goes through
// handleServiceError.

// collectionStore returns the session store used by the collection handlers.
// It writes a 503 and returns nil when the registry or store is unavailable.
func (s *Server) collectionStore(w http.ResponseWriter) session.Store {
	if s.services == nil || s.services.SessionStore == nil {
		s.writeError(w, http.StatusServiceUnavailable, "session store not available")
		return nil
	}
	return s.services.SessionStore
}

// writeCollectionError maps collection store errors onto HTTP statuses.
func (s *Server) writeCollectionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, session.ErrCollectionNotFound):
		s.writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, session.ErrCollectionNameTaken):
		s.writeError(w, http.StatusConflict, err.Error())
	case strings.Contains(err.Error(), "must not be empty"):
		s.writeError(w, http.StatusBadRequest, err.Error())
	default:
		s.handleServiceError(w, err)
	}
}

// collectionCaller returns the authenticated user id and whether an
// authenticated principal is present at all. The boolean distinguishes
// legacy mode (no identity: unfiltered) from a principal whose UserID is
// empty, which must NOT widen to "all owners".
func collectionCaller(r *http.Request) (ownerID string, authenticated bool) {
	if identity, ok := IdentityFromContext(r.Context()); ok && identity != nil {
		return identity.UserID, true
	}
	return "", false
}

// collectionOwnerFromContext returns the authenticated user id, or "" in
// legacy (unauthenticated) mode.
func collectionOwnerFromContext(r *http.Request) string {
	ownerID, _ := collectionCaller(r)
	return ownerID
}

// collectionAccessibleByRequest enforces per-id ownership (G-05). Legacy
// callers (no identity) keep the unfiltered behavior; an authenticated
// principal may act on its own collections and on unowned (owner_id "") ones,
// never on another owner's. R3-04: an authenticated principal with an EMPTY
// user id owns nothing and may act on nothing (fail closed, consistent with
// the list handler and the create refusal).
func collectionAccessibleByRequest(r *http.Request, c *session.Collection) bool {
	if c == nil {
		return false
	}
	ownerID, authenticated := collectionCaller(r)
	if !authenticated {
		return true
	}
	if ownerID == "" {
		return false
	}
	if c.OwnerID == "" {
		return true
	}
	return c.OwnerID == ownerID
}

// loadCollectionForRequest fetches the collection and applies the per-id
// ownership filter. A cross-owner id answers the same 404 as an unknown id
// (no existence oracle) and returns ok=false.
func (s *Server) loadCollectionForRequest(w http.ResponseWriter, r *http.Request, store session.Store, id string) (*session.Collection, bool) {
	c, err := store.GetCollection(r.Context(), id)
	if err != nil {
		s.writeCollectionError(w, err)
		return nil, false
	}
	if !collectionAccessibleByRequest(r, c) {
		s.writeError(w, http.StatusNotFound, session.ErrCollectionNotFound.Error())
		return nil, false
	}
	return c, true
}

// handleSessionCollectionList handles GET /api/v1/session-collections.
func (s *Server) handleSessionCollectionList(w http.ResponseWriter, r *http.Request) {
	store := s.collectionStore(w)
	if store == nil {
		return
	}
	ownerID, authenticated := collectionCaller(r)
	if authenticated && ownerID == "" {
		// An authenticated principal with an empty user id owns nothing; do
		// not let ListCollections("") fall back to every owner's collections.
		s.writeJSON(w, http.StatusOK, map[string]any{"collections": []*session.Collection{}})
		return
	}
	collections, err := store.ListCollections(r.Context(), ownerID)
	if err != nil {
		s.writeCollectionError(w, err)
		return
	}
	if collections == nil {
		collections = []*session.Collection{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"collections": collections})
}

// handleSessionCollectionCreate handles POST /api/v1/session-collections.
func (s *Server) handleSessionCollectionCreate(w http.ResponseWriter, r *http.Request) {
	store := s.collectionStore(w)
	if store == nil {
		return
	}
	var req struct {
		Name          string   `json:"name"`
		Description   string   `json:"description"`
		OwnerID       string   `json:"owner_id"`
		SessionIDs    []string `json:"session_ids"`
		AutomationIDs []string `json:"automation_ids"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		s.writeError(w, http.StatusBadRequest, "collection name must not be empty")
		return
	}
	// Multi-user: the authenticated identity's user id wins over the body
	// (same posture as handleSessionCreate). Legacy mode honors the body.
	ownerID := req.OwnerID
	if identityOwner, authenticated := collectionCaller(r); authenticated {
		// R3-04 / fail closed: an authenticated principal with an empty
		// UserID cannot own a collection. Stamping owner_id "" would mint a
		// row its own list hides (list treats empty-user as owning nothing)
		// while every other authenticated caller could read it. Refuse the
		// create instead of widening an unowned row.
		if identityOwner == "" {
			s.writeError(w, http.StatusForbidden, "authenticated identity has no user id")
			return
		}
		ownerID = identityOwner
	}
	collection, err := store.CreateCollection(r.Context(), session.CollectionCreateParams{
		OwnerID:       ownerID,
		Name:          req.Name,
		Description:   req.Description,
		MemberIDs:     req.SessionIDs,
		AutomationIDs: req.AutomationIDs,
		AddedBy:       ownerID,
	})
	if err != nil {
		s.writeCollectionError(w, err)
		return
	}
	s.writeJSON(w, http.StatusCreated, collection)
}

// handleSessionCollectionGet handles GET /api/v1/session-collections/{id}.
func (s *Server) handleSessionCollectionGet(w http.ResponseWriter, r *http.Request) {
	store := s.collectionStore(w)
	if store == nil {
		return
	}
	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "collection id is required")
		return
	}
	collection, ok := s.loadCollectionForRequest(w, r, store, id)
	if !ok {
		return
	}
	members, err := store.ListCollectionMembers(r.Context(), id)
	if err != nil {
		s.writeCollectionError(w, err)
		return
	}
	if members == nil {
		members = []session.CollectionMember{}
	}
	automations, err := store.ListCollectionAutomations(r.Context(), id)
	if err != nil {
		s.writeCollectionError(w, err)
		return
	}
	if automations == nil {
		automations = []session.CollectionAutomation{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"collection":  collection,
		"members":     members,
		"automations": automations,
	})
}

// handleSessionCollectionUpdate handles PATCH /api/v1/session-collections/{id}.
func (s *Server) handleSessionCollectionUpdate(w http.ResponseWriter, r *http.Request) {
	store := s.collectionStore(w)
	if store == nil {
		return
	}
	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "collection id is required")
		return
	}
	if _, ok := s.loadCollectionForRequest(w, r, store, id); !ok {
		return
	}
	var req struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}
	if req.Name != nil && strings.TrimSpace(*req.Name) == "" {
		s.writeError(w, http.StatusBadRequest, "collection name must not be empty")
		return
	}
	collection, err := store.UpdateCollection(r.Context(), id, session.CollectionUpdateParams{
		Name:        req.Name,
		Description: req.Description,
	})
	if err != nil {
		s.writeCollectionError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, collection)
}

// handleSessionCollectionDelete handles DELETE /api/v1/session-collections/{id}.
func (s *Server) handleSessionCollectionDelete(w http.ResponseWriter, r *http.Request) {
	store := s.collectionStore(w)
	if store == nil {
		return
	}
	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "collection id is required")
		return
	}
	if _, ok := s.loadCollectionForRequest(w, r, store, id); !ok {
		return
	}
	if err := store.DeleteCollection(r.Context(), id); err != nil {
		s.writeCollectionError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{})
}

// handleSessionCollectionAddMember handles
// POST /api/v1/session-collections/{id}/members.
func (s *Server) handleSessionCollectionAddMember(w http.ResponseWriter, r *http.Request) {
	store := s.collectionStore(w)
	if store == nil {
		return
	}
	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "collection id is required")
		return
	}
	if _, ok := s.loadCollectionForRequest(w, r, store, id); !ok {
		return
	}
	var req struct {
		SessionID    string `json:"session_id"`
		AutomationID string `json:"automation_id"`
		Note         string `json:"note"`
	}
	if !s.readJSON(w, r, &req) {
		return
	}
	hasSession := req.SessionID != ""
	hasAutomation := req.AutomationID != ""
	if hasSession == hasAutomation {
		s.writeError(w, http.StatusBadRequest, "exactly one of session_id or automation_id is required")
		return
	}
	var (
		collection *session.Collection
		err        error
	)
	if hasAutomation {
		collection, err = store.AddCollectionAutomation(r.Context(), id, req.AutomationID, collectionOwnerFromContext(r))
	} else {
		collection, err = store.AddCollectionMember(r.Context(), id, req.SessionID, req.Note, collectionOwnerFromContext(r))
	}
	if err != nil {
		s.writeCollectionError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, collection)
}

// handleSessionCollectionRemoveMember handles
// DELETE /api/v1/session-collections/{id}/members/{session_id}. The optional
// ?kind=automation query selects automation membership removal; any other value
// (including absent) removes a session member.
func (s *Server) handleSessionCollectionRemoveMember(w http.ResponseWriter, r *http.Request) {
	store := s.collectionStore(w)
	if store == nil {
		return
	}
	id := r.PathValue("id")
	if id == "" {
		s.writeError(w, http.StatusBadRequest, "collection id is required")
		return
	}
	memberID := r.PathValue("session_id")
	if memberID == "" {
		s.writeError(w, http.StatusBadRequest, "session id is required")
		return
	}
	if _, ok := s.loadCollectionForRequest(w, r, store, id); !ok {
		return
	}
	kind := r.URL.Query().Get("kind")
	if kind != "" && kind != "session" && kind != "automation" {
		s.writeError(w, http.StatusBadRequest, "kind must be session or automation")
		return
	}
	var (
		collection *session.Collection
		err        error
	)
	if kind == "automation" {
		collection, err = store.RemoveCollectionAutomation(r.Context(), id, memberID)
	} else {
		collection, err = store.RemoveCollectionMember(r.Context(), id, memberID)
	}
	if err != nil {
		s.writeCollectionError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, collection)
}
