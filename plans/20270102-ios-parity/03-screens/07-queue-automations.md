# 07-queue-automations (C2)

Own: ui/flutter_ui/lib/features/queue/{queue_tab,queue_list,queue_detail}.dart and ui/flutter_ui/lib/features/automations/{automations_tab,automations_list,automations_detail_pane,automation_detail}.dart.
Audit: both tabs overflow 195px/108px@390 from SurfaceFilterStrip (fixed 220pt search, surface_kit.dart:435 - fixed by leaf 01) and master/detail 54/46 split (queue_tab.dart:565,629; automations_tab.dart:147,198); 7/17 and 6/16 controls <44 (chips 28 tall, + enqueue 120x28).
After 01 lands: collapse master/detail below 760pt content width to list-first + pushed/sheet detail with back; chips/buttons >=44 on iOS. Desktop unchanged.
Verify: dart format; flutter analyze; flutter test test/features/ios/ios_section_parity_test.dart (queue + automations groups); existing queue/automations tests green.
