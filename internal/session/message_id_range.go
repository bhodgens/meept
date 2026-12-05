package session

import (
	"database/sql"
	"fmt"
	"time"
)

// GetMessageIDRange returns the persisted messages whose IDs fall in
// [fromID, toID] for the session, ordered by id ascending.
//
// Context-engineering branch 04 leaf 02 (C6): the background progressive
// summarizer snapshots the completed turn range as MESSAGE IDs (stable
// across concurrent appends — never offsets, which shift when history is
// rewritten/compacted) and re-reads the exact range when the background job
// serializes its segment. This is the ID-range read that accessor needs.
//
// Pure query: reads only, no writes, no lifecycle side effects. The range
// bounds are inclusive. A session with no rows in range returns a nil slice
// and no error (the caller decides whether that is a no-op or an error).
func (s *SQLiteStore) GetMessageIDRange(sessionID string, fromID, toID int64) ([]Message, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rows, err := s.db.Query(`
		SELECT id, session_id, role, content, timestamp, parent_id, entry_type, branch_id, model, agent_id, name, tool_call_id, parts, metadata
		FROM session_messages
		WHERE session_id = ? AND id >= ? AND id <= ?
		ORDER BY id`, sessionID, fromID, toID) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return nil, fmt.Errorf("failed to query message id range: %w", err)
	}
	defer rows.Close()

	var messages []Message
	for rows.Next() {
		var msg Message
		var ts string
		var parentID sql.NullInt64
		var entryType, branchID, model, agentID, name, toolCallID, partsJSON, metadataCol sql.NullString
		if err := rows.Scan(&msg.ID, &msg.SessionID, &msg.Role, &msg.Content, &ts, &parentID, &entryType, &branchID, &model, &agentID, &name, &toolCallID, &partsJSON, &metadataCol); err != nil {
			return nil, fmt.Errorf("failed to scan message in id range: %w", err)
		}
		msg.Metadata = scanMetadataJSON(metadataCol)
		if t, err := time.Parse(time.RFC3339, ts); err == nil {
			msg.Timestamp = t
		}
		if parentID.Valid {
			msg.ParentID = &parentID.Int64
		}
		messages = append(messages, msg)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate message id range: %w", err)
	}
	return messages, nil
}

// GetMessageIDRange is the MemoryStore twin of the SQLiteStore ID-range
// read (same semantics: inclusive bounds, id-ascending, nil slice when
// empty, pure query).
func (s *MemoryStore) GetMessageIDRange(sessionID string, fromID, toID int64) ([]Message, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	msgs := s.messages[sessionID]
	var out []Message
	for _, msg := range msgs {
		if msg.ID >= fromID && msg.ID <= toID {
			out = append(out, msg)
		}
	}
	return out, nil
}
