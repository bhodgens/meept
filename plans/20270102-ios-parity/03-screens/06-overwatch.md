# 06-overwatch (C2)

Own: ui/flutter_ui/lib/features/overwatch/overwatch_tab.dart, board_view.dart, mission_panes.dart, attention_pane.dart.
Audit: empty board renders clean; drill mode Row flex 2+1 (overwatch_tab.dart:251) cramps at 340/794; header refresh InkWell 40x40 <44; board card width constant (board_view.dart:97); keyboard j/k cursor only.
Fix: below 760pt content width stack drill panes (mission panes then attention pane, scrollable); board card width responsive; iOS refresh >=44; no keyboard-only requirement. Desktop layout unchanged.
Verify: dart format; flutter analyze; flutter test test/features/ios/ios_section_parity_test.dart (overwatch group incl. drill state); existing overwatch tests green.
