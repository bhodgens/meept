# 10-small-panels (C2/C3)

Own: ui/flutter_ui/lib/features/reflection/reflection_panel.dart, prompts/prompt_panel.dart, calendar/calendar_panel.dart, metrics/metrics_panel.dart, settings/users_panel.dart.
Audit: reflection overflows 20px@390 in header/top row (reflection_panel.dart:169-211); prompts detail is a full editor page (prompt_panel.dart:249-313,359+) and dialogs need phone widths; calendar create-event dialog fixed-width fields need phone check (calendar_panel.dart:361-520); metrics already responsive (1 col <360, metrics_panel.dart:354); users card column fine; all have <44 actions (40x40 back/close, 16x16 icons, 32x32 user action).
Fix: wrap headers, ensure editor/dialog widths <= screen-32 with scrollable bodies, 44pt actions on iOS, no overflow at 390x844 and 844x390 for each panel (mounted in iOS chrome). Desktop layouts unchanged.
Verify: dart format; flutter analyze; flutter test test/features/ios/ios_panel_layout_test.dart (these panels) + ios_nonrail_reachability_test.dart; existing reflection/prompts/calendar/metrics/users tests green.
