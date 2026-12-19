// Package mission_wiring holds the T-G4 gate pins for mission-control-
// foundation contract C5 (wiring closes: Registry.ExecuteWithRetry caller,
// MCP health respawn knob, RecordError production writers, compress.saved
// publisher). The gate tests carry `//go:build e2e &&
// mission_wiring_pending` and lift that token as leaves 08-11 land.
// This doc.go keeps the package loadable for the pre-commit analyzers.
package mission_wiring
