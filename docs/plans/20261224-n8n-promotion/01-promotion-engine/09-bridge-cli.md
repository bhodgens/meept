# Daemon Bridge + Operator CLI - Implementation Leaf

> **For the implementing agent:** Implement per contracts; wire-only leaf
> (plus one e2e new-package row? NO — manifest owned by 01-client; if the
> census still complains, report as deviation). Do NOT commit.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** daemon component wiring (client + sweeper + drift + bridge
  branch + config schema `[n8n]`) and the `meept` CLI command group.
- **Dependencies:** 06, 07, 08 merged
- **Estimated Context:** 55K
- **Budget:** wall 30m | tool calls 110 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** F

## Goal

Make the engine RUN inside the daemon and give the operator the
reattempt controls (R2). This leaf also flips deadcode-baseline lines:
everything exported-but-unwired by earlier leaves gets its real caller
HERE (unwired = not complete, pitfall-49).

## Context

- Config: internal/config schema.go pattern for a new `[n8n]` block with
  NormalizeDefaults; duration keys beware the json5-landmine reference
  (config-json5-duration-landmine) — use the repo's duration parse.
  Key list in master C9.
- Components: internal/daemon/components.go — construct client when
  `n8n.enabled` + base_url + token resolve (secrets store pattern:
  promoter_token is a selector name, not inline; check how other
  providers resolve secrets). Nil-safe everywhere: enabled=false -> no
  client, no sweepers, bridge promote branch returns a clear "n8n not
  configured" error (plan -> failed, user-visible).
- Bridge branch: internal/daemon/evolver_approval_bridge.go handler —
  after resolving p + provenance, dispatch: action==promote_workflow ->
  promotion.PublishApproved(...); else existing ApplyApprovedPlan. Keep
  actuator-failure-never-propagates + existing audit unchanged.
- Sweeper lifecycle: Start after components ready (post plan-system,
  same ordering note as initializeSkillEvolver); StopAll drains.
- CLI (cmd/meept or the agents/plans command package — grep `plans
  approve` handler and copy shape):
  - `meept n8n status` — breaker state, configured?, workflows count
  - `meept n8n retry <plan-id>` / `retry-all` — manual re-drive (publish
    or preview stage as appropriate) via RPC
  - `meept n8n abandon <plan-id>` — unpublish-if-published +
    archive workflow + MarkStatus(abandoned) + plan reject with reason
  - `meept n8n revoke-all` — registry ListActive -> Unpublish each +
    MarkStatus(revoked); per-item errors listed, never abort
  - `meept plans list` already shows pending; extend its row rendering
    ONLY if trivial — otherwise document that promotion plans appear
    there by action name.
- RPC: new handlers `n8n.status`, `n8n.retry`, `n8n.abandon`,
  `n8n.revoke` in the rpc package per rpc-package-patterns; TUI/GUI
  surfaces = follow-up GitHub issue, not this tree (document in
    feature doc leaf).

## Verified Anchors

- internal/daemon/evolver_approval_bridge.go (branch site)
- internal/daemon/daemon.go:1880-1910 (HTTP mounts; initializeSkillEvolver ordering)
- config pattern: internal/config/schema.go Plans block

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Wired daemon: sweeper + drift + bridge + CLI/RPC; config keys C9.
- No new exported engine APIs (consumes C1/C4/C5/C7 exactly).

### What This Leaf Consumes

- [C4] Meta keys, [C5] registry API, [C9] config keys.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | config block | Modify: internal/config/schema.go (+defaults test) | `go test ./internal/config/ -run N8n` | unknown fields | defaults: enabled=false, intervals per C9 | |
| T2 | components + sweepers | Modify: internal/daemon/components.go (+lifecycle) | `go build ./...` | - | boot log line `n8n promotion sweepers started interval=...` when enabled | |
| T3 | bridge branch | Modify: internal/daemon/evolver_approval_bridge.go | `go test ./internal/daemon/ -run 'Evolver|N8n|Promotion'` | branch missing | approve promote plan -> PublishApproved called (stub client assert); human-plan + skill-branch paths regression-green | |
| T4 | RPC + CLI | Create: rpc handlers file(s); Modify: cli command group | `go test ./internal/rpc/ -run N8n` + `go run ./cmd/meept n8n status` (enabled=false prints not-configured, exit 0) | missing | all four verbs respond; retry honors C7 (terminal refused with reason) | |
| T5 | deadcode + opt-in-defaults registry | Modify: deadcode baseline; docs/agents/opt-in-defaults.md | repo gates | - | gates green | owner attribution note per convention |
| T6 | feature docs | Create: docs/workflows/n8n-promotion.md + AGENTS.md pointer + docs-check | `make docs-check` | gate | generated docs include n8n packages (run make docs-generate) | content = the corrected security model + round-trip + fail-open matrix (from this master) |

## Self-Verification Checklist

- [ ] enabled=false (default) = byte-identical behavior vs pre-leaf
- [ ] token from secrets selector; NEVER in config value or logs
- [ ] retry-after-recovery hook registered on the breaker episode
- [ ] `go vet ./... && go vet -tags e2e ./e2e/...` clean; deadcode gate green
**DO NOT COMMIT.**

## Completion Report Format

1. Files touched 2. Verify outputs (all six) 3. Deviations

## Review Checklist (For Review Agent)

- [ ] three-site sweep N/A verified (daemon-internal, no new agent tools) — say so in report
- [ ] bridge keeps skill path untouched (read both branches in diff)
- [ ] opt-in-defaults doc row added (enabled=false ships dark)
- [ ] CLI outputs name plan id + stage + reason (the reattempt UX, R2)

## Notes

- This leaf is the completion proof for pitfall-49: every engine symbol
  gains a production caller HERE or gets deleted, no baseline hugging.
