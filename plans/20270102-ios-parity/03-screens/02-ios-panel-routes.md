# 02-ios-panel-routes (C3)

Own: ui/flutter_ui/lib/core/router.dart, ui/flutter_ui/lib/features/ios/ios_shell.dart, ui/flutter_ui/lib/widgets/tool_panel_shell.dart (add ios_panel_shell.dart if useful).
Today /tools, /activity, /intake, /kanban, /automations/detail and /tools/* build desktop GuiShell on iOS (router.dart:202-254, 331-348). Change the iOS branch so every desktop route mounts inside the iOS chrome: IosShell layout (50pt rail) + a back affordance keyed ios-panel-back (>=44pt) that pops; section title ellipsizes. Tool panels and panels render inside the iOS body (340/794pt). Desktop GuiShell paths unchanged on desktop platforms.
Gate: iOS gate uses IosShell for non-rail routes; ios_nonrail_reachability_test.dart passes; desktop shell tests stay green.
Verify: dart format; flutter analyze; flutter test test/features/ios/ios_nonrail_reachability_test.dart test/features/ios/ios_shell_test.dart; flutter test test/features/home/.
