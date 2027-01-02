# 04-tasks (C2)

Own: ui/flutter_ui/lib/features/tasks/tasks_section.dart only.
Audit: _FilterStrip Row overflows 153px@390 (non-flex keyboard keyhint text j/k select . enter open + squeezed Wrap, tasks_section.dart:555,1092) cascading Column overflow; master/detail 54/46 at 340 gives ~184pt tree + ~156pt inspector unusable (detailWidth rule :571); 7/17 controls <44 (22pt chips/rows).
Fix via LayoutBuilder: below 760pt content width hide the keyboard keyhint on phones, wrap/stack filter controls, collapse master/detail to list-first with pushed/sheet detail (back key per C3), 44pt targets on iOS. Desktop layout unchanged.
Verify: dart format; flutter analyze; flutter test test/features/ios/ios_section_parity_test.dart (tasks group); existing tasks tests (test/features/tasks/ or test/features/home/ tasks tests) green.
