//go:build gate_pending

package mapany_test

import (
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/tools/analyzers/mapany/mapany"
	"golang.org/x/tools/go/analysis/analysistest"
)

func TestMapany_RatchetBaseline(t *testing.T) {
	_ = mapany.Analyzer.Flags.Set("seampkgs", "github.com/bhodgens/meept/internal/rpc")
	baseline := filepath.Join(analysistest.TestData(), "baseline.txt")
	_ = mapany.Analyzer.Flags.Set("baseline", baseline)
	analysistest.Run(t, analysistest.TestData(), mapany.Analyzer, "github.com/bhodgens/meept/internal/rpc")
}
