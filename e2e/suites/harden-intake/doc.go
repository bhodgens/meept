// Package harden_intake holds the G-INTK gate pins for the
// review-hardening tree HI-6 (leaf 15): the exported Poller seam,
// config intake.sources, and the webhook intake source feeding
// Projector.EnsureProjectionWithSteps with event_id dedupe.
//
// The gate tests carry `//go:build e2e`; the `&& harden_intake_pending`
// token was lifted by leaf 15 (intake.WebhookSource/NewWebhookSource/
// WebhookEvent + config.IntakeSource + IntakeConfig.Sources with
// per-kind ValidateEnabled now ship). TestPollerSeam_Webhook pins the
// push source satisfying intake.Poller with source-seam event_id
// dedupe; TestPollerSeam_Registry pins the intake.sources config shape.
// This doc.go keeps the package loadable for the pre-commit analyzers.
package harden_intake
