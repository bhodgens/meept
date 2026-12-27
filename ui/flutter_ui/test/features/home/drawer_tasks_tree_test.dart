import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/widgets/context_drawer.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';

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

  int getTaskStepsCalls = 0;

  @override
  Future<List<Map<String, dynamic>>> listTasks({String? sessionId}) async =>
      <Map<String, dynamic>>[];

  @override
  Future<Map<String, dynamic>> getDispatchTrace(String sessionId) async => {
    'entries': <Map<String, dynamic>>[],
    'count': 0,
  };

  @override
  Future<List<Map<String, dynamic>>> getTaskSteps(String id) async {
    getTaskStepsCalls++;
    final failure = stepsFailure;
    if (failure != null) throw failure;
    return [
      {
        'id': 'step-t1-0',
        'task_id': id,
        'description': 'enumerate call sites',
        'state': 'completed',
        'sequence': 0,
        'agent_id': 'agent-bus-01',
        'token_usage': 6120,
        'created_at': '2026-12-26T08:14:02Z',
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
        'agent_id': 'agent-bus-01',
        'token_usage': 3110,
      },
    ];
  }

  @override
  Future<({List<Map<String, dynamic>> messages, int total})> getMessagesPage(
    String id, {
    int offset = 0,
    int limit = 200,
    bool includeToolCalls = false,
  }) async => (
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

Task _task(
  String id, {
  String status = 'executing',
  String? goalId,
  String? sessionId = 's-302',
  int totalJobs = 6,
  int completedJobs = 3,
}) => Task(
  id: id,
  title: 'task $id',
  description: '',
  status: status,
  sessionId: sessionId,
  goalId: goalId,
  createdAt: DateTime.utc(2026, 12, 20),
  totalJobs: totalJobs,
  completedJobs: completedJobs,
);

Plan _plan(String id, {String? goalId, String? taskID}) => Plan(
  id: id,
  title: 'plan $id',
  state: 'executing',
  createdAt: DateTime.utc(2026, 12, 20),
  updatedAt: DateTime.utc(2026, 12, 21),
  goalId: goalId,
  taskID: taskID,
);

Session _session(String id) =>
    Session(id: id, title: '302 probe', createdAt: DateTime.utc(2026, 12, 20));

void _noopTab(ContextTab _) {}
void _noopClose() {}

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

    expect(find.byKey(const ValueKey('drawer-tasks-step-0')), findsOneWidget);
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

  @override
  Future<List<Map<String, dynamic>>> listTasks({String? sessionId}) async => [
    for (final t in tasks) t.toJson(),
  ];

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
        'agent_id': 'agent-bus-01',
        'token_usage': 6120,
        'created_at': '2026-12-26T08:14:02Z',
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
        'agent_id': 'agent-bus-01',
        'token_usage': 3110,
      },
    ]);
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
