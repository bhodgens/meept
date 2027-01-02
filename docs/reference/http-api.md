# HTTP API Reference

The Meept HTTP API exposes full platform functionality over REST for web/remote clients while preserving the existing RPC transport for CLI/TUI.

## Base URL

```
http://localhost:8081
```

## Authentication

API key authentication is available but disabled by default for local development. To enable:

1. Set `require_auth: true` in your HTTP server config
2. Configure API keys via the `api_keys` list

When enabled, include the API key in the Authorization header:

```bash
curl -H "Authorization: Bearer YOUR_API_KEY" http://localhost:8081/api/v1/chat
```

**First-run pairing** (arms only when `require_auth` is on with no explicit
`api_keys` and no auth store — see `internal/comm/http/pairing.go`):

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/pair/status` | Report whether pairing is armed (loopback, or remote when `transport.http.allow_remote_pairing` is on) |
| POST | `/api/v1/pair/exchange` | Exchange the single-use console-printed code for the dev key (one time; same loopback/`allow_remote_pairing` gate, returns `cert_sha256`) |

Multi-user (`AuthStore != nil`) installs keep `/api/v1/pair/*` unwired; their
pairing surface is `/api/v1/setup/pair/code` + `/api/v1/setup/pair/exchange`
(device keys minted in the auth store), which shares the same
`transport.http.allow_remote_pairing` allow-request predicate.

## Endpoints

### Health

| Method | Path | Description |
|--------|------|-------------|
| GET | `/health` | Health check |
| GET | `/api/v1/health` | Health check (versioned) |

### Capabilities

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/capabilities` | Per-tool availability for the GUI tools directory. No request body and no query parameters: the answer is the daemon's own live state. |

The daemon owns this answer (`internal/comm/http/capabilities.go`,
`handleCapabilities`). One row per GUI directory tool id, in directory order
(`memory`, `search`, `reflection`, `prompts`, `calendar`, `skills`, `metrics`,
`voice`, `users`, `kanban` — `kToolEntries` in
`ui/flutter_ui/lib/features/home/tools_dropdown.dart`; a Go test parses that
file and fails when the served id set and the directory drift):

```json
{"capabilities": [
  {"id": "memory", "state": "ready", "reason": "memory service available",
   "checked_at": "2026-12-30T20:49:07Z"},
  {"id": "kanban", "state": "needs_config",
   "reason": "kanban sidecar not reachable: dial tcp 127.0.0.1:8790: connect: connection refused",
   "checked_at": "2026-12-30T20:49:07Z"},
  {"id": "voice", "state": "unknown",
   "reason": "unknown: no capability probe",
   "checked_at": "2026-12-30T20:49:07Z"}
]}
```

| Field | Meaning |
|-------|---------|
| `id` | GUI directory tool id |
| `state` | `ready` \| `needs_config` \| `off` \| `unknown` (below) |
| `reason` | short machine-ish justification, rendered verbatim by the GUI |
| `checked_at` | when the probe pass that produced the row ran — not the request time |

The four states. `unknown` is a first-class state, never a softer `ready`: it
means no real check produced an answer, so the surface says nobody knows.

| State | Meaning |
|-------|---------|
| `ready` | A real check said the tool's dependencies answered. |
| `needs_config` | A real check said a dependency is off or absent: the tool's service is not wired (the same nil guard its handler uses for its `503`), or `[kanban]` is switched off / its sidecar is unreachable. |
| `off` | A real config flag disables the feature for this daemon. `multiuser.enabled = false` is the only `off` today (`users`). |
| `unknown` | No real check produced an answer: the daemon has no probe for the tool (`voice`), the config document could not be read or parsed (the two config-derived tools), or the probe pass panicked. |

Every non-`unknown` state comes from a check the daemon can actually perform:
service presence for `memory`, `search`, `reflection`, `prompts`, `skills`,
`calendar` and `metrics`; `[kanban].enabled` / `[kanban].sidecar_enabled` plus
a 400 ms-bounded TCP dial of `[kanban].sidecar_bind` for `kanban`; and
`multiuser.enabled` for `users`. `voice` has no daemon-side probe — the voice
page talks to a local sidecar socket, not a daemon service — so it is served
`unknown` with `reason: "unknown: no capability probe"`, and any directory id
the prober did not answer gets that same row: a state is never invented. An
unreadable or unparseable main config serves `users` and `kanban` as `unknown`
with `unknown: main config unreadable: <detail>` — never `ready`, which
contradicted the users panel rendering the same flag as default-off.

Refresh is stale-while-revalidate, not a blocking cache. The snapshot is
cached for **5 s** (`capabilityCacheTTL`) and refreshed by **one probe pass at
a time** (single-flight, `capabilitiesCached`): a fresh cache is served as-is;
an expired cache is served **immediately as last-good** while one background
pass refreshes it; only the first request after boot (no snapshot yet) runs a
pass inline, bounded at 3 s, with concurrent requests waiting on it. The pass
is detached from the triggering request (`context.WithoutCancel`), so a client
that hangs up mid-probe cannot cache a half-observed snapshot. A panicking
probe becomes an explicit all-`unknown` snapshot
(`unknown: capability probe panicked: ...`) and releases the single-flight
gate, so the endpoint cannot wedge. `checked_at` is the pass's own timestamp,
so a last-good answer is visibly stale rather than pretending to be current.
A burst of GUI opens therefore costs one pass.

The Flutter tools directory renders exactly these states
(`ui/flutter_ui/lib/features/tools/tools_availability.dart`): `ready` /
`needs config` / `off` / `unknown` per row plus the served reason, never a
colour-only signal. The client is a patient state machine over three sources:
a `404`/`405` means the endpoint is absent — a daemon that predates it — and
the client's own older probes (calendar `503`, `[kanban]` flags +
`listBoards`, `multiuser.enabled`) run as the fallback; a `5xx`, transport
error or malformed body keeps the **last known** states (rows marked stale)
rather than repainting every row `unknown`. Either way every tool the probes
have no signal for stays `unknown` — never `ready` by omission — and the
client state records which source produced the rendered answer.

**Example:**
```bash
curl http://localhost:8081/api/v1/capabilities
```

### Chat

| Method | Path | Description |
|--------|------|-------------|
| POST | `/api/v1/chat` | Send a chat message |
| POST | `/api/v1/chat/submit` | Submit a turn without waiting (async; result via WS/stream) |
| GET | `/api/v1/chat/stream` | SSE stream of tool/agent progress events |
| GET | `/api/v1/chat/queue/{id}` | Get queue status for a conversation |
| POST | `/api/v1/chat/with-agent` | Send a message with agent steering |
| POST | `/api/v1/chat/steer` | Steer the running turn for a conversation (convenience alias of `POST /api/v1/queue/steer`) |
| POST | `/api/v1/chat/steer-explicit` | Steer a specific session by explicit id |
| POST | `/api/v1/chat/followup` | Queue a follow-up message (convenience alias of `POST /api/v1/queue/followup`) |

**Example:**
```bash
curl -X POST http://localhost:8081/api/v1/chat \
  -H "Content-Type: application/json" \
  -d '{"message": "Hello", "conversation_id": "conv-123"}'
```

**Per-request model selection:**

The chat request body accepts an optional `model` field naming the model that
serves THIS turn — either a `provider/model-id` ref (e.g. `local/lfm-8b-q4`)
or a models.json5 alias name (e.g. `classifier`):

```bash
curl -X POST http://localhost:8081/api/v1/chat \
  -H "Content-Type: application/json" \
  -d '{"message": "Hello", "conversation_id": "conv-123", "model": "local/lfm-8b-q4"}'
```

The selection is one-shot for that turn and is never persisted to the config
(unlike `POST /api/v1/models/default`, which rewrites models.json5). It takes
the same precedence slot as a parsed user model directive:
**request model / user directive > alias resolution > default ordering**. An
unresolvable ref is logged and the turn falls back to the alias/default chain;
an absent field leaves behavior unchanged.

**Chat Stream (SSE):**
`GET /api/v1/chat/stream` returns a Server-Sent Events stream subscribing to `tool.execution.progress`, `agent.progress`, and `tool.execution.complete` bus topics. Includes a 15-second heartbeat.

**IMPORTANT: SSE and WebSocket use different payload schemas for progress events.** SSE subscribes to the legacy `agent.progress` topic, while WebSocket subscribes to the newer `agent.progress.synthesized` topic. See [Transport-Specific Progress Schemas](#transport-specific-progress-schemas) below for details.

```bash
curl -N http://localhost:8081/api/v1/chat/stream
```

### Transport-Specific Progress Schemas

The agent progress event uses **two different payload schemas** depending on the transport mechanism: SSE (Server-Sent Events) uses the legacy schema, while WebSocket uses the synthesized schema from the ProgressSynthesizer.

#### SSE Progress Format (legacy)

SSE subscribes to the `agent.progress` bus topic directly. Payloads use the original event structure emitted by the agent loop:

```json
{
  "conversation_id": "abc-123",
  "iteration": 3,
  "stage": "executing",
  "detail": "ReadFile",
  "token_count": 245
}
```

Fields:
- `conversation_id` - the conversation/session the event belongs to
- `iteration` - the agent loop iteration number
- `stage` - current stage (e.g., `executing`, `llm`, `complete`, `error`)
- `detail` - specific action or tool name
- `token_count` - tokens used in this step

#### WebSocket Progress Format (synthesized)

WebSocket subscribes to the `agent.progress.synthesized` bus topic via the ProgressSynthesizer. Payloads use a session-scoped, human-readable format designed for real-time UI display:

```json
{"type": "agent_progress", "session_id": "abc-123", "agent_id": "coder", "message": "coder: executing ReadFile (internal/file/read)", "tier": 1, "source_event": "tool_execution_start", "timestamp": "2026-06-15T10:30:00Z"}
```

Fields:
- `type` - always `"agent_progress"` to distinguish from other WebSocket message types
- `session_id` - the session the progress event belongs to
- `agent_id` - the agent performing the action (e.g., `dispatcher`, `coder`, `analyst`)
- `message` - human-readable description of current activity
- `tier` - verbosity level: `0` (quiet), `1` (normal), `2` (verbose)
- `source_event` - original event type that triggered this synthesis (e.g., `tool_execution_start`, `tool_execution_complete`, `llm_response`)
- `timestamp` - RFC 3339 timestamp of the event

#### Schema Comparison

| Aspect | SSE (legacy) | WebSocket (synthesized) |
|--------|-------------|------------------------|
| Bus topic | `agent.progress` | `agent.progress.synthesized` |
| Format source | AgentLoop direct emission | ProgressSynthesizer |
| Session identifier | `conversation_id` | `session_id` |
| Agent identity | Not included | `agent_id` |
| Human-readable message | No (structured fields only) | Yes (`message` field) |
| Verbosity control | No | Yes (`tier` field) |
| Timestamp | No | Yes (`timestamp` field) |

**Chat with Agent:**
```bash
curl -X POST http://localhost:8081/api/v1/chat/with-agent \
  -H "Content-Type: application/json" \
  -d '{"message": "Analyze this code", "conversation_id": "conv-123", "source": "analyst"}'
```

### Memory

| Method | Path | Description |
|--------|------|-------------|
| POST | `/api/v1/memory/query` | Search memories |
| GET | `/api/v1/memory/recent` | Get recent memories |
| POST | `/api/v1/memory/export` | Export memories |
| GET | `/api/v1/memory/facts` | List stored facts |
| POST | `/api/v1/memory/claims` | Retain an epistemic claim |
| POST | `/api/v1/memory/claims/{id}/promote` | Promote an auto-claim to confirmed |
| POST | `/api/v1/memory/claims/{id}/reject` | Reject an auto-claim |
| POST | `/api/v1/memory/decisions` | Retain an epistemic decision |
| POST | `/api/v1/memory/decisions/{id}/review` | Record a review on a decision |
| POST | `/api/v1/memory/predictions` | Retain an epistemic prediction |
| POST | `/api/v1/memory/predictions/{id}/resolve` | Mark a prediction resolved |
| POST | `/api/v1/memory/supersede` | Mark a memory superseded (two-phase confirm) |
| GET | `/api/v1/memory/canonical` | Find the canonical memory for a query |
| GET | `/api/v1/memory/review-queue` | Pending epistemic reviews (requires RPC wiring) |
| GET | `/api/v1/memory/auto-claims` | List auto-grade claims (requires RPC wiring) |
| POST | `/api/v1/memory/auto-claims/purge` | Purge auto-claims (requires RPC wiring) |

**Example:**
```bash
curl -X POST http://localhost:8081/api/v1/memory/query \
  -H "Content-Type: application/json" \
  -d '{"query": "project setup", "limit": 10}'
```

### Memory Vector

| Method | Path | Description |
|--------|------|-------------|
| POST | `/api/v1/memory/vector/search` | Semantic vector search over memories |
| POST | `/api/v1/memory/vector/store` | Store a memory vector entry |
| DELETE | `/api/v1/memory/vector/{id}` | Delete a memory vector entry by ID |
| GET | `/api/v1/memory/vector/stats` | Vector store statistics |

**Search:**
```bash
curl -X POST http://localhost:8081/api/v1/memory/vector/search \
  -H "Content-Type: application/json" \
  -d '{"query": "embedding query text", "limit": 10}'
```
Response: `{"results": [...]}`

**Store:**
```bash
curl -X POST http://localhost:8081/api/v1/memory/vector/store \
  -H "Content-Type: application/json" \
  -d '{"content": "memory text", "metadata": {"key": "value"}}'
```
Response: `{"status": "stored"}`

**Stats:**
```bash
curl http://localhost:8081/api/v1/memory/vector/stats
```

### Tasks

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/tasks` | List tasks (query params: `session_id`, `include_lineage`) |
| POST | `/api/v1/tasks` | Create task |
| GET | `/api/v1/tasks/{id}` | Get task by ID |
| PUT | `/api/v1/tasks/{id}` | Update task |
| DELETE | `/api/v1/tasks/{id}` | Delete task |
| POST | `/api/v1/tasks/{id}/cancel` | Cancel task |
| GET | `/api/v1/tasks/{id}/steps` | Get task steps |
| GET | `/api/v1/tasks/steps/{step_id}/tool-calls` | Per-step tool-call ledger (IC1) |
| POST | `/api/v1/tasks/{id}/link-session` | Link a task to a session |
| POST | `/api/v1/tasks/{id}/unlink-session` | Unlink a task from a session |

`GET /api/v1/tasks?session_id=<id>&include_lineage=true` unions tasks linked
to the session and its ancestor sessions (deduped, first occurrence wins);
`include_lineage` defaults to false and requires `session_id`. Task steps
carry `session_id` and `conversation_id` provenance keys.

**Step tool calls:**
```bash
curl http://localhost:8081/api/v1/tasks/steps/step-abc/tool-calls
```
Response: `{"step_id": "step-abc", "conversation_id": "conv-...", "calls":
[{"tool": "read_file", "args_summary": "path=internal/task/step.go",
"result_size": 4210, "duration_ms": 12, "timestamp": "2026-12-27T10:00:00Z"}],
"source": "step-conversation"}`. `calls` is always an array (empty when the
step recorded none); an unknown step — or one the caller's viewer cannot see —
answers 404. When the persisted ledger is empty and the step's conversation
resolves to a visible session, the handler falls back to that session's stored
tool calls (`result_size`/`duration_ms` = 0 for those). Full contract:
[docs/workflows/tasks-visualization.md](../workflows/tasks-visualization.md).

**Link Session:**
```bash
curl -X POST http://localhost:8081/api/v1/tasks/task-123/link-session \
  -H "Content-Type: application/json" \
  -d '{"session_id": "sess-456"}'
```
Response: `{"status": "linked"}`

**Unlink Session:**
```bash
curl -X POST http://localhost:8081/api/v1/tasks/task-123/unlink-session \
  -H "Content-Type: application/json" \
  -d '{"session_id": "sess-456"}'
```
Response: `{"status": "unlinked"}`

### Queue

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/queue/jobs` | List jobs |
| POST | `/api/v1/queue/jobs` | Enqueue job |
| GET | `/api/v1/queue/jobs/{id}` | Get job by ID |
| POST | `/api/v1/queue/jobs/{id}/claim` | Claim next job |
| POST | `/api/v1/queue/jobs/{id}/complete` | Complete job |
| POST | `/api/v1/queue/jobs/{id}/fail` | Fail job |
| POST | `/api/v1/queue/jobs/{id}/retry` | Retry job |
| GET | `/api/v1/queue/stats` | Queue statistics |
| POST | `/api/v1/queue/steer` | Steer a conversation (convenience alias) |
| POST | `/api/v1/queue/followup` | Send a follow-up message (convenience alias) |
| GET | `/api/v1/queue/status/{id}` | Get queue status for a conversation (convenience alias) |

**Steer:**
```bash
curl -X POST http://localhost:8081/api/v1/queue/steer \
  -H "Content-Type: application/json" \
  -d '{"message": "try a different approach", "conversation_id": "conv-123"}'
```
Response: `{"status": "queued"}`

**Follow-up:**
```bash
curl -X POST http://localhost:8081/api/v1/queue/followup \
  -H "Content-Type: application/json" \
  -d '{"message": "what about edge cases?", "conversation_id": "conv-123"}'
```
Response: `{"status": "queued"}`

### Sessions

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/sessions` | List sessions (each row carries `message_count`) |
| POST | `/api/v1/sessions` | Create session |
| GET | `/api/v1/sessions/most-recent` | Get the most recent session |
| GET | `/api/v1/sessions/{id}` | Get session |
| PATCH | `/api/v1/sessions/{id}` | Update session (e.g., toggle `archived`) |
| DELETE | `/api/v1/sessions/{id}` | Delete session |
| POST | `/api/v1/sessions/{id}/attach` | Attach to session |
| POST | `/api/v1/sessions/{id}/detach` | Detach from session |
| POST | `/api/v1/sessions/{id}/resume` | Resume a session |
| POST | `/api/v1/sessions/{id}/branch` | Branch to a point in the session tree |
| GET | `/api/v1/sessions/{id}/branches` | List branches for a session |
| POST | `/api/v1/sessions/{id}/fork` | Fork a session from a specific message |
| GET | `/api/v1/sessions/{id}/tree` | Get session tree structure |
| GET | `/api/v1/sessions/{id}/lineage` | Get session ancestors + children (`SessionRef` arrays) |
| GET | `/api/v1/sessions/{id}/export` | Export session as a `meept-session-v1` JSON attachment (`session-<id>.json`; 404 unknown) |
| GET | `/api/v1/sessions/{id}/messages` | Get session messages (query params: `offset`, `limit`) |
| POST | `/api/v1/sessions/{id}/compact` | Trigger compaction on a session |
| GET | `/api/v1/sessions/{id}/designation` | Get a session's designation status |
| POST | `/api/v1/sessions/{id}/acknowledge` | Acknowledge a designated session, clearing its designation |
| GET | `/api/v1/sessions/designated` | List designated sessions |
| PUT | `/api/v1/sessions/designated/{id}` | Acknowledge a designated session by id |
| GET | `/api/v1/sessions/{sid}/pending-changes` | List pending changes staged for human review in a session |

**List (session rows):**
```bash
curl http://localhost:8081/api/v1/sessions
```
Response: `{"sessions": [...], "count": N}`. Every row carries
`message_count` — the session's persisted message total (`COUNT(*)` over
`session_messages`, the same number the `/messages` endpoint reports as
`total`), projected server-side with one grouped aggregate for the whole
page so a client can paint a per-row count without a request per row. The
key is list-only: single-session payloads (`GET /api/v1/sessions/{id}`,
`POST /api/v1/sessions`) omit it rather than claim a false `0`; use the
`/messages` `total` there.

**Most Recent:**
```bash
curl http://localhost:8081/api/v1/sessions/most-recent
```

**Resume:**
```bash
curl -X POST http://localhost:8081/api/v1/sessions/sess-123/resume
```

**Branch:**
```bash
curl -X POST http://localhost:8081/api/v1/sessions/sess-123/branch \
  -H "Content-Type: application/json" \
  -d '{"target_message_id": 42}'
```

**Fork:**
```bash
curl -X POST http://localhost:8081/api/v1/sessions/sess-123/fork \
  -H "Content-Type: application/json" \
  -d '{"from_message_id": 42, "name": "experiment branch"}'
```
Response: `201 Created` with the new session object.

**Messages (paginated):**
```bash
curl "http://localhost:8081/api/v1/sessions/sess-123/messages?offset=0&limit=50"
```
Response: `{"messages": [...], "total": N}`

**Compact:**
```bash
curl -X POST http://localhost:8081/api/v1/sessions/sess-123/compact
```

**Archive (soft):**
```bash
curl -X PATCH http://localhost:8081/api/v1/sessions/sess-123 \
  -H "Content-Type: application/json" \
  -d '{"archived": true}'
```

Request body (`archived` is **required**; the decoder uses `DisallowUnknownFields()`, so unknown keys return `400`):

```json
{"archived": true}
```

| field | type | behavior |
|-------|------|----------|
| `archived` | `*bool` | **required**. `true` soft-archives; `false` restores. Omitting returns `400 Bad Request` with `{"error":"\"archived\" field is required"}`. |

Response: `204 No Content` with an empty body. The handler does not return the updated session JSON — re-fetch via `GET /api/v1/sessions/{id}` if you need the updated record. `404 Not Found` if the session id does not exist.

Archived sessions are preserved (no row deletion): messages, branches, embeddings, and FTS rows all remain. They continue to appear in `GET /api/v1/sessions` with `"archived": true` so clients can grey or sort them to the bottom. Hard delete via `DELETE /api/v1/sessions/{id}` removes all data regardless of archive state.

### Workers

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/workers` | List workers |
| GET | `/api/v1/workers/stats` | Worker statistics |
| POST | `/api/v1/workers` | Add worker |
| DELETE | `/api/v1/workers/{id}` | Remove worker |
| POST | `/api/v1/workers/scale` | Scale workers |

### Skills

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/skills` | List skills |
| GET | `/api/v1/skills/{slug}` | Get skill details |
| GET | `/api/v1/skills/{slug}/ui` | Get skill UI descriptor |
| POST | `/api/v1/skills/{slug}/execute` | Execute skill |
| GET | `/api/v1/skills/stats` | Skill usage statistics (requires RPC wiring) |
| GET | `/api/v1/skills/{slug}/history` | Skill execution history (requires RPC wiring) |
| POST | `/api/v1/skills/{slug}/archive` | Archive a skill (requires RPC wiring) |
| POST | `/api/v1/skills/{slug}/restore` | Restore an archived skill (requires RPC wiring) |
| POST | `/api/v1/skills/evolve` | Trigger the closed-loop skill evolution cycle (requires RPC wiring) |

**UI Descriptor:**
```bash
curl http://localhost:8081/api/v1/skills/my-skill/ui
```
Returns a UI descriptor object describing the skill's interface for frontend rendering.

### Self-Improve

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/selfimprove/status` | Get status |
| POST | `/api/v1/selfimprove/trigger` | Trigger improvement |
| POST | `/api/v1/selfimprove/analyze` | Analyze for improvements |
| POST | `/api/v1/selfimprove/generate` | Generate improvement |
| POST | `/api/v1/selfimprove/validate` | Validate improvement |
| POST | `/api/v1/selfimprove/apply` | Apply improvement |
| POST | `/api/v1/selfimprove/reject` | Reject improvement |

### Cache

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/cache/stats` | Cache statistics |
| POST | `/api/v1/cache/clear` | Clear cache |
| POST | `/api/v1/cache/invalidate` | Invalidate specific cache entries |
| GET | `/api/v1/cache/inspect` | Inspect cache entry by hash (query param: `hash`) |

**Invalidate:**
```bash
curl -X POST http://localhost:8081/api/v1/cache/invalidate \
  -H "Content-Type: application/json" \
  -d '{"keys": ["key1", "key2"]}'
```
Response: `{"status": "invalidated"}`

**Inspect:**
```bash
curl "http://localhost:8081/api/v1/cache/inspect?hash=abc123"
```

### Security

| Method | Path | Description |
|--------|------|-------------|
| POST | `/api/v1/security/check` | Check action security |

### Scheduler

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/scheduler/jobs` | List scheduled jobs |
| POST | `/api/v1/scheduler/jobs` | Add scheduled job |
| DELETE | `/api/v1/scheduler/jobs/{id}` | Remove scheduled job |
| POST | `/api/v1/scheduler/jobs/{id}/enable` | Enable a scheduled job |
| POST | `/api/v1/scheduler/jobs/{id}/pause` | Pause a scheduled job |
| POST | `/api/v1/scheduler/jobs/{id}/resume` | Resume a paused job |

### Bus

| Method | Path | Description |
|--------|------|-------------|
| POST | `/api/v1/bus/publish` | Publish message |
| POST | `/api/v1/bus/call` | Call an RPC method via the bus (requires RPC) |
| GET | `/api/v1/bus/stats` | Bus statistics |

**Bus Call (RPC proxy):**
```bash
curl -X POST http://localhost:8081/api/v1/bus/call \
  -H "Content-Type: application/json" \
  -d '{"method": "daemon.status", "params": {}}'
```
Response: `{"result": ...}` or `{"error": "..."}`

### Platform Control

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/daemon/status` | Get platform status |
| POST | `/api/v1/daemon/restart` | Restart platform |
| POST | `/api/v1/daemon/start` | Start platform |
| POST | `/api/v1/daemon/stop` | Stop platform |
| GET | `/api/v1/cluster/metrics` | Gossip-engine cluster metrics (empty object when no cluster is wired, stable shape) |

### Models

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/models` | List all configured models |
| GET | `/api/v1/models/providers` | List available model providers |
| GET | `/api/v1/models/default` | Get default model |
| POST | `/api/v1/models/default` | Set default model |
| DELETE | `/api/v1/models/{provider}/{model}` | Remove a model |
| GET | `/api/v1/models/credentials/{provider}` | Get credentials for a provider |
| POST | `/api/v1/models/credentials/{provider}` | Set credentials for a provider |
| DELETE | `/api/v1/models/credentials/{provider}` | Delete credentials for a provider |

**List Models:**
```bash
curl http://localhost:8081/api/v1/models
```
Response: `{"models": [...], "count": N}`

**Set Default:**
```bash
curl -X POST http://localhost:8081/api/v1/models/default \
  -H "Content-Type: application/json" \
  -d '{"provider": "openai", "model": "gpt-4"}'
```
Response: `{"status": "updated"}`

**Set Credential:**
```bash
curl -X POST http://localhost:8081/api/v1/models/credentials/openai \
  -H "Content-Type: application/json" \
  -d '{"api_key": "sk-..."}'
```
Response: `{"status": "updated"}`

### Runtime

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/runtime/status` | Get status of all runtime providers |
| GET | `/api/v1/runtime/status/{provider}` | Get status of a specific provider |
| POST | `/api/v1/runtime/start/{provider}` | Start a runtime provider |
| POST | `/api/v1/runtime/stop/{provider}` | Stop a runtime provider |
| POST | `/api/v1/runtime/restart/{provider}` | Restart a runtime provider |

Start, stop, and restart default to the `"local"` provider when not specified in the path.

**Start Provider:**
```bash
curl -X POST http://localhost:8081/api/v1/runtime/start/ollama
```
Response: `{"status": "started"}`

### Metrics

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/metrics/live` | Live metrics snapshot; with `?session=<id>` the response gains a per-session `cache` block `{cached_tokens, uncached_tokens, output_tokens, calls, hit_ratio}` (omitted without the param; `{}` when no metrics store) |
| GET | `/api/v1/metrics/historical` | Historical metrics (query params: `from`, `to`, `resolution`) |
| GET | `/api/v1/metrics/reviews` | Review-verdict aggregates (query params: `window`, `group_by`) |
| GET | `/api/v1/metrics/toolsets/{hash}` | Tool-schema blob by content hash: 200 `{hash, json, tool_count, created_at}`; 404 when unknown (content-addressed `tool_schema_blobs`, session-fidelity C-C3) |
| GET | `/api/v1/metrics/stream` | WebSocket/SSE metrics stream |
| GET | `/api/v1/metrics/rate-limits` | Rate limit summary |
| GET | `/api/v1/metrics/firewall` | Context firewall stats |

**Rate Limits:**
```bash
curl http://localhost:8081/api/v1/metrics/rate-limits
```

**Firewall Stats:**
```bash
curl http://localhost:8081/api/v1/metrics/firewall
```
Returns counters for summarization failures, dropped messages, compaction events, and tokens saved.

### Configuration

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/config/main` | Get main daemon config (`meept.json5`): `{path, content, writable}` (loopback clients only, or non-loopback with `transport.http.allow_remote_config` on AND a validated credential context) |
| POST | `/api/v1/config/main` | Save main daemon config (loopback clients only, or non-loopback with `transport.http.allow_remote_config` on AND a validated credential context) |
| GET | `/api/v1/config/client` | Get client config |
| POST | `/api/v1/config/client` | Save client config (full replace) |
| PATCH | `/api/v1/config/client` | Merge-patch client config (RFC 7396) |
| GET | `/api/v1/config/models` | Get models config (raw JSON5 text) |
| POST | `/api/v1/config/models` | Save models config (raw text; triggers the models runtime reload) |
| GET | `/api/v1/config/models/structured` | Structured models view: `slots`, `aliases`, `providers` with per-model `model_meta` (`context_limit`, `context_source`, `max_output`) |
| PUT | `/api/v1/config/models/structured` | Apply slot changes and alias upserts/deletes (`null` deletes an alias) to the user `models.json5`; triggers the models runtime reload; 400 on unknown slot key or wrong type |
| GET | `/api/v1/config/menubar` | Get menubar config |
| POST | `/api/v1/config/menubar` | Save menubar config |
| POST | `/api/v1/config/normalize` | Normalize JSON5 config content |
| GET | `/api/v1/config/agents` | List agents |
| GET | `/api/v1/config/agents/{id}` | Get agent config |
| POST | `/api/v1/config/agents/{id}` | Save agent |
| DELETE | `/api/v1/config/agents/{id}` | Delete agent |
| GET | `/api/v1/config/orchestrator` | Get orchestrator config |
| PUT | `/api/v1/config/orchestrator` | Update orchestrator config |

**Main config is loopback-only by default in BOTH directions.** `GET` and
`POST /api/v1/config/main` are refused with 403 for any client whose connection
does not arrive from a loopback address unless `transport.http.allow_remote_config`
is true (default false) AND the request carries a validated credential context
from the auth middleware. With the flag off, or with auth disabled (no
credential context), non-loopback callers fail closed. The response is the
verbatim `meept.json5`, which carries `transport.http.api_keys` and provider
credentials: gating only the write left the whole credential set readable by
any authenticated remote client, so the read is gated for what the read
returns, and enabling `allow_remote_config` deliberately exposes those
credentials to a paired off-host client. Consequence: by default, on an
install whose `transport.http.addr` binds a non-loopback address, a remote GUI
gets 403 on the read (the GUI's multi-user probe reports "could not load daemon
config", and the meept.json5 editor was already write-blocked remotely).
Same-host clients — the GUI whether web or desktop, the CLI, and local tools —
are unaffected. `POST /api/v1/themes` follows the same gate (loopback, or
authenticated remote when `allow_remote_config` is on); remote writes keep the
existing JSON5 validation, `.bak` backup, atomic write, and no-content logging.

**Models config and hot reload.** `POST /api/v1/config/models` writes the
raw JSON5 text; `PUT /api/v1/config/models/structured` applies a structured
change (slots + `model_aliases` upserts, `null` deletes an alias) to the
user `models.json5` through a raw-AST patch that never expands `${VAR}`
placeholders. Both reply with the effective model state and trigger the
daemon's models runtime reload (`Daemon.ReloadModelsConfig`); if the reload
fails the response is a 500 and the running config is unchanged. The
structured GET payload is `{"slots": {...}, "aliases": {...}, "providers":
[{"name", "api", "base_url", "default_model", "no_auth", "has_api_key",
"disabled", "models": [...], "model_meta": {"<model>": {"context_limit",
"context_source", "max_output"}}}]}`; provider API keys are never returned
(only `has_api_key`), and `context_source` is one of `config`, `discovered`,
`catalog`, `unknown` (explicit user config > discovered metadata >
built-in default).

### Agents

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/agents` | List agents known to the platform |
| POST | `/api/v1/agents/{id}/delegate` | Delegate a task to a specific agent |

**List Agents:**
```bash
curl http://localhost:8081/api/v1/agents
```
Response: `{"agents": [...], "count": N}`

Each agent entry contains:
- `id` — agent ID (e.g., `coder`, `researcher`, `code-reviewer`)
- `name` — display name
- `role` — one of `Dispatcher`, `Executor`, `Reviewer`
- `description` — short description
- `enabled` — whether the agent is enabled
- `capabilities` — optional capability tags (omitted when empty)

When the platform is running with a live agent registry (default), the list reflects the discovered AGENT.md files (8 standard executors plus `researcher` and 5 reviewers, plus any user-defined). Falls back to a static 14-entry list if the registry is unavailable.

**Delegate Task:**
```bash
curl -X POST http://localhost:8081/api/v1/agents/coder/delegate \
  -H "Content-Type: application/json" \
  -d '{"message": "add a login form"}'
```
Returns 503 if agent delegation is not configured.

**Menubar Config:**
```bash
curl http://localhost:8081/api/v1/config/menubar
```
Response: `{"content": "{ ... }"}`

**Normalize Config:**
```bash
curl -X POST http://localhost:8081/api/v1/config/normalize \
  -H "Content-Type: application/json" \
  -d '{"content": "// my config\n{ key: value }"}'
```
Response: `{"normalized": "{\n  \"key\": \"value\"\n}"}`

**Merge-Patch Client Config (RFC 7396):**

Atomically merge a partial update into `~/.meept/client.json5`. Semantics:
- Object values are recursively merged.
- Scalar/array values from the request replace the existing value.
- `null` deletes the corresponding key.

The merged result is written atomically (temp file + rename) and returned
in the response body. JSON5 comments are not preserved on round-trip
(`hujson.Standardize` discards them, same as the `meept config` editor).

```bash
curl -X PATCH http://localhost:8081/api/v1/config/client \
  -H "Content-Type: application/json" \
  -d '{"chat": {"verbosity": "quiet"}}'
```

| Field | Type | Behavior |
|-------|------|----------|
| (any top-level key) | any | Merged into existing config per RFC 7396. `null` deletes. |

Request body must be a JSON object (empty body returns `400`). Unknown
fields are allowed (forward-compatible) — this is intentional, unlike the
strict `PATCH /api/v1/sessions/{id}` which rejects unknown fields.

Response: `200 OK` with the merged config as JSON (not JSON5).
```json
{
  "chat": { "verbosity": "quiet", "scroll_speed": 3 },
  "keybindings": { "...": "..." },
  "session": { "...": "..." }
}
```

### Calendar

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/calendar/events` | List events (query params: `time_min`, `time_max`, `max_results`) |
| GET | `/api/v1/calendar/events/{id}` | Get event by ID |
| POST | `/api/v1/calendar/events` | Create event |
| PUT | `/api/v1/calendar/events/{id}` | Update event |
| DELETE | `/api/v1/calendar/events/{id}` | Delete event |
| GET | `/api/v1/calendar/today` | Get today's events |
| GET | `/api/v1/calendar/upcoming` | Get upcoming events (query params: `duration`, `max_results`) |
| POST | `/api/v1/calendar/quickadd` | Quick-add event from natural language text |

**List Events:**
```bash
curl "http://localhost:8081/api/v1/calendar/events?time_min=2025-01-01T00:00:00Z&time_max=2025-01-31T23:59:59Z&max_results=20"
```

**Quick Add:**
```bash
curl -X POST http://localhost:8081/api/v1/calendar/quickadd \
  -H "Content-Type: application/json" \
  -d '{"text": "Meeting with team tomorrow at 3pm"}'
```
Response: `201 Created` with the created event object.

**Upcoming:**
```bash
curl "http://localhost:8081/api/v1/calendar/upcoming?duration=48h&max_results=5"
```

### Terminal

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/terminal/history` | Get command history (query param: `limit`) |
| POST | `/api/v1/terminal/exec` | Execute a shell command |
| GET | `/api/v1/terminal/sessions` | List terminal sessions |
| POST | `/api/v1/terminal/clear` | Clear command history |

**Execute:**
```bash
curl -X POST http://localhost:8081/api/v1/terminal/exec \
  -H "Content-Type: application/json" \
  -d '{"command": "ls -la", "working_dir": "/tmp"}'
```

**History:**
```bash
curl "http://localhost:8081/api/v1/terminal/history?limit=20"
```
Response: `{"history": [...], "count": N}`

### Templates

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/templates` | List templates (query param: `limit`) |
| GET | `/api/v1/templates/{name}` | Get template by name |
| POST | `/api/v1/templates/{name}/invoke` | Invoke a template with parameters |
| DELETE | `/api/v1/templates/{name}` | Delete a template (query param: `conversation_id` for session-scoped) |

**Invoke:**
```bash
curl -X POST http://localhost:8081/api/v1/templates/code-review/invoke \
  -H "Content-Type: application/json" \
  -d '{"params": {"file": "main.go"}}'
```

### Projects

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/projects` | List registered projects |
| GET | `/api/v1/projects/{id}` | Get project by ID |
| POST | `/api/v1/projects` | Register a project |
| DELETE | `/api/v1/projects/{id}` | Unregister a project |
| POST | `/api/v1/projects/{id}/sync` | Pull latest changes for a project |
| GET | `/api/v1/projects/{id}/status` | Get project git status |
| GET | `/api/v1/projects/{id}/branches` | List project branches |
| POST | `/api/v1/projects/{id}/checkout` | Checkout a branch |
| POST | `/api/v1/projects/detect` | Auto-detect project at a given path |

**Register:**
```bash
curl -X POST http://localhost:8081/api/v1/projects \
  -H "Content-Type: application/json" \
  -d '{"path": "/path/to/project", "name": "my-project"}'
```
Response: `201 Created` with the project object.

**Detect:**
```bash
curl -X POST http://localhost:8081/api/v1/projects/detect \
  -H "Content-Type: application/json" \
  -d '{"path": "/path/to/repo"}'
```

**Checkout:**
```bash
curl -X POST http://localhost:8081/api/v1/projects/my-project/checkout \
  -H "Content-Type: application/json" \
  -d '{"branch": "feature/new-ui"}'
```
Response: `{"status": "checked out"}`

### Search

| Method | Path | Description |
|--------|------|-------------|
| POST | `/api/v1/search` | Cross-resource search |
| POST | `/api/v1/search/semantic` | Semantic (vector) search with keyword fallback |

**Search:**
```bash
curl -X POST http://localhost:8081/api/v1/search \
  -H "Content-Type: application/json" \
  -d '{"query": "auth middleware", "types": ["memory", "tasks"], "limit": 20}'
```
Response: `{"results": [...], "count": N}`

Add `"mode": "substring"` to either search endpoint body to run the FTS5 trigram substring index over session messages (mid-word identifiers, paths, UUIDs, CJK) instead of the default porter word search. Queries shorter than 3 characters return no hits without error.

### Notifications

| Method | Path | Description |
|--------|------|-------------|
| GET | `/ws/notifications` | WebSocket for real-time notifications |
| GET | `/api/v1/notifications` | Poll notifications (query param: `since`) |
| GET | `/api/v1/notifications/dnd` | Get do-not-disturb state (requires RPC wiring) |
| POST | `/api/v1/notifications/dnd` | Set do-not-disturb state (requires RPC wiring) |

Notifications are available when a `NotificationEmitter` is configured. The WebSocket endpoint pushes events as they occur; the HTTP endpoint supports polling.

**WebSocket:**
```bash
wscat -c ws://localhost:8081/ws/notifications
```

**Poll (HTTP):**
```bash
curl "http://localhost:8081/api/v1/notifications?since=2025-06-10T00:00:00Z"
```
Response: `{"events": [...], "count": N}`. Defaults to the last hour when `since` is omitted.

**Notification Event Format:**
```json
{
  "id": "notif-123",
  "timestamp": "2025-06-10T12:00:00Z",
  "type": "info",
  "title": "task completed",
  "message": "task build-deploy finished successfully",
  "data": {},
  "agent_id": "coder",
  "task_id": "task-456",
  "session_id": "sess-789"
}
```

**Notification Types:** `info`, `success`, `warning`, `error`

### Plans

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/plans` | List plans (query params: `project_id`, `limit`) |
| POST | `/api/v1/plans` | Create plan |
| GET | `/api/v1/plans/{id}` | Get plan by ID |
| POST | `/api/v1/plans/{id}/approve` | Approve plan |
| POST | `/api/v1/plans/{id}/reject` | Reject plan |
| POST | `/api/v1/plans/{id}/confirm` | Confirm plan sign-off |
| POST | `/api/v1/plans/{id}/revise` | Revise plan |
| GET | `/api/v1/sessions/{id}/plans` | List plans for a session |
| GET | `/api/v1/usage/rollup` | Per-plan token/cost rollup over `llm_calls` (2026-12-26 plans→projects overview redesign, leaf 01; query params: `project_id` (required, filters via the plan service), `days` (default 30, max 365)). Returns `{plans: [{plan_id, tokens, cost_usd, days: [{date, tokens, cost_usd}]}], totals: {tokens, cost_usd}, window: {from, to}, unattributed: {tokens, cost_usd, days[]}, warning?}` — `days` arrays are sparse (only days with activity) and always emitted; `unattributed` carries calls whose `task_id` matched no project plan AND whose `session_id` matched no plan `source_session` (session-fallback, 2026-12-26 follow-up: a task-less call whose session matches a plan's source session attributes to that plan, counted in `tokens`/`cost_usd` and labeled `via_session_tokens`/`via_session_cost_usd` - heuristic, not task-verified); `warning` is set only when metrics.db is unavailable and every bucket degrades to zero (HTTP 200 either way). Cost is the stored `cost_usd` sum, honestly 0.00 for uncosted providers |
| GET | `/api/v1/usage/session/{id}` | Per-session token/cost usage over `llm_calls` (session-fidelity C-D4; query param: `days` default 30, max 365, non-numeric/out-of-range => 400). Returns `{session_id, totals: {calls, input_tokens, output_tokens, cached_tokens, reasoning_tokens, cost_usd, estimated, provider_reported, unpriced}, by_model: [{model_id, provider, calls, input_tokens, output_tokens, cached_tokens, reasoning_tokens, cost_usd, cost_status}]}` — provenance cost buckets split `cost_usd` by `cost_status` (estimated | provider_reported | unpriced) and sum to `cost_usd`; an unknown session answers 200 with zero totals and an empty `by_model` array |

**Worktree binding fields.** A plan row carries `worktree_path` and
`worktree_branch` (both `omitempty`, plan migration 8): the FIRST isolated
`git worktree` the plan acquired when the per-phase provisioner (Contract D)
started its first phase, and the branch that worktree is ON. That is normally a
real branch the phase worktree was created on — `meept/phase/<task>/<phase>`
(`internal/plan.PhaseWorktreeBranch`), forked from the project's current HEAD
and therefore inspectable, check-out-able and mergeable — recorded as read back
from the worktree itself, never as the project repo's HEAD branch. For a legacy
row, or a pre-existing worktree whose HEAD genuinely is detached, the same key
carries the explicit marker `detached at <sha>`; that is now the edge case, not
the normal shape. A multi-phase plan keeps the first acquisition as its
plan-level binding; later phase worktrees are phase-scoped. Both keys are
omitted on plans that never provisioned a worktree (serial mode, non-git
project, provisioning failure) and on legacy rows. The GUI's drawer branches
tab marks `worktree_branch` as `THIS PLAN` and falls back to the source
session's recorded branch when the key is absent; a `detached at <sha>` value
tags no branch and is stated in words instead.

**Example:**
```bash
curl -X POST http://localhost:8081/api/v1/plans \
  -H "Content-Type: application/json" \
  -d '{"title": "refactor auth module", "description": "break auth into separate services", "project_id": "my-project"}'
```

### Agents (AI Employees)

Endpoints under `/api/v1/agents/*` manage AI employees — persistent, constitution-bound autonomous agents. These replace the legacy `/api/v1/bot/{id}/trigger` endpoint (hard cutover). See [AI Employees](../workflows/employees.md) for the full feature spec.

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/agents` | List employees |
| POST | `/api/v1/agents` | Create employee (validates constitution) |
| GET | `/api/v1/agents/{id}` | Show employee detail |
| PATCH | `/api/v1/agents/{id}` | Update employee definition |
| DELETE | `/api/v1/agents/{id}` | Delete employee (stops if running) |
| POST | `/api/v1/agents/{id}/trigger` | Operator trigger via `agents.trigger` (does not force source `webhook`) |
| POST | `/api/v1/webhooks/{id}` | Enabled bot webhook trigger. Path id is the bot id. Returns 202 Accepted immediately; the goal round runs detached (10-minute ceiling) and does not block the connection. Unknown id, a disabled webhook trigger, and a missing bot return 404; a bot-store failure returns 500; a body over 1 MiB returns 413. Calls Manager.Trigger with source `webhook` and the raw body as the prompt. Logs the bot id and the byte length only. |
| POST | `/api/v1/agents/{id}/pause` | Operator pause |
| POST | `/api/v1/agents/{id}/resume` | Operator resume (only un-pause path) |
| GET | `/api/v1/agents/{id}/constitution` | View constitution |
| PATCH | `/api/v1/agents/{id}/constitution` | Propose amendment (routes to Plan signoff) |
| GET | `/api/v1/agents/{id}/goals` | List goals with health |
| GET | `/api/v1/agents/{id}/goals/{gid}` | Goal detail |
| PUT | `/api/v1/agents/{id}/goals/{gid}/gate` | Set or clear the completion gate |
| GET | `/api/v1/agents/{id}/audit` | Audit findings (filter: `?since=&severity=`) |
| POST | `/api/v1/agents/{id}/audit/{fid}/resolve` | Resolve finding |
| POST | `/api/v1/agents/migrate` | Run migration scan, returns proposed constitutions |

Authenticated via the existing API key mechanism when `require_auth: true`.

**Webhook trigger example:**

```bash
curl -X POST http://localhost:8081/api/v1/agents/ci-monitor/trigger \
  -H "Content-Type: application/json" \
  -d '{"event": "push", "ref": "refs/heads/main", "head_commit": {"id": "abc123"}}'
```

**List employees example:**

```bash
curl http://localhost:8081/api/v1/agents \
  -H "Authorization: Bearer $MEEPT_API_KEY"
```

### WebSocket

| Method | Path | Description | Config |
|--------|------|-------------|--------|
| GET | `/ws` | WebSocket connection for real-time events | `websocket: true` |

The WebSocket endpoint provides bidirectional real-time communication for the Flutter UI and other web clients.

**Connection:**
```bash
wscat -c ws://localhost:8081/ws
```

**Message Format:**
```json
{"type": "ping", "data": {}}
```

**Client → Server Messages:**
- `ping` - Keep-alive, responds with `pong`
- `subscribe` - Subscribe to real-time updates (supports `channel: "chat"`, `"progress"`, `"notifications"`)

**Server → Client Messages:**

**chat events:** Bus events are forwarded with their original topic as the `type` field.

**agent_progress:** Session-scoped progress messages from the agent progress synthesizer. These are emitted when the dispatcher and specialist agents perform work during request processing. Use the synthesized schema (see [WebSocket Progress Format](#websocket-progress-format-synthesized)) — this differs from the SSE progress format ([SSE Progress Format](#sse-progress-format-legacy)).

```json
{"type": "agent_progress", "session_id": "abc-123", "agent_id": "coder", "message": "coder: executing ReadFile (internal/file/read)", "tier": 1, "source_event": "tool_execution_start", "timestamp": "2026-06-15T10:30:00Z"}
```

Fields:
- `session_id` - the session the progress event belongs to
- `agent_id` - the agent performing the action (e.g., `dispatcher`, `coder`, `analyst`)
- `message` - human-readable description of current activity
- `tier` - verbosity level: `0` (quiet), `1` (normal), `2` (verbose)
- `source_event` - original event type that triggered this synthesis (e.g., `tool_execution_start`, `tool_execution_complete`, `llm_response`)
- `timestamp` - RFC 3339 timestamp of the event

**Bus Event Broadcasting:**
When enabled, the WebSocket handler subscribes to the message bus and broadcasts general bus events to all connected clients in real-time. The handler also subscribes to `agent.progress.synthesized` for session-scoped progress events (filtered by client subscription via `SubscribeSession`).

### MCP (Model Context Protocol)

| Method | Path | Description | Config |
|--------|------|-------------|--------|
| POST | `/mcp` | MCP JSON-RPC requests | `mcp: true` |
| GET | `/mcp/sse` | MCP Server-Sent Events stream | `mcp: true` |
| GET | `/api/v1/mcp/servers` | List configured MCP client servers + runtime stats | — |
| PUT | `/api/v1/mcp/servers/{name}/enabled` | Toggle a client server's enabled flag | — |
| POST | `/api/v1/mcp/servers` | Create a client MCP server entry (`{"config": {...}}`) | — |
| PUT | `/api/v1/mcp/servers/{name}` | Replace a client MCP server entry (mask-aware update) | — |
| DELETE | `/api/v1/mcp/servers/{name}` | Delete a client MCP server entry | — |
| GET | `/api/v1/acp/agents` | List ACP client agents + live session state | — |
| GET | `/api/v1/acp/permissions` | List pending ACP human-relay permission requests | — |
| POST | `/api/v1/acp/permissions/resolve` | Answer an ACP permission request (`{id, decision}`) | — |

The MCP endpoints allow AI agents (Claude Code, Cline, etc.) to interact with meept via the Model Context Protocol.

**Initialize:**
```bash
curl -X POST http://localhost:8081/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize"}'
```

**List Tools:**
```bash
curl -X POST http://localhost:8081/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/list"}'
```

**Call Tool:**
```bash
curl -X POST http://localhost:8081/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"meept_sessions","arguments":{"action":"list"}}}'
```

**MCP Tools:**
- `meept_sessions` - Session management (list/create/attach)
- `meept_send` - Send messages to sessions
- `meept_events` - Poll bus events
- `meept_status` - Get platform status
- `meept_session_history` - Get session message history

**SSE Stream:**
The `/mcp/sse` endpoint provides a stream of server-sent events for async notifications:
```bash
curl -N http://localhost:8081/mcp/sse
```

### MCP Server Management

These endpoints manage meept's own MCP *client* catalog (the servers meept launches as subprocesses). They are distinct from the `/mcp` JSON-RPC endpoint above, which exposes meept as an MCP *server* to external agents.

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/mcp/servers` | List all configured MCP servers with runtime state and stats |
| PUT | `/api/v1/mcp/servers/{name}/enabled` | Toggle a server's enabled flag (persists atomically + reloads manager) |
| POST | `/api/v1/mcp/servers` | Create a server entry (`{"config": {...}}`); 409 when the name exists, 400 on invalid name/type/command/url |
| PUT | `/api/v1/mcp/servers/{name}` | Replace a server entry; `***`-masked secret values restore the stored on-disk values; 404 unknown name |
| DELETE | `/api/v1/mcp/servers/{name}` | Delete a server entry; 404 unknown name |

**List Servers:**
```bash
curl http://localhost:8081/api/v1/mcp/servers
```
Response:
```json
{
  "servers": [
    {
      "config": {
        "name": "github",
        "enabled": false,
        "category": "vcs",
        "description": "github repos, issues, prs",
        "type": "stdio",
        "command": ["npx", "-y", "@modelcontextprotocol/server-github"]
      },
      "stats": {
        "state": "disabled",
        "requests": 0,
        "errors": 0
      }
    }
  ]
}
```

Each entry is a `ServerStatusEntry` pairing a `config` (the on-disk JSON5 entry) with a `stats` block. The `stats.state` field is one of `active`, `inactive`, `error`, `disabled`. Counters are in-memory only and reset on platform restart.

**Set Enabled:**
```bash
curl -X PUT http://localhost:8081/api/v1/mcp/servers/github/enabled \
  -H "Content-Type: application/json" \
  -d '{"enabled": true}'
```
Response: the updated `ServerStatusEntry` for that server.

The handler reads the on-disk config fresh, mutates only the named entry's `Enabled` field, writes the file atomically (temp file + rename), then triggers `Manager.Reload`. Lost-update is avoided because the on-disk file — not a cached copy — is the source of truth for the write.

**Create, Update, Delete:**
```bash
curl -X POST http://localhost:8081/api/v1/mcp/servers \
  -H "Content-Type: application/json" \
  -d '{"config": {"name": "files", "type": "stdio", "command": ["npx", "-y", "server-files"], "enabled": true}}'
curl -X PUT http://localhost:8081/api/v1/mcp/servers/files \
  -H "Content-Type: application/json" \
  -d '{"config": {"description": "local files"}}'
curl -X DELETE http://localhost:8081/api/v1/mcp/servers/files
```

- `POST` creates the entry. `type` is `stdio` (needs `command`) or `http` (needs `url`); an empty type is inferred from whichever is present. Name must be non-empty with no whitespace or `/`.
- `PUT` replaces the entry named in the path. Any secret-bearing value equal to the mask sentinel `***` (env/header values by key, command argv tokens by index, URL userinfo) restores the stored on-disk value, so a masked round-trip never overwrites a real secret. `{"config": ...}` carries the same `ServerConfig` fields as the list response.
- `DELETE` removes the entry.
- Every write loads the on-disk config through the placeholder-preserving lane (`${VAR}` placeholders survive), saves atomically, reloads the MCP manager and best-effort re-syncs MCP tools. Replies are masked like the list endpoint (header/env values `***`). The RPC surface carries the same operations as `mcp.create`, `mcp.update` and `mcp.delete`.

### ACP Client Agents

These endpoints report meept's ACP *client* catalog (the external agents meept launches as subprocesses). They share the same auth middleware as `/api/v1/mcp/servers`. Disabled or missing manager returns 200 with an empty list — never 500.

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/acp/agents` | List catalog agents with enabled/running/state |
| GET | `/api/v1/acp/permissions` | Pending human-relay permission requests (`{"enabled": …, "pending": […]}`; disabled/nil manager returns 200 with an empty list — never 500) |
| POST | `/api/v1/acp/permissions/resolve` | Answer one request: body `{"id": "<perm id>", "decision": "allow" \| "deny" \| "always"}`; 400 on a malformed body/decision |

```bash
curl http://localhost:8081/api/v1/acp/agents
```

Response:

```json
{
  "enabled": false,
  "agents": []
}
```

When `[acp] enabled = true`, `agents` lists catalog entries:

```json
{
  "enabled": true,
  "agents": [
    {
      "id": "codex",
      "enabled": true,
      "running": true,
      "state": "ready",
      "uptime_s": 0
    }
  ]
}
```

`state` is `ready`, `busy`, `closed`, `starting`, or empty when no live session. `uptime_s` is 0 until sessions track uptime. The Flutter GUI consumes this endpoint (leaf 09).

### Uploads

| Method | Path | Description |
|--------|------|-------------|
| POST | `/api/v1/uploads` | Create an upload: `multipart/form-data` with a `file` field, or JSON with base64 `data` (415 on any other content type; 503 when the upload service is unwired) |
| GET | `/api/v1/uploads/{id}` | Fetch an uploaded file |
| GET | `/api/v1/uploads/{id}/metadata` | Fetch an upload's metadata |
| DELETE | `/api/v1/uploads/{id}` | Delete an upload |

### Change Review (pending changes + journal)

Write tools can stage changes for human review (containment leaf 07). See [change review](../workflows/change-review.md).

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/sessions/{sid}/pending-changes` | List pending changes for a session |
| POST | `/api/v1/pending-changes/{id}/accept` | Accept one pending change |
| POST | `/api/v1/pending-changes/{id}/reject` | Reject one pending change |
| GET | `/api/v1/changes/journal` | List the applied-change journal |
| POST | `/api/v1/changes/journal/{id}/revert` | Revert one journaled change |

### User Instructions

Optional endpoints (registered when the daemon wires the instructions handler) for standing automation rules — see [user instructions](../workflows/user-instructions.md).

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/instructions` | List instructions |
| GET | `/api/v1/instructions/{id}` | Get one instruction |
| POST | `/api/v1/instructions` | Create an instruction |
| PUT | `/api/v1/instructions/{id}` | Update an instruction |
| DELETE | `/api/v1/instructions/{id}` | Delete an instruction |
| POST | `/api/v1/instructions/preview` | Preview an instruction without persisting |

### Eval Runs

Optional endpoints (registered with the daemon's eval option) — run oracle checks and score pass^k.

| Method | Path | Description |
|--------|------|-------------|
| POST | `/api/v1/eval/runs` | Run an oracle command k times, record pass^k |
| GET | `/api/v1/eval/runs` | List stored eval runs |
| GET | `/api/v1/eval/runs/{id}` | Get one eval run |

### Prompt Templates

4-tier template discovery (`meept prompts` counterpart).

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/prompts` | List prompt templates |
| GET | `/api/v1/prompts/{path}` | Get one template |
| PUT | `/api/v1/prompts/{path}` | Write a template |
| DELETE | `/api/v1/prompts/{path}` | Delete a template |
| POST | `/api/v1/prompts/validate` | Validate template content |

### Reasoning

Budget/tier introspection (requires RPC wiring).

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/reasoning/tiers` | List reasoning tiers |
| GET | `/api/v1/reasoning/budgets` | Get reasoning budgets |
| POST | `/api/v1/reasoning/budgets` | Set reasoning budgets |
| GET | `/api/v1/reasoning/agents` | List agents with reasoning config |

### Reflection Proposals

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/reflection/proposals` | List pending reflection proposals |
| POST | `/api/v1/reflection/proposals/{id}/apply` | Apply a proposal |
| POST | `/api/v1/reflection/proposals/{id}/skip` | Skip a proposal |
| POST | `/api/v1/reflection/remember` | Create a manual proposal and append it to the queue |

### Dispatch

Cross-daemon task dispatch (CLI counterpart: `meept dispatch`).

| Method | Path | Description |
|--------|------|-------------|
| POST | `/api/v1/dispatch` | Submit a task to a remote node |
| GET | `/api/v1/dispatch/{id}/status` | Query a dispatch job's status |
| GET | `/api/v1/dispatch/{id}/results` | Fetch a dispatch job's results |

### Filesystem

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/filesystem/browse` | Browse a directory listing (symlinks resolved, hidden dirs excluded unless the path is under one) |

### Compression Stats

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/compression/stats` | Context-compression counters: `{entry_count, total_saved, retrieval_count, by_strategy}` (registered only when a stats getter is wired) |

## Error Responses

All errors return JSON with an `error` field:

```json
{"error": "error message here"}
```

| Status Code | Description |
|-------------|-------------|
| 400 | Bad Request - Invalid input |
| 401 | Unauthorized - Missing or invalid API key |
| 404 | Not Found - Resource doesn't exist |
| 405 | Method Not Allowed |
| 500 | Internal Server Error |
| 501 | Not Implemented - Endpoint not yet implemented |
| 503 | Service Unavailable - Service not ready |

## OpenAPI Specification

Full OpenAPI 3.0 specification available at:
- `docs/reference/http-api/openapi.yaml`
