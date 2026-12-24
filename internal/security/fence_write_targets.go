package security

import (
	"path/filepath"
	"strings"
)

// fence_write_targets.go — the [C3] unbound-session writes-only jail's
// authoritative WRITE-token surface (issue #317, 20261221-worktree-hygiene
// post-merge findings 5-7). The agent-side stage previously duplicated the
// scan with strings.Fields and a sticky writeUtility flag; every gap the
// duplicated scan had (sed -i, glued 1>>, 2>/dev/null refusals, quoted
// targets, post-&& reads jailed, workDir-unanchored relative targets) is
// closed here by running the SHIPPED tokenizer + redirect parsing (the
// same code paths CheckCommand's per-token scan uses) and asking, per
// token, exactly one question: does this WRITE land outside the supplied
// root set?
//
// Semantics are the shipped ones, byte-identical to checkCommand's
// redirect handling except that the verdict is per-target LISTED instead
// of error-returned:
//   - tokenizeCommand (quote-aware: `echo x > "my file.txt"` yields ONE
//     token `my file.txt`, not two bogus halves)
//   - glued redirections: the operator sets cover `>`,`>>`,`2>`,`&>`,`1>`
//     AND their glued append/glued-fd forms (`1>>f`, `>|f`, `2>>f`,
//     `&>>f`) via the full redirect-prefix match
//   - devNullTargets stay REDIRECT-TARGET-SCOPED (RG-11): `2>/dev/null`
//     writes nothing a jail cares about, a bare /dev/null argument is
//     still judged as a read elsewhere
//   - write utilities (tee, dd, cp, mv, install, rsync, sed -i, truncate,
//     shred, patch) have their argument run scoped to the utility's OWN
//     argument run, and the flag RESETS at &&, ;, |, || so a post-&&
//     read token is never jailed as a write
//   - relative targets resolve against workDir (the shell's cmd.Dir), never
//     against the daemon's process cwd (fence.go checkPath resolveBase)

// unboundWriteUtilities is the write-class utility set for the unbound
// jail's non-redirect writes: a positional argument of one of these lands
// on disk. sed/truncate/shred/patch are NEW in #317 (they rewrite files in
// place: `sed -i 's/a/b/' /etc/important` is a write to /etc/important).
// For sed/truncate/shred/patch only the file OPERANDS count (the -i flag,
// the script, and -e/-f arguments are not targets); for tee/dd/cp/mv/
// install/rsync every positional argument is treated as landing on disk
// (the shipped over-broad posture, kept: tee's file list and dd of= aside).
var unboundWriteUtilities = map[string]bool{
	"tee":      true,
	"dd":       true,
	"cp":       true,
	"mv":       true,
	"install":  true,
	"rsync":    true,
	"sed":      true,
	"truncate": true,
	"shred":    true,
	"patch":    true,
}

// inPlaceEditUtilities are write utilities whose NON-path arguments
// (scripts, expression flags) must not be jailed: only real file operands
// are targets. sed carries `-i`/-in-place for in-place edits; patch and
// truncate take plain file operands but their script/stdin arguments are
// not paths. For these, an argument is a target only when it is
// path-shaped (extractPathFromToken non-empty) or follows an operand-taking
// flag (-o out for the dd-family posture is NOT applied here — dd keeps
// the over-broad shipped posture).
var inPlaceEditUtilities = map[string]bool{
	"sed":      true,
	"truncate": true,
	"shred":    true,
	"patch":    true,
}

// commandSeparators reset the write-utility state: after &&, ;, ||, or |
// a new command begins and a previous tee/dd/sed -i cannot jail its
// arguments (the #317 sticky-flag gap: `tee /tmp/x && cat /etc/hosts`
// jailed /etc/hosts as a write).
var commandSeparators = map[string]bool{
	"&&": true,
	"||": true,
	";":  true,
	"|":  true,
	"&":  true,
}

// WriteTargetsOutside runs the SHIPPED command tokenizer + redirect parse
// over cmd and returns every WRITE-shaped target that resolves OUTSIDE the
// supplied root set (the [C3] unbound jail's extra roots). workDir is the
// directory the shell will run in (cmd.Dir): relative targets anchor
// there, not against the daemon cwd. The caller (internal/agent's
// jailedFenceStage) refuses exactly the returned targets via
// CheckPathJailed op=="write" — ONE authoritative question instead of a
// duplicated scan.
//
// A target that resolves inside ANY root (or is a redirect into a
// character device — devNullTargets, redirect-target-scoped per RG-11) is
// omitted. Roots that are empty/whitespace are ignored. When NO root is
// usable every target would resolve outside, and the caller in that case
// never mints the stage at all (newUnboundFenceStage refuses an empty root
// set); the function still answers honestly (everything outside "/").
func (fc *FenceChecker) WriteTargetsOutside(cmd string, workDir string, roots []string) []string {
	var targets []string
	tokens := tokenizeCommand(cmd)

	writeUtility := ""    // the utility whose argument run is currently open ("" = none)
	skipNextRead := false // an operator token consumed the FOLLOWING token as its target (RG-11)

	// judgeRedirectTarget classifies a redirect target in EITHER position
	// (spaced after a bare operator, or glued to it). A redirect target
	// is ANY non-flag token the operator consumes: the shell
	// creates/truncates the file whatever its shape (`> "my file.txt"` —
	// a quoted target has no leading / after the tokenizer strips the
	// quotes, yet is a real path; `> f` creates ./f).
	// extractPathFromToken's path-like rule is the READ-position
	// heuristic; the WRITE position is wider by construction.
	judgeRedirectTarget := func(raw string) {
		target := dequoteRedirectTarget(raw)
		if target == "" || strings.HasPrefix(target, "-") || devNullTargets[target] {
			return
		}
		if fc.targetOutsideRoots(target, workDir, roots) {
			targets = append(targets, target)
		}
	}

	for i, tok := range tokens {
		// FD-duplication redirects (`2>&1`, `>&2`) write to a file
		// descriptor, not the filesystem: no target, and the NEXT token
		// is a plain command/argument.
		if isFdDupRedirect(trimTrailingSeparator(tok)) {
			continue
		}

		// Command separators end the current utility's argument run
		// (#317 sticky-flag gap). The tokenizer keeps a separator GLUED
		// to its neighbor (`tee /tmp/x; cat y` yields the token
		// `/tmp/x;`), so the operand is judged under the CURRENT
		// (pre-separator) state first — the write still happens — and
		// the run resets only afterwards.
		if sep := trimTrailingSeparator(tok); sep != tok {
			tok = sep
			if tok == "" {
				writeUtility = ""
				continue
			}
			if writeUtility != "" && !strings.HasPrefix(tok, "-") {
				fc.judgeUtilityOperand(writeUtility, tok, workDir, roots, &targets)
			}
			writeUtility = ""
			continue
		}

		// Bare redirect operators (including the spaced fd-1 append
		// `1>> f` — #317: missed by BOTH pre-fix scans): the NEXT token
		// is the target.
		if isBareRedirectOp(tok) {
			if i+1 < len(tokens) {
				judgeRedirectTarget(tokens[i+1])
				skipNextRead = true
			}
			continue
		}

		// Glued/inline redirections: >/f, >>/f, 2>/f, &>/f, 1>/f, 1>>/f,
		// >|/f, 2>>/f, &>>/f ... (#317: the prefix set lacked 1>, so
		// `1>>target` was missed by BOTH scans; TrimLeft lacked |, so
		// `>|f` extracted `|f`).
		if remainder, ok := redirectTargetRemainder(tok); ok {
			judgeRedirectTarget(remainder)
			continue
		}

		if skipNextRead {
			// Consumed as a redirect target above; never re-judged as a
			// utility argument or a read.
			skipNextRead = false
			continue
		}

		// Utility argument runs.
		if writeUtility != "" && !strings.HasPrefix(tok, "-") {
			fc.judgeUtilityOperand(writeUtility, tok, workDir, roots, &targets)
			continue
		}

		// Utility entry. sed arms its write posture only with an in-place
		// flag (-i / --in-place*, prefix match so -i.bak counts); plain
		// `sed s/a/b/ file` is a STREAM editor writing stdout, not a
		// filesystem write. The others arm unconditionally.
		if unboundWriteUtilities[tok] {
			if tok == "sed" && !sedHasInPlaceFlag(tokens[i+1:]) {
				continue
			}
			writeUtility = tok
			continue
		}
	}

	return targets
}

// judgeUtilityOperand judges tok as a positional operand of the open
// write utility. Over-broad posture for tee/dd/cp/mv/install/rsync: every
// positional argument lands on disk. In-place editors
// (sed/truncate/shred/patch): only path-shaped operands are targets — the
// script body of a sed (-e 's/a/b/') is not a filesystem write.
func (fc *FenceChecker) judgeUtilityOperand(utility, tok, workDir string, roots []string, targets *[]string) {
	if inPlaceEditUtilities[utility] {
		if extractPathFromToken(tok) == "" {
			return
		}
	} else if strings.HasPrefix(tok, "-") {
		return
	}
	if fc.targetOutsideRoots(tok, workDir, roots) {
		*targets = append(*targets, tok)
	}
}

// isFdDupRedirect reports whether tok is an fd-duplication redirect:
// `2>&1`, `>&2`, `1>&2`, `>&1` (optionally separator-suffixed, e.g.
// `2>&1;`). These duplicate a file descriptor — no filesystem target, and
// the following token is a plain command/argument.
func isFdDupRedirect(tok string) bool {
	switch tok {
	case "2>&1", ">&2", "1>&2", ">&1", "1>&1", "2>&2":
		return true
	}
	return false
}

// isBareRedirectOp reports whether tok is a STANDALONE redirection
// operator whose following token is the target: `>`, `>>`, `2>`, `&>`,
// `1>` and the append forms `1>>`/`2>>`/`&>>` and clobber `>|` (the #317
// gap — the spaced fd-1 append was in NO pre-fix prefix set).
func isBareRedirectOp(tok string) bool {
	switch tok {
	case ">", ">>", "2>", "&>", "1>", "1>>", "2>>", "&>>", ">|":
		return true
	}
	return false
}

// trimTrailingSeparator strips a command separator GLUED to the end of a
// token (`/tmp/x;` -> `/tmp/x`, `f&&` -> `f`). The tokenizer does not
// split on shell metacharacters, and a trailing `;`/`&&` on an operand
// would both break the root containment match and dodge the separator
// reset. Returns the token unchanged when it carries no trailing
// separator.
func trimTrailingSeparator(tok string) string {
	for {
		switch {
		case strings.HasSuffix(tok, "&&"):
			tok = strings.TrimSuffix(tok, "&&")
		case strings.HasSuffix(tok, "||"):
			tok = strings.TrimSuffix(tok, "||")
		case strings.HasSuffix(tok, ";"):
			tok = strings.TrimSuffix(tok, ";")
		case strings.HasSuffix(tok, "|"):
			tok = strings.TrimSuffix(tok, "|")
		case strings.HasSuffix(tok, "&"):
			tok = strings.TrimSuffix(tok, "&")
		default:
			return tok
		}
	}
}

// dequoteRedirectTarget strips balanced surrounding shell quotes from a
// redirect target (a quoted target arrives already dequoted by
// tokenizeCommand; this handles the residue shapes like `>"'my file'"`
// where an inner quote layer survives). Best-effort: an unbalanced opener
// is left as-is (a shell syntax error never reaches execution).
func dequoteRedirectTarget(target string) string {
	for len(target) > 0 && (target[0] == '"' || target[0] == '\'') {
		q := target[0]
		rest := target[1:]
		i := strings.LastIndexByte(rest, q)
		if i < 0 {
			break
		}
		target = rest[:i] + rest[i+1:]
	}
	return target
}

// sedHasInPlaceFlag reports whether sed's argument run (up to the first
// command separator, or until the first non-flag operand) carries an
// in-place flag: `-i`, a glued `-iEXT` backup suffix (GNU `-i.bak`), or
// `--in-place[=EXT]`.
func sedHasInPlaceFlag(tokens []string) bool {
	for _, nt := range tokens {
		if commandSeparators[nt] {
			return false
		}
		if nt == "-i" || strings.HasPrefix(nt, "--in-place") {
			return true
		}
		if len(nt) > 2 && strings.HasPrefix(nt, "-i") {
			// -i.bak and friends: the glued backup-extension form.
			return true
		}
		// A bare "-" (stdin operand) or the first non-flag token (the
		// script expression) ends the flag run.
		if nt == "-" || !strings.HasPrefix(nt, "-") {
			return false
		}
	}
	return false
}

// redirectTargetRemainder reports whether tok is a redirection operator
// GLUED to its target (">/tmp/f", "1>>log", "2>/dev/null", "&>out",
// ">|f", "2>>err", "&>>all") and returns the target remainder. The full
// prefix set — including the fd-1 forms (`1>`, `1>>`) the pre-#317 scans
// missed — plus the clobber `>|` form.
func redirectTargetRemainder(tok string) (string, bool) {
	for _, prefix := range []string{"1>>", ">>", "2>>", "&>>", ">|", "1>", ">", "2>", "&>"} {
		if strings.HasPrefix(tok, prefix) && len(tok) > len(prefix) {
			return tok[len(prefix):], true
		}
	}
	return "", false
}

// targetOutsideRoots resolves target (anchored at workDir for relative
// forms, the checkPath resolveBase rule) and reports whether it lies
// OUTSIDE every supplied root. Unresolvable targets are conservative:
// reported as outside (the jail refuses an unresolvable write).
func (fc *FenceChecker) targetOutsideRoots(target, workDir string, roots []string) bool {
	path := target
	if workDir != "" && !filepath.IsAbs(path) && !strings.HasPrefix(path, "~") {
		path = filepath.Join(workDir, path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return true
	}
	abs, ok := resolveSymlinks(abs)
	if !ok {
		return true
	}
	for _, root := range roots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		inside, err := resolvedPathWithin(abs, root)
		if err == nil && inside {
			return false
		}
	}
	return true
}
