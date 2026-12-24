package security

// fence_write_targets_pins_test.go — issue #317 pins. The [C3]
// unbound-session writes-only jail previously ran an ad-hoc strings.Fields
// scan (internal/agent unboundWriteTargets); every confirmed gap is pinned
// here against the authoritative WriteTargetsOutside surface:
//
//   - sed -i / truncate / shred / patch are write utilities
//   - plain sed (no -i) is a stream editor, NOT a write
//   - glued 1>>target (and >|, 2>>, &>>) are caught
//   - 2>/dev/null is exempt (redirect-target-scoped device list)
//   - quoted targets tokenize as ONE path (`> "my file.txt"`)
//   - post-&& reads are NOT jailed as writes (utility reset)
//   - relative targets anchor at workDir, not the process cwd

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// pinsChecker mints a checker whose rig root admits admitRoot (anything
// under it passes the ordinary fence); the jail roots under test are the
// scratch list. workDir carries the command's shell directory.
func pinsChecker(t *testing.T, admitRoot string) *FenceChecker {
	t.Helper()
	fc := NewFenceChecker(FenceConfig{
		Enabled:   true,
		RootPath:  admitRoot,
		AllowRead: []string{"/usr", "/bin", "/sbin", "/etc"},
	}, nil)
	if !fc.Valid() {
		t.Fatalf("pins checker misconfigured (root %q)", admitRoot)
	}
	return fc
}

// TestWriteTargetsOutside_RedirectForms pins the redirect parsing gaps.
func TestWriteTargetsOutside_RedirectForms(t *testing.T) {
	admit := t.TempDir()
	scratch := filepath.Join(t.TempDir(), "scratch", "s317")
	fc := pinsChecker(t, admit)
	outside := filepath.Join(admit, "out.txt")

	cases := []struct {
		name string
		cmd  string
		want []string
	}{
		{"bare >", "echo x > " + outside, []string{outside}},
		{"bare >>", "echo x >> " + outside, []string{outside}},
		{"glued 2>>", "cmd 2>>" + outside, []string{outside}},
		{"glued &>>", "cmd &>>" + outside, []string{outside}},
		{"glued clobber >|", "cmd >|" + outside, []string{outside}},
		{"fd-1 glued 1>", "cmd 1>" + outside, []string{outside}},
		{"fd-1 glued 1>> (#317 gap)", "cmd 1>>" + outside, []string{outside}},
		{"fd-1 spaced 1>>", "cmd 1>> " + outside, []string{outside}},
		{"inside root omitted", "echo x > " + filepath.Join(scratch, "ok.txt"), nil},
		{"devnull exempt (#317 gap)", "ls nowhere 2>/dev/null", nil},
		{"devnull glued exempt", "ls nowhere 2>/dev/null >/dev/null", nil},
		{"quoted target one token (#317 gap)", `echo x > "my file.txt"`, []string{"my file.txt"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := fc.WriteTargetsOutside(tc.cmd, admit, []string{scratch})
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("WriteTargetsOutside(%q) = %q, want %q", tc.cmd, got, tc.want)
			}
		})
	}
}

// TestWriteTargetsOutside_WriteUtilities pins the utility table gaps:
// sed -i / truncate / shred / patch are writes; plain sed is not; the
// utility posture RESETS at &&/;/| so a post-separator read is never
// jailed as a write.
func TestWriteTargetsOutside_WriteUtilities(t *testing.T) {
	admit := t.TempDir()
	scratch := filepath.Join(t.TempDir(), "scratch", "s317")
	fc := pinsChecker(t, admit)
	target := filepath.Join(admit, "important")

	cases := []struct {
		name string
		cmd  string
		want []string
	}{
		{"sed -i (#317 gap)", "sed -i 's/a/b/' " + target, []string{target}},
		{"sed -i.bak", "sed -i.bak 's/a/b/' " + target, []string{target}},
		{"sed --in-place", "sed --in-place 's/a/b/' " + target, []string{target}},
		{"plain sed is a stream editor", "sed 's/a/b/' " + target, nil},
		{"truncate (#317 gap)", "truncate -s 0 " + target, []string{target}},
		{"shred (#317 gap)", "shred -u " + target, []string{target}},
		{"patch (#317 gap)", "patch " + target + " < fix.diff", []string{target}},
		{"tee positional", "tee " + target, []string{target}},
		{"tee writes to /tmp (legit target reported, cat operand NOT)",
			"tee /tmp/x && cat " + target, []string{"/tmp/x"}},
		{"tee with glued separator", "tee /tmp/x; cat " + target, []string{"/tmp/x"}},
		{"tee piped", "tee /tmp/x | cat " + target, []string{"/tmp/x"}},
		{"fd-dup 2>&1 not a target", "cmd 2>&1 && cat " + target, nil},
		{"utility AFTER separator still jails", "cat /etc/hosts && tee " + target, []string{target}},
		{"sed -i after && jails", "cat a && sed -i 's/1/2/' " + target, []string{target}},
		{"inside-root operand omitted", "tee " + filepath.Join(scratch, "ok.txt"), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := fc.WriteTargetsOutside(tc.cmd, admit, []string{scratch})
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("WriteTargetsOutside(%q) = %q, want %q", tc.cmd, got, tc.want)
			}
		})
	}
}

// TestWriteTargetsOutside_WorkDirAnchoring pins the resolveBase gap:
// relative write targets resolve against workDir (the shell's cmd.Dir),
// never against the daemon's process cwd (#317: the agent-side scan used
// resolveBase=""). With workDir inside the scratch root a relative target
// is admitted; the SAME relative token with workDir OUTSIDE every root is
// reported.
func TestWriteTargetsOutside_WorkDirAnchoring(t *testing.T) {
	admit := t.TempDir()
	base := t.TempDir()
	scratch := filepath.Join(base, "scratch", "s317")
	if err := os.MkdirAll(scratch, 0o755); err != nil {
		t.Fatalf("mkdir scratch: %v", err)
	}
	fc := pinsChecker(t, admit)

	// Relative target under a workDir INSIDE the scratch roots: allowed.
	if got := fc.WriteTargetsOutside("echo x > artifact.txt", scratch, []string{scratch}); got != nil {
		t.Errorf("relative write under workDir-inside-root: got %q, want nil (workDir anchoring)", got)
	}
	// The SAME relative token with workDir OUTSIDE every root: reported.
	if got := fc.WriteTargetsOutside("echo x > escape.txt", admit, []string{scratch}); !reflect.DeepEqual(got, []string{"escape.txt"}) {
		t.Errorf("relative write under workDir-outside-roots: got %q, want [escape.txt] (workDir anchoring, not daemon cwd)", got)
	}
}
