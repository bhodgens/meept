package backup_test

// Branch 08 test gate (00T-aging-tests.md, F9e) - backup include archive
// session files (contract C-H3: internal/backup/db_paths.go globs archive
// sessions-*.db).
//
// RED intent: GetLocalDBPaths does not include archive session files yet;
// this test fails until the archive glob lands.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/backup"
)

func sfAgingWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestGateAgingBackupIncludesArchives(t *testing.T) {
	dir := t.TempDir()
	local := filepath.Join(dir, "local.db")
	sfAgingWriteFile(t, local, "local")

	archiveDir := filepath.Join(dir, "archive")
	if err := os.MkdirAll(archiveDir, 0o755); err != nil {
		t.Fatalf("mkdir archive dir: %v", err)
	}
	a1 := filepath.Join(archiveDir, "sessions-202601.db")
	a2 := filepath.Join(archiveDir, "sessions-202602.db")
	other := filepath.Join(archiveDir, "notes.db")
	sfAgingWriteFile(t, a1, "archive1")
	sfAgingWriteFile(t, a2, "archive2")
	sfAgingWriteFile(t, other, "not an archive")

	paths, err := backup.GetLocalDBPaths(dir)
	if err != nil {
		t.Fatalf("GetLocalDBPaths: %v", err)
	}
	got := map[string]bool{}
	for _, p := range paths {
		got[filepath.Clean(p)] = true
	}
	for _, want := range []string{local, a1, a2} {
		if !got[filepath.Clean(want)] {
			t.Errorf("GetLocalDBPaths missing %s (got %v)", want, paths)
		}
	}
	if got[filepath.Clean(other)] {
		t.Errorf("GetLocalDBPaths included non-archive file %s (got %v)", other, paths)
	}

	// GetLocalDBPath: primary stays local.db; archives ride in the extras.
	primary, extras, err := backup.GetLocalDBPath(dir)
	if err != nil {
		t.Fatalf("GetLocalDBPath: %v", err)
	}
	if filepath.Clean(primary) != filepath.Clean(local) {
		t.Errorf("GetLocalDBPath primary = %s, want %s", primary, local)
	}
	extraSet := map[string]bool{}
	for _, p := range extras {
		extraSet[filepath.Clean(p)] = true
	}
	for _, want := range []string{a1, a2} {
		if !extraSet[filepath.Clean(want)] {
			t.Errorf("GetLocalDBPath extras missing %s (extras %v)", want, extras)
		}
	}
}
