package session

// store_import.go implements the validated, idempotent session import
// contract (session-fidelity C-G6 / master GC9, leaf 07/06): parse a
// meept-session-v1 JSON document (C-G5 export shape), validate its
// structure (format/schema version, roles, entry types, message-id graph,
// tool-call seq density, content presence), then write the session row,
// every message row (with parent_id / leaf / tool-call message-id remap),
// tool calls and lineage in ONE transaction.
//
// Id policies:
//   new      - mint a fresh session id, stamp sessions.imported_session_id
//              with the source session id; a second import of the same
//              source session is a reported skip (idempotent).
//   preserve - keep the source session id when free; error when taken.
//
// Lineage parent_session_id/parent_kind/parent_message_id are preserved
// verbatim; lineage.children_ids is derived and ignored.
//
// UNTRUSTED BINDING FIELDS (finding A-1): an import document is untrusted
// input, so the session's binding fields are NOT persisted verbatim.
// project_id must name a project that EXISTS in the project store;
// project_path/worktree_path must be absolute, must not be a filesystem
// root, and must lie inside the referenced project's roots (or, when the
// document carries no project_id, inside SOME registered project's roots).
// no_fence is refused outright: the format carries no operator-consent
// marker, so an imported file can never disable path fencing. An importer
// with no project-store access appears as unwired bindings and therefore
// refuses every non-empty binding field rather than guessing.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	sid "github.com/bhodgens/meept/pkg/id"
)

const (
	// ImportPolicyNew mints a fresh session id and records the source
	// session id in sessions.imported_session_id (idempotent by source).
	ImportPolicyNew = "new"
	// ImportPolicyPreserve keeps the source session id when it is free and
	// errors when the id is already taken.
	ImportPolicyPreserve = "preserve"
)

// ImportResult is the C-G6 import outcome. Imported=true means a new
// session row was written; Skipped=true means the source session was
// already imported (Reason explains the skip). SessionID is the imported
// (or existing skipped) session id.
type ImportResult struct {
	SessionID string `json:"session_id"`
	Imported  bool   `json:"imported"`
	Skipped   bool   `json:"skipped"`
	Reason    string `json:"reason,omitempty"`
}

// SessionImporter is the optional store capability for C-G6 import
// (*SQLiteStore implements it). Callers holding a Store can type-assert.
type SessionImporter interface {
	ImportSession(ctx context.Context, data []byte, policy string) (ImportResult, error)
}

// allowedImportRoles is the set of message roles a meept-session-v1
// document may carry.
var allowedImportRoles = map[string]bool{
	"system":    true,
	"user":      true,
	"assistant": true,
	"tool":      true,
}

// allowedImportEntryTypes is the set of persisted entry_type values
// (store.go KeyMessage + branch/compaction/training rows). The empty
// string is the legacy default and normalizes to "message" on write.
var allowedImportEntryTypes = map[string]bool{
	"":               true,
	KeyMessage:       true,
	"tool_iteration": true,
	"branch_point":   true,
	"compaction":     true,
	"summary":        true,
	"anchor":         true,
	"skill_catalog":  true,
}

func importValidationError(format string, args ...any) error {
	return fmt.Errorf("import session: validation: "+format, args...)
}

// ImportSession validates data as a meept-session-v1 document and imports
// it atomically under the requested id policy. Invalid documents and
// policy conflicts leave the store untouched (all validation happens
// before the transaction opens; every write happens inside one tx).
func (s *SQLiteStore) ImportSession(ctx context.Context, data []byte, policy string) (ImportResult, error) {
	if s == nil {
		return ImportResult{}, fmt.Errorf("import session: nil store")
	}
	if err := ctx.Err(); err != nil {
		return ImportResult{}, fmt.Errorf("import session: %w", err)
	}
	if policy != ImportPolicyNew && policy != ImportPolicyPreserve {
		return ImportResult{}, fmt.Errorf("import session: invalid id policy %q (want %q or %q)", policy, ImportPolicyNew, ImportPolicyPreserve)
	}

	doc, err := parseAndValidateImportDocument(data)
	if err != nil {
		return ImportResult{}, err
	}
	sourceID := doc.Session.ID

	// Binding fields are untrusted (finding A-1): resolve them against the
	// project store BEFORE the transaction opens, outside the store lock
	// (the project store is a separate database and must never be queried
	// while this store's mutex is held).
	if err := validateImportBindings(ctx, doc.Session, s.importBindings); err != nil {
		return ImportResult{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return ImportResult{}, fmt.Errorf("import session: begin transaction: %w", err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) { //nolint:mutexio // rollback bound to the mutex-protected connection
			slog.Debug("transaction rollback error", "error", rErr)
		}
	}()

	// Idempotency (policy new): a source session already present as
	// imported_session_id is a reported skip with no writes.
	if policy == ImportPolicyNew {
		var existingID string
		err := tx.QueryRow(`SELECT id FROM sessions WHERE imported_session_id = ? ORDER BY id LIMIT 1`, sourceID).Scan(&existingID) //nolint:mutexio // mutex serializes sqlite connection access
		switch {
		case err == nil:
			return ImportResult{
				SessionID: existingID,
				Skipped:   true,
				Reason:    fmt.Sprintf("session already imported from %s as %s", sourceID, existingID),
			}, nil
		case !errors.Is(err, sql.ErrNoRows):
			return ImportResult{}, fmt.Errorf("import session: check existing import: %w", err)
		}
	}

	// Choose the destination session id.
	var newID string
	switch policy {
	case ImportPolicyNew:
		newID = sid.Generate("session-")
	case ImportPolicyPreserve:
		var taken int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM sessions WHERE id = ?`, sourceID).Scan(&taken); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
			return ImportResult{}, fmt.Errorf("import session: check session id: %w", err)
		}
		if taken > 0 {
			return ImportResult{}, fmt.Errorf("import session: session id %q already exists (id policy preserve)", sourceID)
		}
		newID = sourceID
	}

	convID, err := s.importConversationID(tx, doc, policy)
	if err != nil {
		return ImportResult{}, err
	}

	if err := s.insertImportedSession(tx, doc, newID, convID, sourceID); err != nil {
		return ImportResult{}, err
	}
	if err := s.insertImportedMessages(tx, doc, newID); err != nil {
		return ImportResult{}, err
	}

	if err := tx.Commit(); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		return ImportResult{}, fmt.Errorf("import session: commit: %w", err)
	}
	s.logger.Info("Session imported", "id", newID, "source_session_id", sourceID, "policy", policy, "messages", len(doc.Messages))
	return ImportResult{SessionID: newID, Imported: true}, nil
}

// importConversationID picks the destination conversation_id: policy new
// always mints; policy preserve keeps the source conversation_id when it
// is non-empty and not already used by another row, otherwise mints.
func (s *SQLiteStore) importConversationID(tx *sql.Tx, doc *ExportDocument, policy string) (string, error) {
	if policy == ImportPolicyPreserve && doc.Session.ConversationID != "" {
		var used int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM sessions WHERE conversation_id = ?`, doc.Session.ConversationID).Scan(&used); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
			return "", fmt.Errorf("import session: check conversation id: %w", err)
		}
		if used == 0 {
			return doc.Session.ConversationID, nil
		}
	}
	return sid.Generate("conv-"), nil
}

// insertImportedSession writes the destination sessions row inside the
// import transaction. Creation time, name, description, origin, project
// binding, lineage parent fields, end_reason and imported_session_id are
// carried from the document; leaf_message_id is set after the message
// rows exist (insertImportedMessages).
func (s *SQLiteStore) insertImportedSession(tx *sql.Tx, doc *ExportDocument, newID, convID, sourceID string) error {
	src := doc.Session

	created := src.CreatedAt
	if created.IsZero() {
		created = time.Now().UTC()
	}
	createdStamp := recencyTime(created)
	activity := src.LastActivity
	if activity.IsZero() {
		activity = created
	}
	activityStamp := recencyTime(activity)

	name := src.Name
	if name == "" {
		name = "default"
	}

	detectionJSON := ""
	if src.DetectionContext != nil {
		b, err := json.Marshal(src.DetectionContext)
		if err != nil {
			return fmt.Errorf("import session: encode detection context: %w", err)
		}
		detectionJSON = string(b)
	}

	var lastUserMsgAt any
	if !src.LastUserMessageAt.IsZero() {
		lastUserMsgAt = recencyTime(src.LastUserMessageAt)
	}

	parentID, parentKind, parentMsgID := importLineage(doc)

	// C-G1 import writer: an imported session with no recorded end reason is
	// closed by the import itself; a non-empty source end_reason is preserved
	// verbatim.
	endReason := src.EndReason
	if endReason == "" {
		endReason = EndReasonImport
	}

	_, err := tx.Exec(`
		INSERT INTO sessions (
			id, name, conversation_id, created_at, last_activity,
			attached_clients, worker_ids, description, description_user_set,
			leaf_message_id, project_id, project_path, no_fence, owner_id,
			detection_context, goal_id, employee_id, plan_mode, origin,
			end_reason, parent_session_id, parent_kind, parent_message_id,
			worktree_id, worktree_path, archived, foreground, last_user_message_at,
			schema_version, imported_session_id
		) VALUES (
			?, ?, ?, ?, ?,
			'[]', '[]', ?, ?,
			NULL, ?, ?, ?, ?,
			?, ?, ?, ?, ?,
			?, ?, ?, ?,
			?, ?, ?, ?, ?,
			?, ?
		)`,
		newID, name, convID, createdStamp, activityStamp,
		src.Description, src.DescriptionUserSet,
		src.ProjectID, src.ProjectPath, src.NoFence, src.OwnerID,
		detectionJSON, src.GoalID, src.EmployeeID, src.PlanMode, src.Origin,
		endReason, parentID, parentKind, parentMsgID,
		src.WorktreeID, src.WorktreePath, src.Archived, src.Foreground, lastUserMsgAt,
		SessionFormatVersion, sourceID,
	) //nolint:mutexio // mutex serializes sqlite connection access
	if err != nil {
		return fmt.Errorf("import session: insert session: %w", err)
	}
	return nil
}

// importLineage resolves the lineage fields to preserve: the document's
// lineage block, falling back to the session row's parent fields. The
// derived children_ids block is deliberately ignored.
func importLineage(doc *ExportDocument) (string, string, int64) {
	parentID := doc.Lineage.ParentSessionID
	parentKind := doc.Lineage.ParentKind
	parentMsgID := doc.Lineage.ParentMessageID
	if parentID == "" && parentKind == "" && parentMsgID == 0 && doc.Session != nil {
		parentID = doc.Session.ParentSessionID
		parentKind = doc.Session.ParentKind
		parentMsgID = doc.Session.ParentMessageID
	}
	return parentID, parentKind, parentMsgID
}

// insertImportedMessages writes every message row, its tool calls, remaps
// parent_id links and sets the destination leaf_message_id — all inside
// the caller's transaction. Source message ids (JSON ints) map to new
// autoincrement row ids.
func (s *SQLiteStore) insertImportedMessages(tx *sql.Tx, doc *ExportDocument, newID string) error {
	msgStmt, err := tx.Prepare(`
		INSERT INTO session_messages (session_id, role, content, reasoning, timestamp, parent_id, entry_type, branch_id, model, agent_id, name, tool_call_id, parts, metadata)
		VALUES (?, ?, ?, ?, ?, NULL, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("import session: prepare message insert: %w", err)
	}
	defer msgStmt.Close()

	tcStmt, err := tx.Prepare(`
		INSERT INTO session_tool_calls (message_id, tool_name, tool_call_id, arguments, result, seq, trace_id, span_id)
		VALUES (?, ?, ?, ?, ?, ?, '', '')`)
	if err != nil {
		return fmt.Errorf("import session: prepare tool call insert: %w", err)
	}
	defer tcStmt.Close()

	idMap := make(map[int64]int64, len(doc.Messages))
	for i := range doc.Messages {
		m := &doc.Messages[i]

		entryType := m.EntryType
		if entryType == "" {
			entryType = KeyMessage
		}

		var partsJSON any
		if len(m.Parts) > 0 {
			b, err := json.Marshal(m.Parts)
			if err != nil {
				return fmt.Errorf("import session: messages[%d].parts: encode: %w", i, err)
			}
			partsJSON = string(b)
		}

		res, err := msgStmt.Exec(
			newID, m.Role, m.Content, m.Reasoning, messageTimestamp(m.Timestamp),
			entryType, m.BranchID, m.Model, m.AgentID, m.Name, m.ToolCallID,
			partsJSON, metadataJSON(Message{Metadata: m.Metadata}),
		) //nolint:mutexio // mutex serializes sqlite connection access
		if err != nil {
			return fmt.Errorf("import session: insert message[%d]: %w", i, err)
		}
		newMsgID, err := res.LastInsertId()
		if err != nil {
			return fmt.Errorf("import session: message[%d] id: %w", i, err)
		}
		idMap[m.ID] = newMsgID

		for j := range m.ToolCalls {
			tc := &m.ToolCalls[j]
			if _, err := tcStmt.Exec(newMsgID, tc.Name, tc.ToolCallID, tc.Arguments, tc.Result, tc.Seq); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
				return fmt.Errorf("import session: insert messages[%d].tool_calls[%d]: %w", i, j, err)
			}
		}
	}

	// Remap parent links in a second pass so the source ordering never
	// matters (a parent id can appear after its child in the document).
	for i := range doc.Messages {
		m := &doc.Messages[i]
		if m.ParentID == nil {
			continue
		}
		newParent, ok := idMap[*m.ParentID]
		if !ok {
			return importValidationError("messages[%d].parent_id: %d not in message ids", i, *m.ParentID)
		}
		if _, err := tx.Exec(`UPDATE session_messages SET parent_id = ? WHERE id = ?`, newParent, idMap[m.ID]); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
			return fmt.Errorf("import session: remap messages[%d].parent_id: %w", i, err)
		}
	}

	// Leaf: the source leaf_message_id remapped when present, else the tip
	// of the imported message list; an empty session keeps NULL.
	var newLeaf any
	switch {
	case doc.Session.LeafMessageID != nil:
		mapped, ok := idMap[*doc.Session.LeafMessageID]
		if !ok {
			return importValidationError("session.leaf_message_id: %d not in message ids", *doc.Session.LeafMessageID)
		}
		newLeaf = mapped
	case len(doc.Messages) > 0:
		newLeaf = idMap[doc.Messages[len(doc.Messages)-1].ID]
	}
	if _, err := tx.Exec(`UPDATE sessions SET leaf_message_id = ? WHERE id = ?`, newLeaf, newID); err != nil { //nolint:mutexio // mutex serializes sqlite connection access
		return fmt.Errorf("import session: set leaf_message_id: %w", err)
	}
	return nil
}

// parseAndValidateImportDocument decodes and fully validates a
// meept-session-v1 document. Every rejection names the offending JSON path.
func parseAndValidateImportDocument(data []byte) (*ExportDocument, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, importValidationError("empty document")
	}

	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, fmt.Errorf("import session: parse JSON: %w", err)
	}
	for _, key := range []string{"schema_version", "format", "session", "messages"} {
		if _, ok := top[key]; !ok {
			return nil, importValidationError("missing required field %q", key)
		}
	}

	var schemaVersion int
	if err := json.Unmarshal(top["schema_version"], &schemaVersion); err != nil {
		return nil, importValidationError("schema_version: %w", err)
	}
	if schemaVersion != ExportSchemaVersion {
		return nil, importValidationError("schema_version: got %d, want %d", schemaVersion, ExportSchemaVersion)
	}

	var format string
	if err := json.Unmarshal(top["format"], &format); err != nil {
		return nil, importValidationError("format: %w", err)
	}
	if format != ExportFormat {
		return nil, importValidationError("format: got %q, want %q", format, ExportFormat)
	}

	var doc ExportDocument
	doc.SchemaVersion = schemaVersion
	doc.Format = format
	if raw, ok := top["exported_at"]; ok {
		if err := json.Unmarshal(raw, &doc.ExportedAt); err != nil {
			return nil, importValidationError("exported_at: %w", err)
		}
	}
	if err := json.Unmarshal(top["session"], &doc.Session); err != nil {
		return nil, importValidationError("session: %w", err)
	}
	if doc.Session == nil {
		return nil, importValidationError("session: must be an object")
	}
	if doc.Session.ID == "" {
		return nil, importValidationError("session.id: required")
	}
	if err := validateImportSession(doc.Session); err != nil {
		return nil, err
	}

	rawMessages, err := parseImportMessagesArray(top["messages"])
	if err != nil {
		return nil, err
	}
	msgs := make([]ExportMessage, 0, len(rawMessages))
	seenIDs := make(map[int64]int, len(rawMessages))
	for i, raw := range rawMessages {
		m, err := parseImportMessage(i, raw)
		if err != nil {
			return nil, err
		}
		if _, dup := seenIDs[m.ID]; dup {
			return nil, importValidationError("messages[%d].id: duplicate id %d", i, m.ID)
		}
		seenIDs[m.ID] = i
		msgs = append(msgs, m)
	}
	doc.Messages = msgs

	if err := validateImportTree(msgs, seenIDs); err != nil {
		return nil, err
	}
	if doc.Session.LeafMessageID != nil {
		if *doc.Session.LeafMessageID < 0 {
			return nil, importValidationError("session.leaf_message_id: negative id %d", *doc.Session.LeafMessageID)
		}
		if _, ok := seenIDs[*doc.Session.LeafMessageID]; !ok {
			return nil, importValidationError("session.leaf_message_id: %d not in message ids", *doc.Session.LeafMessageID)
		}
	}

	if raw, ok := top["lineage"]; ok {
		if err := json.Unmarshal(raw, &doc.Lineage); err != nil {
			return nil, importValidationError("lineage: %w", err)
		}
	}
	if err := validateImportLineage(&doc.Lineage, doc.Session); err != nil {
		return nil, err
	}
	return &doc, nil
}

// parseImportMessagesArray requires the messages field to be a JSON array
// and returns its raw elements.
func parseImportMessagesArray(raw json.RawMessage) ([]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, importValidationError("messages: must be an array")
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil, importValidationError("messages: %w", err)
	}
	return items, nil
}

// parseImportMessage decodes and validates one messages[i] element.
func parseImportMessage(i int, raw json.RawMessage) (ExportMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return ExportMessage{}, importValidationError("messages[%d]: must be an object: %w", i, err)
	}
	if _, ok := fields["content"]; !ok {
		return ExportMessage{}, importValidationError("messages[%d].content: missing required field", i)
	}
	var m ExportMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return ExportMessage{}, importValidationError("messages[%d]: %w", i, err)
	}

	if m.ID < 0 {
		return ExportMessage{}, importValidationError("messages[%d].id: negative id %d", i, m.ID)
	}
	if !allowedImportRoles[m.Role] {
		return ExportMessage{}, importValidationError("messages[%d].role: invalid role %q", i, m.Role)
	}
	if !allowedImportEntryTypes[m.EntryType] {
		return ExportMessage{}, importValidationError("messages[%d].entry_type: invalid entry_type %q", i, m.EntryType)
	}
	if m.EntryType == "" {
		m.EntryType = KeyMessage
	}
	if m.EntryType == KeyMessage && m.Content == "" {
		return ExportMessage{}, importValidationError("messages[%d].content: content required for message rows", i)
	}
	if m.ParentID != nil {
		if *m.ParentID < 0 {
			return ExportMessage{}, importValidationError("messages[%d].parent_id: negative id %d", i, *m.ParentID)
		}
	}
	if err := validateImportToolCalls(i, m.ToolCalls); err != nil {
		return ExportMessage{}, err
	}
	return m, nil
}

// validateImportToolCalls requires tool_calls seq values to be dense
// 0..N-1 per message (no gaps, no duplicates, no negatives).
func validateImportToolCalls(msgIdx int, calls []ExportToolCall) error {
	if len(calls) == 0 {
		return nil
	}
	seen := make([]bool, len(calls))
	for j, tc := range calls {
		if tc.Seq < 0 || tc.Seq >= len(calls) || seen[tc.Seq] {
			return importValidationError("messages[%d].tool_calls[%d].seq: seq values must be dense 0..%d (got %d)", msgIdx, j, len(calls)-1, tc.Seq)
		}
		seen[tc.Seq] = true
	}
	return nil
}

// validateImportTree enforces parent_id in-range, acyclic, and a single
// rooted tree when the document carries messages.
func validateImportTree(msgs []ExportMessage, seenIDs map[int64]int) error {
	for i, m := range msgs {
		if m.ParentID != nil {
			if _, ok := seenIDs[*m.ParentID]; !ok {
				return importValidationError("messages[%d].parent_id: %d not in message ids", i, *m.ParentID)
			}
			if *m.ParentID == m.ID {
				return importValidationError("messages[%d].parent_id: message %d cannot be its own parent", i, m.ID)
			}
		}
	}
	if len(msgs) == 0 {
		return nil
	}

	// Cycle detection with a 3-color walk over parent links (state 1 =
	// visiting, state 2 = done); each node is visited at most once.
	state := make(map[int64]int, len(msgs))
	for i := range msgs {
		id := msgs[i].ID
		if state[id] == 2 {
			continue
		}
		path := make([]int64, 0, 8)
		cur := id
		for {
			if state[cur] == 2 {
				break
			}
			if state[cur] == 1 {
				return importValidationError("messages[%d].parent_id: cycle detected at message %d", i, cur)
			}
			state[cur] = 1
			path = append(path, cur)
			idx, ok := seenIDs[cur]
			if !ok {
				break
			}
			parent := msgs[idx].ParentID
			if parent == nil {
				break
			}
			cur = *parent
		}
		for _, n := range path {
			state[n] = 2
		}
	}

	roots := 0
	for _, m := range msgs {
		if m.ParentID == nil {
			roots++
		}
	}
	if roots != 1 {
		return importValidationError("messages: parent_id graph must be a single rooted tree (found %d roots)", roots)
	}
	return nil
}

// validateImportSession checks the session-row fields needed before write.
// The project-store-backed binding checks live in validateImportBindings
// (this parser has no store access).
func validateImportSession(sess *Session) error {
	if err := validateCreateOrigin(sess.Origin); err != nil {
		return importValidationError("session.origin: %w", err)
	}
	if sess.EndReason != "" {
		if err := ValidateEndReason(sess.EndReason); err != nil {
			return importValidationError("session.end_reason: %w", err)
		}
	}
	if sess.ParentMessageID < 0 {
		return importValidationError("session.parent_message_id: negative id %d", sess.ParentMessageID)
	}
	if sess.ParentKind != "" && !validParentKind(sess.ParentKind) {
		return importValidationError("session.parent_kind: invalid kind %q", sess.ParentKind)
	}
	if sess.ParentSessionID != "" && sess.ParentSessionID == sess.ID {
		return importValidationError("session.parent_session_id: session %q cannot be its own parent", sess.ID)
	}
	// no_fence disables the write fence for every later turn, and the
	// meept-session-v1 format carries no operator-consent marker, so an
	// imported document may never set it (finding A-1). Refusal is the
	// default; the operator can enable it deliberately on the imported
	// session afterwards.
	if sess.NoFence {
		return importValidationError("session.no_fence: import documents may not enable no_fence (the %s format carries no operator-consent marker); drop the field and enable it deliberately after import with `meept chat --nofence` or the session.set_nofence RPC", ExportFormat)
	}
	if err := validateImportBindingPath("session.project_path", sess.ProjectPath); err != nil {
		return err
	}
	if err := validateImportBindingPath("session.worktree_path", sess.WorktreePath); err != nil {
		return err
	}
	return nil
}

// ErrImportBindingsUnavailable is returned by an ImportBindings method when
// the store backing that field is not reachable in this daemon (the project
// store, the multi-user identity store, or the employee framework is off).
// The importer treats it as default-deny: the field's non-empty value is
// refused with an actionable message, never trusted.
var ErrImportBindingsUnavailable = errors.New("import bindings store unavailable")

// ImportBindings is the narrow store surface session import needs to
// validate a document's binding fields. Package session must not import
// package project (dependency direction: daemon -> {session, project}), so
// the daemon adapts the concrete stores onto this interface and wires it
// with SetImportBindings.
//
// Every method returns ErrImportBindingsUnavailable (not a plain false) when
// its backing store is absent, so the importer can tell "the store knows no
// such id" from "this daemon cannot answer at all" and refuse both.
type ImportBindings interface {
	// ProjectExists reports whether id names a project registered in the
	// project store.
	ProjectExists(ctx context.Context, id string) (bool, error)
	// BindRoots returns the absolute directories a session carrying
	// projectID may point project_path/worktree_path inside: the named
	// project's local path and git root plus its worktree directory, or -
	// when projectID is empty - every registered project's roots plus each
	// project's worktree directory. An empty slice means no root can
	// contain a binding, which the importer treats as a rejection.
	BindRoots(ctx context.Context, projectID string) ([]string, error)
	// WorktreeExists reports whether worktreeID names a worktree the project
	// store records FOR projectID (a worktree of another project does not
	// count).
	WorktreeExists(ctx context.Context, projectID, worktreeID string) (bool, error)
	// OwnerExists reports whether ownerID names a known user in the daemon's
	// identity store.
	OwnerExists(ctx context.Context, ownerID string) (bool, error)
	// EmployeeExists reports whether employeeID names a registered employee.
	EmployeeExists(ctx context.Context, employeeID string) (bool, error)
	// GoalExists reports whether goalID names a goal the goal store records.
	GoalExists(ctx context.Context, goalID string) (bool, error)
}

// ImportBindingWriter is the optional store capability that wires the
// project-store surface import validation needs (*SQLiteStore implements
// it). Callers holding a Store can type-assert. Unwired is the default-deny
// posture: every non-empty binding field is then rejected.
type ImportBindingWriter interface {
	SetImportBindings(b ImportBindings)
}

// SetImportBindings wires the project-store surface session import resolves
// binding fields against. Nil clears it (the default-deny posture), which
// also keeps a typed-nil concrete pointer from arming a nil receiver.
func (s *SQLiteStore) SetImportBindings(b ImportBindings) {
	if s == nil {
		return
	}
	s.importBindings = b
}

// validateImportBindingPath rejects the path SHAPES an import must never
// carry: a relative path (it would resolve against whatever CWD the daemon
// happens to have) and a filesystem root (it would bind the session to the
// whole disk).
func validateImportBindingPath(field, path string) error {
	if path == "" {
		return nil
	}
	if !filepath.IsAbs(path) {
		return importValidationError("%s: %q must be an absolute path", field, path)
	}
	clean := filepath.Clean(path)
	if filepath.Dir(clean) == clean {
		return importValidationError("%s: %q is a filesystem root; refusing to bind an imported session to a root directory", field, path)
	}
	return nil
}

// validateImportBindings checks the untrusted binding fields of an import
// document against the daemon's stores: project_id must name a REGISTERED
// project and project_path/worktree_path must lie inside that project's
// roots (or, with no project_id, inside some registered project's roots);
// worktree_id must name a worktree of the row's project; owner_id,
// employee_id and goal_id must resolve in the identity/employee/goal stores.
// unwired (nil) bindings mean the importer has no store access, so every
// non-empty binding field is refused rather than trusted (default deny).
func validateImportBindings(ctx context.Context, sess *Session, bindings ImportBindings) error {
	if sess == nil {
		return nil
	}
	if err := validateImportProjectBindings(ctx, sess, bindings); err != nil {
		return err
	}
	if err := validateImportWorktreeBinding(ctx, sess, bindings); err != nil {
		return err
	}
	if err := validateImportOwnerBinding(ctx, sess, bindings); err != nil {
		return err
	}
	if err := validateImportEmployeeBinding(ctx, sess, bindings); err != nil {
		return err
	}
	return validateImportGoalBinding(ctx, sess, bindings)
}

// validateImportProjectBindings is the project half of the binding check
// (project_id / project_path / worktree_path) against the project store.
func validateImportProjectBindings(ctx context.Context, sess *Session, bindings ImportBindings) error {
	if sess == nil {
		return nil
	}
	needsProject := sess.ProjectID != ""
	needsRoots := sess.ProjectPath != "" || sess.WorktreePath != ""
	if !needsProject && !needsRoots {
		return nil
	}
	if bindings == nil {
		return importValidationError("%s: this importer has no project-store access, so the document's project binding cannot be validated; clear project_id/project_path/worktree_path (or import on a daemon with projects enabled)", importBindingField(sess))
	}
	if needsProject {
		exists, err := bindings.ProjectExists(ctx, sess.ProjectID)
		if err != nil {
			return fmt.Errorf("import session: resolve project %q: %w", sess.ProjectID, err)
		}
		if !exists {
			return importValidationError("session.project_id: project %q does not exist in the project store", sess.ProjectID)
		}
	}
	if !needsRoots {
		return nil
	}
	roots, err := bindings.BindRoots(ctx, sess.ProjectID)
	if err != nil {
		return fmt.Errorf("import session: resolve project roots for %q: %w", sess.ProjectID, err)
	}
	if len(roots) == 0 {
		return importValidationError("%s: no registered project root can contain it; register the project (or drop the field) before importing", importBindingField(sess))
	}
	if err := validateImportPathWithinRoots("session.project_path", sess.ProjectPath, roots); err != nil {
		return err
	}
	return validateImportPathWithinRoots("session.worktree_path", sess.WorktreePath, roots)
}

// validateImportWorktreeBinding requires worktree_id to name a worktree the
// project store records FOR the row's project. A row with no project_id
// cannot establish ownership of a worktree, so it is refused too.
func validateImportWorktreeBinding(ctx context.Context, sess *Session, bindings ImportBindings) error {
	if sess.WorktreeID == "" {
		return nil
	}
	if bindings == nil {
		return importValidationError("session.worktree_id: this importer has no store access, so worktree %q cannot be validated; clear worktree_id (or import on a daemon with projects enabled)", sess.WorktreeID)
	}
	if sess.ProjectID == "" {
		return importValidationError("session.worktree_id: worktree %q cannot be validated without a project_id; set project_id (the worktree must belong to it) or clear worktree_id", sess.WorktreeID)
	}
	exists, err := bindings.WorktreeExists(ctx, sess.ProjectID, sess.WorktreeID)
	if err != nil {
		if errors.Is(err, ErrImportBindingsUnavailable) {
			return importValidationError("session.worktree_id: this importer's project store is unavailable, so worktree %q cannot be validated; clear worktree_id (or import on a daemon with projects enabled)", sess.WorktreeID)
		}
		return fmt.Errorf("import session: resolve worktree %q: %w", sess.WorktreeID, err)
	}
	if !exists {
		return importValidationError("session.worktree_id: project %q records no worktree %q; create the worktree or clear worktree_id before importing", sess.ProjectID, sess.WorktreeID)
	}
	return nil
}

// validateImportOwnerBinding requires owner_id to name a known user. Owner
// scoping decides who can see the imported session, so an unknown principal
// is refused rather than minted.
func validateImportOwnerBinding(ctx context.Context, sess *Session, bindings ImportBindings) error {
	if sess.OwnerID == "" {
		return nil
	}
	if bindings == nil {
		return importValidationError("session.owner_id: this importer cannot resolve user identities, so owner %q cannot be validated; clear owner_id (or import on a daemon with multi-user enabled)", sess.OwnerID)
	}
	exists, err := bindings.OwnerExists(ctx, sess.OwnerID)
	if err != nil {
		if errors.Is(err, ErrImportBindingsUnavailable) {
			return importValidationError("session.owner_id: this daemon has no identity store (multiuser.enabled is off), so owner %q cannot be validated; clear owner_id (or import on a daemon with multi-user enabled)", sess.OwnerID)
		}
		return fmt.Errorf("import session: resolve owner %q: %w", sess.OwnerID, err)
	}
	if !exists {
		return importValidationError("session.owner_id: owner %q is not a known user in the identity store; add the user (or clear owner_id) before importing", sess.OwnerID)
	}
	return nil
}

// validateImportEmployeeBinding requires employee_id to name a registered
// employee; an imported session may not route goal anchoring to a ghost.
func validateImportEmployeeBinding(ctx context.Context, sess *Session, bindings ImportBindings) error {
	if sess.EmployeeID == "" {
		return nil
	}
	if bindings == nil {
		return importValidationError("session.employee_id: this importer cannot resolve employees, so employee %q cannot be validated; clear employee_id (or import on a daemon with the employee framework enabled)", sess.EmployeeID)
	}
	exists, err := bindings.EmployeeExists(ctx, sess.EmployeeID)
	if err != nil {
		if errors.Is(err, ErrImportBindingsUnavailable) {
			return importValidationError("session.employee_id: this daemon has no employee store (the employee framework is off), so employee %q cannot be validated; clear employee_id (or import on a daemon with the employee framework enabled)", sess.EmployeeID)
		}
		return fmt.Errorf("import session: resolve employee %q: %w", sess.EmployeeID, err)
	}
	if !exists {
		return importValidationError("session.employee_id: employee %q is not a known employee in the employee store; register the employee (or clear employee_id) before importing", sess.EmployeeID)
	}
	return nil
}

// validateImportGoalBinding requires goal_id to name a goal the goal store
// records; an imported session may not bind to a ghost goal.
func validateImportGoalBinding(ctx context.Context, sess *Session, bindings ImportBindings) error {
	if sess.GoalID == "" {
		return nil
	}
	if bindings == nil {
		return importValidationError("session.goal_id: this importer cannot resolve goals, so goal %q cannot be validated; clear goal_id (or import on a daemon with the employee framework enabled)", sess.GoalID)
	}
	exists, err := bindings.GoalExists(ctx, sess.GoalID)
	if err != nil {
		if errors.Is(err, ErrImportBindingsUnavailable) {
			return importValidationError("session.goal_id: this daemon has no goal store (the employee framework is off), so goal %q cannot be validated; clear goal_id (or import on a daemon with the employee framework enabled)", sess.GoalID)
		}
		return fmt.Errorf("import session: resolve goal %q: %w", sess.GoalID, err)
	}
	if !exists {
		return importValidationError("session.goal_id: goal %q is not a known goal in the goal store; create the goal (or clear goal_id) before importing", sess.GoalID)
	}
	return nil
}

// importBindingField names the first binding field an error should report,
// so a rejection always points at the field the operator must fix.
func importBindingField(sess *Session) string {
	switch {
	case sess.ProjectID != "":
		return "session.project_id"
	case sess.ProjectPath != "":
		return "session.project_path"
	default:
		return "session.worktree_path"
	}
}

// validateImportPathWithinRoots requires path (when non-empty) to lie inside
// at least one registered root. Traversal is resolved lexically before the
// comparison, so "/root/../etc" is judged as "/etc" and rejected.
func validateImportPathWithinRoots(field, path string, roots []string) error {
	if path == "" {
		return nil
	}
	resolved := resolveImportPath(path)
	for _, root := range roots {
		if root == "" {
			continue
		}
		if importPathInside(resolveImportPath(root), resolved) {
			return nil
		}
	}
	return importValidationError("%s: %q is outside every registered project root; an imported session may only bind inside a project it references", field, path)
}

// importPathInside reports whether the (already resolved, absolute) path is
// root itself or lies beneath it.
func importPathInside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// resolveImportPath resolves symlinks on the deepest EXISTING ancestor of p
// and re-appends the unresolved tail. A binding path is allowed to be
// missing (a cleaned worktree, a not-yet-created subdirectory), but it must
// still compare correctly against a root recorded under its resolved form
// (macOS /var -> /private/var, or a symlinked project dir).
func resolveImportPath(p string) string {
	clean := filepath.Clean(p)
	tail := ""
	cur := clean
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			if tail == "" {
				return filepath.Clean(resolved)
			}
			return filepath.Join(filepath.Clean(resolved), tail)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean
		}
		tail = filepath.Join(filepath.Base(cur), tail)
		cur = parent
	}
}

// validateImportLineage checks the lineage block; children_ids is ignored
// (derived) so its contents are never validated or written.
func validateImportLineage(lin *ExportLineage, sess *Session) error {
	if lin == nil {
		return nil
	}
	if lin.ParentMessageID < 0 {
		return importValidationError("lineage.parent_message_id: negative id %d", lin.ParentMessageID)
	}
	if lin.ParentKind != "" && !validParentKind(lin.ParentKind) {
		return importValidationError("lineage.parent_kind: invalid kind %q", lin.ParentKind)
	}
	if lin.ParentSessionID != "" && sess != nil && lin.ParentSessionID == sess.ID {
		return importValidationError("lineage.parent_session_id: session %q cannot be its own parent", sess.ID)
	}
	return nil
}
