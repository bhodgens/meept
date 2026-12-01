package security

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// ErrOutsideSessionRoot is returned by CheckPathJailed when a path lies
// outside the CALLER'S session jail root. It is a distinct sentinel from the
// generic "outside project root" refusal because the two mean different
// things to a caller: the ordinary refusal says "the rig's static allowlist
// does not admit this path", while this one says "the path is fine for the
// rig but this SESSION is bound to a different worktree" — the #138 defect,
// where a session bound to worktree A wrote into another tree and the tool
// still reported success.
//
// The message names both the jail root and the offending path so the model
// can correct the call instead of retrying it verbatim.
var ErrOutsideSessionRoot = errors.New("outside the session worktree")

// JailedFenceChecker is the capability a fence must expose for the
// per-session path jail (#138 semantics, re-homed onto the session
// FenceStage per issue #157): the plain CheckPath/CheckCommand surface plus
// CheckPathJailed, which applies the jail narrowing. The
// internal/agent/fence_stage.go factory mints *FenceChecker instances that
// satisfy it; the capability probe keeps plain FenceChecker doubles valid.
//
// The #137 follow-on added the variadic extraRoots parameter to
// CheckPathJailed. Go interface methods match signatures exactly, so the
// concrete *FenceChecker keeps this interface satisfied automatically;
// external doubles that declared the strict 3-arg shape stop satisfying it
// (internal/agent's jailedFenceStage is the only consumer and it calls
// through the concrete constructor — see fence_stage.go).
type JailedFenceChecker interface {
	CheckPath(path string, op string) error
	CheckCommand(command string, workDir string) error
	CheckPathJailed(path string, op string, jailRoot string, extraRoots ...string) error
	CheckCommandJailed(command string, workDir string, jailRoot string, extraRoots ...string) error
}

// FenceConfig controls path fencing for a session.
type FenceConfig struct {
	Enabled   bool     // Whether fencing is active
	RootPath  string   // The project worktree path (sandbox root)
	AllowRead []string // System paths allowed for read even outside root
	NoFence   bool     // Per-session override from --nofence
}

// FenceChecker validates paths against fence boundaries.
//
// A single FenceChecker is shared by every tool in the process, so its
// configuration may be updated per-session (SetRootPath / SetNoFence).
// All reads take an RLock and operate on a snapshot of the config;
// writes take the full lock (mutexio rule).
type FenceChecker struct {
	mu     sync.RWMutex
	cfg    FenceConfig
	valid  bool // Whether RootPath is valid
	logger *slog.Logger
}

// NewFenceChecker creates a new fence checker.
func NewFenceChecker(cfg FenceConfig, logger *slog.Logger) *FenceChecker {
	fc := &FenceChecker{cfg: cfg, logger: logger}
	// Validate RootPath on construction
	if cfg.Enabled && !cfg.NoFence {
		if err := validateRootPath(cfg.RootPath); err != nil {
			if logger != nil {
				logger.Warn("FenceChecker misconfigured - fencing disabled", "error", err)
			}
			fc.valid = false
		} else {
			fc.valid = true
		}
	} else {
		fc.valid = true // Not enabled, so no validation needed
	}
	return fc
}

// validateRootPath checks that root is absolute and not a trivial path.
func validateRootPath(root string) error {
	if root == "" {
		return fmt.Errorf("RootPath is empty")
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("cannot resolve RootPath: %w", err)
	}
	if absRoot == "/" || absRoot == "." {
		return fmt.Errorf("RootPath resolves to %q - too permissive", absRoot)
	}
	return nil
}

// SetRootPath updates the sandbox root for this session. It validates the
// candidate root before applying it; on validation failure the previous
// configuration is left untouched and the error is returned.
func (fc *FenceChecker) SetRootPath(root string) error {
	if err := validateRootPath(root); err != nil {
		return fmt.Errorf("fence: SetRootPath rejected %q: %w", root, err)
	}
	fc.mu.Lock()
	defer fc.mu.Unlock()
	fc.cfg.RootPath = root
	fc.recomputeValidLocked()
	return nil
}

// SetNoFence toggles the per-session no-fence override (--nofence).
func (fc *FenceChecker) SetNoFence(enabled bool) {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	fc.cfg.NoFence = enabled
	fc.recomputeValidLocked()
}

// snapshot returns a copy of the current config under RLock.
// AllowRead is shared (read-only by convention); callers must not mutate it.
func (fc *FenceChecker) snapshot() FenceConfig {
	fc.mu.RLock()
	defer fc.mu.RUnlock()
	return fc.cfg
}

// recomputeValidLocked recomputes fc.valid. Caller must hold fc.mu.
func (fc *FenceChecker) recomputeValidLocked() {
	if fc.cfg.Enabled && !fc.cfg.NoFence {
		fc.valid = validateRootPath(fc.cfg.RootPath) == nil
	} else {
		fc.valid = true // Not enforcing, so no validation needed
	}
}

// Valid returns false if the FenceChecker is misconfigured (invalid RootPath).
// When invalid, CheckPath will return an error for all operations.
func (fc *FenceChecker) Valid() bool {
	fc.mu.RLock()
	defer fc.mu.RUnlock()
	return fc.valid
}

// resolveSymlinks resolves symlinks in a path, handling non-existent final
// components (common for write operations). It resolves symlinks by finding
// the longest-existing prefix and resolving from there.
//
// FAIL-HARD behavior: If the filesystem root "/" cannot be resolved, returns
// ("", false). This is defense-in-depth against crafted paths designed to
// exploit resolution errors.
func resolveSymlinks(path string) (string, bool) {
	// Normalize the path first
	path = filepath.Clean(path)

	// Try direct resolution - works for existing paths
	evaled, err := filepath.EvalSymlinks(path)
	if err == nil {
		return evaled, true
	}

	// Path doesn't exist. Find the longest-existing prefix by walking down
	// from root, resolving each component and building the result incrementally.
	parts := splitPath(path)
	resolvedSoFar := "/"

	for i, part := range parts {
		// Build candidate by appending the next component to what we've resolved
		candidate := filepath.Join(resolvedSoFar, part)
		if evaledCandidate, err := filepath.EvalSymlinks(candidate); err == nil {
			resolvedSoFar = evaledCandidate
		} else {
			// This component doesn't exist. Append remaining components as-is.
			remaining := filepath.Join(parts[i:]...)
			if resolvedSoFar == "/" {
				return "/" + remaining, true
			}
			return resolvedSoFar + "/" + remaining, true
		}
	}

	// All components existed (should have been caught by initial EvalSymlinks)
	return resolvedSoFar, true
}

// splitPath splits an absolute path into its components.
// E.g., "/a/b/c" -> ["a", "b", "c"]
func splitPath(path string) []string {
	path = filepath.Clean(path)
	if path == "/" {
		return nil
	}
	if path[0] == '/' {
		path = path[1:]
	}
	return strings.Split(path, "/")
}

// CheckPath validates a path against the fence.
// op is "read", "write", or "exec".
// Returns nil if allowed, error if blocked or misconfigured.
func (fc *FenceChecker) CheckPath(path string, op string) error {
	return fc.checkPath(path, op, "", nil, "")
}

// CheckPathJailed validates a path against the fence AND against the
// caller's per-session jail root (issue #138).
//
// A FenceChecker is one process-wide object whose RootPath is the rig's
// static allowlist: any tree it admits is reachable by ABSOLUTE path, so a
// session bound to worktree A could write into worktree B and the tool still
// reported success (observed in the bench: file_write returned success:true
// into the rig's repo clone, then the task failed its checker with no error
// anywhere). Relative paths were already session-bound by resolvePathSecure;
// this closes the absolute-path half.
//
// jailRoot is the SESSION's working directory, supplied per call by the
// caller. In production that caller is the re-homed session FenceStage
// (internal/agent/fence_stage.go, NewSessionFenceStage — issue #157), which
// freezes the stage's own session root as the jail; the builtin tools'
// per-call path (tools.WorkingDirFromContext) survives only on lanes that
// still wire a per-tool checker (terminal_service's shell tool). It is
// deliberately NOT a field on FenceConfig, because FenceChecker is shared
// by every tool and session:
// storing the jail on the config would reintroduce the cross-session
// mutation race that per-session fence instances were introduced to remove
// (internal/agent/fence_stage.go). The jail is a per-CALL argument, so the
// same checker can serve two sessions with different roots concurrently.
//
// extraRoots (#137 follow-on) is the list of ADDITIONAL WRITABLE jail roots
// — in production exactly one: the session's scratch directory
// (<MEEPT_HOME data root>/scratch/<sanitized session id>). A path inside ANY
// extra root is allowed with the same short-circuit as jailRoot (the roots
// are unioned into the jail, not ranked). Empty/whitespace entries are
// ignored, so a caller with no valid session id passes nothing and gets the
// exact worktree-only posture.
//
// Contract:
//   - jailRoot empty (or all whitespace) and no extra roots -> identical to
//     CheckPath. This is mandatory: unbound sessions and every non-session
//     caller must keep the pre-jail behavior byte for byte.
//   - NoFence / !Enabled -> allowed, jail included (the per-session
//     --nofence override outranks the jail, same as the fence itself).
//   - A path inside jailRoot OR any extra root -> allowed, even when the
//     ordinary fence would refuse it: the jail is the caller's own worktree
//     (plus its scratch lane), and it is the narrower, more specific contract.
//   - A path outside jailRoot AND every extra root -> ErrOutsideSessionRoot,
//     even when the static fence (or AllowRead) would admit it. The jail
//     only NARROWS; the error shape is unchanged.
//
// Symlinks are resolved before the comparison (the shared path resolution
// below), so a link inside the session root pointing outside it is refused.
func (fc *FenceChecker) CheckPathJailed(path string, op string, jailRoot string, extraRoots ...string) error {
	jail := strings.TrimSpace(jailRoot)
	if jail == "" && !hasUsableExtraRoot(extraRoots) {
		return fc.CheckPath(path, op)
	}
	return fc.checkPath(path, op, jail, extraRoots, "")
}

// hasUsableExtraRoot reports whether any candidate scratch root survives
// whitespace trimming (the same "blank == absent" rule as jailRoot).
func hasUsableExtraRoot(extraRoots []string) bool {
	for _, r := range extraRoots {
		if strings.TrimSpace(r) != "" {
			return true
		}
	}
	return false
}

// checkPath is the shared body of CheckPath / CheckPathJailed.
//
// jailRoot is either "" (unjailed, the legacy posture) or the caller's
// session worktree, and extraRoots (#137 follow-on) are the additional
// writable jail roots (the session scratch dir). When any of them is set,
// the union is evaluated AFTER the path has been fully resolved (absolute +
// symlinks) and BEFORE the ordinary root/AllowRead checks, so an in-jail
// path short-circuits to allowed and an out-of-jail path is refused
// regardless of what the rig-wide allowlist says.
//
// resolveBase (bughunt 2026-11-30 H1) anchors RELATIVE paths for the
// filepath.Abs resolution below. The empty default anchors against the
// process cwd - the legacy CheckPath posture, byte-identical. The command
// scan passes the command's workDir so a token resolves against the
// directory the shell will actually run in (cmd.Dir in
// internal/tools/builtin/shell.go), never against where the daemon happens
// to be running.
func (fc *FenceChecker) checkPath(path string, op string, jailRoot string, extraRoots []string, resolveBase string) error {
	cfg := fc.snapshot()
	if cfg.NoFence || !cfg.Enabled {
		return nil
	}

	// If fence is enabled but misconfigured, block all operations
	if !fc.Valid() {
		return fmt.Errorf("fence: misconfigured (invalid RootPath)")
	}

	// Anchor the resolution: an empty resolveBase keeps the legacy
	// process-cwd posture; the command scan passes the command's workDir
	// so relative tokens resolve where the shell will run them (H1).
	// A leading "~" is NOT a relative path in this sense: the shell
	// expands it against $HOME regardless of cmd.Dir, so joining it to
	// the workDir would re-anchor a path the shell never resolves there
	// (cat ~/.ssh/id_rsa must keep refusing against $HOME, the legacy
	// and correct posture).
	if resolveBase != "" && !filepath.IsAbs(path) && !strings.HasPrefix(path, "~") {
		path = filepath.Join(resolveBase, path)
	}

	// filepath.Abs calls filepath.Clean internally; resolveSymlinks cleans
	// again, so an explicit Clean here is redundant (S1-2).
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("fence: cannot resolve path: %w", err)
	}
	abs, ok := resolveSymlinks(abs)
	if !ok {
		return fmt.Errorf("fence: cannot resolve symlinks for %q", path)
	}

	// Per-session jail (issue #138) plus the per-session scratch root
	// (#137 follow-on). The jail roots are the caller's own worktree and
	// its scratch lane, so they win over the rig-wide allowlist in both
	// directions: inside ANY of them is allowed unconditionally, outside
	// all of them is refused unconditionally.
	if jailRoot != "" || len(extraRoots) > 0 {
		jailed := false
		if jailRoot != "" {
			jailed, err = resolvedPathWithin(abs, jailRoot)
			if err != nil {
				return err
			}
		}
		for _, extra := range extraRoots {
			if jailed {
				break
			}
			if strings.TrimSpace(extra) == "" {
				continue
			}
			jailed, err = resolvedPathWithin(abs, extra)
			if err != nil {
				return err
			}
		}
		if jailed {
			return nil
		}
		return fmt.Errorf("fence: %w: %q is %s access outside the session root %q", ErrOutsideSessionRoot, path, op, jailRoot)
	}

	// Check if path is within root
	rootAbs, err := filepath.Abs(cfg.RootPath)
	if err != nil {
		return fmt.Errorf("fence: cannot resolve root path: %w", err)
	}
	root, ok := resolveSymlinks(rootAbs)
	if !ok {
		return fmt.Errorf("fence: cannot resolve symlinks for root %q", cfg.RootPath)
	}
	if pathWithin(abs, root) {
		return nil
	}

	// Check allow-read system paths
	if op == "read" {
		for _, allowed := range cfg.AllowRead {
			allowedAbs, err := filepath.Abs(allowed)
			if err != nil {
				continue
			}
			resolved, ok := resolveSymlinks(allowedAbs)
			if !ok {
				continue
			}
			if pathWithin(abs, resolved) {
				return nil
			}
		}
	}

	return fmt.Errorf("fence: %s access denied for %q (outside project root %q)", op, path, cfg.RootPath)
}

// pathWithin reports whether the already-absolute, already-symlink-resolved
// candidate sits at or under root. Both arguments must be pre-resolved;
// this is a pure lexical containment test (the resolution is the caller's
// job, done once in checkPath).
func pathWithin(abs, root string) bool {
	return strings.HasPrefix(abs, root+string(os.PathSeparator)) || abs == root
}

// resolvedPathWithin resolves a jail/extra root (absolute + symlinks, the
// same fail-hard shape as the candidate resolution in checkPath) and reports
// whether the pre-resolved candidate sits at or under it. The error is the
// resolution failure in the jail's own words — kept distinct from the
// outside-the-session-root denial so a misconfigured root never masquerades
// as a policy refusal.
func resolvedPathWithin(abs, root string) (bool, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return false, fmt.Errorf("fence: cannot resolve session root %q: %w", root, err)
	}
	resolved, ok := resolveSymlinks(rootAbs)
	if !ok {
		return false, fmt.Errorf("fence: cannot resolve symlinks for session root %q", root)
	}
	return pathWithin(abs, resolved), nil
}

// CheckCommand validates a shell command and its working directory.
// It checks both the working directory and any explicit file path arguments
// in the command to prevent access to files outside the fence boundary.
//
// C-03 FIX: Instead of substring-matching a hardcoded list of sensitive paths,
// we tokenize the command and validate each path-like token against CheckPath.
// This catches absolute paths and parent-traversal sequences in any command,
// not just a fixed set of file-access utilities.
func (fc *FenceChecker) CheckCommand(cmd string, workDir string) error {
	return fc.checkCommand(cmd, workDir, "", nil)
}

// checkCommand is the shared body of CheckCommand and CheckCommandJailed.
// jailRoot/extraRoots are forwarded to the per-token path check so the
// session jail applies to command tokens exactly as it does to file paths.
// workDir is ALSO forwarded as the per-token resolveBase (bughunt
// 2026-11-30 H1): every path-like token - read tokens and redirect write
// targets alike - resolves against the directory the shell will run in
// (cmd.Dir in internal/tools/builtin/shell.go), so a traversal judged from
// the process cwd inside the jail can no longer sneak past the scan, and a
// legit `cat ./sub/x` is not refused just because the daemon cwd sits
// outside the session root.
func (fc *FenceChecker) checkCommand(cmd string, workDir string, jailRoot string, extraRoots []string) error {
	cfg := fc.snapshot()
	if cfg.NoFence || !cfg.Enabled {
		return nil
	}

	// First check the working directory (no resolveBase: workDir arriving
	// relative is a legacy shape and keeps the process-cwd posture).
	if err := fc.checkPath(workDir, "exec", jailRoot, extraRoots, ""); err != nil {
		return err
	}

	// SECURITY FIX: Detect shell command substitution patterns that could
	// bypass path validation. These patterns execute nested commands that
	// we cannot validate because they're hidden inside the substitution.
	// Patterns: $(), ``, $(()), >(), <()
	if strings.Contains(cmd, "$(") || strings.Contains(cmd, "=$((") {
		return fmt.Errorf("fence: command substitution $() is not allowed: %q", cmd)
	}
	if strings.Contains(cmd, "`") {
		return fmt.Errorf("fence: backtick command substitution is not allowed: %q", cmd)
	}
	// Process substitution <() and >() can also hide commands
	if strings.Contains(cmd, "<(") || strings.Contains(cmd, ">(") {
		return fmt.Errorf("fence: process substitution <() >() is not allowed: %q", cmd)
	}

	// Tokenize the command and extract path-like arguments for validation.
	// We do not attempt to parse shell metacharacters — we just identify
	// tokens that look like file paths and validate each against the fence.
	tokens := tokenizeCommand(cmd)
	// skipNextRead is set when an operator token consumed the FOLLOWING
	// token as its redirect target (RG-11: the target was judged in the
	// redirect branch; it must not be re-judged as a plain read).
	skipNextRead := false
	for i, tok := range tokens {
		// Check for shell redirection operators — the following token is
		// the redirect target and must be validated as a write path,
		// EXCEPT the character devices (M3): `2>/dev/null` writes nothing
		// retrievable and was over-blocked on every jail.
		if tok == ">" || tok == ">>" || tok == "2>" || tok == "&>" || tok == "1>" {
			if i+1 < len(tokens) {
				target := extractPathFromToken(tokens[i+1])
				if target != "" && !devNullTargets[target] {
					if err := fc.checkPath(target, "write", jailRoot, extraRoots, workDir); err != nil {
						return fmt.Errorf("fence: redirect target outside project root: %q", target)
					}
				}
				// The target token was consumed here (RG-11): a device
				// target must not fall through to the plain READ branch
				// — a bare /dev/null argument is a read of an
				// outside-root path and is judged there, but a REDIRECT
				// target has already been judged as a write (or
				// exempted) in this branch.
				skipNextRead = true
			}
			continue
		}
		// Check for inline redirection (e.g. ">/outside/file", "2>/dev/null")
		if strings.HasPrefix(tok, ">") || strings.HasPrefix(tok, "2>") || strings.HasPrefix(tok, "&>") {
			if remainder := strings.TrimLeft(tok, ">&12"); remainder != "" && remainder != tok {
				target := extractPathFromToken(remainder)
				if target != "" && !devNullTargets[target] {
					if err := fc.checkPath(target, "write", jailRoot, extraRoots, workDir); err != nil {
						return fmt.Errorf("fence: redirect target outside project root: %q", target)
					}
				}
				continue
			}
		}
		// Plain-token READ position. RG-11 (regression review R5): the
		// M3 landing ALSO exempted this branch, making the device list a
		// blanket read pass — a bare `/dev/null` ARGUMENT (e.g.
		// `dd if=/dev/null of=...`-adjacent shapes, `cat /dev/null`) is a
		// READ of a path outside every session root and must be judged
		// like any other path. The commit d881136c6 scope was "redirect
		// targets"; the code now matches it — the exemption applies ONLY
		// in the two redirect-target positions above.
		if skipNextRead {
			// This token is the redirect target consumed by the
			// previous operator token: judged there, not here.
			skipNextRead = false
			continue
		}
		path := extractPathFromToken(tok)
		if path == "" {
			continue
		}
		if err := fc.checkPath(path, "read", jailRoot, extraRoots, workDir); err != nil {
			return fmt.Errorf("fence: command references path outside project root: %q", path)
		}
	}

	return nil
}

// CheckCommandJailed validates a command against BOTH the ordinary fence
// and the caller's session jail. The jail is applied to the command's
// working directory and to every path-like token, so an absolute path in
// AllowRead (for example /etc) cannot be reached by a relative traversal
// such as `cat ../../../../etc/passwd` that escapes the session root.
// Empty jailRoot with no extra roots keeps the plain CheckCommand posture.
func (fc *FenceChecker) CheckCommandJailed(cmd string, workDir string, jailRoot string, extraRoots ...string) error {
	return fc.checkCommand(cmd, workDir, jailRoot, extraRoots)
}

// tokenizeCommand splits a command string into whitespace-delimited tokens,
// stripping surrounding quotes from each token. This is intentionally simple —
// we don't evaluate shell syntax, we just need to identify path-like arguments.
func tokenizeCommand(cmd string) []string {
	var tokens []string
	var current strings.Builder
	inSingle := false
	inDouble := false

	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		switch {
		case c == '\\' && i+1 < len(cmd):
			// Preserve escape pair
			current.WriteByte(c)
			current.WriteByte(cmd[i+1])
			i++
		case c == '\'' && !inDouble:
			inSingle = !inSingle
		case c == '"' && !inSingle:
			inDouble = !inDouble
		case (c == ' ' || c == '\t') && !inSingle && !inDouble:
			if current.Len() > 0 {
				tokens = append(tokens, current.String())
				current.Reset()
			}
		default:
			current.WriteByte(c)
		}
	}
	if current.Len() > 0 {
		tokens = append(tokens, current.String())
	}
	return tokens
}

// devNullTargets are the character devices a REDIRECT can point at
// without touching the filesystem (bughunt 2026-11-27 M3 / audit S-5):
// `2>/dev/null` was denied by every jail because "/dev/null" sits
// outside all session roots. Redirecting INTO a device writes nothing
// an attacker keeps. RG-11 (regression review R5): this exemption is
// redirect-target-scoped ONLY — the plain-token READ branch judges a
// bare /dev/null argument like any other outside-root path.
var devNullTargets = map[string]bool{
	"/dev/null":   true,
	"/dev/stdout": true,
	"/dev/stderr": true,
	"/dev/zero":   true,
	"/dev/tty":    true,
}

// extractPathFromToken checks whether a token carries a file path and
// returns the path if so. Returns "" for non-path tokens (bare flags,
// env vars, command names without path separators).
//
// Issue #179 (M18 consume-side gap): the previous version dropped every
// KEY=VALUE token and every -flag token outright, so a path riding inside
// an env-assignment argument — BASH_ENV=/tmp/evil.sh — or a flag value —
// --out=/etc/shadow — bypassed fence path validation entirely while the
// scheduler's M18 guard source (shellGuardSourceWithEnv) fed the same
// string to the raw substitution checks. Assignment-shaped tokens are now
// split on the FIRST '=' and the value side is classified with the same
// path-like rule as a bare token; bare names, plain flags (no '='), and
// non-path values (FOO=bar, N=5, --color=auto) stay "" — behavior-identical
// to before.
func extractPathFromToken(tok string) string {
	if tok == "" {
		return ""
	}

	// Split off the value side of assignment-shaped tokens: env-style
	// KEY=VALUE and flag=value (--out=/path, -o=/path). Tokens that already
	// start with "/" or "~" keep their whole form (legacy byte-identical:
	// "/k=v" was always returned as-is) and so do bare "=" forms.
	//
	// Bughunt 2026-11-27 S-8/F12: the quote trim was one-sided
	// (TrimLeft), so KEY="'/etc/hosts'" extracted "/etc/hosts'" — a
	// nonexistent path — instead of the quoted value the shell actually
	// sees. Trim BOTH sides, but only when the value OPENS with a quote:
	// a path legitimately containing a trailing quote character
	// (create 'weird"name'.txt) must keep it, and the opening position is
	// what the tokenizer guarantees for shell-quoted values.
	value := tok
	if !strings.HasPrefix(tok, "/") && !strings.HasPrefix(tok, "~") {
		if idx := strings.IndexByte(tok, '='); idx >= 0 {
			value = tok[idx+1:]
			// Strip balanced shell quotes (S-8/F12). Loop so a doubly
			// quoted value (FOO="'/etc/hosts'") fully dequotes; an
			// unbalanced opener (no closer) is left as-is — it is a
			// shell syntax error and never reaches execution.
			for len(value) > 0 && (value[0] == '"' || value[0] == '\'') {
				q := value[0]
				rest := value[1:]
				i := strings.LastIndexByte(rest, q)
				if i < 0 {
					break
				}
				value = rest[:i] + rest[i+1:]
			}
		}
	}
	if value == "" {
		return ""
	}

	// Skip bare flags (-f, --verbose) — no value part to inspect.
	if strings.HasPrefix(value, "-") {
		return ""
	}

	// Single-token command names with no path component are not paths.
	// Path-like: absolute (/...), home (~...), or explicit relative (./...)
	// values — plus parent traversal, judged in PATH POSITION only
	// (bughunt 2026-11-27 M3 / audit S-5): a "." inside a format string
	// (--format=%h..%s), an env value (X=Y..Z), or a bare word (a..b) is
	// not a filesystem path; treating any ".." substring as path-like
	// denied those commands because the relative form Abs'd against the
	// daemon cwd, outside every session fence. A traversal that can
	// actually escape is still caught: the value starts with "../", is
	// exactly "..", or carries "/../" inside (a/../b) — and since
	// CheckPath Abs-anchors relative forms against the command workDir
	// (the session dir under the H2 executor injection), an escaping
	// relative traversal lands outside the fence root and is refused.
	isPathLike := strings.HasPrefix(value, "/") ||
		strings.HasPrefix(value, "~") ||
		strings.HasPrefix(value, "./") ||
		value == ".." ||
		strings.HasPrefix(value, "../") ||
		strings.Contains(value, "/../")

	if !isPathLike {
		return ""
	}

	return value
}

// IsNoFence returns true if fencing is disabled.
func (fc *FenceChecker) IsNoFence() bool {
	return fc.snapshot().NoFence
}
