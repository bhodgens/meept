// Package opening is the pre-call opening-line composer for the voice
// sidecar (plan 20261130-voice-opening-prewarm, Contract CP5).
//
// The composer turns one employee's persona, call goal and caller context
// into a small set of speakable opening lines. It performs ONE
// non-streaming completion with tools off; it is not a turn (no
// transcript rows, no metrics row, no semantic-cache put). NormalizeLine is
// applied once inside the composer so the render path and the say path
// hash the same bytes through clipstore.ClipKey.
//
// This file carries NO implementation: the 00T unit-test gate
// (compose_gate_test.go) is the only file with content, and it compiles
// under the opening_pending build tag until the implementation leaf lands.
// The package clause exists so `go list ./...` and `go build ./...`
// resolve the directory meanwhile.
package opening
