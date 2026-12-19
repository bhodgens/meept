// Package harden_routing holds the G-RTS gate pins for the
// review-hardening tree: HI-4 (StateBlocked task state), HI-5
// (queue.hard_claims), finding J (vllm/llama-server first-class
// providers), and finding K (llm.unrated_policy).
//
// The gate tests carry `//go:build e2e && harden_routing_pending` and are
// excluded from the default e2e sweep until leaves 10/11/12/13 land; each
// impl leaf lifts only the `&& harden_routing_pending` token. This doc.go
// keeps the package loadable for the pre-commit analyzers.
package harden_routing
