package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/spf13/cobra"
)

// Worktree prune [C5]: `meept worktree prune [--dry-run] [--apply]
// [--repo PATH]` removes only worktrees passing the FULL predicate:
//
//	merged (HEAD ancestor of main) AND
//	`git status --porcelain` empty AND
//	no live process cwd inside (worktreeLiveFunc seam) AND
//	(config hygiene.prune_merged_worktrees OR projects.cleanup_orphaned_worktrees OR --apply)
//
// The auto posture is OR'd from hygiene.prune_merged_worktrees and the
// legacy projects.cleanup_orphaned_worktrees alias, read through the CLI's
// normal config load (config.LoadDefault, MEEPT_HOME-aware).
//
// Without --apply (and with the config posture false) the run is
// report-only: exit 0, nothing removed, prunable worktrees listed.
// dirty-merged and live-merged are REPORT-ONLY classes forever — never
// pruned under any flag combination.
//
// Cleanup order per prunable worktree is EXACT:
//
//	git worktree remove <path>
//	git worktree prune
//	git branch -d <branch>     (NEVER -D)
//
// A failing `branch -d` means the branch is genuinely unmerged relative to
// its upstream: that is a real question for a human, so the run STOPS and
// reports rather than force-deleting.
//
// PHASE BRANCHES (`meept/phase/...`, created by the per-phase worktree
// provisioner, internal/daemon/phase_worktree.go) get the stricter rule: the
// branch is deleted ONLY when it carries no work — zero commits beyond its
// base (`git rev-list --count <base>..<branch>`, base = merge-base with the
// project's HEAD) or already merged into the project's HEAD
// (`git rev-list --count HEAD..<branch>` == 0). A branch with unmerged commits
// is KEPT and reported as `kept branch <name>: N unmerged commit(s)`; the
// worktree directory is still removed (it was merged+clean+not-live), but no
// commit is ever destroyed and the run does not stop. The creation base is not
// persisted, so merge-base with the project HEAD is the fork point used here:
// it can only UNDER-count a branch's own commits when histories diverged,
// which errs toward keeping the branch.
//
// Classification is REUSED from the audit command (leaf 05): the prunable
// set is exactly the merged-present class. No liveness or ancestor logic is
// duplicated here.

// planBindingClearer drops the plan -> worktree binding recorded for a
// worktree directory that was just removed, reporting whether a binding was
// cleared. The plan id is NOT knowable from a directory name, so the path is
// the key (plan.PlanManager.ClearPlanWorktreeByPath). A seam: the production
// implementation opens <state_dir>/plans.db; tests can inject a fake so they
// never touch a real plan store.
type planBindingClearer func(ctx context.Context, worktreePath string) (bool, error)

// defaultPlanBindingClearer opens the daemon's plan store and clears any plan
// still bound to worktreePath. This is what keeps the GUI from advertising a
// branch for a pruned worktree forever: prune deletes the directory, so the
// binding it described must go with it (and the now-empty row lets a later
// provisioning re-bind).
//
// State-dir resolution: the cobra --state-dir value when the command was
// invoked through the CLI (the daemon is spawned with the same -d, so its
// plans.db lives there), else config.MeeptHome() ($MEEPT_HOME or ~/.meept) —
// the same resolution point cmd/meept uses for --state-dir's default.
//
// A missing plans.db means no plan ever bound a worktree here: that is a
// no-op, and the file is never created (pruning must not mint store state).
// Any error is returned for the caller to report; it never fails the prune
// (the worktree is already gone).
func defaultPlanBindingClearer(ctx context.Context, worktreePath string) (bool, error) {
	root := stateDir
	if root == "" {
		root = config.MeeptHome()
	}
	dbPath := filepath.Join(root, "plans.db")
	if _, statErr := os.Stat(dbPath); statErr != nil {
		return false, nil
	}
	logger := slog.New(slog.DiscardHandler)
	store, err := plan.NewSQLiteStore(dbPath, logger)
	if err != nil {
		return false, fmt.Errorf("open plan store %s: %w", dbPath, err)
	}
	defer store.Close()
	mgr := plan.NewPlanManager(store, nil, config.PlansConfig{}, nil, logger)
	return mgr.ClearPlanWorktreeByPath(ctx, worktreePath)
}

// runWorktreePrune is the prune entry point. args is argv-style (first
// element "prune"). Output prints to stdout; the return value is the
// process exit code.
func runWorktreePrune(args []string, stdout io.Writer, live worktreeLiveFunc) int {
	return runWorktreePruneWith(args, stdout, live, defaultPlanBindingClearer)
}

// runWorktreePruneWith is runWorktreePrune with the plan-binding clearer as
// an explicit dependency (tests inject a fake; production passes
// defaultPlanBindingClearer).
func runWorktreePruneWith(args []string, stdout io.Writer, live worktreeLiveFunc, clear planBindingClearer) int {
	fs := flag.NewFlagSet("worktree prune", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dryRun := fs.Bool("dry-run", false, "report only, never remove anything")
	apply := fs.Bool("apply", false, "remove prunable worktrees (merged+clean+not-live)")
	repoFlag := fs.String("repo", "", "repository to prune (default: current directory)")
	if err := fs.Parse(args[1:]); err != nil {
		fmt.Fprintf(stdout, "worktree prune: %v\n", err)
		return 2
	}

	repo := *repoFlag
	if repo == "" {
		// CLI code in cmd/meept: the Getwd ban applies to internal/ only.
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stdout, "worktree prune: resolve repo: %v\n", err)
			return 2
		}
		repo = wd
	}
	// Git reports real (symlink-resolved) paths; match that shape so the
	// classified paths compare equal to caller-held paths (macOS /var vs
	// /private/var).
	if real, err := filepath.EvalSymlinks(repo); err == nil {
		repo = real
	}

	// Auto posture via the CLI's normal config load: MEEPT_HOME (or
	// ~/.meept) meept.json5, TOML fallback, defaults when absent. A config
	// load failure degrades to the inert posture (report-only), never a
	// crash: pruning is destructive, so ambiguity means do nothing.
	autoPosture := pruneAutoPosture()

	// --dry-run wins over --apply: report-only posture, always.
	doPrune := (*apply && !*dryRun) || (autoPosture && !*dryRun)

	violations := classifyWorktrees(repo, live)

	// Report every classified worktree (same vocabulary as `worktree audit`
	// so the two commands read as one system).
	for _, v := range violations {
		fmt.Fprintf(stdout, "%s: %s\n", v.class, v.path)
	}

	var prunable []string
	for _, v := range violations {
		if v.class == "merged-present" {
			prunable = append(prunable, v.path)
		}
	}
	if len(prunable) == 0 {
		fmt.Fprintf(stdout, "worktree prune: nothing prunable\n")
		return 0
	}

	if !doPrune {
		// Report-only posture: exit 0, nothing removed. Say how to act.
		fmt.Fprintf(stdout,
			"worktree prune: %d prunable (report only; pass --apply or set hygiene.prune_merged_worktrees)\n",
			len(prunable))
		return 0
	}

	cleared := 0
	for _, wt := range prunable {
		// Resolve BEFORE removal: the directory disappears with it, and git
		// reports resolved paths (macOS /var vs /private/var) while the plan
		// binding records the configured root.
		removed := wt
		if real, err := filepath.EvalSymlinks(wt); err == nil {
			removed = real
		}
		if code := pruneOneWorktree(repo, wt, stdout); code != 0 {
			return code
		}
		// M1: the plan -> worktree binding outlives the worktree unless the
		// removal path clears it. A stale binding would keep the GUI
		// advertising a branch for a directory that no longer exists and
		// "first acquisition wins" would block any re-bind.
		if clear == nil {
			continue
		}
		won, err := clear(context.Background(), removed)
		switch {
		case err != nil:
			fmt.Fprintf(stdout, "worktree prune: clear plan binding for %s: %v (binding may be stale)\n", removed, err)
		case won:
			cleared++
			fmt.Fprintf(stdout, "worktree prune: cleared stale plan binding for %s\n", removed)
		}
	}
	fmt.Fprintf(stdout, "worktree prune: removed %d worktree(s)\n", len(prunable))
	if cleared > 0 {
		fmt.Fprintf(stdout, "worktree prune: cleared %d plan binding(s)\n", cleared)
	}
	return 0
}

// pruneOneWorktree runs the EXACT [C5] cleanup sequence on one worktree:
// worktree remove -> worktree prune -> branch -d (never -D). A failing
// `branch -d` on a human-made branch stops the run: a non-merged branch is a
// real question, never force-deleted. A `meept/phase/...` branch instead goes
// through prunePhaseBranch, which deletes only provably-empty branches and
// KEEPS (and reports) one that still holds commits.
func pruneOneWorktree(repo, wt string, stdout io.Writer) int {
	// Capture the branch name BEFORE removal (the directory disappears).
	// A detached HEAD reports the literal "HEAD": nothing to branch-delete.
	branch := strings.TrimSpace(gitOut(wt, "rev-parse", "--abbrev-ref", "HEAD"))
	if branch == "" || branch == "HEAD" {
		branch = ""
	}

	if err := exec.Command("git", "-C", repo, "worktree", "remove", wt).Run(); err != nil {
		fmt.Fprintf(stdout, "worktree prune: git worktree remove %s: %v (STOP; nothing force-deleted)\n", wt, err)
		return 1
	}
	if err := exec.Command("git", "-C", repo, "worktree", "prune").Run(); err != nil {
		fmt.Fprintf(stdout, "worktree prune: git worktree prune: %v\n", err)
		return 1
	}
	if branch == "" {
		// Detached or unreadable HEAD: nothing to branch-delete.
		fmt.Fprintf(stdout, "worktree prune: removed %s (no branch to delete)\n", wt)
		return 0
	}
	if plan.IsPhaseWorktreeBranch(branch) {
		// The provisioner owns this branch: its lifecycle rule (no work =>
		// delete, work => keep) replaces the generic -d-or-stop path.
		return prunePhaseBranch(repo, wt, branch, stdout)
	}
	if err := exec.Command("git", "-C", repo, "branch", "-d", branch).Run(); err != nil {
		fmt.Fprintf(stdout,
			"worktree prune: git branch -d %s failed: %v (STOP: branch may be unmerged; resolve by hand, never -D)\n",
			branch, err)
		return 1
	}
	fmt.Fprintf(stdout, "worktree prune: removed %s (branch %s deleted)\n", wt, branch)
	return 0
}

// prunePhaseBranch finishes a phase-worktree prune: the directory is already
// gone, and the branch is the question. It deletes the branch only when it
// carries no work (zero commits beyond its base, or already merged into the
// project's HEAD) and otherwise KEEPS it, reporting
// `kept branch <name>: N unmerged commit(s)` — removing the worktree must
// never be the step that destroys a commit. Never `-D`, never a stop: a kept
// branch is a reported outcome, not a failure.
func prunePhaseBranch(repo, wt, branch string, stdout io.Writer) int {
	ahead, unmerged, ok := phaseBranchDivergence(repo, branch)
	if !ok {
		fmt.Fprintf(stdout,
			"worktree prune: removed %s (kept branch %s: merge state unreadable, never destroying commits)\n",
			wt, branch)
		return 0
	}
	if ahead > 0 && unmerged > 0 {
		fmt.Fprintf(stdout, "worktree prune: removed %s (kept branch %s: %d unmerged commit(s))\n",
			wt, branch, unmerged)
		return 0
	}
	if err := exec.Command("git", "-C", repo, "branch", "-d", branch).Run(); err != nil {
		// Our own probe said deletable but git refused: keep the branch and
		// say so. An unreadable/odd repo state is not a licence to -D.
		fmt.Fprintf(stdout,
			"worktree prune: removed %s (kept branch %s: git branch -d refused: %v, never -D)\n",
			wt, branch, err)
		return 0
	}
	fmt.Fprintf(stdout, "worktree prune: removed %s (branch %s deleted)\n", wt, branch)
	return 0
}

// phaseBranchDivergence reports how far branch has travelled from the project
// HEAD: ahead = commits since the fork point (merge-base), unmerged = commits
// not reachable from HEAD. ok is false when neither can be read (no common
// history, or git failed) — callers treat that as "cannot prove it is empty"
// and keep the branch.
func phaseBranchDivergence(repo, branch string) (ahead, unmerged int, ok bool) {
	base := strings.TrimSpace(gitOut(repo, "merge-base", "HEAD", branch))
	if base == "" {
		return 0, 0, false
	}
	aheadN, aerr := strconv.Atoi(strings.TrimSpace(gitOut(repo, "rev-list", "--count", base+".."+branch)))
	unmergedN, uerr := strconv.Atoi(strings.TrimSpace(gitOut(repo, "rev-list", "--count", "HEAD.."+branch)))
	if aerr != nil || uerr != nil {
		return 0, 0, false
	}
	return aheadN, unmergedN, true
}

// gitOut runs git in dir and returns stdout ("" on any failure — callers
// treat unreadable values as absent, never fatal).
func gitOut(dir string, gitArgs ...string) string {
	out, err := exec.Command("git", append([]string{"-C", dir}, gitArgs...)...).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// pruneAutoPosture resolves the config-side auto-prune posture through the
// CLI's normal config load (config.LoadDefault, MEEPT_HOME-aware): the OR of
// hygiene.prune_merged_worktrees and the legacy alias
// projects.cleanup_orphaned_worktrees. Any load failure degrades to false
// (report-only): pruning is destructive, ambiguity means do nothing.
//
// LoadDefault's JSON5 path cannot parse a config whose TOP-LEVEL key is
// bare ("hygiene: {…}\n" — quoteBareKeys only quotes keys after '{' or
// ',', and hujson requires a top-level object), and the TOML fallback
// rejects the same bytes. That shape is exactly what machine writers
// (the closeout gate fixtures) emit, so this wrapper retries the load
// once against a sanitized copy in which top-level bare keys are quoted,
// using the exported config.UnmarshalJSON5. The on-disk file is never
// modified; only the in-memory bytes are adjusted before the standard
// unmarshal, so all other config semantics (durations, defaults,
// finalization) still flow through internal/config untouched.
func pruneAutoPosture() bool {
	cfg, err := config.LoadDefault()
	if err != nil {
		if cfg2, err2 := loadDefaultSanitized(); err2 == nil {
			cfg = cfg2
		} else {
			// Report the degrade instead of silently running report-only: a
			// config that neither loader accepts means hygiene.closeout_gate
			// and hygiene.prune_merged_worktrees are being ignored
			// (bughunt0927 B-L3).
			fmt.Fprintf(os.Stderr, "meept: warning: config unreadable (%v; sanitized retry: %v) — hygiene closeout/prune posture degrades to report-only\n", err, err2)
			return false
		}
	}
	if cfg == nil {
		return false
	}
	return cfg.Hygiene.PruneMergedWorktrees ||
		cfg.Projects.CleanupOrphanedWorktrees
}

// loadDefaultSanitized loads <MeeptHome>/meept.json5 (or meept.toml) with
// top-level bare keys quoted so the JSON5 parser accepts machine-emitted
// blocks like `hygiene: { … }`. Reuses config.UnmarshalJSON5 so key
// semantics are identical to the normal loader.
func loadDefaultSanitized() (*config.Config, error) {
	path := filepath.Join(config.MeeptHome(), "meept.json5")
	data, err := os.ReadFile(path)
	if err != nil {
		// Fall back to the TOML name through the normal loader.
		return config.Load(filepath.Join(config.MeeptHome(), "meept.toml"))
	}
	cfg := config.DefaultConfig()
	if err := config.LoadJSON5Bytes([]byte(quoteTopLevelBareKeys(string(data))), cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// quoteTopLevelBareKeys normalizes machine-emitted "bare top-level entry"
// configs (`hygiene: { … }` lines with NO surrounding document braces) into
// a form config.LoadJSON5Bytes accepts: the whole entry sequence is wrapped
// in `{ … }` and each top-level bare key is quoted, producing a real JSON5
// object. The nested blocks are copied verbatim — their bare keys are
// quoted by the loader's own quoteBareKeys pass. A document that already
// starts with '{' is returned unchanged.
//
// One entry per line means the separator may also be a NEWLINE rather than a
// comma (bughunt0927 B-L3: the newline arm used to be an empty "if atKey"
// block, so a config whose top-level entries were scalars, or two blocks on
// separate lines, was neither separated nor fully quoted and the sanitized
// load failed — silently degrading hygiene.closeout_gate and
// hygiene.prune_merged_worktrees to report-only). At a top-level newline the
// function now inserts the missing comma and re-enters key mode, but only when
// the previous significant byte COMPLETES a value and the next significant
// byte STARTS a key, so ':' / '[' / ',' positions, comments, and blank lines
// are untouched.
func quoteTopLevelBareKeys(content string) string {
	trimmed := strings.TrimLeft(content, " 	\r\n")
	if strings.HasPrefix(trimmed, "{") {
		return content // already an object: nothing to do
	}
	var b strings.Builder
	b.Grow(len(content) + 2)
	b.WriteByte('{')
	i := 0
	n := len(content)
	atKey := true        // start of document: first token is a top-level key
	lastSig := byte('{') // last significant byte written (whitespace and comments excluded)
	for i < n {
		c := content[i]
		switch {
		case c == '"':
			start := i
			i++
			for i < n && content[i] != '"' {
				if content[i] == '\\' {
					i++
				}
				if i < n {
					i++
				}
			}
			if i < n {
				i++
			}
			b.WriteString(content[start:i])
			lastSig = '"'
		case c == '/' && i+1 < n && content[i+1] == '/':
			for i < n && content[i] != '\n' {
				b.WriteByte(content[i])
				i++
			}
		case c == '/' && i+1 < n && content[i+1] == '*':
			b.WriteString(content[i : i+2])
			i += 2
			for i < n {
				b.WriteByte(content[i])
				if content[i] == '/' && content[i-1] == '*' {
					i++
					break
				}
				i++
			}
		case c == '{':
			// Top-level block value: copy verbatim (braces balanced).
			depth := 0
			for i < n {
				ch := content[i]
				b.WriteByte(ch)
				switch ch {
				case '"':
					// Quoted string inside the block: copy it verbatim,
					// honoring escapes (issue #318: machine-emitted
					// closeout_gate: "push" must survive sanitization; the
					// old code scanned past the string without writing it,
					// silently dropping the value). The opening quote is
					// already written by the WriteByte(ch) above.
					//
					// bughunt0927 B-L3a: this arm advances i to the byte
					// AFTER the closing quote, so it must not fall through to
					// the shared i++ below — that skipped the following
					// separator, turning a comma-separated nested block into
					// two adjacent entries and failing the load.
					i++
					for i < n {
						b.WriteByte(content[i])
						if content[i] == '\\' {
							i++
							if i < n {
								b.WriteByte(content[i])
								i++
							}
						} else if content[i] == '"' {
							i++
							break
						} else {
							i++
						}
					}
				case '{':
					depth++
					i++
				case '}':
					depth--
					i++
					if depth == 0 {
						goto blockDone
					}
				default:
					i++
				}
			}
		blockDone:
			atKey = true        // a newline after the block starts the next entry
			lastSig = byte('}') // a block value is a completed value
		case c == '\n':
			// Newline-separated top-level entries: when the previous entry
			// left a completed value and the next significant byte starts a
			// key, this newline IS the separator — write the comma the parser
			// needs and re-enter key mode (bughunt0927 B-L3: this arm used to
			// be an empty "if atKey" block, so a scalar-first config was
			// neither quoted nor separated and the sanitized load failed).
			if next, ok := nextSignificant(content, i+1); ok && startsTopLevelKey(next) && completesValue(lastSig) {
				b.WriteByte(',')
				atKey = true
			}
			b.WriteByte(c)
			i++
		case c == ' ' || c == '	' || c == '\r':
			b.WriteByte(c)
			i++
		default:
			if atKey && isIdentByte(c) {
				start := i
				for i < n && isIdentByte(content[i]) {
					i++
				}
				b.WriteByte('"')
				b.WriteString(content[start:i])
				b.WriteByte('"')
				lastSig = '"'
				continue
			}
			b.WriteByte(c)
			lastSig = c
			i++
			if c == ':' {
				atKey = false
			} else if c == ',' {
				atKey = true
			}
		}
	}
	b.WriteByte('}')
	return b.String()
}

// nextSignificant returns the first byte at or after i that is neither
// whitespace nor part of a // or /* */ comment, plus whether one was found.
// Used to decide what a top-level entry boundary is followed by.
func nextSignificant(content string, i int) (byte, bool) {
	n := len(content)
	for i < n {
		switch {
		case content[i] == ' ' || content[i] == '	' || content[i] == '\r' || content[i] == '\n':
			i++
		case content[i] == '/' && i+1 < n && content[i+1] == '/':
			for i < n && content[i] != '\n' {
				i++
			}
		case content[i] == '/' && i+1 < n && content[i+1] == '*':
			i += 2
			for i < n {
				if content[i] == '/' && content[i-1] == '*' {
					i++
					break
				}
				i++
			}
		default:
			return content[i], true
		}
	}
	return 0, false
}

// startsTopLevelKey reports whether c can begin a top-level entry key: a
// quoted string or a bare identifier.
func startsTopLevelKey(c byte) bool {
	return c == '"' || isIdentByte(c)
}

// completesValue reports whether c can END a value (and therefore must be
// followed by a separator before the next key). A key/value separator ':',
// the opening braces, and a comma all return false, so the newline arm never
// inserts a comma mid-value or doubles one up.
func completesValue(c byte) bool {
	return c == '"' || c == '}' || c == ']' || isIdentByte(c) || c == '.'
}

// isIdentByte reports whether c can appear in a JSON5 bare identifier.
func isIdentByte(c byte) bool {
	return c == '_' || c == '$' ||
		(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func newWorktreePruneCmd() *cobra.Command {
	var (
		dryRun bool
		apply  bool
		repo   string
	)

	cmd := &cobra.Command{
		Use:   "prune",
		Short: "remove merged+clean+unoccupied linked worktrees (report-only without --apply)",
		RunE: func(_ *cobra.Command, _ []string) error {
			args := []string{"prune"}
			if dryRun {
				args = append(args, "--dry-run")
			}
			if apply {
				args = append(args, "--apply")
			}
			if repo != "" {
				args = append(args, "--repo", repo)
			}
			if code := runWorktreePrune(args, os.Stdout, defaultWorktreeLive); code != 0 {
				os.Exit(code)
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "report only, never remove anything")
	cmd.Flags().BoolVar(&apply, "apply", false, "remove prunable worktrees (merged+clean+not-live)")
	cmd.Flags().StringVar(&repo, "repo", "", "repository to prune (default: current directory)")

	return cmd
}
