package builtin

// EditGuard wiring helpers (plan tree plans/edit-tool-safety-net, leaf 02).
//
// These wrap the C1 guard API (guard.DefaultSnapshot / guard.DefaultVerify
// ONLY — never guard.Default directly) with the R4/R5 semantics shared by
// the six C2 write sites:
//
//   - Snapshot failure (R4): slog.Warn with a site tag, CONTINUE the edit.
//     Returns "" so callers know no marker may be emitted.
//   - Verify failure (R4): caller returns a failed ToolResult whose error
//     text names "editguard", the file path, and the snapshot path, so the
//     model can recover without re-reading.
//   - Marker (R5): exactly one "\n[editguard backup: <path>]" line appended
//     to the success Result, only when a snapshot was taken.

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/internal/tools/guard"
)

// editGuardSnapshot snapshots pre-image bytes for path before a destructive
// write. On guard failure it logs (site-tagged, R4) and returns "" — the
// edit proceeds. All six C2 sites call this; it is a real production
// caller chain, not test-only.
func editGuardSnapshot(site string, path string, pre []byte) string {
	backupPath, err := guard.DefaultSnapshot(path, pre)
	if err != nil {
		slog.Warn(site+": backup snapshot failed", "path", path, "error", err)
		return ""
	}
	return backupPath
}

// editGuardVerify verifies the on-disk file matches the intended bytes
// after a write. The returned error text names editguard, the file path,
// and the backup path (R4) so the caller can fail the ToolResult with a
// self-sufficient recovery message.
func editGuardVerify(site string, path string, backupPath string, want []byte) error {
	if err := guard.DefaultVerify(path, want); err != nil {
		return fmt.Errorf("%s: editguard verification failed for %s (backup: %s): %w", site, path, backupPath, err)
	}
	return nil
}

// editGuardMarker appends the single R5 marker line to a success Result
// string when — and only when — a snapshot was taken (backupPath != "").
func editGuardMarker(result string, backupPath string) string {
	if backupPath == "" {
		return result
	}
	return result + "\n[editguard backup: " + backupPath + "]"
}

// editGuardFailResult builds the failed ToolResult for a verify failure
// (R4): Success false, error text carrying "editguard", the file path, and
// the snapshot path.
func editGuardFailResult(site string, path string, backupPath string, err error) tools.ToolResult {
	return tools.ToolResult{
		Success: false,
		Error:   fmt.Sprintf("%s: editguard write verification failed for %s (backup: %s): %v", site, path, backupPath, err),
	}
}

// mustReadIfExists reads path's bytes, returning nil when the file cannot
// be read (including not-exists). Used by the delete site: the stat check
// above already proved existence, so a read failure here means the backup
// will be empty rather than the delete aborting.
func mustReadIfExists(path string) []byte {
	data, err := os.ReadFile(path) //nolint:gosec // path is resolvePath()d by every caller
	if err != nil {
		return nil
	}
	return data
}
