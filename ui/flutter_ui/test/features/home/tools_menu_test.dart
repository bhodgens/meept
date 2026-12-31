// Verifies the GUI tool menu end to end: every menu entry resolves to a
// router path (so the shared back control always returns to chat), every
// entry's panel renders that shared back control, and the terminal tool
// is no longer part of the GUI surface.
//
// REG-02 (2026-12-26): the menu now lists `skills` and `reflection`, so
// /tools/skills and /tools/reflection are reachable like every other tool.
//
// AMENDED 2026-12-28 (issue #503 / FQ-10 + #498 / FQ-5): knownTools/
// knownToolNames were deleted (stale test-only contract). This file now pins
// the LIVE maps: kToolEntries (directory ids, incl. users), routeOnlyTools
// (kanban), and toolRouteFor/toolPanelFor completeness.

import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:meept_ui/core/router.dart' show router;
import 'package:meept_ui/features/calendar/calendar_panel.dart';
import 'package:meept_ui/features/changes/changes_panel.dart';
import 'package:meept_ui/features/home/tools_dropdown.dart';
import 'package:meept_ui/features/memory/memory_panel.dart';
import 'package:meept_ui/features/memory/memory_review_panel.dart';
import 'package:meept_ui/features/metrics/metrics_panel.dart';
import 'package:meept_ui/features/projects/branches_panel.dart';
import 'package:meept_ui/features/prompts/prompt_panel.dart';
import 'package:meept_ui/features/reflection/reflection_panel.dart';
import 'package:meept_ui/features/search/search_panel.dart';
import 'package:meept_ui/features/settings/settings_page.dart';
import 'package:meept_ui/features/skills/skill_panel.dart';
import 'package:meept_ui/features/tools/tools_hub.dart' show toolPanelFor;
import 'package:meept_ui/features/voice/voice_page.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/providers/tool_exit_guard.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/storage_service.dart';
import 'package:meept_ui/services/websocket_service.dart';
import 'package:shared_preferences/shared_preferences.dart';
import '../../support/hermetic_sdk_client.dart';

/// Offline stub: every fetch the panels issue on first build resolves to
/// an empty payload (or a benign error), so no test depends on a daemon.
class _StubSdkClient extends HermeticSdkClient {
  _StubSdkClient() : super(host: 'localhost', port: 8081);

  @override
  Future<List<Map<String, dynamic>>> getRecentMemoriesRaw({
    int limit = 10,
  }) async => [];

  @override
  Future<List<Map<String, dynamic>>> queryMemoryRaw({
    required String query,
    int limit = 10,
    String? category,
  }) async => [];

  @override
  Future<List<Map<String, dynamic>>> listPendingChanges(
    String sessionId, {
    CancelToken? cancelToken,
  }) async => [];

  @override
  Future<List<Map<String, dynamic>>> listChangesJournal({
    String? sessionId,
    int? limit,
  }) async => [];

  @override
  Future<Map<String, dynamic>> getCalendarTodayRaw() async => {'events': []};

  @override
  Future<Map<String, dynamic>> getLiveMetrics() async => {
    'timestamp': '2024-01-01T10:00:00Z',
    'active_agents': 0,
    'requests_per_sec': 0.0,
    'queue_depth': 0,
    'total_jobs': 0,
    'running_jobs': 0,
    'pending_jobs': 0,
  };

  @override
  Future<List<Map<String, dynamic>>> getSkillsRaw({String? category}) async =>
      [];

  @override
  Future<List<Map<String, dynamic>>> listBranches(String projectId) async => [];

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => [];

  @override
  Future<List<Map<String, dynamic>>> getReflectionProposalsRaw() async => [];

  @override
  Future<List<Map<String, dynamic>>> listPromptsRaw() async => [];

  @override
  Future<List<Map<String, dynamic>>> listEmployees() async => [];

  // 2026-12-27 (fixwave 22 / issue #355): the memory review panel now renders
  // in the shared-chrome sweep and fetches its review queue on mount.
  @override
  Future<Map<String, dynamic>> listMemoryReviewQueue({
    int limit = 50,
    int offset = 0,
  }) async => {'auto_claims': const [], 'total': 0};

  // 2026-12-28 (issue #498 / FQ-5): the users panel is a tool-panel sweep
  // entry too; resolve its config read locally so no HTTP/Dio timer starts.
  @override
  Future<MainConfigFile> getMainConfig() async => const MainConfigFile(
    path: '/tmp/meept.json5',
    content: '{\n  multiuser: { enabled: false },\n}',
    writable: false,
  );
}

/// Reports a live connection so the metrics notifier subscribes to WS
/// instead of starting its poll timer (keeps the test timer-free).
class _StubWebSocket extends WebSocketService {
  _StubWebSocket() : super(host: 'localhost', port: 8081);

  @override
  Future<void> connect({String? path}) async {}
  @override
  void disconnect() {}
  @override
  void send(Map<String, dynamic> message) {}

  @override
  bool get isConnected => true;

  @override
  Stream<Map<String, dynamic>> subscribeToMetrics() =>
      const Stream<Map<String, dynamic>>.empty();
}

List<Override> get _stubs => [
  sdkClientProvider.overrideWith((_) => _StubSdkClient()),
  websocketProvider.overrideWith((_) => _StubWebSocket()),
];

Widget _hostedPanel(Widget panel) => ProviderScope(
  overrides: _stubs,
  child: MaterialApp(home: Scaffold(body: panel)),
);

/// Router with the memory panel on its own route and a marker on `/`,
/// matching how a menu pick opens a panel in either home layout.
GoRouter _routedMemoryPanel() => GoRouter(
  initialLocation: '/tools/memory',
  routes: [
    GoRoute(
      path: '/',
      builder: (_, __) => const Scaffold(body: Text('chat home marker')),
    ),
    GoRoute(
      path: '/tools/memory',
      builder: (_, __) => const Scaffold(body: MemoryPanel()),
    ),
  ],
);

/// Menu tool name -> the panel widget that renders it.
///
/// Every menu entry is here: the shared-chrome test walks this map, so a tool
/// that stopped rendering the shell would fail it. `prompts` used to be
/// absent (it built its own header and esc) and is now wrapped in the same
/// shell as the rest.
final Map<String, Widget Function()> _panelBuilders = {
  'memory': () => const MemoryPanel(),
  // 2026-12-27 (fixwave 22 / issue #355): memory review is a registered tool
  // panel again and renders the shared back control.
  'memory-review': () => const MemoryReviewPanel(),
  'changes': () => const ChangesPanel(),
  'calendar': () => const CalendarPanel(),
  'metrics': () => const MetricsPanel(),
  'prompts': () => const PromptPanel(),
  'settings': () => const SettingsPage(),
  'skills': () => const SkillPanel(),
  'branches': () => const BranchesPanel(),
  'search': () => const SearchPanel(),
  'reflection': () => const ReflectionPanel(),
  'voice': () => const VoicePage(),
  // 2026-12-28 (issue #498 / FQ-5): users awareness renders the same shared
  // ToolPanelShell chrome through toolPanelFor('users').
  'users': () => toolPanelFor('users'),
};

/// Every /tools/* panel id: the directory entries that are not route-only
/// destinations, plus rail-only settings. 2026-12-28 (issue #503 / FQ-10):
/// replaces the deleted knownToolNames pin; derived from kToolEntries so a
/// new directory tool cannot be omitted from the chrome sweep.
List<String> _panelIds() => [
  for (final entry in kToolEntries)
    if (!routeOnlyTools.containsKey(entry.id)) entry.id,
  'settings',
];

/// Every menu-routable tool id: directory entries (incl. route-only kanban)
/// plus rail-only settings.
List<String> _menuIds() => [...kToolEntries.map((e) => e.id), 'settings'];

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  setUpAll(() async {
    SharedPreferences.setMockInitialValues(<String, Object>{
      'api_port': 8081,
      'api_host': 'localhost',
    });
    await StorageService.instance.init();
  });

  void useRoomyViewport(WidgetTester tester) {
    tester.view.physicalSize = const Size(1400, 2000);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);
  }

  group('tool menu', () {
    testWidgets('lists exactly the directory tools (single live source)', (
      tester,
    ) async {
      // AMENDED 2026-12-28 (issues #503 / FQ-10, #498 / FQ-5): the test-only
      // knownToolNames map was deleted. The pin is now the live directory
      // list kToolEntries (10 entries), so a removed tool (terminal, files,
      // and the 2026-12-30 duplicates branches/changes/memory-review) still
      // cannot creep back in and a directory entry cannot silently diverge
      // from the menu resolver.
      expect(
        kToolEntries.map((e) => e.id).toList(),
        orderedEquals([
          'memory',
          'search',
          'reflection',
          'prompts',
          'calendar',
          'skills',
          'metrics',
          'voice',
          'users',
          'kanban',
        ]),
      );
      expect(routeOnlyToolNames, orderedEquals(['kanban']));
      // Kanban is a distinct /kanban route, offered through the same menu
      // row and resolver as the tool panels.
      expect(toolRouteFor('kanban'), '/kanban');
      // toolRoutePaths covers every directory id plus rail-only settings.
      for (final entry in kToolEntries) {
        expect(toolRouteFor(entry.id), entry.route);
      }
      expect(toolRouteFor('settings'), '/settings');
    });

    testWidgets('every menu entry has a panel with the shared back control', (
      tester,
    ) async {
      useRoomyViewport(tester);
      for (final tool in _panelIds()) {
        final builder = _panelBuilders[tool];
        expect(builder, isNotNull, reason: '$tool has no panel in this test');
        await tester.pumpWidget(_hostedPanel(builder!()));
        await tester.pump(const Duration(milliseconds: 50));
        expect(
          find.byTooltip('back (esc)'),
          findsOneWidget,
          reason: '$tool panel is missing the shared back control',
        );
      }
      // Unmount the last panel so UsersPanel's 30s refresh timer is disposed
      // before flutter_test's pending-timer check.
      await tester.pumpWidget(const SizedBox());
    });

    testWidgets(
      'every panel route vetoes a system pop through the shared guard',
      (tester) async {
        // The browser Back button and the OS back gesture reach the router
        // through RouterDelegate.popRoute, never through the shared back
        // control, so the veto has to sit on the route (GoRoute.onExit) for
        // every route a panel can be open on - and it has to be the shared
        // guard, not just any callback: an `onExit` that always allows would
        // satisfy a null-check while vetoing nothing.
        final panelRoutes = router.configuration.routes
            .whereType<GoRoute>()
            .where(
              (route) =>
                  route.path.startsWith('/tools/') || route.path == '/settings',
            )
            // 2026-12-30: `/tools/branches`, `/tools/changes` and
            // `/tools/memory-review` are redirect-only tombstones - no panel
            // mounts on them, so there is no unsaved state for a pop to veto.
            // The guard requirement belongs to the routes that DO mount a
            // panel; the redirects are pinned in surface_tools_e2e_test.
            .where((route) => route.redirect == null);
        expect(panelRoutes, isNotEmpty);
        for (final route in panelRoutes) {
          expect(
            route.onExit,
            same(guardRouteExit),
            reason: '${route.path} does not veto through the shared guard',
          );
        }

        // Identity alone is weak: an `onExit` that never consults the
        // registry - its body emptied to `return true` - keeps the same
        // function identity and the check above stays green. Drive each
        // route's REAL handler through a real router with a guard registered
        // that refuses, and prove the refusal reaches the pop.
        for (final route in panelRoutes) {
          final container = ProviderContainer(overrides: _stubs);
          addTearDown(container.dispose);
          var asked = 0;
          container.read(toolExitGuardProvider).register(() async {
            asked++;
            return false;
          });

          final probe = GoRouter(
            initialLocation: route.path,
            routes: [
              GoRoute(
                path: '/',
                builder: (_, __) =>
                    const Scaffold(body: Text('chat home marker')),
              ),
              GoRoute(
                path: route.path,
                builder: (_, __) => const Scaffold(body: Text('panel marker')),
                onExit: route.onExit,
              ),
            ],
          );
          await tester.pumpWidget(
            UncontrolledProviderScope(
              container: container,
              child: MaterialApp.router(routerConfig: probe),
            ),
          );
          await tester.pumpAndSettle();

          final handled = await probe.routerDelegate.popRoute();
          await tester.pumpAndSettle();

          expect(
            asked,
            1,
            reason: '${route.path} onExit never asked the shared guard',
          );
          expect(
            find.text('panel marker'),
            findsOneWidget,
            reason:
                '${route.path} left on a pop its guard refused '
                '(handled: $handled)',
          );
          expect(find.text('chat home marker'), findsNothing);
        }
      },
    );

    testWidgets('every menu entry resolves to a registered router path', (
      tester,
    ) async {
      // toolRouteFor is the single resolver both home layouts open menu
      // picks through (openToolFromMenu); every menu entry must land on a
      // real route or the shared back control has nowhere to return to.
      final paths = router.configuration.routes
          .whereType<GoRoute>()
          .map((route) => route.path)
          .toSet();

      for (final tool in _menuIds()) {
        final path = toolRouteFor(tool);
        expect(path, isNotNull, reason: '$tool has no route');
        expect(
          paths,
          contains(path),
          reason: '$tool maps to $path which is not in core/router.dart',
        );
      }
      // Route-only entries are menu picks too: they must resolve to a real
      // router destination even though they are not /tools/* panels.
      for (final tool in routeOnlyToolNames) {
        final path = toolRouteFor(tool);
        expect(path, isNotNull, reason: '$tool has no route');
        expect(
          paths,
          contains(path),
          reason: '$tool maps to $path which is not in core/router.dart',
        );
      }
    });

    testWidgets('esc exits a real routed tool panel back to chat', (
      tester,
    ) async {
      useRoomyViewport(tester);
      await tester.pumpWidget(
        ProviderScope(
          overrides: _stubs,
          child: MaterialApp.router(routerConfig: _routedMemoryPanel()),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('chat home marker'), findsNothing);

      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();

      expect(find.text('chat home marker'), findsOneWidget);
    });

    testWidgets('the router exposes exactly the expected tool routes', (
      tester,
    ) async {
      final paths = router.configuration.routes
          .whereType<GoRoute>()
          .map((route) => route.path)
          .toSet();
      // Exact set: pins the tool-route surface, so the removed terminal
      // (and files) routes cannot come back unnoticed.
      expect(
        paths.where((path) => path.startsWith('/tools/')).toSet(),
        equals({
          '/tools/search',
          '/tools/branches',
          '/tools/skills',
          '/tools/memory',
          // 2026-12-27 (fixwave 22 / issues #352, #355): memory review and
          // users page entries are now registered routes behind the shared
          // ToolPanelShell chrome instead of raw MaterialPageRoute pushes.
          '/tools/memory-review',
          '/tools/users',
          '/tools/reflection',
          '/tools/changes',
          '/tools/prompts',
          '/tools/calendar',
          '/tools/metrics',
          '/tools/voice',
        }),
      );
      // settings is the one menu entry that is not under /tools.
      expect(paths, contains('/settings'));
      expect(toolRouteFor('settings'), '/settings');
    });
  });
}
