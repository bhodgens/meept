package session

// store_export.go implements the portable single-session export contract
// (session-fidelity C-G5 / master GC9, leaf 07/05): a self-describing
// "meept-session-v1" JSON document carrying the session row, every message
// row (all entry types including tool_iteration, reasoning, parent links and
// timestamps), the tool calls per message and lineage metadata.
//
// Assembly uses only the existing exported store readers (Get, GetMessages,
// GetToolCallsForMessages, GetChildren) so store_sqlite.go stays untouched.

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/migrate"
)

const (
	// ExportFormat is the C-G5 document format discriminator.
	ExportFormat = "meept-session-v1"
	// ExportSchemaVersion is the C-G5 schema_version value.
	ExportSchemaVersion = 1
	// exportMessagePageSize bounds each GetMessages page read while
	// assembling the export.
	exportMessagePageSize = 500
	// exportToolCallChunkSize bounds the IN-clause width of the batched
	// tool-call read (well under SQLite's bound-variable limit).
	exportToolCallChunkSize = 500
)

// SessionExporter is the optional store capability for C-G5 export
// (*SQLiteStore implements it). Callers holding a Store can type-assert.
type SessionExporter interface {
	ExportSession(ctx context.Context, sessionID string) ([]byte, error)
}

// ExportToolCall is the C-G5 per-message tool call entry.
type ExportToolCall struct {
	ToolCallID string `json:"tool_call_id"`
	Name       string `json:"name"`
	Arguments  string `json:"arguments"`
	Result     string `json:"result"`
	Seq        int    `json:"seq"`
}

// ExportMessage is one message row in the meept-session-v1 document. It
// carries every Message JSON field (reasoning, parent_id, entry_type,
// branch_id, timestamp incl. tool_iteration rows) plus its tool_calls array
// ordered by seq ascending.
type ExportMessage struct {
	ID         int64             `json:"id"`
	SessionID  string            `json:"session_id"`
	ParentID   *int64            `json:"parent_id"`
	Role       string            `json:"role"`
	Content    string            `json:"content"`
	Parts      []llm.ContentPart `json:"parts,omitempty"`
	Timestamp  time.Time         `json:"timestamp"`
	EntryType  string            `json:"entry_type"`
	BranchID   string            `json:"branch_id"`
	Model      string            `json:"model,omitempty"`
	AgentID    string            `json:"agent_id,omitempty"`
	Name       string            `json:"name,omitempty"`
	ToolCallID string            `json:"tool_call_id,omitempty"`
	Metadata   map[string]string `json:"metadata,omitempty"`
	Reasoning  string            `json:"reasoning"`
	ToolCalls  []ExportToolCall  `json:"tool_calls"`
}

// ExportLineage is the C-G5 lineage block: the durable parent link
// (C-E1) and the sorted child session ids.
type ExportLineage struct {
	ParentSessionID string   `json:"parent_session_id"`
	ParentKind      string   `json:"parent_kind"`
	ParentMessageID int64    `json:"parent_message_id"`
	ChildrenIDs     []string `json:"children_ids"`
}

// ExportDocument is the single-object meept-session-v1 document.
type ExportDocument struct {
	SchemaVersion int             `json:"schema_version"`
	Format        string          `json:"format"`
	ExportedAt    string          `json:"exported_at"`
	Session       *Session        `json:"session"`
	Messages      []ExportMessage `json:"messages"`
	Lineage       ExportLineage   `json:"lineage"`
}

// ExportSession assembles the meept-session-v1 JSON document for sessionID.
// An unknown session id returns an error. Output is deterministic for the
// same store state: messages are ordered by id ascending, tool_calls by seq
// ascending and children_ids sorted.
func (s *SQLiteStore) ExportSession(ctx context.Context, sessionID string) ([]byte, error) {
	if s == nil {
		return nil, fmt.Errorf("export session: nil store")
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("export session: %w", err)
	}
	if sessionID == "" {
		return nil, fmt.Errorf("export session: session id required")
	}
	sess := s.Get(sessionID)
	if sess == nil {
		return nil, fmt.Errorf("session not found: %s", sessionID)
	}

	msgs, err := s.exportMessages(sessionID)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(msgs))
	for i := range msgs {
		ids[i] = msgs[i].ID
	}
	callsByMsg, err := s.exportToolCalls(ids)
	if err != nil {
		return nil, err
	}
	exported := make([]ExportMessage, 0, len(msgs))
	for _, m := range msgs {
		exported = append(exported, newExportMessage(m, callsByMsg[m.ID]))
	}

	children, err := s.GetChildren(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("export session %s: read children: %w", sessionID, err)
	}
	childIDs := make([]string, 0, len(children))
	for _, child := range children {
		childIDs = append(childIDs, child.ID)
	}
	sort.Strings(childIDs)
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("export session: %w", err)
	}

	doc := ExportDocument{
		SchemaVersion: ExportSchemaVersion,
		Format:        ExportFormat,
		ExportedAt:    migrate.IsoTime(time.Now()),
		Session:       sess,
		Messages:      exported,
		Lineage: ExportLineage{
			ParentSessionID: sess.ParentSessionID,
			ParentKind:      sess.ParentKind,
			ParentMessageID: sess.ParentMessageID,
			ChildrenIDs:     childIDs,
		},
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("export session %s: marshal: %w", sessionID, err)
	}
	return append(raw, '\n'), nil
}

// exportMessages pages through every message row of sessionID and returns
// them ordered by id ascending (never nil).
func (s *SQLiteStore) exportMessages(sessionID string) ([]Message, error) {
	var all []Message
	for offset := 0; ; offset += exportMessagePageSize {
		page, err := s.GetMessages(sessionID, offset, exportMessagePageSize)
		if err != nil {
			return nil, fmt.Errorf("export session %s: read messages: %w", sessionID, err)
		}
		all = append(all, page...)
		if len(page) < exportMessagePageSize {
			break
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].ID < all[j].ID })
	return all, nil
}

// exportToolCalls batches the tool-call read per chunk of message ids and
// returns each slice ordered by seq ascending (tie-break id ascending).
func (s *SQLiteStore) exportToolCalls(messageIDs []int64) (map[int64][]ToolCall, error) {
	out := make(map[int64][]ToolCall, len(messageIDs))
	for start := 0; start < len(messageIDs); start += exportToolCallChunkSize {
		end := start + exportToolCallChunkSize
		if end > len(messageIDs) {
			end = len(messageIDs)
		}
		chunk, err := s.GetToolCallsForMessages(messageIDs[start:end])
		if err != nil {
			return nil, fmt.Errorf("export session: read tool calls: %w", err)
		}
		for msgID, calls := range chunk {
			out[msgID] = append(out[msgID], calls...)
		}
	}
	for msgID, calls := range out {
		sort.SliceStable(calls, func(i, j int) bool {
			if calls[i].Seq != calls[j].Seq {
				return calls[i].Seq < calls[j].Seq
			}
			return calls[i].ID < calls[j].ID
		})
		out[msgID] = calls
	}
	return out, nil
}

// newExportMessage projects a Message row plus its tool calls into the
// meept-session-v1 message shape.
func newExportMessage(m Message, calls []ToolCall) ExportMessage {
	out := ExportMessage{
		ID:         m.ID,
		SessionID:  m.SessionID,
		ParentID:   m.ParentID,
		Role:       m.Role,
		Content:    m.Content,
		Parts:      m.Parts,
		Timestamp:  m.Timestamp,
		EntryType:  m.EntryType,
		BranchID:   m.BranchID,
		Model:      m.Model,
		AgentID:    m.AgentID,
		Name:       m.Name,
		ToolCallID: m.ToolCallID,
		Metadata:   m.Metadata,
		Reasoning:  m.Reasoning,
		ToolCalls:  make([]ExportToolCall, 0, len(calls)),
	}
	for _, tc := range calls {
		out.ToolCalls = append(out.ToolCalls, ExportToolCall{
			ToolCallID: tc.ToolCallID,
			Name:       tc.ToolName,
			Arguments:  tc.Arguments,
			Result:     tc.Result,
			Seq:        tc.Seq,
		})
	}
	return out
}
