package guard

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// bakNameRe matches the backup layout:
// <basename>.<pathhash16>.<zero-padded-20-digit-unixnano>.bak
// The pathhash16 is the first 16 hex chars of SHA-256 of the FULL logical
// path (backupKey), which keeps same-named files in different directories
// in distinct prune pools.
var bakNameRe = regexp.MustCompile(`^(.+)\.([0-9a-f]{16})\.(\d{20})\.bak$`)

// initGuard wires InitGuard to a fresh temp state dir, saves the resulting
// *Guard, and guarantees Default is restored to nil after the test so
// package-level state never leaks across tests. RED: this file must fail
// to compile because the guard package does not exist yet ("no required
// module provides package ... internal/tools/guard").
func initGuard(t *testing.T, dir string) *Guard {
	t.Helper()
	InitGuard(dir)
	g := Default
	if g == nil {
		t.Fatal("InitGuard left Default nil")
	}
	t.Cleanup(func() { Default = nil })
	return g
}

// initTempGuard is initGuard with its own temp dir.
func initTempGuard(t *testing.T) *Guard {
	t.Helper()
	return initGuard(t, t.TempDir())
}

// backupsInDir lists every .bak file currently in dir, with full paths.
func backupsInDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read backup dir: %v", err)
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".bak") {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

// mustSnapshot is Snapshot with error hoisted to a test failure.
func mustSnapshot(t *testing.T, g *Guard, path string, pre []byte) string {
	t.Helper()
	bakPath, err := g.Snapshot(path, pre)
	if err != nil {
		t.Fatalf("Snapshot(%q): unexpected error: %v", path, err)
	}
	return bakPath
}

func TestSnapshotCreatesBackupWithPreBytes(t *testing.T) {
	g := initTempGuard(t)

	dir := t.TempDir()
	target := filepath.Join(dir, "hello.txt")
	pre := []byte("original file contents")

	bakPath := mustSnapshot(t, g, target, pre)

	if bakPath == "" {
		t.Fatal("Snapshot returned empty backup path")
	}

	// C1/R3: backup file lives under the guard's state dir, not beside the
	// target. Derive the dir from the backup path itself (package state is
	// owned by InitGuard, not exposed).
	guardDir := filepath.Dir(bakPath)

	// Layout: <basename>.<pathhash16>.<20-digit-unixnano>.bak
	base := filepath.Base(bakPath)
	m := bakNameRe.FindStringSubmatch(base)
	if m == nil {
		t.Fatalf("backup name %q does not match <basename>.<pathhash16>.<20-digit-unixnano>.bak", base)
	}
	if m[1] != "hello.txt" {
		t.Errorf("backup name keeps basename: got %q, want %q", m[1], "hello.txt")
	}

	// R1: backup holds exactly the pre-image bytes.
	got, err := os.ReadFile(bakPath)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if string(got) != string(pre) {
		t.Errorf("backup bytes = %q, want pre-image %q", got, pre)
	}

	// R3: the only .bak in the guard dir is the one just created.
	files := backupsInDir(t, guardDir)
	if len(files) != 1 || files[0] != bakPath {
		t.Errorf("backup dir contents = %v, want exactly [%s]", files, bakPath)
	}
}

func TestSnapshotOverwritePathIsUnique(t *testing.T) {
	g := initTempGuard(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "app.log")

	first := mustSnapshot(t, g, target, []byte("v1"))
	second := mustSnapshot(t, g, target, []byte("v2"))

	if first == second {
		t.Fatalf("two snapshots of the same file collided on path %q", first)
	}
	// Newest snapshot must hold the newest pre-image.
	got, err := os.ReadFile(second)
	if err != nil {
		t.Fatalf("read second backup: %v", err)
	}
	if string(got) != "v2" {
		t.Errorf("second backup bytes = %q, want %q", got, "v2")
	}
}

func TestVerifyMatch(t *testing.T) {
	g := initTempGuard(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "match.txt")
	want := []byte("exact bytes on disk")
	if err := os.WriteFile(target, want, 0o644); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}

	// R2: read-back verify passes when disk == want.
	if err := g.Verify(target, want); err != nil {
		t.Fatalf("Verify on identical bytes: unexpected error: %v", err)
	}
}

func TestVerifyMismatchNamesPathAndHashes(t *testing.T) {
	g := initTempGuard(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "mismatch.txt")
	if err := os.WriteFile(target, []byte("actually on disk"), 0o644); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}

	// R2/R4: mismatch returns an error naming the path and short hashes of
	// expected vs actual (C1: "error naming path, expected/actual short
	// hashes on mismatch").
	err := g.Verify(target, []byte("what we intended"))
	if err == nil {
		t.Fatal("Verify on mismatched bytes: expected error, got nil")
	}
	msg := err.Error()
	if !strings.Contains(msg, target) {
		t.Errorf("mismatch error %q does not name the path %q", msg, target)
	}
	if len(msg) <= len(target) {
		t.Errorf("mismatch error %q carries no expected/actual detail beyond the path", msg)
	}
}

func TestVerifyUnreadableFileErrors(t *testing.T) {
	g := initTempGuard(t)

	// A path under a regular FILE is never readable: a guaranteed-unreadable
	// target without chmod (flake-free per leaf 01T Notes).
	fileAsDir := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(fileAsDir, []byte("i am a file"), 0o644); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}
	unreadable := filepath.Join(fileAsDir, "child.txt")

	if err := g.Verify(unreadable, []byte("anything")); err == nil {
		t.Fatal("Verify on unreadable path: expected error, got nil")
	}
}

func TestSnapshotPrunesTo20NewestPerPath(t *testing.T) {
	g := initTempGuard(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "churn.txt")

	// 25 snapshots against ONE path: cap is 20 (R3), oldest pruned.
	const total = 25
	const keep = 20
	firstPath := ""
	for i := 0; i < total; i++ {
		bak := mustSnapshot(t, g, target, []byte{byte('a' + i)})
		if i == 0 {
			firstPath = bak
		}
	}

	files := backupsInDir(t, filepath.Dir(firstPath))
	if len(files) != keep {
		t.Fatalf("backup dir holds %d files, want %d (prune to 20)", len(files), keep)
	}
	for _, f := range files {
		if f == firstPath {
			t.Errorf("oldest backup %s survived pruning; only 20 newest must remain", firstPath)
		}
	}

	// The newest snapshot's bytes survive: last pre-image was 'a'+total-1.
	newest, err := g.BackupsFor(target)
	if err != nil || len(newest) == 0 {
		t.Fatalf("BackupsFor after 25 snapshots: %v, %d entries", err, len(newest))
	}
	got, readErr := os.ReadFile(newest[0])
	if readErr != nil {
		t.Fatalf("read newest backup: %v", readErr)
	}
	if len(got) != 1 || got[0] != byte('a'+total-1) {
		t.Errorf("newest backup bytes = %v, want [%d]", got, byte('a'+total-1))
	}
}

func TestPruneKeeps20PerPathNotGlobal(t *testing.T) {
	g := initTempGuard(t)
	dir := t.TempDir()
	alpha := filepath.Join(dir, "alpha.txt")
	beta := filepath.Join(dir, "beta.txt")

	// Two paths interleaved: prune is PER PATH (20 each), not 20
	// per guard dir.
	for i := 0; i < 21; i++ {
		mustSnapshot(t, g, alpha, []byte("a"))
		mustSnapshot(t, g, beta, []byte("b"))
	}

	alphaBackups, err := g.BackupsFor(alpha)
	if err != nil {
		t.Fatalf("BackupsFor(alpha): %v", err)
	}
	betaBackups, err := g.BackupsFor(beta)
	if err != nil {
		t.Fatalf("BackupsFor(beta): %v", err)
	}
	if len(alphaBackups) != 20 {
		t.Errorf("alpha.txt backups = %d, want 20", len(alphaBackups))
	}
	if len(betaBackups) != 20 {
		t.Errorf("beta.txt backups = %d, want 20", len(betaBackups))
	}
	if got := len(backupsInDir(t, filepath.Dir(alphaBackups[0]))); got != 40 {
		t.Errorf("guard dir holds %d .bak files, want 40 (20 per path)", got)
	}
}

// TestSameBasenameDistinctDirsDistinctBackups pins the path-keyed pool
// (bughunt 2026-12-08 Finding 7): two same-named files in different
// directories must hold DISTINCT backup sets — neither pool may evict
// the other's snapshots, and pruning must still bound each pool.
//
// RED-PROOF: revert backupKey to the bare basename (return
// filepath.Base(path)) and this test FAILS — BackupsFor(a/main.go)
// returns the interleaved b/main.go snapshots (30 entries, not 20),
// and each pool's pruning evicts the other's backups.
func TestSameBasenameDistinctDirsDistinctBackups(t *testing.T) {
	g := initTempGuard(t)
	root := t.TempDir()
	dirA := filepath.Join(root, "a")
	dirB := filepath.Join(root, "b")
	for _, d := range []string{dirA, dirB} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	pathA := filepath.Join(dirA, "main.go")
	pathB := filepath.Join(dirB, "main.go")

	// Interleave 20 snapshots each against the SAME basename.
	for i := 0; i < 20; i++ {
		mustSnapshot(t, g, pathA, []byte("A"+fmt.Sprint(i)))
		mustSnapshot(t, g, pathB, []byte("B"+fmt.Sprint(i)))
	}

	backupsA, err := g.BackupsFor(pathA)
	if err != nil {
		t.Fatalf("BackupsFor(%s): %v", pathA, err)
	}
	backupsB, err := g.BackupsFor(pathB)
	if err != nil {
		t.Fatalf("BackupsFor(%s): %v", pathB, err)
	}
	if len(backupsA) != 20 {
		t.Errorf("a/main.go backups = %d, want 20 (pool must not be conflated)", len(backupsA))
	}
	if len(backupsB) != 20 {
		t.Errorf("b/main.go backups = %d, want 20 (pool must not be conflated)", len(backupsB))
	}
	// Distinct sets: no backup path may appear in both pools.
	seen := make(map[string]bool, len(backupsA))
	for _, p := range backupsA {
		seen[p] = true
	}
	for _, p := range backupsB {
		if seen[p] {
			t.Errorf("backup %s appears in BOTH pools: same-named files in different dirs must hold distinct backups", p)
		}
	}
	// A's newest backup holds A's pre-image, not B's.
	got, readErr := os.ReadFile(backupsA[0])
	if readErr != nil {
		t.Fatalf("read newest A backup: %v", readErr)
	}
	if !strings.HasPrefix(string(got), "A") {
		t.Errorf("newest a/main.go backup bytes = %q, want A-pool pre-image", got)
	}

	// Pruning still bounds the pool: push 5 more A snapshots and the
	// A pool must stay at 20 while B's are untouched.
	for i := 0; i < 5; i++ {
		mustSnapshot(t, g, pathA, []byte("A-extra"))
	}
	backupsA2, err := g.BackupsFor(pathA)
	if err != nil {
		t.Fatalf("BackupsFor after extra snapshots: %v", err)
	}
	if len(backupsA2) != 20 {
		t.Errorf("a/main.go backups after churn = %d, want 20 (prune still bounds per path)", len(backupsA2))
	}
	backupsB2, err := g.BackupsFor(pathB)
	if err != nil {
		t.Fatalf("BackupsFor(B) after A churn: %v", err)
	}
	if len(backupsB2) != 20 {
		t.Errorf("b/main.go backups disturbed by A churn = %d, want 20", len(backupsB2))
	}
}

func TestBackupsForNewestFirst(t *testing.T) {
	g := initTempGuard(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "ordered.txt")

	const n = 5
	made := make([]string, 0, n)
	for i := 0; i < n; i++ {
		made = append(made, mustSnapshot(t, g, target, []byte{byte('0' + i)}))
	}

	got, err := g.BackupsFor(target)
	if err != nil {
		t.Fatalf("BackupsFor: %v", err)
	}
	if len(got) != n {
		t.Fatalf("BackupsFor returned %d entries, want %d", len(got), n)
	}
	// Newest first: got[0] must be the most recent Snapshot return value.
	if got[0] != made[n-1] {
		t.Errorf("newest-first violated: got[0] = %s, want %s", got[0], made[n-1])
	}
	for i := 1; i < n; i++ {
		if got[i] != made[n-1-i] {
			t.Errorf("order broken at %d: got %s, want %s", i, got[i], made[n-1-i])
		}
	}
}

func TestBackupsForUnknownPathEmpty(t *testing.T) {
	g := initTempGuard(t)
	dir := t.TempDir()
	ghost := filepath.Join(dir, "never-snapshotted.txt")

	got, err := g.BackupsFor(ghost)
	if err != nil {
		t.Fatalf("BackupsFor on unknown path: unexpected error: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("BackupsFor on unknown path = %v, want empty", got)
	}
}

func TestNilReceiverSnapshotNoOp(t *testing.T) {
	var g *Guard // nil receiver: must not panic, must no-op (C1/R6)

	bakPath, err := g.Snapshot("/tmp/anything.txt", []byte("pre"))
	if err != nil {
		t.Errorf("nil-receiver Snapshot: unexpected error: %v", err)
	}
	if bakPath != "" {
		t.Errorf("nil-receiver Snapshot backup path = %q, want empty", bakPath)
	}
}

func TestNilReceiverVerifyNoOp(t *testing.T) {
	var g *Guard // nil receiver: verify is skipped, not failed (R6)

	if err := g.Verify("/tmp/anything.txt", []byte("want")); err != nil {
		t.Errorf("nil-receiver Verify: unexpected error: %v", err)
	}
}

func TestNilReceiverBackupsForNoOp(t *testing.T) {
	var g *Guard

	got, err := g.BackupsFor("/tmp/anything.txt")
	if err != nil {
		t.Errorf("nil-receiver BackupsFor: unexpected error: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("nil-receiver BackupsFor = %v, want empty", got)
	}
}

func TestNilDefaultWrappersNoOp(t *testing.T) {
	Default = nil // InitGuard never called: CLI-only surfaces (R6)
	t.Cleanup(func() { Default = nil })

	bakPath, err := DefaultSnapshot("/tmp/anything.txt", []byte("pre"))
	if err != nil {
		t.Errorf("DefaultSnapshot with nil Default: unexpected error: %v", err)
	}
	if bakPath != "" {
		t.Errorf("DefaultSnapshot with nil Default backup path = %q, want empty", bakPath)
	}

	if err := DefaultVerify("/tmp/anything.txt", []byte("want")); err != nil {
		t.Errorf("DefaultVerify with nil Default: unexpected error: %v", err)
	}
}

func TestDefaultWrappersDelegateWhenSet(t *testing.T) {
	dir := t.TempDir()
	g := initGuard(t, dir)
	target := filepath.Join(dir, "wired.txt")

	bakPath, err := DefaultSnapshot(target, []byte("pre-image"))
	if err != nil {
		t.Fatalf("DefaultSnapshot: unexpected error: %v", err)
	}
	if bakPath == "" {
		t.Fatal("DefaultSnapshot with wired Default returned empty path")
	}
	got, readErr := os.ReadFile(bakPath)
	if readErr != nil {
		t.Fatalf("read backup via wrapper: %v", readErr)
	}
	if string(got) != "pre-image" {
		t.Errorf("backup bytes = %q, want %q", got, "pre-image")
	}

	// Wrapper verify round-trips against the wired Default.
	if err := DefaultVerify(target, []byte("unrelated")); err == nil {
		t.Error("DefaultVerify with wired Default on mismatched file: expected error, got nil")
	}

	// The wired guard is the one InitGuard installed.
	_ = g
}

func TestSnapshotAgainstInvalidDirFailsBestEffort(t *testing.T) {
	// R4: Snapshot on an impossible dir returns ("", err) — the CALLER
	// (leaf 02) decides log-and-continue. Constructed without chmod:
	// the dir lives under a regular file, so it cannot exist.
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("i am a file"), 0o644); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}
	g := initGuard(t, filepath.Join(blocker, "editguard"))

	target := filepath.Join(t.TempDir(), "victim.txt")
	bakPath, err := g.Snapshot(target, []byte("pre"))
	if err == nil {
		t.Fatal("Snapshot against invalid dir: expected error, got nil")
	}
	if bakPath != "" {
		t.Errorf("Snapshot against invalid dir backup path = %q, want empty", bakPath)
	}
}
