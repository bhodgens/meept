package plan

import "strings"

// DetachedWorktreeRefPrefix is the marker prefix carried in
// Plan.WorktreeBranch when the plan's worktree is NOT on a branch. Phase
// worktrees are created on real branches (`meept/phase/<task>/<phase>`, see
// PhaseWorktreeBranch), so this marker is the EDGE case: a legacy row written
// by an older daemon whose provisioner used `git worktree add --detach`, or a
// pre-existing worktree whose HEAD genuinely is detached. It is still recorded
// verbatim when that is the truth — "detached at <sha>" — and the GUI renders
// it as a statement rather than a branch name.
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
