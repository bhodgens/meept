// Package mission_reopen holds the T-G3 gate pins for the
// mission-control-foundation C4 contract (completed -> executing reopen
// edge, Task.Reopen, goal.reopen RPC, verifier EffectiveModel tier
// default). The gate tests carried `//go:build e2e &&
// mission_reopen_pending`; both halves lifted the token when leaves 06/07
// landed, so the suite runs under the bare `e2e` tag. This doc.go keeps the
// package loadable for the pre-commit analyzer lane.
package mission_reopen
