// Package mission_goals holds the T-G2 gate pins for the
// mission-control-foundation C3 goal API contracts (goal.pause /
// goal.resume / goal.cancel control handlers and the goal.graph join
// endpoint).
//
// The gate tests themselves carry `//go:build e2e && mission_goals_pending`
// and are intentionally excluded from the default e2e sweep until
// foundation leaves 04/05 land C3; the impl leaves lift only the
// `&& mission_goals_pending` token. This doc.go keeps the package loadable
// for the pre-commit analyzers.
package mission_goals
