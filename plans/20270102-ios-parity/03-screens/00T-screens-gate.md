# 00T-screens-gate (TEST GATE LEAF)

Write the failing gate tests for contracts C2, C3, C4, C6. No lib/ edits; no commit; gate files are frozen after orchestrator review.

Files:
1. ui/flutter_ui/test/features/ios/ios_section_parity_test.dart - mount IosShell(section: s) for s in {plans, tasks, agents, overwatch, queue, automations} at 390x844 and 844x390 under iOS platform override using the existing waves-2 harness idioms (ProviderScope overrides; see ios_shell_test.dart). Assert takeException() is null / no RenderFlex overflow; assert master/detail collapses below 760pt content width (detail pane not in tree until a row is selected, or detail opens as route/sheet); sample primary action controls are >=44pt tall on iOS.
2. ui/flutter_ui/test/features/ios/ios_panel_layout_test.dart - mount each non-rail panel (tools hub, voice, reflection, prompts, calendar, metrics, users, kanban, activity, intake) at 390x844 and 844x390 with stubbed providers; assert no exception/overflow and >=44pt primary actions or documented exceptions.
3. ui/flutter_ui/test/features/ios/ios_nonrail_reachability_test.dart - for routes /tools, /kanban, /activity, /intake, /automations/detail, /tools/voice (and one representative per kToolEntries list), build the router (or resolve the route widget) with iOS platform override and assert IosShell (not desktop GuiShell) is in the tree, a back affordance exists (key ios-panel-back), and popping returns. Desktop platform override keeps GuiShell.
4. ui/flutter_ui/test/features/ios/surface_kit_responsive_test.dart - SurfaceFilterStrip and SurfaceTopbar at 340 width: search field is flexible/stacked, no horizontal overflow, topbar action >=44pt on iOS.

Expected initial state: RED (missing behaviour). Run `flutter analyze test/features/ios/` then `flutter test test/features/ios/` and report which gate tests fail and why. Ensure tests COMPILE (imports resolve) so RED is assertion failure, not missing-symbol noise.
