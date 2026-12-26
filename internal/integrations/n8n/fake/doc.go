// Package fake is an in-process test double for n8n's instance-level MCP
// server (docs/plans/20261224-n8n-promotion/master.md contract C2): an
// httptest JSON-RPC endpoint at /mcp-server/http that speaks n8n's MCP
// dialect with real workflow state (create/test/publish/unpublish/archive
// lifecycle, versions, publication status, credentials).
//
// This package has ZERO non-test imports of package n8n — it compiles and
// tests standalone so leaf 02 could be built before leaf 01 existed.
//
// # MCP-only boundary
//
// The fake models ONLY the MCP server surface (leaf doc trap 4):
// update_workflow is partial-operations only (n8n >= 2.20.0 semantics,
// mcp-tools-reference.md:1199-1205) and the MCP path NEVER auto-publishes:
// an update to a published workflow changes the draft version (new
// versionId) but leaves activeVersionId and the live publication untouched.
// The REST "publishIfActive" re-publish behavior is out of scope here —
// any future REST client gets its own double; do not extend this fake to
// fake it.
//
// # The six fidelity traps (each pinned by a named test)
//
//  1. create_workflow_from_code validates SDK code, auto-assigns seeded
//     credentials (autoAssignedCredentials), SETS availableInMCP=true on
//     the stored workflow (mcp-tools-reference.md:1188), records a draft
//     versionId, and does NOT publish (activeVersionId stays null).
//     TestCredsTrap1 (plus the create block of TestLifecycle).
//  2. test_workflow pins trigger/credential/httpRequest nodes (serves pin
//     data), executes the others, returns nodeResults statuses, honors the
//     timeout parameter (mcp-tools-reference.md:168-210).
//     TestTrap2.
//  3. publish_workflow accepts versionId and models async activation:
//     publicationStatus "in_progress" -> "published" after
//     Options.PublishActivationPolls get_workflow_details polls (default
//     0 = immediate); activeVersionId is set on publish either way
//     (mcp-tools-reference.md:244-275).
//     TestTrap3.
//  4. update_workflow is partial ops only, atomic, creates a new draft
//     version, never auto-publishes (trap 4 above).
//     TestTrap4.
//  5. Tool-level error results use the exact documented strings: unknown
//     workflow id, "Workflow is not active and cannot be executed"
//     (quoted on the official n8n Call n8n Workflow Tool doc page; see
//     NotActiveExecuteMessage in server.go for the full citation), and the
//     verbatim protected-mode message (mcp-tools-reference.md:7) for every
//     tool lacking readOnlyHint, with the documented execute_workflow
//     production-mode exception.
//     TestErrorsTrap5 (subtests unknown_workflow_id,
//     production_execute_requires_active, protected_mode_blocks_non_read_only_tools).
//  6. GET /healthz returns {"status":"ok"}; SetDown(true) keeps the
//     listener up but answers 503 for healthz AND tools/call, matching a
//     host that is up-but-broken so the breaker's transient path is the
//     same as production (leaf doc Notes).
//     TestDownMode and TestHealthz.
//
// # Error envelope shape
//
// Tool-level failures return a JSON-RPC result with isError=true and
// content[0].text holding a JSON object {"error": "<message>",
// "errorCode": "<code>", ...} — the exact documented message appears
// verbatim as the value of "error". The errorCode is a fake design choice
// (the spec fixes only that create/update carry an errorCode field,
// mcp-tools-reference.md:1181, 1274): "HTTP_403" for protected-mode
// blocks, "HTTP_404" for unknown ids, "HTTP_400" for state violations,
// "VALIDATION_FAILED" for code/param validation. Success results carry the
// payload JSON in BOTH content[0].text and structuredContent.
//
// The fake's readOnlyHint classification (returned in tools/list
// annotations, drives trap 5 gating) is a fake design choice:
// search_workflows, get_workflow_details, get_workflow_execution and
// prepare_workflow_pin_data are read-only; test_workflow and every
// mutating tool are not.
//
// # search_workflows filter fidelity
//
// Enforced filters (mcp-tools-reference.md:19-26): query, projectId,
// tags (AND semantics), availableInMCP, plus the limit cap. folderId and
// includeSubfolders are UNSUPPORTED BY THE FAKE — folders are not modeled
// anywhere (StoredWorkflow has no folder field), so a folderId filter is
// accepted but ignored and search returns everything. Likewise the create
// result omits targetFolder (mcp-tools-reference.md:1178) rather than
// faking one; skippedGroups is emitted as an always-empty array because
// the fake's SDK parser never drops a group.
//
// # Required-parameter rejections
//
// The fake mirrors n8n param validation for the required fields the spec
// tables pin: workflowId on get_workflow_details/execute/test/publish/
// unpublish/archive/update/get_workflow_execution, executionId on
// get_workflow_execution (mcp-tools-reference.md:546), and pinData on
// test_workflow (mcp-tools-reference.md:181) — each missing param yields
// "Missing required parameter: <name>". execute_workflow additionally
// applies the triggerNodeName selection rules minimally
// (mcp-tools-reference.md:128, 162-163): an unknown name or an ambiguous
// / input-requiring trigger set errors listing the available trigger
// names; trigger payloads themselves are not modeled.
package fake
