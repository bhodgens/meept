// Package harden_security holds the G-SEC gate pins for the
// review-hardening tree (findings E/F/G): send_message seed confirmation,
// AllowedUIDs accept-path rejection, and the injection quarantine tier.
//
// The gate tests carry `//go:build e2e && harden_security_pending` and are
// intentionally excluded from the default e2e sweep until leaves 07/08/09
// land; each impl leaf lifts only the `&& harden_security_pending` token.
// This doc.go keeps the package loadable for the pre-commit analyzers.
package harden_security
