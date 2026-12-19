// Package overwatch_apis holds the T-G1 gate pins for the overwatch-tab
// backend API contracts OW-C1 (project.missions, leaf 01) and OW-C2
// (attention.list, leaf 02) from plans/20261218-overwatch-tab/master.md.
//
// The gate tests originally carried `//go:build e2e &&
// overwatch_apis_pending` and were excluded from the default e2e sweep
// until leaves 01/02 registered the handlers; both impl leaves lifted the
// `&& overwatch_apis_pending` token once green (master.md A1). This
// doc.go keeps the package loadable for the pre-commit analyzers.
//
// Seam: behavior-at-the-socket over the hermetic scratch daemon
// (harness.Start + harness.DialRPC), seeding through existing surfaces
// only: project.register / agents.create / agents.goals.create RPC, and
// direct SQL into the sandbox plans.db / tasks.db / metrics.db (the
// mission-goals gate-suite idiom).
//
// RED: project.missions and attention.list are not registered, so every
// pinned call lands as JSON-RPC error -32601 "method not found: <method>".
package overwatch_apis
