//go:build e2e

package chatsubmit

import (
	"crypto/tls"
)

// insecureTLS returns the transport config for talking to the scratch
// daemon's self-signed TLS listener.
func insecureTLS() *tls.Config {
	return &tls.Config{InsecureSkipVerify: true} //nolint:gosec // self-signed scratch cert
}
