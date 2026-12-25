// Package n8n is a typed Go client over n8n's built-in instance-level MCP
// server (endpoint {BaseURL}/mcp-server/http, JSON-RPC 2.0 over streamable
// HTTP with Bearer personal-access-token auth).
//
// It implements the frozen contracts from
// docs/plans/20261224-n8n-promotion/master.md:
//   - C1: Config / NewClient / APIError + the eleven typed methods
//   - C2: MCP wire contract (headers, initialize sequence, result
//     envelope: tool payload is JSON in result.content[0].text, fallback
//     result.structuredContent). Tool names, params, and result fields are
//     verbatim from docs/plans/n8n-spec-refs/mcp-tools-reference.md.
//   - C7: error classification — APIError.IsTransient (transient:
//     TRANSPORT, breaker_open, HTTP_429/500/502/503/504 or a wrapped
//     context.DeadlineExceeded; everything else TERMINAL).
//
// Framing decision (leaf 01-client Notes): the package uses a small
// PRIVATE JSON-RPC codec (rpc.go) rather than reusing
// internal/tools/mcp/transport.HTTPTransport. Reasons: (1) that transport
// enforces SSRF blocking of private/loopback addresses by default, which
// is wrong for this daemon-internal client whose configured host is
// routinely a LAN address (the n8n CT) and breaks httptest servers unless
// a test-only SetAllowPrivateRanges escape is used; (2) its error strings
// embed raw response bodies from a different failure taxonomy; (3) it
// implements the older 2024-11-05 protocol constants, while C2 pins
// MCP-Protocol-Version: 2025-03-26. The request/response framing here
// mirrors that file's style (see internal/tools/mcp/transport/http.go
// Send/parseSSEResponse, cited per leaf Verified Anchors).
//
// SSE handling: some n8n deployments reply text/event-stream even for a
// single response. When the response Content-Type is SSE, rpc.go reads
// data: lines until one carries the JSON-RPC response with the matching
// request id, then stops reading (leaf 01-client Context).
//
// Statelessness: one stateless http.Client per Client instance; each call
// is an independent POST (n8n's MCP HTTP endpoint is stateless per
// request). The only held state is the initialize-handshake flag, an
// optional Mcp-Session-Id echo, and the request-id counter. Close() is
// provided to release idle connections.
//
// Token safety: the bearer token is written only into the Authorization
// header of outgoing requests; it never appears in any error string.
//
// The fail-open breaker (C3) is intentionally NOT in this package's
// client.go/rpc.go — leaf 03-breaker owns breaker.go and wraps these
// methods.
package n8n
