package builtin

// EditGuard integration tests (plan tree plans/edit-tool-safety-net, gate
// leaf 01T, task T3). These tests exercise the SIX master.md C2 sites
// through the real tools' Execute() entrypoints:
//
//	1. file_edit direct write        (file_edit.go:437 os.WriteFile path)
//	2. file_edit recovery write      (stale-anchor recovery write path)
//	3. file_write overwrite          (filesystem.go executeWrite direct mode)
//	4. file_write NEW file           (NO snapshot, NO marker — C2/R5)
//	5. file_write append mode        (no snapshot — C2 "exists AND NOT append")
//	6. file_delete                   (filesystem.go DeleteFileTool.Execute)
//	7. resolve AcceptChange          (resolve.go:265 os.WriteFile path)
//	8. guard-dir-invalid wiring      (R4 log-and-continue: edit STILL applies)
//
// RED: these tests reference the guard package (C1 API) which does not
// exist yet — the package must fail to compile with
// "undefined: guard" / "no required module provides package".
//
// Flake-avoidance ruling (leaf 01T Notes): verify-failure is exercised at
// the guard unit level (TestVerifyMismatch*) and via the invalid-guard-dir
// subtest here; the tool-level path is asserted through the marker line,
// backup bytes, and on-disk content read back BY THE TEST.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/internal/tools/guard"
)

// editGuardInit points guard.Default at a fresh temp state dir and installs
// cleanup that restores Default to nil. Every subtest using guard.Default
// MUST go through this helper so package-level state never leaks between
// tests (Go runs tests in one process).
func editGuardInit(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	guard.InitGuard(dir)
	t.Cleanup(func() { guard.Default = nil })
	return dir
}

// editGuardBackups lists the .bak files under a guard state dir.
func editGuardBackups(t *testing.T, guardDir string) []string {
	t.Helper()
	entries, err := os.ReadDir(guardDir)
	if err != nil {
		t.Fatalf("read guard dir: %v", err)
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".bak") {
			out = append(out, filepath.Join(guardDir, e.Name()))
		}
	}
	return out
}

// editGuardMarkerCount counts occurrences of the C2 marker line in a result
// text. R5: at most ONE marker line per result.
func editGuardMarkerCount(resultText string) int {
	return strings.Count(resultText, "[editguard backup: ")
}

// editGuardRequireMarker asserts exactly-one marker and returns the backup
// path parsed out of it (evidence shape is the contract: R5 token
// transparency — the model can recover from the marker text alone).
func editGuardRequireMarker(t *testing.T, resultText string) string {
	t.Helper()
	if n := editGuardMarkerCount(resultText); n != 1 {
		t.Fatalf("result text carries %d editguard marker lines, want exactly 1:\n%s", n, resultText)
	}
	idx := strings.Index(resultText, "[editguard backup: ")
	rest := resultText[idx+len("[editguard backup: "):]
	end := strings.Index(rest, "]")
	if end < 0 {
		t.Fatalf("marker line not terminated with ']': %q", resultText[idx:])
	}
	return strings.TrimSpace(rest[:end])
}

// editGuardResultText extracts the human-readable result text from a tool
// result, handling both pointer and value ToolResult shapes (Result is an
// any; string results are the contract for these write tools).
func editGuardResultText(t *testing.T, result any) string {
	t.Helper()
	var raw any
	switch tr := result.(type) {
	case tools.ToolResult:
		raw = tr.Result
	case *tools.ToolResult:
		if tr == nil {
			t.Fatal("nil ToolResult")
		}
		raw = tr.Result
	default:
		t.Fatalf("unexpected tool result type %T", result)
	}
	text, ok := raw.(string)
	if !ok {
		t.Fatalf("tool result Result is %T, want string payload", raw)
	}
	return text
}

// editGuardEditFile builds a FileEditTool and applies a replace of line 2
// with newLine2 through Execute(), returning the tool result.
func editGuardEditFile(t *testing.T, path, original, newLine2 string) any {
	t.Helper()
	lines := strings.Split(original, "\n")
	tool := NewFileEditTool(nil, nil)
	result, err := tool.Execute(context.Background(), map[string]any{
		"path": path,
		"edits": []any{
			map[string]any{
				"op":      "replace",
				"anchor":  helperAnchorStripped(lines, 2),
				"content": newLine2,
			},
		},
	})
	if err != nil {
		t.Fatalf("file_edit Execute returned error: %v", err)
	}
	return result
}

// --- Site 1: file_edit direct write (C2 row 1, R1+R2+R5) ---

func TestEditGuardFileEditDirectWrite(t *testing.T) {
	guardDir := editGuardInit(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "edit_direct.txt")
	original := "alpha\nbeta\ngamma"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}

	result := editGuardEditFile(t, path, original, "BETA")

	resultText := editGuardResultText(t, result)

	// R5: exactly one marker line.
	backupPath := editGuardRequireMarker(t, resultText)

	// R1: the backup holds the pre-image bytes, byte for byte.
	pre, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatalf("read backup %s: %v", backupPath, err)
	}
	if string(pre) != original {
		t.Errorf("backup bytes = %q, want pre-image %q", pre, original)
	}

	// R2: intended output on disk — verified by the TEST reading back, not
	// by the tool (C2: verify is the tool's job; this test double-checks
	// the wiring end to end).
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read edited file: %v", err)
	}
	want := "alpha\nBETA\ngamma"
	if string(got) != want {
		t.Errorf("disk content = %q, want %q", got, want)
	}

	// The backup lives under the guard state dir.
	if !strings.HasPrefix(backupPath, guardDir+string(filepath.Separator)) {
		t.Errorf("backup %s is not under guard dir %s", backupPath, guardDir)
	}
}

// --- Site 2: file_edit recovery write (C2 row 2) ---
//
// The stale-anchor recovery path writes through os.WriteFile when anchors
// match a cached snapshot rather than current disk. We force it by seeding
// the ReadCache with the ORIGINAL layout, shifting the file on disk by one
// inserted line, then re-anchoring on the cached line numbers.

func TestEditGuardFileEditRecoveryWrite(t *testing.T) {
	guardDir := editGuardInit(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "edit_recovery.txt")
	original := "alpha\nbeta\ngamma\ndelta"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}

	cachedLines := strings.Split(original, "\n")

	// Shift disk: insert a line ABOVE the anchor so cached anchors go stale
	// but the content still exists within the recovery window (±10).
	shifted := "zero\n" + original
	if err := os.WriteFile(path, []byte(shifted), 0o644); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}

	readCache := NewReadCache(16)
	readCache.Store(path, cachedLines)

	tool := NewFileEditTool(nil, readCache)

	// Anchor 2 = "beta" in the CACHED layout. On disk it now sits at line 3.
	anchor := helperAnchorStripped(cachedLines, 2)
	result, err := tool.Execute(context.Background(), map[string]any{
		"path": path,
		"edits": []any{
			map[string]any{
				"op":      "replace",
				"anchor":  anchor,
				"content": "BETA",
			},
		},
	})
	if err != nil {
		t.Fatalf("file_edit Execute returned error: %v", err)
	}

	tr, ok := result.(tools.ToolResult)
	if !ok || !tr.Success {
		t.Fatalf("expected successful recovery write, got %+v", result)
	}
	resultText := editGuardResultText(t, result)

	// R5: exactly one marker line on the recovery write path too.
	backupPath := editGuardRequireMarker(t, resultText)

	// R1: recovery-write snapshot holds the pre-image — the SHIFTED bytes
	// that were on disk immediately before the recovery write.
	pre, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatalf("read backup %s: %v", backupPath, err)
	}
	if string(pre) != shifted {
		t.Errorf("backup bytes = %q, want pre-image (shifted) %q", pre, shifted)
	}

	// R2: recovery applied the edit against the shifted file: beta -> BETA.
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read edited file: %v", err)
	}
	want := "zero\nalpha\nBETA\ngamma\ndelta"
	if string(got) != want {
		t.Errorf("disk content = %q, want %q", got, want)
	}

	if !strings.HasPrefix(backupPath, guardDir+string(filepath.Separator)) {
		t.Errorf("backup %s is not under guard dir %s", backupPath, guardDir)
	}
}

// --- Site 3: file_write overwrite of an EXISTING file (C2 row 4) ---

func TestEditGuardFileWriteOverwrite(t *testing.T) {
	editGuardInit(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "overwrite_me.txt")
	pre := []byte("previous contents")
	if err := os.WriteFile(path, pre, 0o644); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}

	tool := NewWriteFileTool(nil)
	result, err := tool.Execute(context.Background(), map[string]any{
		"path":    path,
		"content": "brand new contents",
		"direct":  true, // bypass staging: hit the direct-mode os.OpenFile site
	})
	if err != nil {
		t.Fatalf("file_write Execute returned error: %v", err)
	}

	resultText := editGuardResultText(t, result)
	backupPath := editGuardRequireMarker(t, resultText)

	got, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatalf("read backup %s: %v", backupPath, err)
	}
	if string(got) != string(pre) {
		t.Errorf("backup bytes = %q, want pre-image %q", got, pre)
	}

	onDisk, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read written file: %v", err)
	}
	if string(onDisk) != "brand new contents" {
		t.Errorf("disk content = %q, want %q", onDisk, "brand new contents")
	}
}

// --- Site 4: file_write to a NEW file (C2/R5: NO snapshot, NO marker) ---

func TestEditGuardFileWriteNewFileNoSnapshot(t *testing.T) {
	guardDir := editGuardInit(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "created_fresh.txt")

	tool := NewWriteFileTool(nil)
	result, err := tool.Execute(context.Background(), map[string]any{
		"path":    path,
		"content": "first ever bytes",
		"direct":  true,
	})
	if err != nil {
		t.Fatalf("file_write Execute returned error: %v", err)
	}

	resultText := editGuardResultText(t, result)
	if n := editGuardMarkerCount(resultText); n != 0 {
		t.Errorf("file creation must not carry an editguard marker; found %d:\n%s", n, resultText)
	}
	if backups := editGuardBackups(t, guardDir); len(backups) != 0 {
		t.Errorf("file creation must take NO snapshot; guard dir has %v", backups)
	}

	onDisk, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read created file: %v", err)
	}
	if string(onDisk) != "first ever bytes" {
		t.Errorf("disk content = %q, want %q", onDisk, "first ever bytes")
	}
}

// --- Site 5: file_write append mode (C2: no snapshot when appendMode) ---

func TestEditGuardFileWriteAppendNoSnapshot(t *testing.T) {
	guardDir := editGuardInit(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "append_me.txt")
	if err := os.WriteFile(path, []byte("head\n"), 0o644); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}

	tool := NewWriteFileTool(nil)
	result, err := tool.Execute(context.Background(), map[string]any{
		"path":    path,
		"content": "tail\n",
		"append":  true,
		"direct":  true,
	})
	if err != nil {
		t.Fatalf("file_write Execute returned error: %v", err)
	}

	resultText := editGuardResultText(t, result)
	if n := editGuardMarkerCount(resultText); n != 0 {
		t.Errorf("append mode must not carry an editguard marker; found %d:\n%s", n, resultText)
	}
	if backups := editGuardBackups(t, guardDir); len(backups) != 0 {
		t.Errorf("append mode must take NO snapshot; guard dir has %v", backups)
	}

	onDisk, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read appended file: %v", err)
	}
	if string(onDisk) != "head\ntail\n" {
		t.Errorf("disk content = %q, want %q", onDisk, "head\ntail\n")
	}
}

// --- Site 6: file_delete (C2 row 5: snapshot before unlink, no verify) ---

func TestEditGuardFileDelete(t *testing.T) {
	editGuardInit(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "doomed.txt")
	pre := []byte("about to vanish")
	if err := os.WriteFile(path, pre, 0o644); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}

	tool := NewDeleteFileTool(nil)
	result, err := tool.Execute(context.Background(), map[string]any{
		"path": path,
	})
	if err != nil {
		t.Fatalf("file_delete Execute returned error: %v", err)
	}

	// The file is really gone.
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("file still exists after delete: %v", statErr)
	}

	// R1: the backup holds the deleted file's bytes — the ONLY copy left.
	resultText := editGuardResultText(t, result)
	backupPath := editGuardRequireMarker(t, resultText)
	got, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatalf("read backup %s: %v", backupPath, err)
	}
	if string(got) != string(pre) {
		t.Errorf("backup bytes = %q, want deleted bytes %q", got, pre)
	}
}

// TestEditGuardFileDeleteVanishedBetweenStatAndRead pins the race fix
// (bughunt 2026-12-08 Finding 6): when the file vanishes between the
// pre-delete stat and the pre-image read, the delete must ABORT with an
// error — no empty-bytes backup may be stored and the tool must not
// report a successful delete. Previously mustReadIfExists returned nil
// on the read error and the delete proceeded with a zero-byte .bak as
// "the only remaining copy".
//
// Drive mechanism: the readPreImageForDelete seam removes the file
// immediately before the real read — a deterministic simulation of the
// concurrent vanish, no goroutine timing.
func TestEditGuardFileDeleteVanishedBetweenStatAndRead(t *testing.T) {
	guardDir := editGuardInit(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "vanishing.txt")
	if err := os.WriteFile(path, []byte("still here"), 0o644); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}

	prev := readPreImageForDelete
	readPreImageForDelete = func(p string) ([]byte, error) {
		// Concurrent vanish: drop the file just before the read runs.
		if err := os.Remove(p); err != nil {
			t.Errorf("vanish hook: %v", err)
		}
		return prev(p)
	}
	t.Cleanup(func() { readPreImageForDelete = prev })

	tool := NewDeleteFileTool(nil)
	_, err := tool.Execute(context.Background(), map[string]any{
		"path": path,
	})
	if err == nil {
		t.Fatal("delete with vanished pre-image must abort with an error, got nil")
	}
	if !strings.Contains(err.Error(), "pre-delete read failed") {
		t.Errorf("abort error %v does not name the pre-delete read failure", err)
	}

	// No backup was stored — in particular no EMPTY backup.
	if backups := editGuardBackups(t, guardDir); len(backups) != 0 {
		t.Errorf("aborted delete stored %v backups, want none", backups)
	}
}

// --- Site 7: resolve AcceptChange (C2 row 6: snapshot Original before
// os.WriteFile, verify Modified after) ---

func TestEditGuardResolveAcceptChange(t *testing.T) {
	editGuardInit(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "staged.txt")
	original := "before staging\n"
	modified := "after accept\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}

	reg := NewPendingChangesRegistry()
	change, err := reg.StageWrite("sess-editguard", path, []byte(original), []byte(modified))
	if err != nil {
		t.Fatalf("StageWrite failed: %v", err)
	}

	tool := NewResolveTool(reg)
	resultAny, err := tool.Execute(context.Background(), map[string]any{
		"change_ids": []any{change.ID},
		"action":     "accept",
		"session_id": "sess-editguard",
	})
	if err != nil {
		t.Fatalf("resolve Execute returned error: %v", err)
	}
	result, ok := resultAny.(ResolveResult)
	if !ok {
		t.Fatalf("unexpected resolve result type %T", resultAny)
	}
	if len(result.Accepted) != 1 {
		t.Fatalf("change not accepted: %+v", result)
	}

	// Disk holds the Modified bytes.
	onDisk, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read accepted file: %v", err)
	}
	if string(onDisk) != modified {
		t.Errorf("disk content = %q, want Modified %q", onDisk, modified)
	}

	// R1: a backup was taken holding change.Original — the staged pre-image.
	// Locate it via the accepted file's basename through the guard.
	backups, err := guard.Default.BackupsFor(path)
	if err != nil {
		t.Fatalf("BackupsFor(%s): %v", path, err)
	}
	if len(backups) == 0 {
		t.Fatal("AcceptChange took no snapshot of the staged Original")
	}
	got, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatalf("read backup %s: %v", backups[0], err)
	}
	if string(got) != original {
		t.Errorf("backup bytes = %q, want staged Original %q", got, original)
	}
}

// --- R4: invalid guard dir — edit STILL applies (log-and-continue) ---
//
// Leaf 01T Notes ruling: no chmod, no goroutines. InitGuard is pointed at
// a path under a regular FILE, so Snapshot can never create the backup
// dir. The contract: snapshot failure is LOGGED and SKIPPED — the edit
// proceeds, the result stays Success, and no marker exists (no backup to
// name). Verify at tool level is asserted through the marker + on-disk
// content in the site tests above.

func TestEditGuardInvalidGuardDirEditStillApplies(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("i am a file"), 0o644); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}
	guard.InitGuard(filepath.Join(blocker, "editguard"))
	t.Cleanup(func() { guard.Default = nil })

	dir := t.TempDir()
	path := filepath.Join(dir, "survives.txt")
	original := "alpha\nbeta\ngamma"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}

	// R4: snapshot fails (invalid dir) but the edit MUST still apply.
	result := editGuardEditFile(t, path, original, "BETA")

	resultText := editGuardResultText(t, result)
	if n := editGuardMarkerCount(resultText); n != 0 {
		t.Errorf("failed snapshot must produce NO marker; found %d:\n%s", n, resultText)
	}

	// The edit landed despite the dead guard.
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read edited file: %v", err)
	}
	if string(got) != "alpha\nBETA\ngamma" {
		t.Errorf("disk content = %q, want %q (log-and-continue violated)", got, "alpha\nBETA\ngamma")
	}
}
