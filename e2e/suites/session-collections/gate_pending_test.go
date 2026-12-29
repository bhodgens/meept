//go:build e2e

// Package session_collections_test holds the hermetic e2e suite for session
// collections and the global aging policy (plans/20261228-collections).
//
// The gate test files carry the extra `collections_pending` build tag until
// the backend implementation leaves land; the orchestrator lifts that tag at
// backend integration. This file keeps the package loadable (and analyzable
// by the pre-commit unused-code gate) while the gate is pending.
package session_collections_test

import "testing"

func TestSessionCollectionsGatePending(t *testing.T) {
	t.Skip("session-collections gate pending implementation (collections_pending build tag)")
}
