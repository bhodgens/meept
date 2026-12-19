// Package harden_routing holds the G-RTS gate pins for the
// review-hardening tree: HI-4 (StateBlocked task state), HI-5
// (queue.hard_claims), finding J (vllm/llama-server first-class
// providers), and finding K (llm.unrated_policy).
//
// The gates shipped under `//go:build e2e && harden_routing_pending` until
// leaves 10/11/12/13 landed; each impl leaf lifted only the
// `&& harden_routing_pending` token from its own gate file, and all four
// are now plain `e2e` — the suite runs in the default e2e sweep. This
// doc.go keeps the package loadable for the pre-commit analyzers.
package harden_routing
