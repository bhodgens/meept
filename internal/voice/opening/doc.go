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
// Files: compose.go (types + LLMComposer), prompt.go (prompt builder),
// normalize.go (NormalizeLine + word-boundary truncation). The gate tests
// live in compose_gate_test.go.
package opening
