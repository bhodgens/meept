// Fix-wave 22 regression tests: issues #351 (settings modal backdrop
// semantics + deep-link inert backdrop), #352 (palette page items route
// through shared panel chrome), #355 (memory review has a registered route
// and menu/palette entry).
//
// AMENDED 2026-12-28 (issues #503 / FQ-10, #498 / FQ-5): knownToolNames was
// deleted with the stale knownTools map; the tests read the live kToolEntries
// registry. users joined the directory/route/panel maps too.
//
// AMENDED 2026-12-30 (duplicate-surface retirement): memory review left the
// tools directory (the queue is the overwatch attention surface), so these
// tests assert the RETIREMENT instead of the panel: the id is gone from
// kToolEntries/toolRouteFor, the palette row points at /overwatch, and the
// legacy /tools/memory-review path stays registered as a redirect.
//
// Uses the real app router against the in-process StubDaemon (no shared mock
// server, no external network).
import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import '../support/material_finders.dart';

import 'package:go_router/go_router.dart';

import 'package:meept_ui/core/router.dart' show buildRouter;
import 'package:meept_ui/features/home/gui_shell.dart' show GuiShell;
import 'package:meept_ui/features/home/tools_dropdown.dart'
    show kToolEntries, toolRouteFor;
import 'package:meept_ui/features/home/widgets/palette_dialog.dart'
    show palettePageRoutes, paletteRouteFor;
import 'package:meept_ui/providers/providers.dart'
    show
        activeSessionProvider,
        connectionStateProvider,
        isConnectingProvider,
        sdkClientProvider,
        websocketProvider;
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/widgets/command_palette.dart' show CommandPalette;
import 'package:meept_ui/widgets/tool_panel_shell.dart' show ToolPanelShell;

import '../e2e/pump_app.dart';
import '../e2e/stub_daemon.dart';
import '../support/hermetic_sdk_client.dart';

/// StubDaemon-backed client with local answers for the two endpoints the
/// palette routes read (so the test never awaits a real HTTP round-trip for
/// them and leaves no Dio socket timers in the fake-async zone).
class _StubBackedSdkClient extends HermeticSdkClient {
  _StubBackedSdkClient(String host, int port)
    : super(host: host, port: port, scheme: 'http');

  @override
  Future<MainConfigFile> getMainConfig() async => const MainConfigFile(
    path: '/tmp/meept.json5',
    content: '{\n  multiuser: { enabled: false },\n}',
    writable: false,
  );

  @override
  Future<Map<String, dynamic>> listMemoryReviewQueue({
    int limit = 50,
    int offset = 0,
  }) async => {'auto_claims': const [], 'total': 0};
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  late StubDaemon daemon;

  setUp(() async {
    daemon = await StubDaemon.start();
    addTearDown(() async => daemon.dispose());
  });

  // Bounded settle: live tickers (tasks duration ticker, polls) keep
  // scheduling frames once real daemon data lands; on a slow CI runner the
  // data can arrive mid-pumpAndSettle, which then burns its 10-minute fake
  // timeout. Fixed pumps always terminate and still flush animations.
  Future<void> settleFrames(WidgetTester tester) async {
    for (var i = 0; i < 20; i++) {
      await tester.pump(const Duration(milliseconds: 100));
    }
  }

  Future<void> runReal(WidgetTester tester, Future<void> Function() fn) async {
    await tester.runAsync(() async {
      await fn();
      await Future<void>.delayed(const Duration(milliseconds: 160));
    });
    await settleFrames(tester);
  }

  Future<(GoRouter, ProviderContainer)> pumpAt(
    WidgetTester tester,
    String location, {
    Size size = const Size(1440, 900),
    List<Override> extraOverrides = const [],
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);
    final container = ProviderContainer(
      overrides: [...stubOverrides(daemon), ...extraOverrides],
    );
    addTearDown(container.dispose);
    final router = buildRouter(initialLocation: location);
    addTearDown(router.dispose);
    await runReal(tester, () async {
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp.router(routerConfig: router),
        ),
      );
      await tester.pump();
    });
    return (router, container);
  }

  Future<void> openSettings(WidgetTester tester) async {
    await runReal(tester, () async {
      await tester.tap(find.byKey(const ValueKey('rail-settings')));
      await tester.pump();
    });
  }

  Future<void> pressCtrl(WidgetTester tester, LogicalKeyboardKey key) async {
    await tester.sendKeyDownEvent(LogicalKeyboardKey.controlLeft);
    await tester.sendKeyDownEvent(key);
    await tester.sendKeyUpEvent(key);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.controlLeft);
    await tester.pump();
  }

  final settingsSurface = find.byKey(const ValueKey('settings-modal-surface'));
  final scrim = find.byWidgetPredicate(
    (w) => w is ModalBarrier && w.semanticsLabel == 'settings open',
  );

  // -------------------------------------------------------------------------
  // #351 - settings modal backdrop semantics and deep-link inertness
  // -------------------------------------------------------------------------
  group('#351 settings modal backdrop', () {
    testWidgets('pushed /settings blocks the previous route semantics and '
        'restores them on exit', (tester) async {
      final semantics = tester.ensureSemantics();
      final (router, _) = await pumpAt(tester, '/plans');
      expect(router.state.uri.path, '/plans');
      // The rail's sessions entry is in the semantics tree before the modal.
      await tester.pump();
      expect(find.semantics.byLabel('sessions').evaluate(), isNotEmpty);

      await openSettings(tester);
      expect(router.state.uri.path, '/settings');
      expect(settingsSurface, findsOneWidget);
      // Greyed scrim still present.
      expect(scrim, findsOneWidget);
      // The previous route's shell is shielded (ExcludeSemantics) while the
      // modal is up.
      final shield = find.ancestor(
        of: find.byType(GuiShell),
        matching: find.byType(ExcludeSemantics),
      );
      expect(shield, findsWidgets);
      expect(
        tester
            .widgetList<ExcludeSemantics>(shield)
            .any((w) => w.excluding == true),
        isTrue,
        reason: 'the previous route shell must be excluded from semantics',
      );
      // The previous route's shell semantics are gone from the live tree.
      expect(find.semantics.byLabel('sessions').evaluate(), isEmpty);

      await runReal(tester, () async {
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pump();
      });
      expect(settingsSurface, findsNothing);
      expect(router.state.uri.path, '/plans');
      await tester.pump();
      expect(find.semantics.byLabel('sessions').evaluate(), isNotEmpty);
      semantics.dispose();
    });

    testWidgets('deep-linked /settings mounts the shell backdrop under an '
        'inert provider scope (no live connection listener)', (tester) async {
      final (router, outer) = await pumpAt(tester, '/settings');
      expect(router.state.uri.path, '/settings');
      expect(settingsSurface, findsOneWidget);
      expect(scrim, findsOneWidget);
      // Fallback UI preserved: the shell backdrop is still present.
      expect(find.byType(GuiShell), findsOneWidget);

      final inner = ProviderScope.containerOf(
        tester.element(find.byType(GuiShell)),
        listen: false,
      );
      expect(
        identical(inner, outer),
        isFalse,
        reason: 'backdrop shell must live in its own inert ProviderScope',
      );
      final outerWs = outer.read(websocketProvider);
      final innerWs = inner.read(websocketProvider);
      expect(identical(innerWs, outerWs), isFalse);
      expect(innerWs.isConnected, isFalse);

      // Outer connection coming up must not reach the backdrop's shell
      // listener (connectionStateProvider is frozen false in the inner scope).
      expect(inner.read(connectionStateProvider), isFalse);
      outer.read(connectionStateProvider.notifier).state = true;
      await tester.pump();
      expect(inner.read(connectionStateProvider), isFalse);
      expect(inner.read(isConnectingProvider), isFalse);
      expect(inner.read(activeSessionProvider), isNull);
      expect(settingsSurface, findsOneWidget);

      await runReal(tester, () async {
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pump();
      });
      expect(settingsSurface, findsNothing);
      expect(router.state.uri.path, '/');
    });
  });

  // -------------------------------------------------------------------------
  // #352 - palette page items route through shared panel chrome
  // -------------------------------------------------------------------------
  group('#352 palette page items', () {
    test('memory review and users map to registered routes', () {
      final r = buildRouter(initialLocation: '/');
      addTearDown(r.dispose);
      final paths = r.configuration.routes
          .whereType<GoRoute>()
          .map((route) => route.path)
          .toSet();

      // 2026-12-30 (duplicate-surface retirement): `memory review` is no
      // longer a tools-directory id AND no longer a page-push row - the item
      // routes to its real home, the overwatch attention queue.
      expect(palettePageRoutes.containsKey('memory review'), isFalse);
      expect(palettePageRoutes['users'], '/tools/users');
      for (final entry in palettePageRoutes.entries) {
        expect(paths, contains(entry.value));
        final item = CommandPalette.defaultItems.firstWhere(
          (i) => i.label == entry.key,
        );
        expect(item.page, isNotNull);
        expect(paletteRouteFor(item), entry.value);
      }
      final review = CommandPalette.defaultItems.firstWhere(
        (i) => i.label == 'memory review',
      );
      expect(review.route, '/overwatch');
      expect(review.page, isNull, reason: 'no page push to a retired panel');
      expect(paletteRouteFor(review), '/overwatch');
      // 2026-12-28 (issue #498 / FQ-5): users is a directory tool, resolvable
      // through the same route map.
      expect(toolRouteFor('users'), '/tools/users');
      // The retired id resolves by redirect, not through the tool map.
      expect(toolRouteFor('memory-review'), isNull);
      expect(kToolEntries.map((e) => e.id), contains('users'));
    });

    testWidgets('palette memory review opens the overwatch attention queue '
        'from the origin section', (tester) async {
      final (router, _) = await pumpAt(tester, '/plans');

      // Bare 'v' dispatches the same palette item the dialog would.
      await runReal(tester, () async {
        await tester.sendKeyEvent(LogicalKeyboardKey.keyV);
        await tester.pump();
      });
      expect(router.state.uri.path, '/overwatch');
      expect(find.byKey(const ValueKey('overwatch-tab')), findsOneWidget);
      expect(find.byType(ToolPanelShell), findsNothing);
    });

    testWidgets('palette dialog users row opens /tools/users with shared '
        'chrome and esc returns to the origin', (tester) async {
      final uri = Uri.parse(daemon.baseUrl);
      final (router, _) = await pumpAt(
        tester,
        '/plans',
        extraOverrides: [
          sdkClientProvider.overrideWith(
            (_) => _StubBackedSdkClient(uri.host, uri.port),
          ),
        ],
      );

      await runReal(tester, () async {
        await pressCtrl(tester, LogicalKeyboardKey.keyX);
        await tester.pump();
      });
      expect(find.text('command palette'), findsOneWidget);

      await runReal(tester, () async {
        await tester.enterText(find.byType(TextField), 'users');
        await tester.pump();
      });
      await runReal(tester, () async {
        await tester.tap(find.text('users').last);
        await tester.pump();
      });
      // Let the user panel's config read land against the stub daemon.
      await runReal(tester, () async {
        await tester.pump();
      });

      expect(router.state.uri.path, '/tools/users');
      expect(find.byType(ToolPanelShell), findsOneWidget);
      expect(findByTooltip('back (esc)'), findsOneWidget);
      expect(find.text('users'), findsWidgets);

      await runReal(tester, () async {
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pump();
      });
      expect(findByTooltip('back (esc)'), findsNothing);
      expect(router.state.uri.path, '/plans');
    });
  });

  // -------------------------------------------------------------------------
  // #355 - memory review route / menu entry
  // -------------------------------------------------------------------------
  group('#355 memory review route and entry', () {
    test(
      'memory review is retired from the tool registry; its route redirects',
      () {
        final r = buildRouter(initialLocation: '/');
        addTearDown(r.dispose);
        final routes = r.configuration.routes.whereType<GoRoute>();
        final paths = routes.map((route) => route.path).toSet();

        // 2026-12-30: the id left the directory (the queue is the overwatch
        // attention surface), but the path STAYS registered as a redirect so
        // old deep links, the palette row and route restore keep resolving.
        expect(toolRouteFor('memory-review'), isNull);
        expect(kToolEntries.any((e) => e.id == 'memory-review'), isFalse);
        expect(paths, contains('/tools/memory-review'));
        final legacy = routes.firstWhere(
          (r) => r.path == '/tools/memory-review',
        );
        expect(
          legacy.redirect,
          isNotNull,
          reason: '/tools/memory-review must redirect, not 404',
        );
        final item = CommandPalette.defaultItems.firstWhere(
          (i) => i.label == 'memory review',
        );
        expect(item.keybinding, 'v');
        expect(paletteRouteFor(item), '/overwatch');
      },
    );

    testWidgets('deep-linked /tools/memory-review redirects to the overwatch '
        'attention queue', (tester) async {
      final (router, _) = await pumpAt(tester, '/tools/memory-review');
      expect(router.state.uri.path, '/overwatch');
      expect(find.text('404'), findsNothing);
      expect(find.byKey(const ValueKey('overwatch-tab')), findsOneWidget);
    });
  });
}
