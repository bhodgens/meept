package mcp

import (
	"slices"
	"strings"
)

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
//   - Matching is EXACT (slices.Contains). There is no pattern syntax, so
//     an entry that no advertised tool equals enforces nothing; such
//     entries are reported at load time by policyIssues so a typo or an
//     intuitive glob cannot leave a security control silently open
//     (bughunt0927 B-M2).
type toolFilter struct {
	allowed []string
	denied  []string
}

// globMetacharacters are the characters a config author might expect to act
// as wildcards in an allow/deny entry. None of them is special to this
// filter: an entry containing one can only ever match a tool whose literal
// name contains it, which tools/list never produces.
const globMetacharacters = "*?[]{}"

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

// policyIssue is one load-time diagnostic about an allow/deny entry that
// cannot be enforcing anything. List is the config key the entry came from
// ("allowed_tools" or "denied_tools"), Entry is the entry verbatim, and
// Glob marks an entry containing pattern metacharacters (the filter has no
// pattern syntax, so it is inert by construction rather than by typo).
type policyIssue struct {
	List  string
	Entry string
	Glob  bool
}

// policyIssues reports every entry in f that matches no tool the server
// advertises, plus every glob-shaped or blank entry (which can never match
// anything). available is the server's advertised tool names; when it is
// empty the exact-match check is skipped because nothing is known yet, but
// glob-shaped and blank entries are still reported.
//
// The returned issues are stable and deduplicated per (list, entry) pair so
// a caller can log one warning each.
func (f toolFilter) policyIssues(available []string) []policyIssue {
	if f.isEmpty() {
		return nil
	}
	var out []policyIssue
	seen := make(map[policyIssue]struct{}, len(f.allowed)+len(f.denied))
	report := func(list, entry string, glob bool) {
		is := policyIssue{List: list, Entry: entry, Glob: glob}
		if _, ok := seen[is]; ok {
			return
		}
		seen[is] = struct{}{}
		out = append(out, is)
	}
	for _, group := range []struct {
		list    string
		entries []string
	}{
		{list: "allowed_tools", entries: f.allowed},
		{list: "denied_tools", entries: f.denied},
	} {
		for _, entry := range group.entries {
			if strings.TrimSpace(entry) == "" {
				report(group.list, entry, false)
				continue
			}
			if strings.ContainsAny(entry, globMetacharacters) {
				report(group.list, entry, true)
				continue
			}
			if len(available) == 0 {
				continue
			}
			if !slices.Contains(available, entry) {
				report(group.list, entry, false)
			}
		}
	}
	return out
}
