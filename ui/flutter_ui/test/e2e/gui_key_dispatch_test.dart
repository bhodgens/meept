// GUI e2e — one keystroke actually dispatches (leaf 01-04, GUI-rail table).
//
// The rail prints `c s l e t o q` beside its entries and the palette prints a
// letter per row. Before this leaf those letters were decoration: the only key
// path was the ctrl/leader chords, so the UI advertised bindings no code
// handled. This file presses the bare letters against the REAL shell (real
// shortcuts, real palette, real section switching) on a router whose section
// bodies are markers, so the assertion is the dispatch and not a panel's I/O.
//
// Hermetic: no daemon, no sockets. GuiShell's own body/column/drawer slots are
// stubbed so the shell chrome and the key path are the only things under test.
import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'package:meept_ui/features/home/gui_shell.dart'; // provides gui_section
import 'package:meept_ui/providers/providers.dart'
    show sdkClientProvider, websocketProvider;
import 'package:meept_ui/services/websocket_service.dart';
import 'package:meept_ui/widgets/command_palette.dart';

import '../support/hermetic_sdk_client.dart';

/// Offline SDK: the shell re-reads the active project on every section switch
/// (`currentProjectProvider.refresh`), which is one `listProjects` call. An
/// empty list ends that path, so no socket is ever opened.
class _OfflineSdkClient extends HermeticSdkClient {
  _OfflineSdkClient() : super(host: 'localhost', port: 65530);

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => [];

  @override
  Future<String> getClientConfig() async => '';
}

/// Reports a dead connection: the shell's reconnect listener then never fires,
/// so no list refresh is scheduled and no poll timer starts.
class _OfflineWebSocket extends WebSocketService {
  _OfflineWebSocket() : super(host: 'localhost', port: 65530);

  @override
  Future<void> connect({String? path}) async {}
  @override
  void disconnect() {}
  @override
  void send(Map<String, dynamic> message) {}

  @override
  bool get isConnected => false;
}

/// Marker page for every route the key table claims to reach.
Widget _marker(String path) =>
    Scaffold(body: Center(child: Text('marker:$path')));

GoRouter _router() {
  return GoRouter(
    initialLocation: '/',
    routes: [
      for (final entry in kSectionRoutes.entries)
        GoRoute(
          path: entry.value,
          builder: (_, __) => GuiShell(
            section: entry.key,
            body: _marker(entry.value),
            column: const SizedBox.shrink(),
            drawer: const SizedBox.shrink(),
          ),
        ),
      for (final path in const [
        '/tools/search',
        '/tools/branches',
        '/tools/voice',
      ])
        GoRoute(path: path, builder: (_, __) => _marker(path)),
    ],
  );
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  /// Pump the shell at '/' and return the router.
  Future<GoRouter> pumpShell(WidgetTester tester) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final r = _router();
    addTearDown(r.dispose);

    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          sdkClientProvider.overrideWith((_) => _OfflineSdkClient()),
          websocketProvider.overrideWith((_) => _OfflineWebSocket()),
        ],
        child: MaterialApp.router(routerConfig: r),
      ),
    );
    await tester.pump();
    return r;
  }

  String pathOf(GoRouter r) => r.state.uri.path;

  /// One bare key press, then a pump so the route switch mounts (and the
  /// page transition finishes, so only one marker is in the tree).
  Future<void> press(WidgetTester tester, LogicalKeyboardKey key) async {
    await tester.sendKeyEvent(key);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));
  }

  testWidgets('TestSectionLettersSwitchSections: s l t e o q land on their '
      'frozen routes with no modifier', (tester) async {
    final router = await pumpShell(tester);

    const keys = {
      'l': LogicalKeyboardKey.keyL,
      't': LogicalKeyboardKey.keyT,
      'e': LogicalKeyboardKey.keyE,
      'o': LogicalKeyboardKey.keyO,
      'q': LogicalKeyboardKey.keyQ,
      's': LogicalKeyboardKey.keyS,
    };

    for (final entry in keys.entries) {
      final section = GuiSection.values.firstWhere(
        (s) => kSectionKeys[s] == entry.key,
      );
      await press(tester, entry.value);
      expect(
        pathOf(router),
        kSectionRoutes[section],
        reason:
            "the rail advertises '${entry.key}' for ${section.name}; that key "
            'must route there on a single press',
      );
      expect(find.text('marker:${kSectionRoutes[section]}'), findsOneWidget);
    }

    // 2026-12-31 owner directive (sessions = s, collections = c on both
    // surfaces): the chat section key is 's'; the palette-only 'c' row opens
    // the collections lane on the sessions home (same path '/').
    router.go('/plans');
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));
    await press(tester, LogicalKeyboardKey.keyC);
    expect(
      pathOf(router),
      '/',
      reason: "'c' opens the collections lane on the sessions home",
    );
  });

  testWidgets('TestPaletteLettersDispatch: l plans, p projects, o overwatch, '
      '/ search, w voice', (tester) async {
    final router = await pumpShell(tester);

    // 'l' plans (was 'p' before the TUI-C2 remap).
    await press(tester, LogicalKeyboardKey.keyL);
    expect(pathOf(router), '/plans');
    await press(tester, LogicalKeyboardKey.keyC);
    expect(pathOf(router), '/');

    // 'p' projects -> opens the top-bar project picker (the projects surface;
    // /tools/branches now redirects to the plan-scoped drawer branches tab).
    await press(tester, LogicalKeyboardKey.keyP);
    await tester.pumpAndSettle();
    expect(
      pathOf(router),
      '/',
      reason: "'p' opens the project picker in place, not the branches drawer",
    );
    expect(
      find.byKey(const ValueKey('project-picker-search')),
      findsOneWidget,
      reason: "'p' must open the projects management surface",
    );
    await tester.tapAt(const Offset(4, 4));
    await tester.pumpAndSettle();
    router.go('/');
    await tester.pump();

    // 'o' overwatch, the key the rail prints on its sixth entry.
    await press(tester, LogicalKeyboardKey.keyO);
    expect(pathOf(router), '/overwatch');
    await press(tester, LogicalKeyboardKey.keyC);

    // '/' search.
    await press(tester, LogicalKeyboardKey.slash);
    expect(
      pathOf(router),
      '/tools/search',
      reason: "'/' is the TUI global-search key",
    );
    router.go('/');
    await tester.pump();

    // 'w' voice: 'p' used to be bound twice (plans + voice).
    await press(tester, LogicalKeyboardKey.keyW);
    expect(
      pathOf(router),
      '/tools/voice',
      reason: "voice moved off 'p' so projects owns it",
    );
  });

  testWidgets('TestTypingIsNotADispatch: a letter typed into the palette '
      'filter does not switch sections', (tester) async {
    final router = await pumpShell(tester);

    // ctrl+x opens the palette; its filter field takes focus.
    await tester.sendKeyDownEvent(LogicalKeyboardKey.controlLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.keyX);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.controlLeft);
    await tester.pump();
    expect(find.text('command palette'), findsOneWidget);

    await press(tester, LogicalKeyboardKey.keyL);
    expect(
      pathOf(router),
      '/',
      reason: "typing 'l' into the palette filter must not navigate",
    );
    expect(find.text('command palette'), findsOneWidget);

    // Escape closes it, and the letters work again.
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pump();
    await press(tester, LogicalKeyboardKey.keyL);
    expect(pathOf(router), '/plans');
  });

  group('key table parity', () {
    test('TestKeyIndexMatchesRail: every section letter is a palette key or a '
        'rail-only section', () {
      // The rail's letters are the single source for section rows; queue has
      // no palette row (documented as `palette:queue` in the parity manifest),
      // so it must be the ONLY section whose key is absent from the index.
      // Automations is the second rail-only section (leaf 04/02, ruling R7).
      // REG-03 (owner ruling 2026-12-25, F-03 amendment): automations OWNS
      // the 'a' letter outright — the palette's activity row dropped its
      // misleading 'a' keybinding (kSectionKeys wins the dispatch), so 'a'
      // must be absent from the palette key index entirely.
      for (final section in GuiSection.values) {
        final key = kSectionKeys[section]!;
        final row = CommandPalette.keyIndex[key];
        if (section == GuiSection.queue) {
          expect(row, isNull, reason: 'queue is rail-only by contract');
          continue;
        }
        if (section == GuiSection.automations) {
          expect(
            row,
            isNull,
            reason:
                'automations owns the a key (F-03 amendment, REG-03); the '
                'palette must not shadow it with an activity binding',
          );
          continue;
        }
        expect(
          row,
          isNotNull,
          reason: 'the rail advertises ${section.name} on $key with no binding',
        );
        expect(row!.label, kSectionLabels[section]);
      }
    });
  });
}
