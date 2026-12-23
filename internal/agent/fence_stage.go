package agent

// fence_stage.go — per-session fence injection (agent-groups branch-01
// leaf 01, docs/plans/20261030-agent-groups/01-permissions/01-fence-stage.md
// T2/T4). Replaces the shared-FenceChecker RootPath mutation: instead of
// retargeting ONE process-wide checker per turn (a cross-session race —
// session A's root applied to session B's checks), every session-scoped
// loop gets a per-session PermissionChecker clone carrying its OWN fence
// instance bound to the session's working directory.
//
// Bughunt H6/A2-1 fix (2026-11-25): the session fence and the group fence
// are now composed in ONE pass via composeLoopFence + UnionFence. The old
// `if fence != nil { ... } else if group` shape was dead — injectSessionFence
// returns base (non-nil) whenever it has nothing to add, so the group
// branch never ran on the chat/dispatch lanes. Per owner ruling D1 the
// group fs_roots are ADDITIVE: a member may write in the session root AND
// any listed fs_roots; the union enforces exactly that boundary.

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/groups"
	intsecurity "github.com/bhodgens/meept/internal/security"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/pkg/security"
)

// sessionFenceFactory is the seam the daemon wires to construct a FRESH,
// session-owned fence instance. internal/agent cannot import the daemon's
// concrete *intsecurity.FenceChecker construction policy beyond this
// factory shape (the daemon closes over its config: FenceEnabled,
// AllowRead, logger). A nil factory on the handler/dispatcher means
// fencing is disabled daemon-wide and no fence stage is injected.
//
// sessionID (#137 follow-on) is the session's primary id, threaded from
// the lane's resolved session record — NOT captured from a global — so the
// mint can arm the per-session scratch root (see NewSessionFenceStage).
type sessionFenceFactory func(rootPath string, noFence bool, sessionID string) security.FenceStage

// jailedFenceStage applies the #138 per-session path jail at the CENTRAL
// FenceStage seam (issue #157 re-home). The jail lives HERE, on the
// session-rooted stage the daemon mints per loop, because the per-tool
// fenceChecker wiring it originally shipped on was retired (agent-groups
// leaf 01 T3) and the jail never engaged in production: only the shell
// tool still receives a per-tool checker (internal/services/
// terminal_service.go), and the filesystem tools' checkPathJailed gate
// stayed nil for every daemon session.
//
// The jail narrows the fence in both directions (internal/security/
// fence.go CheckPathJailed contract, jail == the session worktree):
//   - a path inside the session root is allowed unconditionally,
//     short-circuiting the fence's own allowlist;
//   - a path outside it is refused even when AllowRead would admit it.
//
// The #137 follow-on added scratchRoot: the session's throwaway directory
// under the MEEPT_HOME data root (<home>/scratch/<sanitized session id>).
// When non-empty it rides to CheckPathJailed as an ADDITIONAL WRITABLE jail
// root — agents running tests get artifacts that never enter the repo or a
// commit; anything outside BOTH roots keeps the existing jail error shape.
//
// Symlink resolution happens inside CheckPathJailed on both sides, so a
// link inside the session root that lands outside it is refused.
//
// CheckCommand is jailed too (bughunt 2026-11-30 H1): it delegates to
// CheckCommandJailed with the stage's jail root and scratch root, and the
// checker resolves every path-like token - reads and redirect write
// targets - against the command's workDir, so a traversal token is judged
// from the directory the shell will actually run in. A token that escapes
// the session root is refused with the jail error shape even when the
// rig-wide fence or AllowRead would admit it.
type jailedFenceStage struct {
	fc          intsecurity.JailedFenceChecker
	jailRoot    string
	scratchRoot string
	// extraRoots (C2, 20261221-worktree-hygiene 02-scratch-policy/04):
	// the full resolved writable-root chain from sessionExtraRoots —
	// session scratch FIRST (scratchRoot carries it too, for the legacy
	// single-root variadic call shape), then hygiene scratch roots, the
	// big scratch root, and the repo scratch. Empty for the legacy
	// postures (nil never changes a shipped call shape).
	extraRoots []string
}

func (s jailedFenceStage) CheckPath(path, op string) error {
	// C3 (20261221-worktree-hygiene 02-scratch-policy/04): the UNBOUND
	// stage (jailRoot empty, extra roots present) jails ONLY writes.
	// CheckPathJailed already treats jailRoot=="" + extras as a FULL jail
	// (both directions), so the stage must gate the op here: a write is
	// jailed against the extra roots; read and exec take the ordinary
	// fence path with NO jail narrowing. Exec is judged with the checker's
	// READ admission (the ordinary fence's read surface incl. AllowRead —
	// executing a binary reads it), because the gate pins exec of an
	// AllowRead-admitted binary as ALLOWED for unbound sessions. Bound
	// sessions (jailRoot non-empty) keep the shipped both-directions jail
	// byte-identically.
	if s.jailRoot == "" && len(s.extraRoots) > 0 && op != "write" {
		return s.fc.CheckPath(path, "read")
	}
	return s.fc.CheckPathJailed(path, op, s.jailRoot, s.jailExtraRoots()...)
}

// jailExtraRoots flattens the stage's jail roots for CheckPathJailed: the
// single session scratch root first (legacy variadic shape, byte-identical
// call form), then the full extra-root chain (C2). A stage carrying no
// extra roots passes none, so the legacy postures are unchanged.
func (s jailedFenceStage) jailExtraRoots() []string {
	if s.scratchRoot == "" && len(s.extraRoots) == 0 {
		return nil
	}
	if s.scratchRoot == "" {
		return s.extraRoots
	}
	if len(s.extraRoots) == 0 {
		return []string{s.scratchRoot}
	}
	// C2 dedupe: the scratch root is always the head of the resolved
	// extra chain, so it never re-enters the list here.
	out := make([]string, 0, len(s.extraRoots)+1)
	out = append(out, s.scratchRoot)
	for _, r := range s.extraRoots {
		if r != s.scratchRoot {
			out = append(out, r)
		}
	}
	return out
}

func (s jailedFenceStage) CheckCommand(command, workDir string) error {
	// C3 write-direction counterpart: the unbound stage keeps the shipped
	// CheckCommandJailed scan — its redirect-target tokens are judged with
	// op=="write" (jailed) while read tokens are judged with op=="read".
	// With jailRoot=="" + extras the READ tokens would hit the full jail
	// refusal inside CheckPathJailed, which is exactly what the C3
	// asymmetry forbids for reads. So on the unbound shape the command is
	// scanned by the checker per-token with the jail applied ONLY where
	// the op is a write; reads/exec stay on the ordinary path. The
	// checker's ordinary CheckCommand has no jail parameter, so the unbound
	// stage delegates the READ posture to it and re-jails only the write
	// tokens via CheckPathJailed per token. In practice: ordinary scan
	// first (read posture + substitution refusals), then write-token jail
	// (see unboundWriteTokens below). Bound sessions keep the single
	// shipped call byte-identically.
	if s.jailRoot == "" && len(s.extraRoots) > 0 {
		if err := s.fc.CheckCommand(command, workDir); err != nil {
			return err
		}
		return s.jailUnboundCommandWrites(command, workDir)
	}
	if s.scratchRoot == "" && len(s.extraRoots) == 0 {
		return s.fc.CheckCommandJailed(command, workDir, s.jailRoot)
	}
	return s.fc.CheckCommandJailed(command, workDir, s.jailRoot, s.jailExtraRoots()...)
}

// jailUnboundCommandWrites re-jails the WRITE-shaped tokens of a shell
// command against the extra roots (C3 unbound posture). The ordinary
// CheckCommand pass above already handled substitution refusals and read
// tokens; this pass applies the writes-only jail to the redirect targets
// and assignment-shaped paths a write lands on. It mirrors the checker's
// own token scan minimally: the jail question is asked only for op=="write"
// tokens, via CheckPathJailed with the extra roots (jailRoot stays empty,
// so the shape stays the unbound one and the refusal carries the jail
// error naming the roots).
func (s jailedFenceStage) jailUnboundCommandWrites(command, workDir string) error {
	// Reuse the concrete checker's jailed scan for the WRITE direction by
	// giving it the extras as its FULL jail root set with a sentinel jail
	// root no path can match: CheckPathJailed refuses every op against the
	// union, so we instead ask the per-token question ourselves through
	// CheckPathJailed with the same extras the stage carries — the stage's
	// own CheckPath write branch is that question. The checker does not
	// expose its tokenizer, so the stage scans with a minimal split on
	// whitespace + the redirect operators the shipped scan handles
	// (">", ">>", "2>", "&>", "1>", inline forms), judging targets with
	// op=="write".
	for _, target := range unboundWriteTargets(command) {
		if err := s.CheckPath(target, "write"); err != nil {
			return fmt.Errorf("fence: redirect target outside project root: %q", target)
		}
	}
	return nil
}

// unboundWriteTargets extracts the WRITE-shaped tokens of a command: the
// redirect targets (the same operator set internal/security's scan
// handles) plus the output arguments of write-class utilities (tee, dd,
// cp/mv INTO — the H1 posture carried to the unbound stage: "tee <path>"
// writes <path> even though the token is not a redirect). Best-effort:
// anything the checker's ordinary pass already refused never reaches
// here.
func unboundWriteTargets(command string) []string {
	tokens := strings.Fields(command)
	var targets []string
	writeUtility := false
	for i, tok := range tokens {
		// Write-class utilities: their trailing non-flag path arguments
		// are write targets (the last one for tee/dd; for cp/mv the
		// DESTINATION is the final argument).
		switch tok {
		case "tee", "dd", "cp", "mv", "install", "rsync":
			writeUtility = true
			continue
		}
		if strings.HasPrefix(tok, "-") {
			continue
		}
		if tok == ">" || tok == ">>" || tok == "2>" || tok == "&>" || tok == "1>" {
			if i+1 < len(tokens) {
				targets = append(targets, strings.TrimLeft(tokens[i+1], "&12"))
			}
			continue
		}
		if strings.HasPrefix(tok, ">") || strings.HasPrefix(tok, "2>") || strings.HasPrefix(tok, "&>") {
			if remainder := strings.TrimLeft(tok, ">&12"); remainder != "" && remainder != tok {
				targets = append(targets, remainder)
			}
			continue
		}
		if writeUtility {
			// The LAST positional path argument of a write-class utility
			// is its destination; simpler posture for the unbound jail:
			// jail EVERY positional argument (tee's stdin file list and
			// dd's of= aside, all of them land on disk).
			targets = append(targets, tok)
		}
	}
	return targets
}

// sessionScratchAllowSet is the rune set allowed in the session-id path
// component of the scratch directory. It mirrors internal/llm's
// spillSessionIDAllowSet exactly (the spill.go precedent is the contract:
// [a-zA-Z0-9-_]). Unlike sanitizeSpillSessionID — which REPLACES odd runes
// so a spill always lands somewhere — the jail REFUSES anything odd: an id
// carrying a slash, a dot-dot sequence, or a rune outside the allow set
// could steer the scratch root outside <home>/scratch, and the security-
// critical property here is the per-session boundary, not universal
// admission. Empty (or whitespace-only) ids are refused the same way: no
// scratch root is armed and the jail stays worktree-only.
const sessionScratchAllowSet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_"

// sessionScratchRoot derives the per-session scratch directory
// <dataRoot>/scratch/<sessionID> from MEEPT_HOME (the same data root the
// spill service uses, internal/llm/spill.go), or "" when no scratch root
// may be armed: empty/whitespace session id, or any id whose rune set
// isn't the spill allow set (slash, dot-dot, and every other odd rune are
// refused outright — see sessionScratchAllowSet).
//
// The resolved root is MEMOIZED per session id (first-valid-wins):
// MEEPT_HOME is a boot-time constant in production, but a mid-session env
// change must never silently RE-HOME the scratch lane under a running
// daemon (config.MeeptHome() re-reads the env on every call). Memoization
// keeps the per-session scratch stable across turn boundaries and pins
// the resolution to the data root in effect when the session first armed
// its scratch. Only sanitized ids are cached; refusals re-evaluate.
func sessionScratchRoot(sessionID string) (root string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return ""
	}
	for _, r := range sid {
		if !strings.ContainsRune(sessionScratchAllowSet, r) {
			return ""
		}
	}
	sessionScratchRootOnce.Do(func() {
		sessionScratchRootCache = map[string]string{}
	})
	sessionScratchRootMu.Lock()
	defer sessionScratchRootMu.Unlock()
	if cached, ok := sessionScratchRootCache[sid]; ok {
		return cached
	}
	root = filepath.Join(meeptScratchDataRoot(), sid)
	sessionScratchRootCache[sid] = root
	return root
}

var (
	sessionScratchRootMu    sync.Mutex
	sessionScratchRootOnce  sync.Once
	sessionScratchRootCache map[string]string
)

// meeptScratchDataRoot resolves the MEEPT_HOME data root (env override,
// else $HOME/.meept — the same resolution as internal/llm's spill root;
// internal/agent imports internal/config, so it calls the single
// resolution point directly) and returns <home>/scratch.
func meeptScratchDataRoot() string {
	return filepath.Join(config.MeeptHome(), "scratch")
}

// sessionIDForFence extracts the session's PRIMARY id for the fence mint
// (nil-safe: no session row => no scratch root). The primary id — not the
// conversation id — is the spill-keyed identity, so the jail's scratch dir
// and the spill tree name the same lane per session.
func sessionIDForFence(sess *session.Session) string {
	if sess == nil {
		return ""
	}
	return sess.ID
}

// hasUsableExtraRoot reports whether any candidate scratch root survives
// whitespace trimming (the same "blank == absent" rule as jailRoot). The
// helper lives in internal/security (not importable direction-wise for the
// pkg seam — it is mirrored here so the agent-side stage can gate its
// unbound mint without dragging pkg/security into internal/security).
func agentHasUsableExtraRoot(extraRoots []string) bool {
	for _, r := range extraRoots {
		if strings.TrimSpace(r) != "" {
			return true
		}
	}
	return false
}

// meeptExpandPath mirrors internal/config's expandPath (~ -> home, with the
// ~/.meept -> MEEPT_HOME redirect). internal/config keeps expandPath
// unexported, so the resolver carries this local copy for the defensive
// tilde branch. A tilde entry in ScratchRoots is not produced by config
// loading (expandConfigPaths already ran), so this is defense-in-depth
// only — semantics must match the config loader's expansion.
func meeptExpandPath(path string) string {
	if !strings.HasPrefix(path, "~") {
		return path
	}
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	// ~/.meept prefix redirects to the MEEPT_HOME override (config-home
	// consistency, same rule as internal/config.expandPath: the plain
	// tilde tail joins MEEPT_HOME exactly like DefaultHomeRel would).
	if override := os.Getenv(config.EnvMeeptHome); override != "" && strings.HasPrefix(path, "~/"+config.DefaultHomeRel) {
		tail := path[len("~/"+config.DefaultHomeRel):]
		if tail == "" {
			return override
		}
		if strings.HasPrefix(tail, "/") {
			return filepath.Join(override, tail[1:])
		}
	}
	if path == "~" {
		return homeDir
	}
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(homeDir, path[2:])
	}
	return path
}

// sessionExtraRoots resolves the [C2] extra writable-root chain for a
// session (20261221-worktree-hygiene 02-scratch-policy/04), in order:
//
//  1. <MEEPT_HOME>/scratch/<sanitized sessionID> — the existing
//     sessionScratchRoot rule; an invalid or empty sessionID arms NO
//     session scratch entry (refusal, not substitution)
//  2. hygiene.ScratchRoots entries, in order
//  3. hygiene.BigScratchRoot when non-empty
//  4. repo scratch: projectScratchOverride when non-empty, else
//     filepath.Join(projectPath, ".scratch"); empty projectPath AND empty
//     override arms NO repo scratch entry
//
// Entries arrive pre-expanded from config (expandConfigPaths), but the
// resolver handles a defensive "~" prefix (expandRootTilde): a tilde entry
// comes back absolute, never "~"-prefixed. The result is deduped against
// everything earlier, order-preserving. nil hygiene still returns the
// session scratch (entry 1). The function never mutates its inputs.
func sessionExtraRoots(hygiene *config.HygieneConfig, sessionID, projectPath, projectScratchOverride string) []string {
	var roots []string
	seen := map[string]bool{}
	add := func(r string) {
		r = strings.TrimSpace(r)
		if r == "" {
			return
		}
		if strings.HasPrefix(r, "~") {
			r = meeptExpandPath(r)
		}
		if r == "" || seen[r] {
			return
		}
		seen[r] = true
		roots = append(roots, r)
	}

	if scratch := sessionScratchRoot(sessionID); scratch != "" {
		add(scratch)
	}
	if hygiene != nil {
		for _, r := range hygiene.ScratchRoots {
			add(r)
		}
		add(hygiene.BigScratchRoot)
	}
	override := strings.TrimSpace(projectScratchOverride)
	switch {
	case override != "":
		add(override)
	case strings.TrimSpace(projectPath) != "":
		add(filepath.Join(projectPath, ".scratch"))
	}
	return roots
}

// NewSessionFenceStage mints the production per-session fence stage: a
// FRESH FenceChecker rooted at the session's working directory, wrapped so
// the stage itself enforces the #138 jail narrowing (issue #157). Every
// session lane (daemon components.go factory closures, this package's
// sessionFenceFactory) must mint through this one function so the jail
// posture cannot drift between call sites.
//
// sessionID (#137 follow-on) arms the per-session scratch allowance: when
// the stage is minted AND the id sanitizes (see sessionScratchRoot), the
// session's scratch dir under the MEEPT_HOME data root joins the jail as a
// second WRITABLE root. An empty or invalid session id arms nothing — the
// jail stays worktree-only, byte-identical to the pre-follow-on posture.
// The scratch dir itself is NOT created here: minting stays pure path
// arithmetic, and creation is lazy — the file tools MkdirAll parents at
// 0o755 when a write actually lands (internal/tools/builtin/
// filesystem.go executeWrite), and the spill precedent creates its dir at
// 0o700 on first spill.
//
// A nil stage (no fence) is returned for an empty rootPath or a
// --nofence session, matching the legacy posture byte-for-byte: unbound
// sessions and explicit no-fence overrides outrank the jail, exactly as
// FenceConfig.NoFence outranks it inside CheckPathJailed.
// NewSessionFenceExtraStage is NewSessionFenceStage with the [C2] extra
// root chain resolved: extraRoots (from sessionExtraRoots) ride the stage
// alongside the single session scratch root, so the jail admits the full
// ruled root set. The posture (which op gets jailed) is decided by the
// stage itself (jailedFenceStage.CheckPath/CheckCommand — C3). Every
// daemon lane that carries hygiene config must mint through THIS shape;
// NewSessionFenceStage stays as the thin zero-extras form the existing
// call sites and tests use.
//
// The stage is returned as a *jailedFenceStage POINTER wrapped in the
// adapter: a struct value would make two minted stages compare EQUAL under
// interface == when their fields match (fence_stage_test.go compares two
// factory mints for distinctness), and a slice field makes the value
// form uncomparable — a runtime panic. Pointers are always distinct.
func NewSessionFenceExtraStage(rootPath string, allowRead []string, noFence bool, sessionID string, extraRoots []string, logger *slog.Logger) security.FenceStage {
	rootPath = strings.TrimSpace(rootPath)
	if rootPath == "" || noFence {
		// nil rootPath still means NO stage for a BOUND posture; the
		// unbound writes-only jail is minted separately (see the daemon
		// wiring) so a session without a working directory but WITH
		// scratch roots keeps its write lane.
		return nil
	}
	fc := intsecurity.NewFenceChecker(intsecurity.FenceConfig{
		Enabled:   true,
		RootPath:  rootPath,
		AllowRead: allowRead,
	}, logger)
	return security.NewFenceStageAdapter(&jailedFenceStage{
		fc:          fc,
		jailRoot:    rootPath,
		scratchRoot: sessionScratchRoot(sessionID),
		extraRoots:  extraRoots,
	})
}

// newUnboundFenceStage mints the [C3] UNBOUND stage: jailRoot empty, the
// extra roots armed. CheckPathJailed treats jailRoot=="" + extras as a
// full jail, but the STAGE (not the checker) decides the posture — for an
// unbound session only op=="write" is jailed against the extra roots;
// read/exec pass through the ordinary fence path. Returns nil when there
// are no extra roots (nothing to jail against → no stage, the legacy
// unbound posture), when fc is nil, or when the checker is nil-guarded
// (an unbound stage without a checker cannot judge anything — the legacy
// unfenced posture wins). Production arm point: ComposeUnboundFence.
func newUnboundFenceStage(fc intsecurity.JailedFenceChecker, extraRoots []string) security.FenceStage {
	if fc == nil || !agentHasUsableExtraRoot(extraRoots) {
		return nil
	}
	return security.NewFenceStageAdapter(&jailedFenceStage{
		fc:         fc,
		jailRoot:   "",
		extraRoots: extraRoots,
	})
}

// ComposeUnboundFence is the exported daemon arm point for the [C3]
// unbound writes-only jail (20261221-worktree-hygiene ruling 4): for a
// session with NO working directory (WorktreePath, ProjectPath, and
// DetectionContext.CWD all empty), the checker carries a stage that
// jails WRITES against the resolved scratch roots while reads and exec
// stay on the ordinary fence path. The factory supplies the underlying
// checker minted at the same root the lane would have used — the
// unbound stage narrows only the write surface. A nil factory, a nil
// checker, --nofence, or an empty root set returns base unchanged
// (byte-identical legacy posture).
func ComposeUnboundFence(base *security.PermissionChecker, factory func() intsecurity.JailedFenceChecker, sessionID string, extraRoots []string) *security.PermissionChecker {
	if base == nil || factory == nil || !agentHasUsableExtraRoot(extraRoots) {
		return base
	}
	stage := newUnboundFenceStage(factory(), extraRoots)
	if stage == nil {
		return base
	}
	return injectSessionFenceStage(base, stage)
}

// injectSessionFenceStage clones base and installs the given session fence
// stage. A nil stage returns base unchanged (byte-identical legacy path).
func injectSessionFenceStage(base *security.PermissionChecker, stage security.FenceStage) *security.PermissionChecker {
	if base == nil || stage == nil {
		return base
	}
	clone := security.NewPermissionChecker(base.ConfigSnapshot())
	clone.SetFence(stage)
	return clone
}

// factoryMint asks the factory for the session fence stage, nil-safe on
// every disabled posture (no factory, --nofence, empty root).
func factoryMint(factory sessionFenceFactory, rootPath string, noFence bool, sessionID string) security.FenceStage {
	if factory == nil || noFence || rootPath == "" {
		return nil
	}
	return factory(rootPath, noFence, sessionID)
}

// composeLoopFence is the single arm point for BOTH fences on a
// session-scoped loop (bughunt H6/A2-1, owner ruling D1). It computes the
// session fence stage (via the factory) and the group fence stage (from
// the loop's GroupResolution() record), composes them with UnionFence,
// and installs the result on a clone of the loop's checker.
//
// Semantics (D1, additive fs_roots): a managed member may act inside the
// session root AND every listed fs_root; anything outside both is denied
// at the path boundary. Without group roots the call is byte-identical to
// injectSessionFence (Managed=false / nil record contribute nothing).
//
// sessionID (#137 follow-on) threads the session's primary id to the mint
// so the per-session scratch root joins the jail; empty/invalid ids arm
// nothing (worktree-only posture).
func composeLoopFence(base *security.PermissionChecker, factory sessionFenceFactory, rootPath string, noFence bool, sessionID string, res *groups.Resolved) *security.PermissionChecker {
	if base == nil {
		return nil
	}
	var sessionStage security.FenceStage
	if !noFence && rootPath != "" {
		sessionStage = factoryMint(factory, rootPath, noFence, sessionID)
	}
	groupStage := groupFenceStageFor(res, rootPath)
	if groupStage == nil {
		// No group fence to arm: exact legacy posture.
		return injectSessionFenceStage(base, sessionStage)
	}
	clone := security.NewPermissionChecker(base.ConfigSnapshot())
	clone.SetFence(UnionFence(sessionStage, groupStage))
	return clone
}

// ComposeSessionFence is the exported daemon-side arm point of
// composeLoopFence (issue #137): the step-job lane (AgentJobProcessor)
// arms the per-task worktree jail on its task-scoped loops here, because
// the session-loop seam (dispatcher/handler) never runs for queued step
// jobs. Same semantics as composeLoopFence: the session jail is the
// resolved step working dir, the group fs_roots stay additive, a nil
// factory or empty root leaves the base checker untouched (byte-
// identical legacy posture). sessionID (#137 follow-on) arms the
// per-session scratch root inside the jail (empty/invalid = none).
func ComposeSessionFence(base *security.PermissionChecker, factory func(rootPath string, noFence bool, sessionID string) security.FenceStage, rootPath string, noFence bool, sessionID string, res *groups.Resolved) *security.PermissionChecker {
	return composeLoopFence(base, factory, rootPath, noFence, sessionID, res)
}

// GroupFenceStage is a FenceStage that checks a path/command against EVERY
// root in its list and denies when NO root accepts it (agent-groups leaf
// 04, F6): the group policy's fs_roots are ADDITIVE fence roots — the
// subject may write inside any of them, nothing outside. It is consulted
// IN ADDITION to the session fence (see UnionFence for the exact
// composition; per owner ruling D1 the path boundary is the union of
// both root sets).
//
// Bughunt A2-6/M12 fix: comparisons resolve symlinks before the prefix
// test (same fail-hard shape as internal/security/fence.go
// resolveSymlinks), so a link inside a root pointing outside it is refused
// instead of admitted lexically.
type GroupFenceStage struct {
	roots []string
	// sessionRoot is the loop's own working directory folded into the
	// ADDITIVE union per D1 (a member never loses its session dir). When
	// a real session fence stage exists it enforces its own root too;
	// this field matters for the no-session-fence postures (fencing off
	// or --nofence), where the group stage is the only boundary and must
	// still admit the session dir.
	sessionRoot string
}

// NewGroupFenceStage builds the additive group fence over the (non-empty)
// root list. Nil/empty input yields nil (no group fence to enforce).
func NewGroupFenceStage(roots []string) *GroupFenceStage {
	cleaned := make([]string, 0, len(roots))
	seen := make(map[string]struct{}, len(roots))
	for _, r := range roots {
		if r == "" {
			continue
		}
		if _, dup := seen[r]; dup {
			continue
		}
		seen[r] = struct{}{}
		cleaned = append(cleaned, r)
	}
	if len(cleaned) == 0 {
		return nil
	}
	return &GroupFenceStage{roots: cleaned}
}

// groupFenceStageFor derives the group stage from a resolution record:
// nil/unmanaged records (or records without fs_roots) contribute nothing;
// ~ expansion is applied to the roots (fs_roots documents "~/..."
// shapes, see internal/groups resolve_test) and the session root joins
// the additive union per D1.
func groupFenceStageFor(res *groups.Resolved, sessionRoot string) security.FenceStage {
	if res == nil || !res.Managed || len(res.FSRoots) == 0 {
		return nil
	}
	expanded := make([]string, 0, len(res.FSRoots))
	for _, r := range res.FSRoots {
		if e := expandRootTilde(r); e != "" {
			expanded = append(expanded, e)
		}
	}
	stage := NewGroupFenceStage(expanded)
	if stage == nil {
		return nil
	}
	stage.sessionRoot = sessionRoot
	return stage
}

// expandRootTilde expands a leading "~/" (and bare "~") in a configured
// root to the current user's home, matching the config tilde posture for
// fs_roots (resolve_test seeds "~/a" shapes). Best-effort: os.UserHomeDir
// errors leave the root verbatim.
func expandRootTilde(root string) string {
	root = strings.TrimSpace(root)
	if root == "" {
		return ""
	}
	if root == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return root
	}
	if strings.HasPrefix(root, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, root[2:])
		}
	}
	return root
}

// allRoots returns the configured roots plus the additive session root
// (deduped).
func (g *GroupFenceStage) allRoots() []string {
	if g.sessionRoot == "" {
		return g.roots
	}
	for _, r := range g.roots {
		if r == g.sessionRoot {
			return g.roots
		}
	}
	return append(g.roots, g.sessionRoot)
}

// isEffectiveWorkDir reports whether dir denotes "the loop's own working
// directory" rather than an explicit path: the executor injects the real
// (absolute) directory before the tool runs, and the central pipeline
// maps an empty shell/job workdir to "." before consulting the fence
// (pkg/security/permissions.go shell_execute/job_start arms). Both forms
// mean the effective cwd, which is inside the boundary by construction
// (bughunt A2-6/M12: the old CheckCommand special-cased "" and "." and
// the roots[0] prefix quirk — the "" / "." posture is kept here
// DELIBERATELY and documented; the roots[0] short-circuit is gone).
func isEffectiveWorkDir(dir string) bool {
	return dir == "" || dir == "."
}

// CheckPath allows the path when it sits inside ANY group root (plus the
// additive session root, D1). Symlinks are resolved on both sides before
// the containment test (A2-6/M12). An empty/"." path denotes the
// effective workdir and is admitted (see isEffectiveWorkDir).
func (g *GroupFenceStage) CheckPath(path, op string) error {
	if isEffectiveWorkDir(path) {
		return nil
	}
	for _, root := range g.allRoots() {
		if pathInRoot(path, root) {
			return nil
		}
	}
	return fmt.Errorf("fence: %s access denied for %q (outside group roots %v)", op, path, g.allRoots())
}

// CheckCommand validates the working directory against the group roots
// (the command surface is owned by the session fence; the group gate's
// fs_roots contract is path-boundary scoped).
//
// workDir == "" or "." is treated as INSIDE: the executor injects the
// loop's real working directory before the tool runs (isEffectiveWorkDir).
// When the command embeds shell substitutions the path checks cannot see
// through ($(), backticks, <() / >()) — the same patterns the session
// FenceChecker refuses outright — the group lane refuses instead of
// admitting the whole command on the strength of its workdir.
func (g *GroupFenceStage) CheckCommand(command, workDir string) error {
	if !isEffectiveWorkDir(workDir) {
		inside := false
		for _, root := range g.allRoots() {
			if pathInRoot(workDir, root) {
				inside = true
				break
			}
		}
		if !inside {
			return fmt.Errorf("fence: command workdir %q denied (outside group roots %v)", workDir, g.allRoots())
		}
	}
	if commandHidesSubstitution(command) {
		return fmt.Errorf("fence: command substitution denied in a group-fenced command (path checks cannot see through it): %q", command)
	}
	return nil
}

// commandHidesSubstitution reports whether a command string carries shell
// substitutions the path checks cannot inspect (same patterns the session
// FenceChecker refuses outright in CheckCommand).
func commandHidesSubstitution(command string) bool {
	return strings.Contains(command, "$(") ||
		strings.Contains(command, "`") ||
		strings.Contains(command, "<(") ||
		strings.Contains(command, ">(")
}

// pathInRoot reports whether path resolves inside root: absolute form,
// symlinks resolved on BOTH sides before the prefix match (A2-6/M12 —
// a link inside the root that escapes it is refused). Fail-hard: a path
// whose symlink resolution cannot be established is NOT inside.
func pathInRoot(path, root string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	abs, ok := fenceResolveSymlinks(abs)
	if !ok {
		return false
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	rootAbs, ok = fenceResolveSymlinks(rootAbs)
	if !ok {
		return false
	}
	return fencePathWithin(abs, rootAbs)
}

// fencePathWithin reports whether the already-absolute, already-resolved
// candidate sits at or under root (pure lexical containment — both
// arguments must be pre-resolved, same contract as
// internal/security.pathWithin).
func fencePathWithin(abs, root string) bool {
	return strings.HasPrefix(abs, root+string(os.PathSeparator)) || abs == root
}

// fenceSplitPath splits an absolute path into its components (mirror of
// internal/security.splitPath — kept local because pkg/security must not
// import internal and the internal helper is unexported; the shared
// helper lives HERE, in internal/agent, per the fix ruling).
func fenceSplitPath(path string) []string {
	path = filepath.Clean(path)
	if path == "/" {
		return nil
	}
	if len(path) > 0 && path[0] == '/' {
		path = path[1:]
	}
	return strings.Split(path, "/")
}

// fenceResolveSymlinks resolves symlinks in an absolute path, handling
// non-existent final components (common for write operations) by walking
// the longest-existing prefix (pattern copy of internal/security/fence.go
// resolveSymlinks, A2-6/M12). FAIL-HARD: returns ("", false) when even
// "/" cannot be resolved.
func fenceResolveSymlinks(path string) (string, bool) {
	path = filepath.Clean(path)
	if evaled, err := filepath.EvalSymlinks(path); err == nil {
		return evaled, true
	}
	parts := fenceSplitPath(path)
	resolvedSoFar := "/"
	for i, part := range parts {
		candidate := filepath.Join(resolvedSoFar, part)
		if evaledCandidate, err := filepath.EvalSymlinks(candidate); err == nil {
			resolvedSoFar = evaledCandidate
		} else {
			remaining := filepath.Join(parts[i:]...)
			if resolvedSoFar == "/" {
				return "/" + remaining, true
			}
			return resolvedSoFar + "/" + remaining, true
		}
	}
	return resolvedSoFar, true
}

// InjectGroupFence is the exported arm point for daemon-side fence arming
// (agent-groups leaf 04 F6): derives a permission checker carrying the
// record's additive fs_roots fence. Returns base unchanged when there is
// nothing to arm (nil base/record, unmanaged, no roots).
func InjectGroupFence(base *security.PermissionChecker, res *groups.Resolved) *security.PermissionChecker {
	return injectGroupFence(base, res)
}

// injectGroupFence clones the checker and installs the group fence stage
// from the resolution record (leaf 04 F6). A record with no FSRoots, an
// unmanaged record, or a nil base returns base unchanged — the session
// fence posture is untouched. On the daemon session lanes the session
// fence and the group fence are composed by composeLoopFence (UnionFence,
// H6/A2-1); this single-stage form stays the step-job lane's posture
// (no session-scoped fence instance exists there).
func injectGroupFence(base *security.PermissionChecker, res *groups.Resolved) *security.PermissionChecker {
	if base == nil {
		return base
	}
	stage := groupFenceStageFor(res, "")
	if stage == nil {
		return base
	}
	clone := security.NewPermissionChecker(base.ConfigSnapshot())
	clone.SetFence(stage)
	return clone
}

// UnionFence composes the session fence stage with the additive group
// fence stage (owner ruling D1, bughunt H6/A2-1):
//
//   - CheckPath — the ADDITIVE boundary: a path passes when EITHER stage
//     admits it (fs_roots widen the writable set with the listed roots;
//     the session root and the session stage's system AllowRead lanes
//     stay admitted; a denial requires BOTH stages to refuse).
//   - CheckCommand — SESSION-STAGE-DECISIVE (owner ruling 4a, aligning
//     with the CheckPath union shape): the command verdict is the session
//     stage's alone. The session FenceChecker's substitution refusal and
//     command token scan therefore stay strict exactly as before, while
//     the group stage no longer double-gates commands the session stage
//     admits (the old first-denial-wins shape let a group-root-external
//     workdir deny a session-admitted command — the same widening the
//     path union already grants). The group fs_roots path bounds still
//     bind via CheckPath: an explicit command workdir outside every
//     group root AND the session root is denied there, because the shell
//     arms consult the path surface with the real dir (H2/M3 executor
//     injection) alongside the command check. The group stage's own
//     CheckCommand keeps governing the GROUP-ONLY lanes (InjectGroupFence
//     step-job posture), where no session stage exists.
//
// Either side may be nil (the other stage's verdict applies verbatim —
// byte-identical to the single-fence postures).
func UnionFence(a, b security.FenceStage) security.FenceStage {
	switch {
	case a == nil && b == nil:
		return nil
	case a == nil:
		return b
	case b == nil:
		return a
	}
	return unionFence{a: a, b: b}
}

type unionFence struct {
	a, b security.FenceStage
}

func (u unionFence) CheckPath(path, op string) error {
	errA := u.a.CheckPath(path, op)
	if errA == nil {
		return nil
	}
	errB := u.b.CheckPath(path, op)
	if errB == nil {
		return nil
	}
	// Both deny: report the session stage's verdict when present (it
	// names the project root the operator configured), else the group's.
	return errA
}

func (u unionFence) CheckCommand(command, workDir string) error {
	// Owner ruling 4a (2026-11-27 regression review, S-6/M5 follow-up):
	// the SESSION stage is decisive on the command surface. The old
	// first-denial-wins shape required BOTH stages to admit, so the group
	// stage's workdir gate could deny a command the session stage admits —
	// a double gate the path boundary already owns. The group fs_roots
	// path bounds still apply in full via CheckPath above (an explicit
	// workdir outside every group root AND the session root is denied
	// there); the group stage's own CheckCommand keeps governing the
	// group-only lanes (InjectGroupFence step-job posture).
	return u.a.CheckCommand(command, workDir)
}
