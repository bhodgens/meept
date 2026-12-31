package plan

import "strings"

// DetachedWorktreeRefPrefix is the marker prefix carried in
// Plan.WorktreeBranch when the plan's worktree is NOT on a branch. Phase
// worktrees are created with `git worktree add --detach`, so "the branch the
// plan is on" is usually no branch at all; recording the project's HEAD
// branch name (the old behavior) made the GUI tag a branch the plan never
// checked out. The binding now records what is true: "detached at <sha>".
const DetachedWorktreeRefPrefix = "detached at "

// DetachedWorktreeRef renders the honest no-branch binding for a plan whose
// worktree is detached at commit sha. An empty sha yields "" (nothing to
// record rather than a bare marker).
func DetachedWorktreeRef(sha string) string {
	sha = strings.TrimSpace(sha)
	if sha == "" {
		return ""
	}
	return DetachedWorktreeRefPrefix + sha
}

// IsDetachedWorktreeRef reports whether ref is the detached-HEAD marker
// rather than a branch name.
func IsDetachedWorktreeRef(ref string) bool {
	return strings.HasPrefix(strings.TrimSpace(ref), DetachedWorktreeRefPrefix)
}

// DetachedWorktreeRefSHA returns the commit sha a detached marker carries, or
// "" when ref is a branch name or blank.
func DetachedWorktreeRefSHA(ref string) string {
	ref = strings.TrimSpace(ref)
	if !strings.HasPrefix(ref, DetachedWorktreeRefPrefix) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(ref, DetachedWorktreeRefPrefix))
}
