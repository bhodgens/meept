package session

import (
	"errors"
	"fmt"
	"strings"
)

// Session collections (session-collections C1): named retention groups of
// sessions. A collection is owner-scoped and carries an ordered membership
// list. This file holds the pure data model, sentinel errors, and validation
// helpers shared by both stores; no database/sql imports live here (the
// SQLite implementation is collections_sqlite.go, the in-memory one is
// collections_memory.go).

// Collection is a named group of sessions and automations owned by an owner
// (or unowned when OwnerID is ""). MemberIDs and AutomationIDs are always
// non-nil and ordered the same way as ListCollectionMembers /
// ListCollectionAutomations (position ASC, added_at ASC, id ASC).
type Collection struct {
	ID            string   `json:"id"`
	OwnerID       string   `json:"owner_id"`
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	CreatedAt     string   `json:"created_at"`
	UpdatedAt     string   `json:"updated_at"`
	MemberIDs     []string `json:"member_ids"`
	AutomationIDs []string `json:"automation_ids"`
}

// CollectionMember is one session's membership row in a collection.
type CollectionMember struct {
	CollectionID string `json:"collection_id"`
	SessionID    string `json:"session_id"`
	Position     int    `json:"position"`
	Note         string `json:"note"`
	AddedAt      string `json:"added_at"`
	AddedBy      string `json:"added_by"`
}

// CollectionAutomation is one automation's membership row in a collection
// (issue #541).
type CollectionAutomation struct {
	CollectionID string `json:"collection_id"`
	AutomationID string `json:"automation_id"`
	Position     int    `json:"position"`
	AddedAt      string `json:"added_at"`
	AddedBy      string `json:"added_by"`
}

// CollectionCreateParams is the input for Store.CreateCollection. ID is
// optional; an empty ID mints id.Generate("coll-").
type CollectionCreateParams struct {
	ID            string
	OwnerID       string
	Name          string
	Description   string
	MemberIDs     []string
	AutomationIDs []string
	AddedBy       string
}

// CollectionUpdateParams is the partial update input for
// Store.UpdateCollection. Nil pointers leave the field unchanged.
type CollectionUpdateParams struct {
	Name        *string
	Description *string
}

// ErrCollectionNameTaken is returned when a collection name collides with an
// existing collection of the same owner.
var ErrCollectionNameTaken = errors.New("collection name already exists")

// ErrCollectionNotFound is returned for operations against an unknown
// collection id.
var ErrCollectionNotFound = errors.New("collection not found")

// normalizeCollectionName trims and validates a collection name. Names are
// trimmed before storage; empty or whitespace-only names are rejected.
func normalizeCollectionName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", fmt.Errorf("collection name must not be empty")
	}
	return name, nil
}

// normalizeCollectionMemberIDs drops empty ids and duplicates while keeping
// first-seen order, so a create-time member list produces deterministic
// positions and cannot violate the (collection_id, session_id) uniqueness
// constraint.
func normalizeCollectionMemberIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// collectionMembersLess is the canonical member ordering shared by both
// stores: position ASC, added_at ASC, session_id ASC.
func collectionMembersLess(a, b CollectionMember) bool {
	if a.Position != b.Position {
		return a.Position < b.Position
	}
	if a.AddedAt != b.AddedAt {
		return a.AddedAt < b.AddedAt
	}
	return a.SessionID < b.SessionID
}

// normalizeCollectionAutomationIDs drops empty ids and duplicates while
// keeping first-seen order (mirrors normalizeCollectionMemberIDs).
func normalizeCollectionAutomationIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// collectionAutomationsLess is the canonical automation-member ordering shared
// by both stores: position ASC, added_at ASC, automation_id ASC.
func collectionAutomationsLess(a, b CollectionAutomation) bool {
	if a.Position != b.Position {
		return a.Position < b.Position
	}
	if a.AddedAt != b.AddedAt {
		return a.AddedAt < b.AddedAt
	}
	return a.AutomationID < b.AutomationID
}
