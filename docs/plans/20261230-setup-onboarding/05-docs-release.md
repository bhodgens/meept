# Setup Docs and Release Path - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> MECHANICAL LEAF: minimal deliberation; do not re-derive pinned contracts.
> Implement ALL tasks below. Do NOT commit. Do NOT run git add. Do NOT use
> read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back. Report files
> touched, verification output, and deviations.

## Meta

- **Parent:** ../../master.md
- **Scope:** Document the setup surface, fix stale docs (decision 9), and
  document the make-less install path (decision 2).
- **Dependencies:** 01-engine, 02-api, 03-cli-wizard, 04-gui-mac REVIEWED
- **Estimated Context:** 60K
- **Budget:** wall [20m] | tool calls [60] | thinking [low]
- **Budget exceptions:** none
- **Concurrency Group:** D

## Goal

Docs tell the truth about setup after this tree: `meept setup` exists and
re-runs by section; `meept models ...` is gone; release binaries plus
`meept setup` replace `make` for users; the API is documented for hosted
integration.

## Context

- Stale docs: `docs/reference/models-cli.md`, `docs/workflows/models-cli.md`
  describe the removed `meept models setup` command
  (`docs/superpowers/specs/2026-05-23-config-cli-design.md:8`).
- Existing surfaces documented in `docs/reference/cli.md:193` and
  `docs/getting-started/installation.md:166`.
- README quick start uses `make` (`README.md:249-265`).
- `mkdocs.yml` auto-nav: no manual link needed.
- Feature doc rule: `docs/workflows/<pkg>.md`.

## Verified Anchors

- `docs/reference/models-cli.md` - stale wizard doc.
- `docs/workflows/models-cli.md` - stale wizard doc.
- `docs/reference/cli.md:193` - config command reference.
- `docs/getting-started/installation.md:166-235` - setup section.
- `README.md:247-267` - quick start.
- `AGENTS.md:51-79` - package table (add `internal/setup`,
  `internal/configwrite` rows if not already added by leaves).

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `docs/workflows/setup.md`: command surface, sections, flags, wizard flow
  (including hosted.meept.dev option), API endpoint table (from design
  section 3.5), security rules (design section 4), hosted integration
  notes (design section 5).
- Updated stale docs and quick start.

### What This Leaf Consumes

- Design doc `docs/plans/2026-12-30-setup-onboarding-design.md`; the
  implemented command surface.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | New setup workflow doc | Create `docs/workflows/setup.md` | grep anchors resolve: `grep -n "meept setup" docs/workflows/setup.md` | missing | file exists | Doc covers command, sections, flags, wizard flow, API table, security rules, hosted option |
| T2 | Fix stale docs | Rewrite `docs/reference/models-cli.md`, `docs/workflows/models-cli.md` | `grep -rn "meept models " docs/` returns no stale command | stale text present | no match for removed commands | Both docs point to `meept setup` and `meept config models`; no `meept models setup` remains |
| T3 | Update quick start and install doc | Modify `README.md:247-267`, `docs/getting-started/installation.md:166-235`, `docs/reference/cli.md` | cross-refs resolve | stale make-only steps | consistent | Quick start shows release binary + `meept setup` first, `make` as development path; cli reference lists `meept setup` |
| T4 | Package table | Modify `AGENTS.md` if rows missing | `make agents-check` | fails | passes | `internal/setup`, `internal/setup/wizard`, `internal/configwrite` rows present |

## Self-Verification Checklist

- [ ] `make agents-check` passes
- [ ] No doc still references `meept models setup|add|providers|set-default|credentials`
- [ ] All new docs cross-reference the design doc correctly
- [ ] No implementation code changed

**DO NOT commit.** The orchestrator handles git.

## Completion Report Format

1. Files touched
2. Verification output
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Docs match the implemented command surface and API
- [ ] No stale command remains
- [ ] Package table complete and `make agents-check` green

Output: APPROVED or gaps with file:line.

## Notes

- Release artifact publishing (signed binaries, checksums) is a CI/packaging
  task outside this tree; document the expected artifact names and
  checksum file in `docs/workflows/setup.md` and flag the CI gap in the
  completion report.
