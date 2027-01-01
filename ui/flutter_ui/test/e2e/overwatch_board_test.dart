// Leaf 04 board pins (F4 / T-G2 board widget pins, plans/20261218-overwatch-
// tab/04-fe-project-board.md): project rail cards + selection, mission card
// grid with same-source asks badges, and loading/empty/stale states — all
// driven through the REAL OverwatchNotifier against a fake Dio adapter
// (idiom: test/features/dispatch_popover_test.dart).
//
// T2 same-source pin: the asks badges the grid renders must sum to exactly
// the attentionProvider list length — the leaf forbids a second count path.
import 'dart:async';
import 'dart:convert';

import 'package:dio/dio.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/overwatch/board_view.dart';
import 'package:meept_ui/features/overwatch/overwatch_provider.dart';
import 'package:meept_ui/models/api_models.dart' show Project;
import 'package:meept_ui/providers/providers.dart'
    show
        ProjectScope,
        activeProjectProvider,
        projectScopeProvider,
        sdkClientProvider;
import 'package:meept_ui/services/sdk_client.dart';

/// Route-table fake adapter: path -> JSON body (200), or throws a Dio 500
/// when the path is in [failPaths].
class _BoardAdapter implements HttpClientAdapter {
  _BoardAdapter({this.failPaths = const {}, this.routes});

  final Set<String> failPaths;

  /// Per-test route table override (defaults to the shared [_routes]).
  final Map<String, dynamic>? routes;

  /// Set while a fetch is parked (loading-state test).
  Completer<void>? park;

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<List<int>>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    final path = options.uri.path;
    if (park != null) await park!.future;
    if (failPaths.contains(path)) {
      throw DioException(
        requestOptions: options,
        response: Response(requestOptions: options, statusCode: 500),
      );
    }
    final body = (routes ?? _routes)[path];
    if (body == null) {
      return ResponseBody.fromString('{}', 404, headers: _jsonHeaders);
    }
    return ResponseBody.fromString(
      jsonEncode(body),
      200,
      headers: _jsonHeaders,
    );
  }

  static final Map<String, List<String>> _jsonHeaders = {
    Headers.contentTypeHeader: [Headers.jsonContentType],
  };

  static final Map<String, dynamic> _routes = {
    // Batched (all-scope) missions payload — one GET per poll cycle, the
    // 429-storm root fix. Every mission carries project_id/project_name.
    '/api/v1/missions': {
      'project': null,
      'missions': [
        {
          'project_id': 'alpha',
          'project_name': 'alpha',
          'goal': {
            'id': 'g-a1',
            'employee_id': 'forge',
            'state': 'active',
            'objective': 'voice clone ensure pipeline',
            'autonomy_tier': 2,
            'health': 'ok',
            'max_rounds': 5,
            'rounds_started': 3,
          },
          'plans': [
            {'id': 'p1', 'title': 'plan one', 'state': 'active', 'phases': []},
          ],
          'tasks': [
            {
              'id': 't1',
              'state': 'executing',
              'assigned_agent': 'forge',
              'goal_id': 'g-a1',
              'progress': {'completed': 4, 'total': 7},
              'steps': [],
            },
            {
              'id': 't2',
              'state': 'pending',
              'assigned_agent': '',
              'goal_id': 'g-a1',
              'progress': {'completed': 0, 'total': 3},
              'steps': [],
            },
          ],
          'rollup': {
            'cost_usd': 4.21,
            'tokens_sent': 10,
            'tokens_recv': 20,
            'calls': 3,
            'errors': 0,
          },
          'asks': 2,
        },
        {
          'project_id': '',
          'project_name': 'Unassigned',
          'goal': {
            'id': 'g-a2',
            'employee_id': '',
            'state': 'paused',
            'objective': 'unassigned backfill',
            'autonomy_tier': 1,
            'health': '',
            'max_rounds': 2,
            'rounds_started': 0,
          },
          'plans': [],
          'tasks': [],
          'rollup': {
            'cost_usd': 0.5,
            'tokens_sent': 0,
            'tokens_recv': 0,
            'calls': 0,
            'errors': 0,
          },
          'asks': 0,
        },
        {
          'project_id': 'bravo',
          'project_name': 'bravo',
          'goal': {
            'id': 'g-b1',
            'employee_id': 'quartz',
            'state': 'awaiting_approval',
            'objective': 'gate review sweep',
            'autonomy_tier': 3,
            'health': 'ok',
            'max_rounds': 4,
            'rounds_started': 1,
          },
          'plans': [],
          'tasks': [],
          'rollup': {
            'cost_usd': 1.29,
            'tokens_sent': 0,
            'tokens_recv': 0,
            'calls': 0,
            'errors': 0,
          },
          'asks': 0,
        },
      ],
      'attention': [],
    },
    '/api/v1/attention': {
      'items': [
        _attention('a-1', 'alpha', 'g-a1'),
        _attention('a-2', 'alpha', 'g-a1'),
        _attention('a-3', 'bravo', 'g-b1'),
      ],
    },
  };

  static Map<String, dynamic> _attention(
    String id,
    String projectId,
    String goalId,
  ) => {
    'id': id,
    'kind': 'gate_approval',
    'project_id': projectId,
    'goal_id': goalId,
    'plan_id': 'p1',
    'task_id': 't1',
    'step_id': 's1',
    'question': 'approve gate $id?',
    'why': 'gate pending',
    'options': [
      {'key': 'approve', 'label': 'approve'},
      {'key': 'reject', 'label': 'reject'},
    ],
    'recommendation': {'key': 'approve', 'rationale': 'green'},
    'evidence': [
      {'kind': 'gate', 'ref': 'g/$id'},
    ],
    'created_at': '2026-12-18T00:00:00Z',
    'age_secs': 120,
    'resolve': {
      'rpc': 'task.approve',
      'params': {'task_id': 't1'},
    },
  };

  @override
  void close({bool force = false}) {}
}

SdkApiClient _clientWith(_BoardAdapter adapter) {
  final client = SdkApiClient(host: '127.0.0.1', port: 65432, apiKey: '***');
  client.dio.httpClientAdapter = adapter;
  return client;
}

Future<ProviderContainer> _pumpBoard(
  WidgetTester tester,
  _BoardAdapter adapter,
) async {
  tester.view.physicalSize = const Size(1400, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  final container = ProviderContainer(
    overrides: [sdkClientProvider.overrideWith((_) => _clientWith(adapter))],
  );
  addTearDown(container.dispose);
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: const MaterialApp(home: Scaffold(body: BoardView())),
    ),
  );
  return container;
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('board rail (T1)', () {
    testWidgets('project cards show mission/ask/cost counts', (tester) async {
      final adapter = _BoardAdapter();
      final container = await _pumpBoard(tester, adapter);
      // runAsync: the fake-adapter's Dio futures are REAL-async; awaiting
      // them in the fake-async test zone deadlocks (nothing pumps the
      // microtask queue). Same idiom note as test/e2e/pump_app.dart.
      await tester.runAsync(
        () => container.read(overwatchProvider.notifier).refresh(),
      );
      await tester.pump();

      expect(
        find.byKey(const ValueKey('overwatch-project-card-alpha')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('overwatch-project-card-bravo')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('overwatch-all-bucket-all')),
        findsOneWidget,
      );
      // alpha: 1 mission, 2 asks (attention list scoped), $4.21 total.
      // (g-a2 is the '' Unassigned bucket in the batched payload — the
      // scoped endpoint never served it; the all-scope truth is used.)
      expect(
        find.textContaining('1 missions · 2 asks · \$4.21'),
        findsOneWidget,
      );
      // Unassigned bucket card: 1 mission, 0 asks, $0.50.
      expect(
        find.byKey(const ValueKey('overwatch-project-card-Unassigned')),
        findsOneWidget,
      );
      expect(
        find.textContaining('1 missions · 0 asks · \$0.50'),
        findsOneWidget,
      );
      // bravo: 1 mission, 1 ask, $1.29.
      expect(
        find.textContaining('1 missions · 1 asks · \$1.29'),
        findsOneWidget,
      );
      // ALL bucket: 3 missions, 3 asks, $6.00.
      expect(
        find.textContaining('3 missions · 3 asks · \$6.00'),
        findsOneWidget,
      );
    });

    testWidgets('tapping a project card filters the grid', (tester) async {
      final adapter = _BoardAdapter();
      final container = await _pumpBoard(tester, adapter);
      // runAsync: the fake-adapter's Dio futures are REAL-async; awaiting
      // them in the fake-async test zone deadlocks (nothing pumps the
      // microtask queue). Same idiom note as test/e2e/pump_app.dart.
      await tester.runAsync(
        () => container.read(overwatchProvider.notifier).refresh(),
      );
      await tester.pump();

      expect(
        find.byKey(const ValueKey('overwatch-mission-card-g-b1')),
        findsOneWidget,
      );

      await tester.tap(
        find.byKey(const ValueKey('overwatch-project-card-alpha')),
      );
      await tester.pump();

      expect(
        find.byKey(const ValueKey('overwatch-mission-card-g-a1')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('overwatch-mission-card-g-b1')),
        findsNothing,
      );

      // Board filtering never enters drill mode; the pick writes the
      // app-wide project context so the shell top bar agrees.
      expect(container.read(selectedProjectProvider), isNull);
      expect(container.read(selectedMissionProvider), isNull);
      expect(container.read(activeProjectProvider)?.id, 'alpha');
      expect(container.read(projectScopeProvider), ProjectScope.project);

      // ALL = app-wide global scope: it widens the grid again, keeps the
      // active project pick, and stays coherent with the top-bar toggle.
      await tester.tap(find.byKey(const ValueKey('overwatch-all-bucket-all')));
      await tester.pump();
      expect(
        find.byKey(const ValueKey('overwatch-mission-card-g-b1')),
        findsOneWidget,
      );
      expect(container.read(activeProjectProvider)?.id, 'alpha');
      expect(container.read(projectScopeProvider), ProjectScope.global);
      expect(container.read(overwatchScopeProjectIdProvider), isNull);

      // Picking a project card flips the app-wide scope back to project.
      await tester.tap(
        find.byKey(const ValueKey('overwatch-project-card-alpha')),
      );
      await tester.pump();
      expect(container.read(projectScopeProvider), ProjectScope.project);
      expect(container.read(overwatchScopeProjectIdProvider), 'alpha');
    });

    testWidgets('top-bar global scope makes overwatch show the ALL view', (
      tester,
    ) async {
      final adapter = _BoardAdapter();
      final container = await _pumpBoard(tester, adapter);
      await tester.runAsync(
        () => container.read(overwatchProvider.notifier).refresh(),
      );
      await tester.pump();
      container.read(activeProjectProvider.notifier).state = const Project(
        id: 'alpha',
        name: 'alpha',
      );
      await tester.pump();
      expect(
        find.byKey(const ValueKey('overwatch-mission-card-g-a1')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('overwatch-mission-card-g-b1')),
        findsNothing,
      );

      // Switching the app-wide scope to global widens overwatch to ALL.
      container.read(projectScopeProvider.notifier).state = ProjectScope.global;
      await tester.pump();
      expect(
        find.byKey(const ValueKey('overwatch-mission-card-g-a1')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('overwatch-mission-card-g-b1')),
        findsOneWidget,
      );
      expect(container.read(overwatchScopeProjectIdProvider), isNull);
    });

    testWidgets(
      'R1-04: per-project rail asks read the unscoped feed in project scope',
      (tester) async {
        final adapter = _BoardAdapter();
        final container = await _pumpBoard(tester, adapter);
        await tester.runAsync(
          () => container.read(overwatchProvider.notifier).refresh(),
        );
        container.read(activeProjectProvider.notifier).state = const Project(
          id: 'alpha',
          name: 'alpha',
        );
        await tester.pump();

        // Scope = alpha: the mission grid narrows to alpha's mission, but the
        // rail still renders every project card with ITS OWN asks count from
        // the unfiltered feed (bravo keeps its 1 ask instead of reading 0).
        expect(
          find.descendant(
            of: find.byKey(const ValueKey('overwatch-project-card-alpha')),
            matching: find.textContaining('2 asks'),
          ),
          findsOneWidget,
        );
        expect(
          find.descendant(
            of: find.byKey(const ValueKey('overwatch-project-card-bravo')),
            matching: find.textContaining('1 asks'),
          ),
          findsOneWidget,
        );
        // ALL bucket stays on the SCOPED queue (alpha's 2 rows only).
        expect(
          find.descendant(
            of: find.byKey(const ValueKey('overwatch-all-bucket-all')),
            matching: find.textContaining('2 asks'),
          ),
          findsOneWidget,
        );
      },
    );

    testWidgets('unassigned missions sort last', (tester) async {
      final adapter = _BoardAdapter();
      final container = await _pumpBoard(tester, adapter);
      // runAsync: the fake-adapter's Dio futures are REAL-async; awaiting
      // them in the fake-async test zone deadlocks (nothing pumps the
      // microtask queue). Same idiom note as test/e2e/pump_app.dart.
      await tester.runAsync(
        () => container.read(overwatchProvider.notifier).refresh(),
      );
      await tester.pump();

      final cards = tester.widgetList<InkWell>(
        find.byWidgetPredicate(
          (w) =>
              w is InkWell &&
              (w.key as ValueKey<String>?)?.value.startsWith(
                    'overwatch-mission-card-',
                  ) ==
                  true,
        ),
      );
      final keys = cards.map((w) => (w.key as ValueKey<String>).value).toList();
      expect(keys.last, 'overwatch-mission-card-g-a2');
    });
  });

  group('mission grid (T2)', () {
    testWidgets('card anatomy: state, objective, rounds, cost, asks badge', (
      tester,
    ) async {
      final adapter = _BoardAdapter();
      final container = await _pumpBoard(tester, adapter);
      // runAsync: the fake-adapter's Dio futures are REAL-async; awaiting
      // them in the fake-async test zone deadlocks (nothing pumps the
      // microtask queue). Same idiom note as test/e2e/pump_app.dart.
      await tester.runAsync(
        () => container.read(overwatchProvider.notifier).refresh(),
      );
      await tester.pump();

      expect(find.text('voice clone ensure pipeline'), findsOneWidget);
      expect(find.text('3/5 rounds'), findsOneWidget);
      expect(find.text(r'$4.21'), findsOneWidget);
      expect(find.text('1 plans · 2 tasks'), findsOneWidget);
      expect(find.text('forge'), findsWidgets);
      // g-a1 has 2 asks in the attention feed -> badge reads 2.
      expect(find.text('2'), findsWidgets);
    });

    testWidgets('asks badges sum to attentionProvider length (same source)', (
      tester,
    ) async {
      final adapter = _BoardAdapter();
      final container = await _pumpBoard(tester, adapter);
      // runAsync: the fake-adapter's Dio futures are REAL-async; awaiting
      // them in the fake-async test zone deadlocks (nothing pumps the
      // microtask queue). Same idiom note as test/e2e/pump_app.dart.
      await tester.runAsync(
        () => container.read(overwatchProvider.notifier).refresh(),
      );
      await tester.pump();

      final attention = container.read(attentionProvider);
      expect(attention.length, 3);

      // Sum every visible badge; each badge's goal mapping is via its card.
      var badgeTotal = 0;
      for (final finder in [
        find.descendant(
          of: find.byKey(const ValueKey('overwatch-mission-card-g-a1')),
          matching: find.byKey(const ValueKey('overwatch-asks-badge')),
        ),
        find.descendant(
          of: find.byKey(const ValueKey('overwatch-mission-card-g-a2')),
          matching: find.byKey(const ValueKey('overwatch-asks-badge')),
        ),
        find.descendant(
          of: find.byKey(const ValueKey('overwatch-mission-card-g-b1')),
          matching: find.byKey(const ValueKey('overwatch-asks-badge')),
        ),
      ]) {
        final text = tester.widget<Text>(finder).data;
        badgeTotal += int.parse(text!);
      }
      expect(badgeTotal, attention.length);
    });

    testWidgets('R1-01: mission-card tap from the ALL (global) view drills', (
      tester,
    ) async {
      final adapter = _BoardAdapter();
      final container = await _pumpBoard(tester, adapter);
      await tester.runAsync(
        () => container.read(overwatchProvider.notifier).refresh(),
      );
      container.read(projectScopeProvider.notifier).state = ProjectScope.global;
      await tester.pump();
      expect(container.read(overwatchScopeProjectIdProvider), isNull);

      // Drill a mission from the ALL grid: the drill must leave global scope
      // and adopt the mission's project so the drill actually opens.
      await tester.tap(
        find.byKey(const ValueKey('overwatch-mission-card-g-b1')),
      );
      await tester.pump();

      expect(container.read(projectScopeProvider), ProjectScope.project);
      expect(container.read(activeProjectProvider)?.id, 'bravo');
      expect(container.read(selectedProjectProvider), 'bravo');
      expect(container.read(selectedMissionProvider)?.goal.id, 'g-b1');
      expect(container.read(overwatchScopeProjectIdProvider), 'bravo');
    });

    testWidgets('R1-12: same-id placeholder takes the new name/mode/status', (
      tester,
    ) async {
      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWith((_) => _clientWith(_BoardAdapter())),
        ],
      );
      addTearDown(container.dispose);
      // Earlier pick left a bare placeholder (name == id, localPath == '').
      container.read(activeProjectProvider.notifier).state = const Project(
        id: 'alpha',
        name: 'alpha',
        localPath: '',
      );
      WidgetRef? captured;
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp(
            home: Consumer(
              builder: (_, ref, _) {
                captured = ref;
                return const SizedBox.shrink();
              },
            ),
          ),
        ),
      );

      adoptOverwatchActiveProject(
        captured!,
        id: 'alpha',
        name: 'Alpha Site',
        mode: 'local',
        status: 'archived',
      );

      final adopted = container.read(activeProjectProvider);
      expect(adopted?.name, 'Alpha Site');
      expect(adopted?.mode, 'local');
      expect(adopted?.status, 'archived');
    });

    testWidgets('tapping a mission card arms the drill handoff', (
      tester,
    ) async {
      final adapter = _BoardAdapter();
      final container = await _pumpBoard(tester, adapter);
      // runAsync: the fake-adapter's Dio futures are REAL-async; awaiting
      // them in the fake-async test zone deadlocks (nothing pumps the
      // microtask queue). Same idiom note as test/e2e/pump_app.dart.
      await tester.runAsync(
        () => container.read(overwatchProvider.notifier).refresh(),
      );
      await tester.pump();

      await tester.tap(
        find.byKey(const ValueKey('overwatch-mission-card-g-a1')),
      );
      await tester.pump();

      expect(container.read(selectedProjectProvider), 'alpha');
      expect(container.read(selectedMissionProvider)?.goal.id, 'g-a1');
    });
  });

  group('states (T3)', () {
    testWidgets('error keeps last payload behind a stale banner', (
      tester,
    ) async {
      // Attention leg fails: OW-C3 keeps the last data, raises stale+error.
      // The board must still render the mission grid under a stale banner.
      final adapter = _BoardAdapter(failPaths: {'/api/v1/attention'});
      final container = await _pumpBoard(tester, adapter);
      // runAsync: the fake-adapter's Dio futures are REAL-async; awaiting
      // them in the fake-async test zone deadlocks (nothing pumps the
      // microtask queue). Same idiom note as test/e2e/pump_app.dart.
      await tester.runAsync(
        () => container.read(overwatchProvider.notifier).refresh(),
      );
      await tester.pump();

      // Last payload kept: grid still renders cards...
      expect(
        find.byKey(const ValueKey('overwatch-mission-card-g-a1')),
        findsOneWidget,
      );
      // ...and the stale banner names the error.
      expect(
        find.byKey(const ValueKey('overwatch-board-stale')),
        findsOneWidget,
      );
      expect(find.textContaining('stale:'), findsWidgets);
    });

    testWidgets('spinner while first load is in flight', (tester) async {
      final adapter = _BoardAdapter();
      adapter.park = Completer<void>();
      tester.view.physicalSize = const Size(1400, 1000);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);
      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWith((_) => _clientWith(adapter)),
        ],
      );
      addTearDown(container.dispose);
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: const MaterialApp(home: Scaffold(body: BoardView())),
        ),
      );
      // Fire-and-forget against the parked adapter: refresh() sets
      // isLoading synchronously before its first await, so the fake-async
      // zone can observe the loading state without awaiting Dio futures.
      container.read(overwatchProvider.notifier).refresh();
      await tester.pump();

      expect(
        find.byKey(const ValueKey('overwatch-board-loading')),
        findsOneWidget,
      );

      adapter.park!.complete();
      // The refresh continuation runs in the fake-async zone, so plain
      // pumps (which flush microtasks) settle it — no runAsync wait loop,
      // which would deadlock against the same pump-driven rebuild.
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 100));
      expect(
        find.byKey(const ValueKey('overwatch-board-loading')),
        findsNothing,
      );
    });

    testWidgets('zero projects -> minimalist empty card', (tester) async {
      // The batched missions leg returning an empty missions list is the
      // zero-projects case (there is no roster GET anymore).
      final adapter = _BoardAdapter(
        routes: {
          '/api/v1/missions': {
            'project': null,
            'missions': <Map<String, dynamic>>[],
            'attention': <Map<String, dynamic>>[],
          },
          '/api/v1/attention': {'items': <Map<String, dynamic>>[]},
        },
      );
      final container = await _pumpBoard(tester, adapter);
      // An empty batch yields an empty board (no missions -> no buckets).
      await tester.runAsync(
        () => container.read(overwatchProvider.notifier).refresh(),
      );
      await tester.pump();

      expect(
        find.byKey(const ValueKey('overwatch-board-empty')),
        findsOneWidget,
      );
      expect(find.text('no projects on board'), findsOneWidget);
    });
  });
}
