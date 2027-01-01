# iOS app requirements review — start-building checklist

Date: 2026-12-31. Scope: turning `ui/flutter_ui` (Meept Flutter UI) into an iOS app.
This is a review, not an implementation: no file under `ui/flutter_ui/ios` exists yet.

## 1. What exists today

- Flutter client at `ui/flutter_ui`. `pubspec.yaml:2` calls it "Web and macOS desktop client".
  Platform runners present: `macos/`, `linux/`, `windows/`, `web/`. No `ios/` directory.
- Navigation model: 7 sections in one rail — sessions (chat), plans, tasks, agents,
  overwatch, queue, automations (`lib/core/gui_section.dart:24`), plus tools and settings
  (`lib/features/home/widgets/gui_rail.dart`). Router has 9 top-level routes
  (`lib/core/router.dart:132-263`) and 12 tool routes (`lib/core/router.dart:349-456`).
- Theme: 19-role palette, house variant `meept` (`lib/theme/tokens_data.dart:44-64`).
- Connection: endpoint is compiled in at build time (`lib/core/constants.dart:25-38`).
  HTTPS is mandatory. TLS uses the daemon's self-signed cert, pinned from the local disk
  (`lib/services/daemon_cert_pinner.dart`). First run shows a pairing gate
  (`lib/features/pairing/pairing_gate.dart`).
- Local toolchain on this Mac: Flutter 3.44.0, Dart 3.10.3+, Xcode 26.2, CocoaPods 1.16.2.
- CI runs `flutter analyze`, flutter feature tests, and flutter deadcode
  (`.github/workflows/code-quality.yml:245-269`). No iOS build job exists.

## 2. Build blockers (fix before an iOS build runs)

| id | blocker | evidence | required change |
|----|---------|----------|-----------------|
| B1 | No iOS runner | `ls ui/flutter_ui` → no `ios/` | Add it: `flutter create --platforms=ios --org com.meept .` inside `ui/flutter_ui` (bundle id, display name `meept`, deployment target, app icons, launch screen). |
| B2 | `window_manager` has no iOS implementation | `pubspec.yaml:40`, lock `0.4.3`; plugin `pubspec.yaml` platforms = linux, macos, windows only. `lib/main.dart:82-88` runs `windowManager.setPreventClose` whenever `!kIsWeb`, which is true on iOS | Gate desktop-only window code on `Platform.isMacOS` / `Platform.isLinux` / `Platform.isWindows` (or `defaultTargetPlatform`), not `!kIsWeb`. Same for `WindowGeometryService` (`window_geometry_service.dart:28-49`). |
| B3 | Cert pinner accepts loopback hosts only | `daemon_cert_pinner.dart:18-19` policy; `:140-151` rejects non-loopback; fingerprint read from `~/.meept` on disk (`:56-80`) | iOS sandbox has no desktop `~/.meept`. Add a remote trust mode: accept a non-loopback host when an explicit fingerprint is provided out-of-band (pairing), keep the loopback-only rule for desktop. |
| B4 | Pairing endpoints are loopback-only | `internal/comm/http/pairing.go:15,213-214,231-232`; `README.md:59-75` (403 off-host for `/api/v1/config/main` and pairing) | A phone is always a remote client. Choose a network path (section 5) and expose pairing on it, or ship a pairing flow that works off-host. |
| B5 | Daemon binds loopback | `config/meept.json5:46` (`"addr": "127.0.0.1:8081"`); README `:59-63` | Bind a reachable address for the chosen path (LAN, overlay VPN, or hosted relay). |
| B6 | Process and filesystem calls that do not exist on iOS | `platform_open_native.dart:24-33` (`Process.run open` / `xdg-open`); `user_tokens.dart:328-330,388-389` (`chmod` via Process); `storage_service.dart:145-155` reads `$HOME/.meept/dev_key`; `user_tokens.dart:97-100` reads `~/.meept/theme.json5` | iOS: open URLs through `UIApplication.open` (url_launcher or a MethodChannel). Guard/remove `chmod`. `HOME` on iOS is the app container, so dev-key auto-pair (`pairing_service.dart:101`) always misses and the pairing gate falls through to code entry. Theme/config files under `~/.meept` are unreachable — provide import/export via settings. |
| B7 | Deep links are macOS-only native code | Dart channel `com.meept/deep_link` (`lib/core/deep_link.dart:39,188`); only implementation is `macos/Runner/DeepLinkChannel.swift`; URL scheme `meept` declared in `macos/Runner/Info.plist` | Add an iOS `AppDelegate`/scene handler that forwards `meept://` URLs over the same channel and replies to `initialLink`. Add `CFBundleURLTypes` to the iOS `Info.plist`. |
| B8 | iOS usage strings and permissions | `speech_to_text 7.4.0`, `flutter_tts 4.2.5`, `flutter_secure_storage 9.2.4` are in `pubspec.lock` | Add `NSMicrophoneUsageDescription` and `NSSpeechRecognitionUsageDescription` to the iOS `Info.plist` (the macOS plist already has the same text). Decide whether TTS needs the silent-audio category. `flutter_secure_storage` uses Keychain (survives reinstall — document that). |
| B9 | Background execution and push | WebSocket client is `web_socket_channel 2.4.0` (`lib/services/websocket_service.dart`); iOS suspends sockets in background | v1 foreground-only is viable. Turn-done and quota notifications need APNs (Apple Developer account + APNs key + daemon push sender). This is a scope decision, not a code bug. |
| B10 | Signing and distribution | no `ios/` project means no bundle id, team, or profile | Apple Developer team, bundle id (suggest `com.meept.ui`), TestFlight internal first. Add an iOS build gate on a macOS CI runner (`flutter build ios --no-codesign`). |

## 3. Dependency compatibility (checked against `ui/flutter_ui/pubspec.lock`)

- iOS-supported, no action: `flutter_riverpod 2.x`, `go_router 14.8.1`, `dio 5.9.2`,
  `web_socket_channel 2.4.0`, `shared_preferences 2.5.5`, `flutter_secure_storage 9.2.4`,
  `speech_to_text 7.4.0`, `flutter_tts 4.2.5`, `sentry_flutter 9.22.0`, `crypto`, `uuid`,
  `intl`, `collection`, `rxdart`, `flutter_markdown`, `flutter_highlight`.
- Not iOS-supported: `window_manager 0.4.3` (B2).
- `web: ^1.0.0` is used only through conditional imports; confirm with a first
  `flutter analyze` + `flutter build ios --no-codesign` that no `dart:js_interop`
  path leaks into the iOS build.
- Hardware-dependent features: speech recognition and TTS work in the iOS simulator
  for TTS; microphone/speech need a real device. Sentry needs a DSN plus dSYM upload
  for release symbolication.

## 4. UI adaptation requirements (what the mockup answers)

Mockup fidelity (2026-12-31 regeneration): the sketch set follows the current
Flutter implementation, not an older design. Verified against source:
- session column header: `sessions | collections` lane tabs, search/+ /<< icons row,
  filter summary line (`all · origin all · identity feed`) opening a popover
  (`session_column.dart:1880-2095`); collections lane rows + member filter + hint
  (`collections_lane.dart`, `session_column.dart:1485-1522`)
- session rows: 6px dot (running=secondary, error=error, ok=muted), title, collection
  chip, origin badge, `N msgs · when` (`session_column.dart:3155-3400`)
- composer: icon rail (steer bolt / verbosity bars / tts), black `enter send...`
  entry, mic, 44x44 send — no text mode chips (`chat_input.dart:2530-2740,2894-3100`)
- chat: user bubble orange 60% right, assistant surfaceAlt 60% left, no avatars
  (`chat_message_bubble.dart:289-341`); plan lifecycle bubble
  (`plan_notification_bubble.dart`)
- tools directory: 10 entries with categories (`tools_dropdown.dart:129-230`);
  `branches`, `changes`, `memory-review` are retired from the directory

The current shell is a desktop layout. `plans/20261219-gui-rail-shell/master.md:30`
states "No mobile layout" explicitly. `docs/plans/20261230-setup-onboarding/04-gui-mac/orchestrator.md:123`
says mobile clients are out of scope for the setup tree.

Concrete deltas the iOS shell must handle:

1. Navigation model. The 68px rail (`gui_rail.dart:kRailWidthExpanded`), 48px top bar
   (`gui_topbar.dart:kTopBarHeight`), and side context drawer have no room on a 390pt phone.
2. Sessions and conversation cannot sit side by side in portrait. Pick list → push chat.
   In landscape they do sit side by side (two-pane split: session column + conversation).
3. Context drawer (5 tabs: session, plans, branches, trace, changes —
   `context_drawer.dart:42`) becomes a sheet or a pushed screen.
4. Touch targets: 44pt minimum. The rail entries are 60x52 on desktop; compact rail is 44x44.
5. Both orientations are required (owner, 2026-12-31). Portrait is the list → push flow.
   Landscape (844x390) must not just rotate the phone UI: the mockups turn sessions
   into a two-pane split (session column 280pt left, conversation right), other
   sections full width, status bar hidden on notched iPhones, tab bar compacted.
   Landscape also needs safe-area insets left/right, rotation state preservation,
   and keyboard avoidance on a 390pt-high screen.
   Resolved stances for the picked variant b (sketches/ios-app/variant-b-panels):
   - composer entry stretches to fill the composer row height in both orientations
     (entry = rail height: 140pt portrait, 102pt landscape) — no whitespace beside
     the rail; landscape compacts the rail (gap 4→0pt, buttons 44→34pt, visuals
     30→26pt, send/mic 44→38pt; composer box 171→135pt, chat stream 161→197pt).
   - hideable composer: all three kept — compact docked (default, collapse chevron
     to the tray bar), bottom tray (39pt bar; tap to restore), peek pill (floating
     38pt button; stream gets the full 332pt).
   - hideable session column (not the rail): picked = slide-in tray overlaying from
     the left after the rail with a scrim; opened by the 22pt edge handle or a swipe
     right from the left edge (≥34pt drag), closed by swipe left, scrim tap, session
     pick, or `<<`. The 26pt strip (`<<`) remains a layout column pushing content
     right (never an overlay) with no "sessions" label in landscape.
6. Keyboard avoidance: the composer must rise above the software keyboard.
7. Hover-only affordances (rail labels in compact mode, tooltips) need tap equivalents.
8. Safe areas: status bar and home indicator in portrait; left/right notch insets plus
   the home indicator in landscape.
9. First-run: connection and pairing become user-facing iOS screens, because
   auto-pair from `~/.meept/dev_key` cannot work.
10. Scope cuts for v1 (recommended): directory browser pane, window geometry persistence,
   keyboard shortcut hints and command palette chords, multi-user panel (loopback-only
   route, `README.md:67-75`), TUI letter keys on the rail.

## 5. Decisions (recorded 2026-12-31)

Recorded answers: network path = LAN direct for dev, hosted meept.dev relay for
shipped builds; cert trust = pairing code/QR fingerprint + phone confirm; composer =
all three kept (compact docked default, bottom tray, peek pill); sidebar = slide-in
tray with edge-swipe gesture now (strip kept as `<<` fallback); bundle id =
`com.meept.ui` + Apple Developer team; distribution = TestFlight internal first;
v1 scope = full desktop feature parity. Push/background: APNs in v1 — scheduled as a
leaf right after the shell runs on a device (owner decision, 2026-12-31), so parity
includes turn-done / quota / error alerts while the app is closed.

Full parity notes: desktop-only or loopback-only surfaces need explicit work, not
omission — `users` panel and raw `/api/v1/config/main` are loopback-only today (must
work off-host), the directory browser becomes a document picker, keyboard shortcuts
map to hardware-keyboard keys and long-press menus, window geometry does not apply.

Original decision list (kept for reference):

1. Navigation stance: (a) bottom tab bar, (b) compact rail port, (c) chat-first with a
   sections grid. Mockup: `sketches/ios-app/`. Default: (a) for iOS convention, (c) if
   chat is the primary daily use.
2. Network path: (a) LAN direct with daemon bound to a LAN address, (b) overlay VPN such
   as Tailscale/WireGuard plus daemon bound to the overlay IP, (c) hosted `meept.dev`
   relay (`docs/plans/2026-12-30-setup-onboarding-design.md:31,312`). Default: (a) for
   development, (c) for shipped builds.
3. Remote certificate trust: pairing code (or QR) carries the daemon cert SHA-256
   fingerprint and the phone shows a confirm screen. Default: this, not trust-on-first-use.
4. Bundle id and signing: `com.meept.ui` and an Apple Developer team id.
5. Distribution: TestFlight internal first. Default: yes.
6. Background turns and notifications: v1 foreground-only, APNs later. Default: yes.
7. v1 feature scope: sessions + chat + composer + context sheet, plans, tasks, agents,
   overwatch, queue, automations read views; settings read-only for remote clients;
   tools subset (search, skills, memory, prompts, metrics, voice).

## 6. Gate commands for the first iOS leaf

```
cd ui/flutter_ui
flutter create --platforms=ios --org com.meept .
flutter analyze
flutter test
flutter build ios --no-codesign
```

Expected failure on the first run before B2 is fixed: `MissingPluginException` from
`window_manager` at startup, and analyzer/compile errors from any `dart:io` call made
unconditional. Treat both as proof the blocker list is real, then fix B2 and B6.
