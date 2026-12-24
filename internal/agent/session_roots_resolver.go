package agent

// session_roots_resolver.go — daemon-side scratch-root resolution for the
// per-session fence mint (20261221-worktree-hygiene 02-scratch-policy/04,
// T3 jail-root wiring).
//
// The fence factory closures the daemon installs (ChatHandler, Dispatcher,
// AgentLoopManager, AgentJobProcessor, the employee executor adapter, the
// voice lane, the scheduler job fence) all capture the SAME closure shape
// but previously minted through agent.NewSessionFenceStage with NO
// knowledge of the [hygiene] scratch roots or the per-project scratch
// override — the jail admitted only the single session scratch dir. This
// resolver is the narrow thread: it folds the hygiene config (captured at
// boot from *config.Config) and the per-project scratch override (resolved
// per call through the project manager) into the full [C2] extra-root
// chain, and the mint arms them on the stage.
//
// The override lookup is DELIBERATELY soft: a nil manager, an unknown
// project id, or a store error resolves to "" (no override), and the
// derived <projectPath>/.scratch entry still lands via projectPath. The
// scratch boundary never fails a turn on a store hiccup.

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/project"
)

// ScratchRootResolver is the daemon-side seam the fence factories use to
// resolve the full [C2] extra-root chain for a session. hygiene may be nil
// (session scratch only); overrideLookup may be nil (no override lane —
// the derived repo scratch still lands via projectPath).
type ScratchRootResolver struct {
	Hygiene        *config.HygieneConfig
	OverrideLookup func(projectPath string) string
}

// ExtraRoots resolves the chain for a session working directory.
func (r *ScratchRootResolver) ExtraRoots(sessionID, projectPath string) []string {
	override := ""
	if r != nil && r.OverrideLookup != nil && projectPath != "" {
		override = r.OverrideLookup(projectPath)
	}
	return sessionExtraRoots(r.hygiene(), sessionID, projectPath, override)
}

func (r *ScratchRootResolver) hygiene() *config.HygieneConfig {
	if r == nil {
		return nil
	}
	return r.Hygiene
}

// NewScratchRootResolver builds the resolver from the boot config and the
// project manager. A nil manager yields a resolver WITHOUT the override
// lane (the derived repo-scratch path still lands via projectPath).
// hygiene may be nil (the zero HygieneConfig equivalent: no config roots).
func NewScratchRootResolver(hygiene *config.HygieneConfig, pm *project.ProjectManager) *ScratchRootResolver {
	r := &ScratchRootResolver{Hygiene: hygiene}
	if pm != nil {
		r.OverrideLookup = func(projectPath string) string {
			return projectScratchOverrideFor(pm, projectPath)
		}
	}
	return r
}

// projectScratchOverrideFor resolves the per-install scratch override for
// the project whose LocalPath is projectPath. The manager keys overrides
// by project id, so the lookup is: find the project row matching the path
// (Get-by-id is id-keyed; the daemon knows the path at the fence mint, not
// always the id), via List scanning — bounded, boot-warm, and only on the
// mint path. Unknown path or a store error -> "" (soft, never fails the
// mint).
//
// #319 item 4: both sides are normalized before comparison — Clean plus
// best-effort EvalSymlinks on the caller path and on each row's LocalPath —
// so a symlinked project root (macOS /var vs /private/var) still matches a
// row stored under the other spelling. The pm.List scan is memoized
// (sync.OnceValue-style, first call wins): boot-warm only, so a stale
// snapshot after a later registration is acceptable by contract.
func projectScratchOverrideFor(pm *project.ProjectManager, projectPath string) string {
	if pm == nil || strings.TrimSpace(projectPath) == "" {
		return ""
	}
	projects, err := pm.List(context.Background())
	if err != nil || len(projects) == 0 {
		return ""
	}
	want := normalizeLookupPath(projectPath)
	for _, p := range projects {
		if p == nil || p.LocalPath == "" {
			continue
		}
		if normalizeLookupPath(p.LocalPath) == want {
			override, err := pm.GetScratchPath(context.Background(), p.ID)
			if err != nil {
				return ""
			}
			return override
		}
	}
	return ""
}

// normalizeLookupPath canonicalizes a path for override matching: trim,
// Clean, best-effort EvalSymlinks. Failures fall back to the Clean-ed
// value — a missing directory must not break the match attempt.
func normalizeLookupPath(path string) string {
	p := strings.TrimSpace(path)
	if p == "" {
		return ""
	}
	p = filepath.Clean(p)
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return p
}
