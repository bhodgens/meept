//go:build e2e

// Small shared helpers for the live-daemon scenarios (sandbox file seeding).
package contextengineering

import (
	"os"
	"testing"
)

// writeFileAtomic seeds a file inside the sandbox project dir (allowed_paths
// covers the work root; both spellings are allowed by the harness).
func writeFileAtomic(_ testing.TB, path, content string) error {
	return os.WriteFile(path, []byte(content), 0o644)
}
