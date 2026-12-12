# Fixer 2 — Supervisor fleet wiring (bughunt 2026-12-04, scope A)

Wave: verified at HEAD `14f755160`, fixed and committed at HEAD `8fa18cda3` (two
sibling commits landed mid-flight; gates re-run at the fix's parent and at the
resulting HEAD).

## Verified findings (both real at verification HEAD)

- **H2 — per-employee `supervisor_model` / `supervisor_retry_budget` have no
  producer.** Confirmed: `grep -r supervisor internal/agents/` returned zero
  production hits; `agents.AgentMetadata` carried `RefusalModel` only;
  `definitionToSpec` (registry.go:1973) and `mergeSpec` (registry.go:1833)
  copied the refusal twin and skipped the supervisor twins, while the
  consumer predicates (`supervisorRefForSpec` supervisor_fleet.go:61,
  the budget reader supervisor_hook.go:231) were live. Documented keys
  parsed as unknown YAML and vanished.
- **M3 — judge dial drops the credential surface.** Confirmed at
  supervisor_judge.go:350-354: `llm.NewClient(&llm.ModelConfig{BaseURL,
  ProviderID, ModelID})` from the fully-resolved `mc`
  (`resolver.ResolveRef`), discarding `APIKey`/`ExtraHeaders`/
  `OAuthProvider`/`Timeout`/`MaxTokens`. Client auth (client.go:2520-2544)
  sends `Authorization: Bearer` only from `cfg.APIKey` or the OAuth token
  resolver, so a keyed cloud judge 401s every turn and the lane fail-opens
  with `why=error` forever.

## Fixes

### H2 (whole chain)

- `internal/agents/models.go` — added `AgentMetadata.SupervisorModel`
  (`yaml:"supervisor_model,omitempty"`) and
  `AgentMetadata.SupervisorRetryBudget`
  (`yaml:"supervisor_retry_budget,omitempty"`). The underscore keys parse
  NATIVELY via the yaml tag — exactly the refusal_model twin's shape, so
  **no** `parseMetadata` altMeta/camel variant is added (read the parser
  first: `refusal_model` has no alt form either).
- `internal/agent/registry.go` `definitionToSpec` — maps both fields onto
  the spec beside `RefusalModel`.
- `internal/agent/registry.go` `mergeSpec` — the refusal twin's exact merge
  shape: non-empty string / non-zero int override wins, omission preserves
  the base. 0 = inherit the global `refusal_supervisor.retry_budget`
  (default 1), so 0 can never be an explicit override value.
- **Discovery shadowing rule** — read how `RefusalModel` flows through
  discovery (discovery.go:194-210): it is deliberately ABSENT from the
  additive union list (`AdditionalTools`/`AvailableSkills`/
  `PromptComponents`/`Intents` only; `Groups`/`ModelAlias` likewise), so
  scalars take the higher-priority tier OUTRIGHT. `SupervisorModel` gets
  the same scalar-replacement semantics by construction (the new fields are
  also absent from the union list); pinned by a shadowing test proving a
  stale bundled tier's `supervisor_model` does not survive a user-tier
  de-scope. `SupervisorRetryBudget` follows the same rule (0 on a
  higher-tier omission = inherit-at-merge, matching the merge contract).

### M3 (credential surface)

- `internal/agent/supervisor_judge.go` — extracted
  `supervisorJudgeClientConfig(mc) *llm.ModelConfig`: full-value copy of
  the resolved config (`cfg := *mc`), so APIKey, OAuthProvider, Timeout,
  MaxTokens and every other carried field ride into the dial; ExtraHeaders
  deep-copied so the resolver's SHARED model config is never aliased or
  mutated. nil mc => nil (the dialer's existing guard stays the fail-open
  path). `dialSupervisorJudge` now builds `llm.NewClient(
  supervisorJudgeClientConfig(mc))`. This mirrors the credential posture of
  the ProviderManager's `createChatterFor` (which wires
  `WithTokenResolver`/`WithExtraHeaders`/`WithTimeout` from the same
  ModelConfig fields). Sibling sites in supervisor_actions.go are owned by
  another fixer and were NOT touched (noted for the wave coordinator: the
  same 3-field reconstruction exists at supervisor_actions.go:234/304/347).

## Pins (red-proofed, non-vacuous)

- `internal/agents/parser_supervisor_test.go` — RED state confirmed by
  compile failure (`AgentDefinition has no field SupervisorModel`) BEFORE
  the fields existed; GREEN after. Pins: parse through the REAL
  `ParseAgentText` (both keys, plus absent-key zero values), and the
  discovery shadowing de-scope case.
- `internal/agent/supervisor_metadata_pin_test.go` — RED state confirmed
  (`supervisorJudgeClientConfig` undefined) before the fix. Pins:
  metadata->spec through the real parser + `definitionToSpec` (T1),
  mergeSpec override-wins and omission-preserves both directions (T2/T3),
  and the client-config credential surface (T4: APIKey, OAuthProvider,
  ExtraHeaders per-key, Timeout, MaxTokens, identity fields; T5:
  ExtraHeaders deep-copy — mutating the built map must not leak into the
  resolver's shared config; T6: nil => nil).

## Gates

- `go test -count=1 ./internal/agents/` — ok (re-run at final HEAD: ok).
- `go test -count=1 ./internal/agent/` — ok (re-run at final HEAD: ok).
- `go build ./...` — ok at final HEAD (sibling commits landed after mine).
- `make agents-check` — OK.
- gofmt clean on all touched files.

## Commit

- `43146f44d` — `fix(bughunt): per-employee supervisor frontmatter keys
  reach the fleet spec (H2); judge dial carries the credential surface
  (M3)` — explicit paths only: internal/agents/models.go,
  internal/agents/parser_supervisor_test.go, internal/agent/registry.go,
  internal/agent/supervisor_judge.go,
  internal/agent/supervisor_metadata_pin_test.go.

## Process notes / issues

- **registry.go collision rule followed**: `git log --oneline -3 --
  internal/agent/registry.go` + hunk re-read immediately before both
  edits; HEAD had not moved; no sibling edits observed during my window.
- **First commit attempt hit the 180s foreground timeout** while the
  20-check pre-commit hook suite ran (go build + consumer tests over staged
  packages are slow); the retry with a 600s timeout passed all checks. One
  commit raced a sibling index write and left `.git/index.lock`; the lock
  was a stale artifact of the timed-out process (verified no git process
  held it) and was removed; the commit itself landed cleanly with the exact
  intended file set (verified via `git show --stat`).
- Untouched per ownership rules: loop.go, supervisor_actions.go /
  supervisor_hook.go / loop_refusal.go, internal/daemon/**, internal/llm/**,
  ui/**, config/meept.json5, internal/config/schema.go, docs/generated/*.
