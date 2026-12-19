# Docs and Registry Guard - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Docs-only plus one small Go guard test. Do NOT
> commit. Do NOT run git add. Do NOT use read_file on existing source files —
> explore with search_files or terminal cat. Write each file once and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Update theming docs for 8 variants + /theme + matte; add a
  guard test that fails if any consumer hard-codes the variant list again.
- **Dependencies:** 01-04, 06-08 (documents shipped behavior)
- **Dispatch note:** starts ONLY after leaves 03, 07, 08 all commit.
- **Estimated Context:** 25K
- **Budget:** wall 15m | tool calls 40 | thinking low
  (MECHANICAL LEAF: minimal deliberation; facts are settled by 01-04.)
- **Budget exceptions:** none
- **Concurrency Group:** E

## Goal

Keep the repo's single source of truth story honest after the expansion
(R4, R5): docs describe the 8 variants, both switch surfaces, the matte role,
and the "add a variant = edit tokens.json5 + regenerate the mirror" recipe.
A guard test prevents regression of the data-driven registry.

## Context

- `docs/configuration/theming.md` — current doc lists 3 variants + restart
  wording; update to: 9-variant table (mark sociopath light), 19 roles +
  backgroundTint, TUI `/theme` live-swap section, GUI dropdown + matte
  sections, user file `~/.meept/theme.json5` section (shape, JSON-with-
  comments rule, collision/override semantics), add-a-theme recipe.
- `docs/agents/configuration.md` — mentions ui_theme (verify with grep
  before editing; only touch if a stale claim exists).
- `internal/tui/config.go:50` — UITheme comment says
  "cyberpunk, midnight, or solarized" — make it registry-generic.
- `ui/flutter_ui/lib/core/constants.dart:46` + `storage_service.dart:160` +
  `palette_provider.dart:8` — doc comments naming the 3 variants — same fix.
- Repo doc gates: `make docs-check` regenerates
  `docs/reference/generated/` — run it; if llmdoc output changes because of
  the theme package API additions (Names()), include that regen here.

## Verified Anchors

- docs/configuration/theming.md:7-13 - variants table - replace with 8-row table
- docs/configuration/theming.md:17-19 - roles list - 18 -> 19 + backgroundTint
- docs/configuration/theming.md:31-49 - selection sections - add /theme + matte
- internal/tui/config.go:50 - UITheme comment - stale list
- ui/flutter_ui/lib/core/constants.dart:46 - uiThemePref comment - stale list

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// guard test (new file internal/tui/theme_registry_guard_test.go):
// TestNoHardcodedVariantLists — grep internal/tui/*.go (non-test, excluding
// palette.go fallbacks) and ui/flutter_ui/lib/theme/*.dart for a literal
// list/switch over variant NAMES ('midnight' etc. outside tokens). Fails if
// any consumer reintroduces a hard-coded variant enumeration.
```

### What This Leaf Consumes

- final behavior of 01-04 (variant names, /theme semantics, matte alpha)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | Update theming doc | Modify: docs/configuration/theming.md | read + link check | n/a | pass | Given doc; Then 9 variants incl. sociopath light, 19 roles, live /theme + GUI dropdown + matte + user file + add-a-theme recipe |
| T2 | Stale 3-variant comments | Modify: internal/tui/config.go:50, ui/flutter_ui/lib/core/constants.dart:46, lib/services/storage_service.dart:160, lib/theme/palette_provider.dart:8 | `go build ./... && flutter analyze` | n/a | pass | Given comments; Then registry-generic wording |
| T3 | Guard test | Create: internal/tui/theme_registry_guard_test.go | `go test ./internal/tui/ -run TestNoHardcodedVariantLists` | n/a (new) | pass | Given a file with literal 'midnight' outside exemptions; Then test fails (prove with scratch temp file, then remove) |
| T4 | Docs gate regen if needed | Modify: docs/reference/generated/** (only if changed) | `make docs-check` | n/a | pass | Given theme API change; Then generated mirrors current surface |

## Self-Verification Checklist

- [ ] Doc claims match shipped behavior (re-read 03/04 diffs, do not trust
      this leaf's assumptions)
- [ ] Guard test passes on the tree AND demonstrably catches a planted
      hard-coded list (scratch-file proof in report)
- [ ] `make docs-check` green (or note what it needs from the orchestrator)
- [ ] No lib/ or internal/ behavior changes — comments and docs only

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** [tails]
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Every doc sentence true against the landed code (spot-check 3 claims)
- [ ] All UI text lowercase; ASD-STE100 plain style (repo doc convention)
- [ ] Guard exemptions list is minimal and named in comments
- [ ] No behavior drift: git diff --stat shows docs/comments/test only

Output: APPROVED or specific gaps with file + line references.

## Notes

- If `make docs-check` or `make agents-check` gates flag AGENTS.md-size or
  path_map rules, report to the orchestrator rather than editing shared
  context files (repo gates per AGENTS.md).
