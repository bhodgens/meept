package session

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
	sid "github.com/bhodgens/meept/pkg/id"
)

// collectionsSchema is the additive DDL for session collections (contract C1).
// Idempotent: every statement uses IF NOT EXISTS, so re-opening a database
// never rewrites existing rows.
const collectionsSchema = `
CREATE TABLE IF NOT EXISTS session_collections (
	id          TEXT PRIMARY KEY,
	owner_id    TEXT NOT NULL DEFAULT '',
	name        TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	created_at  TEXT NOT NULL,
	updated_at  TEXT NOT NULL,
	UNIQUE(owner_id, name)
);

CREATE TABLE IF NOT EXISTS session_collection_members (
	collection_id TEXT NOT NULL REFERENCES session_collections(id) ON DELETE CASCADE,
	session_id    TEXT NOT NULL,
	position      INTEGER NOT NULL DEFAULT 0,
	note          TEXT NOT NULL DEFAULT '',
	added_at      TEXT NOT NULL,
	added_by      TEXT NOT NULL DEFAULT '',
	UNIQUE(collection_id, session_id)
);

CREATE INDEX IF NOT EXISTS idx_session_collection_members_session ON session_collection_members(session_id);
`

// sqlQueryer is the subset of *sql.DB / *sql.Tx used by the collection read
// helpers so the same query code runs inside and outside a transaction.
type sqlQueryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// isCollectionNameConflict reports whether a SQLite error is the
// UNIQUE(owner_id, name) constraint on session_collections.
func isCollectionNameConflict(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") &&
		(strings.Contains(msg, "session_collections.owner_id") || strings.Contains(msg, "session_collections.name"))
}

// collectionMemberIDsQuery returns the ordered member session ids for one
// collection.
func collectionMemberIDsQuery(q sqlQueryer, collectionID string) ([]string, error) {
	rows, err := q.Query(`SELECT session_id FROM session_collection_members WHERE collection_id = ? ORDER BY position ASC, added_at ASC, session_id ASC`, collectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]string, 0)
	for rows.Next() {
		var sessionID string
		if err := rows.Scan(&sessionID); err != nil {
			return nil, err
		}
		ids = append(ids, sessionID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

// collectionByIDQuery loads one collection with its ordered MemberIDs.
func collectionByIDQuery(q sqlQueryer, collectionID string) (*Collection, error) {
	var c Collection
	err := q.QueryRow(`SELECT id, owner_id, name, description, created_at, updated_at FROM session_collections WHERE id = ?`, collectionID).
		Scan(&c.ID, &c.OwnerID, &c.Name, &c.Description, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCollectionNotFound
	}
	if err != nil {
		return nil, err
	}
	ids, err := collectionMemberIDsQuery(q, c.ID)
	if err != nil {
		return nil, err
	}
	c.MemberIDs = ids
	return &c, nil
}

// CreateCollection inserts a collection and any create-time members in one
// transaction.
func (s *SQLiteStore) CreateCollection(ctx context.Context, p CollectionCreateParams) (*Collection, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("create collection: %w", err)
	}
	name, err := normalizeCollectionName(p.Name)
	if err != nil {
		return nil, fmt.Errorf("create collection: %w", err)
	}
	id := p.ID
	if id == "" {
		id = sid.Generate("coll-")
	}
	now := migrate.IsoTime(time.Now())
	memberIDs := normalizeCollectionMemberIDs(p.MemberIDs)

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin() //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("create collection: begin: %w", err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) { //nolint:mutexio // mutex serializes sqlite connection access; rollback bound to protected conn
			s.logger.Warn("create collection rollback failed", "error", rErr)
		}
	}()

	// Pre-check inside the transaction for a clear duplicate signal; the
	// UNIQUE(owner_id, name) constraint remains the race-safe authority.
	var one int
	err = tx.QueryRow(`SELECT 1 FROM session_collections WHERE owner_id = ? AND name = ?`, p.OwnerID, name).Scan(&one) //nolint:mutexio // mutex serializes sqlite connection access
	if err == nil {
		return nil, ErrCollectionNameTaken
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("create collection: duplicate check: %w", err)
	}

	if _, err := tx.Exec( //nolint:mutexio // mutex serializes sqlite connection access
		`INSERT INTO session_collections (id, owner_id, name, description, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, p.OwnerID, name, p.Description, now, now,
	); err != nil {
		if isCollectionNameConflict(err) {
			return nil, ErrCollectionNameTaken
		}
		return nil, fmt.Errorf("create collection: insert: %w", err)
	}

	for i, sessionID := range memberIDs {
		if _, err := tx.Exec( //nolint:mutexio // mutex serializes sqlite connection access
			`INSERT INTO session_collection_members (collection_id, session_id, position, note, added_at, added_by) VALUES (?, ?, ?, ?, ?, ?)`,
			id, sessionID, i, "", now, p.AddedBy,
		); err != nil {
			return nil, fmt.Errorf("create collection: insert member %s: %w", sessionID, err)
		}
	}

	if err := tx.Commit(); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		return nil, fmt.Errorf("create collection: commit: %w", err)
	}

	return &Collection{
		ID:          id,
		OwnerID:     p.OwnerID,
		Name:        name,
		Description: p.Description,
		CreatedAt:   now,
		UpdatedAt:   now,
		MemberIDs:   memberIDs,
	}, nil
}

// UpdateCollection applies a partial update (name and/or description) and
// refreshes updated_at.
func (s *SQLiteStore) UpdateCollection(ctx context.Context, id string, p CollectionUpdateParams) (*Collection, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("update collection: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin() //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("update collection: begin: %w", err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) { //nolint:mutexio // mutex serializes sqlite connection access; rollback bound to protected conn
			s.logger.Warn("update collection rollback failed", "error", rErr)
		}
	}()

	current, err := collectionByIDQuery(tx, id)
	if err != nil {
		if errors.Is(err, ErrCollectionNotFound) {
			return nil, ErrCollectionNotFound
		}
		return nil, fmt.Errorf("update collection: load: %w", err)
	}

	newName := current.Name
	if p.Name != nil {
		normalized, err := normalizeCollectionName(*p.Name)
		if err != nil {
			return nil, fmt.Errorf("update collection: %w", err)
		}
		newName = normalized
	}
	newDescription := current.Description
	if p.Description != nil {
		newDescription = *p.Description
	}
	now := migrate.IsoTime(time.Now())

	if _, err := tx.Exec( //nolint:mutexio // mutex serializes sqlite connection access
		`UPDATE session_collections SET name = ?, description = ?, updated_at = ? WHERE id = ?`,
		newName, newDescription, now, id,
	); err != nil {
		if isCollectionNameConflict(err) {
			return nil, ErrCollectionNameTaken
		}
		return nil, fmt.Errorf("update collection: update: %w", err)
	}

	updated, err := collectionByIDQuery(tx, id)
	if err != nil {
		return nil, fmt.Errorf("update collection: reload: %w", err)
	}
	if err := tx.Commit(); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		return nil, fmt.Errorf("update collection: commit: %w", err)
	}
	return updated, nil
}

// DeleteCollection removes a collection and its membership rows in one
// transaction. Sessions are never touched.
func (s *SQLiteStore) DeleteCollection(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("delete collection: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin() //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("delete collection: begin: %w", err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) { //nolint:mutexio // mutex serializes sqlite connection access; rollback bound to protected conn
			s.logger.Warn("delete collection rollback failed", "error", rErr)
		}
	}()

	if _, err := tx.Exec(`DELETE FROM session_collection_members WHERE collection_id = ?`, id); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		return fmt.Errorf("delete collection: members: %w", err)
	}
	res, err := tx.Exec(`DELETE FROM session_collections WHERE id = ?`, id) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("delete collection: delete: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete collection: rows affected: %w", err)
	}
	if rows == 0 {
		return ErrCollectionNotFound
	}
	if err := tx.Commit(); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		return fmt.Errorf("delete collection: commit: %w", err)
	}
	return nil
}

// GetCollection returns one collection with its ordered MemberIDs.
func (s *SQLiteStore) GetCollection(ctx context.Context, id string) (*Collection, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("get collection: %w", err)
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	c, err := collectionByIDQuery(s.db, id)
	if err != nil {
		if errors.Is(err, ErrCollectionNotFound) {
			return nil, ErrCollectionNotFound
		}
		return nil, fmt.Errorf("get collection: %w", err)
	}
	return c, nil
}

// ListCollections returns collections ordered by created_at ASC, id ASC. An
// empty ownerID lists every owner's collections; a non-empty ownerID filters
// by owner_id.
func (s *SQLiteStore) ListCollections(ctx context.Context, ownerID string) ([]*Collection, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("list collections: %w", err)
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	query := `SELECT id, owner_id, name, description, created_at, updated_at FROM session_collections`
	args := make([]any, 0, 1)
	if ownerID != "" {
		query += ` WHERE owner_id = ?`
		args = append(args, ownerID)
	}
	query += ` ORDER BY created_at ASC, id ASC`
	rows, err := s.db.Query(query, args...) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("list collections: query: %w", err)
	}
	defer rows.Close()

	out := make([]*Collection, 0)
	for rows.Next() {
		var c Collection
		if err := rows.Scan(&c.ID, &c.OwnerID, &c.Name, &c.Description, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, fmt.Errorf("list collections: scan: %w", err)
		}
		out = append(out, &c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list collections: rows: %w", err)
	}
	for _, c := range out {
		ids, err := collectionMemberIDsQuery(s.db, c.ID)
		if err != nil {
			return nil, fmt.Errorf("list collections: members for %s: %w", c.ID, err)
		}
		c.MemberIDs = ids
	}
	return out, nil
}

// AddCollectionMember adds a session to a collection. It is idempotent: an
// existing pair is a no-op with its position unchanged. A new member gets
// position = max(position)+1.
func (s *SQLiteStore) AddCollectionMember(ctx context.Context, collectionID, sessionID, note, addedBy string) (*Collection, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("add collection member: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin() //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("add collection member: begin: %w", err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) { //nolint:mutexio // mutex serializes sqlite connection access; rollback bound to protected conn
			s.logger.Warn("add collection member rollback failed", "error", rErr)
		}
	}()

	var one int
	err = tx.QueryRow(`SELECT 1 FROM session_collections WHERE id = ?`, collectionID).Scan(&one) //nolint:mutexio // mutex serializes sqlite connection access
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCollectionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("add collection member: collection lookup: %w", err)
	}

	var existing int
	err = tx.QueryRow(`SELECT 1 FROM session_collection_members WHERE collection_id = ? AND session_id = ?`, collectionID, sessionID).Scan(&existing) //nolint:mutexio // mutex serializes sqlite connection access
	alreadyMember := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("add collection member: membership lookup: %w", err)
	}

	if !alreadyMember {
		var maxPosition int
		if err := tx.QueryRow(`SELECT COALESCE(MAX(position), -1) FROM session_collection_members WHERE collection_id = ?`, collectionID).Scan(&maxPosition); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
			return nil, fmt.Errorf("add collection member: max position: %w", err)
		}
		now := migrate.IsoTime(time.Now())
		if _, err := tx.Exec( //nolint:mutexio // mutex serializes sqlite connection access
			`INSERT INTO session_collection_members (collection_id, session_id, position, note, added_at, added_by) VALUES (?, ?, ?, ?, ?, ?)`,
			collectionID, sessionID, maxPosition+1, note, now, addedBy,
		); err != nil {
			// A concurrent duplicate (unique pair) is idempotent.
			if !strings.Contains(err.Error(), "UNIQUE constraint failed") {
				return nil, fmt.Errorf("add collection member: insert: %w", err)
			}
		}
	}

	updated, err := collectionByIDQuery(tx, collectionID)
	if err != nil {
		if errors.Is(err, ErrCollectionNotFound) {
			return nil, ErrCollectionNotFound
		}
		return nil, fmt.Errorf("add collection member: reload: %w", err)
	}
	if err := tx.Commit(); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		return nil, fmt.Errorf("add collection member: commit: %w", err)
	}
	return updated, nil
}

// RemoveCollectionMember removes a session from a collection. It is
// idempotent: a missing pair is a no-op returning the current collection.
func (s *SQLiteStore) RemoveCollectionMember(ctx context.Context, collectionID, sessionID string) (*Collection, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("remove collection member: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin() //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("remove collection member: begin: %w", err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) { //nolint:mutexio // mutex serializes sqlite connection access; rollback bound to protected conn
			s.logger.Warn("remove collection member rollback failed", "error", rErr)
		}
	}()

	var one int
	err = tx.QueryRow(`SELECT 1 FROM session_collections WHERE id = ?`, collectionID).Scan(&one) //nolint:mutexio // mutex serializes sqlite connection access
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCollectionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("remove collection member: collection lookup: %w", err)
	}

	if _, err := tx.Exec(`DELETE FROM session_collection_members WHERE collection_id = ? AND session_id = ?`, collectionID, sessionID); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		return nil, fmt.Errorf("remove collection member: delete: %w", err)
	}

	updated, err := collectionByIDQuery(tx, collectionID)
	if err != nil {
		return nil, fmt.Errorf("remove collection member: reload: %w", err)
	}
	if err := tx.Commit(); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		return nil, fmt.Errorf("remove collection member: commit: %w", err)
	}
	return updated, nil
}

// CollectionIDsForSession returns the ids of collections containing the
// session, ordered by created_at ASC, id ASC. Unknown session ids return an
// empty slice.
func (s *SQLiteStore) CollectionIDsForSession(ctx context.Context, sessionID string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("collection ids for session: %w", err)
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	rows, err := s.db.Query( //nolint:mutexio // mutex serializes sqlite connection access
		`SELECT c.id FROM session_collections c JOIN session_collection_members m ON m.collection_id = c.id WHERE m.session_id = ? ORDER BY c.created_at ASC, c.id ASC`,
		sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("collection ids for session: query: %w", err)
	}
	defer rows.Close()

	out := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("collection ids for session: scan: %w", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("collection ids for session: rows: %w", err)
	}
	return out, nil
}

// ListCollectionMembers returns one collection's members ordered by
// position ASC, added_at ASC, session_id ASC. Unknown collection ids return
// ErrCollectionNotFound.
func (s *SQLiteStore) ListCollectionMembers(ctx context.Context, collectionID string) ([]CollectionMember, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("list collection members: %w", err)
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	var one int
	err := s.db.QueryRow(`SELECT 1 FROM session_collections WHERE id = ?`, collectionID).Scan(&one) //nolint:mutexio // mutex serializes sqlite connection access
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCollectionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("list collection members: collection lookup: %w", err)
	}

	rows, err := s.db.Query( //nolint:mutexio // mutex serializes sqlite connection access
		`SELECT collection_id, session_id, position, note, added_at, added_by FROM session_collection_members WHERE collection_id = ? ORDER BY position ASC, added_at ASC, session_id ASC`,
		collectionID,
	)
	if err != nil {
		return nil, fmt.Errorf("list collection members: query: %w", err)
	}
	defer rows.Close()

	out := make([]CollectionMember, 0)
	for rows.Next() {
		var m CollectionMember
		if err := rows.Scan(&m.CollectionID, &m.SessionID, &m.Position, &m.Note, &m.AddedAt, &m.AddedBy); err != nil {
			return nil, fmt.Errorf("list collection members: scan: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list collection members: rows: %w", err)
	}
	return out, nil
}

// deleteSessionCollectionMemberships removes a session's membership rows when
// the session itself is deleted. Called by Delete while s.mu is held.
func (s *SQLiteStore) deleteSessionCollectionMemberships(sessionID string) {
	if _, err := s.db.Exec(`DELETE FROM session_collection_members WHERE session_id = ?`, sessionID); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		s.logger.Warn("Delete: collection membership cleanup failed", "session_id", sessionID, "error", err)
	}
}
