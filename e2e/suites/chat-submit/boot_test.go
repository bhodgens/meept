//go:build e2e

package chatsubmit

import (
	"crypto/tls"
	"testing"

	"github.com/bhodgens/meept/e2e/harness"
)

// insecureTLS returns the transport config for talking to the scratch
// daemon's self-signed TLS listener.
func insecureTLS() *tls.Config {
	return &tls.Config{InsecureSkipVerify: true} //nolint:gosec // self-signed scratch cert
}

// start wraps harness.Start for local naming.
//lint:ignore U1000 -- suite helper convention: kept for scenario variants
func start(t *testing.T) *harness.Stack {
	t.Helper()
	return harness.Start(t)
}
