package scheduler

// Owner ruling 3b pins (2026-11-27): the job-level SessionRoot field and the
// JobDependencies.FenceFactory seam (the F15 handoff item 1).
//
// The daemon builds jobDeps ONCE at boot with no per-job root; the root is
// known per job at creation time and persisted on the row. The factory
// consults ShellConfig.SessionRoot at construction (creation path AND
// loadPersistedJobs recovery both go through createJob → CreateJobWithDeps →
// NewShellJobWithDeps), so recovered rows arm identically with no separate
// wiring.
//
// Non-vacuity: every pin runs the REAL NewShellJobWithDeps seam. On a tree
// without the factory consult, pin 1 cannot arm (no fence input exists) and
// fails on the "fence not consulted" fatal; pin 2 (legacy empty SessionRoot)
// fails the byte-identical counter-assertions if the consult ever armed on
// an empty root.

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
)

// TestShellJobFenceFactoryArmsFromPersistedSessionRoot pins the ruling-3b
// seam: deps with ONLY a FenceFactory (the daemon's boot shape — Fence is
// nil, the root lives on the row) arm the fence from ShellConfig.SessionRoot,
// and the armed root is BOTH the judged root and the spawn root (cmd.Dir).
func TestShellJobFenceFactoryArmsFromPersistedSessionRoot(t *testing.T) {
	t.Setenv(config.EnvMeeptHome, t.TempDir())
	root := t.TempDir()
	outFile := filepath.Join(root, "pwd.txt")

	cfg := JobConfig{
		ID: "r3b-factory-arm", Name: "r3b", Type: JobTypeShell, Schedule: "@yearly",
		ShellConfig: &ShellJobConfig{
			Command:     "/bin/sh",
			Args:        []string{"-c", "pwd > " + outFile},
			SessionRoot: root, // what schedule_create/cron_create stamp
		},
	}
	factoryCalled := 0
	deps := &JobDependencies{
		FenceFactory: func(sessionRoot string) JobFence {
			factoryCalled++
			if sessionRoot != root {
				t.Errorf("factory called with root %q; want the persisted %q", sessionRoot, root)
			}
			return &fencedGuardDouble{root: root}
		},
	}
	job, err := NewShellJobWithDeps(cfg, deps)
	if err != nil {
		t.Fatalf("NewShellJobWithDeps: %v", err)
	}
	if factoryCalled != 1 {
		t.Fatalf("factory consulted %d times; want exactly 1", factoryCalled)
	}

	// Round-trip the row through persistence exactly as a daemon restart
	// would: marshal → store file → loadPersistedJobs shape. The JSON
	// tag is additive (session_root, omitempty) so old files decode.
	persisted, err := os.ReadFile(persistRow(t, cfg))
	if err != nil {
		t.Fatalf("persist row: %v", err)
	}
	if !strings.Contains(string(persisted), `"session_root"`) {
		t.Fatal("SessionRoot not persisted on the row (missing session_root JSON key)")
	}

	// Fire through the REAL seam: the fence must judge the root and the
	// child must spawn IN the root (the c25b3d1ec posture, now driven by
	// the factory-armed fenceRoot).
	if err := job.Execute(context.Background()); err != nil {
		t.Fatalf("in-root job must execute; Execute returned %v", err)
	}
	got, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("spawn-dir record missing: %v", err)
	}
	if strings.TrimSpace(string(got)) != root {
		t.Fatalf("factory-armed child spawned in %q; want the persisted session root %q", strings.TrimSpace(string(got)), root)
	}
}

// persistRow writes the config through the real Store and returns a path
// holding the persisted row bytes, proving the field survives the on-disk
// round trip. Leaf 05/03 port: the store is SQLite now, so the row bytes are
// read from scheduler_jobs.db's jobs.value and staged to a temp file for the
// caller's substring assertion (semantics: same whole-unit JSON row).
func persistRow(t *testing.T, cfg JobConfig) string {
	t.Helper()
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if err := store.Add(cfg); err != nil {
		t.Fatalf("store.Add: %v", err)
	}
	reloaded, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore reload: %v", err)
	}
	got, ok := reloaded.Get(cfg.ID)
	if !ok {
		t.Fatal("row lost across store reload")
	}
	if got.ShellConfig == nil || got.ShellConfig.SessionRoot != cfg.ShellConfig.SessionRoot {
		t.Fatalf("SessionRoot not round-tripped through the store: got %+v", got.ShellConfig)
	}

	db, err := sql.Open("sqlite", filepath.Join(dir, jobDBFileName)+"?_pragma=busy_timeout(5000)&mode=ro")
	if err != nil {
		t.Fatalf("open jobs db: %v", err)
	}
	defer db.Close()
	var value string
	if err := db.QueryRow(`SELECT value FROM jobs WHERE key = ?`, cfg.ID).Scan(&value); err != nil {
		t.Fatalf("read persisted job row: %v", err)
	}
	rowPath := filepath.Join(t.TempDir(), "persisted-row.json")
	if err := os.WriteFile(rowPath, []byte(value), 0o600); err != nil {
		t.Fatalf("stage persisted row: %v", err)
	}
	return rowPath
}

// TestShellJobEmptySessionRootLegacyByteIdentical pins the legacy posture:
// a pre-existing row (empty SessionRoot) with the daemon's factory-only deps
// arms NOTHING — no fence judgment, cmd.Dir stays unset, the job executes in
// the caller's CWD exactly as before ruling 3b.
func TestShellJobEmptySessionRootLegacyByteIdentical(t *testing.T) {
	t.Setenv(config.EnvMeeptHome, t.TempDir())
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	outFile := filepath.Join(cwd, "meept-r3b-legacy-probe.txt")
	t.Cleanup(func() { _ = os.Remove(outFile) })
	_ = os.Remove(outFile)

	cfg := JobConfig{
		ID: "r3b-legacy", Name: "legacy", Type: JobTypeShell, Schedule: "@yearly",
		ShellConfig: &ShellJobConfig{
			Command: "/bin/sh",
			Args:    []string{"-c", "pwd > " + outFile},
			// SessionRoot: "" — the pre-ruling row shape
		},
	}
	factoryCalled := 0
	deps := &JobDependencies{
		FenceFactory: func(sessionRoot string) JobFence {
			factoryCalled++
			return &fencedGuardDouble{root: "/tmp/would-jail"}
		},
	}
	job, err := NewShellJobWithDeps(cfg, deps)
	if err != nil {
		t.Fatalf("NewShellJobWithDeps: %v", err)
	}
	if factoryCalled != 0 {
		t.Fatalf("factory consulted %d times on an empty SessionRoot; want 0 (legacy posture)", factoryCalled)
	}
	if err := job.Execute(context.Background()); err != nil {
		t.Fatalf("legacy job must execute unfenced: %v", err)
	}
	got, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("legacy run produced no output: %v", err)
	}
	// cmd.Dir unset: the child ran in the caller's CWD — byte-identical
	// to the pre-ruling posture.
	if strings.TrimSpace(string(got)) != cwd {
		t.Fatalf("legacy child ran in %q; want the untouched caller CWD %q (legacy posture regressed)", strings.TrimSpace(string(got)), cwd)
	}
}

// TestShellJobFactoryNilMintKeepsLegacy pins the factory's own escape hatch:
// a factory that declines (nil mint — e.g. the daemon's fence-disabled boot)
// leaves the job unfenced even with a SessionRoot present.
func TestShellJobFactoryNilMintKeepsLegacy(t *testing.T) {
	t.Setenv(config.EnvMeeptHome, t.TempDir())
	root := t.TempDir()

	cfg := JobConfig{
		ID: "r3b-nil-mint", Name: "nil-mint", Type: JobTypeShell, Schedule: "@yearly",
		ShellConfig: &ShellJobConfig{
			Command:     "/bin/sh",
			Args:        []string{"-c", "cat /etc/hosts"},
			SessionRoot: root,
		},
	}
	deps := &JobDependencies{
		FenceFactory: func(sessionRoot string) JobFence {
			return nil // fence-disabled boot: no stage minted
		},
	}
	job, err := NewShellJobWithDeps(cfg, deps)
	if err != nil {
		t.Fatalf("NewShellJobWithDeps: %v", err)
	}
	// The out-of-root command must EXECUTE (unfenced legacy posture), not
	// be denied by any armed judgment.
	if err := job.Execute(context.Background()); err != nil {
		t.Fatalf("nil-mint job must stay unfenced; Execute denied it: %v", err)
	}
}

// TestShellJobFixedFenceWinsOverFactory pins the precedence: an explicit
// deps.Fence (standalone callers arm directly) is never replaced by the
// factory.
func TestShellJobFixedFenceWinsOverFactory(t *testing.T) {
	t.Setenv(config.EnvMeeptHome, t.TempDir())
	fixed := &fencedGuardDouble{root: "/tmp/fixed-root"}
	cfg := JobConfig{
		ID: "r3b-fixed-wins", Name: "fixed", Type: JobTypeShell, Schedule: "@yearly",
		ShellConfig: &ShellJobConfig{
			Command:     "/bin/sh",
			Args:        []string{"-c", "cat /etc/hosts"},
			SessionRoot: "/tmp/row-root",
		},
	}
	deps := &JobDependencies{
		Fence: fixed,
		FenceFactory: func(sessionRoot string) JobFence {
			t.Fatal("factory must not be consulted when a fixed Fence is armed")
			return nil
		},
	}
	job, err := NewShellJobWithDeps(cfg, deps)
	if err != nil {
		t.Fatalf("NewShellJobWithDeps: %v", err)
	}
	if err := job.Execute(context.Background()); err == nil || !strings.Contains(err.Error(), "session fence") {
		t.Fatalf("fixed-fence denial expected (session fence identity); got %v", err)
	}
	_ = time.Now // keep the time import anchored for pin expansions
}
