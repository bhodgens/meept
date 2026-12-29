package models

import (
	"strconv"
	"strings"

	"charm.land/bubbles/v2/table"
	"charm.land/lipgloss/v2"

	"github.com/bhodgens/meept/internal/tui/types"
)

// unboundBucket is the C2 catch-all for sessions with no project binding.
const unboundBucket = "unbound"

// unassignedBucket is the C4 catch-all for employee/agent group modes.
const unassignedBucket = "unassigned"

// Collapse-state namespace prefixes (session-origin-views C4). Keys in the
// collapsed/headerRows maps are always prefixed, so a project literally
// named like an agent id (or the shared "unassigned"/"unbound" catch-alls)
// can never share collapse state across group modes. Pinned by
// TestSessionTree_CollapseKeysNamespacedAcrossModes.
const (
	bucketNSProject  = "proj:"
	bucketNSEmployee = "emp:"
	bucketNSAgent    = "ag:"
)

// bucketFor returns the C2 project bucket for a session: ProjectID first, then
// ProjectPath, then the "unbound" catch-all. This is the single definition of
// project grouping shared by the tree renderer and the collapse state.
func bucketFor(s types.Session) string {
	if s.ProjectID != "" {
		return s.ProjectID
	}
	if s.ProjectPath != "" {
		return s.ProjectPath
	}
	return unboundBucket
}

// bucketKeysFor returns the namespaced collapse-key buckets a session
// renders under in the current group mode (C4). Project mode reproduces the
// existing bucketFor behavior exactly; employee mode buckets on
// EmployeeID (empty -> "unassigned"); agent mode fans the session out under
// EVERY id in Agents (none -> "unassigned"), so one row set can repeat
// across buckets.
func (m *SessionsModel) bucketKeysFor(s types.Session) []string {
	switch m.groupMode {
	case groupEmployee:
		b := s.EmployeeID
		if b == "" {
			b = unassignedBucket
		}
		return []string{bucketNSEmployee + b}
	case groupAgent:
		keys := make([]string, 0, len(s.Agents))
		for _, a := range s.Agents {
			if a != "" {
				keys = append(keys, bucketNSAgent+a)
			}
		}
		if len(keys) == 0 {
			keys = append(keys, bucketNSAgent+unassignedBucket)
		}
		return keys
	case groupProject:
		return []string{bucketNSProject + bucketFor(s)}
	default:
		// Out-of-range groupMode (defensive): render as project mode.
		return []string{bucketNSProject + bucketFor(s)}
	}
}

// bucketLabel recovers the display label from a namespaced bucket key.
func bucketLabel(key string) string {
	for _, p := range []string{bucketNSProject, bucketNSEmployee, bucketNSAgent} {
		if rest, ok := strings.CutPrefix(key, p); ok {
			return rest
		}
	}
	return key
}

// Row kinds of the derived tree (sessionTreeRows.kinds). Header and
// show-more rows carry a nil session; the kind distinguishes them.
const (
	rowKindSession = iota
	rowKindHeader
	rowKindShowMore
)

// bucketCap is the C4 per-bucket visible cap: 20 base rows, extended by
// another 20 per show-more press on that bucket (k = 1 + presses).
const bucketCapBase = 20

func bucketCap(presses int) int {
	return bucketCapBase * (1 + presses)
}

// sessionTreeRows is the derived, flat rendering of the grouped session tree.
// Every slice is parallel to rows: sessions[i] is nil for a group header row
// and for a show-more row, kinds[i] says which, and buckets[i] is the
// namespaced bucket of header, child, and show-more rows alike.
type sessionTreeRows struct {
	rows         []table.Row
	sessions     []*types.Session
	buckets      []string
	kinds        []int8
	headers      map[string]int // bucket -> row index of its group header
	showMoreRows map[string]int // bucket -> row index of its show-more row
}

// buildSessionTreeRows groups the (already sorted) sessions into the current
// group mode's buckets, preserving first-appearance order, and emits one
// header row per bucket followed by that bucket's children when it is
// expanded. A collapsed bucket emits only its header, which hides its child
// rows from both View() and the table's row slice. Expanded buckets render
// at most bucketCap rows (C4); the remainder collapses into a trailing
// "show more (N)" row that Enter/Right extends by another 20.
func (m *SessionsModel) buildSessionTreeRows() sessionTreeRows {
	result := sessionTreeRows{headers: make(map[string]int), showMoreRows: make(map[string]int)}

	type bucketGroup struct {
		sessions []*types.Session
	}

	order := make([]string, 0)
	groups := make(map[string]*bucketGroup)
	visible := m.visibleSessions()
	for i := range visible {
		s := &visible[i]
		for _, key := range m.bucketKeysFor(*s) {
			g, ok := groups[key]
			if !ok {
				g = &bucketGroup{}
				groups[key] = g
				order = append(order, key)
			}
			g.sessions = append(g.sessions, s)
		}
	}

	// Derive title truncation from the dynamic column width so wider
	// terminals can show more of the session name/description (and of a
	// long ProjectPath bucket name).
	titleW := max(m.width*38/100-2, 15)

	headerStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(paletteColor("primary"))

	showMoreStyle := lipgloss.NewStyle().
		Italic(true).
		Foreground(paletteColor("textMuted"))

	addRow := func(bucket string, sess *types.Session, kind int8, cells table.Row) {
		idx := len(result.rows)
		result.rows = append(result.rows, cells)
		result.sessions = append(result.sessions, sess)
		result.buckets = append(result.buckets, bucket)
		result.kinds = append(result.kinds, kind)
		if kind == rowKindHeader {
			result.headers[bucket] = idx
		}
	}

	for _, bucket := range order {
		g := groups[bucket]
		collapsed := m.collapsed[bucket]
		marker := "▾"
		if collapsed {
			marker = "▸"
		}
		// L15 (UI lowercase rule, GUI parity with sessions_list.dart's
		// bucket.toLowerCase()): lowercase the header label only — the
		// bucket key itself keeps its raw case (plus namespace prefix) for
		// grouping/collapse state.
		label := headerStyle.Render(marker + " " + types.TruncateString(strings.ToLower(bucketLabel(bucket)), titleW) + " (" + strconv.Itoa(len(g.sessions)) + ")")
		addRow(bucket, nil, rowKindHeader, table.Row{label, "", ""})
		if collapsed {
			continue
		}

		visible := min(bucketCap(m.showMore[bucket]), len(g.sessions))
		hidden := len(g.sessions) - visible

		for _, sess := range g.sessions[:visible] {
			// Add designation indicator prefix
			desigPrefix := ""
			if sess.Designation != nil && sess.Designation.Status != "none" {
				switch sess.Designation.Status {
				case "requires_approval":
					desigPrefix = "! "
				case "waiting_human":
					desigPrefix = "? "
				case "human_responded":
					desigPrefix = "R "
				case "bot_thinking":
					desigPrefix = "... "
				}
			}
			// Archived sessions get a visual marker so the dim styling is
			// discoverable even on terminals that ignore foreground color.
			archPrefix := ""
			if sess.Archived {
				archPrefix = "(archived) "
			}
			title := sess.Description
			if title == "" {
				title = sess.Name
			}

			// C5 collection chips: `[<collection name>]` (lowercase) after
			// the title for each collection holding this session.
			chipText := ""
			for _, name := range m.collectionChipsFor(sess.ID) {
				chipText += " [" + strings.ToLower(name) + "]"
			}

			titleLimit := max(titleW-len(chipText), 8)
			titleCell := desigPrefix + archPrefix + types.TruncateString(title, titleLimit) + chipText
			createdCell := m.formatTime(sess.CreatedAt)
			activityCell := m.formatTimeRelative(sess.LastActivity)

			if sess.Archived {
				titleCell = archivedRowStyle().Render(titleCell)
				createdCell = archivedRowStyle().Render(createdCell)
				activityCell = archivedRowStyle().Render(activityCell)
			}

			addRow(bucket, sess, rowKindSession, table.Row{titleCell, createdCell, activityCell})
		}

		if hidden > 0 {
			// C4: the cap's remainder collapses into one action row;
			// expanding it needs no refetch — the full bucket is cached.
			cell := showMoreStyle.Render("▸ show more (" + strconv.Itoa(hidden) + ")")
			addRow(bucket, nil, rowKindShowMore, table.Row{cell, "", ""})
			result.showMoreRows[bucket] = len(result.rows) - 1
		}
	}

	return result
}

// bucketAtCursor returns the namespaced bucket of the row the table cursor
// sits on. It works for group header, child session, and show-more rows.
func (m *SessionsModel) bucketAtCursor() string {
	idx := m.table.Cursor()
	if idx < 0 || idx >= len(m.rowBuckets) {
		return ""
	}
	return m.rowBuckets[idx]
}

// cursorIsShowMore reports whether the cursor row is a bucket's "show
// more" action row.
func (m *SessionsModel) cursorIsShowMore() bool {
	idx := m.table.Cursor()
	return idx >= 0 && idx < len(m.rowKinds) && m.rowKinds[idx] == rowKindShowMore
}

// expandShowMore raises the current bucket's visible cap by another
// bucketCapBase rows (C4: show-more extends without refetch) and rebuilds
// the rows. The cursor follows the bucket's show-more row when one is
// still present (repeat presses keep landing on it); otherwise it parks
// on the bucket header.
func (m *SessionsModel) expandShowMore() {
	bucket := m.bucketAtCursor()
	if bucket == "" {
		return
	}
	if m.showMore == nil {
		m.showMore = make(map[string]int)
	}
	m.showMore[bucket]++
	m.updateSessionsTable()
	if idx, ok := m.showMoreRows[bucket]; ok {
		m.table.SetCursor(idx)
		m.selected = nil
		return
	}
	if idx, ok := m.headerRows[bucket]; ok {
		m.table.SetCursor(idx)
		m.selected = m.selectedSession()
	}
}

// setBucketCollapsed expands or collapses the bucket under the cursor and
// rebuilds the rows. The cursor is restored to that bucket's header so the
// group stays in place after its children are shown or hidden.
func (m *SessionsModel) setBucketCollapsed(bucket string, collapsed bool) {
	if bucket == "" {
		return
	}
	if m.collapsed == nil {
		m.collapsed = make(map[string]bool)
	}
	if collapsed {
		m.collapsed[bucket] = true
	} else {
		delete(m.collapsed, bucket)
	}

	m.updateSessionsTable()
	if idx, ok := m.headerRows[bucket]; ok {
		m.table.SetCursor(idx)
		m.selected = m.selectedSession()
	}
}
