# Fake n8n MCP Server - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. This is a
> test-support package; its "tests" are the conformance assertions proving
> it behaves per the documented wire contract. Do NOT commit.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** `internal/integrations/n8n/fake`: an in-process httptest
  server speaking n8n's instance-MCP JSON-RPC dialect with real workflow
  state (create/test/publish/unpublish/archive lifecycle, versions).
- **Dependencies:** none (contracts C2/C4 only — no import of leaf 01)
- **Estimated Context:** 40K
- **Budget:** wall 25m | tool calls 80 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

The single test double every engine leaf drives against. Fidelity
requirements (each is a trap we found in research — the fake MUST model
them):
1. `create_workflow_from_code`: validates, assigns fake credentials from
   its seeded set (returns autoAssignedCredentials), SETS availableInMCP
   true on the stored workflow, records draft `versionId`, does NOT
   publish (activeVersionId stays null).
2. `test_workflow`: pins trigger/credential/httpRequest nodes, executes
   others; returns nodeResults with statuses; honors timeout param.
3. `publish_workflow`: accepts versionId; transitions
   publicationStatus in_progress -> published after N polls (model async
   activation; N configurable, default 0); sets activeVersionId.
4. `update_workflow`: partial ops; if the workflow is published AND the
   call is NOT modeling publishIfActive semantics — MCP update never
   auto-publishes; but the fake ALSO exposes `RESTUpdatePublishedRepublish`
   behavior flag for a future REST client? NO — out of scope; document
   the MCP-only boundary in doc.go.
5. Tool-level error results: unknown workflow id, unpublished production
   execute (error string "Workflow is not active and cannot be
   executed"), protected-mode flag flips every non-readOnlyHint tool to
   the exact block message (spec ref line 7).
6. Healthz endpoint `GET /healthz` -> {"status":"ok"} ; plus
   `SetDown(bool)` to simulate an unreachable instance (listener stays,
   returns 503 — breaker treats 5xx as transient).

## Context

- Wire shapes: docs/plans/n8n-spec-refs/mcp-tools-reference.md (params +
  output tables are the fake's schema source — copy field names exactly).
- initialize handshake per C2.
- Keep state in maps under a mutex; no persistence; each fake instance is
  one test's world.

## Verified Anchors

- mcp-tools-reference.md:1188 (create auto-sets availableInMCP — trap 1)
- mcp-tools-reference.md:1139-1146 (execute production requires published)
- mcp-tools-reference.md:7 (protected block message, exact string)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
package fake
type Server struct { ... }
func New(t *testing.T, opts Options) *Server   // starts httptest, Cleanup registers
func (s *Server) URL() string                  // http://127.0.0.1:PORT  (BaseURL for C1)
func (s *Server) SetDown(bool)
func (s *Server) SeedCredential(name, credType string) string // returns id
func (s *Server) Workflows() map[string]*StoredWorkflow       // test assertions
func (s *Server) Options struct { Protected bool; PublishActivationPolls int; FailCreate error-injection func }
```

### What This Leaf Consumes

- [C2] - exact tool names + result envelope (content[0].text JSON).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | JSON-RPC shell + initialize | Create: internal/integrations/n8n/fake/server.go | `go test ./internal/integrations/n8n/fake/ -run Initialize` | package exists fail | handshake case green | Given initialize request; When posted; Then result with protocolVersion + tools/list returns the 11 C2 tool names |
| T2 | Workflow state machine | Create: fake/workflow.go | `go test ./internal/integrations/n8n/fake/ -run Lifecycle` | missing | create->test->publish(polls)->unpublish->archive matrix green | per traps 1-3 |
| T3 | Credential seeding + autoassign | Create: fake/creds.go | `... -run Creds` | missing | create with an http-request node + seeded cred yields autoAssignedCredentials entry; unseeded type yields note-only skip | per trap 1/5 |
| T4 | Error results + protected mode | Modify: server.go | `... -run Errors` | missing | unknown-id, not-active production exec (exact doc string), protected-mode block message verbatim | per trap 5 |
| T5 | Down mode + healthz | Modify: server.go | `... -run Down` | missing | SetDown(true) -> healthz 503 + tools/call 503; SetDown(false) recovers | per trap 6 |
| T6 | Conformance test vs raw wire | Create: fake/conformance_test.go | full fake suite | missing | table replays 6 doc example payloads (create/test/publish inputs) through the fake, asserts output field presence | Given doc examples; When served; Then C1 struct decode works (import n8n types in test) |

## Self-Verification Checklist

- [ ] All six traps have a named test
- [ ] No dependency on package n8n except in _test files
- [ ] t.Cleanup stops the server; no goroutine leak (race detector: run `go test -race`)
- [ ] doc.go states MCP-only boundary + doc-line citations per trap
**DO NOT COMMIT.**

## Completion Report Format

1. **Files touched** 2. **Verify output** (incl. -race run) 3. **Deviations**

## Review Checklist (For Review Agent)

- [ ] Field names diff against the doc tables (fidelity is the whole point)
- [ ] protected-mode string byte-equal to spec ref line 7 message
- [ ] Publish polls semantics match C1's *PublicationStatus fallback note
- [ ] No flakiness: all sleeps replaced by poll loops with deadlines

## Notes

- 503-when-down (not close the listener) keeps the breaker's transport-
  failure path identical to a real host that's up-but-broken; leaf 03
  additionally tests connection-refused via an unstarted httptest URL.
