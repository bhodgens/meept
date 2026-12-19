# Leaf 03: Tab Shell + Models + Provider - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate tests
> (F3 rows) exist — make them pass. Do NOT weaken gate tests. Do NOT
> commit. No read_file on existing source — search_files/cat. Write once,
> stop. Work dir: ui/flutter_ui.

## Meta

- **Parent:** ../master.md
- **Scope:** OW-C3 — HomeTab.overwatch enum + router, feature dir
  skeleton, JSON models for OW-C1/C2, Riverpod polling provider.
- **Dependencies:** T-G2 (TESTS_VALIDATED)
- **Estimated Context:** 55K
- **Budget:** wall 20m | tool calls 90 | thinking full — frozen models decision
- **Concurrency Group:** B

## Goal

1. home_screen.dart:100 enum gains `overwatch` immediately after
   `agents`; sidebar/tab-strip label "Overwatch" wherever HomeTab maps to
   display names (find the label table via grep for 'Agents' in
   home_screen.dart and the tab strip widget; add parallel entry ONLY —
   do not restyle the strip).
2. tab_content.dart case -> `const OverwatchTab()`.
3. Create lib/features/overwatch/: overwatch_tab.dart — shell with two
   modes: project BOARD (list, placeholder container the gate test only
   needs to find) and DRILL (split layout skeleton: goal strip / detail
   pane / attention pane slots as named stub widgets 04-06 fill);
   overwatch_models.dart — frozen data classes for OW-C1/C2 JSON
   (fromJson/toJson, keys verbatim); overwatch_provider.dart —
   Riverpod AsyncNotifier polling `GET /api/v1/projects/{id}/missions`
   + `/api/v1/attention` every 15s while the tab is active (reuse the
   tab_activation_provider pattern the agents tab uses), manual refresh
   method, error state keeps last data (stale banner flag).
4. overwatch_theme.dart — role→CyberpunkColors getter mapping consts
   (background=CyberpunkColors.black, attention amber=yellowWarning,
   error=redAlert, info=cyanAccent, success=greenSuccess etc. — names per
   colors.dart shim doc :12-24). Widgets reference ONLY these + AppPalette
   getters. Zero `Color(0x` in the feature dir (gate T4 enforces).

## Context

- lib/features/agents/agents_tab.dart — ConsumerWidget + provider style to
  mirror (header pattern, refresh affordance)
- lib/providers/tab_activation_provider.dart — active-tab polling gate
- lib/providers/project_provider.dart — existing project fetch to reuse
  for the board list; lib/services/sdk_client.dart — HTTP call pattern
- lib/theme/colors.dart:12-24 — frozen getter names

## Verified Anchors

- home_screen.dart:100 — HomeTab enum
- tab_content.dart:26-46 — router switch (queue is last today)
- tab_activation_provider.dart — keyboardFocusProvider usage in agents_tab.dart:14-15

## Interface Contracts (From Parent)

### What This Leaf Exposes

- [OW-C3] enum entry + router + dir layout + FROZEN models (04-06 import
  these exact class/field names: ProjectMission, MissionRollup,
  AttentionItem, AttentionOption, AttentionResolve)
- provider surface: `overwatchProvider` (board state),
  `selectedProjectProvider`, `selectedMissionProvider`,
  `attentionProvider` (filtered by project), `resolveAttention(item)`
  action calling item.resolve.rpc via the existing rpc proxy service.

### What This Leaf Consumes

- [OW-C1] [OW-C2] JSON keys (endpoints may 404 until 01/02 merge — the
  provider must show the empty/error states, not crash)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | enum + router + label | Modify: lib/features/home/home_screen.dart, lib/features/home/tab_content.dart | `flutter test test/overwatch/home_tab_order_test.dart test/overwatch/overwatch_shell_test.dart` | enum/router miss | gate F3 GREEN | Given values; Then agents index +1 == overwatch |
| T2 | models from JSON fixtures | Create: lib/features/overwatch/overwatch_models.dart | `flutter test test/overwatch/attention_card_pin_test.dart` | undefined | GREEN | Given OW-C2 sample; Then all keys parse |
| T3 | providers + polling + resolve action | Create: lib/features/overwatch/overwatch_provider.dart, overwatch_tab.dart, overwatch_theme.dart | `flutter test test/overwatch/` (shell tests) + `flutter analyze` | — | GREEN | Given inactive tab; Then no timer (activation gate) |

## Self-Verification Checklist

- [ ] Models class names == what this doc pins (04-06 depend on them)
- [ ] Zero literal hex in feature dir (gate T4)
- [ ] `flutter analyze` clean; no new deps in pubspec
- [ ] Agents/queue tabs unchanged except enum/label additions

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** analyze + test tails
3. **Deviations:** [none / model renames — must be escalated, not silent]

## Review Checklist (For Review Agent)

- [ ] Tab label order exactly ...agents, overwatch, queue
- [ ] Polling honors tab activation (no background battery drain)
- [ ] APPROVED or gaps
