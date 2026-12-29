import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/widgets/context_drawer.dart';
import 'package:meept_ui/features/home/widgets/drawer_tasks_tab.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/models/task_step_detail.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/session_notifier.dart' show SessionNotifier;
import '../../mocks/mock_websocket_service.dart';

/// 302-tree-outline drawer tasks pane tests (owner pick 2026-12-27).
///
/// Conventions mirror context_drawer_wave_b_test.dart: stubbed
/// [SdkApiClient] subclass, provider-seeded fixture tasks, the drawer
/// pumped at its real 340px width. Covers: tree renders from fixture
/// tasks/steps (plan-grouped, glyphs), state filter narrowing, task click
/// → inspector, step click → evidence detail, failure → error branch +
/// retry, and the POL-05 no-mount-time-HTTP posture.
class _StubClient extends SdkApiClient {
  _StubClient() : super(host: 'localhost', port: 8081);

  /// When non-null, getTaskSteps throws instead of answering.
  Object? stepsFailure;

  /// Per-task steps failure injection (task id -> thrown error).
  final Map<String, Object> stepsFailuresByTask = {};

  /// Per-task getTaskSteps call counter.
  final Map<String, int> stepCallsByTask = {};

  /// When non-null, getStepToolCalls throws instead of answering.
  Object? toolCallsFailure;

  /// Per-step tool-calls failure injection (step id -> thrown error), e.g. a
  /// 404-shaped failure for one missing step id.
  final Map<String, Object> toolCallsFailuresByStep = {};

  /// Recorded getStepToolCalls step ids (order of calls).
  final List<String> toolCallStepIds = [];

  /// Per-task steps override (otherwise the default two-step fixture).
  final Map<String, List<Map<String, dynamic>>> stepsByTask = {};

  /// Per-step tool-call ledger override (null = default fixture).
  List<Map<String, dynamic>>? toolCalls;

  int getTaskStepsCalls = 0;
  int getStepToolCallsCalls = 0;
  int getMessagesPageCalls = 0;

  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async => <Map<String, dynamic>>[];

  @override
  Future<Map<String, dynamic>> getDispatchTrace(String sessionId) async => {
    'entries': <Map<String, dynamic>>[],
    'count': 0,
  };

  @override
  Future<List<Map<String, dynamic>>> getTaskSteps(String id) async {
    getTaskStepsCalls++;
    stepCallsByTask[id] = (stepCallsByTask[id] ?? 0) + 1;
    final taskFailure = stepsFailuresByTask[id];
    if (taskFailure != null) throw taskFailure;
    final failure = stepsFailure;
    if (failure != null) throw failure;
    final custom = stepsByTask[id];
    if (custom != null) return custom;
    return [
      {
        'id': 'step-t1-0',
        'task_id': id,
        'description': 'enumerate call sites',
        'state': 'completed',
        'sequence': 0,
        'phase': 'build',
        'conversation_id': 'phase-build-step-t1-0',
        'agent_id': 'agent-bus-01',
        'token_usage': 6120,
        'created_at': '2026-12-26T08:14:02Z',
        'started_at': '2026-12-26T08:14:02Z',
        'completed_at': '2026-12-26T08:40:02Z',
        'evidence': [
          {
            'type': 'file_hash',
            'subject': 'internal/bus/relay.go',
            'value':
                'sha256:9f2a1b7c4d5e6f8091a2b3c4d5e6f708192a3b4c5d6e7f8091a2',
            'source': 'fs.hash',
            'timestamp': '2026-12-26T08:39:58Z',
          },
        ],
        'claims': ['call sites enumerated across tui + bus'],
        'review_verdict': 'approved',
        'review_reason': 'coverage complete',
      },
      {
        'id': 'step-t1-1',
        'task_id': id,
        'description': 'port filter predicate',
        'state': 'running',
        'sequence': 1,
        'phase': 'verify',
        'conversation_id': 'phase-verify-step-t1-1',
        'agent_id': 'agent-bus-01',
        'token_usage': 3110,
        'created_at': '2026-12-26T08:41:00Z',
        'started_at': '2026-12-26T08:41:05Z',
      },
    ];
  }

  @override
  Future<Map<String, dynamic>> getStepToolCalls(String stepId) async {
    getStepToolCallsCalls++;
    toolCallStepIds.add(stepId);
    final stepFailure = toolCallsFailuresByStep[stepId];
    if (stepFailure != null) throw stepFailure;
    final failure = toolCallsFailure;
    if (failure != null) throw failure;
    return {
      'step_id': stepId,
      'conversation_id': 'phase-build-$stepId',
      'calls':
          toolCalls ??
          const [
            {
              'tool': 'fs.read',
              'args_summary': 'internal/bus/relay.go',
              'result_size': 4096,
              'duration_ms': 830,
              'timestamp': '2026-12-26T08:15:00Z',
            },
            {
              'tool': 'shell',
              'args_summary': 'go test ./internal/bus',
              'result_size': 512,
              'duration_ms': 1900,
              'error': 'exit 1',
              'timestamp': '2026-12-26T08:16:00Z',
            },
          ],
      'source': 'step-conversation',
    };
  }

  @override
  Future<({List<Map<String, dynamic>> messages, int total})> getMessagesPage(
    String id, {
    int offset = 0,
    int limit = 200,
    bool includeToolCalls = false,
  }) async {
    getMessagesPageCalls++;
    return (
      messages: [
        {
          'id': 'm1',
          'tool_calls': [
            {'name': 'fs.read', 'args_summary': 'relay.go'},
          ],
        },
      ],
      total: 1,
    );
  }
}

Task _task(
  String id, {
  String status = 'executing',
  String? goalId,
  String? planId,
  String? planName,
  String? sessionId = 's-302',
  List<String>? linkedSessions,
  int totalJobs = 6,
  int completedJobs = 3,
}) => Task(
  id: id,
  title: 'task $id',
  description: '',
  status: status,
  sessionId: sessionId,
  linkedSessions: linkedSessions,
  goalId: goalId,
  planId: planId,
  planName: planName,
  createdAt: DateTime.utc(2026, 12, 20),
  totalJobs: totalJobs,
  completedJobs: completedJobs,
);

Plan _plan(String id, {String? goalId, String? taskID, String? title}) => Plan(
  id: id,
  title: title ?? 'plan $id',
  state: 'executing',
  createdAt: DateTime.utc(2026, 12, 20),
  updatedAt: DateTime.utc(2026, 12, 21),
  goalId: goalId,
  taskID: taskID,
);

Session _session(String id, {String? conversationId}) => Session(
  id: id,
  title: '302 probe',
  conversationId: conversationId,
  createdAt: DateTime.utc(2026, 12, 20),
);

/// A stub client whose tasks carry 2 distinct phases (build / verify) so the
/// tree's phase level renders after the deferred prefetch.
_StubClient _twoPhaseClient() => _StubClient()
  ..stepsByTask['t1'] = [
    {
      'id': 's-t1-0',
      'task_id': 't1',
      'description': 'build step',
      'state': 'completed',
      'sequence': 0,
      'phase': 'build',
    },
  ]
  ..stepsByTask['t2'] = [
    {
      'id': 's-t2-0',
      'task_id': 't2',
      'description': 'verify step',
      'state': 'pending',
      'sequence': 0,
      'phase': 'verify',
    },
  ];

void _noopTab(ContextTab _) {}
void _noopClose() {}

Future<void> _pumpTasksDrawer(
  WidgetTester tester,
  ProviderContainer container, {
  bool tickerEnabled = true,
}) async {
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        home: Scaffold(
          body: TickerMode(
            enabled: tickerEnabled,
            child: const SizedBox(
              width: 340,
              child: ContextDrawer(
                tab: ContextTab.tasks,
                onTab: _noopTab,
                onClose: _noopClose,
              ),
            ),
          ),
        ),
      ),
    ),
  );
  await tester.pump();
}

/// The rendered duration text of an inspector step row keyed by step id.
String _stepDurationText(WidgetTester tester, String stepId) {
  final text = tester.widget<Text>(
    find.descendant(
      of: find.byKey(ValueKey('drawer-step-duration-$stepId')),
      matching: find.byType(Text),
    ),
  );
  return text.data ?? '';
}

void main() {
  testWidgets('tree pane renders plan-grouped fixture tasks with glyphs', (
    tester,
  ) async {
    final client = _StubClient();
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => client),
      ],
    );
    addTearDown(container.dispose);

    // Seed providers directly: task.list/plan list through the stub return
    // empty, so push fixture state via a seed client instead.
    final seeded = _SeededTreeClient(
      tasks: [
        _task('t1', status: 'executing', goalId: 'g1'),
        _task('t2', status: 'completed', goalId: 'g1'),
        _task('t3', status: 'failed', goalId: 'g2'),
      ],
      plans: [
        _plan('p1', goalId: 'g1'),
        _plan('p2', goalId: 'g2'),
      ],
    );
    final seededContainer = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(seededContainer.dispose);
    await seededContainer.read(taskProvider.notifier).loadTasks();
    await seededContainer.read(planProvider.notifier).loadPlans();

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: seededContainer,
        child: const MaterialApp(
          home: Scaffold(
            body: SizedBox(
              width: 340,
              child: ContextDrawer(
                tab: ContextTab.tasks,
                onTab: _noopTab,
                onClose: _noopClose,
              ),
            ),
          ),
        ),
      ),
    );
    await tester.pump();

    // Tree body + both plan group heads + all three fixture tasks.
    expect(find.byKey(const ValueKey('drawer-tasks-body')), findsOneWidget);
    expect(find.text('plan p1'), findsOneWidget);
    expect(find.text('plan p2'), findsOneWidget);
    expect(find.text('task t1'), findsOneWidget);
    expect(find.text('task t2'), findsOneWidget);
    expect(find.text('task t3'), findsOneWidget);
    // Filter chips carry the real state names.
    expect(find.text('executing'), findsWidgets);
    expect(find.text('awaiting_approval'), findsOneWidget);
    expect(find.text('failed'), findsWidgets);
  });

  testWidgets('state filter narrows the tree', (tester) async {
    final seeded = _SeededTreeClient(
      tasks: [
        _task('t1', status: 'executing', goalId: 'g1'),
        _task('t2', status: 'completed', goalId: 'g1'),
      ],
      plans: [_plan('p1', goalId: 'g1')],
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: const MaterialApp(
          home: Scaffold(
            body: SizedBox(
              width: 340,
              child: ContextDrawer(
                tab: ContextTab.tasks,
                onTab: _noopTab,
                onClose: _noopClose,
              ),
            ),
          ),
        ),
      ),
    );
    await tester.pump();

    expect(find.text('task t1'), findsOneWidget);
    expect(find.text('task t2'), findsOneWidget);

    // Tap the `completed` chip: t1 disappears, t2 stays.
    await tester.tap(find.widgetWithText(InkWell, 'completed').first);
    await tester.pump();
    expect(find.text('task t1'), findsNothing);
    expect(find.text('task t2'), findsOneWidget);
  });

  testWidgets('task click opens the drawer-embedded inspector with steps', (
    tester,
  ) async {
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', status: 'executing', goalId: 'g1')],
      plans: [_plan('p1', goalId: 'g1')],
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: const MaterialApp(
          home: Scaffold(
            body: SizedBox(
              width: 340,
              child: ContextDrawer(
                tab: ContextTab.tasks,
                onTab: _noopTab,
                onClose: _noopClose,
              ),
            ),
          ),
        ),
      ),
    );
    await tester.pump();

    await tester.tap(find.text('task t1'));
    await tester.pump();
    await tester.pump(); // steps fetch resolves (sync stub)

    // Inspector replaced the tree pane (breadcrumb back, not a modal).
    expect(
      find.byKey(const ValueKey('drawer-tasks-inspector')),
      findsOneWidget,
    );
    expect(find.text('tasks'), findsWidgets); // breadcrumb + tab pill
    // Header kv rows + step rows from the stubbed steps endpoint.
    expect(find.text('enumerate call sites'), findsOneWidget);
    expect(find.text('port filter predicate'), findsOneWidget);
    expect(find.text('approved'), findsOneWidget); // verdict chip
  });

  testWidgets('step click opens the evidence detail', (tester) async {
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', status: 'executing', goalId: 'g1')],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: _StubClient(),
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: const MaterialApp(
          home: Scaffold(
            body: SizedBox(
              width: 340,
              child: ContextDrawer(
                tab: ContextTab.tasks,
                onTab: _noopTab,
                onClose: _noopClose,
              ),
            ),
          ),
        ),
      ),
    );
    await tester.pump();
    await tester.tap(find.text('task t1'));
    await tester.pump();
    await tester.pump();

    await tester.tap(find.text('enumerate call sites'));
    await tester.pump();
    await tester.pump();

    expect(
      find.byKey(const ValueKey('drawer-tasks-step-step-t1-0')),
      findsOneWidget,
    );
    // Evidence table from the fixture step.
    expect(find.text('file_hash'), findsOneWidget);
    expect(find.text('evidence (1)'), findsOneWidget);
    expect(find.text('claims'), findsOneWidget);
    // Value is truncated until tapped (truncated-expandable contract):
    // the 45-char window cannot hold the full hash's tail.
    expect(find.textContaining('c5d6e7f8091a2'), findsNothing);
    await tester.tap(find.textContaining('…'));
    await tester.pump();
    expect(find.textContaining('c5d6e7f8091a2'), findsOneWidget);
  });

  testWidgets('steps fetch failure renders the error branch with retry', (
    tester,
  ) async {
    final client = _StubClient()..stepsFailure = Exception('daemon down');
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', status: 'executing', goalId: 'g1')],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: const MaterialApp(
          home: Scaffold(
            body: SizedBox(
              width: 340,
              child: ContextDrawer(
                tab: ContextTab.tasks,
                onTab: _noopTab,
                onClose: _noopClose,
              ),
            ),
          ),
        ),
      ),
    );
    await tester.pump();
    await tester.tap(find.text('task t1'));
    await tester.pump();
    await tester.pump();

    expect(
      find.byKey(const ValueKey('drawer-tasks-steps-error')),
      findsOneWidget,
    );
    expect(find.text('retry'), findsOneWidget);

    // Retry with the failure cleared: steps land.
    seeded.stepDelegate!.stepsFailure = null;
    await tester.tap(find.text('retry'));
    await tester.pump();
    await tester.pump();
    expect(
      find.byKey(const ValueKey('drawer-tasks-steps-error')),
      findsNothing,
    );
    expect(find.text('enumerate call sites'), findsOneWidget);
  });

  testWidgets('POL-05: no mount-time HTTP — steps fetch fires only on tap', (
    tester,
  ) async {
    final client = _StubClient();
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', status: 'executing', goalId: 'g1')],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: const MaterialApp(
          home: Scaffold(
            body: SizedBox(
              width: 340,
              child: ContextDrawer(
                tab: ContextTab.tasks,
                onTab: _noopTab,
                onClose: _noopClose,
              ),
            ),
          ),
        ),
      ),
    );
    await tester.pump();
    await tester.pump();
    // Pure provider consumption at mount: no steps RPC until a task is
    // tapped.
    expect(client.getTaskStepsCalls, 0);
    await tester.tap(find.text('task t1'));
    await tester.pump();
    expect(client.getTaskStepsCalls, 1);
  });

  testWidgets('no active session renders the empty state', (tester) async {
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', status: 'executing', goalId: 'g1')],
      plans: [_plan('p1', goalId: 'g1')],
    );
    final container = ProviderContainer(
      overrides: [
        sdkClientProvider.overrideWith((ref) => seeded),
        // No active session override.
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: const MaterialApp(
          home: Scaffold(
            body: SizedBox(
              width: 340,
              child: ContextDrawer(
                tab: ContextTab.tasks,
                onTab: _noopTab,
                onClose: _noopClose,
              ),
            ),
          ),
        ),
      ),
    );
    await tester.pump();
    expect(find.byKey(const ValueKey('drawer-tasks-empty')), findsOneWidget);
  });

  test('TaskStepDetail decodes legacy rows without IC1-IC3 fields', () {
    final step = TaskStepDetail.fromJson({
      'id': 's-legacy',
      'task_id': 't-legacy',
      'description': 'legacy step',
      'state': 'completed',
      'sequence': 0,
      'created_at': '2026-12-20T00:00:00Z',
      'completed_at': '2026-12-20T00:05:00Z',
    });
    expect(step.conversationId, isNull);
    expect(step.phase, isNull);
    expect(step.startedAt, isNull);
    expect(step.toolCalls, isEmpty);
    // Legacy duration falls back to created_at -> completed_at.
    expect(step.duration, const Duration(minutes: 5));
  });

  testWidgets('plan head prefers task plan_name over the plan row title', (
    tester,
  ) async {
    final seeded = _SeededTreeClient(
      tasks: [
        _task('t1', goalId: 'g1', planId: 'p1', planName: 'Real Plan Name'),
      ],
      plans: [_plan('p1', goalId: 'g1')],
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    expect(find.text('real plan name'), findsOneWidget);
    expect(find.text('plan p1'), findsNothing);
  });

  testWidgets('plan with 2 step phases renders phase sub-groups', (
    tester,
  ) async {
    final client = _StubClient()
      ..stepsByTask['t1'] = [
        {
          'id': 's-t1-0',
          'task_id': 't1',
          'description': 'build step',
          'state': 'completed',
          'sequence': 0,
          'phase': 'build',
        },
      ]
      ..stepsByTask['t2'] = [
        {
          'id': 's-t2-0',
          'task_id': 't2',
          'description': 'verify step',
          'state': 'pending',
          'sequence': 0,
          'phase': 'verify',
        },
      ];
    final seeded = _SeededTreeClient(
      tasks: [
        _task('t1', goalId: 'g1'),
        _task('t2', goalId: 'g1'),
      ],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    // Plain plan > task tree while the deferred phase prefetch has not run.
    expect(find.byKey(const ValueKey('drawer-phase-head-build')), findsNothing);
    expect(find.text('build'), findsNothing);

    await tester.pump(const Duration(seconds: 1)); // activation timer
    await tester.pump();
    await tester.pump();

    expect(
      find.byKey(const ValueKey('drawer-phase-head-build')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('drawer-phase-head-verify')),
      findsOneWidget,
    );
    expect(find.text('build'), findsOneWidget);
    expect(find.text('verify'), findsOneWidget);
    expect(find.byKey(const ValueKey('drawer-task-row-t1')), findsOneWidget);
    expect(find.byKey(const ValueKey('drawer-task-row-t2')), findsOneWidget);
    expect(find.text('task t1'), findsOneWidget);
    expect(find.text('task t2'), findsOneWidget);
  });

  testWidgets('single-phase plan renders without a phase level', (
    tester,
  ) async {
    final client = _StubClient()
      ..stepsByTask['t1'] = [
        {
          'id': 's-t1-0',
          'task_id': 't1',
          'description': 'one',
          'state': 'completed',
          'sequence': 0,
          'phase': 'build',
        },
      ]
      ..stepsByTask['t2'] = [
        {
          'id': 's-t2-0',
          'task_id': 't2',
          'description': 'two',
          'state': 'pending',
          'sequence': 0,
          'phase': 'build',
        },
      ];
    final seeded = _SeededTreeClient(
      tasks: [
        _task('t1', goalId: 'g1'),
        _task('t2', goalId: 'g1'),
      ],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);
    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
    await tester.pump();

    expect(client.getTaskStepsCalls, 2);
    expect(find.byKey(const ValueKey('drawer-phase-head-build')), findsNothing);
    expect(find.text('build'), findsNothing);
    expect(find.text('task t1'), findsOneWidget);
    expect(find.text('task t2'), findsOneWidget);
  });

  testWidgets('step rows render live duration for running and - for pending', (
    tester,
  ) async {
    final started = DateTime.now()
        .toUtc()
        .subtract(const Duration(seconds: 75))
        .toIso8601String();
    final client = _StubClient()
      ..stepsByTask['t1'] = [
        {
          'id': 's-t1-0',
          'task_id': 't1',
          'description': 'running step',
          'state': 'running',
          'sequence': 0,
          'started_at': started,
        },
        {
          'id': 's-t1-1',
          'task_id': 't1',
          'description': 'pending step',
          'state': 'pending',
          'sequence': 1,
        },
      ];
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', goalId: 'g1')],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    await tester.tap(find.text('task t1'));
    await tester.pump();
    await tester.pump();

    final runningText = tester.widget<Text>(
      find.descendant(
        of: find.byKey(const ValueKey('drawer-step-duration-s-t1-0')),
        matching: find.byType(Text),
      ),
    );
    expect(runningText.data, isNot('-'));
    expect(runningText.data, matches(RegExp(r'^\d+[hms]')));
    final pendingText = tester.widget<Text>(
      find.descendant(
        of: find.byKey(const ValueKey('drawer-step-duration-s-t1-1')),
        matching: find.byType(Text),
      ),
    );
    expect(pendingText.data, '-');

    // Ticker is active only while mounted; unmounting cancels it.
    await tester.pump(const Duration(seconds: 1));
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('step detail renders the per-step tool-call timeline', (
    tester,
  ) async {
    final client = _StubClient();
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', goalId: 'g1')],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    await tester.tap(find.text('task t1'));
    await tester.pump();
    await tester.pump();
    await tester.tap(find.text('enumerate call sites'));
    await tester.pump();
    await tester.pump();

    expect(
      find.byKey(const ValueKey('drawer-step-tool-calls')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('drawer-tool-call-row-0')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('drawer-tool-call-row-1')),
      findsOneWidget,
    );
    expect(find.text('fs.read'), findsOneWidget);
    expect(find.text('shell'), findsOneWidget);
    expect(find.text('internal/bus/relay.go'), findsOneWidget);
    expect(find.textContaining('4.0kb'), findsOneWidget);
    expect(find.textContaining('830ms'), findsOneWidget);
    expect(find.textContaining('exit 1'), findsOneWidget);
    expect(client.getStepToolCallsCalls, 1);
    expect(client.getMessagesPageCalls, 0);
    expect(find.textContaining('no linked session'), findsNothing);
  });

  testWidgets('tool-call fetch failure renders the unavailable line', (
    tester,
  ) async {
    final client = _StubClient()..toolCallsFailure = Exception('daemon down');
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', goalId: 'g1')],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    await tester.tap(find.text('task t1'));
    await tester.pump();
    await tester.pump();
    await tester.tap(find.text('enumerate call sites'));
    await tester.pump();
    await tester.pump();

    expect(
      find.byKey(const ValueKey('drawer-step-tool-calls-unavailable')),
      findsOneWidget,
    );
    expect(find.textContaining('tool calls unavailable'), findsOneWidget);
  });

  testWidgets('empty step tool-call ledger renders the none-recorded line', (
    tester,
  ) async {
    final client = _StubClient()..toolCalls = const [];
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', goalId: 'g1')],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    await tester.tap(find.text('task t1'));
    await tester.pump();
    await tester.pump();
    await tester.tap(find.text('enumerate call sites'));
    await tester.pump();
    await tester.pump();

    expect(
      find.byKey(const ValueKey('drawer-step-tool-calls-empty')),
      findsOneWidget,
    );
    expect(find.text('no tool calls recorded for this step'), findsOneWidget);
  });

  // -----------------------------------------------------------------------
  // Fix-wave coverage: FQ-2/3/4/6/7/9/10, UX-1/2/3/6/7/8, T3 scheduled.
  // -----------------------------------------------------------------------

  testWidgets(
    'steps error stays task-scoped and retry refetches the failed task',
    (tester) async {
      // Single shared phase so the tree has no phase level and each task
      // row is unique in the tree.
      final client = _StubClient()
        ..stepsByTask['t1'] = [
          {
            'id': 's-t1-0',
            'task_id': 't1',
            'description': 'enumerate call sites',
            'state': 'completed',
            'sequence': 0,
            'phase': 'build',
          },
        ]
        ..stepsByTask['t2'] = [
          {
            'id': 's-t2-0',
            'task_id': 't2',
            'description': 'enumerate call sites',
            'state': 'pending',
            'sequence': 0,
            'phase': 'build',
          },
        ];
      final seeded = _SeededTreeClient(
        tasks: [
          _task('t1', goalId: 'g1'),
          _task('t2', goalId: 'g1'),
        ],
        plans: [_plan('p1', goalId: 'g1')],
        stepDelegate: client,
      );
      final container = ProviderContainer(
        overrides: [
          activeSessionProvider.overrideWith((ref) => _session('s-302')),
          sdkClientProvider.overrideWith((ref) => seeded),
        ],
      );
      addTearDown(container.dispose);
      await container.read(taskProvider.notifier).loadTasks();
      await container.read(planProvider.notifier).loadPlans();
      await _pumpTasksDrawer(tester, container);

      Future<void> openTask(String title) async {
        await tester.tap(find.text(title));
        await tester.pump();
        await tester.pump();
      }

      Future<void> backToTree() async {
        await tester.tap(
          find.descendant(
            of: find.byKey(const ValueKey('drawer-tasks-inspector')),
            matching: find.text('tasks'),
          ),
        );
        await tester.pump();
      }

      // Open task A first so its steps are cached in the inspector cache.
      await openTask('task t1');
      expect(find.text('enumerate call sites'), findsOneWidget);
      expect(client.stepCallsByTask['t1'], 1);
      await backToTree();

      // Task B's steps fetch fails.
      client.stepsFailuresByTask['t2'] = Exception('daemon down');
      await openTask('task t2');
      expect(
        find.byKey(const ValueKey('drawer-tasks-steps-error')),
        findsOneWidget,
      );
      expect(find.textContaining('daemon down'), findsOneWidget);
      await backToTree();

      // Opening the previously opened task A shows its own steps, never B's
      // stale error.
      await openTask('task t1');
      expect(
        find.byKey(const ValueKey('drawer-tasks-steps-error')),
        findsNothing,
      );
      expect(find.text('enumerate call sites'), findsOneWidget);
      await backToTree();

      // Retry on B must refetch (not early-return on a cache).
      await openTask('task t2');
      expect(
        find.byKey(const ValueKey('drawer-tasks-steps-error')),
        findsOneWidget,
      );
      final callsBeforeRetry = client.stepCallsByTask['t2']!;
      client.stepsFailuresByTask.remove('t2');
      await tester.tap(find.text('retry'));
      await tester.pump();
      await tester.pump();
      expect(client.stepCallsByTask['t2'], callsBeforeRetry + 1);
      expect(
        find.byKey(const ValueKey('drawer-tasks-steps-error')),
        findsNothing,
      );
      expect(find.text('enumerate call sites'), findsOneWidget);
    },
  );

  testWidgets(
    'tapping a prefetched task refetches fresh steps for the inspector',
    (tester) async {
      final client = _twoPhaseClient();
      final seeded = _SeededTreeClient(
        tasks: [
          _task('t1', goalId: 'g1'),
          _task('t2', goalId: 'g1'),
        ],
        plans: [_plan('p1', goalId: 'g1')],
        stepDelegate: client,
      );
      final container = ProviderContainer(
        overrides: [
          activeSessionProvider.overrideWith((ref) => _session('s-302')),
          sdkClientProvider.overrideWith((ref) => seeded),
        ],
      );
      addTearDown(container.dispose);
      await container.read(taskProvider.notifier).loadTasks();
      await container.read(planProvider.notifier).loadPlans();
      await _pumpTasksDrawer(tester, container);

      await tester.pump(const Duration(seconds: 1)); // deferred tree prefetch
      await tester.pump();
      await tester.pump();
      expect(client.getTaskStepsCalls, 2);
      expect(client.stepCallsByTask['t1'], 1);

      // Inspector fetch is not suppressed by the tree prefetch cache.
      await tester.tap(find.text('task t1'));
      await tester.pump();
      await tester.pump();
      expect(client.stepCallsByTask['t1'], 2);
      expect(client.getTaskStepsCalls, 3);
      expect(
        find.byKey(const ValueKey('drawer-tasks-inspector')),
        findsOneWidget,
      );
      expect(find.text('build step'), findsOneWidget);
    },
  );

  testWidgets('phase prefetch re-arms when tasks arrive after the 1s timer', (
    tester,
  ) async {
    final client = _twoPhaseClient();
    final seeded = _SeededTreeClient(
      tasks: [
        _task('t1', goalId: 'g1'),
        _task('t2', goalId: 'g1'),
      ],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await _pumpTasksDrawer(tester, container);

    // Provider is still empty when the first 1s timer fires.
    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
    expect(client.getTaskStepsCalls, 0);

    // Tasks arrive later (cold load / error retry): listener re-arms.
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await tester.pump();
    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
    await tester.pump();

    expect(client.getTaskStepsCalls, 2);
    expect(
      find.byKey(const ValueKey('drawer-phase-head-build')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('drawer-phase-head-verify')),
      findsOneWidget,
    );
  });

  testWidgets('session switch clears cached phases and re-arms the prefetch', (
    tester,
  ) async {
    final client = _twoPhaseClient();
    final seeded = _SeededTreeClient(
      tasks: [
        _task('t1', goalId: 'g1'),
        _task('t2', goalId: 'g1'),
      ],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [sdkClientProvider.overrideWith((ref) => seeded)],
    );
    addTearDown(container.dispose);
    container.read(activeSessionProvider.notifier).state = _session('s-302');
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);
    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
    await tester.pump();
    expect(
      find.byKey(const ValueKey('drawer-phase-head-build')),
      findsOneWidget,
    );
    expect(client.getTaskStepsCalls, 2);

    // Switch to a session with no tasks: caches reset, prefetch re-arms.
    container.read(activeSessionProvider.notifier).state = _session('s-303');
    await tester.pump();
    expect(find.byKey(const ValueKey('drawer-tasks-empty')), findsOneWidget);
    expect(find.byKey(const ValueKey('drawer-phase-head-build')), findsNothing);

    // Back to the original session: plain tree until the re-armed timer
    // fires and refetches the phases (proving the cache was cleared).
    container.read(activeSessionProvider.notifier).state = _session('s-302');
    await tester.pump();
    expect(find.byKey(const ValueKey('drawer-tasks-body')), findsOneWidget);
    expect(find.byKey(const ValueKey('drawer-phase-head-build')), findsNothing);
    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
    await tester.pump();
    expect(client.getTaskStepsCalls, 4);
    expect(
      find.byKey(const ValueKey('drawer-phase-head-build')),
      findsOneWidget,
    );
  });

  testWidgets('phases differing only by case collapse into one group', (
    tester,
  ) async {
    final client = _StubClient()
      ..stepsByTask['t1'] = [
        {
          'id': 's-t1-0',
          'task_id': 't1',
          'description': 'build one',
          'state': 'completed',
          'sequence': 0,
          'phase': 'Build',
        },
      ]
      ..stepsByTask['t2'] = [
        {
          'id': 's-t2-0',
          'task_id': 't2',
          'description': 'build two',
          'state': 'pending',
          'sequence': 0,
          'phase': 'build',
        },
      ]
      ..stepsByTask['t3'] = [
        {
          'id': 's-t3-0',
          'task_id': 't3',
          'description': 'verify one',
          'state': 'pending',
          'sequence': 0,
          'phase': 'verify',
        },
      ];
    final seeded = _SeededTreeClient(
      tasks: [
        _task('t1', goalId: 'g1'),
        _task('t2', goalId: 'g1'),
        _task('t3', goalId: 'g1'),
      ],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);
    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
    await tester.pump();

    expect(
      find.byKey(const ValueKey('drawer-phase-head-build')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('drawer-phase-head-verify')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('drawer-phase-group-build')),
      findsOneWidget,
    );
    expect(find.byKey(const ValueKey('drawer-task-row-t1')), findsOneWidget);
    expect(find.byKey(const ValueKey('drawer-task-row-t2')), findsOneWidget);
    expect(find.byKey(const ValueKey('drawer-task-row-t3')), findsOneWidget);
    expect(tester.takeException(), isNull);
    // Phase heads carry heading semantics (UX-6).
    expect(
      find.byWidgetPredicate(
        (w) => w is Semantics && w.properties.header == true,
      ),
      findsNWidgets(2),
    );
  });

  testWidgets('state filter keeps phase heads and the full done count', (
    tester,
  ) async {
    final client = _StubClient()
      ..stepsByTask['t1'] = [
        {
          'id': 's-t1-0',
          'task_id': 't1',
          'description': 'build step',
          'state': 'running',
          'sequence': 0,
          'phase': 'build',
        },
      ]
      ..stepsByTask['t2'] = [
        {
          'id': 's-t2-0',
          'task_id': 't2',
          'description': 'verify step',
          'state': 'pending',
          'sequence': 0,
          'phase': 'verify',
        },
      ]
      ..stepsByTask['t3'] = [
        {
          'id': 's-t3-0',
          'task_id': 't3',
          'description': 'build extra',
          'state': 'completed',
          'sequence': 0,
          'phase': 'build',
        },
      ];
    final seeded = _SeededTreeClient(
      tasks: [
        _task('t1', status: 'executing', goalId: 'g1'),
        _task('t2', status: 'pending', goalId: 'g1'),
        _task('t3', status: 'completed', goalId: 'g1'),
      ],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);
    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
    await tester.pump();

    expect(find.text('1/3 done'), findsOneWidget);

    await tester.tap(find.widgetWithText(InkWell, 'executing').first);
    await tester.pump();

    // Filter hides t2/t3 but keeps both phase heads and the full count.
    expect(
      find.byKey(const ValueKey('drawer-phase-head-build')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('drawer-phase-head-verify')),
      findsOneWidget,
    );
    expect(find.text('1/3 done'), findsOneWidget);
    expect(find.text('task t1'), findsOneWidget);
    expect(find.text('task t2'), findsNothing);
    expect(find.text('task t3'), findsNothing);
  });

  testWidgets('tool-call failure sanitizes the wrapper and retry refetches', (
    tester,
  ) async {
    final client = _StubClient()
      ..toolCallsFailure = SdkApiException(
        statusCode: 404,
        message: 'step not found: step-x',
      );
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', goalId: 'g1')],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    await tester.tap(find.text('task t1'));
    await tester.pump();
    await tester.pump();
    await tester.tap(find.text('enumerate call sites'));
    await tester.pump();
    await tester.pump();

    expect(
      find.byKey(const ValueKey('drawer-step-tool-calls-unavailable')),
      findsOneWidget,
    );
    expect(
      find.text('tool calls unavailable: step not found: step-x (HTTP 404)'),
      findsOneWidget,
    );
    expect(find.textContaining('SdkApiException'), findsNothing);

    final callsBeforeRetry = client.getStepToolCallsCalls;
    client.toolCallsFailure = null;
    // The >=11px type ramp makes the step-detail pane taller than the default
    // 800x600 test viewport; scroll the retry action into view before tapping.
    final retry = find.byKey(const ValueKey('drawer-step-tool-calls-retry'));
    await tester.ensureVisible(retry);
    await tester.pump();
    await tester.tap(retry);
    await tester.pump();
    await tester.pump();

    expect(client.getStepToolCallsCalls, callsBeforeRetry + 1);
    expect(
      find.byKey(const ValueKey('drawer-step-tool-calls-unavailable')),
      findsNothing,
    );
    expect(
      find.byKey(const ValueKey('drawer-step-tool-calls')),
      findsOneWidget,
    );
    expect(find.text('fs.read'), findsOneWidget);
  });

  testWidgets('long tool name with empty args_summary does not overflow', (
    tester,
  ) async {
    final client = _StubClient()
      ..toolCalls = [
        {
          'tool':
              'mcp__a_very_long_server_name__a_very_long_tool_name_that_exceeds_the_drawer',
          'args_summary': '',
          'result_size': 10,
          'duration_ms': 5,
        },
      ];
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', goalId: 'g1')],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    await tester.tap(find.text('task t1'));
    await tester.pump();
    await tester.pump();
    await tester.tap(find.text('enumerate call sites'));
    await tester.pump();
    await tester.pump();

    expect(tester.takeException(), isNull);
    expect(
      find.byKey(const ValueKey('drawer-tool-call-row-0')),
      findsOneWidget,
    );
  });

  testWidgets('unmeasured session-fallback tool call renders placeholder', (
    tester,
  ) async {
    final client = _StubClient()
      ..toolCalls = [
        {
          'tool': 'fs.read',
          'args_summary': '',
          'result_size': 0,
          'duration_ms': 0,
        },
      ];
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', goalId: 'g1')],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    await tester.tap(find.text('task t1'));
    await tester.pump();
    await tester.pump();
    await tester.tap(find.text('enumerate call sites'));
    await tester.pump();
    await tester.pump();

    expect(find.textContaining('0b'), findsNothing);
    expect(find.textContaining('0ms'), findsNothing);
    expect(
      find.descendant(
        of: find.byKey(const ValueKey('drawer-tool-call-row-0')),
        matching: find.text('-'),
      ),
      findsOneWidget,
    );
  });

  test(
    'TaskStepDetail.isRunning treats scheduled with started_at as active',
    () {
      final dispatched = TaskStepDetail.fromJson({
        'id': 's-sched',
        'task_id': 't1',
        'description': 'dispatched step',
        'state': 'scheduled',
        'sequence': 0,
        'started_at': '2026-12-26T08:00:00Z',
      });
      expect(dispatched.isRunning, isTrue);
      final started = DateTime.utc(2026, 12, 26, 8, 0, 0);
      expect(
        dispatched.liveDurationAt(started.add(const Duration(seconds: 30))),
        const Duration(seconds: 30),
      );

      final undispached = TaskStepDetail.fromJson({
        'id': 's-undispatched',
        'task_id': 't1',
        'description': 'not dispatched yet',
        'state': 'scheduled',
        'sequence': 1,
      });
      expect(undispached.isRunning, isFalse);
      expect(undispached.liveDurationAt(started), isNull);
      expect(undispached.duration, isNull);
    },
  );

  testWidgets('scheduled step with started_at renders a live duration', (
    tester,
  ) async {
    final started = DateTime.now()
        .toUtc()
        .subtract(const Duration(seconds: 42))
        .toIso8601String();
    final client = _StubClient()
      ..stepsByTask['t1'] = [
        {
          'id': 's-t1-0',
          'task_id': 't1',
          'description': 'dispatched step',
          'state': 'scheduled',
          'sequence': 0,
          'started_at': started,
        },
        {
          'id': 's-t1-1',
          'task_id': 't1',
          'description': 'not dispatched yet',
          'state': 'scheduled',
          'sequence': 1,
        },
      ];
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', goalId: 'g1')],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    await tester.tap(find.text('task t1'));
    await tester.pump();
    await tester.pump();

    final liveText = tester.widget<Text>(
      find.descendant(
        of: find.byKey(const ValueKey('drawer-step-duration-s-t1-0')),
        matching: find.byType(Text),
      ),
    );
    expect(liveText.data, isNot('-'));
    expect(liveText.data, matches(RegExp(r'^\d+[hms]')));

    final inactiveText = tester.widget<Text>(
      find.descendant(
        of: find.byKey(const ValueKey('drawer-step-duration-s-t1-1')),
        matching: find.byType(Text),
      ),
    );
    expect(inactiveText.data, '-');

    await tester.pump(const Duration(seconds: 1));
    await tester.pumpWidget(const SizedBox());
  });

  // -----------------------------------------------------------------------
  // Deferred-issue coverage: FQ-5/FQ-8 (#463/#464), UX-4/UX-5 (#473/#474),
  // TH-1..TH-5 (#475-#479).
  // -----------------------------------------------------------------------

  testWidgets('legacy steps sharing sequence 0 render and open by step id', (
    tester,
  ) async {
    final client = _StubClient()
      ..stepsByTask['t1'] = [
        {
          'id': 's-legacy-a',
          'task_id': 't1',
          'description': 'first legacy',
          'state': 'completed',
          'sequence': 0,
        },
        {
          'id': 's-legacy-b',
          'task_id': 't1',
          'description': 'second legacy',
          'state': 'completed',
          'sequence': 0,
        },
      ];
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', goalId: 'g1')],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    await tester.tap(find.text('task t1'));
    await tester.pump();
    await tester.pump();

    expect(tester.takeException(), isNull);
    expect(
      find.byKey(const ValueKey('drawer-step-row-s-legacy-a')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('drawer-step-row-s-legacy-b')),
      findsOneWidget,
    );

    // The second sequence-0 row opens its OWN step (not the first one).
    await tester.tap(find.text('second legacy'));
    await tester.pump();
    await tester.pump();
    expect(
      find.byKey(const ValueKey('drawer-tasks-step-s-legacy-b')),
      findsOneWidget,
    );
    expect(find.text('step 0 - second legacy'), findsOneWidget);
    expect(client.toolCallStepIds.last, 's-legacy-b');

    await tester.tap(find.text('task'));
    await tester.pump();
    await tester.tap(find.text('first legacy'));
    await tester.pump();
    await tester.pump();
    expect(
      find.byKey(const ValueKey('drawer-tasks-step-s-legacy-a')),
      findsOneWidget,
    );
    expect(find.text('step 0 - first legacy'), findsOneWidget);
    expect(client.toolCallStepIds.last, 's-legacy-a');
  });

  testWidgets('live refresh polls the open task every 5s and stops terminal', (
    tester,
  ) async {
    final started = DateTime.now().toUtc().subtract(
      const Duration(seconds: 12),
    );
    String iso(DateTime d) => d.toUtc().toIso8601String();
    final client = _StubClient()
      ..stepsByTask['t1'] = [
        {
          'id': 's-live-0',
          'task_id': 't1',
          'description': 'long running step',
          'state': 'running',
          'sequence': 0,
          'started_at': iso(started),
        },
      ];
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', goalId: 'g1')],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    await tester.tap(find.text('task t1'));
    await tester.pump();
    await tester.pump();
    expect(client.stepCallsByTask['t1'], 1);
    expect(_stepDurationText(tester, 's-live-0'), isNot('-'));

    // The daemon finishes the step while the pane stays open.
    client.stepsByTask['t1'] = [
      {
        'id': 's-live-0',
        'task_id': 't1',
        'description': 'long running step',
        'state': 'completed',
        'sequence': 0,
        'started_at': iso(started),
        'completed_at': iso(started.add(const Duration(seconds: 4))),
      },
    ];
    await tester.pump(const Duration(seconds: 5));
    await tester.pump();
    await tester.pump();

    expect(client.stepCallsByTask['t1'], 2);
    expect(_stepDurationText(tester, 's-live-0'), '4s');

    // Terminal step: the bounded refresh stops (no further polls) and the
    // live duration ticker is gone (the value stays fixed).
    await tester.pump(const Duration(seconds: 6));
    await tester.pump();
    expect(client.stepCallsByTask['t1'], 2);
    expect(_stepDurationText(tester, 's-live-0'), '4s');

    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('task spanning phases renders once under its first phase', (
    tester,
  ) async {
    final client = _StubClient()
      ..stepsByTask['t1'] = [
        {
          'id': 's-t1-0',
          'task_id': 't1',
          'description': 'build step',
          'state': 'completed',
          'sequence': 0,
          'phase': 'build',
        },
        {
          'id': 's-t1-1',
          'task_id': 't1',
          'description': 'verify step',
          'state': 'pending',
          'sequence': 1,
          'phase': 'verify',
        },
      ]
      ..stepsByTask['t2'] = [
        {
          'id': 's-t2-0',
          'task_id': 't2',
          'description': 'verify step',
          'state': 'pending',
          'sequence': 0,
          'phase': 'verify',
        },
      ];
    final seeded = _SeededTreeClient(
      tasks: [
        _task('t1', goalId: 'g1'),
        _task('t2', goalId: 'g1'),
      ],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);
    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
    await tester.pump();

    expect(
      find.byKey(const ValueKey('drawer-phase-head-build')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('drawer-phase-head-verify')),
      findsOneWidget,
    );
    // Rendered once, under its first phase (build), not under verify too.
    expect(find.byKey(const ValueKey('drawer-task-row-t1')), findsOneWidget);
    expect(find.text('task t1'), findsOneWidget);
    expect(
      find.byWidgetPredicate(
        (w) =>
            w is Semantics && w.properties.label == 'task task t1, executing',
      ),
      findsOneWidget,
    );
    expect(
      find.descendant(
        of: find.byKey(const ValueKey('drawer-phase-group-build')),
        matching: find.byKey(const ValueKey('drawer-task-row-t1')),
      ),
      findsOneWidget,
    );
    expect(
      find.descendant(
        of: find.byKey(const ValueKey('drawer-phase-group-verify')),
        matching: find.byKey(const ValueKey('drawer-task-row-t1')),
      ),
      findsNothing,
    );
    expect(
      find.descendant(
        of: find.byKey(const ValueKey('drawer-phase-group-verify')),
        matching: find.byKey(const ValueKey('drawer-task-row-t2')),
      ),
      findsOneWidget,
    );
  });

  testWidgets('phase prefetch keeps row key and restores keyboard focus', (
    tester,
  ) async {
    final client = _twoPhaseClient();
    final seeded = _SeededTreeClient(
      tasks: [
        _task('t1', goalId: 'g1'),
        _task('t2', goalId: 'g1'),
      ],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    final rowFinder = find.byKey(const ValueKey('drawer-task-row-t1'));
    expect(rowFinder, findsOneWidget);
    final ink = tester.widget<InkWell>(
      find.descendant(of: rowFinder, matching: find.byType(InkWell)),
    );
    final node = ink.focusNode!;
    node.requestFocus();
    await tester.pump();
    expect(FocusManager.instance.primaryFocus, node);

    // Let the 1s prefetch rebuild the tree (and insert phase groups).
    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
    await tester.pump();
    await tester.pump();

    expect(
      find.byKey(const ValueKey('drawer-phase-group-build')),
      findsOneWidget,
    );
    expect(rowFinder, findsOneWidget);
    expect(FocusManager.instance.primaryFocus, node);
    expect(node.hasFocus, isTrue);
  });

  testWidgets('phase prefetch failure falls back silently and tap refetches', (
    tester,
  ) async {
    final client = _twoPhaseClient()..stepsFailure = Exception('daemon down');
    final seeded = _SeededTreeClient(
      tasks: [
        _task('t1', goalId: 'g1'),
        _task('t2', goalId: 'g1'),
      ],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
    await tester.pump();

    expect(client.getTaskStepsCalls, 2);
    // Plain tree, no phase heads, no error surface.
    expect(find.byKey(const ValueKey('drawer-phase-head-build')), findsNothing);
    expect(find.byKey(const ValueKey('drawer-task-row-t1')), findsOneWidget);
    expect(find.byKey(const ValueKey('drawer-task-row-t2')), findsOneWidget);
    expect(find.textContaining('daemon down'), findsNothing);

    // A later tap refetches successfully.
    client.stepsFailure = null;
    await tester.tap(find.text('task t1'));
    await tester.pump();
    await tester.pump();
    expect(
      find.byKey(const ValueKey('drawer-tasks-inspector')),
      findsOneWidget,
    );
    expect(find.text('build step'), findsOneWidget);
    expect(client.stepCallsByTask['t1'], 2);
  });

  testWidgets('phase prefetch caps at 40 fetches per pass, then continues', (
    tester,
  ) async {
    final client = _StubClient();
    final seeded = _SeededTreeClient(
      tasks: [for (var i = 0; i < 45; i++) _task('t$i', goalId: 'g1')],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
    await tester.pump();
    expect(client.getTaskStepsCalls, 40);

    // The next bounded pass is armed and fetches the remaining 5.
    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
    await tester.pump();
    expect(client.getTaskStepsCalls, 45);
  });

  testWidgets('live duration ticker advances over real elapsed time', (
    tester,
  ) async {
    final started = DateTime.now().toUtc().subtract(const Duration(seconds: 2));
    final client = _StubClient()
      ..stepsByTask['t1'] = [
        {
          'id': 's-tick-0',
          'task_id': 't1',
          'description': 'ticking step',
          'state': 'running',
          'sequence': 0,
          'started_at': started.toIso8601String(),
        },
      ];
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', goalId: 'g1')],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);
    await tester.tap(find.text('task t1'));
    await tester.pump();
    await tester.pump();

    final before = _stepDurationText(tester, 's-tick-0');
    expect(before, matches(RegExp(r'^\d+s$')));
    // Advance real wall-clock time, then fire the 1s ticker.
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 1200)),
    );
    await tester.pump(const Duration(seconds: 1));
    final after = _stepDurationText(tester, 's-tick-0');
    expect(after, isNot(before));

    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('TickerMode(enabled: false) pauses the 1s duration ticker', (
    tester,
  ) async {
    final started = DateTime.now().toUtc().subtract(const Duration(seconds: 2));
    final client = _StubClient()
      ..stepsByTask['t1'] = [
        {
          'id': 's-pause-0',
          'task_id': 't1',
          'description': 'paused step',
          'state': 'running',
          'sequence': 0,
          'started_at': started.toIso8601String(),
        },
      ];
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', goalId: 'g1')],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container, tickerEnabled: false);
    await tester.tap(find.text('task t1'));
    await tester.pump();
    await tester.pump();

    final paused = _stepDurationText(tester, 's-pause-0');
    expect(paused, matches(RegExp(r'^\d+s$')));
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 1200)),
    );
    await tester.pump(const Duration(seconds: 1));
    expect(_stepDurationText(tester, 's-pause-0'), paused);

    // Re-enabling TickerMode restarts the ticker.
    await _pumpTasksDrawer(tester, container, tickerEnabled: true);
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 1200)),
    );
    await tester.pump(const Duration(seconds: 1));
    expect(_stepDurationText(tester, 's-pause-0'), isNot(paused));

    await tester.pumpWidget(const SizedBox());
  });

  testWidgets(
    'step detail live duration ticks and step switch refetches tool calls',
    (tester) async {
      final started = DateTime.now().toUtc().subtract(
        const Duration(seconds: 3),
      );
      final client = _StubClient()
        ..stepsByTask['t1'] = [
          {
            'id': 's-det-a',
            'task_id': 't1',
            'description': 'alpha step',
            'state': 'running',
            'sequence': 0,
            'started_at': started.toIso8601String(),
            'agent_id': 'agent-a',
          },
          {
            'id': 's-det-b',
            'task_id': 't1',
            'description': 'beta step',
            'state': 'running',
            'sequence': 1,
            'started_at': started.toIso8601String(),
            'agent_id': 'agent-b',
          },
        ];
      final seeded = _SeededTreeClient(
        tasks: [_task('t1', goalId: 'g1')],
        plans: [_plan('p1', goalId: 'g1')],
        stepDelegate: client,
      );
      final container = ProviderContainer(
        overrides: [
          activeSessionProvider.overrideWith((ref) => _session('s-302')),
          sdkClientProvider.overrideWith((ref) => seeded),
        ],
      );
      addTearDown(container.dispose);
      await container.read(taskProvider.notifier).loadTasks();
      await container.read(planProvider.notifier).loadPlans();
      await _pumpTasksDrawer(tester, container);
      await tester.tap(find.text('task t1'));
      await tester.pump();
      await tester.pump();

      await tester.tap(find.text('alpha step'));
      await tester.pump();
      await tester.pump();
      expect(
        find.byKey(const ValueKey('drawer-tasks-step-s-det-a')),
        findsOneWidget,
      );
      expect(client.toolCallStepIds, ['s-det-a']);

      String? durationShown() {
        for (final t in tester.widgetList<Text>(find.byType(Text))) {
          final d = t.data;
          if (d != null && RegExp(r'^\d+s$').hasMatch(d)) return d;
        }
        return null;
      }

      final before = durationShown();
      expect(before, isNotNull);
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 1200)),
      );
      await tester.pump(const Duration(seconds: 1));
      expect(durationShown(), isNot(before));

      // Back to the inspector and open the other step: the pane reloads and
      // refetches tool calls for the new step id.
      await tester.tap(find.text('task'));
      await tester.pump();
      await tester.tap(find.text('beta step'));
      await tester.pump();
      await tester.pump();
      expect(
        find.byKey(const ValueKey('drawer-tasks-step-s-det-b')),
        findsOneWidget,
      );
      expect(client.toolCallStepIds, ['s-det-a', 's-det-b']);
      expect(client.getStepToolCallsCalls, 2);

      await tester.pumpWidget(const SizedBox());
    },
  );

  testWidgets('synthetic plan_id group heads with the task plan_name', (
    tester,
  ) async {
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', planId: 'pid-x', planName: 'Synthetic Plan Name')],
      plans: const <Plan>[],
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    expect(find.text('synthetic plan name'), findsOneWidget);
    expect(find.text('task t1'), findsOneWidget);
  });

  testWidgets('synthetic plan_id group heads with the lowercased plan id', (
    tester,
  ) async {
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', planId: 'PID_ABC')],
      plans: const <Plan>[],
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    expect(find.text('pid_abc'), findsOneWidget);
    expect(find.text('task t1'), findsOneWidget);
  });

  testWidgets('plan head falls back to goal_id when the title is empty', (
    tester,
  ) async {
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', goalId: 'Goal-Fallback')],
      plans: [_plan('p1', goalId: 'Goal-Fallback', title: '')],
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    expect(find.text('goal-fallback'), findsOneWidget);
    expect(find.text('task t1'), findsOneWidget);
  });

  testWidgets(
    '404-shaped tool-call failure for a missing step id renders unavailable '
    'with retry',
    (tester) async {
      final client = _StubClient()
        ..toolCallsFailuresByStep['step-t1-1'] = SdkApiException(
          statusCode: 404,
          message: 'step not found: step-t1-1',
        );
      final seeded = _SeededTreeClient(
        tasks: [_task('t1', goalId: 'g1')],
        plans: [_plan('p1', goalId: 'g1')],
        stepDelegate: client,
      );
      final container = ProviderContainer(
        overrides: [
          activeSessionProvider.overrideWith((ref) => _session('s-302')),
          sdkClientProvider.overrideWith((ref) => seeded),
        ],
      );
      addTearDown(container.dispose);
      await container.read(taskProvider.notifier).loadTasks();
      await container.read(planProvider.notifier).loadPlans();
      await _pumpTasksDrawer(tester, container);
      await tester.tap(find.text('task t1'));
      await tester.pump();
      await tester.pump();

      await tester.tap(find.text('port filter predicate'));
      await tester.pump();
      await tester.pump();

      expect(
        find.byKey(const ValueKey('drawer-step-tool-calls-unavailable')),
        findsOneWidget,
      );
      expect(
        find.text(
          'tool calls unavailable: step not found: step-t1-1 (HTTP 404)',
        ),
        findsOneWidget,
      );
      expect(find.textContaining('SdkApiException'), findsNothing);
      expect(
        find.byKey(const ValueKey('drawer-step-tool-calls-retry')),
        findsOneWidget,
      );
      expect(client.toolCallStepIds, ['step-t1-1']);

      // Retry after the step materializes: the ledger renders.
      client.toolCallsFailuresByStep.remove('step-t1-1');
      await tester.tap(
        find.byKey(const ValueKey('drawer-step-tool-calls-retry')),
      );
      await tester.pump();
      await tester.pump();
      expect(
        find.byKey(const ValueKey('drawer-step-tool-calls')),
        findsOneWidget,
      );
      expect(find.text('fs.read'), findsOneWidget);

      await tester.pumpWidget(const SizedBox());
    },
  );

  // ----- session scope (#486): only the active session's linked tasks -----

  testWidgets(
    'scope follows linked_sessions: in-session task renders, other session '
    'hidden',
    (tester) async {
      final seeded = _SeededTreeClient(
        tasks: [
          _task('t-here', sessionId: null, linkedSessions: ['s-302']),
          _task('t-other', sessionId: null, linkedSessions: ['s-other']),
        ],
        plans: [],
      );
      final container = ProviderContainer(
        overrides: [
          activeSessionProvider.overrideWith((ref) => _session('s-302')),
          sdkClientProvider.overrideWith((ref) => seeded),
        ],
      );
      addTearDown(container.dispose);
      await container.read(taskProvider.notifier).loadTasks();
      await container.read(planProvider.notifier).loadPlans();
      await _pumpTasksDrawer(tester, container);

      expect(find.text('task t-here'), findsOneWidget);
      expect(find.text('task t-other'), findsNothing);

      await tester.pumpWidget(const SizedBox());
    },
  );

  testWidgets('scope matches the session conversation id in linked_sessions', (
    tester,
  ) async {
    final seeded = _SeededTreeClient(
      tasks: [
        _task('t-conv', sessionId: null, linkedSessions: ['conv-302']),
      ],
      plans: [],
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith(
          (ref) => _session('s-302', conversationId: 'conv-302'),
        ),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    expect(find.text('task t-conv'), findsOneWidget);

    await tester.pumpWidget(const SizedBox());
  });

  testWidgets(
    'conversation-id-linked task is listed after switching to a resolved '
    'session (FQ-6 #499)',
    (tester) async {
      final client = _ConversationLinkedTasksClient();
      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWith((ref) => client),
          sessionProvider.overrideWith(
            (ref) => SessionNotifier(
              sdkClient: client,
              websocket: MockWebSocketService(),
            ),
          ),
        ],
      );
      addTearDown(container.dispose);

      // Real Session resolution: the wire row carries conversation_id and
      // SessionNotifier.loadSessions parses it via Session.fromJson. The
      // drawer can only match chat-created tasks when that field survives.
      expect(container.read(sessionProvider).sessions, isEmpty);
      await container.read(sessionProvider.notifier).loadSessions();
      final resolved = container.read(sessionProvider).sessions.single;
      expect(resolved.id, 's-chat01');
      expect(
        resolved.conversationId,
        'conv-chat01',
        reason: 'real Session resolution must preserve conversation_id',
      );

      // The global provider list carries the conversation-linked row; with
      // no active session the drawer scopes to nothing.
      await container.read(taskProvider.notifier).loadTasks();
      await _pumpTasksDrawer(tester, container);
      expect(find.byKey(const ValueKey('drawer-tasks-empty')), findsOneWidget);
      expect(find.text('task t-prov'), findsNothing);
      expect(find.text('task t-conv'), findsNothing);

      // Switch to the resolved session's tasks view. The provider row whose
      // linked_sessions holds the conversation id (never the session id) is
      // listed at once; the session-scoped fetch must query the conversation
      // id and surface the server-joined row.
      container.read(activeSessionProvider.notifier).state = resolved;
      await tester.pump();
      expect(find.text('task t-prov'), findsOneWidget);
      expect(find.text('task t-conv'), findsNothing);

      await tester.pump(const Duration(seconds: 1)); // activation timer
      await tester.pump();
      await tester.pump();

      expect(client.sessionQueries, contains('conv-chat01'));
      expect(client.sessionQueries, contains('s-chat01'));
      expect(find.text('task t-conv'), findsOneWidget);
      expect(find.byKey(const ValueKey('drawer-tasks-empty')), findsNothing);

      await tester.pumpWidget(const SizedBox());
      await tester.pump(const Duration(seconds: 2));
    },
  );

  testWidgets('session-scoped fetch adds tasks absent from the provider list', (
    tester,
  ) async {
    final client = _SessionTasksClient({
      's-302': [
        _task('t-fetched', sessionId: null, linkedSessions: ['s-302']).toJson(),
      ],
    });
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => client),
      ],
    );
    addTearDown(container.dispose);
    // No taskProvider load: the provider list stays empty, so only the
    // drawer's own session-scoped fetch can supply the row.
    await _pumpTasksDrawer(tester, container);
    expect(find.text('task t-fetched'), findsNothing);

    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
    await tester.pump();

    expect(client.queries, contains('s-302'));
    expect(find.text('task t-fetched'), findsOneWidget);

    await tester.pumpWidget(const SizedBox());
  });

  // -----------------------------------------------------------------------
  // Fix-wave coverage: FQ-15/UX-5, UX-4, UX-11, UX-12, UX-15, UX-9.
  // -----------------------------------------------------------------------

  testWidgets(
    'include lineage toggle is a Switch with toggle semantics, keyboard '
    'operable and >=44px hit target (FQ-15/UX-5/UX-4)',
    (tester) async {
      final seeded = _SeededTreeClient(
        tasks: [_task('t1', goalId: 'g1')],
        plans: [_plan('p1', goalId: 'g1')],
      );
      final container = ProviderContainer(
        overrides: [
          activeSessionProvider.overrideWith((ref) => _session('s-302')),
          sdkClientProvider.overrideWith((ref) => seeded),
        ],
      );
      addTearDown(container.dispose);
      await container.read(taskProvider.notifier).loadTasks();
      await container.read(planProvider.notifier).loadPlans();
      await _pumpTasksDrawer(tester, container);
      final semantics = tester.ensureSemantics();

      final toggle = find.byKey(const ValueKey('drawer-tasks-include-lineage'));
      expect(toggle, findsOneWidget);
      expect(find.byType(Switch), findsOneWidget);
      expect(tester.widget(toggle), isA<Switch>());
      // No hand-rolled checkbox InkWell wraps the control any more.
      expect(
        find.ancestor(of: toggle, matching: find.byType(InkWell)),
        findsNothing,
      );
      expect(
        tester.getSemantics(toggle),
        isSemantics(
          label: 'include lineage',
          isToggled: false,
          hasToggledState: true,
          isButton: false,
        ),
      );

      // UX-4: the switch carries a >= 44px hit target.
      final size = tester.getSize(toggle);
      expect(size.width, greaterThanOrEqualTo(44), reason: 'UX-4 hit width');
      expect(size.height, greaterThanOrEqualTo(44), reason: 'UX-4 hit height');

      // Keyboard path: Tab to the switch, Space flips it.
      var focused = false;
      for (var i = 0; i < 40 && !focused; i++) {
        await tester.sendKeyEvent(LogicalKeyboardKey.tab);
        await tester.pump();
        final ctx = FocusManager.instance.primaryFocus?.context;
        focused =
            ctx != null && ctx.findAncestorWidgetOfExactType<Switch>() != null;
      }
      expect(
        focused,
        isTrue,
        reason: 'Tab must reach the include lineage switch',
      );
      await tester.sendKeyEvent(LogicalKeyboardKey.space);
      await tester.pump();
      await tester.pumpAndSettle();
      expect(tester.widget<Switch>(toggle).value, isTrue);
      expect(
        seeded.taskCalls.any((c) => c['include_lineage'] == true),
        isTrue,
        reason: 'keyboard toggle must refetch with include_lineage=true',
      );
      semantics.dispose();

      await tester.pumpWidget(const SizedBox());
      await tester.pump(const Duration(seconds: 2));
    },
  );

  testWidgets(
    'tapping the include lineage label toggles the switch (UX-5 #518)',
    (tester) async {
      final seeded = _SeededTreeClient(
        tasks: [_task('t1', goalId: 'g1')],
        plans: [_plan('p1', goalId: 'g1')],
      );
      final container = ProviderContainer(
        overrides: [
          activeSessionProvider.overrideWith((ref) => _session('s-302')),
          sdkClientProvider.overrideWith((ref) => seeded),
        ],
      );
      addTearDown(container.dispose);
      await container.read(taskProvider.notifier).loadTasks();
      await container.read(planProvider.notifier).loadPlans();
      await _pumpTasksDrawer(tester, container);

      final toggle = find.byKey(const ValueKey('drawer-tasks-include-lineage'));
      expect(tester.widget(toggle), isA<Switch>());
      expect(tester.widget<Switch>(toggle).value, isFalse);
      // The label is a surface for the toggle's tap target too.
      expect(
        find.byKey(const ValueKey('drawer-tasks-include-lineage-label')),
        findsOneWidget,
      );

      // Tap the TEXT label (not the switch): the row toggles.
      await tester.tap(find.text('include lineage'));
      await tester.pumpAndSettle();
      expect(tester.widget<Switch>(toggle).value, isTrue);
      expect(
        seeded.taskCalls.any((c) => c['include_lineage'] == true),
        isTrue,
        reason: 'label tap must refetch with include_lineage=true',
      );

      // Tapping the label again flips it back off.
      await tester.tap(find.text('include lineage'));
      await tester.pumpAndSettle();
      expect(tester.widget<Switch>(toggle).value, isFalse);

      await tester.pumpWidget(const SizedBox());
      await tester.pump(const Duration(seconds: 2));
    },
  );

  testWidgets(
    'task and step semantics labels and glyphs carry status (UX-15)',
    (tester) async {
      final client = _StubClient();
      final seeded = _SeededTreeClient(
        tasks: [_task('t1', status: 'executing', goalId: 'g1')],
        plans: [_plan('p1', goalId: 'g1')],
        stepDelegate: client,
      );
      final container = ProviderContainer(
        overrides: [
          activeSessionProvider.overrideWith((ref) => _session('s-302')),
          sdkClientProvider.overrideWith((ref) => seeded),
        ],
      );
      addTearDown(container.dispose);
      await container.read(taskProvider.notifier).loadTasks();
      await container.read(planProvider.notifier).loadPlans();
      await _pumpTasksDrawer(tester, container);
      final semantics = tester.ensureSemantics();

      final row = find.byKey(const ValueKey('drawer-task-row-t1'));
      expect(row, findsOneWidget);
      expect(
        find.byWidgetPredicate(
          (w) =>
              w is Semantics && w.properties.label == 'task task t1, executing',
        ),
        findsOneWidget,
        reason: 'task row label must include the state word',
      );
      expect(tester.getSemantics(row).label, contains('executing'));
      expect(
        tester
            .widgetList<Icon>(
              find.descendant(of: row, matching: find.byType(Icon)),
            )
            .any((i) => i.semanticLabel == 'executing'),
        isTrue,
        reason: 'status glyph must expose a semantic label',
      );

      await tester.tap(find.text('task t1'));
      await tester.pump();
      await tester.pump();
      final runningStep = find.byKey(
        const ValueKey('drawer-step-row-step-t1-1'),
      );
      expect(runningStep, findsOneWidget);
      expect(
        find.byWidgetPredicate(
          (w) =>
              w is Semantics &&
              w.properties.label == 'step 1 port filter predicate, running',
        ),
        findsOneWidget,
        reason: 'step row label must include the state word',
      );
      expect(tester.getSemantics(runningStep).label, contains('running'));
      expect(
        tester
            .widgetList<Icon>(
              find.descendant(of: runningStep, matching: find.byType(Icon)),
            )
            .any((i) => i.semanticLabel == 'running'),
        isTrue,
        reason: 'step glyph must expose a semantic label',
      );

      // Step detail header also announces the state word.
      await tester.tap(find.text('port filter predicate'));
      await tester.pump();
      await tester.pump();
      final header = find.text('step 1 - port filter predicate');
      expect(header, findsOneWidget);
      expect(tester.getSemantics(header).label, contains('running'));
      semantics.dispose();

      await tester.pumpWidget(const SizedBox());
      await tester.pump(const Duration(seconds: 2));
    },
  );

  testWidgets(
    'truncated evidence value is a labelled button operable by keyboard '
    '(UX-11)',
    (tester) async {
      final client = _StubClient();
      final seeded = _SeededTreeClient(
        tasks: [_task('t1', status: 'executing', goalId: 'g1')],
        plans: [_plan('p1', goalId: 'g1')],
        stepDelegate: client,
      );
      final container = ProviderContainer(
        overrides: [
          activeSessionProvider.overrideWith((ref) => _session('s-302')),
          sdkClientProvider.overrideWith((ref) => seeded),
        ],
      );
      addTearDown(container.dispose);
      await container.read(taskProvider.notifier).loadTasks();
      await container.read(planProvider.notifier).loadPlans();
      await _pumpTasksDrawer(tester, container);
      final semantics = tester.ensureSemantics();

      await tester.tap(find.text('task t1'));
      await tester.pump();
      await tester.pump();
      await tester.tap(find.text('enumerate call sites'));
      await tester.pump();
      await tester.pump();

      final toggle = find.byKey(
        const ValueKey('drawer-evidence-toggle-fs.hash-file_hash'),
      );
      expect(toggle, findsOneWidget);
      expect(tester.widget(toggle), isA<InkWell>());
      expect(
        find.byWidgetPredicate(
          (w) =>
              w is Semantics &&
              w.properties.button == true &&
              (w.properties.label ?? '').startsWith('expand evidence value'),
        ),
        findsOneWidget,
        reason: 'evidence value toggle must expose button semantics',
      );
      expect(find.textContaining('c5d6e7f8091a2'), findsNothing);

      final focusFinder = find.descendant(
        of: toggle,
        matching: find.byType(Focus),
      );
      expect(focusFinder, findsOneWidget);
      final focusNode = tester.widget<Focus>(focusFinder).focusNode;
      expect(focusNode, isNotNull);
      focusNode!.requestFocus();
      await tester.pump();
      expect(focusNode.hasFocus, isTrue);

      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pump();
      expect(
        find.textContaining('c5d6e7f8091a2'),
        findsOneWidget,
        reason: 'Enter on the focused value toggle must expand it',
      );
      expect(
        find.byWidgetPredicate(
          (w) =>
              w is Semantics &&
              w.properties.button == true &&
              (w.properties.label ?? '').startsWith('collapse evidence value'),
        ),
        findsOneWidget,
      );
      semantics.dispose();

      await tester.pumpWidget(const SizedBox());
      await tester.pump(const Duration(seconds: 2));
    },
  );

  testWidgets('drawer tasks pane never renders text below 11px (UX-12)', (
    tester,
  ) async {
    final client = _StubClient();
    final seeded = _SeededTreeClient(
      tasks: [_task('t1', goalId: 'g1')],
      plans: [_plan('p1', goalId: 'g1')],
      stepDelegate: client,
    );
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-302')),
        sdkClientProvider.overrideWith((ref) => seeded),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    await _pumpTasksDrawer(tester, container);

    void expectMinFont({required String where}) {
      final elements = find
          .descendant(
            of: find.byType(DrawerTasksTabBody),
            matching: find.byType(RichText),
          )
          .evaluate();
      var checked = 0;
      for (final element in elements) {
        // Icon glyphs are RichText too; they are sized by the icon box, not
        // by the type ramp.
        if (element.findAncestorWidgetOfExactType<Icon>() != null) continue;
        final rich = element.widget as RichText;
        final size = rich.text.style?.fontSize;
        checked++;
        expect(size, isNotNull, reason: 'unset font size in $where');
        expect(
          size!,
          greaterThanOrEqualTo(11.0),
          reason: 'UX-12: ${size}px "${rich.text.toPlainText()}" in $where',
        );
      }
      expect(checked, greaterThan(0), reason: 'no text rendered in $where');
    }

    expectMinFont(where: 'tree');
    await tester.tap(find.text('task t1'));
    await tester.pump();
    await tester.pump();
    expectMinFont(where: 'inspector');
    await tester.tap(find.text('enumerate call sites'));
    await tester.pump();
    await tester.pump();
    expectMinFont(where: 'step detail');

    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 2));
  });

  test('drawer tasks source keeps >=11px text and clean copy (UX-12/UX-9)', () {
    final source = File(
      'lib/features/home/widgets/drawer_tasks_tab.dart',
    ).readAsStringSync();
    final sizes = RegExp(
      r'fontSize:\s*([0-9.]+)',
    ).allMatches(source).map((m) => double.parse(m.group(1)!)).toList();
    expect(sizes, isNotEmpty);
    expect(
      sizes.where((s) => s < 11),
      isEmpty,
      reason: 'UX-12: drawer tasks text style below 11px: $sizes',
    );

    final emDashLines = <int>[];
    final titleCase = <String>[];
    final lines = source.split('\n');
    for (var i = 0; i < lines.length; i++) {
      final code = lines[i].replaceAll(RegExp(r'//.*$'), '');
      if (code.contains('\u2014')) emDashLines.add(i + 1);
      for (final m in RegExp(r"'((?:[^'\\]|\\.)*)'").allMatches(code)) {
        final literal = m.group(1)!;
        if (RegExp(r'^[A-Z][a-z]').hasMatch(literal)) {
          titleCase.add(literal);
        }
      }
    }
    expect(
      emDashLines,
      isEmpty,
      reason: 'UX-9: em-dash in drawer tasks user copy at lines $emDashLines',
    );
    expect(
      titleCase,
      isEmpty,
      reason: 'UX-9: Title-case drawer tasks copy: $titleCase',
    );
  });
}

/// Stub client whose task list answers per `session_id` query (the daemon's
/// session-scoped filter) and records the queried ids.
class _SessionTasksClient extends _StubClient {
  _SessionTasksClient(this.bySession);

  final Map<String, List<Map<String, dynamic>>> bySession;
  final List<String?> queries = [];

  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async {
    queries.add(sessionId);
    return bySession[sessionId] ?? const <Map<String, dynamic>>[];
  }
}

/// Stub client for the FQ-6 drawer integration pin (#499): the real session
/// list answers a wire row carrying `conversation_id`, and the task lookup
/// serves a conversation-id-linked task (`linked_sessions: ['conv-chat01']`,
/// never the session id) only for the conversation-id query (the daemon's
/// `session_tasks` join matched on the conversation id).
class _ConversationLinkedTasksClient extends _StubClient {
  /// Every `sessionId` argument the task list was queried with, in order.
  final List<String?> sessionQueries = [];

  static const Map<String, dynamic> _wireSession = {
    'id': 's-chat01',
    'name': 'chat session',
    'description': 'chat session',
    'conversation_id': 'conv-chat01',
    'origin': 'gui',
    'created_at': '2026-12-27T00:00:00Z',
    'last_activity': '2026-12-27T00:01:00Z',
  };

  static Map<String, dynamic> _taskJson(String id, String title) => {
    'id': id,
    'name': title,
    'description': '',
    'state': 'executing',
    'created_at': '2026-12-27T00:00:00Z',
    'linked_sessions': ['conv-chat01'],
  };

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async => [_wireSession];

  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async {
    sessionQueries.add(sessionId);
    if (sessionId == null) {
      // Global provider list: the conversation-linked provider row.
      return [_taskJson('t-prov', 'task t-prov')];
    }
    if (sessionId == 'conv-chat01') {
      // Server-joined row answered only for the conversation-id query.
      return [_taskJson('t-conv', 'task t-conv')];
    }
    return const <Map<String, dynamic>>[];
  }
}

/// Stub client seeding taskProvider/planProvider with fixture trees and
/// delegating the steps fetch (so failure injection stays on one object).
class _SeededTreeClient extends SdkApiClient {
  _SeededTreeClient({
    required this.tasks,
    required this.plans,
    this.stepDelegate,
  }) : super(host: 'localhost', port: 8081);

  final List<Task> tasks;
  final List<Plan> plans;
  final _StubClient? stepDelegate;

  /// Recorded session-scoped listTasks calls (include_lineage per call).
  final List<Map<String, dynamic>> taskCalls = [];

  /// Same session filter the daemon applies on `GET /api/v1/tasks?
  /// session_id=` (session_tasks join): only rows linked to the queried
  /// session come back, so the drawer's session-scoped fetch cannot leak
  /// another session's tasks in a test.
  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async {
    taskCalls.add({'session_id': sessionId, 'include_lineage': includeLineage});
    return [
      for (final t in tasks)
        if (sessionId == null || t.isLinkedToSession(sessionId)) t.toJson(),
    ];
  }

  @override
  Future<List<Map<String, dynamic>>> listPlansBySession(
    String sessionId,
  ) async => <Map<String, dynamic>>[];

  @override
  Future<List<Map<String, dynamic>>> listPlans({
    int limit = 50,
    String? projectId,
  }) async => [for (final p in plans) p.toJson()];

  @override
  Future<Map<String, dynamic>> getDispatchTrace(String sessionId) async => {
    'entries': <Map<String, dynamic>>[],
    'count': 0,
  };

  @override
  Future<List<Map<String, dynamic>>> getTaskSteps(String id) {
    final delegate = stepDelegate;
    if (delegate != null) return delegate.getTaskSteps(id);
    // Inline fixture steps (same shape _StubClient answers).
    return Future.value([
      {
        'id': 'step-t1-0',
        'task_id': id,
        'description': 'enumerate call sites',
        'state': 'completed',
        'sequence': 0,
        'phase': 'build',
        'conversation_id': 'phase-build-step-t1-0',
        'agent_id': 'agent-bus-01',
        'token_usage': 6120,
        'created_at': '2026-12-26T08:14:02Z',
        'started_at': '2026-12-26T08:14:02Z',
        'completed_at': '2026-12-26T08:40:02Z',
        'evidence': [
          {
            'type': 'file_hash',
            'subject': 'internal/bus/relay.go',
            'value':
                'sha256:9f2a1b7c4d5e6f8091a2b3c4d5e6f708192a3b4c5d6e7f8091a2',
            'source': 'fs.hash',
            'timestamp': '2026-12-26T08:39:58Z',
          },
        ],
        'claims': ['call sites enumerated across tui + bus'],
        'review_verdict': 'approved',
        'review_reason': 'coverage complete',
      },
      {
        'id': 'step-t1-1',
        'task_id': id,
        'description': 'port filter predicate',
        'state': 'running',
        'sequence': 1,
        'phase': 'verify',
        'conversation_id': 'phase-verify-step-t1-1',
        'agent_id': 'agent-bus-01',
        'token_usage': 3110,
        'created_at': '2026-12-26T08:41:00Z',
        'started_at': '2026-12-26T08:41:05Z',
      },
    ]);
  }

  @override
  Future<Map<String, dynamic>> getStepToolCalls(String stepId) {
    final delegate = stepDelegate;
    if (delegate != null) return delegate.getStepToolCalls(stepId);
    return Future.value({
      'step_id': stepId,
      'conversation_id': '',
      'calls': const <Map<String, dynamic>>[],
      'source': 'step-conversation',
    });
  }

  @override
  Future<({List<Map<String, dynamic>> messages, int total})> getMessagesPage(
    String id, {
    int offset = 0,
    int limit = 200,
    bool includeToolCalls = false,
  }) =>
      stepDelegate?.getMessagesPage(
        id,
        offset: offset,
        limit: limit,
        includeToolCalls: includeToolCalls,
      ) ??
      Future.value((messages: <Map<String, dynamic>>[], total: 0));
}
