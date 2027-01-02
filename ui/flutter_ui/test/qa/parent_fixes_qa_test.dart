// Regression coverage for the parent-orchestrator cross-domain fixes:
//  - tolerant JSON5 client config parse (single-quoted strings)
//  - connecting label on the connection chip
//  - /activity, /intake, /kanban render inside the rail shell with the right
//    breadcrumb label (no longer dead-end full-bleed routes)
//  - /tools breadcrumb reads tools instead of sessions
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'package:meept_ui/core/client_config_parse.dart';
import 'package:meept_ui/core/router.dart' show buildRouter;
import 'package:meept_ui/features/home/gui_shell.dart' show GuiSection;
import 'package:meept_ui/features/home/widgets/gui_topbar.dart';
import 'package:meept_ui/providers/providers.dart';

import '../e2e/pump_app.dart';
import '../e2e/stub_daemon.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  test('parseClientConfig decodes single-quoted JSON5 with comments', () {
    final parsed = parseClientConfig('''
    {
      // single-quoted strings, unquoted keys, trailing commas
      session: { auto_resume: true, default_name: 'new session', },
      chat: { verbosity: 'quiet', liveness_timeout_seconds: 90, },
      tts: { enabled: false, engine: 'piper' },
    }
    ''');
    expect((parsed['session'] as Map)['auto_resume'], isTrue);
    expect((parsed['session'] as Map)['default_name'], 'new session');
    expect((parsed['chat'] as Map)['verbosity'], 'quiet');
    expect((parsed['chat'] as Map)['liveness_timeout_seconds'], 90);
  });

  testWidgets('connection chip reads connecting while the socket is opening', (
    tester,
  ) async {
    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          connectionStateProvider.overrideWith((ref) => false),
          isConnectingProvider.overrideWith((ref) => true),
        ],
        child: const MaterialApp(
          home: Scaffold(
            body: SizedBox(
              height: 48,
              child: GuiTopBar(section: GuiSection.chat),
            ),
          ),
        ),
      ),
    );
    await tester.pump();
    expect(find.text('connecting'), findsOneWidget);
    expect(find.text('disconnected'), findsNothing);
  });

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

  Future<GoRouter> pumpAt(WidgetTester tester, String location) async {
    tester.view.physicalSize = const Size(1440, 900);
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

  for (final entry in <String, String>{
    '/activity': 'activity',
    '/intake': 'intake',
    '/kanban': 'kanban',
    '/tools': 'tools',
  }.entries) {
    testWidgets('${entry.key} renders inside the shell with breadcrumb '
        '${entry.value}', (tester) async {
      await pumpAt(tester, entry.key);
      expect(
        find.byKey(const ValueKey('gui-centre-pane')),
        findsOneWidget,
        reason: '${entry.key} must render inside the rail shell',
      );
      expect(
        find.byType(GuiTopBar),
        findsOneWidget,
        reason: '${entry.key} keeps the shell top bar',
      );
      final crumbs = tester
          .widgetList<Text>(find.byType(Text))
          .map((t) => t.data ?? '')
          .toList();
      expect(
        crumbs.any((c) => c.toLowerCase() == entry.value),
        isTrue,
        reason: '${entry.key} breadcrumb should read ${entry.value}: $crumbs',
      );
    });
  }
}
