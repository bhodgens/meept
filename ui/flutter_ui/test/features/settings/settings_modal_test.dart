// Modal settings presentation: the app behind stays mounted under a dimmed
// barrier, and both esc and the shared back control exit the settings route.
import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import '../../support/material_finders.dart';

import 'package:go_router/go_router.dart';

import 'package:meept_ui/core/router.dart' show buildRouter;
import 'package:meept_ui/features/home/gui_shell.dart' show GuiShell;

import '../../e2e/pump_app.dart';
import '../../e2e/stub_daemon.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  late StubDaemon daemon;

  setUp(() async {
    daemon = await StubDaemon.start();
    addTearDown(() async => daemon.dispose());
  });

  /// Runs [fn] with a real event loop so the stub's HTTP responses land and
  /// dio's timeout timers are cancelled before the fake-clock checks.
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

  Future<GoRouter> pumpAt(
    WidgetTester tester,
    String location, {
    Size size = const Size(1440, 900),
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);
    final container = ProviderContainer(overrides: stubOverrides(daemon));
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
    return router;
  }

  Future<void> openSettings(WidgetTester tester) async {
    await runReal(tester, () async {
      await tester.tap(find.byKey(const ValueKey('rail-settings')));
      await tester.pump();
    });
  }

  final settingsSurface = find.byKey(const ValueKey('settings-modal-surface'));
  final scrim = find.byWidgetPredicate(
    (w) => w is ModalBarrier && w.semanticsLabel == 'settings open',
  );
  final backControl = findByTooltip('back (esc)');

  testWidgets('opening settings keeps the shell mounted under a greyed scrim', (
    tester,
  ) async {
    final router = await pumpAt(tester, '/');
    expect(find.byType(GuiShell), findsOneWidget);
    expect(settingsSurface, findsNothing);

    // Open settings through the shell's rail entry (same push the app uses).
    await openSettings(tester);

    expect(router.state.uri.path, '/settings');
    expect(settingsSurface, findsOneWidget);
    expect(scrim, findsOneWidget);
    // The chat shell stays mounted behind the modal (non-opaque route).
    expect(find.byType(GuiShell), findsOneWidget);
  });

  testWidgets('esc exits settings and returns to the previous route', (
    tester,
  ) async {
    final router = await pumpAt(tester, '/');
    await openSettings(tester);
    expect(settingsSurface, findsOneWidget);

    await runReal(tester, () async {
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pump();
    });

    expect(settingsSurface, findsNothing);
    expect(router.state.uri.path, '/');
    expect(find.byType(GuiShell), findsOneWidget);
  });

  testWidgets('the shared back control exits settings', (tester) async {
    final router = await pumpAt(tester, '/');
    await openSettings(tester);
    expect(backControl, findsOneWidget);

    await runReal(tester, () async {
      await tester.tap(backControl);
      await tester.pump();
    });

    expect(settingsSurface, findsNothing);
    expect(router.state.uri.path, '/');
  });

  testWidgets('deep-linked /settings paints a shell backdrop and exits', (
    tester,
  ) async {
    final router = await pumpAt(tester, '/settings');

    expect(settingsSurface, findsOneWidget);
    expect(scrim, findsOneWidget);
    // No previous route: the modal wrapper supplies the chat shell backdrop.
    expect(find.byType(GuiShell), findsOneWidget);

    await runReal(tester, () async {
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pump();
    });

    expect(settingsSurface, findsNothing);
    expect(router.state.uri.path, '/');
  });
}
