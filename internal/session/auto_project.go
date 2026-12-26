// auto_project.go implements the daemon AUTO-PROJECT MINT for unbound
// sessions (project-model proposal, .scratch/project-model-proposal.md §2):
// when sessions.auto_project is "on", a session created with no explicit
// project and no client CWD is bound to a RELEVANT existing project (cheap,
// conservative name/path match) or — when nothing matches — to a freshly
// minted project under the auto root, using the resolver's existing
// CreateOrResolveProject (mkdir + git init + register: reuse, never fork).
//
// Mode "off" (the default) leaves the UNBOUND path byte-identical.
package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// autoProjectModeOn / autoProjectModeOff are the sessions.auto_project enum
// values (validated at the config load boundary).
const (
	autoProjectModeOn  = "on"
	autoProjectModeOff = "off"
)

// autoProjectSlugMax is the cap on the topic-derived slug segment (proposal
// §2.2: under 24 chars). The shortid suffix is appended on top.
const autoProjectSlugMax = 24

// autoProjectSlugMin is the minimum usable slug length: shorter derivations
// fall through to the timestamp fallback (proposal §2.2, min 4 chars).
const autoProjectSlugMin = 4

// autoProjectNonAlnum folds runs of non-alphanumeric characters to hyphens
// while deriving the topic slug.
var autoProjectNonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

// DeriveAutoProjectSlug turns a session's initial topic into a
// filesystem-safe project slug: lowercase, non-alphanumerics folded to
// single hyphens, trimmed, capped at autoProjectSlugMax. A derivation
// shorter than autoProjectSlugMin (e.g. an emoji-only title) falls through
// to the timestamp fallback so the mint never produces an unusable name.
// Deterministic for a given topic — tests pin the exact output.
func DeriveAutoProjectSlug(topic string, now time.Time) string {
	slug := autoProjectNonAlnum.ReplaceAllString(strings.ToLower(topic), "-")
	slug = strings.Trim(slug, "-")
	if len(slug) > autoProjectSlugMax {
		slug = strings.Trim(slug[:autoProjectSlugMax], "-")
	}
	if len(slug) < autoProjectSlugMin {
		// Timestamp fallback: YYYYMMDD-HHMMSS (proposal §2.2).
		return now.Format("20060102-150405")
	}
	return slug
}

// autoProjectShortID returns an 8-char hex string (crypto/rand), the same
// shape as project.generateShortID (manager.go:504 pattern) — duplicated
// here because package session must not import package project. The shortid
// guarantees uniqueness even for identical topics, so no collision probing
// is needed (proposal §2.2).
func autoProjectShortID() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "00000000"
	}
	return hex.EncodeToString(b)
}

// AutoProjectCandidate is the store-facing slice of a registered project the
// relevance match scans. The daemon adapter feeds it from the project
// store's List; package session never imports package project.
type AutoProjectCandidate struct {
	ID        string
	Name      string
	LocalPath string
}

// MatchRelevantProject attempts the cheap, CONSERVATIVE relevance match the
// owner asked for ("assign to a relevant existing project" before minting):
//
//   - PATH PREFIX: the topic contains the candidate's local path as a
//     literal (case-insensitive) substring — e.g. a title naming
//     "/Users/x/git/meept" binds to that project.
//   - EXACT NAME TOKEN: the topic contains the candidate's name delimited
//     by non-word boundaries — "fix the meept login flow" binds to the
//     project named "meept"; "sweet" does NOT match "see".
//
// KNOWN LIMITS (deliberate, keep conservative): this is substring matching
// over names/paths only — no embeddings, no fuzzy matching, no acronym
// awareness. A session about repo "meept" that never says "meept" mints a
// new project; two projects sharing a name match the first listed. Path
// matches win over name matches only by list order, not priority. When in
// doubt it mints (opt-in feature; a wrong bind is worse than an extra dir).
// Returns nil when nothing matches.
func MatchRelevantProject(topic string, candidates []*AutoProjectCandidate) *AutoProjectCandidate {
	if topic == "" || len(candidates) == 0 {
		return nil
	}
	lower := strings.ToLower(topic)
	for _, c := range candidates {
		if c == nil || c.LocalPath == "" {
			continue
		}
		if strings.Contains(lower, strings.ToLower(c.LocalPath)) {
			return c
		}
	}
	for _, c := range candidates {
		if c == nil || c.Name == "" {
			continue
		}
		if autoProjectContainsNameToken(lower, strings.ToLower(c.Name)) {
			return c
		}
	}
	return nil
}

// autoProjectContainsNameToken reports whether name appears in lower as a
// whole token: every boundary character around the occurrence must be a
// non-word character (or string edge). Byte-level (ASCII word chars) —
// slugs and project names are ASCII in practice, and byte scanning keeps
// this cheap and allocation-free.
func autoProjectContainsNameToken(lower, name string) bool {
	if name == "" {
		return false
	}
	isWord := func(b byte) bool {
		return b == '_' || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
	}
	for i := 0; i+len(name) <= len(lower); i++ {
		if lower[i:i+len(name)] != name {
			continue
		}
		before := byte(' ')
		if i > 0 {
			before = lower[i-1]
		}
		after := byte(' ')
		if i+len(name) < len(lower) {
			after = lower[i+len(name)]
		}
		if !isWord(before) && !isWord(after) {
			return true
		}
	}
	return false
}

// ResolveAutoProjectBinding is the on-mode UNBOUND branch: match an existing
// project by relevance, else mint root/<slug>-<shortid> through the
// resolver's CreateOrResolveProject and bind. Resolver may be nil (the
// daemon boots without projects) — returns nil, leaving the session UNBOUND
// exactly like the off mode. All failures degrade to UNBOUND with the
// warning logged: an auto-mint problem must never fail the session create
// (the create path already succeeded).
func (h *Handler) ResolveAutoProjectBinding(ctx context.Context, topic string) *ProjectBinding {
	if h.projects == nil {
		return nil
	}
	if h.autoProjectRoot == "" {
		h.logger.Warn("sessions.auto_project is on but no auto root was wired; session stays UNBOUND")
		return nil
	}

	// Relevance match first (owner ask): bind to an existing project when
	// the topic references its name or path. ListCandidates failure or an
	// empty store silently falls through to minting.
	if h.autoProjectList != nil {
		if candidates, err := h.autoProjectList(ctx); err == nil {
			if match := MatchRelevantProject(topic, candidates); match != nil {
				// Resolve through the SAME CreateOrResolveProject path
				// the CWD binding uses: it returns the registered
				// project (or registers an unregistered-but-known path)
				// and hands back the canonical binding.
				b, err := h.projects.CreateOrResolveProject(ctx, match.LocalPath)
				if err != nil || b == nil {
					h.logger.Warn("auto-project relevance bind failed; falling through to mint",
						"project_id", match.ID,
						"path", match.LocalPath,
						"error", err,
					)
				} else {
					h.logger.Info("session bound to relevant existing project",
						"project_id", b.ID,
						"path", b.Path,
						"source", "auto-project-match",
					)
					return b
				}
			}
		}
	}

	// Mint. The minter seam is optional (CreateOrResolveProject's
	// absolute lane registers existing dirs without provisioning a new
	// one — the mint needs mkdir + git init): resolvers that don't
	// implement AutoProjectMinter leave the session UNBOUND with a warn.
	minter, ok := h.projects.(AutoProjectMinter)
	if !ok {
		h.logger.Warn("sessions.auto_project is on but the resolver cannot mint projects; session stays UNBOUND")
		return nil
	}
	slug := DeriveAutoProjectSlug(topic, time.Now())
	dir := filepath.Join(h.autoProjectRoot, fmt.Sprintf("%s-%s", slug, autoProjectShortID()))
	b, err := minter.MintProject(ctx, dir)
	if err != nil || b == nil {
		h.logger.Warn("auto-project mint failed; session stays UNBOUND",
			"dir", dir,
			"error", err,
		)
		return nil
	}
	h.logger.Info("auto-minted project for unbound session",
		"project_id", b.ID,
		"path", b.Path,
		"source", "auto-minted",
	)
	return b
}
