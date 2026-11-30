// Package haru is the provider-agnostic duplex-engine seam for the
// voice sidecar's Haru leg (plan tree docs/plans/20261129-haru-voice-leg,
// master.md contract CH3; owner decisions R1/R6).
//
// ADAPTER LOCATION PIN (A2, mirroring internal/voice/omni/doc.go): this
// package holds SHARED interface types ONLY — stdlib + coder/websocket,
// importable by both the daemon and the voice child (the
// internal/voiceframe posture). Adapter IMPLEMENTATIONS mount CHILD-SIDE
// via cmd/meept-voice construction closures (the omni_leg.go
// omniSessionFactory mount contract; providers imports voicechild,
// never the reverse). The registry inverts construction: consumers
// (leaf 04's leg switch) resolve "speechcpp" through Lookup instead of
// importing any concrete adapter type.
//
// The event set is SEMANTIC (protocol-agnostic per the omni A1
// discipline): the speechcpp adapter maps Contract CA wire messages
// onto it — never the reverse. CA wire truth is frozen from the spike
// and lives as the executable spec in internal/voicechild/
// haru_fake_test.go (flat start, 16k feed native, text-ahead events,
// one conversation per server).
//
// This package owns NO goroutines beyond each session's read pump;
// process lifecycle (spawn/pool) belongs to leaf 03
// (internal/voicechild/providers/haru_engine.go). The CH3 type block
// lands with leaf 02; the leg wiring lands with leaf 04.
package haru
