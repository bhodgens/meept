# GUI Session Views: Origin Dropdown + Group Modes + Bucket Cap - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks. Parity rule with the
> TUI (leaf 04): C4 bucket names, filter values, cap semantics are the
> contract. Do NOT commit. Explore with search_files/terminal cat; write
> once and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Flutter sessions feature: origin dropdown, employee/agent group modes, 20-per-bucket cap with show-more, Session model origin/agents fields.
- **Dependencies:** 01 (row fields), 03 (HTTP filter)
- **Estimated Context:** 80K
- **Budget:** wall 25m | tool calls 120 | thinking full | gate exception: flutter test sweep (~4m)
- **Concurrency Group:** C

## Goal

Default session view = human-origin sessions in the existing project tree;
a dropdown filters origin; a segmented control switches grouping
(project/employee/agent); each group shows 20 with a show-more tile.

## Context

- `ui/flutter_ui/lib/models/api_models.dart:690-718` - Session model (add origin, agents)
- `ui/flutter_ui/lib/services/sdk_client.dart:579-590` - listSessions({limit}) — add origin list → `?origin=` query
- `ui/flutter_ui/lib/services/session_notifier.dart:89-134` - loadSessions, restore helpers
- `ui/flutter_ui/lib/features/sessions/session_tree.dart:6-38` - bucketFor mirror (names MUST match Go)
- `ui/flutter_ui/lib/features/sessions/sessions_list.dart:36-44,391-395,506-524` - ExpansionTile tree, collapse sets, _visibleRows nav :86-133
- All UI text lowercase; no top-level dart:io (kIsWeb guard).

## Verified Anchors

As Context above (survey 2026-12-07).

## Interface Contracts (From Parent)

### What This Leaf Exposes

GUI behavior per C4 (dart tests ship as its proof). Consumes:

- C2 HTTP: `GET /api/v1/sessions?origin=tui,cli,gui`
- C3 keys `origin`, `agents`
- C4: dropdown values `all | human | voice | employee | agent | other` (human=tui+cli+gui, other=everything else); group modes project|employee|agent; 20/bucket cap + show-more tile (extends by 20); bucket names identical to TUI leaf 04's choice.

### What This Leaf Consumes

- Above + leaf 04 report (final key/bucket decisions, if the TUI had to errata).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | model + client fields | Modify: api_models.dart, sdk_client.dart | `cd ui/flutter_ui && flutter analyze` | origin unknown key ignored | model parses origin/agents; query built | Given listSessions(origin:['voice']); Then URL has ?origin=voice |
| T2 | notifier filter state + dropdown widget | Modify: session_notifier.dart, sessions_list.dart (appbar/controls row) | `flutter test test/features/sessions/ -j 1` | no control | dropdown drives reload | Given dropdown 'voice'; Then only voice sessions fetch |
| T3 | tree group modes + cap/show-more | Modify: session_tree.dart, sessions_list.dart | same | one axis only | 3 modes, 20-cap, show-more tile | Given 25 in a bucket; Then show-more tile present |
| T4 | dart tests | Modify: test/features/sessions/{sessions_list_test.dart, session_tree_test.dart} | same | gaps | new cases green | Given employee_id set; Then employee bucket groups them |

## Self-Verification Checklist

- [ ] Default = human origin; controls visible + labeled lowercase
- [ ] sidebar_home_screen reuse/restore paths unaffected (they fetch by id)
- [ ] No dart:io introduced; kIsWeb guards intact
- [ ] _visibleRows keyboard nav still correct with show-more rows

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched 2. Verify + output 3. Deviations

## Review Checklist (For Review Agent)

- [ ] C4 + parity with leaf 04 (bucket names char-identical)
- [ ] flutter analyze clean

Output: APPROVED or gaps with file:line.

## Notes

Worktree path per master. Dispatch order: after leaf 04's report lands in
the Wave C completion batch (both run parallel; if 04 filed an errata, the
orchestrator rides it to this leaf as a dated addendum).
