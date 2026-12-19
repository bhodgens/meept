// Package harden_durability holds the G-DUR gate pins for the
// 2026-12-18 review-hardening tree: HI-2 (daemon.allow_in_memory /
// DegradedPersistence / status "persistence":"degraded" — findings B,
// leaves 04) and audit chain retention (finding H — prune via
// auditlog.Store.Prune with a chain_checkpoint bridge, leaf 05).
//
// The gate tests carry `//go:build e2e`; the `&& harden_durability_pending`
// token was lifted by the impl leaves (05 for T3/retention, 04 for the
// T1/T2 degraded-boot pins). T1 (refuse-boot) asserts the daemon exits
// non-zero when <data_dir>/sessions.db cannot be opened and
// daemon.allow_in_memory is false (the shipped default); T2
// (SurfacesStatus) asserts the RPC status payload carries
// "persistence":"degraded" on the explicit allow_in_memory=true degraded
// boot. T3 (retention) covers auditlog.Store.Prune. This doc.go keeps the
// package loadable for the pre-commit analyzers.
package harden_durability
