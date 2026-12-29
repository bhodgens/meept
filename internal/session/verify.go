package session

// verify.go implements C-F1 (master GC8, feature F7a): a pure, read-only,
// SQL-only semantic checker over the session store's *sql.DB.
//
// VerifyStore never writes. Every check is a SELECT (or PRAGMA table_info)
// executed through the caller's *sql.DB; O(rows) batched queries only — there
// is no per-message query loop. Callers that want repairs (--fix) run their
// own write path and then re-verify.
//
// Findings use the exact 17 codes of contract C-F1:
//
//	TREE_PARENT_MISSING        error  message parent_id has no row
//	TREE_PARENT_CROSS_SESSION  error  message parent_id lives in another session
//	TREE_CYCLE                 error  parent chain loops (one finding per cycle)
//	LEAF_DANGLING              error  sessions.leaf_message_id has no message row
//	LEAF_CROSS_SESSION         error  sessions.leaf_message_id points at another session's message
//	TOOLCALL_ORPHAN            error  tool call message_id has no message row / dead session
//	TOOLCALL_UNPAIRED          warn   tool call attached to a non-assistant row
//	TOOLCALL_SEQ_GAP           warn   tool call seqs are not dense 0..N-1 per message
//	FTS_MISSING_ROW            warn   message missing from the porter or trigram FTS mirror
//	FTS_ORPHAN_ROW             warn   porter or trigram FTS row has no message
//	TS_BAD_RECENCY             warn   sessions recency column is not fixed-width UTC
//	TS_BAD_MESSAGE             warn   session_messages.timestamp is not canonical RFC3339 UTC
//	ORPHAN_PROJECTION          warn   session_projection_cache row for a missing session
//	ORPHAN_DESCRIPTOR          warn   child_descriptors row referencing a missing session
//	ORPHAN_VECTOR              warn   session_message_vectors row for a missing message
//	SCHEMA_VERSION_RANGE       error  sessions.schema_version is outside the build's range
//	PROJECTION_WATERMARK       warn   projection seq is negative or ahead of the session's message count
//
// Severity rule (from branch 06 orchestrator C-F1): structural tree/leaf
// integrity, orphan tool calls and format-version range are errors; the
// recoverable/drift classes (unpaired calls, seq gaps, FTS drift, timestamp
// shape, orphan side-table rows, watermark lag) are warnings.

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
)

// Finding is one verification diagnostic. JSON tags are pinned by contract
// C-F1.
type Finding struct {
	Code      string `json:"code"`
	Severity  string `json:"severity"` // "error"|"warn"
	SessionID string `json:"session_id"`
	MessageID int64  `json:"message_id,omitempty"`
	Detail    string `json:"detail"`
}

// VerifyOptions scopes a verification run. SessionID empty = whole store;
// IncludeWarnings false omits warn-severity findings (and the Warnings count).
type VerifyOptions struct {
	SessionID       string
	IncludeWarnings bool
}

// VerifyReport is the C-F1 result shape.
type VerifyReport struct {
	Findings []Finding `json:"findings"`
	Sessions int       `json:"sessions"`
	Messages int       `json:"messages"`
	Errors   int       `json:"errors"`
	Warnings int       `json:"warnings"`
}

// Severity tokens (C-F1).
const (
	verifySeverityError = "error"
	verifySeverityWarn  = "warn"
)

// The 17 C-F1 finding codes.
const (
	codeTreeParentMissing       = "TREE_PARENT_MISSING"
	codeTreeParentCrossSession  = "TREE_PARENT_CROSS_SESSION"
	codeTreeCycle               = "TREE_CYCLE"
	codeLeafDangling            = "LEAF_DANGLING"
	codeLeafCrossSession        = "LEAF_CROSS_SESSION"
	codeToolCallOrphan          = "TOOLCALL_ORPHAN"
	codeToolCallUnpaired        = "TOOLCALL_UNPAIRED"
	codeToolCallSeqGap          = "TOOLCALL_SEQ_GAP"
	codeFTSMissingRow           = "FTS_MISSING_ROW"
	codeFTSOrphanRow            = "FTS_ORPHAN_ROW"
	codeTSBadRecency            = "TS_BAD_RECENCY"
	codeTSBadMessage            = "TS_BAD_MESSAGE"
	codeOrphanProjection        = "ORPHAN_PROJECTION"
	codeOrphanDescriptor        = "ORPHAN_DESCRIPTOR"
	codeOrphanVector            = "ORPHAN_VECTOR"
	codeSchemaVersionRange      = "SCHEMA_VERSION_RANGE"
	codeProjectionWatermark     = "PROJECTION_WATERMARK"
	verifyFTSPorterIndexLabel   = "session_messages_fts (porter)"
	verifyFTSTrigramIndexLabel  = "session_messages_fts_trigram"
	verifyProjectionCacheTable  = "session_projection_cache"
	verifyChildDescriptorsTable = "child_descriptors"
	verifyVectorsTable          = "session_message_vectors"
	verifyFTSMessagesTable      = "session_messages_fts"
	verifyFTSTrigramTable       = "session_messages_fts_trigram"
)

// verifyCollector accumulates findings with the IncludeWarnings gate applied
// at insertion time so Errors/Warnings always describe Findings.
type verifyCollector struct {
	includeWarnings bool
	findings        []Finding
	errors          int
	warnings        int
}

func (c *verifyCollector) add(code, severity, sessionID string, messageID int64, detail string) {
	if severity == verifySeverityWarn && !c.includeWarnings {
		return
	}
	c.findings = append(c.findings, Finding{
		Code:      code,
		Severity:  severity,
		SessionID: sessionID,
		MessageID: messageID,
		Detail:    detail,
	})
	if severity == verifySeverityError {
		c.errors++
	} else {
		c.warnings++
	}
}

type verifySessionRow struct {
	id            string
	createdAt     string
	lastActivity  string
	lastUserMsgAt string
	leafMessageID int64
	schemaVersion int64
}

type verifyMessageRow struct {
	id        int64
	sessionID string
	parentID  int64 // 0 = NULL / no parent
	role      string
	entryType string
	timestamp string
}

// VerifyStore runs the C-F1 semantic checks against db read-only.
func VerifyStore(ctx context.Context, db *sql.DB, opts VerifyOptions) (*VerifyReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if db == nil {
		return nil, fmt.Errorf("session: verify requires a non-nil db")
	}

	rep := &VerifyReport{Findings: []Finding{}}
	col := &verifyCollector{includeWarnings: opts.IncludeWarnings}

	// --- sessions in scope -------------------------------------------------
	sessionRows, err := verifyLoadSessions(ctx, db, opts.SessionID)
	if err != nil {
		return nil, err
	}
	rep.Sessions = len(sessionRows)

	// All session ids (for orphan/leaf existence checks that must see past a
	// scoped session).
	allSessionIDs, err := verifyQueryStringSet(ctx, db, `SELECT id FROM sessions`)
	if err != nil {
		return nil, err
	}

	// --- messages in scope -------------------------------------------------
	messages, err := verifyLoadMessages(ctx, db, opts.SessionID)
	if err != nil {
		return nil, err
	}
	rep.Messages = len(messages)

	// Timestamp shape: canonical RFC3339 seconds UTC.
	for _, m := range messages {
		if !verifyCanonicalMessageTimestamp(m.timestamp) {
			col.add(codeTSBadMessage, verifySeverityWarn, m.sessionID, m.id,
				fmt.Sprintf("timestamp %q is not canonical RFC3339 UTC (want %q)", m.timestamp, verifyExpectedMessageTimestamp(m.timestamp)))
		}
	}

	// Session timestamp shapes + schema version.
	for _, s := range sessionRows {
		verifyCheckRecency(col, s.id, "created_at", s.createdAt)
		verifyCheckRecency(col, s.id, "last_activity", s.lastActivity)
		if s.lastUserMsgAt != "" {
			verifyCheckRecency(col, s.id, "last_user_message_at", s.lastUserMsgAt)
		}
		if s.schemaVersion < 0 || s.schemaVersion > SessionFormatVersion {
			col.add(codeSchemaVersionRange, verifySeverityError, s.id, 0,
				fmt.Sprintf("schema_version %d outside valid range [0,%d]", s.schemaVersion, SessionFormatVersion))
		} else if s.schemaVersion != SessionFormatVersion {
			col.add(codeSchemaVersionRange, verifySeverityError, s.id, 0,
				fmt.Sprintf("schema_version %d behind build version %d", s.schemaVersion, SessionFormatVersion))
		}
	}

	// --- tree parent checks -------------------------------------------------
	parentSessions, err := verifyLoadParentSessions(ctx, db, opts.SessionID)
	if err != nil {
		return nil, err
	}
	verifyCheckParents(col, messages, parentSessions)

	// --- cycle detection (iterative, bounded per session) ------------------
	verifyCheckCycles(col, messages)

	// --- leaf pointer checks ------------------------------------------------
	leafSessions, err := verifyLoadLeafSessions(ctx, db, opts.SessionID)
	if err != nil {
		return nil, err
	}
	for _, s := range sessionRows {
		if s.leafMessageID <= 0 {
			continue
		}
		owner, exists := leafSessions[s.leafMessageID]
		switch {
		case !exists:
			col.add(codeLeafDangling, verifySeverityError, s.id, s.leafMessageID,
				fmt.Sprintf("leaf_message_id %d has no session_messages row", s.leafMessageID))
		case owner != s.id:
			col.add(codeLeafCrossSession, verifySeverityError, s.id, s.leafMessageID,
				fmt.Sprintf("leaf_message_id %d belongs to session %s", s.leafMessageID, owner))
		}
	}

	// --- tool calls ---------------------------------------------------------
	if err := verifyCheckToolCalls(ctx, db, opts.SessionID, allSessionIDs, col); err != nil {
		return nil, err
	}

	// --- FTS parity (porter + trigram) -------------------------------------
	if err := verifyCheckFTS(ctx, db, opts.SessionID, col); err != nil {
		return nil, err
	}

	// --- orphan side tables + projection watermark --------------------------
	if err := verifyCheckOrphans(ctx, db, opts.SessionID, allSessionIDs, col); err != nil {
		return nil, err
	}

	// Deterministic ordering.
	sort.Slice(col.findings, func(i, j int) bool {
		a, b := col.findings[i], col.findings[j]
		if a.Code != b.Code {
			return a.Code < b.Code
		}
		if a.SessionID != b.SessionID {
			return a.SessionID < b.SessionID
		}
		if a.MessageID != b.MessageID {
			return a.MessageID < b.MessageID
		}
		return a.Detail < b.Detail
	})
	if col.findings == nil {
		col.findings = []Finding{}
	}
	rep.Findings = col.findings
	rep.Errors = col.errors
	rep.Warnings = col.warnings
	return rep, nil
}

// --- loading helpers --------------------------------------------------------

func verifyLoadSessions(ctx context.Context, db *sql.DB, scope string) ([]verifySessionRow, error) {
	q := `SELECT id, created_at, last_activity, COALESCE(last_user_message_at, ''), COALESCE(leaf_message_id, 0), COALESCE(schema_version, 0) FROM sessions`
	args := []any{}
	if scope != "" {
		q += ` WHERE id = ?`
		args = append(args, scope)
	}
	q += ` ORDER BY id`
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("session: verify load sessions: %w", err)
	}
	defer rows.Close()
	var out []verifySessionRow
	for rows.Next() {
		var s verifySessionRow
		if err := rows.Scan(&s.id, &s.createdAt, &s.lastActivity, &s.lastUserMsgAt, &s.leafMessageID, &s.schemaVersion); err != nil {
			return nil, fmt.Errorf("session: verify scan session: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("session: verify iterate sessions: %w", err)
	}
	return out, nil
}

func verifyLoadMessages(ctx context.Context, db *sql.DB, scope string) ([]verifyMessageRow, error) {
	q := `SELECT id, session_id, COALESCE(parent_id, 0), role, COALESCE(entry_type, 'message'), timestamp FROM session_messages`
	args := []any{}
	if scope != "" {
		q += ` WHERE session_id = ?`
		args = append(args, scope)
	}
	q += ` ORDER BY session_id, id`
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("session: verify load messages: %w", err)
	}
	defer rows.Close()
	var out []verifyMessageRow
	for rows.Next() {
		var m verifyMessageRow
		if err := rows.Scan(&m.id, &m.sessionID, &m.parentID, &m.role, &m.entryType, &m.timestamp); err != nil {
			return nil, fmt.Errorf("session: verify scan message: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("session: verify iterate messages: %w", err)
	}
	return out, nil
}

// verifyLoadParentSessions resolves the owning session for every parent_id
// referenced by the in-scope messages in ONE query (no N+1).
func verifyLoadParentSessions(ctx context.Context, db *sql.DB, scope string) (map[int64]string, error) {
	sub := `SELECT parent_id FROM session_messages WHERE parent_id IS NOT NULL`
	args := []any{}
	if scope != "" {
		sub += ` AND session_id = ?`
		args = append(args, scope)
	}
	q := `SELECT id, session_id FROM session_messages WHERE id IN (` + sub + `)`
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("session: verify load parent sessions: %w", err)
	}
	defer rows.Close()
	out := make(map[int64]string)
	for rows.Next() {
		var id int64
		var sid string
		if err := rows.Scan(&id, &sid); err != nil {
			return nil, fmt.Errorf("session: verify scan parent session: %w", err)
		}
		out[id] = sid
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("session: verify iterate parent sessions: %w", err)
	}
	return out, nil
}

// verifyLoadLeafSessions resolves leaf_message_id targets for in-scope
// sessions in one query.
func verifyLoadLeafSessions(ctx context.Context, db *sql.DB, scope string) (map[int64]string, error) {
	sub := `SELECT leaf_message_id FROM sessions WHERE leaf_message_id IS NOT NULL`
	args := []any{}
	if scope != "" {
		sub += ` AND id = ?`
		args = append(args, scope)
	}
	q := `SELECT id, session_id FROM session_messages WHERE id IN (` + sub + `)`
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("session: verify load leaf sessions: %w", err)
	}
	defer rows.Close()
	out := make(map[int64]string)
	for rows.Next() {
		var id int64
		var sid string
		if err := rows.Scan(&id, &sid); err != nil {
			return nil, fmt.Errorf("session: verify scan leaf session: %w", err)
		}
		out[id] = sid
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("session: verify iterate leaf sessions: %w", err)
	}
	return out, nil
}

func verifyQueryStringSet(ctx context.Context, db *sql.DB, query string, args ...any) (map[string]struct{}, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("session: verify query set: %w", err)
	}
	defer rows.Close()
	out := make(map[string]struct{})
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("session: verify scan set: %w", err)
		}
		out[s] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("session: verify iterate set: %w", err)
	}
	return out, nil
}

func verifyTableExists(ctx context.Context, db *sql.DB, name string) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type IN ('table','view') AND name = ?`, name,
	).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("session: verify probe table %s: %w", name, err)
	}
	return n > 0, nil
}

// --- tree checks ------------------------------------------------------------

func verifyCheckParents(col *verifyCollector, messages []verifyMessageRow, parentSessions map[int64]string) {
	for _, m := range messages {
		if m.parentID <= 0 {
			continue
		}
		owner, exists := parentSessions[m.parentID]
		switch {
		case !exists:
			col.add(codeTreeParentMissing, verifySeverityError, m.sessionID, m.id,
				fmt.Sprintf("parent_id %d has no session_messages row", m.parentID))
		case owner != m.sessionID:
			col.add(codeTreeParentCrossSession, verifySeverityError, m.sessionID, m.id,
				fmt.Sprintf("parent_id %d belongs to session %s", m.parentID, owner))
		}
	}
}

// verifyCheckCycles detects parent-chain loops within each session using
// bounded iterative walks (state 0=unvisited, 1=on current path, 2=settled).
// One TREE_CYCLE finding is emitted per distinct cycle, anchored at its
// smallest message id.
func verifyCheckCycles(col *verifyCollector, messages []verifyMessageRow) {
	bySession := make(map[string][]verifyMessageRow)
	for _, m := range messages {
		bySession[m.sessionID] = append(bySession[m.sessionID], m)
	}
	for sessionID, msgs := range bySession {
		parent := make(map[int64]int64, len(msgs))
		ids := make([]int64, 0, len(msgs))
		for _, m := range msgs {
			ids = append(ids, m.id)
			if m.parentID > 0 {
				parent[m.id] = m.parentID
			}
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

		idSet := make(map[int64]struct{}, len(msgs))
		for _, id := range ids {
			idSet[id] = struct{}{}
		}
		state := make(map[int64]int, len(msgs))
		emitted := make(map[string]struct{})
		for _, start := range ids {
			if state[start] != 0 {
				continue
			}
			var path []int64
			cur := start
			for {
				if state[cur] != 0 {
					break
				}
				state[cur] = 1
				path = append(path, cur)
				p, ok := parent[cur]
				if !ok || p <= 0 {
					cur = 0
					break
				}
				if _, inSession := idSet[p]; !inSession {
					// Parent outside this session's message set (missing or
					// cross-session) cannot extend a local cycle.
					cur = 0
					break
				}
				cur = p
			}
			if cur != 0 && state[cur] == 1 {
				idx := -1
				for i, id := range path {
					if id == cur {
						idx = i
						break
					}
				}
				if idx >= 0 {
					cycle := append([]int64(nil), path[idx:]...)
					sort.Slice(cycle, func(i, j int) bool { return cycle[i] < cycle[j] })
					key := verifyInt64Key(cycle)
					if _, seen := emitted[key]; !seen {
						emitted[key] = struct{}{}
						parts := make([]string, len(cycle))
						for i, id := range cycle {
							parts[i] = strconv.FormatInt(id, 10)
						}
						col.add(codeTreeCycle, verifySeverityError, sessionID, cycle[0],
							fmt.Sprintf("parent cycle through message ids [%s]", strings.Join(parts, ",")))
					}
				}
			}
			for _, n := range path {
				state[n] = 2
			}
		}
	}
}

func verifyInt64Key(ids []int64) string {
	var b strings.Builder
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatInt(id, 10))
	}
	return b.String()
}

// --- timestamp checks -------------------------------------------------------

func verifyCanonicalMessageTimestamp(s string) bool {
	t, err := migrate.ParseIsoTime(s)
	if err != nil {
		return false
	}
	return messageTimestamp(t) == s
}

func verifyExpectedMessageTimestamp(s string) string {
	if t, err := migrate.ParseIsoTime(s); err == nil {
		return messageTimestamp(t)
	}
	return time.RFC3339 + " UTC (e.g. 2006-01-02T15:04:05Z)"
}

func verifyCheckRecency(col *verifyCollector, sessionID, column, value string) {
	t, err := migrate.ParseIsoTime(value)
	if err == nil && migrate.IsoTime(t) == value {
		return
	}
	col.add(codeTSBadRecency, verifySeverityWarn, sessionID, 0,
		fmt.Sprintf("%s %q is not a fixed-width UTC recency timestamp (layout %s)", column, value, migrate.IsoTimeLayout))
}

// --- tool-call checks -------------------------------------------------------

func verifyCheckToolCalls(ctx context.Context, db *sql.DB, scope string, allSessionIDs map[string]struct{}, col *verifyCollector) error {
	ok, err := verifyTableExists(ctx, db, "session_tool_calls")
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	q := `
		SELECT tc.message_id, tc.seq, COALESCE(tc.tool_name, ''), m.id IS NOT NULL,
		       COALESCE(m.session_id, ''), COALESCE(m.role, ''), COALESCE(m.entry_type, 'message')
		FROM session_tool_calls tc
		LEFT JOIN session_messages m ON m.id = tc.message_id`
	args := []any{}
	if scope != "" {
		q += ` WHERE m.session_id = ?`
		args = append(args, scope)
	}
	q += ` ORDER BY tc.message_id, tc.seq, tc.id`
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("session: verify load tool calls: %w", err)
	}
	defer rows.Close()

	type toolCallRow struct {
		messageID int64
		seq       int64
		toolName  string
		msgExists bool
		sessionID string
		role      string
		entryType string
	}
	var calls []toolCallRow
	for rows.Next() {
		var r toolCallRow
		if err := rows.Scan(&r.messageID, &r.seq, &r.toolName, &r.msgExists, &r.sessionID, &r.role, &r.entryType); err != nil {
			return fmt.Errorf("session: verify scan tool call: %w", err)
		}
		calls = append(calls, r)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("session: verify iterate tool calls: %w", err)
	}

	seqsByMessage := make(map[int64][]int64)
	msgMeta := make(map[int64]toolCallRow)
	for _, c := range calls {
		if !c.msgExists {
			if scope == "" {
				col.add(codeToolCallOrphan, verifySeverityError, "", c.messageID,
					fmt.Sprintf("tool call %q message_id %d has no session_messages row", c.toolName, c.messageID))
			}
			continue
		}
		if _, ok := allSessionIDs[c.sessionID]; !ok {
			col.add(codeToolCallOrphan, verifySeverityError, c.sessionID, c.messageID,
				fmt.Sprintf("tool call %q is attached to message in missing session %s", c.toolName, c.sessionID))
			continue
		}
		msgMeta[c.messageID] = c
		seqsByMessage[c.messageID] = append(seqsByMessage[c.messageID], c.seq)
		if c.role != "assistant" || (c.entryType != "tool_iteration" && c.entryType != "message" && c.entryType != "") {
			col.add(codeToolCallUnpaired, verifySeverityWarn, c.sessionID, c.messageID,
				fmt.Sprintf("tool call %q attached to %s row (entry_type %q); tool calls require an assistant row", c.toolName, c.role, c.entryType))
		}
	}

	// Dense seq 0..N-1 per message.
	ids := make([]int64, 0, len(seqsByMessage))
	for id := range seqsByMessage {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		seqs := seqsByMessage[id]
		sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
		dense := true
		for i, s := range seqs {
			if s != int64(i) {
				dense = false
				break
			}
		}
		if !dense {
			meta := msgMeta[id]
			parts := make([]string, len(seqs))
			for i, s := range seqs {
				parts[i] = strconv.FormatInt(s, 10)
			}
			col.add(codeToolCallSeqGap, verifySeverityWarn, meta.sessionID, id,
				fmt.Sprintf("tool call seqs [%s] are not dense 0..%d", strings.Join(parts, ","), len(seqs)-1))
		}
	}
	return nil
}

// --- FTS parity -------------------------------------------------------------

func verifyCheckFTS(ctx context.Context, db *sql.DB, scope string, col *verifyCollector) error {
	// Porter mirror: keyed by message_id UNINDEXED column.
	porterOK, err := verifyTableExists(ctx, db, verifyFTSMessagesTable)
	if err != nil {
		return err
	}
	if porterOK {
		// Missing rows.
		q := `SELECT sm.id, sm.session_id FROM session_messages sm
		      LEFT JOIN session_messages_fts f ON CAST(f.message_id AS INTEGER) = sm.id
		      WHERE f.message_id IS NULL`
		args := []any{}
		if scope != "" {
			q += ` AND sm.session_id = ?`
			args = append(args, scope)
		}
		q += ` ORDER BY sm.id`
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("session: verify porter fts missing: %w", err)
		}
		for rows.Next() {
			var id int64
			var sid string
			if err := rows.Scan(&id, &sid); err != nil {
				rows.Close()
				return fmt.Errorf("session: verify scan porter fts missing: %w", err)
			}
			col.add(codeFTSMissingRow, verifySeverityWarn, sid, id,
				fmt.Sprintf("message missing from %s", verifyFTSPorterIndexLabel))
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("session: verify iterate porter fts missing: %w", err)
		}
		rows.Close()

		// Orphan rows.
		oq := `SELECT f.message_id, COALESCE(f.session_id, '') FROM session_messages_fts f
		       LEFT JOIN session_messages sm ON sm.id = CAST(f.message_id AS INTEGER)
		       WHERE sm.id IS NULL`
		oargs := []any{}
		if scope != "" {
			oq += ` AND f.session_id = ?`
			oargs = append(oargs, scope)
		}
		orows, err := db.QueryContext(ctx, oq, oargs...)
		if err != nil {
			return fmt.Errorf("session: verify porter fts orphan: %w", err)
		}
		for orows.Next() {
			var raw any
			var sid string
			if err := orows.Scan(&raw, &sid); err != nil {
				orows.Close()
				return fmt.Errorf("session: verify scan porter fts orphan: %w", err)
			}
			id, ok := verifyAnyInt64(raw)
			if !ok {
				continue
			}
			col.add(codeFTSOrphanRow, verifySeverityWarn, sid, id,
				fmt.Sprintf("orphan row in %s (message_id %s has no message)", verifyFTSPorterIndexLabel, raw))
		}
		if err := orows.Err(); err != nil {
			orows.Close()
			return fmt.Errorf("session: verify iterate porter fts orphan: %w", err)
		}
		orows.Close()
	}

	// Trigram mirror: rowid = session_messages.id.
	trigramOK, err := verifyTableExists(ctx, db, verifyFTSTrigramTable)
	if err != nil {
		return err
	}
	if trigramOK {
		mq := `SELECT sm.id, sm.session_id FROM session_messages sm
		       LEFT JOIN session_messages_fts_trigram f ON f.rowid = sm.id
		       WHERE f.rowid IS NULL`
		args := []any{}
		if scope != "" {
			mq += ` AND sm.session_id = ?`
			args = append(args, scope)
		}
		mq += ` ORDER BY sm.id`
		rows, err := db.QueryContext(ctx, mq, args...)
		if err != nil {
			return fmt.Errorf("session: verify trigram fts missing: %w", err)
		}
		for rows.Next() {
			var id int64
			var sid string
			if err := rows.Scan(&id, &sid); err != nil {
				rows.Close()
				return fmt.Errorf("session: verify scan trigram fts missing: %w", err)
			}
			col.add(codeFTSMissingRow, verifySeverityWarn, sid, id,
				fmt.Sprintf("message missing from %s", verifyFTSTrigramIndexLabel))
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("session: verify iterate trigram fts missing: %w", err)
		}
		rows.Close()

		// Orphan trigram rows carry no session id; only report them on an
		// unscoped run (a scoped run cannot attribute them).
		if scope == "" {
			oq := `SELECT f.rowid FROM session_messages_fts_trigram f
			       LEFT JOIN session_messages sm ON sm.id = f.rowid
			       WHERE sm.id IS NULL`
			orows, err := db.QueryContext(ctx, oq)
			if err != nil {
				return fmt.Errorf("session: verify trigram fts orphan: %w", err)
			}
			for orows.Next() {
				var id int64
				if err := orows.Scan(&id); err != nil {
					orows.Close()
					return fmt.Errorf("session: verify scan trigram fts orphan: %w", err)
				}
				col.add(codeFTSOrphanRow, verifySeverityWarn, "", id,
					fmt.Sprintf("orphan row in %s (rowid %d has no message)", verifyFTSTrigramIndexLabel, id))
			}
			if err := orows.Err(); err != nil {
				orows.Close()
				return fmt.Errorf("session: verify iterate trigram fts orphan: %w", err)
			}
			orows.Close()
		}
	}
	return nil
}

// --- orphan side tables + projection watermark ------------------------------

func verifyCheckOrphans(ctx context.Context, db *sql.DB, scope string, allSessionIDs map[string]struct{}, col *verifyCollector) error {
	// Projection cache: orphan rows + watermark bounds.
	projOK, err := verifyTableExists(ctx, db, verifyProjectionCacheTable)
	if err != nil {
		return err
	}
	if projOK {
		counts := make(map[string]int64)
		rows, err := db.QueryContext(ctx, `SELECT session_id, COUNT(*) FROM session_messages GROUP BY session_id`)
		if err != nil {
			return fmt.Errorf("session: verify message counts: %w", err)
		}
		for rows.Next() {
			var sid string
			var n int64
			if err := rows.Scan(&sid, &n); err != nil {
				rows.Close()
				return fmt.Errorf("session: verify scan message count: %w", err)
			}
			counts[sid] = n
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("session: verify iterate message counts: %w", err)
		}
		rows.Close()

		pq := `SELECT session_id, key, ver, seq FROM session_projection_cache ORDER BY session_id, key`
		prows, err := db.QueryContext(ctx, pq)
		if err != nil {
			return fmt.Errorf("session: verify projection cache: %w", err)
		}
		for prows.Next() {
			var sid, key string
			var ver, seq int64
			if err := prows.Scan(&sid, &key, &ver, &seq); err != nil {
				prows.Close()
				return fmt.Errorf("session: verify scan projection cache: %w", err)
			}
			if _, exists := allSessionIDs[sid]; !exists {
				// Orphan rows belong to no session: store-level finding even
				// on a session-scoped run.
				col.add(codeOrphanProjection, verifySeverityWarn, sid, 0,
					fmt.Sprintf("projection cache row key=%q references missing session %s", key, sid))
				continue
			}
			if scope != "" && sid != scope {
				continue
			}
			n := counts[sid]
			if seq < 0 || seq > n {
				col.add(codeProjectionWatermark, verifySeverityWarn, sid, 0,
					fmt.Sprintf("projection cache row key=%q seq=%d out of range for %d messages", key, seq, n))
			}
		}
		if err := prows.Err(); err != nil {
			prows.Close()
			return fmt.Errorf("session: verify iterate projection cache: %w", err)
		}
		prows.Close()
	}

	// Child descriptors: orphan when parent_session_id (or a non-empty
	// session_id) has no sessions row. Not attributable to one session, so
	// only checked on unscoped runs.
	if scope == "" {
		descOK, err := verifyTableExists(ctx, db, verifyChildDescriptorsTable)
		if err != nil {
			return err
		}
		if descOK {
			drows, err := db.QueryContext(ctx,
				`SELECT child_id, parent_session_id, COALESCE(session_id, '') FROM child_descriptors ORDER BY child_id`)
			if err != nil {
				return fmt.Errorf("session: verify child descriptors: %w", err)
			}
			for drows.Next() {
				var childID, parentID, sessionID string
				if err := drows.Scan(&childID, &parentID, &sessionID); err != nil {
					drows.Close()
					return fmt.Errorf("session: verify scan child descriptor: %w", err)
				}
				_, parentOK := allSessionIDs[parentID]
				sessionMissing := sessionID != "" && !verifyHasString(allSessionIDs, sessionID)
				if !parentOK || sessionMissing {
					col.add(codeOrphanDescriptor, verifySeverityWarn, "", 0,
						fmt.Sprintf("child descriptor %s references missing session (parent=%s session=%s)", childID, parentID, sessionID))
				}
			}
			if err := drows.Err(); err != nil {
				drows.Close()
				return fmt.Errorf("session: verify iterate child descriptors: %w", err)
			}
			drows.Close()
		}
	}

	// Vectors: orphan when session_message_vectors has a message id with no
	// session_messages row. Skipped entirely when the vec0 table is absent or
	// unreadable in this build (sqlite-vec unavailable) — the note in the
	// leaf says suppress rather than fail.
	if scope == "" {
		vecOK, err := verifyTableExists(ctx, db, verifyVectorsTable)
		if err != nil {
			return err
		}
		if vecOK {
			msgIDs, err := verifyQueryInt64Set(ctx, db, `SELECT id FROM session_messages`)
			if err != nil {
				return err
			}
			vrows, err := db.QueryContext(ctx, `SELECT message_id FROM session_message_vectors`)
			if err != nil {
				// vec0 module unavailable despite the schema row: suppress.
				return nil
			}
			for vrows.Next() {
				var id int64
				if err := vrows.Scan(&id); err != nil {
					vrows.Close()
					return fmt.Errorf("session: verify scan vector row: %w", err)
				}
				if _, exists := msgIDs[id]; !exists {
					col.add(codeOrphanVector, verifySeverityWarn, "", id,
						fmt.Sprintf("vector row for message_id %d has no session_messages row", id))
				}
			}
			if err := vrows.Err(); err != nil {
				vrows.Close()
				return fmt.Errorf("session: verify iterate vector rows: %w", err)
			}
			vrows.Close()
		}
	}
	return nil
}

func verifyHasString(set map[string]struct{}, key string) bool {
	_, ok := set[key]
	return ok
}

func verifyQueryInt64Set(ctx context.Context, db *sql.DB, query string, args ...any) (map[int64]struct{}, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("session: verify query id set: %w", err)
	}
	defer rows.Close()
	out := make(map[int64]struct{})
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("session: verify scan id set: %w", err)
		}
		out[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("session: verify iterate id set: %w", err)
	}
	return out, nil
}

func verifyAnyInt64(v any) (int64, bool) {
	switch t := v.(type) {
	case int64:
		return t, true
	case int:
		return int64(t), true
	case float64:
		return int64(t), true
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64)
		return n, err == nil
	case []byte:
		n, err := strconv.ParseInt(strings.TrimSpace(string(t)), 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}
