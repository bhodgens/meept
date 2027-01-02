# 03-plans (C2)

Own: ui/flutter_ui/lib/features/plans/plans_tab.dart only.
Audit: topbar Row overflows 475px@390 and 21px@844x390 (fixed mode toggles/pills at plans_tab.dart:117,225); main Row overflows 60px@390 because detail pane is fixed width 400 (plans_tab.dart:1684); 5/15 InkWells <44 tall.
Fix via LayoutBuilder breakpoints: below 760pt content width stack list/detail (list first; selecting a plan pushes detail or opens a full-height sheet with back); topbar wraps or moves filters into a popover; iOS toggles >=44pt. Desktop widths keep current split and sizing.
Verify: dart format; flutter analyze; flutter test test/features/ios/ios_section_parity_test.dart (plans group); existing plans tests (find test/features/plans or test/qa plans tests) green.
