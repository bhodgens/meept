package mutexio

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

func TestAnalyzer(t *testing.T) {
	testdata := analysistest.TestData()
	analysistest.Run(t, testdata, Analyzer, "bad")
	analysistest.Run(t, testdata, Analyzer, "clean")
	// github.com/bhodgens/meept/internal/rpc (RG-9/R2-3): the fixture at
	// testdata/src/github.com/bhodgens/meept/internal/rpc resolves under
	// the GOPATH loader to FQNs sharing the production package path, so
	// this run proves the production package path in sinkFuncs actually
	// produces diagnostics — under-lock probes flag, the outside-lock
	// probe stays silent, and the //nolint:mutexio shape is honored.
	analysistest.Run(t, testdata, Analyzer,
		"github.com/bhodgens/meept/internal/rpc")
}
