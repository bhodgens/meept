// Package harden_intake holds the G-INTK gate pins for the
// review-hardening tree HI-6 (leaf 15): the exported Poller seam,
// config intake.sources, and the webhook intake source feeding
// Projector.EnsureProjectionWithSteps with event_id dedupe.
//
// The gate tests carry `//go:build e2e && harden_intake_pending` and are
// excluded from the default e2e sweep until leaf 15 lands; it lifts only
// the `&& harden_intake_pending` token. This doc.go keeps the package
// loadable for the pre-commit analyzers.
package harden_intake
