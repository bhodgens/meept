package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/bhodgens/meept/internal/config"
	"github.com/spf13/cobra"
)

// Worktree closeout audit [C4]: `meept worktree audit [--json] [--repo PATH]
// [--mode off|warn|push]` classifies every linked (non-primary) worktree into
// exactly one of four mutually exclusive classes:
//
//   - merged-present: worktree HEAD is an ancestor of main, the directory
//     exists, status is clean, and no live process cwd is inside
//   - stale: registered in git but the worktree directory is missing
//   - dirty-merged: merged but `git status --porcelain` is non-empty
//     (REPORT ONLY — never pruned)
//   - live-merged: merged, clean, but a live process cwd is inside
//     (REPORT ONLY — never pruned)
//
// Exit posture resolution [C4, issue #318]: an explicit --mode always wins.
// When --mode is ABSENT, the posture is config-driven: the user config is
// loaded through the CLI's normal MEEPT_HOME-aware posture
// (config.LoadDefault, with the same top-level-bare-key sanitized retry
// `worktree prune` uses for machine-emitted configs) and
// hygiene.closeout_gate supplies the default. This is what keeps the hook
// dumb — it shells out to bare `meept worktree audit` and the posture comes
// from the user's config, never from bash:
//
//	off  -> always 0 (hook disabled posture)
//	warn -> always 0, violations printed
//	push -> 1 when a merged-present or stale worktree exists, else 0
//
// Liveness seam: worktreeLiveFunc is injectable so tests never need a real
// process holding a cwd. The default implementation scans live process cwds
// via `lsof -a -d cwd -F n` (macOS/Linux); it is best-effort — any lsof
// failure means "not live" and never fails the audit.

// worktreeLiveFunc reports whether any live process has its cwd inside the
// given worktree path (the path itself counts).
type worktreeLiveFunc func(path string) bool

// runWorktreeAudit is the audit entry point. args is argv-style (first
// element "audit"). Violations print to stdout; the return value is the
// process exit code under the resolved --mode posture.
func runWorktreeAudit(args []string, stdout io.Writer, live worktreeLiveFunc) int {
	fs := flag.NewFlagSet("worktree audit", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	jsonOut := fs.Bool("json", false, "emit one JSON object per violation on stdout")
	repoFlag := fs.String("repo", "", "repository to audit (default: current directory)")
	// Issue #318: "" means "flag absent" -> resolve the default posture from
	// hygiene.closeout_gate in the user config (configWorktreeAuditMode).
	mode := fs.String("mode", "", "exit posture: off, warn, or push (default: hygiene.closeout_gate from config, else warn)")
	if err := fs.Parse(args[1:]); err != nil {
		fmt.Fprintf(stdout, "worktree audit: %v\n", err)
		return 2
	}
	resolvedMode := *mode
	if resolvedMode == "" {
		resolvedMode = configWorktreeAuditMode(stdout)
	}
	switch resolvedMode {
	case "off", "warn", "push":
	default:
		fmt.Fprintf(stdout, "worktree audit: invalid mode %q (want off, warn, or push)\n", resolvedMode)
		return 2
	}

	repo := *repoFlag
	if repo == "" {
		// CLI code in cmd/meept: the Getwd ban applies to internal/ only.
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stdout, "worktree audit: resolve repo: %v\n", err)
			return 2
		}
		repo = wd
	}
	// Git reports real (symlink-resolved) paths; match that shape so --json
	// paths compare equal to what callers hold (macOS /var vs /private/var).
	if real, err := filepath.EvalSymlinks(repo); err == nil {
		repo = real
	}

	violations := classifyWorktrees(repo, live)

	if *jsonOut {
		enc := json.NewEncoder(stdout)
		for _, v := range violations {
			if err := enc.Encode(map[string]string{"class": v.class, "path": v.path}); err != nil {
				fmt.Fprintf(stdout, "worktree audit: encode: %v\n", err)
				return 2
			}
		}
	} else {
		for _, v := range violations {
			fmt.Fprintf(stdout, "%s: %s\n", v.class, v.path)
		}
	}

	switch resolvedMode {
	case "off", "warn":
		return 0
	default: // push
		for _, v := range violations {
			if v.class == "merged-present" || v.class == "stale" {
				return 1
			}
		}
		return 0
	}
}

// configWorktreeAuditMode resolves the default exit posture from the user
// config's hygiene.closeout_gate through the CLI's normal MEEPT_HOME-aware
// load (config.LoadDefault), with the same sanitized retry for
// machine-emitted top-level-bare-key configs that worktree prune uses
// (loadDefaultSanitized). Any failure or unknown value degrades to "warn"
// (observe-only): the gate blocking a commit must be an explicit user
// choice, never a load accident.
func configWorktreeAuditMode(stdout io.Writer) string {
	gate := "warn"
	cfg, err := config.LoadDefault()
	if err != nil {
		if cfg2, err2 := loadDefaultSanitized(); err2 == nil {
			cfg = cfg2
		}
	}
	if cfg != nil {
		if v := cfg.Hygiene.CloseoutGate; v != "" {
			gate = v
		}
	}
	switch gate {
	case "off", "warn", "push":
	default:
		fmt.Fprintf(stdout, "worktree audit: ignoring invalid hygiene.closeout_gate %q (want off, warn, or push); using warn\n", gate)
		gate = "warn"
	}
	return gate
}

// worktreeViolation is one classified linked worktree.
type worktreeViolation struct {
	class string
	path  string
}

// classifyWorktrees walks `git worktree list --porcelain` blocks (skipping
// the primary worktree, block 1) and assigns each linked worktree exactly one
// class per the [C4] rules.
func classifyWorktrees(repo string, live worktreeLiveFunc) []worktreeViolation {
	out, err := exec.Command("git", "-C", repo, "worktree", "list", "--porcelain").Output()
	if err != nil {
		return nil
	}

	var violations []worktreeViolation
	primaryPath := ""
	path := ""
	emit := func() {
		// The first block is the primary worktree: never a violation.
		if path == "" || path == primaryPath {
			return
		}
		violations = append(violations, classifyOne(repo, path, live)...)
	}
	for _, line := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			emit()
			path = strings.TrimPrefix(line, "worktree ")
			if primaryPath == "" {
				primaryPath = path
			}
		case line == "":
			emit()
			path = ""
		}
	}
	emit()
	return violations
}

// hasOwnCommits reports whether the worktree's branch carries at least one
// commit of its own — i.e. its HEAD is not the repository root commit. A
// branch that never advanced past the root never contributed work, so there
// is nothing integrated and nothing to prune: it is NOT merged, even though
// the loose ancestor check trivially passes (HEAD == main's tip in a fresh
// repo). Any git failure counts as "no own work" to keep the posture
// conservative.
func hasOwnCommits(worktreePath string) bool {
	head, err := exec.Command("git", "-C", worktreePath, "rev-parse", "HEAD").Output()
	if err != nil {
		return false
	}
	roots, err := exec.Command("git", "-C", worktreePath,
		"rev-list", "--max-parents=0", "HEAD").Output()
	if err != nil {
		return false
	}
	headHash := strings.TrimSpace(string(head))
	for _, line := range strings.Split(strings.TrimSpace(string(roots)), "\n") {
		if strings.TrimSpace(line) == headHash {
			return false // HEAD is the root commit: branch made no commits
		}
	}
	return true
}

// classifyOne assigns one linked worktree its single class; only merged
// worktrees are violations per [C4].
func classifyOne(repo, path string, live worktreeLiveFunc) []worktreeViolation {
	if _, err := os.Stat(path); err != nil {
		return []worktreeViolation{{class: "stale", path: path}}
	}

	// Merged = the WORKTREE's HEAD is a STRICT ancestor of main: HEAD is
	// reachable from main AND main has advanced past it (the branch was
	// actually integrated — main contains commits the branch lacks, at
	// minimum the merge itself). The check runs with -C path so HEAD is the
	// worktree's own HEAD, not the main repo's. A worktree sitting exactly
	// at main's tip never went through a merge and never contributed work,
	// so it is NOT merged (gate fixture: "no commits beyond main").
	merged := exec.Command("git", "-C", path, "merge-base", "--is-ancestor", "HEAD", "main").Run() == nil &&
		hasOwnCommits(path)
	if !merged {
		return nil
	}

	if status, err := exec.Command("git", "-C", path, "status", "--porcelain").Output(); err == nil && len(strings.TrimSpace(string(status))) > 0 {
		return []worktreeViolation{{class: "dirty-merged", path: path}}
	}

	if live != nil && live(path) {
		return []worktreeViolation{{class: "live-merged", path: path}}
	}

	return []worktreeViolation{{class: "merged-present", path: path}}
}

// defaultWorktreeLive is the production liveness predicate: scan the cwd of
// every live process via `lsof -a -d cwd -F n`. Best-effort by contract — a
// failed or empty scan means "nothing live".
func defaultWorktreeLive(path string) bool {
	out, err := exec.Command("lsof", "-a", "-d", "cwd", "-F", "n").Output()
	if err != nil {
		return false
	}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "n/") {
			continue
		}
		cwd := strings.TrimPrefix(line, "n")
		if cwd == path || strings.HasPrefix(cwd, path+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func newWorktreeCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "worktree",
		Short: "Audit and prune linked git worktrees",
		Long: `Audit and prune linked (non-primary) git worktrees at closeout.

The audit command classifies each linked worktree into exactly one class:
merged-present, stale, dirty-merged, or live-merged, and applies the
resolved exit posture. An explicit --mode always wins; when --mode is
absent the posture comes from hygiene.closeout_gate in the user config
(default warn). This keeps the closeout hook dumb: it shells out to bare
'meept worktree audit' and the posture is config-driven.

Examples:
  meept worktree audit                     # posture from hygiene.closeout_gate
  meept worktree audit --mode push         # exit 1 on merged-present/stale
  meept worktree audit --json              # one JSON object per violation`,
	}

	cmd.AddCommand(newWorktreeAuditCmd())
	cmd.AddCommand(newWorktreePruneCmd())

	return cmd
}

func newWorktreeAuditCmd() *cobra.Command {
	var (
		jsonOut bool
		repo    string
		mode    string
	)

	cmd := &cobra.Command{
		Use:   "audit",
		Short: "classify linked worktrees (merged-present/stale/dirty-merged/live-merged)",
		RunE: func(_ *cobra.Command, _ []string) error {
			args := []string{"audit"}
			if jsonOut {
				args = append(args, "--json")
			}
			if repo != "" {
				args = append(args, "--repo", repo)
			}
			if mode != "" {
				args = append(args, "--mode", mode)
			}
			if code := runWorktreeAudit(args, os.Stdout, defaultWorktreeLive); code != 0 {
				os.Exit(code)
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit one JSON object per violation on stdout")
	cmd.Flags().StringVar(&repo, "repo", "", "repository to audit (default: current directory)")
	cmd.Flags().StringVar(&mode, "mode", "", "exit posture: off, warn, or push (default: hygiene.closeout_gate from config, else warn)")

	return cmd
}
