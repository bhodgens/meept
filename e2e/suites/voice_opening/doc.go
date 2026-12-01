// Package voice_opening is the hermetic e2e suite for opening-line prewarm,
// opening-branch playback, and the inbound answer hold (plan tree
// docs/plans/20261130-voice-opening-prewarm).
//
// The scenario files carry `e2e && opening_pending` until the implementation
// leaves land their symbols. This file keeps the package loadable for the
// repo's static analyzers (staticcheck U1000 runs with -tags=test,e2e,mage and
// treats a fully excluded package as a hard failure) while the gate is RED.
package voice_opening
