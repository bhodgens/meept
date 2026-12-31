package plan

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// PhaseWorktreeBranchPrefix namespaces every branch the per-phase worktree
// provisioner creates (internal/daemon/phase_worktree.go). It is the marker
// `meept worktree prune` uses to recognise a branch it may clean up on its own
// terms (delete when it carries no work, KEEP when it does) instead of the
// generic "branch -d or stop" path used for branches a human made.
const PhaseWorktreeBranchPrefix = "meept/phase/"

// Length caps for the two slug segments of a phase branch. Task ids are
// `task-<UTC stamp>-<seq>` (~34 chars) and phase ids `phase-<hex>`, so the
// caps only bite on pathological input; when they do, the truncated slug
// carries a digest of the ORIGINAL string so two long ids that agree on a
// prefix never share a branch.
const (
	phaseBranchTaskMaxLen  = 40
	phaseBranchPhaseMaxLen = 40
)

// PhaseWorktreeBranch renders the deterministic branch name for one phase
// worktree:
//
//	meept/phase/<task>/<phase>
//
// Scheme (documented here because a branch name is a user-facing, mergeable
// artifact — see internal/daemon/phase_worktree.go for the provisioning side):
//
//   - <task> is the task id reduced to ref-safe characters: lowercased, every
//     byte outside [a-z0-9] folded to '-', runs collapsed, ends trimmed. The
//     id is kept WHOLE rather than truncated to a short prefix on purpose:
//     every meept task id starts with the literal "task-20", so an 8-char
//     prefix would give every task in a year the same branch name. Ids longer
//     than the cap are cut and suffixed with a digest of the full id, which
//     keeps the name collision-free without a lookup.
//   - <phase> is the phase NAME slug (readable: "implementation") followed by
//     the phase id slug ("phase-1a2b3c…"), the uniqueness discriminator. Two
//     phases of one plan may legitimately share a display name, so the name
//     alone would collide; the id alone would be unreadable.
//
// The result is a single-concern name a user can inspect (`git branch
// --list 'meept/phase/*'`), check out and merge; callers validate it with
// `git check-ref-format` before creating it. Same inputs always yield the same
// name, which is what makes a crashed retry idempotent instead of colliding.
func PhaseWorktreeBranch(taskID, phaseID, phaseName string) string {
	taskSeg := refSlug(taskID, phaseBranchTaskMaxLen, "task-"+shortDigest(taskID))
	// Name and id are joined BEFORE slugging so the length cap bounds the
	// combined segment (a cap per half would still let the pair run long) and
	// the truncation digest covers the whole identity.
	phaseRaw := phaseName
	switch {
	case phaseName != "" && phaseID != "":
		phaseRaw = phaseName + "-" + phaseID
	case phaseID != "":
		phaseRaw = phaseID
	}
	phaseSeg := refSlug(phaseRaw, phaseBranchPhaseMaxLen, "")
	if phaseSeg == "" {
		// Neither the name nor the id reduced to anything usable (both were
		// punctuation only): fall back to a digest over the whole identity so
		// the name stays stable and unique per phase.
		phaseSeg = "phase-" + shortDigest(taskID+"\x00"+phaseID+"\x00"+phaseName)
	}
	return PhaseWorktreeBranchPrefix + taskSeg + "/" + phaseSeg
}

// IsPhaseWorktreeBranch reports whether ref names a branch the phase
// provisioner owns. Legacy rows carry the detached marker instead (see
// DetachedWorktreeRef), which is not a branch at all and answers false.
func IsPhaseWorktreeBranch(ref string) bool {
	return strings.HasPrefix(strings.TrimSpace(ref), PhaseWorktreeBranchPrefix)
}

// refSlug reduces s to a git-ref-safe slug: lowercased, [a-z0-9] kept, every
// other byte folded to a single '-', ends trimmed. An empty result yields
// fallback; a slug longer than maxLen is cut and suffixed with "-<digest>" so
// truncation can never merge two distinct identities into one branch.
func refSlug(s string, maxLen int, fallback string) string {
	var b strings.Builder
	b.Grow(len(s))
	dash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			dash = false
		default:
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		return fallback
	}
	if len(slug) > maxLen {
		slug = strings.Trim(slug[:maxLen], "-") + "-" + shortDigest(s)
	}
	return slug
}

// shortDigest returns the first 4 bytes of the sha256 of s as 8 hex chars:
// short enough to read past, wide enough that two distinct identities in one
// repo will not collide.
func shortDigest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:4])
}
