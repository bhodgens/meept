// Package harden_durability holds the G-DUR gate pins for the
// 2026-12-18 review-hardening tree: HI-2 (daemon.allow_in_memory /
// DegradedPersistence / status "persistence":"degraded" — findings B,
// leaves 04) and audit chain retention (finding H — prune via
// auditlog.Store.Prune with a chain_checkpoint bridge, leaf 05).
//
// The gate tests themselves carry `//go:build e2e && harden_durability_pending`
// and are intentionally excluded from the default e2e sweep until leaves
// 04/05 land; the impl leaves lift only the `&& harden_durability_pending`
// token. T1/T2 (degraded boot) are behavior-assertion RED — today's boot
// silently falls back to the in-memory store and the status payload has no
// persistence field. T3 (retention) is compile-RED — auditlog.Prune /
// RetentionPolicy do not exist yet. This doc.go keeps the package loadable
// for the pre-commit analyzers.
package harden_durability
