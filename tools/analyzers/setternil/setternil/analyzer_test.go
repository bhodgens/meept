//go:build gate_pending

package setternil_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/bhodgens/meept/tools/analyzers/setternil/setternil"
)

func TestSettersNilGuard(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), setternil.Analyzer, "setterfix")
}
