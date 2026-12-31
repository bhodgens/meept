// Package setupcli holds the `meept setup` CLI e2e suite (C4/03).
//
// The gate tests carry `//go:build e2e && setup_cli_pending` and are
// excluded from the default e2e sweep until the 01-setup-command leaf
// lands; the impl leaf lifts only the `&& setup_cli_pending` token. This
// doc.go keeps the package loadable for static analyzers meanwhile.
//
// Coverage: non-interactive local setup (models.json5 + setup.json5 +
// ok:true JSON, no secret echoed), the `setup models` section re-run
// (single changed model-default step), the hosted.meept.dev client option
// (cloud.url in state + URL in output), and re-run idempotency (second
// identical run reports every step noop).
package setupcli
