package session

import (
	"fmt"
	"strings"
)

// ValidOrigin reports whether value is an accepted origin filter value at
// the session-listing surfaces (CLI --origin, HTTP ?origin=, RPC
// session.list origin_any). The empty string is valid: it is the documented
// legacy/unstamped bucket (session-origin-views C1).
func ValidOrigin(value string) bool {
	return validOrigins[value]
}

// ValidOriginsList is the human-readable origin value list the accepting
// surfaces quote in their validation errors, in enum order (the legacy empty
// bucket is not nameable on the wire surfaces and is omitted here).
const ValidOriginsList = "tui, cli, gui, voice, employee, agent, mcp, telegram, daemon"

// ValidateOrigins checks an origin allow-list (the wire shape of CLI --origin,
// HTTP ?origin=a,b and RPC session.list origin_any). A nil/empty list is
// valid (= no filter, ALL rows). Unknown values are an ERROR, not a silent
// empty result: the decision semantics for filter inputs are reject-at-the-
// surface, because a typo filtering to zero rows is indistinguishable from
// an empty bucket downstream.
func ValidateOrigins(originAny []string) error {
	for _, o := range originAny {
		if !ValidOrigin(o) {
			return fmt.Errorf("unknown origin %q: valid origins are %s", o, ValidOriginsList)
		}
	}
	return nil
}

// SplitOriginQuery splits a comma-separated origin query value (?origin= on
// the HTTP surfaces) into an allow-list, trimming blank entries. An
// all-blank value yields nil (= absent = ALL rows). Callers still must
// ValidateOrigins the result.
func SplitOriginQuery(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if v := strings.TrimSpace(part); v != "" {
			out = append(out, v)
		}
	}
	return out
}
