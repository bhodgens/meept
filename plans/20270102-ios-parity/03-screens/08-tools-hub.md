# 08-tools-hub (C2/C3)

Own: ui/flutter_ui/lib/features/tools/tools_hub.dart only.
Audit: 3-pane Row (148pt category nav + list + panel host, tools_hub.dart:285-325) overflows 13 exceptions@390; tool row Rows overflow 14px/46px (:505,:585); 8/18 controls <44 (refresh 28x28, rows 148x28).
Fix via LayoutBuilder: below 420pt (or 760) content width, category nav becomes a top strip/dropdown, list is full body width, selecting a tool pushes the panel (route-wrapped in iOS chrome with back); rows wrap/ellipsize; 44pt targets on iOS. Desktop 3-pane layout unchanged.
Verify: dart format; flutter analyze; flutter test test/features/ios/ios_panel_layout_test.dart (tools hub group) + ios_nonrail_reachability_test.dart (tools routes); existing tools tests green.
