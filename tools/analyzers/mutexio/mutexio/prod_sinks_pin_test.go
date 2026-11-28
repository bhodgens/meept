package mutexio

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestProductionSinkFQNsMatchSource pins RG-9 (regression review R2-3)
// at the NAME level: sinkFuncs must register the production rpc
// package's actual function names (saveConfigAtomic, atomicWrite) under
// its actual import path. The first landing registered only testdata
// fixture FQNs, leaving the //nolint:mutexio on the production persist
// call dead suppression — the saveConfigAtomic-under-mu class the
// analyzer exists to catch was invisible.
//
// Mechanism: parse the sinkFuncs keys out of analyzer.go (the single
// source of truth for the table) and diff them against the function
// declarations in internal/rpc/reasoning.go (the production wrapper
// home). A rename or move on either side fails this pin until the
// table and the source agree again.
//
// The behavioural half (an FQN match actually produces a diagnostic) is
// pinned by the prodsink testdata package: its fixture lives at
// testdata/src/github.com/bhodgens/meept/internal/rpc so analysistest's
// GOPATH loader resolves its calls to FQNs sharing the production
// package path, and TestAnalyzer's Run over "prodsink" asserts the
// under-lock probes flag while the outside-lock probe stays silent.
func TestProductionSinkFQNsMatchSource(t *testing.T) {
	abs, _ := filepath.Abs("../..")
	repoRoot := filepath.Dir(filepath.Dir(abs))
	if _, err := os.Stat(filepath.Join(repoRoot, "go.mod")); err != nil {
		t.Skipf("repo root not found from %s: %v", abs, err)
	}

	analyzerSrc, err := os.ReadFile(filepath.Join(repoRoot, "tools/analyzers/mutexio/mutexio/analyzer.go"))
	if err != nil {
		t.Fatalf("read analyzer.go: %v", err)
	}
	rpcSrc, err := os.ReadFile(filepath.Join(repoRoot, "internal/rpc/reasoning.go"))
	if err != nil {
		t.Fatalf("read reasoning.go: %v", err)
	}

	// The two production wrapper names must exist as function decls in
	// the rpc package source.
	for _, fn := range []string{"func saveConfigAtomic(", "func atomicWrite("} {
		if !strings.Contains(string(rpcSrc), fn) {
			t.Errorf("production sink %q not found in internal/rpc/reasoning.go — the wrapper moved; update sinkFuncs and this pin together", fn)
		}
	}

	// The table must register the production FQNs.
	for _, fqn := range []string{
		`"github.com/bhodgens/meept/internal/rpc.saveConfigAtomic"`,
		`"github.com/bhodgens/meept/internal/rpc.atomicWrite"`,
	} {
		if !strings.Contains(string(analyzerSrc), fqn) {
			t.Errorf("sinkFuncs missing production FQN %s — the //nolint:mutexio on the production persist call is dead suppression (RG-9/R2-3)", fqn)
		}
	}
}
