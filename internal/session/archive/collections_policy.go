package archive

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// collectionMembers returns collection_id -> member session ids from the hot
// store's collection tables (plans/20261228-collections, leaf 01). The
// archive package only reads them with SQL; stores predating collections have
// no table and report no memberships.
func (m *Manager) collectionMembers(ctx context.Context) (map[string][]string, error) {
	rows, err := m.hotDB.QueryContext(ctx,
		`SELECT collection_id, session_id FROM session_collection_members ORDER BY collection_id ASC, session_id ASC`)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return nil, nil
		}
		return nil, fmt.Errorf("archive: scan collection members: %w", err)
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var cid, sid string
		if err := rows.Scan(&cid, &sid); err != nil {
			return nil, fmt.Errorf("archive: scan collection member row: %w", err)
		}
		out[cid] = append(out[cid], sid)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("archive: iterate collection members: %w", err)
	}
	return out, nil
}

// rollUnits groups collection memberships into roll units: collections that
// share a session are unioned (a session in several collections pulls those
// collections into one unit), and each unit is the set of session ids across
// the unioned collections. Each unit is sorted and the units are ordered by
// their first member so iteration stays deterministic.
func rollUnits(byCollection map[string][]string) [][]string {
	if len(byCollection) == 0 {
		return nil
	}
	parent := make(map[string]string, len(byCollection))
	var find func(string) string
	find = func(x string) string {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	union := func(a, b string) {
		ra, rb := find(a), find(b)
		if ra != rb {
			if ra < rb {
				parent[rb] = ra
			} else {
				parent[ra] = rb
			}
		}
	}
	sessionCollections := map[string][]string{}
	for cid, members := range byCollection {
		parent[cid] = cid
		for _, sid := range members {
			sessionCollections[sid] = append(sessionCollections[sid], cid)
		}
	}
	for _, cids := range sessionCollections {
		for i := 1; i < len(cids); i++ {
			union(cids[0], cids[i])
		}
	}
	grouped := map[string]map[string]bool{}
	for cid, members := range byCollection {
		root := find(cid)
		set := grouped[root]
		if set == nil {
			set = map[string]bool{}
			grouped[root] = set
		}
		for _, sid := range members {
			set[sid] = true
		}
	}
	units := make([][]string, 0, len(grouped))
	for _, set := range grouped {
		unit := make([]string, 0, len(set))
		for sid := range set {
			unit = append(unit, sid)
		}
		sort.Strings(unit)
		units = append(units, unit)
	}
	sort.Slice(units, func(i, j int) bool {
		return units[i][0] < units[j][0]
	})
	return units
}
