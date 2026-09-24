//go:build e2e

package rpcping

import (
	"testing"

	"github.com/bhodgens/meept/e2e/harness"
)

// start wraps harness.Start for local naming.
func start(t *testing.T) *harness.Stack {
	t.Helper()
	return harness.Start(t)
}
