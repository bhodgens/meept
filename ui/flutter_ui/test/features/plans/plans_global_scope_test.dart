// project | global scope pins for the plans surface: in global scope the
// plans fetch calls listPlans with NO projectId (all projects), rows from
// every project render (tagged with their project name), the context label
// reads 'all projects', the per-project rollup is honestly unavailable (no
// request), and switching scope back to project refetches + resets the
// selection like a project switch.

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/plans/plans_tab.dart';
import 'package:meept_ui/providers/plans_surface_providers.dart';
import 'package:meept_ui/providers/providers.dart';

import '../../mocks/mock_websocket_service.dart';
import '../../support/hermetic_sdk_client.dart';

Map<String, dynamic> _planJson(
  String id, {
  required String title,
  required String projectId,
}) => {
  'id': id,
  'title': title,
  'description': 'fixture plan $id',
  'project_id': projectId,
  'state': 'executing',
  'created_at': DateTime.utc(2026, 12, 2).toIso8601String(),
  'updated_at': DateTime.utc(2026, 12, 18).toIso8601String(),
  'phases': const <dynamic>[],
};

class _GlobalPlansClient extends HermeticSdkClient {
  _GlobalPlansClient() : super(host: 'localhost', port: 65432);

  /// Project id of every listPlans call (null = the all-projects fetch).
  final planCalls = <String?>[];
  final rollupCalls = <String>[];

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => [
    {'id': 'proj-a', 'name': 'meept', 'status': 'active', 'mode': 'local'},
    {
      'id': 'proj-b',
      'name': 'strategist-usa',
      'status': 'active',
      'mode': 'local',
    },
  ];

  @override
  Future<List<Map<String, dynamic>>> listPlans({
    String? projectId,
    int limit = 50,
  }) async {
    planCalls.add(projectId);
    if (projectId == null) {
      return [
        _planJson('a1', title: 'alpha plan', projectId: 'proj-a'),
        _planJson('b1', title: 'beta plan', projectId: 'proj-b'),
      ];
    }
    if (projectId == 'proj-b') {
      return [_planJson('b1', title: 'beta plan', projectId: 'proj-b')];
    }
    return [_planJson('a1', title: 'alpha plan', projectId: 'proj-a')];
  }

  @override
  Future<Map<String, dynamic>?> getUsageRollup({
    required String projectId,
    int days = 30,
  }) async {
    rollupCalls.add(projectId);
    return {
      'plans': [
        {'plan_id': 'a1', 'tokens': 1000, 'cost_usd': 0.5, 'days': <dynamic>[]},
      ],
      'totals': {'tokens': 1000, 'cost_usd': 0.5},
      'window': {'from': '2026-11-21', 'to': '2026-12-20'},
    };
  }
}

/// Saturates the plans page at the daemon's max row count for R1-06.
class _SaturatedPlansClient extends _GlobalPlansClient {
  @override
  Future<List<Map<String, dynamic>>> listPlans({
    String? projectId,
    int limit = 50,
  }) async {
    planCalls.add(projectId);
    return [
      for (var i = 0; i < kListEndpointMaxLimit; i++)
        _planJson('p-$i', title: 'plan $i', projectId: 'proj-a'),
    ];
  }
}

Future<ProviderContainer> _pump(
  WidgetTester tester,
  _GlobalPlansClient client, {
  ProjectScope scope = ProjectScope.global,
}) async {
  tester.view.physicalSize = const Size(1600, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWith((ref) => client),
      websocketProvider.overrideWith((ref) => MockWebSocketService()),
      activeSessionProvider.overrideWith((ref) => null),
    ],
  );
  addTearDown(container.dispose);
  container.read(projectScopeProvider.notifier).state = scope;

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: const MaterialApp(home: Scaffold(body: PlansTab())),
    ),
  );
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 50));
  await tester.pump(const Duration(milliseconds: 50));
  return container;
}

void main() {
  testWidgets('global scope fetches all projects with no projectId', (
    tester,
  ) async {
    final client = _GlobalPlansClient();
    await _pump(tester, client);

    expect(
      client.planCalls,
      [null],
      reason: 'one GET /api/v1/plans with no project_id for all projects',
    );
    expect(
      client.rollupCalls,
      isEmpty,
      reason: 'the per-project rollup is unavailable in global scope',
    );

    final label = tester.widget<Text>(
      find.byKey(const ValueKey('plans-project-context')),
    );
    expect(label.data, 'all projects');

    // Rows from both projects render, each tagged with its project name.
    expect(find.byKey(const ValueKey('plans-row-a1-c0')), findsOneWidget);
    expect(find.byKey(const ValueKey('plans-row-b1-c0')), findsOneWidget);
    expect(find.text('alpha plan'), findsWidgets);
    expect(find.text('beta plan'), findsWidgets);
    expect(
      tester
          .widget<Text>(find.byKey(const ValueKey('plans-row-project-a1')))
          .data,
      'meept',
    );
    expect(
      tester
          .widget<Text>(find.byKey(const ValueKey('plans-row-project-b1')))
          .data,
      'strategist-usa',
    );
    expect(
      find.byKey(const ValueKey('plans-limit-note')),
      findsNothing,
      reason: 'a short page carries no truncation disclosure',
    );
    expect(tester.takeException(), isNull);
  });

  testWidgets(
    'switching scope back to project refetches and resets selection',
    (tester) async {
      final client = _GlobalPlansClient();
      final container = await _pump(tester, client);

      // Select a plan from the second project while global.
      await tester.tap(find.byKey(const ValueKey('plans-row-b1-c0')));
      await tester.pump();
      expect(container.read(selectedPlanIdProvider), 'b1');

      // global -> project: selection resets like a project switch and the
      // fetch re-issues with the active project id.
      container.read(projectScopeProvider.notifier).state =
          ProjectScope.project;
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 50));
      await tester.pump(const Duration(milliseconds: 50));

      expect(
        container.read(selectedPlanIdProvider),
        isNull,
        reason: 'a scope switch resets the plan selection',
      );
      expect(
        client.planCalls.last,
        'proj-a',
        reason: 'project scope fetches the active project only',
      );
      expect(find.byKey(const ValueKey('plans-row-b1-c0')), findsNothing);
      expect(find.byKey(const ValueKey('plans-row-a1-c0')), findsOneWidget);
      final label = tester.widget<Text>(
        find.byKey(const ValueKey('plans-project-context')),
      );
      expect(label.data, 'meept');
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets('global scope missing selection uses scope-aware copy (B-20)', (
    tester,
  ) async {
    final client = _GlobalPlansClient();
    final container = await _pump(tester, client);

    container.read(selectedPlanIdProvider.notifier).state = 'ghost-plan';
    await tester.pump();

    final missing = find.byKey(
      const ValueKey('plans-detail-selection-missing'),
    );
    expect(missing, findsOneWidget);
    expect(
      find.descendant(of: missing, matching: find.text('selection not found')),
      findsOneWidget,
    );
    expect(
      find.descendant(
        of: missing,
        matching: find.textContaining(
          'the selected plan was not found (deleted, replaced, or outside '
          'this view)',
        ),
      ),
      findsOneWidget,
    );
    expect(find.text('selection not in this project'), findsNothing);
    expect(find.textContaining('not in this project'), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets('R1-06: a saturated plans page renders the limit disclosure '
      'under the topbar', (tester) async {
    final client = _SaturatedPlansClient();
    await _pump(tester, client);

    final note = find.byKey(const ValueKey('plans-limit-note'));
    expect(note, findsOneWidget);
    expect(
      tester.widget<Text>(note).data,
      'plans limited to $kListEndpointMaxLimit',
    );
    final topbar = tester.getRect(find.byKey(const ValueKey('plans-topbar')));
    expect(
      tester.getRect(note).top,
      greaterThanOrEqualTo(topbar.bottom),
      reason: 'the disclosure sits just under the topbar',
    );
    expect(tester.takeException(), isNull);
  });
}
