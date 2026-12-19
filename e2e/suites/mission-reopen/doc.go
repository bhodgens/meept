// Package mission_reopen holds the T-G3 gate pins for the
// mission-control-foundation C4 contract (completed -> executing reopen
// edge, Task.Reopen, goal.reopen RPC, verifier EffectiveModel tier
// default). The gate tests carry `//go:build e2e && mission_reopen_pending`
// and lift that token when leaves 06/07 land. This doc.go keeps the
// package loadable for the pre-commit analyzer lane.
package mission_reopen
