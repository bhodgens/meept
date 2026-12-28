# n8n Skill-to-Workflow Promotion

Feature doc for plan `docs/plans/20261224-n8n-promotion` (contracts
C1–C10 live in its `master.md`). The subsystem turns repeated procedural
work the skill evolver would otherwise promote into markdown into **n8n
workflows**, with ONE human affirmation — matching the step count of a
skill create/update (R3). Everything here ships **opt-in dark**:
`[n8n].enabled=false` is the default and the behavior is byte-identical
to a config without the block.

Related surfaces: the agent-facing MCP catalog entry and instance setup
live in `docs/workflows/external-integrations.md` (§n8n Instance MCP
Integration); this doc covers the daemon-side promotion actuator.

## Subsystem map

| Piece | Package / file | Role |
|-------|----------------|------|
| Typed client | `internal/integrations/n8n` (`client.go`, `rpc.go`, `types.go`) | C1: one Go method per instance-MCP tool over JSON-RPC streamable HTTP (`{base_url}/mcp-server/http`), bearer PAT |
| Breaker | `internal/integrations/n8n/breaker.go` | C3: fail-open state machine (closed/open/halfOpen), probe via `/healthz`, backoff 30s→900s, episode logs; `OnRecovery` emits one episode id per recovery |
| Scanner | `internal/integrations/n8n/promotion/scanner.go` | C6: structural policy (blocked nodes, host allowlist, dynamic URLs, schedule floor, node budget) |
| Registry | `internal/integrations/n8n/promotion/registry.go` | C5: SQLite ledger (`$MEEPT_HOME/n8n-registry.db`) of promoted workflows + drift checks |
| Preview sweeper | `internal/integrations/n8n/promotion/preview.go` | C4: pending promote plans `none → created → tested` (create-inactive, dry-run, trace + credential + egress disclosure rendered into the plan) |
| Publish actuator | `internal/integrations/n8n/promotion/publish.go` | C4: post-affirmation `tested → published` on the PINNED version id, enforcement scan, registry row, audit line |
| Daemon wiring | `internal/daemon/n8n_wiring.go` | leaf 09: client + probe + sweeper + drift loop + breaker-recovery auto-retry + `PlanSource` adapter + `WorkflowView` adapter |
| Approval bridge | `internal/daemon/evolver_approval_bridge.go`, `n8n_bridge.go` | dispatch on plan action: `promote_workflow` → PublishApproved, else the skill actuator (untouched) |
| RPC | `internal/rpc/n8n.go`, `internal/daemon/n8n_rpc.go` | `n8n.status` / `n8n.retry` / `n8n.retry_all` / `n8n.abandon` / `n8n.revoke` |
| CLI | `cmd/meept/n8n.go` | `meept n8n status|retry <plan-id>|retry-all|abandon <plan-id>|revoke-all` |
| Proposal type | `internal/skills/lifecycle` (C8) | `promote_workflow` action; reflection type `n8n_promote` maps to it |

## Config reference (`[n8n]`, contract C9)

See the commented template block in `config/meept.json5`.

- `enabled` (default **false**) — the whole subsystem's master switch.
- `base_url` — instance root; required when enabled (the client appends
  `/mcp-server/http` itself).
- `promoter_token` — a **selector, never secret material**: an existing
  file path (owner-only 0600, else refused) or a `[secrets]` broker name.
  Resolution mirrors `[github].token_secret` exactly
  (`internal/daemon/github_wiring.go`); the value is never logged.
- `preview_interval` (default 5m) / `drift_interval` (default 24h) —
  `time.Duration` fields; the json5 loader converts duration strings.
- `[n8n.promotion]` — the C6 scan policy: `allowed_hosts`,
  `blocked_nodes` (empty = scanner defaults), `min_interval` (300s),
  `max_nodes` (40). `allowed_hosts` may carry the token `meept-daemon`,
  which the wiring expands to the daemon's HTTP callback hosts (C10).

## Security model

- **Dedicated member user.** The actuator connection authenticates as
  `meept-promoter`, a member-role n8n user whose personal project holds
  only deliberately seeded "promotable" credentials. Member tokens cannot
  enumerate credentials beyond accessible ones; `create_workflow_from_code`
  auto-assigns credentials only inside that project (master.md Notes).
- **Agent vs actuator split.** Agents reach n8n only through the separate,
  narrow MCP catalog connection (`config/mcp_servers.json5`, execute
  family: search/read/execute). Builder tools (`create_workflow_from_code`,
  `test_workflow`, `publish_workflow`, `update_workflow`, …) stay
  actuator-only: the catalog entry ships `denied_tools` for the builder
  family, enforced in the MCP engine at BOTH visibility
  (`Client.ListTools`/`ToLLMDefinitions` — denied tools never register)
  and execution (`Manager.CallTool` refuses with `filtered by server
  policy` before dispatch). Per-agent allowlists stay as defense in
  depth.
- **Pinned versionId.** The human affirms a specific dry-run trace;
  publish sends `versionId` (C1) — the current draft head is never
  published, and drift detection (C5) catches any later re-publish.
- **Node-type denial at the instance (deployment hardening).** The
  promotion scanner blocks dangerous node types policy-side, but that
  only guards meept-authored workflows. The instance itself should also
  refuse to LOAD them: set n8n's `NODES_EXCLUDE` env var (it REPLACES
  the default list — re-include the defaults, n8n ships
  `executeCommand` + `localFileTrigger` blocked by default) so no client
  of that instance, including external authoring tools, can create such
  nodes. Live deployment 2026-12-28: executeCommand, localFileTrigger,
  readWriteFile, readWriteFileSync excluded; verified instance-side
  ("Unrecognized node type" on SDK create, normal nodes unaffected).
- **Publish refuses on ANY block finding** from the C6 scan re-run against
  the fetched instance state — no per-plan override (R3 posture).
- **Kill switch.** `meept n8n revoke-all` unpublishes every active row in
  the registry; `abandon` unpublishes + archives one.

## Fail-open matrix (R1)

| Path | n8n down / breaker open |
|------|-------------------------|
| Agent MCP path | not breaker-gated (separate MCP manager); errors surface as ordinary MCP results |
| Preview sweep | skip tick, one Warn per outage episode, no plan state change, re-drive on close |
| Publish (post-approval) | plan lands **approved-unapplied** with the `publish:transient[:episode]` promo-error marker — never `failed`; auto-retry exactly ONCE per breaker episode (`OnRecovery` → `RetryTransientApproved`, episode id = outage-start RFC3339, survives restarts), then terminal handoff to the operator (R2). A crash between approval and publish completion is also recovered: a boot + periodic `RecoverApprovedPromotions` sweep re-drives approved plans parked at `tested`/`approved-unapplied` with no consumed episode, and a boot pass warns on any live `meept-promotion/*` workflow missing from the registry (detection only) |
| Drift loop | skip cycle entirely, single episode log |

**Agent-path behavior (mirrored verbatim in the `n8n-workflows` skill):**
treat connection errors and `breaker_open` results as "the automation
layer is unavailable": do the task inline with existing tools, tell the
user n8n is down, do not retry-spam, and do not stall the turn.

## R2 operator states (`meept plans show` / CLI verbs)

The C4 stage lives in the plan file's Meta (`promo-stage`); the CLI
renders `plan id + stage + reason` for every verb.

| What the user sees | Meaning | Verb |
|--------------------|---------|------|
| stage `none`/`created`, plan pending_approval | preview not finished | `n8n retry <id>` (runs one sweep pass now) |
| stage `tested`, pending_approval | trace + disclosure ready | `plans approve <id>` — the single affirmation |
| stage `approved-unapplied`, approved, `promo-error: publish:transient…` | approved, publish hit an outage | `n8n retry <id>` / `retry-all` (auto-retry already consumed its once-per-episode attempt; boot/periodic recovery sweep also re-drives it) |
| stage `published` + `promo-applied` | live on the instance, registry row written | `n8n abandon <id>` to retire |
| stage `failed`, reason in `## Promotion failed` | TERMINAL (validation, review gate, policy block, unconfigured) | read the section; `n8n retry <id>` **refuses with the reason**; `n8n abandon <id>` to retire |
| registry status `drift` | live version ≠ approved version | investigate in n8n; auto-remediation never (C5) |

`n8n status` reports configured/breaker/workflow-count/registry tallies.
`n8n revoke-all` unpublishes + marks every `published|drift` row `revoked`
(per-item results, never aborts).

**Stale-marker rule (leaf-07 note):** after a transient failure that later
succeeded, `promo-error` keeps its old transient value — `WritePromoMeta`
overwrites but never deletes lines. `promo-stage` (+`promo-applied`) is
the authority; every listing keys on STAGE first.

## Round trip (data in -> work -> result back)

A promoted workflow talks to the daemon in both directions.

1. **Data in.** Either on demand — `n8n.execute_workflow` with `inputs`
   (the `webhook` variant carries `body`/`query`/`headers`; see
   `docs/plans/n8n-spec-refs/mcp-tools-reference.md` §execute_workflow) —
   or from whatever the workflow's own trigger fires on (schedule, its own
   webhook, data tables the promoter project exposes).
2. **Work.** The workflow runs on the instance under the `meept-promoter`
   member; the C6 scanner confines its egress at publish time.
3. **Result back.** The workflow ends with an HTTP Request node
   `POST /api/v1/webhooks/<bot-id>` carrying the C10 envelope:
   `{"n8n_workflow_id": "...", "n8n_version_id": "...",
   "n8n_execution_id": "...", "purpose": "promotion-round-trip",
   "data": { ... }}`.

Route semantics (pinned by `e2e/suites/goal-loop/n8n_callback_test.go`):

- **202, then detached.** The route answers `202 Accepted` immediately and
  runs the bot's goal round in the background; the callback never waits
  on the agent turn.
- **The route is bearer-REQUIRED by default config.** The n8n HTTP node
  must send `Authorization: Bearer <daemon api key>` (the dev/API key the
  daemon's HTTP auth chain accepts); a POST without it gets 401. This is
  the credential live-acceptance must seed into the workflow.
- **Caps:** body <= 1MiB (larger -> 413); at most 8 concurrent detached
  rounds (9th -> 503 + `Retry-After: 5`); each round is hard-capped at
  10 minutes (`internal/employee/webhook_trigger.go`).
- **Raw body = prompt (C10 conduit).** The whole POST body lands verbatim
  as the bot's trigger prompt; mitigation is the restricted bot persona,
  and workflow output is untrusted data from the agent's side (see the
  `n8n-workflows` skill's hard rules).
- **Assess-prompt truncation.** Payloads arrive whole in the trigger
  record, but the goal-loop assess prompt renders the payload truncated to
  4000 characters (`internal/employee/goal_loop.go`,
  `truncate(trigger.Payload, 4000)`): big `data` fields are STORED but
  invisible to the routing decision. Keep round-trip payloads small and
  put the headline result near the front of the envelope.

## n8n skills vs meept skills (namespace)

Two distinct things share the word "skill":

- **meept skills** — the `config/skills/` markdown procedures this repo's
  evolver creates/updates, and the only "skills" anywhere in this doc
  otherwise.
- **n8n instance skills** — n8n's own skill subsystem (skills attached to
  n8n agents, exposed through n8n's instance MCP; see
  `docs/plans/n8n-spec-refs/mcp-tools-reference.md` §agents). meept never
  imports, edits, or deletes those; the promotion path only records skill
  NAMES into `skillsUsed` metadata on created workflows.

When disambiguating, say "n8n instance skills" vs "meept skills".

## Follow-ups (not in this tree)

- TUI/GUI surfaces for the five verbs (leaf doc: follow-up GitHub issue).
- Live-acceptance cells (plan leaf 03) — on-demand: the leaf takes a
  reachable instance URL + tokens as inputs; first pass 2026-12-27/28
  proved T0-T4 + both round-trip halves. One live finding for authors:
  `$workflow.versionId` resolves to null at runtime, so the C10 envelope
  should source the version from a pinned workflow setting or the plan
  side, not the expression.
