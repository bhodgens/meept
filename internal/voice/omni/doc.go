// Package omni is the provider-agnostic realtime-omni session seam for
// the voice sidecar (plan tree docs/plans/20261128-voice-omni-leg,
// master.md contract C-O1; owner decisions R1/R6/R7).
//
// ADAPTER LOCATION PIN (amendment A2): this package holds SHARED
// interface types ONLY — stdlib-only, importable by both the daemon and
// the voice child (the internal/voiceframe posture). Adapter
// IMPLEMENTATIONS live CHILD-SIDE (internal/voicechild/providers
// factories or cmd/meept-voice construction closures; providers imports
// voicechild, never the reverse). The router and director stay
// daemon-side.
//
// The event set is SEMANTIC (protocol-agnostic per amendment A1): each
// vendor adapter maps its protocol onto it — Gemini Live and DashScope
// Qwen-Omni realtime are the two co-targets (frozen wire contracts:
// docs/research/gemini-live-wire.md, docs/research/qwen-omni-realtime-wire.md).
//
// The contract types landed with tree leaf 01/01. The gate tests in this
// package (omni_gate_test.go, imports_gate_test.go) are PIN-ONLY:
// untagged, they run in every `go test` / make target, and any edit
// that drifts from the frozen C-O1/C-O2 shapes fails the gate — the
// implementation must match the gate, never the reverse.
package omni
