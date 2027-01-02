# 05-agents (C2)

Own: ui/flutter_ui/lib/features/agents/agents_surface.dart, agents_list_tab.dart, agents_tab.dart.
Audit: header Row overflows 124px@390 (agents_surface.dart:60); list header Row overflows 209px (agents_list_tab.dart:323); fixed width 250 roster beside dashboard (agents_list_tab.dart:298) leaves ~78pt dashboard at 340 once agents exist; 4/14 controls <44.
Fix via LayoutBuilder: below 760pt content width single pane - roster list first, selecting an agent pushes the dashboard (or full-height sheet) with back; headers wrap/ellipsize; 44pt controls on iOS. Desktop roster+dashboard layout unchanged.
Verify: dart format; flutter analyze; flutter test test/features/ios/ios_section_parity_test.dart (agents group); existing agents tests (test/features/agents/) green.
