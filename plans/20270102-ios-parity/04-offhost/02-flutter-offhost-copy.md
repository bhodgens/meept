# 02-flutter-offhost-copy (C7 UI copy)

Own: ui/flutter_ui/lib/features/settings/settings_daemon_sections.dart (hint around :133-145), ui/flutter_ui/lib/features/settings/users_panel.dart (:197-211 403/error copy), tests for those.
Update copy so a phone user seeing 403 learns the daemon needs transport.http.allow_remote_config=true (and same for users panel). No protocol changes; sdk_client unchanged. Keep desktop default messaging accurate when flag off.
Verify: dart format; flutter analyze; flutter test test/features/settings/ (or the users_panel/settings_daemon_sections tests found there) green.
