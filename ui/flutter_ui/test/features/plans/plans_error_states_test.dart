// bughunt 2026-12-27 E-report pins for the plans surface: a FAILED fetch
// must read as failed, never as zero/empty (class 3 + class 6), and the
// detail pane must never substitute a different plan (class 4).
//
// Harness follows test/features/plans/plans_surface_test.dart: a stubbed
// SdkApiClient behind sdkClientProvider plus a no-op websocket, so no
// network is touched.

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/plans/plans_tab.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/plans_surface_providers.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';

import '../../mocks/mock_websocket_service.dart';
import '../../support/hermetic_sdk_client.dart';

// ---------------------------------------------------------------------
// Fixtures
// ---------------------------------------------------------------------

Map<String, dynamic> _planJson(
  String id, {
  required String title,
  String state = 'executing',
  List<Map<String, dynamic>> phases = const [],
}) => {
  'id': id,
  'title': title,
  'description': 'fixture plan $id',
  'project_id': 'proj-a',
  'state': state,
  'created_at': DateTime.utc(2026, 12, 2).toIso8601String(),
  'updated_at': DateTime.utc(2026, 12, 18).toIso8601String(),
  'phases': phases,
};

Map<String, dynamic> _taskJson(
  String id, {
  required String state,
  required String title,
}) => {
  'id': id,
  'name': title,
  'description': 'gate fixture',
  'state': state,
  'created_at': DateTime.utc(2026, 12, 2).toIso8601String(),
  'session_id': 'test-session',
};

/// A daemon-shaped, multi-line failure: the plans client surfaces raw
/// exception essays, which is exactly what E-10 asks the surface to
/// compress.
Exception _verboseFailure() => Exception(
  'DioException [connection error]: The connection errored: '
  'The request connection took longer than 0:00:30.000000\n'
  'StackTrace: #0 DioMixin.fetch (package:dio/src/dio_mixin.dart:488)\n'
  '#1 SdkApiClient.listPlans (package:meept_ui/services/sdk_client.dart)',
);

/// Stub SDK client for the plans surface. Failure knobs are per-endpoint
/// call counts so a "fails once, then succeeds" retry is expressible.
class _PlansStubClient extends HermeticSdkClient {
  _PlansStubClient({
    this.failPlanCalls = 0,
    this.failApprove = false,
    this.tasks = const [],
  }) : super(host: 'localhost', port: 65432);

  /// First N `listPlans` calls throw.
  final int failPlanCalls;
  final bool failApprove;
  final List<Map<String, dynamic>> tasks;

  int tasksCalls = 0;
  int approveCalls = 0;

  /// Project id of every listPlans call (in order).
  final plansCalls = <String>[];

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => [
    {'id': 'proj-a', 'name': 'meept', 'status': 'active', 'mode': 'local'},
  ];

  @override
  Future<List<Map<String, dynamic>>> listPlans({
    String? projectId,
    int limit = 50,
  }) async {
    plansCalls.add(projectId ?? '');
    if (plansCalls.length <= failPlanCalls) throw _verboseFailure();
    return [
      _planJson(
        'a1',
        title: 'voice latency audit',
        phases: [
          {
            'id': 'ph-1',
            'plan_id': 'a1',
            'name': 'instrument',
            'sequence': 1,
            'total_steps': 5,
            'completed_steps': 5,
            'failed_steps': 0,
            'state': 'executing',
            'produces': const [],
            'consumes': const [],
          },
        ],
      ),
      _planJson('a2', title: 'gui sessions consolidation', state: 'approved'),
    ];
  }

  @override
  Future<Map<String, dynamic>?> getUsageRollup({
    required String projectId,
    int days = 30,
  }) async => {
    'plans': [
      {'plan_id': 'a1', 'tokens': 890000, 'cost_usd': 2.8, 'days': <dynamic>[]},
    ],
    'totals': {'tokens': 890000, 'cost_usd': 2.8},
    'window': {'from': '2026-11-21', 'to': '2026-12-20'},
  };

  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async {
    tasksCalls++;
    return tasks;
  }

  @override
  Future<Map<String, dynamic>> approveTask(String id) async {
    approveCalls++;
    if (failApprove) {
      throw SdkApiException(message: 'gate refused', statusCode: 409);
    }
    return {'id': id, 'state': 'approved'};
  }
}

/// Two active projects: proj-a (first listed) and proj-b. Enough to prove
/// the surface follows an app-wide project SWITCH into proj-b.
class _TwoProjectClient extends _PlansStubClient {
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
    plansCalls.add(projectId ?? '');
    if (projectId == 'proj-b') {
      return [_planJson('b1', title: 'strategist tracker')];
    }
    return super.listPlans(projectId: projectId, limit: limit);
  }
}

/// Task list that fails the FIRST load and succeeds on retry, serving one
/// awaiting_approval gate.
class _RetryTasksClient extends _PlansStubClient {
  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async {
    tasksCalls++;
    if (tasksCalls == 1) throw _verboseFailure();
    return [
      _taskJson('gate-1', state: 'awaiting_approval', title: 'needs your ok'),
    ];
  }
}

Future<ProviderContainer> _pump(
  WidgetTester tester,
  _PlansStubClient client, {
  List<Override> overrides = const [],
}) async {
  tester.view.physicalSize = const Size(1600, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWith((ref) => client),
      websocketProvider.overrideWith((ref) => MockWebSocketService()),
      activeSessionProvider.overrideWith((ref) => null),
      ...overrides,
    ],
  );
  addTearDown(container.dispose);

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
  group('E-2: a failed plans fetch reads as failed, not as zero', () {
    testWidgets('totals strip and chart render the error, never plans 0 / '
        r'cost $0.00', (tester) async {
      final client = _PlansStubClient(failPlanCalls: 1);
      await _pump(tester, client);

      // E-2: the totals strip used to flatten the error to [] and print
      // 'plans 0 / cost $0.00', i.e. a factual statement that the project
      // has no spend. Check the fabricated zeros FIRST: that is the
      // defect, and this ordering makes the pin RED on the count alone.
      expect(
        find.text('plans 0'),
        findsNothing,
        reason: 'a broken plans fetch must never render "plans 0"',
      );
      expect(
        find.text(r'cost $0.00'),
        findsNothing,
        reason: r'a broken plans fetch must never render a $0.00 spend total',
      );

      // The table's own error branch (pre-existing honest surface).
      expect(find.textContaining('plans unavailable'), findsWidgets);

      // Both consumers name the failure.
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('plans-totals-strip')),
          matching: find.text('plans unavailable'),
        ),
        findsOneWidget,
        reason: 'the totals strip must branch on the plans error',
      );
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('plans-chart-pane')),
          matching: find.textContaining('plans unavailable'),
        ),
        findsOneWidget,
        reason: 'the chart pane must branch on the plans error',
      );
      expect(tester.takeException(), isNull);
    });
  });

  group('UX-4 plans topbar/retry hit targets', () {
    testWidgets('retry button and topbar dropdowns are >= 44px tall', (
      tester,
    ) async {
      final client = _PlansStubClient(failPlanCalls: 1);
      await _pump(tester, client);

      for (final key in ['plans-totals-retry', 'plans-state-filter']) {
        final finder = find.byKey(ValueKey(key));
        expect(finder, findsOneWidget, reason: key);
        expect(
          tester.getSize(finder).height,
          greaterThanOrEqualTo(44),
          reason: '$key must meet the 44px hit-target floor',
        );
      }
    });
  });

  group('E-5: the plans project context renders the project NAME', () {
    testWidgets('a UUID project id never appears in the topbar label', (
      tester,
    ) async {
      // Daemon project ids are UUIDs (internal/project/manager.go mints
      // them), so rendering the raw id put a UUID in the primary plans
      // topbar while the project name is what the operator recognises.
      final client = _PlansStubClient();
      await _pump(tester, client);

      final label = find.byKey(const ValueKey('plans-project-context'));
      expect(label, findsOneWidget);
      final text = tester.widget<Text>(label).data ?? '';
      // Plans has no project dropdown any more — the shell top bar is the
      // single selector; this is the read-only context label.
      expect(
        find.byKey(const ValueKey('plans-project-dropdown')),
        findsNothing,
      );
      expect(text, 'meept', reason: 'the context label must name the project');
      expect(
        text.contains('proj-a'),
        isFalse,
        reason: 'the context label must never render the raw project id',
      );
      expect(tester.takeException(), isNull);
    });
  });

  group(
    'E-10: the plans error is one compressed line with a working retry',
    () {
      testWidgets('the raw multi-line exception essay is compressed', (
        tester,
      ) async {
        final client = _PlansStubClient(failPlanCalls: 1);
        await _pump(tester, client);

        expect(find.byKey(const ValueKey('plans-error-note')), findsWidgets);
        expect(
          find.textContaining('StackTrace'),
          findsNothing,
          reason: 'the stack part of the DioException essay is noise inline',
        );
        expect(
          find.textContaining('DioMixin.fetch'),
          findsNothing,
          reason: 'the frame list must not ride into the note',
        );
        expect(
          find.textContaining('connection error'),
          findsWidgets,
          reason: 'the cause itself must survive the compression',
        );
      });

      testWidgets('retry re-fetches and the surface recovers', (tester) async {
        // Fails once, then serves the rows: the retry is the only re-arm.
        final client = _PlansStubClient(failPlanCalls: 1);
        await _pump(tester, client);
        final before = client.plansCalls.length;

        await tester.tap(find.byKey(const ValueKey('plans-error-retry')).first);
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 50));
        await tester.pump(const Duration(milliseconds: 50));

        expect(
          client.plansCalls.length,
          greaterThan(before),
          reason: 'retry must re-issue the plans request',
        );
        expect(
          find.text('voice latency audit'),
          findsWidgets,
          reason: 'the table renders the recovered rows',
        );
        expect(
          find.byKey(const ValueKey('plans-error-note')),
          findsNothing,
          reason: 'the note clears once the fetch succeeds',
        );
        expect(tester.takeException(), isNull);
      });
    },
  );

  group('E-6: gate approve confirms first and surfaces a refusal', () {
    List<Map<String, dynamic>> gateTasks() => [
      _taskJson('gate-1', state: 'awaiting_approval', title: 'needs your ok'),
    ];

    testWidgets('one tap does NOT approve; confirm does', (tester) async {
      final client = _PlansStubClient(tasks: gateTasks());
      await _pump(tester, client);
      expect(find.textContaining('strategic approval'), findsOneWidget);

      await tester.tap(find.widgetWithText(FilledButton, 'approve'));
      await tester.pump();

      expect(
        client.approveCalls,
        0,
        reason: 'approve is irreversible: the tap must only open the dialog',
      );
      expect(find.text('approve task - confirm action'), findsOneWidget);

      // Cancel is a real cancel.
      await tester.tap(find.text('cancel'));
      await tester.pump();
      expect(client.approveCalls, 0);
      expect(find.text('approve task - confirm action'), findsNothing);

      // Confirm runs exactly one approve.
      await tester.tap(find.widgetWithText(FilledButton, 'approve'));
      await tester.pump();
      await tester.tap(find.text('confirm'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 50));
      expect(client.approveCalls, 1);
      expect(tester.takeException(), isNull);
    });

    testWidgets('a refused approve renders a failure snackbar', (tester) async {
      final client = _PlansStubClient(failApprove: true, tasks: gateTasks());
      await _pump(tester, client);

      await tester.tap(find.widgetWithText(FilledButton, 'approve'));
      await tester.pump();
      await tester.tap(find.text('confirm'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 50));

      expect(client.approveCalls, 1);
      expect(
        find.textContaining('failed to approve task'),
        findsOneWidget,
        reason:
            'approveTask returns false on failure; the result must not '
            'be discarded silently',
      );
      expect(tester.takeException(), isNull);
    });
  });

  group('E-7: a failed task load never reads as "nothing needs approval"', () {
    testWidgets('the gate section names the failure and retries into cards', (
      tester,
    ) async {
      final client = _RetryTasksClient();
      await _pump(tester, client);

      // Before the fix this pane rendered NOTHING — identical to a healthy
      // daemon with no pending gates.
      expect(
        find.byKey(const ValueKey('plans-gate-error')),
        findsOneWidget,
        reason: 'a failed task list must render its error state',
      );
      expect(find.textContaining('task list unavailable'), findsOneWidget);
      expect(
        find.textContaining('strategic approval'),
        findsNothing,
        reason: 'no gate card may be implied while the list is unknown',
      );

      await tester.tap(find.byKey(const ValueKey('plans-gate-error-retry')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 50));
      await tester.pump(const Duration(milliseconds: 50));

      expect(
        find.textContaining('strategic approval'),
        findsOneWidget,
        reason: 'retry re-loads the task list and the gate card appears',
      );
      expect(
        find.byKey(const ValueKey('plans-gate-error')),
        findsNothing,
        reason: 'the error state clears on a successful reload',
      );
      expect(tester.takeException(), isNull);
    });
  });

  group('E-4: a project switch elsewhere re-points the plans surface', () {
    testWidgets('setting the app-wide active project refetches its plans', (
      tester,
    ) async {
      final client = _TwoProjectClient();
      // The operator had already set the app-wide active project to proj-a.
      // A project switch elsewhere must re-point the plans surface.
      final container = await _pump(
        tester,
        client,
        overrides: [
          activeProjectProvider.overrideWith(
            (ref) => const Project(id: 'proj-a', name: 'meept'),
          ),
        ],
      );

      expect(client.plansCalls.last, 'proj-a');

      // The session-column project picker (and /project-set, branches) and
      // the shell top-bar picker write activeProjectProvider. The surface
      // must follow instead of showing project #1's plans.
      container.read(activeProjectProvider.notifier).state = const Project(
        id: 'proj-b',
        name: 'strategist-usa',
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 50));
      await tester.pump(const Duration(milliseconds: 50));

      expect(
        client.plansCalls.last,
        'proj-b',
        reason: 'a project switch must re-issue the plans request for it',
      );
      expect(
        find.text('strategist tracker'),
        findsWidgets,
        reason: 'the table must show the newly active project\'s plans',
      );
      expect(
        find.text('voice latency audit'),
        findsNothing,
        reason: 'the previous project\'s rows must not survive the switch',
      );
      expect(tester.takeException(), isNull);
    });
  });

  group(
    'E-3: a selection outside the project never substitutes another plan',
    () {
      testWidgets('a stale selection renders the explicit missing state', (
        tester,
      ) async {
        final client = _PlansStubClient();
        await _pump(
          tester,
          client,
          overrides: [
            selectedPlanIdProvider.overrideWith((ref) => 'ghost-plan'),
          ],
        );

        final pane = find.byKey(const ValueKey('plans-detail-pane'));
        expect(
          find.descendant(
            of: pane,
            matching: find.text('selection not in this project'),
          ),
          findsOneWidget,
          reason:
              'a plan id that is not in the fetched rows must say so instead '
              'of rendering plans.first under the operator selection',
        );
        expect(
          find.descendant(of: pane, matching: find.text('voice latency audit')),
          findsNothing,
          reason:
              'the previous bug rendered plans.first (another plan\'s phases, '
              'artifacts and gates) under the stale selection',
        );

        // The state offers a route back to a real selection.
        await tester.tap(
          find.byKey(const ValueKey('plans-detail-select-first')),
        );
        await tester.pump();
        expect(
          find.descendant(of: pane, matching: find.text('voice latency audit')),
          findsWidgets,
          reason: 'selecting the first plan restores a real detail body',
        );
        expect(tester.takeException(), isNull);
      });
    },
  );
}
