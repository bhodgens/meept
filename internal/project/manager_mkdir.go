package project

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// baseDir containment for the directory-browser mkdir lane.
//
// ResolveUnderBaseDir resolves a client-supplied path against the
// projects.base_dir root and refuses anything that escapes it: empty
// paths, absolute paths outside the root, and any lexical `..` climb
// above the root. The directory browser is rooted at base_dir, so this is
// the single guard the mkdir endpoint needs. Returns the cleaned absolute
// path (client paths may be absolute ALREADY inside the root — the browser
// hands back absolute entry paths — or relative names joined under it).
func (pm *ProjectManager) ResolveUnderBaseDir(path string) (string, error) {
	baseDir, err := filepath.Abs(pm.cfg.BaseDir)
	if err != nil {
		return "", fmt.Errorf("resolve base_dir: %w", err)
	}

	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", fmt.Errorf("path is required")
	}

	// Reject lexical traversal up front (the browser never sends `..`,
	// but a hand-rolled client could): split into components so both
	// separators are caught.
	for part := range strings.SplitSeq(trimmed, "/") {
		if part == ".." {
			return "", fmt.Errorf("invalid path %q: must not contain '..'", trimmed)
		}
	}
	for part := range strings.SplitSeq(trimmed, `\`) {
		if part == ".." {
			return "", fmt.Errorf("invalid path %q: must not contain '..'", trimmed)
		}
	}

	var candidate string
	if filepath.IsAbs(trimmed) {
		candidate = filepath.Clean(trimmed)
	} else {
		expanded := expandTildeInProject(trimmed)
		if filepath.IsAbs(expanded) {
			candidate = filepath.Clean(expanded)
		} else {
			candidate = filepath.Join(baseDir, expanded)
		}
	}

	// Containment: the cleaned candidate must be strictly inside (or
	// equal to) the base dir.
	if candidate != baseDir {
		if !strings.HasPrefix(candidate, baseDir+string(filepath.Separator)) {
			return "", fmt.Errorf("path %q escapes projects.base_dir %q", trimmed, baseDir)
		}
	}

	return candidate, nil
}

// MkdirUnderBaseDir creates target (already containment-resolved via
// ResolveUnderBaseDir) with AllDirs. Idempotent: an existing directory at
// the target is success; an existing NON-directory fails.
func (pm *ProjectManager) MkdirUnderBaseDir(ctx context.Context, target string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("mkdir %s: %w", target, err)
	}
	if info, err := os.Stat(target); err == nil {
		if info.IsDir() {
			return nil // idempotent: exists = ok
		}
		return fmt.Errorf("path %q exists and is not a directory", target)
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return fmt.Errorf("create directory: %w", err)
	}
	pm.logger.Info("created directory under base_dir", "path", target)
	return nil
}

// expandTildeInProject expands a leading ~ to the user home directory.
// Separate from the rpc package's expandTilde: this one is the project
// package's own helper (no import cycle).
func expandTildeInProject(path string) string {
	if strings.HasPrefix(path, "~") {
		home, err := os.UserHomeDir()
		if err != nil {
			return path
		}
		return filepath.Join(home, strings.TrimPrefix(path[1:], "/"))
	}
	return path
}
