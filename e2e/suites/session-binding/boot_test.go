//go:build e2e

package sessionbinding

import (
	"testing"

	"github.com/bhodgens/meept/e2e/harness"
)

// start wraps harness.Start for local naming.
//lint:ignore U1000 -- suite helper convention: kept for scenario variants
func start(t *testing.T) *harness.Stack {
	t.Helper()
	return harness.Start(t)
}
