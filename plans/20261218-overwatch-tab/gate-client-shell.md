# Gate T-G2: Client Shell Tests - Test Leaf

> **For the implementing agent:** TESTS ONLY (Dart widget tests). Fail RED
> for missing-implementation reasons. Do NOT commit. Do NOT use read_file
> on existing source — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Failing widget/unit tests for OW-C3: HomeTab.overwatch exists
  and sits AFTER agents in the tab order, TabContent routes it, and
  feature widget pins for board/panes/attention.
- **Dependencies:** none
- **Estimated Context:** 35K
- **Budget:** wall 20m | tool calls 60 | thinking full
- **Concurrency Group:** W0

## Goal

Create ui/flutter_ui/test/overwatch/ with failing tests:

1. `home_tab_order_test.dart` — HomeTab.values contains overwatch and
   indexOf(overwatch) == indexOf(agents)+1.
2. `overwatch_shell_test.dart` — pump TabContent(selectedTab:
   HomeTab.overwatch) finds a widget of type OverwatchTab (import path
   lib/features/overwatch/overwatch_tab.dart — file need not exist yet;
   RED = compile failure, acceptable for this gate per tests-first recipe).
3. `attention_card_pin_test.dart` — pure-data model test: fromJson on the
   OW-C2 item sample JSON asserts every key (models file may not exist;
   same compile-RED rule).
4. `no_literal_hex_test.dart` — scans lib/features/overwatch/**/*.dart for
   `Color(0x` literals, fails if any (RED now: dir doesn't exist ->
   assert dir exists; GREEN later: dir exists + zero hex hits).

## Context

- ui/flutter_ui/lib/features/home/home_screen.dart:100 — HomeTab enum
- ui/flutter_ui/lib/features/home/tab_content.dart:26-46 — router switch
- ui/flutter_ui/test/ — existing test layout conventions (look at one
  existing test file for harness style)

## Verified Anchors

- home_screen.dart:100 — `enum HomeTab { chat, sessions, plans, tasks,
  agents, queue }`
- tab_content.dart:42 — AgentsTab case renders AgentsTab()

## Interface Contracts (From Parent)

### What This Leaf Exposes

Test files above; they pin OW-C3 (enum order, router, OW-C2 JSON keys,
theme-getter-only rule).

### What This Leaf Consumes

- [OW-C3], [OW-C2] from master (verbatim keys)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | tab order test | Create: ui/flutter_ui/test/overwatch/home_tab_order_test.dart | `cd ui/flutter_ui && flutter test test/overwatch/home_tab_order_test.dart` | enum lacks overwatch | later green | Given HomeTab.values; When inspect order; Then agents immediately precede overwatch |
| T2 | router test | overwatch_shell_test.dart | `flutter test test/overwatch/overwatch_shell_test.dart` | import/undefined | later green | Given router pump; Then OverwatchTab found |
| T3 | OW-C2 model pin | attention_card_pin_test.dart | same dir run | undefined model | later green | Given sample JSON; Then every key parses to non-null where required |
| T4 | hex-lint guard | no_literal_hex_test.dart | same dir run | dir absent | later green | Given feature dir; Then zero `Color(0x` matches |

## Self-Verification Checklist

- [ ] Four test files under test/overwatch/ only
- [ ] No lib/ source created (models/widgets belong to leaf 03+)
- [ ] `flutter test test/overwatch/` fails ONLY for expected RED reasons
      (list each in report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** RED reasons per file
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] RED reasons are missing-implementation, not broken-test errors
- [ ] Matrix F3-F6 rows covered
- [ ] APPROVED or gaps
