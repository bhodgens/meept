package agent

// unbound_jail_317_pins_test.go — issue #317 stage-level pins: the
// [C3] unbound writes-only jail's CheckCommand now asks the authoritative
// FenceChecker.WriteTargetsOutside question, so the shapes the ad-hoc
// scan missed/denied wrongly behave correctly through the FULL stage
// surface (ordinary CheckCommand read pass + write-token jail):
//
//   - sed -i writing outside the scratch roots -> REFUSED (was unjailed)
//   - glued 1>>target outside the roots -> REFUSED (was missed)
//   - 2>/dev/null on an unbound turn -> ALLOWED (was refused)
//   - quoted target outside the roots -> REFUSED (bogus halves before)
//   - post-&& read of an outside file -> ALLOWED (was jailed as a write)
//   - relative target anchored at the command workDir, not daemon cwd

import (
	"path/filepath"
	"testing"
)

// s317Stage mints the unbound stage the way production does
// (components_boot_runtime2.go unboundFenceBaseChecker): the checker's
// rig root IS the scratch data root, so an in-scratch command workDir
// passes the ordinary read/exec pass. Returns the stage and the scratch
// root (== the checker root here).
func s317Stage(t *testing.T) (stage interface {
	CheckCommand(command, workDir string) error
}, admitRoot, scratch string) {
	t.Helper()
	admitRoot = t.TempDir()
	scratch = filepath.Join(admitRoot, "scratch", "s317")
	st := newUnboundFenceStage(gateUnboundChecker(t, admitRoot), []string{scratch})
	if st == nil {
		t.Fatalf("newUnboundFenceStage returned nil")
	}
	return st, admitRoot, scratch
}

// TestUnbound317_Refusals pins the writes the pre-#317 scan MISSED: every
// shape here must now be REFUSED through the stage's CheckCommand.
func TestUnbound317_Refusals(t *testing.T) {
	st, admit, _ := s317Stage(t)
	outside := filepath.Join(admit, "important")

	cases := []struct {
		name string
		cmd  string
	}{
		{"sed -i outside", "sed -i 's/a/b/' " + outside},
		{"truncate outside", "truncate -s 0 " + outside},
		{"shred outside", "shred -u " + outside},
		{"patch outside", "patch " + outside + " < fix.diff"},
		{"glued 1>> outside", "cmd 1>>" + outside},
		{"spaced 1>> outside", "cmd 1>> " + outside},
		{"glued clobber >| outside", "cmd >|" + outside},
		{"quoted target outside", `echo x > "` + filepath.Join(admit, "my file.txt") + `"`},
		{"tee after &&", "cat /etc/hosts && tee " + outside},
		{"sed -i relative escaping workDir", "sed -i 's/1/2/' ../../escape.txt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := st.CheckCommand(tc.cmd, admit); err == nil {
				t.Errorf("CheckCommand(%q): want refused (write outside every root), got nil", tc.cmd)
			}
		})
	}
}

// TestUnbound317_Allowed pins the shapes the pre-#317 jail DENIED
// wrongly: the ubiquitous `2>/dev/null` idiom, reads after separators,
// and scratch-root writes must all PASS.
func TestUnbound317_Allowed(t *testing.T) {
	st, admit, scratch := s317Stage(t)

	cases := []struct {
		name string
		cmd  string
	}{
		{"2>/dev/null (#317: was refused every turn)", "ls nowhere 2>/dev/null"},
		{"glued 2>/dev/null with 1>/dev/null", "cmd 2>/dev/null 1>/dev/null"},
		{"fd-dup 2>&1", "cmd 2>&1"},
		{"post-&& read outside (#317: was jailed as write)", "cat " + filepath.Join(admit, "hosts") + " && grep x " + filepath.Join(admit, "hosts")},
		{"post-; read outside", "cat /etc/hosts; cat " + filepath.Join(admit, "hosts")},
		{"post-| read outside", "cat /etc/hosts | cat " + filepath.Join(admit, "hosts")},
		{"plain sed is a stream editor", "sed 's/a/b/' " + filepath.Join(admit, "in.txt")},
		{"write inside scratch root", "echo x > " + filepath.Join(scratch, "ok.txt")},
		{"relative target inside workDir", "echo x > ok.txt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := st.CheckCommand(tc.cmd, scratch); err != nil {
				t.Errorf("CheckCommand(%q) with workDir %q: want allowed, got %v", tc.cmd, scratch, err)
			}
		})
	}
}

// TestUnbound317_WorkDirAnchoring pins the resolveBase gap end-to-end:
// the SAME relative write target is refused with a workDir outside every
// root and allowed with the scratch root as workDir — pre-#317 the stage
// resolved relative targets against the daemon cwd (resolveBase="").
func TestUnbound317_WorkDirAnchoring(t *testing.T) {
	st, admit, scratch := s317Stage(t)

	if err := st.CheckCommand("echo x > escape.txt", admit); err == nil {
		t.Errorf("relative write with outside workDir: want refused, got nil")
	}
	if err := st.CheckCommand("echo x > ok.txt", scratch); err != nil {
		t.Errorf("relative write with scratch workDir: want allowed, got %v", err)
	}
}
