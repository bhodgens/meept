package mcp

import "slices"

// toolFilter implements per-server tool allow/deny policy (F2 enforcement,
// plan 20261224-n8n-promotion security review).
//
// Semantics (decision, documented here and in ServerConfig):
//   - Entries in allowed_tools/denied_tools are SHORT tool names, exactly
//     as the server reports them in tools/list (e.g. "publish_workflow").
//     Namespacing is separate: the globally-visible name is
//     "<server>.<short>", and the filter is evaluated against the short
//     part after splitting off the server prefix.
//   - allowed_tools empty/absent = every tool is allowed (default; zero
//     behavior change for existing configs that omit the fields).
//   - denied_tools is always subtracted.
//   - deny wins over allow: a name in both lists is filtered.
type toolFilter struct {
	allowed []string
	denied  []string
}

// isEmpty reports whether the filter imposes no policy (all tools pass).
func (f toolFilter) isEmpty() bool {
	return len(f.allowed) == 0 && len(f.denied) == 0
}

// allows reports whether a SHORT tool name passes the policy.
func (f toolFilter) allows(shortName string) bool {
	// Fast path: no policy on this server (the common case for every
	// catalog entry without allowed_tools/denied_tools).
	if f.isEmpty() {
		return true
	}
	if len(f.denied) > 0 && slices.Contains(f.denied, shortName) {
		return false
	}
	if len(f.allowed) > 0 {
		return slices.Contains(f.allowed, shortName)
	}
	return true
}
