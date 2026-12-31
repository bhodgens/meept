# Prerequisites: Config Writer + Credential Resolution - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit. Do NOT run git add. Do NOT use
> read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back. Report files
> touched, verify output, and deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Add `internal/configwrite` (comment-preserving JSON5 edit) and
  fix #573 (model config write leaks expanded secrets) and #574 (credential
  store never read).
- **Dependencies:** 00T-engine-tests.md validated
- **Estimated Context:** 80K
- **Budget:** wall [25m] | tool calls [120] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

Deliver C2 (`configwrite.Edit`, `configwrite.Path`) and C3 (credential
resolution order), then make `ModelService.SetDefault`/`Remove` use C2 and
make provider loading read the credential store. The gate tests in
`e2e/suites/setup-config-writer` and `e2e/suites/setup-credentials` must
turn GREEN without edits.

## Context

- `github.com/tailscale/hujson` is already in go.mod and exposes
  `Parse`, `Find`, `Patch`, `Pack`, `Format` on `hujson.Value`.
- `internal/services/model_service.go:264` `writeConfig` marshals the
  loaded (expanded) config to `~/.meept/models.json5` with 0644 (#573).
- `internal/llm/providers.go:286` `LoadProvidersConfig` expands env vars at
  line 295 before unmarshal.
- `internal/llm/credentials.go:18` defines the store (`credentials.json`,
  0600, atomic).
- `internal/daemon/components_boot_stages.go:132` wires
  `llm.SetEnvScriptResolver` at boot - the credential store hook goes
  beside it.

## Verified Anchors

- `internal/services/model_service.go:46` - `NewModelService(configPath, stateDir)`.
- `internal/services/model_service.go:173` - `SetDefault` (calls `writeConfig`).
- `internal/services/model_service.go:194` - `Remove` (calls `writeConfig`).
- `internal/services/model_service.go:264` - `writeConfig` (the bug).
- `internal/llm/providers.go:316` - `LoadProvidersConfigDefault` (bundled + user overlay).
- `internal/llm/providers.go:695` - `SetEnvScriptResolver` (pattern to copy).
- `internal/daemon/components_boot_stages.go:132` - boot wiring.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// package configwrite (internal/configwrite)
func Path(name string) string // $MEEPT_HOME/<name>, creates dir mode 0700
func Edit(path string, fn func(*hujson.Value) error) error

// package llm (internal/llm)
func SetCredentialStore(store *CredentialStore) // nil-safe global overlay
```

### What This Leaf Consumes

- C2, C3 from ../../master.md.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Create `internal/configwrite` | Create `internal/configwrite/configwrite.go`; modify `AGENTS.md` package table | `go build ./internal/configwrite/` | package missing | builds | `Edit` reads raw bytes, `hujson.Parse`, calls `fn`, `Pack`, writes temp+rename with 0600, saves `<path>.bak` once per call when content changed; `Path` honors `$MEEPT_HOME` else `~/.meept` |
| T2 | Fix #573 in ModelService | Modify `internal/services/model_service.go:173-285` | `make e2e-fast-area AREA=setup-config-writer` | gate tests RED | GREEN | `SetDefault` edits only the top-level `model` key in the user file via `configwrite.Edit`; `Remove` deletes `providers.<id>.models.<model>` and the provider when empty; no `json.Marshal` of the loaded config; path uses `s.configPath` when set else `configwrite.Path("models.json5")` |
| T3 | Credential resolution C3 (#574) | Create `internal/llm/credres.go`; modify `internal/llm/providers.go:316-340`; modify `internal/daemon/components_boot_stages.go:128-145` | `make e2e-fast-area AREA=setup-credentials` | gate tests RED | GREEN | `LoadProvidersConfig*` overlays `store.Get(providerID)` onto `provider.Options.APIKey` after unmarshal; daemon calls `llm.SetCredentialStore` beside `SetEnvScriptResolver`; nil store is a no-op |

## Self-Verification Checklist

- [ ] `go build ./...` passes
- [ ] `make e2e-fast-area AREA=setup-config-writer` passes
- [ ] `make e2e-fast-area AREA=setup-credentials` passes
- [ ] `make agents-check` passes (new package row)
- [ ] Gate tests untouched
- [ ] No `json.Marshal` of `ProvidersConfig` remains in `model_service.go`

**DO NOT commit.** The orchestrator handles git.

## Completion Report Format

1. Files touched
2. Verify commands + last 20 lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C2 and C3 signatures exact
- [ ] `${VAR}` text preserved; no expanded secret written
- [ ] Mode 0600, atomic write, backup
- [ ] Credential store overlay does not mutate the store or log keys
- [ ] Removed `writeConfig` has no callers left

Output: APPROVED or gaps with file:line.

## Notes

- `hujson.Value.Patch` takes a JSON patch byte slice; `Find` takes a JSON
  pointer path like `/providers/openai/models/gpt-4`. When deleting a node
  through `Find`, nil-check the result.
- Do not change `LoadProvidersConfigDefault` merge semantics between bundled
  and user files; only add the credential overlay.
