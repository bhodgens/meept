package plan

import (
	"os/exec"
	"strings"
	"testing"
)

// checkRefFormat validates name the way git itself will: a branch name must
// satisfy `git check-ref-format refs/heads/<name>`.
func checkRefFormat(t *testing.T, name string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	out, err := exec.Command("git", "check-ref-format", "refs/heads/"+name).CombinedOutput()
	if err != nil {
		t.Fatalf("git check-ref-format rejects %q: %v: %s", name, err, out)
	}
}

func TestPhaseWorktreeBranch_Scheme(t *testing.T) {
	got := PhaseWorktreeBranch("task-20261231120000.000000000-0001", "phase-9f2c1a", "Implementation")
	want := "meept/phase/task-20261231120000-000000000-0001/implementation-phase-9f2c1a"
	if got != want {
		t.Fatalf("PhaseWorktreeBranch = %q; want %q", got, want)
	}
	checkRefFormat(t, got)

	// Deterministic: the same phase identity always names the same branch, so
	// a crashed retry re-uses it instead of minting a second one.
	if again := PhaseWorktreeBranch("task-20261231120000.000000000-0001", "phase-9f2c1a", "Implementation"); again != got {
		t.Fatalf("scheme is not deterministic: %q then %q", got, again)
	}

	// The task segment is the WHOLE id, not a short prefix: every meept task
	// id starts "task-20", so an 8-char prefix would collide across tasks.
	if !strings.Contains(got, "task-20261231120000-000000000-0001") {
		t.Fatalf("branch %q does not carry the full task id (prefix truncation would collide)", got)
	}
	if a, b := PhaseWorktreeBranch("task-20261231120000.000000000-0001", "p", "x"),
		PhaseWorktreeBranch("task-20261231120000.000000001-0002", "p", "x"); a == b {
		t.Fatalf("two distinct task ids share the branch %q", a)
	}

	// Same display name, different phase ids: distinct branches (names are
	// not unique within a plan).
	if a, b := PhaseWorktreeBranch("t", "phase-aaa", "Build"), PhaseWorktreeBranch("t", "phase-bbb", "Build"); a == b {
		t.Fatalf("two same-named phases share the branch %q", a)
	}

	if !IsPhaseWorktreeBranch(got) {
		t.Fatalf("IsPhaseWorktreeBranch(%q) = false", got)
	}
	if IsPhaseWorktreeBranch("feat/live") || IsPhaseWorktreeBranch(DetachedWorktreeRef("a1b2c3")) || IsPhaseWorktreeBranch("") {
		t.Fatal("IsPhaseWorktreeBranch claims a ref the provisioner does not own")
	}
}

// TestPhaseWorktreeBranch_RefSafeInputs pins that hostile identities produce
// branch names git accepts: no spaces, no '..', no '~^:?*[', no leading or
// trailing '.', no '@{', no '.lock' component, nothing outside [a-z0-9-/].
func TestPhaseWorktreeBranch_RefSafeInputs(t *testing.T) {
	hostile := []struct{ task, phaseID, phaseName string }{
		{"Task 1", "phase 1", "Build & Test"},
		{"../escape", "../../etc/passwd", "a/b"},
		{"task..double", "p@{1}", "refs/heads/x"},
		{"task~1^2:3?4*5[6]", "p\\7", "phase name with\ttab"},
		{"UPPER Case", "PHASE-1", "Implementation Phase"},
		{"-leading-dash", "-p-", "-name-"},
		{"trailing.lock", "p.lock", "x.lock"},
		{"", "", ""},
		{strings.Repeat("a", 200), strings.Repeat("p", 200), strings.Repeat("name ", 60)},
		{"task-1", "", ""},
	}
	for _, c := range hostile {
		name := PhaseWorktreeBranch(c.task, c.phaseID, c.phaseName)
		checkRefFormat(t, name)
		if strings.ToLower(name) != name {
			t.Errorf("branch %q is not lowercase", name)
		}
		for _, bad := range []string{" ", "..", "~", "^", ":", "?", "*", "[", "\\", "@{", ".lock"} {
			if strings.Contains(strings.TrimPrefix(name, PhaseWorktreeBranchPrefix), bad) {
				t.Errorf("branch %q carries forbidden %q (inputs %+v)", name, bad, c)
			}
		}
		if strings.HasPrefix(name, PhaseWorktreeBranchPrefix+"/") || strings.HasSuffix(name, "/") {
			t.Errorf("branch %q has an empty path component", name)
		}
		if len(name) > 120 {
			t.Errorf("branch %q is %d chars; caps must bound the name", name, len(name))
		}
	}

	// Two pathological ids that agree on the whole truncated prefix must still
	// land on distinct branches (the digest suffix is the guarantee).
	long := strings.Repeat("x", 120)
	a := PhaseWorktreeBranch(long+"-a", "phase-1", "Build")
	b := PhaseWorktreeBranch(long+"-b", "phase-1", "Build")
	if a == b {
		t.Fatalf("truncated ids collided: %q", a)
	}
}
