# n8n Skill-to-Workflow Promotion - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work
> in-session (main model), (3) re-dispatch if incomplete, (4) track
> completion. Full operational detail: skill `hierarchical-plan-execution`.
> NOTE: approvals auto-deny inside delegate children on this host — owner-
> gated commands (git, restarts) run in the ORCHESTRATOR, never in a child.

## Meta

- **Role:** Root
- **Parent:** none (root)
- **Children:** 2 branch docs + 1 top-level leaf (see Child Index)
- **Scope:** Build the n8n promotion capability in the meept daemon: a typed
  n8n client with fail-open breaker, a fake n8n MCP server for tests, a
  structural policy scanner, a promoted-workflow registry, the two-stage
  promotion actuator (auto preview -> single human affirmation -> pinned
  publish), the evolver `promote_workflow` proposal type, the daemon approval
  bridge branch, an n8n MCP catalog entry (execute-only for agents), the
  callback-conformance proof for the meept webhook trigger route, docs and
  skills. No live n8n instance is needed to build; the live-acceptance leaf
  runs on demand whenever an operator has a real instance available (the
  leaf is environment-neutral: it takes an instance URL + tokens as inputs,
  never a baked-in host).

## Goal

Turn repeated procedural work that the skill evolver currently promotes into
markdown into promotions to n8n workflows instead — with ONE human
affirmation, matching skill create/update. The affirmation lands on a dry-run
trace + credential + egress disclosure, not on raw code. Runtime n8n
unavailability must never block an agent turn or a plan flow (fail open,
backoff); promotion failures must never silently consume a human decision
(explicit approved-unapplied state; the reattempt decision rides to the
user).

## Architecture

All client traffic rides n8n's **built-in instance-level MCP server**
(`/mcp-server/http`, JSON-RPC over streamable HTTP, `Authorization: Bearer`
personal access token). This is deliberate: the Workflow SDK code surface
(`create_workflow_from_code`) exists only there — the REST API accepts
workflow JSON only ("The n8n API and the n8n CLI work with workflow JSON.
They don't read SDK code." — n8n docs, Workflow SDK). One transport,
version-pinned publish (`publish_workflow` accepts `versionId`), and the
whole thing is fakeable in-process with an `httptest` JSON-RPC server.

- New package `internal/integrations/n8n`: typed client (MCP tools/call
  wrapper), breaker (fail open), error classification. New subpackage
  `internal/integrations/n8n/fake`: the test double. New subpackage
  `internal/integrations/n8n/promotion`: scanner, registry, preview/publish
  stage machine.
- Evolver seam: new `EvolutionProposalAction` value `promote_workflow`;
  reflection proposals of type `n8n_promote` map to it. Plans carry
  evolver provenance + promotion Meta (stage machine state lives in the
  plan file's Meta section; the plan store already preserves unknown Meta
  keys through round-trips — `ParsedPlan.ExtraMeta`).
- Approval seam: extend the existing `evolver-approval-bridge` bus
  subscription (daemon) — it already resolves evolver plans and calls an
  actuator after `plan.approved`; add a dispatch-by-action branch to the
  promotion publish stage.
- Preview seam: a periodic sweep (5 min) inside the daemon that finds
  pending `promote_workflow` plans at stage=none and drives
  create-inactive -> test -> stamp-trace. Sweeping (not a submit-event
  hook) is crash-safe, idempotent via stage markers, and doubles as the
  retry-after-outage path.
- Agent surface: n8n registered in `config/mcp_servers.json5` (type http),
  ships `enabled: false` until the live instance exists (installed-binary
  rule analog); recommended per-agent `additional_tools` allowlists expose
  ONLY search/read/execute tools — builder tools stay actuator-only.

Security model (fixed by owner decisions 2026-12-24): dedicated n8n member
user `meept-promoter` owns the actuator connection; its personal project
holds only deliberately seeded "promotable" credentials — member API tokens
cannot enumerate credentials beyond accessible ones, and credential
auto-assignment at create is confined to that project. Agent MCP connection
is a separate scoped grant (search/read/execute). Publish is refused when
the structural scan or dry-run is missing. Protected-instance mode is
Enterprise-only and MUST NOT be assumed.

## Interface Contracts

### C1: n8n client package (frozen Go API)

```
// package n8n  (internal/integrations/n8n)
type Config struct {
    BaseURL   string        // instance root, e.g. http://localhost:5678
    APIToken  string        // bearer token for /mcp-server/http
    Timeout   time.Duration // per-request; 0 -> 15s default
}
func NewClient(cfg Config) *Client
type APIError struct {
    Tool   string // MCP tool name that failed
    Code   string // n8n errorCode (e.g. "HTTP_403") or "TRANSPORT"
    Message string
}
func (e *APIError) Error() string
func (e *APIError) IsTransient() bool   // see C7
// Methods (one per MCP tool; ctx first, error last):
func (c *Client) SearchWorkflows(ctx context.Context, q SearchQuery) ([]WorkflowPreview, error)
func (c *Client) GetWorkflowDetails(ctx context.Context, id string, detail string) (*Workflow, error) // detail: "full"|"execution"
func (c *Client) ExecuteWorkflow(ctx context.Context, id, mode, triggerNode string, inputs map[string]any) (*RunResult, error)
func (c *Client) GetExecution(ctx context.Context, workflowID, executionID string) (*Execution, error)
func (c *Client) CreateFromCode(ctx context.Context, code, name, description string, skills []string) (*CreateResult, error)
func (c *Client) TestWorkflow(ctx context.Context, id string, pinData map[string]json.RawMessage, timeoutS int) (*TestResult, error)
func (c *Client) PreparePinData(ctx context.Context, id string) (*PinSchemas, error)
func (c *Client) PublishWorkflow(ctx context.Context, id, versionID string) (*PublishResult, error)
func (c *Client) UnpublishWorkflow(ctx context.Context, id string) error
func (c *Client) ArchiveWorkflow(ctx context.Context, id string) error
func (c *Client) Health(ctx context.Context) error // GET {BaseURL}/healthz, 5s
```
Wire JSON structs (`Workflow`, `Node`, `CreateResult`, `TestResult`,
`PublishResult`, `Execution`, `WorkflowPreview`, `RunResult`, `PinSchemas`)
live in `types.go` and mirror C2 result fields exactly. `PublishResult`
must tolerate an absent `publicationStatus` (instances < 2.50): field is
`*PublicationStatus`; fall back to comparing `ActiveVersionID`.

### C2: MCP wire contract (spec-anchored)

Endpoint: `{BaseURL}/mcp-server/http`. JSON-RPC 2.0 over streamable HTTP.
Headers on every POST: `Authorization: Bearer <APIToken>`,
`MCP-Protocol-Version: 2025-03-26`, `Accept: application/json,
text/event-stream`. Sequence: `initialize` -> `notifications/initialized`
-> `tools/call` as needed. Tool results arrive as
`result.content[0].text` holding JSON; the client parses that (fallback:
`result.structuredContent`). Tool names, params, result fields: verbatim
in `docs/plans/n8n-spec-refs/mcp-tools-reference.md` at these lines —
`search_workflows`:11, `get_workflow_details`:55, `execute_workflow`:118,
`test_workflow`:168, `prepare_workflow_pin_data`:212,
`publish_workflow`:244, `unpublish_workflow`:277,
`create_workflow_from_code`:1135, `update_workflow`:1199,
`archive_workflow`:1288. Client sends only the params the doc lists as
required/used; server normalizes.
// Owner: 01-promotion-engine/01-client.md
// Consumers: 02-fake, 03-breaker, 06-preview, 07-publish, 05-registry, 03-live-acceptance

### C3: breaker + fail-open semantics (frozen)

Package `n8n`, file `breaker.go`. States: closed / open / halfOpen, per
Client instance, mutex-guarded. Probe: `Health()`. Consecutive transport
failures >= 3 (threshold const `breakerThreshold`) -> open. While open,
every Client method returns `&APIError{Code:"breaker_open"}` WITHOUT a
network call except: the probe goroutine. Probe backoff on failure:
30s -> 60s -> 300s -> 900s cap; success -> halfOpen -> next successful
method call closes + resets backoff. Fail-open matrix (hard requirement
R1):
- Agent MCP path: not breaker-gated (separate MCP manager); connection
  errors surface as ordinary MCP error results. The catalog entry's own
  respawn caps already exist (internal/tools/mcp/mcp_respawn.go).
- Preview sweep: breaker open -> skip tick, log ONCE per outage episode
  (Warn at open-transition only), no plan state change, re-drive on close.
- Publish stage (post-approval): breaker open or any transient -> plan lands
  approved-unapplied (C4 stage) + promo-error marker; NOT failed; sweep
  re-drives when the breaker closes, then stops auto-retrying after one
  attempt (terminal handoff to user per R2). (Ruling 2026-12-25, review
  fix-wave A: approved-unapplied gains its production writer; a crash
  between durable approval and publish completion also lands recoverable —
  boot + periodic RecoverApprovedPromotions sweep re-drives
  approved-tested/approved-unapplied plans.)
- Drift loop: open -> skip cycle entirely, single episode log.
// Owner: 01-promotion-engine/03-breaker.md
// Consumers: 06-preview, 07-publish, 05-registry

### C4: promotion stage machine + plan Meta keys (frozen)

Plan-file Meta lines (preserved by `internal/plan` ExtraMeta round-trip;
see evolver-approval-actuator reference pitfall D). Keys (all optional,
one per line, `- key: value`):
```
promo-stage:     none | created | tested | approved-unapplied | published | failed
promo-error:     <stage where failure happened: create|test|publish>
                 (Ruling 2026-12-25: value may carry a transient-episode
                 suffix 'publish:transient[:<episodeID>]' — the six-key
                 census survives; grammar documented in publish.go.)
promo-wfid:      n8n workflow id (recorded the moment create returns)
promo-versionid: n8n draft version id the trace was produced from
promo-execid:    dry-run execution id
promo-applied:   RFC3339 (set only after published; mirrors evolver
                 "- applied:" idempotency marker)
```
Transitions: none -> created -> tested -> (human approves) -> published;
any stage failure -> failed + promo-error + (post-approval TRANSIENT
failure) -> approved-unapplied + promo-error: publish:transient[:<episode>]
(written atomically by markPublishTransient, ruling 2026-12-25: the frozen
stage gains its production writer; re-drive candidates accept stage in
{tested, approved-unapplied}; RecoverApprovedPromotions re-drives approved
plans parked at either without a consumed episode marker).
Workflow NAME is the natural idempotency key:
`meept-promotion/<proposal-id>` (deterministic; `<proposal-id>` is the
evolver proposal id `evo-<action>-<skill>-<seq>`). Re-preview on a
crashed-created stage first calls SearchWorkflows for the name and adopts
the found id instead of creating a duplicate.
// Owner: 01-promotion-engine/06-preview.md (author), 01-promotion-engine/07-publish.md (advance)
// Consumers: 09-bridge-cli, 03-live-acceptance

### C5: registry record (frozen)

Package `promotion`, file `registry.go`, SQLite at
`~/.meept/n8n-registry.db` (DSN with
`?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)` — mandatory,
modernc silently ignores mattn-style params). Table `promoted_workflows`:
`proposal_id TEXT PRIMARY KEY, plan_path TEXT, workflow_id TEXT NOT NULL,
approved_version_id TEXT NOT NULL, status TEXT NOT NULL
(published|drift|revoked|abandoned|not_found), drift_at TEXT,
last_checked TEXT, created_at TEXT NOT NULL`. API: `Upsert`, `Get`,
`ListActive`, `MarkDrift`, `MarkStatus`. Drift rule: live
`ActiveVersionID != approved_version_id` (or workflow missing/archived)
-> MarkDrift + one slog Warn naming workflow id; auto-remediation never.
// Owner: 01-promotion-engine/05-registry.md
// Consumers: 07-publish, 09-bridge-cli

### C6: scanner rules (frozen)

Package `promotion`, file `scanner.go`. Input: parsed n8n workflow
(nodes + connections + settings, as returned by get_workflow_details).
Output: `[]Finding{Rule, Severity(block|warn), NodeName, Detail}`.
Rules v1:
- `blocked_node` (block): node type in BlockedNodes list. Defaults:
  `n8n-nodes-base.executeCommand`, `n8n-nodes-base.readWriteFile`,
  `n8n-nodes-base.readBinaryFile`, `n8n-nodes-base.writeBinaryFile`.
- `host_not_allowed` (block): every `n8n-nodes-base.httpRequest` node
  URL host must be in AllowedHosts, or match the daemon callback pattern
  (`POST` to meept webhook route host).
- `dynamic_url` (block): HTTP node URL contains `{{` (template) and the
  static prefix fails AllowedHosts.
- `schedule_too_frequent` (block): cron expression parses to interval <
  MinInterval (default 300s). Unparseable cron -> warn, not block.
- `too_many_nodes` (warn): > MaxNodes (default 40).
- `credentials` (warn, informational): list from create response —
  rendered into the plan, never blocks.
Config struct (package-local, fed from C9): AllowedHosts, BlockedNodes,
MinInterval, MaxNodes. Publish refuses on ANY block finding (no per-plan
override; operator fixes the config — R3 security posture).
// Owner: 01-promotion-engine/04-scanner.md
// Consumers: 07-publish, 03-live-acceptance

### C7: error classification (frozen)

`APIError.IsTransient()`: true for Code in {"TRANSPORT", "breaker_open",
"HTTP_429", "HTTP_500", "HTTP_502", "HTTP_503", "HTTP_504"} or
`context.DeadlineExceeded` wrapping. Everything else (validation 4xx,
`review_required`, policy refusals, unknown) is TERMINAL: the stage
machine records failed + surfaces to the user; no auto-retry (R2).
// Owner: 01-promotion-engine/01-client.md
// Consumers: 03-breaker, 06-preview, 07-publish

### C8: proposal type + reflection mapping (frozen)

`internal/skills/lifecycle/types.go`: new
`ProposalPromote EvolutionProposalAction = "promote_workflow"` beside the
existing four (types.go:164-172). `mapReflectionType` (evolver.go:370-380)
gains `case "n8n_promote": return ProposalPromote, "promote_workflow",
true`. Candidate content for promote plans is the n8n Workflow SDK code
fence, extracted from the reflection proposal `Change` field. Verifier
action string `promote_workflow` passes the verifier gate unaltered
(no skill-existence verification applies; note it in code comment).
// Owner: 01-promotion-engine/08-proposal-type.md
// Consumers: 06-preview, 09-bridge-cli

### C9: config surface (frozen keys)

`config/mcp_servers.json5`: entry `name: "n8n"`, `type: "http"`,
`enabled: false`, url
`http://REPLACE-WITH-CT-IP:5678/mcp-server/http`,
`headers: {Authorization: "Bearer ${N8N_MCP_AGENT_TOKEN}"}`, category
"automation", description per loader conventions (read ServerConfig
struct first — field names are the authority, not this sketch).
Daemon config `[n8n]` block (schema keys, wired in 09-bridge-cli):
`enabled` (default false), `base_url`, `promoter_token` (secrets
resolver name, never inline), `preview_interval` (default 5m),
`drift_interval` (default 24h), and `[n8n.promotion]` subkeys mirroring
C6 config struct field names. Builder tools MUST NOT be allowlisted to
any agent (AGENTS.md/feature-doc states it; nothing enforces per-agent
allowlists in this tree — that's reviewer precedent, follow the
additional_tools frontmatter pattern).
// Owner: 02-surface-docs/01-catalog-entry.md (json5+test), 09-bridge-cli (schema)
// Consumers: 03-live-acceptance

### C10: callback envelope (documented contract; tested only)

n8n workflow -> meept `POST /api/v1/webhooks/{bot-id}` body (JSON, <=1MiB):
```json
{"n8n_workflow_id": "...", "n8n_version_id": "...",
 "n8n_execution_id": "...", "purpose": "promotion-round-trip",
 "data": { }}
```
The employee webhook trigger currently passes the RAW body as the bot
prompt (`internal/employee/webhook_trigger.go:172-175`) — accepted
trade-off, mitigated by restricted bot persona; the conformance leaf
documents + pins current behavior, it does NOT add parsing.
// Owner: 02-surface-docs/03-callback-conformance.md
// Consumers: 03-live-acceptance

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01-promotion-engine/ | branch | — | — | — | — |
| 01-promotion-engine/00T-gate-tests | leaf | none | 25K | E |
| 01-promotion-engine/01-client | leaf | 00T committed | 45K | A |
| 01-promotion-engine/02-fake | leaf | none (contracts only) | 40K | B |
| 01-promotion-engine/03-breaker | leaf | 01 | 25K | A |
| 01-promotion-engine/04-scanner | leaf | 00T | 30K | C |
| 01-promotion-engine/05-registry | leaf | 00T, 02 (tests need fake? no — pure store) | 30K | C |
| 01-promotion-engine/06-preview | leaf | 01,02,03,05,08 | 55K | A |
| 01-promotion-engine/07-publish | leaf | 01,03,04,05,06 | 50K | A |
| 01-promotion-engine/08-proposal-type | leaf | 00T | 30K | D |
| 01-promotion-engine/09-bridge-cli | leaf | 06,07,08,09-schema | 55K | F |
| 02-surface-docs/ | branch | — | — | — | — |
| 02-surface-docs/01-catalog-entry | leaf | none | 35K | G |
| 02-surface-docs/02-skills-and-feature-doc | leaf | catalog + actuator landed | 30K | H |
| 02-surface-docs/03-callback-conformance | leaf | none | 25K | G |
| 03-live-acceptance | leaf | ALL + a real n8n instance available | 45K | on demand |

Waves (branch 01 inside, promotion engine is one branch):
- Wave 1: 00T-gate-tests (branch 01 gate), 02-fake, 04-scanner,
  08-proposal-type, 02/01-catalog-entry, 02/03-callback-conformance.
- Wave 2 (after gate commit): 01-client, 05-registry.
- Wave 3: 03-breaker.
- Wave 4: 06-preview, 07-publish (file-disjoint: preview.go vs publish.go).
- Wave 5: 09-bridge-cli.
- Wave 6: 02/02-skills-and-feature-doc (needs final tool/key names).
- Wave 7: 03-live-acceptance (ON DEMAND: dispatch only when an operator
  supplies the leaf's Inputs block — a reachable n8n instance URL,
  promoter token, service-stop mechanism).

## Requirement Traceability

| Req | Source (user words) | Plan element | Verified by |
|-----|---------------------|--------------|-------------|
| R1 | "a down n8n system fails open (doesn't block)" | C3 breaker + fail-open matrix | 03-breaker unit tests (open->skip->recover), 06-preview sweep test with fake down |
| R2 | "n8n creation can be retried (reattempt decision pushed to the user)" | C4 stage machine, C7 classification, 09 CLI retry/retry-all/abandon | 07-publish tests (terminal failure -> approved-unapplied + no auto republish; retry re-drives), 09 CLI tests |
| R3 | "auto-publishing ... same step count as skill creation/update" | preview-then-approve-once flow (06 + bridge) | 06/07 gate tests: one ApprovePlan call reaches published; second call idempotent |
| R4 | security split (agent execute-only, builder actuator-only) | C9 allowlist rule, dedicated member user | 02/01-catalog-entry test (namespaced tool list), 02/02 feature-doc states it, 03-live cell verifies |
| R5 | round trip (data in, work, result back) | C10 envelope, existing webhook route | 02/03-callback-conformance test pins accept path |
| R6 | works without a running n8n during build | fake server (02), all leaves httptest-only | whole tree builds with `go test ./internal/integrations/... -count=1` green offline |

## Dispatch Protocol

Run in the isolation worktree (MANDATORY, shared repo):
`git worktree add .hermes/worktrees/n8n-promotion -b plan/n8n-promotion`
from `~/git/meept`. Every leaf brief names the absolute
worktree path as working directory. Per leaf:

1. Read the leaf doc + this master's contracts section.
2. Dispatch via `delegate_task` (tasks: one entry per ready leaf up to
   the cap; brief = goal + full leaf doc + contracts verbatim + "Do NOT
   commit. Do NOT run git add." + exact verify commands).
3. Review in-session (main model): read the diff, run the leaf's verify
   commands, check contract conformance, check for artifacts.
4. Orchestrator commits ONLY after review passes; stage the leaf's exact
   files. Message: `feat(n8n): <leaf name>` / `test(n8n): ...`.
5. Update the Completion Tracking Table (statuses: PENDING |
   TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS | IMPLEMENTED |
   REVIEWED | COMPLETE | BLOCKED).
6. Leaf-reported `## Discovered issues`: file a GitHub issue per NEW
   problem at discovery (standing owner rule), record the issue number in
   the tracking notes.

Gate-protocol note (deviation from per-impl-leaf test leaves, owner-
visible): one 00T gate leaf per code branch carries the unit-test
skeleton for the branch; contract C1-C8 signatures are frozen in this
master so gate tests can compile-fail RED immediately. Implementation
leaves make their package's gate tests green as their first task and add
their own fine-grained tests inline. Gate tests may not be deleted or
weakened; suspected-wrong gate test -> report to orchestrator.

## Coding Conventions

- Go 1.x per go.mod (do not pin toolchain); `modernc.org/sqlite` DSN rules
  per C5; `encoding/json` (no new deps); table-driven tests, testify NOT
  required — match the package-local style you find (grep one existing
  test file first).
- Every new package dir needs an `e2e/manifest.json` path_map row BEFORE
  its first commit (new-package census) — assigned to 01-client T5 which
  adds rows for n8n, n8n/fake, n8n/promotion in one edit (manifest.json
  is a hot file: ONLY that leaf edits it).
- No heredocs in execute_code; write files with write_file.
- Comments: cite the spec ref file + section when pinning wire semantics
  ("docs/plans/n8n-spec-refs/mcp-tools-reference.md §test_workflow").
- Daemon wiring additions follow the three-site sweep rule (RegistryConfig
  field + createLoop opts + verifier childOpts) ONLY for agent-facing
  tools; the promotion client is daemon-internal, so it wires through
  Components like SkillEvolver does — see internal/daemon/
  evolver_approval_bridge.go for the shape.

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 01/00T-gate-tests | COMPLETE | 1 | co-committed per u1000 precedent; scanner gate passes with ZERO edits after C6 ruling; breaker+stage gates parked .scratch/ until their leaves |
| 01/01-client | COMPLETE | 1 | GetExecution widened per spec ruling (C1 amended); private codec (transport reuse rejected: SSRF blocks LAN) |
| 01/02-fake | COMPLETE | 1 | six traps modeled; +workflowId enforcement; errors-gate fixes at commit prep |
| 01/03-breaker | COMPLETE | 1 | gate green unedited; testhelper fixed toward its own doc pin (gate-vs-code contradiction, protocol lesser->greater); HTTP_5xx transient but non-tripping per C3 wording |
| 01/04-scanner | COMPLETE | 1 | aligned to *n8n.Workflow by ruling; edge battery rebuilt (23-case cron matrix) |
| 01/05-registry | COMPLETE | 1 | WAL+two-handle proven; DriftClient=WorkflowView projection (adapter lands at 09) |
| 01/06-preview | COMPLETE | 1 | stage gate un-parked green; parser hyphen-fix (promo-* keys were SILENTLY STRIPPED — latent trap for any hyphenated Meta key); double-create prevented; N8nClient/PlanSource seams frozen for 09 |
| 01/07-publish | COMPLETE | 1 | pinned-version guard + fetched-graph enforcement scan + activation await; R2 split: promo-error VALUE-encoded (six-key wire contract kept); registry-before-Meta ordering ruling; stale-marker NOTE for 09 |
| 01/09-bridge-cli | COMPLETE | 1 | 0131bb4d9; deadcode ruling: writeStage redirected to real writer in gate test, PromoWorkflowName deleted — both lanes ZERO hits, no baseline entries; #331 filed (plan re-render drops sections) |
| 01/08-proposal-type | COMPLETE | 1 | prompts+guard+id-roundtrip green; full lifecycle suite green |
| 02/01-catalog-entry | COMPLETE | 1 | 261b4ba61; counts 23/8/15 measured; Q1: headers expressible, env-expand at load (token materializes in RAM; ${secret:} resolver is stdio-only) |
| 02/02-skills-and-feature-doc | COMPLETE | 1 | two skills parse-verified (risk=medium, 6/5 examples); round-trip + namespace doc sections; requires-tools omitted deliberately (disabled catalog would refuse load in the outage scenario taught) |
| 02/03-callback-conformance | COMPLETE | 1 | 3ac559aa6; FINDING: webhook route bearer-REQUIRED by default config |
| 03-live-acceptance | COMPLETE | 3 | T0-T6 executed on a real instance 2026-12-27/28. Two live bugs found+fixed (phantom-approved precondition; halfOpen quiet-system deadlock — 4c03b82d1). Round trip proven both halves. DEVIATIONS: one CLOSED 2026-12-28 (instance NODES_EXCLUDE blocks executeCommand + local file nodes, verified refusal + positive control — note n8n's var is NODES_EXCLUDE, replaces defaults); one OPEN (owner GUI): actuator still uses the owner-scoped MCP key instead of a `meept-promoter` member user — public-API user creation 401s with the MCP-audience token by design. Cleanup: both test workflows unpublished+archived, registry abandoned |

> **Status honesty (updated 2026-12-28):** the Test Gate rows below were
> flipped from UNRUN to VALIDATED on 2026-12-28 with recorded executions
> (unit suites through the review wave, live cells from the T0-T6
> acceptance run of 2026-12-27/28). The original UNRUN warning (2026-12-27,
> bughunt0927 scope-H docs-truth audit, finding H-02) stands as history:
> flip a row only when its run is recorded here.

## Review + fix waves (2026-12-25, post-build)

5-axis read-only review (contracts / spec / security / gate-integrity /
wiring) + 3-agent parallel fix wave. Outcome: contracts C1/C2/C4-C9 clean,
gate tests non-vacuous, runtime green under race+repeats. Fixed:
BLOCKER scan-vs-pinned-version mismatch at publish (draft-moved refusal);
R2 crash-gap (approved-unapplied now written on post-approval transient +
boot/periodic RecoverApprovedPromotions + orphan-live boot warn); builder
tools engine-enforced (mcp allowed_tools/denied_tools, catalog n8n deny
list); token read-side masked (save round-trip = #332); fake spec fixes
(nodeGroups rename + key-subset pin, filters enforced, param validation,
citation corrections); skills requires-tools asymmetry; daemon
boot/shutdown hygiene + wiring tests. Commits: b7a942d40, 4ee2573f1,
9faab05d0 (+ doc amendments in-tree). Issues filed during waves: #328,
#331, #332. Deadcode lanes: zero hits for integrations + tool_filter
(isEmpty given a real fast-path caller).

## Integration Test Plan

All in the worktree, after every leaf REVIEWED:

1. `go build ./... && go vet ./...` clean.
2. `go vet -tags e2e ./e2e/...` clean; `go test ./internal/integrations/n8n/... -count=1` green offline (fake only — no network).
3. `go test ./internal/skills/lifecycle/ -run Evolver -count=1` green
   (proposal-type addition, no regressions).
4. Bridge wiring proof: `go test ./internal/daemon/ -run 'N8n|Promotion' -count=1`.
5. `make agents-check graphs-check docs-check` — after 02/02 runs
   `make docs-generate` + llmdoc regen.
6. End-to-end fake: one test (`07-publish` e2e-flavored package test)
   driving submit -> preview sweep -> approve -> publish against the
   fake, asserting plan Meta transitions none->created->tested->published
   + registry row + audit line format.
7. Live acceptance: leaf 03 cells (on demand, environment-neutral inputs).

## Test Gate

| Feature | Unit test (00T file) | Behavior test | Status |
|---------|---------------------|---------------|--------|
| Client wire mapping | client_contract_test.go (per-tool request shape + result parse vs C2 citations) | fake conformance in fake's own test | VALIDATED 2026-12-25..28 (repeated green incl -race; review axis-4) |
| Breaker | breaker_test.go (threshold, open-skip, backoff series, halfOpen) | sweep-with-down-fake in preview tests | VALIDATED (unit + live T6 episode 2026-12-28) |
| Scanner | scanner_test.go (every rule, block/warn) | publish-refused in publish tests | VALIDATED (unit; live refuse path exercised via host_not_allowed finding render) |
| Stage machine | stage_test.go (C4 transitions incl. adopt-on-crash) | TestPublishFullTransitionChain | VALIDATED (unit + full live chain twice) |
| Proposal type | evolver_promote* tests | approve->apply bridge daemon test | VALIDATED (suite + live bridge dispatch) |
| Registry | registry_test.go (WAL dsn, drift marks) | abandon/revoke live verbs | VALIDATED (unit + live rows/abandon) |
| Fail-open (R1) | per-package above | live T6 cells | VALIDATED LIVE 2026-12-28 (outage: preview silent, approve parked, fast refusal; halfOpen deadlock found+fixed 4c03b82d1) |
| Callback (R5) | — | TestCallback* goal-loop suite | VALIDATED (suite + live 202/round acceptance) |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|----------------|
| 01/00T-gate-tests | 25m | 60 | full (test design against frozen contracts) | none |
| 01/01-client | 30m | 90 | full | none |
| 01/02-fake | 25m | 80 | full (state machine fidelity) | none |
| 01/03-breaker | 20m | 50 | low - contract-pinned wiring | none |
| 01/04-scanner | 20m | 50 | full (cron/URL edge cases) | none |
| 01/05-registry | 20m | 50 | low - store pattern exists | none |
| 01/06-preview | 30m | 100 | full | none |
| 01/07-publish | 30m | 100 | full | none |
| 01/08-proposal-type | 20m | 60 | low | shared lifecycle pkg: read evolver.go dispatch sites first |
| 01/09-bridge-cli | 30m | 110 | full | `go vet ./...` after wiring (three-site check N/A — daemon-internal) |
| 02/01-catalog-entry | 25m | 70 | low - pattern documented | doc-count sweep + `make docs-build` (~100s, declared bounded) |
| 02/02-skills-and-feature-doc | 25m | 50 | low | `make docs-generate` (~2m, declared bounded) |
| 02/03-callback-conformance | 15m | 40 | low | none |
| 03-live-acceptance | 45m | 120 | full | bounded waits for CT boot/publish polling |

Dispatch policy: children run under the no-progress stall watchdog, no
wall-clock cap; steer at ~1.5x the wall budget above, audit at 2x tool
calls. Review in-session (main model) after every leaf; commit per leaf.

## Review Checklist

- [ ] Every leaf's verify commands re-run by the orchestrator, PASS states match
- [ ] Contracts C1-C10 honored exactly (signatures, Meta keys, DSN, names)
- [ ] No leaf committed (git authorship = orchestrator only)
- [ ] Gate tests never weakened/deleted (diff-check 00T files at merge)
- [ ] R1: no code path BLOCKS on n8n being down (grep: any <-chan wait,
      any retry loop without breaker check)
- [ ] R2: every terminal failure leaves a user-visible plan state + error
      text; no failure path auto-retries a terminal error
- [ ] R3: exactly one ApprovePlan call per promotion to reach published
- [ ] Security: no builder-tool names in any agent allowlist; token via
      secrets resolver, never inline in json5 (env placeholder is the
      documented pattern — check ServerConfig header support)
- [ ] `## Discovered issues` reviewed; GitHub issues filed
- [ ] No debug artifacts, no TODOs, no line-number corruption in written files

## Open Questions

- Q1: Does ServerConfig (internal/tools/mcp) support static `headers`
  with env expansion for the http transport? 02/01 must verify against
  the struct first; if unsupported, document the blocker as a discovered
  issue and fall back to per-machine user-tier config.
- Q2: MCP `initialize` tool-list assertion — do we need `tools/list` at
  connect to prove the builder tools are present (instance version gate)?
  Default: no runtime gate; live-acceptance covers it.
- Q3: Should the preview sweep emit `plan.update` events so the CLI/TUI
  approval list refreshes, or is poll-on-open sufficient? Default:
  sufficient (approve reads the plan file fresh).

## Notes

- Operator note (first live run 2026-12-27/28): the operator's lab also
  points an EXTERNAL automation client (Hermes) at the same instance with
  a broad authoring connection. Keep any such connection SEPARATE from
  both meept connections (agent + actuator); one fat credential shared
  across them would defeat C9. This is guidance, not a repo dependency —
  acceptance never requires that external client to exist.
- create_workflow_from_code auto-sets `availableInMCP: true` and
  auto-assigns credentials (spec ref line 1188, 1186): the sandbox-project
  user is what confines both. This is why C9 mandates a dedicated member
  user for the promoter connection.
- `update_workflow` on MCP takes partial ops, not SDK code — post-publish
  agent edits to promoted workflows are allowed only via update ops on the
  SANDBOX workflows, and every such edit produces a new draft version;
  drift detection (C5) catches unapproved re-publishes automatically
  because the live version will not equal the approved one.
- Version floor: scoped API keys need n8n >= 2.14 and the Workflow SDK
  MCP tools >= 2.12 — acceptance cells record the tested instance's
  version in their findings table (never in repo files).
