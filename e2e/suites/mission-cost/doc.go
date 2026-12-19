// Package mission_cost holds the T-G1 gate pins for the
// mission-control-foundation C1/C2 cost contracts.
//
// The gate tests themselves carry `//go:build e2e && mission_cost_pending`
// and are intentionally non-compiling until foundation leaves 01-03 land
// C1/C2; the impl leaves lift only the `&& mission_cost_pending` token.
// This doc.go keeps the package loadable for the pre-commit analyzers.
package mission_cost
