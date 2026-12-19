//go:build e2e && mission_wiring_pending

package mission_wiring

// C5/leaf-08 gate: ExecuteWithRetry production caller (T4,
// TestExecuteWithRetry_HasProductionCaller).
//
// Pinned C5 semantics: "agent loop tool execution calls
// Registry.ExecuteWithRetry (exists, internal/tools/registry.go:738)
// instead of Registry.Execute". The audit finding is static and exact:
// zero non-test callers today.
//
// Seam + why: gate-wiring T4 prescribes a static grep-style scan of
// internal/ for the identifier, excluding _test.go files and the
// definition site itself. Repo root is resolved from this file's own path
// via runtime.Caller (the e2e/harness/daemon.go:554 precedent — robust
// regardless of cwd, unlike os.Getwd()), with MEEPT_ROOT as an explicit
// override and a hard fail if neither resolves (no silent skip: a gate
// that skips proves nothing). Definition + policy-table references inside
// internal/tools/registry.go are excluded; comments are pre-filtered by
// the scanner, so a doc mention cannot turn this green — only a call can.
//
// Today RED: zero hits (verified at authoring: only registry.go:738 and
// *_test.go files reference ExecuteWithRetry outside e2e).

import (
	"strings"
	"testing"
)

func TestExecuteWithRetry_HasProductionCaller(t *testing.T) {
	root := repoRoot(t)

	// registry.go is the definition site; its own policy table / internal
	// references don't count as a caller. Leaf 08's target call site is the
	// agent loop (internal/agent/executor.go tool-dispatch seam).
	defSites := []string{
		"tools/registry.go", // func (r *Registry) ExecuteWithRetry + policy refs
	}

	hits := scanInternalGoFiles(t, root, defSites, func(_ string, line string) bool {
		return strings.Contains(line, "ExecuteWithRetry(")
	})

	if len(hits) == 0 {
		t.Errorf("C5 RED (leaf 08): zero production callers of Registry.ExecuteWithRetry "+
			"under internal/ (scanned %s/internal, excluding _test.go and the definition "+
			"file) — pitfall-49: the retry policy machinery exists but the agent loop "+
			"still executes tools through Registry.Execute", root)
		return
	}
	t.Logf("ExecuteWithRetry production caller(s): %s", strings.Join(hits, ", "))
}
