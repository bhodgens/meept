package archive

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/bhodgens/meept/internal/session"
)

// MessageSearchHit is the search result shape returned by the archive-aware
// search methods (same wire shape as session.MessageSearchResult).
type MessageSearchHit = session.MessageSearchResult

// SessionFilter narrows ListWithArchives. The zero value lists every session
// (hot + archive-resident), matching ListWithArchives' union contract.
type SessionFilter struct {
	// OriginAny mirrors Store.ListFiltered's origin allow-list: empty/nil
	// means all origins.
	OriginAny []string
	// Limit caps the merged result after sorting (0 = unlimited).
	Limit int
}

// ListArchivedSessions implements session.ArchiveSessionLister: the
// hot+archive union as session pointers for the session RPC list handler.
func (s *ArchivedStore) ListArchivedSessions(ctx context.Context, originAny []string, limit int) ([]*session.Session, error) {
	rows, err := s.ListWithArchives(ctx, SessionFilter{OriginAny: originAny, Limit: limit})
	if err != nil {
		return nil, err
	}
	out := make([]*session.Session, 0, len(rows))
	for i := range rows {
		out = append(out, &rows[i])
	}
	return out, nil
}

// ListWithArchives returns the union of hot sessions and archive-resident
// session metadata, ordered by archived ASC, last_activity DESC (same sort
// contract as Store.List). It never thaws or mutates archives.
func (s *ArchivedStore) ListWithArchives(ctx context.Context, filter SessionFilter) ([]session.Session, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	hotList, err := s.hot.ListFiltered(filter.OriginAny)
	if err != nil {
		return nil, err
	}
	if err := s.loc.rebuild(); err != nil {
		return nil, err
	}

	out := make([]session.Session, 0, len(hotList))
	seen := make(map[string]bool, len(hotList))
	for _, hs := range hotList {
		if hs == nil {
			continue
		}
		out = append(out, *hs)
		seen[hs.ID] = true
	}

	originAllow := make(map[string]bool, len(filter.OriginAny))
	for _, o := range filter.OriginAny {
		originAllow[o] = true
	}

	for _, path := range s.loc.archivePaths() {
		archived, err := s.readArchiveSessions(ctx, path)
		if err != nil {
			return nil, err
		}
		for _, as := range archived {
			if seen[as.ID] {
				continue
			}
			if len(filter.OriginAny) > 0 && !originAllow[as.Origin] {
				continue
			}
			seen[as.ID] = true
			out = append(out, as)
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Archived != out[j].Archived {
			return !out[i].Archived
		}
		if !out[i].LastActivity.Equal(out[j].LastActivity) {
			return out[i].LastActivity.After(out[j].LastActivity)
		}
		return out[i].ID < out[j].ID
	})
	if filter.Limit > 0 && len(out) > filter.Limit {
		out = out[:filter.Limit]
	}
	return out, nil
}

// readArchiveSessions reads every sessions row from one archive file and
// projects message_count / agents the same way the hot List does.
func (s *ArchivedStore) readArchiveSessions(ctx context.Context, path string) ([]session.Session, error) {
	var out []session.Session
	err := s.withArchive(path, func(db *sql.DB) error {
		rows, err := db.QueryContext(ctx,
			`SELECT `+archiveSessionSelectCols+` FROM sessions s ORDER BY s.archived ASC, s.last_activity DESC`)
		if err != nil {
			return fmt.Errorf("archive: list sessions in %s: %w", path, err)
		}
		for rows.Next() {
			sess := scanArchivedSessionRow(rows.Scan)
			if sess == nil {
				if closeErr := rows.Close(); closeErr != nil {
					logDebug("archive: close archive session rows", "error", closeErr)
				}
				return fmt.Errorf("archive: scan session row in %s", path)
			}
			out = append(out, *sess)
		}
		if err := rows.Err(); err != nil {
			if closeErr := rows.Close(); closeErr != nil {
				logDebug("archive: close archive session rows", "error", closeErr)
			}
			return fmt.Errorf("archive: iterate sessions in %s: %w", path, err)
		}
		if err := rows.Close(); err != nil {
			logDebug("archive: close archive session rows", "error", err)
		}

		counts, err := archiveMessageCounts(ctx, db)
		if err != nil {
			return err
		}
		agents, err := archiveSessionAgents(ctx, db)
		if err != nil {
			return err
		}
		for i := range out {
			n := counts[out[i].ID]
			out[i].MessageCount = &n
			list := agents[out[i].ID]
			if list == nil {
				list = []string{}
			}
			out[i].Agents = list
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func archiveMessageCounts(ctx context.Context, db *sql.DB) (map[string]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT session_id, COUNT(*) FROM session_messages GROUP BY session_id`)
	if err != nil {
		return nil, fmt.Errorf("archive: project message counts: %w", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("archive: scan message count: %w", err)
		}
		out[id] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("archive: iterate message counts: %w", err)
	}
	return out, nil
}

func archiveSessionAgents(ctx context.Context, db *sql.DB) (map[string][]string, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT DISTINCT session_id, agent_id FROM session_messages
		WHERE agent_id != ''
		ORDER BY session_id ASC, agent_id ASC`)
	if err != nil {
		return nil, fmt.Errorf("archive: project session agents: %w", err)
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var id, agent string
		if err := rows.Scan(&id, &agent); err != nil {
			return nil, fmt.Errorf("archive: scan session agent: %w", err)
		}
		out[id] = append(out[id], agent)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("archive: iterate session agents: %w", err)
	}
	return out, nil
}

// SearchMessagesWithArchives performs keyword search. With SearchArchives off
// (the default) it is hot-only; with it on it fans out to every archive (or
// just the one holding sessionID when scoped) and merges normalized ranks.
func (s *ArchivedStore) SearchMessagesWithArchives(ctx context.Context, query string, limit int, sessionID string) ([]MessageSearchHit, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 20
	}
	sanitized := fts5SanitizeQuery(query)
	if sanitized == "" {
		return nil, nil
	}

	var hits []MessageSearchHit
	if sessionID == "" || s.hot.Get(sessionID) != nil {
		hotHits, err := s.hot.SearchMessages(ctx, query, limit)
		if err != nil {
			return nil, err
		}
		for _, h := range hotHits {
			if sessionID != "" && h.SessionID != sessionID {
				continue
			}
			hits = append(hits, h)
		}
	}

	if s.opts.SearchArchives {
		paths, err := s.searchArchivePaths(sessionID)
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			archHits, err := s.searchArchiveKeyword(ctx, path, sanitized, limit, sessionID)
			if err != nil {
				return nil, err
			}
			hits = append(hits, archHits...)
		}
	}

	return mergeSearchHits(hits, limit), nil
}

// SearchMessagesSubstringWithArchives performs trigram substring search with
// the same hot-only default / archive fan-out opt-in contract.
func (s *ArchivedStore) SearchMessagesSubstringWithArchives(ctx context.Context, query string, limit int, sessionID string) ([]MessageSearchHit, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 20
	}
	if strings.TrimSpace(query) == "" || utf8.RuneCountInString(query) < 3 {
		return nil, nil
	}
	literal := `"` + strings.ReplaceAll(query, `"`, `""`) + `"`

	var hits []MessageSearchHit
	hotHits, err := s.hot.SearchMessagesSubstring(ctx, query, limit, sessionID)
	if err != nil {
		return nil, err
	}
	hits = append(hits, hotHits...)

	if s.opts.SearchArchives {
		paths, err := s.searchArchivePaths(sessionID)
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			archHits, err := s.searchArchiveSubstring(ctx, path, literal, query, limit, sessionID)
			if err != nil {
				return nil, err
			}
			hits = append(hits, archHits...)
		}
	}

	return mergeSearchHits(hits, limit), nil
}

// searchArchivePaths returns the archive files to search: the single file
// holding sessionID when scoped, or every archive file otherwise.
func (s *ArchivedStore) searchArchivePaths(sessionID string) ([]string, error) {
	if err := s.loc.rebuild(); err != nil {
		return nil, err
	}
	if sessionID != "" {
		if s.hot.Get(sessionID) != nil {
			return nil, nil // scoped to a hot session: archives hold nothing for it
		}
		if p, ok := s.archivePath(sessionID); ok {
			return []string{p}, nil
		}
		return nil, nil
	}
	return s.loc.archivePaths(), nil
}

func (s *ArchivedStore) searchArchiveKeyword(ctx context.Context, path, sanitized string, limit int, sessionID string) ([]MessageSearchHit, error) {
	var hits []MessageSearchHit
	err := s.withArchive(path, func(db *sql.DB) error {
		q := `
		SELECT sm.id, sm.session_id, sm.role, sm.content, sm.timestamp,
		       bm25(session_messages_fts) AS rank,
		       snippet(session_messages_fts, 3, '<mark>', '</mark>', '...', 20) AS snip
		FROM session_messages_fts fts
		JOIN session_messages sm ON sm.id = fts.message_id
		WHERE session_messages_fts MATCH ?`
		args := []any{sanitized}
		if sessionID != "" {
			q += ` AND sm.session_id = ?`
			args = append(args, sessionID)
		}
		q += ` ORDER BY rank LIMIT ?`
		args = append(args, limit)
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("archive: keyword search %s: %w", path, err)
		}
		defer rows.Close()
		for rows.Next() {
			var r session.MessageSearchResult
			var rank float64
			if err := rows.Scan(&r.MessageID, &r.SessionID, &r.Role, &r.Content, &r.Timestamp, &rank, &r.Snippet); err != nil {
				return fmt.Errorf("archive: scan keyword hit: %w", err)
			}
			r.Relevance = normalizeRank(rank)
			hits = append(hits, r)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("archive: iterate keyword hits: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return hits, nil
}

func (s *ArchivedStore) searchArchiveSubstring(ctx context.Context, path, literal, query string, limit int, sessionID string) ([]MessageSearchHit, error) {
	run := func(match string) ([]MessageSearchHit, error) {
		var hits []MessageSearchHit
		err := s.withArchive(path, func(db *sql.DB) error {
			q := `
		SELECT sm.id, sm.session_id, sm.role, sm.content, sm.timestamp,
		       bm25(session_messages_fts_trigram) AS rank,
		       snippet(session_messages_fts_trigram, 0, '<mark>', '</mark>', '...', 20) AS snip
		FROM session_messages_fts_trigram fts
		JOIN session_messages sm ON sm.id = fts.rowid
		WHERE session_messages_fts_trigram MATCH ?`
			args := []any{match}
			if sessionID != "" {
				q += ` AND sm.session_id = ?`
				args = append(args, sessionID)
			}
			q += ` ORDER BY rank LIMIT ?`
			args = append(args, limit)
			rows, err := db.QueryContext(ctx, q, args...)
			if err != nil {
				return fmt.Errorf("archive: substring search %s: %w", path, err)
			}
			defer rows.Close()
			for rows.Next() {
				var r session.MessageSearchResult
				var rank float64
				if err := rows.Scan(&r.MessageID, &r.SessionID, &r.Role, &r.Content, &r.Timestamp, &rank, &r.Snippet); err != nil {
					return fmt.Errorf("archive: scan substring hit: %w", err)
				}
				r.Relevance = normalizeRank(rank)
				hits = append(hits, r)
			}
			if err := rows.Err(); err != nil {
				return fmt.Errorf("archive: iterate substring hits: %w", err)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		return hits, nil
	}

	hits, err := run(literal)
	if err != nil {
		return nil, err
	}
	if len(hits) > 0 {
		return hits, nil
	}
	if orQuery := trigramOrQuery(query); orQuery != "" && orQuery != literal {
		return run(orQuery)
	}
	return hits, nil
}

// mergeSearchHits sorts merged hits by normalized relevance (descending),
// removes exact duplicates, and caps to limit.
func mergeSearchHits(hits []MessageSearchHit, limit int) []MessageSearchHit {
	if len(hits) == 0 {
		return hits
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Relevance != hits[j].Relevance {
			return hits[i].Relevance > hits[j].Relevance
		}
		if hits[i].SessionID != hits[j].SessionID {
			return hits[i].SessionID < hits[j].SessionID
		}
		if hits[i].MessageID != hits[j].MessageID {
			return hits[i].MessageID < hits[j].MessageID
		}
		return hits[i].Content < hits[j].Content
	})
	type hitKey struct {
		sessionID string
		messageID int64
		content   string
	}
	seen := make(map[hitKey]bool, len(hits))
	out := hits[:0]
	for _, h := range hits {
		k := hitKey{sessionID: h.SessionID, messageID: h.MessageID, content: h.Content}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, h)
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// normalizeRank maps bm25's negative score to 0..1 (more negative = better),
// mirroring SQLiteStore's search normalization.
func normalizeRank(rank float64) float64 {
	rel := 1.0 - math.Exp(rank)
	if rel < 0 {
		rel = 0
	}
	return rel
}

// fts5SanitizeQuery wraps each whitespace token in double quotes so FTS5
// query syntax characters are treated literally (mirrors the hot store).
func fts5SanitizeQuery(q string) string {
	fields := strings.Fields(q)
	if len(fields) == 0 {
		return ""
	}
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		esc := strings.ReplaceAll(f, `"`, `""`)
		parts = append(parts, `"`+esc+`"`)
	}
	return strings.Join(parts, " ")
}

// trigramOrQuery builds the loose 3-rune-window OR fallback query for
// substring search (mirrors the hot store).
func trigramOrQuery(query string) string {
	runes := []rune(query)
	if len(runes) < 3 {
		return ""
	}
	seen := make(map[string]struct{}, len(runes)-2)
	parts := make([]string, 0, len(runes)-2)
	for i := 0; i+3 <= len(runes); i++ {
		w := string(runes[i : i+3])
		key := strings.ToLower(w)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		parts = append(parts, `"`+strings.ReplaceAll(w, `"`, `""`)+`"`)
	}
	return strings.Join(parts, " OR ")
}
