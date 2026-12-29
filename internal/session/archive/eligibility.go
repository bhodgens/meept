package archive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
)

// Eligible returns the session ids eligible for rollover under the C-H1
// rules:
//
//	(archived = 1 AND last_activity < now - grace_days)
//	OR (last_activity < now - cold_grace_days)
//
// Exclusions: current UTC month bucket, attached clients, foreground flag,
// live turn/compaction lease, parked turns, and child_descriptors rows
// parented by (or belonging to) the session.
//
// When opts.SessionIDs is non-empty the scan narrows to those candidates but
// still applies every eligibility rule (an ineligible named id is omitted).
func (m *Manager) Eligible(ctx context.Context, opts RolloverOptions) ([]string, error) {
	if m == nil || m.hotDB == nil {
		return nil, fmt.Errorf("archive: nil manager")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now := m.nowUTC()
	var requested map[string]bool
	if len(opts.SessionIDs) > 0 {
		requested = make(map[string]bool, len(opts.SessionIDs))
		for _, id := range opts.SessionIDs {
			if id != "" {
				requested[id] = true
			}
		}
	}

	rows, err := m.hotDB.QueryContext(ctx, `
		SELECT id,
		       COALESCE(archived, 0),
		       COALESCE(last_activity, ''),
		       COALESCE(attached_clients, '[]'),
		       COALESCE(foreground, 0)
		FROM sessions
		ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("archive: scan sessions for eligibility: %w", err)
	}
	defer rows.Close()

	graceCutoff := now.Add(-time.Duration(m.opts.GraceDays) * 24 * time.Hour)
	coldCutoff := now.Add(-time.Duration(m.opts.ColdGraceDays) * 24 * time.Hour)
	keepHotCutoff := now.Add(-time.Duration(m.opts.KeepHotDays) * 24 * time.Hour)
	currentMonth := now.Format("2006-01")

	var eligible []string
	for rows.Next() {
		var (
			id           string
			archived     int
			lastActivity string
			attachedRaw  string
			foreground   int
		)
		if err := rows.Scan(&id, &archived, &lastActivity, &attachedRaw, &foreground); err != nil {
			return nil, fmt.Errorf("archive: scan session row: %w", err)
		}
		if requested != nil && !requested[id] {
			continue
		}
		reason, err := m.ineligibleReason(ctx, now, currentMonth, graceCutoff, coldCutoff, keepHotCutoff,
			id, archived != 0, lastActivity, attachedRaw, foreground != 0)
		if err != nil {
			return nil, err
		}
		if reason != "" {
			continue
		}
		eligible = append(eligible, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("archive: iterate session rows: %w", err)
	}
	sort.Strings(eligible)
	return eligible, nil
}

// ineligibleReason returns a non-empty reason when the candidate must not be
// rolled, or "" when it is eligible.
//
// Collection members (R5): NeverArchiveHot returns "never archive hot
// sessions" after the existing exclusion checks; otherwise KeepHotDays is an
// override deadline (last_activity + keep_hot_days) replacing the
// archived/cold grace branches. Non-members keep the original rules.
func (m *Manager) ineligibleReason(ctx context.Context, now time.Time, currentMonth string,
	graceCutoff, coldCutoff, keepHotCutoff time.Time, sessionID string, archived bool,
	lastActivity, attachedRaw string, foreground bool) (string, error) {

	at, err := parseActivityTime(lastActivity)
	if err != nil {
		return "unparseable last_activity", nil
	}
	if at.UTC().Format("2006-01") == currentMonth {
		return "current month bucket", nil
	}
	member, err := m.isCollectionMember(ctx, sessionID)
	if err != nil {
		return "", err
	}
	if member {
		// keep_hot_days override: archived/cold grace do not apply to
		// members. When NeverArchiveHot is on the keep-hot short-circuit
		// runs after the existing exclusions below so every exclusion can
		// still reject the candidate.
		if !m.opts.NeverArchiveHot && !at.Before(keepHotCutoff) {
			return "within keep hot window", nil
		}
	} else if archived {
		if !at.Before(graceCutoff) {
			return "within archived grace window", nil
		}
	} else {
		if !at.Before(coldCutoff) {
			return "within cold grace ceiling", nil
		}
	}
	if hasAttachedClients(attachedRaw) {
		return "attached clients", nil
	}
	if foreground {
		return "foreground session", nil
	}
	hasChildren, err := m.childDescriptorsPresent(ctx, sessionID)
	if err != nil {
		return "", err
	}
	if hasChildren {
		return "has child descriptors", nil
	}
	active, err := m.leaseActive(ctx, sessionID, now)
	if err != nil {
		return "", err
	}
	if active {
		return "live turn/compaction lease", nil
	}
	parked, err := m.parkedTurns(ctx, sessionID)
	if err != nil {
		return "", err
	}
	if parked {
		return "parked turn references session", nil
	}
	if member && m.opts.NeverArchiveHot {
		return "never archive hot sessions", nil
	}
	return "", nil
}

// isCollectionMember reports whether sessionID belongs to any collection.
// The collections tables belong to the session store (leaf 01); a store
// without them has no members.
func (m *Manager) isCollectionMember(ctx context.Context, sessionID string) (bool, error) {
	var one int
	err := m.hotDB.QueryRowContext(ctx,
		`SELECT 1 FROM session_collection_members WHERE session_id = ? LIMIT 1`,
		sessionID).Scan(&one)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) || strings.Contains(err.Error(), "no such table") {
			return false, nil
		}
		return false, fmt.Errorf("archive: probe collection membership for %s: %w", sessionID, err)
	}
	return true, nil
}

func parseActivityTime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, fmt.Errorf("empty last_activity")
	}
	return migrate.ParseIsoTime(raw)
}

func hasAttachedClients(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" || raw == "null" {
		return false
	}
	var clients []string
	if err := json.Unmarshal([]byte(raw), &clients); err != nil {
		// Conservative: malformed attachment state is never rolled.
		return true
	}
	return len(clients) > 0
}

// childDescriptorsPresent reports whether any child descriptor references the
// session as parent or session (both keep the session hot for cold resume).
func (m *Manager) childDescriptorsPresent(ctx context.Context, sessionID string) (bool, error) {
	var n int
	err := m.hotDB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM child_descriptors WHERE parent_session_id = ? OR session_id = ?`,
		sessionID, sessionID).Scan(&n)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return false, nil
		}
		return false, fmt.Errorf("archive: probe child descriptors for %s: %w", sessionID, err)
	}
	return n > 0, nil
}

// leaseActive consults the configured callback, else the hot lease table
// (session_turn_leases holds epoch-millisecond expiry stamps).
func (m *Manager) leaseActive(ctx context.Context, sessionID string, now time.Time) (bool, error) {
	if m.opts.LeaseActive != nil {
		return m.opts.LeaseActive(ctx, sessionID)
	}
	var n int
	err := m.hotDB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM session_turn_leases WHERE session_id = ? AND expires_at > ?`,
		sessionID, now.UnixMilli()).Scan(&n)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return false, nil
		}
		return false, fmt.Errorf("archive: probe leases for %s: %w", sessionID, err)
	}
	return n > 0, nil
}

func (m *Manager) parkedTurns(ctx context.Context, sessionID string) (bool, error) {
	if m.opts.ParkedTurns == nil {
		return false, nil
	}
	parked, err := m.opts.ParkedTurns(ctx, sessionID)
	if err != nil {
		return false, fmt.Errorf("archive: parked-turns check for %s: %w", sessionID, err)
	}
	return parked, nil
}
