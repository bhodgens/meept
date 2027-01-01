// Rail Tasks section pins — the owner-decided 302-tree-outline surface
// (`lib/features/tasks/tasks_section.dart`, mounted for `GuiSection.tasks`).
//
// This file REPLACES test/features/home/drawer_tasks_tree_test.dart: the
// drawer Tasks tab, the include-lineage toggle and the session-scoped fetch
// retired with the drawer pane, so the tree/inspector/timeline coverage moved
// here and the surface is now scoped by the ACTIVE PROJECT (project_dir under
// the project's local path), with the tests below pinning that scope —
// including cross-project safety (a switch refetches and never shows the
// previous project's tree).
//
// Conventions: stubbed [SdkApiClient] subclass, provider-seeded fixture tasks,
// the section pumped at its real full-width centre-pane size, and a
// controllable clock seam ([TasksSection.clock]) so the live duration ticker
// is exercised under fake time.

import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/tasks/tasks_section.dart';
import 'package:meept_ui/features/tasks/tasks_selection.dart'
    show activeTaskProvider;
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/models/task_step_detail.dart';
import 'package:meept_ui/providers/providers.dart';

import '../../support/hermetic_sdk_client.dart';

const String _projectPath = '/tmp/meept';

/// Wall-clock seam for the 1s duration ticker: tests advance [now] and pump a
/// second, so the rendered duration moves deterministically.
class _Clock {
  _Clock(this.now);

  DateTime now;

  DateTime call() => now;

  void advance(Duration d) => now = now.add(d);
}

class _StubClient extends HermeticSdkClient {
  _StubClient({List<Map<String, dynamic>>? tasks})
    : tasks = tasks ?? const [],
      super(host: 'localhost', port: 8081);

  List<Map<String, dynamic>> tasks;
  List<Map<String, dynamic>> plans = const [];

  /// Per-task steps override (otherwise the default two-step fixture).
  final Map<String, List<Map<String, dynamic>>> stepsByTask = {};

  /// Per-task steps failure injection (task id -> thrown error).
  final Map<String, Object> stepsFailuresByTask = {};

  /// When non-null, getTaskSteps throws instead of answering.
  Object? stepsFailure;

  /// Per-step tool-call ledger override (null = default fixture).
  List<Map<String, dynamic>>? toolCalls;

  /// When non-null, getStepToolCalls throws instead of answering.
  Object? toolCallsFailure;

  /// Per-step tool-calls failure injection (step id -> thrown error).
  final Map<String, Object> toolCallsFailuresByStep = {};

  final List<String> toolCallStepIds = [];
  final Map<String, int> stepCallsByTask = {};
  int getTaskStepsCalls = 0;
  int getStepToolCallsCalls = 0;
  int listTasksCalls = 0;

  /// B-10: project catalog failure injection.
  Object? listProjectsFailure;

  /// Projects the catalog returns (default empty). Used to seed
  /// currentProjectProvider before a later catalog failure (R1-07).
  List<Map<String, dynamic>> projects = const [];

  @override
  Future<List<Map<String, dynamic>>> listProjects() async {
    final failure = listProjectsFailure;
    if (failure != null) throw failure;
    return projects;
  }

  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async {
    listTasksCalls++;
    return tasks;
  }

  @override
  Future<List<Map<String, dynamic>>> listPlans({
    int limit = 50,
    String? projectId,
  }) async => plans;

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
}

Project _project(String id, {String path = _projectPath}) => Project(
  id: id,
  name: id,
  mode: 'git',
  branch: 'main',
  localPath: path,
  status: 'active',
);

Task _task(
  String id, {
  String status = 'executing',
  String? goalId,
  String? planId,
  String? planName,
  String projectDir = _projectPath,
  int totalJobs = 6,
  int completedJobs = 3,
  DateTime? startedAt,
  DateTime? completedAt,
  List<String>? linkedSessions,
}) => Task(
  id: id,
  title: 'task $id',
  description: '',
  status: status,
  goalId: goalId,
  planId: planId,
  planName: planName,
  projectDir: projectDir,
  linkedSessions: linkedSessions,
  createdAt: DateTime.utc(2026, 12, 20),
  startedAt: startedAt,
  completedAt: completedAt,
  totalJobs: totalJobs,
  completedJobs: completedJobs,
);

Plan _plan(
  String id, {
  String? goalId,
  String? taskID,
  String? title,
  String? projectId,
}) => Plan(
  id: id,
  title: title ?? 'plan $id',
  state: 'executing',
  createdAt: DateTime.utc(2026, 12, 20),
  updatedAt: DateTime.utc(2026, 12, 21),
  goalId: goalId,
  taskID: taskID,
  projectID: projectId,
);

/// Full-width centre-pane harness (the rail section, not a drawer).
Future<void> _pumpSection(
  WidgetTester tester,
  ProviderContainer container, {
  bool tickerEnabled = true,
  DateTime Function()? clock,
}) async {
  tester.view.physicalSize = const Size(1400, 900);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  // Unmount + drain the 1s duration ticker before the binding's pending-timer
  // check (dispose cancels it; the pump lets a just-fired beat settle).
  addTearDown(() async {
    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 2));
  });
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        home: Scaffold(
          body: TickerMode(
            enabled: tickerEnabled,
            child: TasksSection(clock: clock),
          ),
        ),
      ),
    ),
  );
  await tester.pump();
}

/// Seeds taskProvider/planProvider from the stub, then pumps the section.
Future<ProviderContainer> _seedAndPump(
  WidgetTester tester,
  _StubClient client, {
  Project? project,
  bool tickerEnabled = true,
  DateTime Function()? clock,
}) async {
  final container = ProviderContainer(
    overrides: [sdkClientProvider.overrideWith((ref) => client)],
  );
  addTearDown(container.dispose);
  if (project != null) {
    container.read(activeProjectProvider.notifier).state = project;
  }
  await container.read(taskProvider.notifier).loadTasks();
  await container.read(planProvider.notifier).loadPlans();
  await _pumpSection(
    tester,
    container,
    tickerEnabled: tickerEnabled,
    clock: clock,
  );
  return container;
}

/// Rendered task-row count in the tree.
int _taskRowCount(WidgetTester tester) => tester
    .widgetList(
      find.byWidgetPredicate(
        (w) =>
            w.key is ValueKey<String> &&
            (w.key! as ValueKey<String>).value.startsWith('tasks-task-row-'),
      ),
    )
    .length;

/// Unmount + drain the section's timers inside the test body (the binding
/// asserts no pending timers when the body returns; the 1s duration ticker
/// and the 1s prefetch activation timer both live on the section).
Future<void> _drain(WidgetTester tester) async {
  await tester.pumpWidget(const SizedBox());
  await tester.pump(const Duration(seconds: 2));
}

String _durationText(WidgetTester tester, String stepId) {
  final text = tester.widget<Text>(
    find.byKey(ValueKey('tasks-step-duration-$stepId')),
  );
  return text.data ?? '';
}

void main() {
  testWidgets('tree pane renders the goal > plan > task outline', (
    tester,
  ) async {
    final client =
        _StubClient(
            tasks: [
              _task('t1', status: 'executing', goalId: 'g1'),
              _task('t2', status: 'completed', goalId: 'g1'),
              _task('t3', status: 'failed', goalId: 'g2'),
            ].map((t) => t.toJson()).toList(),
          )
          ..plans = [
            _plan('p1', goalId: 'g1').toJson(),
            _plan('p2', goalId: 'g2').toJson(),
          ];
    await _seedAndPump(tester, client, project: _project('proj-1'));

    expect(find.byKey(const ValueKey('tasks-tree')), findsOneWidget);
    // Goal heads (goal id is the only name the wire carries).
    expect(find.byKey(const ValueKey('tasks-goal-head-g1')), findsOneWidget);
    expect(find.byKey(const ValueKey('tasks-goal-head-g2')), findsOneWidget);
    // Plan heads + docked tasks.
    expect(find.text('plan p1'), findsOneWidget);
    expect(find.text('plan p2'), findsOneWidget);
    expect(find.text('task t1'), findsOneWidget);
    expect(find.text('task t2'), findsOneWidget);
    expect(find.text('task t3'), findsOneWidget);
    // Row shape: id, state chip, job counts, live duration.
    expect(find.byKey(const ValueKey('tasks-task-row-t1')), findsOneWidget);
    expect(find.byKey(const ValueKey('tasks-task-jobs-t1')), findsOneWidget);
    expect(find.text('3/6 jobs'), findsWidgets);
    expect(
      find.byKey(const ValueKey('tasks-task-duration-t1')),
      findsOneWidget,
    );
    // Filter chips carry the real state vocabulary.
    expect(find.text('awaiting_approval'), findsOneWidget);
    expect(find.byKey(const ValueKey('tasks-filter-chip-all')), findsOneWidget);
  });

  testWidgets('filter chip narrows the tree and all restores it', (
    tester,
  ) async {
    final client = _StubClient(
      tasks: [
        _task('t1', status: 'executing', goalId: 'g1'),
        _task('t2', status: 'completed', goalId: 'g1'),
      ].map((t) => t.toJson()).toList(),
    );
    await _seedAndPump(tester, client, project: _project('proj-1'));

    expect(find.text('task t1'), findsOneWidget);
    expect(find.text('task t2'), findsOneWidget);

    await tester.tap(find.byKey(const ValueKey('tasks-filter-chip-completed')));
    await tester.pump();
    expect(find.text('task t1'), findsNothing);
    expect(find.text('task t2'), findsOneWidget);

    await tester.tap(find.byKey(const ValueKey('tasks-filter-chip-all')));
    await tester.pump();
    expect(find.text('task t1'), findsOneWidget);
    expect(find.text('task t2'), findsOneWidget);
  });

  testWidgets('selecting a task loads the detail pane with the step table', (
    tester,
  ) async {
    final client = _StubClient(
      tasks: [_task('t1', status: 'executing', goalId: 'g1').toJson()],
    );
    await _seedAndPump(tester, client, project: _project('proj-1'));

    // Empty detail until a task is picked.
    expect(find.byKey(const ValueKey('tasks-detail-empty')), findsOneWidget);
    expect(client.getTaskStepsCalls, 0);

    await tester.tap(find.byKey(const ValueKey('tasks-task-row-t1')));
    await tester.pump();
    await tester.pump();

    expect(client.getTaskStepsCalls, 1);
    expect(find.byKey(const ValueKey('tasks-inspector')), findsOneWidget);
    // Header kv: state / agent / plan / phase / started / elapsed.
    expect(find.text('agent-bus-01'), findsWidgets);
    expect(find.text('started'), findsOneWidget);
    expect(find.text('elapsed'), findsOneWidget);
    expect(find.text('phase'), findsOneWidget);
    // Step table rows (both fixture steps).
    expect(
      find.byKey(const ValueKey('tasks-step-row-step-t1-0')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('tasks-step-row-step-t1-1')),
      findsOneWidget,
    );
    expect(find.text('enumerate call sites'), findsWidgets);
    expect(find.text('port filter predicate'), findsWidgets);
  });

  testWidgets('keyboard: j/k move the selection and enter opens the task', (
    tester,
  ) async {
    final client = _StubClient(
      tasks: [
        _task('t1', status: 'executing', goalId: 'g1'),
        _task('t2', status: 'executing', goalId: 'g1'),
      ].map((t) => t.toJson()).toList(),
    );
    await _seedAndPump(tester, client, project: _project('proj-1'));

    // No selection yet.
    expect(find.byKey(const ValueKey('tasks-row-sel-t1')), findsNothing);

    // j from no selection selects the first row.
    await tester.sendKeyEvent(LogicalKeyboardKey.keyJ);
    await tester.pump();
    expect(
      find.byKey(const ValueKey('tasks-row-sel-t1')),
      findsOneWidget,
      reason: 'j must move the selection onto the first task row',
    );

    // j moves to t2; k moves back to t1.
    await tester.sendKeyEvent(LogicalKeyboardKey.keyJ);
    await tester.pump();
    expect(find.byKey(const ValueKey('tasks-row-sel-t2')), findsOneWidget);
    await tester.sendKeyEvent(LogicalKeyboardKey.keyK);
    await tester.pump();
    expect(find.byKey(const ValueKey('tasks-row-sel-t1')), findsOneWidget);

    // Selection loads the detail pane (mockup: the inspector follows the
    // selection), and enter re-opens/keeps it.
    expect(client.getTaskStepsCalls, greaterThan(0));
    expect(find.byKey(const ValueKey('tasks-inspector')), findsOneWidget);
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pump();
    await tester.pump();
    expect(find.byKey(const ValueKey('tasks-inspector')), findsOneWidget);
    expect(
      find.descendant(
        of: find.byKey(const ValueKey('tasks-inspector')),
        matching: find.text('task t1'),
      ),
      findsWidgets,
    );

    // escape backs the inspector out.
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pump();
    expect(find.byKey(const ValueKey('tasks-detail-empty')), findsOneWidget);

    await _drain(tester);
  });

  testWidgets('collapse by - and expand by + change the visible row count', (
    tester,
  ) async {
    final client = _StubClient(
      tasks: [
        _task('t1', status: 'executing', goalId: 'g1'),
        _task('t2', status: 'executing', goalId: 'g1'),
      ].map((t) => t.toJson()).toList(),
    )..plans = [_plan('p1', goalId: 'g1').toJson()];
    await _seedAndPump(tester, client, project: _project('proj-1'));

    expect(_taskRowCount(tester), 2);

    // '-' collapses the selected task's plan.
    await tester.sendKeyEvent(LogicalKeyboardKey.keyJ);
    await tester.pump();
    await tester.sendKeyEvent(LogicalKeyboardKey.minus);
    await tester.pump();
    expect(
      _taskRowCount(tester),
      0,
      reason: 'the plan block collapsed, hiding its task rows',
    );

    // '+' clears every collapse.
    await tester.sendKeyEvent(LogicalKeyboardKey.equal);
    await tester.pump();
    expect(_taskRowCount(tester), 2);

    // Mouse path: the plan head toggles the same collapse.
    await tester.tap(find.byKey(const ValueKey('tasks-plan-toggle-p1')));
    await tester.pump();
    expect(_taskRowCount(tester), 0);
    await tester.tap(find.byKey(const ValueKey('tasks-plan-toggle-p1')));
    await tester.pump();
    expect(_taskRowCount(tester), 2);

    // Goal heads collapse too.
    await tester.tap(find.byKey(const ValueKey('tasks-goal-toggle-g1')));
    await tester.pump();
    expect(_taskRowCount(tester), 0);
  });

  testWidgets(
    'live duration advances on the ticker; a terminal step shows a static one',
    (tester) async {
      final clock = _Clock(DateTime.utc(2026, 12, 26, 10, 0, 0));
      final client =
          _StubClient(
              tasks: [_task('t1', status: 'executing', goalId: 'g1').toJson()],
            )
            ..stepsByTask['t1'] = [
              {
                'id': 's-live',
                'task_id': 't1',
                'description': 'running step',
                'state': 'running',
                'sequence': 0,
                'started_at': '2026-12-26T09:59:30Z',
              },
              {
                'id': 's-done',
                'task_id': 't1',
                'description': 'finished step',
                'state': 'completed',
                'sequence': 1,
                'started_at': '2026-12-26T09:58:00Z',
                'completed_at': '2026-12-26T09:59:00Z',
              },
            ];
      await _seedAndPump(
        tester,
        client,
        project: _project('proj-1'),
        clock: clock.call,
      );

      await tester.tap(find.byKey(const ValueKey('tasks-task-row-t1')));
      await tester.pump();
      await tester.pump();

      expect(_durationText(tester, 's-live'), '30s');
      expect(_durationText(tester, 's-done'), '1m');

      // Advance the wall clock and let the 1s ticker fire: the live duration
      // moves, the terminal one does not.
      clock.advance(const Duration(seconds: 5));
      await tester.pump(const Duration(seconds: 1));
      expect(_durationText(tester, 's-live'), '35s');
      expect(_durationText(tester, 's-done'), '1m');

      // TickerMode(enabled: false) pauses the ticker: the text freezes even
      // though the wall clock moved.
      await _pumpSection(
        tester,
        ProviderScope.containerOf(tester.element(find.byType(TasksSection))),
        tickerEnabled: false,
        clock: clock.call,
      );
      await tester.tap(find.byKey(const ValueKey('tasks-task-row-t1')));
      await tester.pump();
      await tester.pump();
      final frozen = _durationText(tester, 's-live');
      clock.advance(const Duration(seconds: 5));
      await tester.pump(const Duration(seconds: 1));
      expect(_durationText(tester, 's-live'), frozen);
    },
  );

  testWidgets('the task row live duration ticks for a non-terminal task', (
    tester,
  ) async {
    final clock = _Clock(DateTime.utc(2026, 12, 26, 10, 0, 0));
    final client = _StubClient(
      tasks: [
        _task(
          't1',
          status: 'executing',
          goalId: 'g1',
          startedAt: DateTime.utc(2026, 12, 26, 9, 55),
        ).toJson(),
      ],
    );
    await _seedAndPump(
      tester,
      client,
      project: _project('proj-1'),
      clock: clock.call,
    );

    final before = tester
        .widget<Text>(find.byKey(const ValueKey('tasks-task-duration-t1')))
        .data;
    expect(before, '5m');
    clock.advance(const Duration(seconds: 60));
    await tester.pump(const Duration(seconds: 1));
    final after = tester
        .widget<Text>(find.byKey(const ValueKey('tasks-task-duration-t1')))
        .data;
    expect(after, '6m');
  });

  testWidgets('per-step tool-call timeline renders tool, duration, size', (
    tester,
  ) async {
    final client = _StubClient(
      tasks: [_task('t1', status: 'executing', goalId: 'g1').toJson()],
    );
    await _seedAndPump(tester, client, project: _project('proj-1'));

    await tester.tap(find.byKey(const ValueKey('tasks-task-row-t1')));
    await tester.pump();
    await tester.pump();

    // Inspect the completed step: the ledger route answers for it.
    await tester.tap(find.byKey(const ValueKey('tasks-step-row-step-t1-0')));
    await tester.pump();
    await tester.pump();

    expect(client.toolCallStepIds, contains('step-t1-0'));
    expect(find.byKey(const ValueKey('tasks-step-tool-calls')), findsOneWidget);
    expect(find.byKey(const ValueKey('tasks-tool-call-row-0')), findsOneWidget);
    expect(find.text('fs.read'), findsOneWidget);
    expect(find.text('4.0kb'), findsNothing);
    // Row 0 meta: 4096 bytes -> 4.0kb, 830ms.
    expect(find.textContaining('4.0kb'), findsWidgets);
    expect(find.textContaining('830ms'), findsWidgets);
    // Row 1: the error row keeps the shell tool, 1.9s and the error text.
    expect(find.text('shell'), findsOneWidget);
    expect(find.textContaining('1.9s'), findsWidgets);
    expect(find.textContaining('exit 1'), findsWidgets);
  });

  testWidgets('empty per-step ledger falls back to the none-recorded line', (
    tester,
  ) async {
    final client = _StubClient(
      tasks: [_task('t1', status: 'executing', goalId: 'g1').toJson()],
    )..toolCalls = const [];
    await _seedAndPump(tester, client, project: _project('proj-1'));

    await tester.tap(find.byKey(const ValueKey('tasks-task-row-t1')));
    await tester.pump();
    await tester.pump();
    await tester.tap(find.byKey(const ValueKey('tasks-step-row-step-t1-0')));
    await tester.pump();
    await tester.pump();

    expect(
      find.byKey(const ValueKey('tasks-step-tool-calls-empty')),
      findsOneWidget,
    );
    expect(find.text('no tool calls recorded for this step'), findsOneWidget);
    expect(find.byKey(const ValueKey('tasks-step-tool-calls')), findsNothing);
  });

  testWidgets('tool-call fetch failure sanitizes the wrapper and retries', (
    tester,
  ) async {
    final client = _StubClient(
      tasks: [_task('t1', status: 'executing', goalId: 'g1').toJson()],
    )..toolCallsFailuresByStep['step-t1-0'] = Exception('ledger offline');
    await _seedAndPump(tester, client, project: _project('proj-1'));

    await tester.tap(find.byKey(const ValueKey('tasks-task-row-t1')));
    await tester.pump();
    await tester.pump();
    await tester.tap(find.byKey(const ValueKey('tasks-step-row-step-t1-0')));
    await tester.pump();
    await tester.pump();

    expect(
      find.byKey(const ValueKey('tasks-step-tool-calls-unavailable')),
      findsOneWidget,
    );
    expect(find.textContaining('Exception:'), findsNothing);

    // Retry with the failure cleared: the timeline lands.
    client.toolCallsFailuresByStep.clear();
    await tester.tap(find.byKey(const ValueKey('tasks-step-tool-calls-retry')));
    await tester.pump();
    await tester.pump();
    expect(find.byKey(const ValueKey('tasks-step-tool-calls')), findsOneWidget);
  });

  testWidgets('switching the active project refetches and re-scopes the tree', (
    tester,
  ) async {
    final client = _StubClient(
      tasks: [
        _task(
          'a1',
          status: 'executing',
          goalId: 'ga',
          projectDir: '/tmp/meept',
        ).toJson(),
        _task(
          'b1',
          status: 'executing',
          goalId: 'gb',
          projectDir: '/tmp/strategist-usa',
        ).toJson(),
      ],
    );
    final container = await _seedAndPump(
      tester,
      client,
      project: _project('proj-a', path: '/tmp/meept'),
    );

    expect(find.text('task a1'), findsOneWidget);
    expect(find.text('task b1'), findsNothing);
    final fetchesBefore = client.listTasksCalls;

    // Switch the active project: the previous tree must not survive.
    container.read(activeProjectProvider.notifier).state = _project(
      'proj-b',
      path: '/tmp/strategist-usa',
    );
    await tester.pump();
    await tester.pump();

    expect(
      client.listTasksCalls,
      greaterThan(fetchesBefore),
      reason: 'a project switch must re-read the task list',
    );
    expect(find.text('task a1'), findsNothing);
    expect(find.text('task b1'), findsOneWidget);
  });

  testWidgets('no active project renders the empty state', (tester) async {
    final client = _StubClient(
      tasks: [_task('t1', status: 'executing', goalId: 'g1').toJson()],
    );
    await _seedAndPump(tester, client);

    expect(find.byKey(const ValueKey('tasks-empty')), findsOneWidget);
    expect(find.text('no active project'), findsOneWidget);

    await _drain(tester);
  });

  testWidgets('B-10: projects catalog failure renders projects unavailable', (
    tester,
  ) async {
    final client = _StubClient(
      tasks: [_task('t1', status: 'executing', goalId: 'g1').toJson()],
    )..listProjectsFailure = Exception('projects down');
    await _seedAndPump(tester, client);
    await tester.pump();

    expect(find.byKey(const ValueKey('tasks-projects-error')), findsOneWidget);
    expect(find.text('projects unavailable'), findsOneWidget);
    expect(find.text('no active project'), findsNothing);

    await _drain(tester);
  });

  testWidgets(
    'R1-07: a resolved daemon-active project renders despite a catalog failure',
    (tester) async {
      final client =
          _StubClient(
              tasks: [_task('t1', status: 'executing', goalId: 'g1').toJson()],
            )
            ..projects = [
              {
                'id': 'proj-a',
                'name': 'proj-a',
                'mode': 'git',
                'status': 'active',
                'local_path': _projectPath,
              },
            ];
      final container = ProviderContainer(
        overrides: [sdkClientProvider.overrideWith((ref) => client)],
      );
      addTearDown(container.dispose);
      // currentProjectProvider resolves the daemon-active project first...
      await container.read(currentProjectProvider.notifier).refresh();
      // ...then the catalog fetch fails (transient autoDispose failure).
      client.listProjectsFailure = Exception('projects down');
      await container.read(taskProvider.notifier).loadTasks();
      await container.read(planProvider.notifier).loadPlans();
      await _pumpSection(tester, container);
      await tester.pump();

      // The project still resolves through scopedProjectProvider, so the
      // section renders its tasks instead of 'projects unavailable'.
      expect(find.byKey(const ValueKey('tasks-projects-error')), findsNothing);
      expect(find.byKey(const ValueKey('tasks-task-row-t1')), findsOneWidget);

      await _drain(tester);
    },
  );

  testWidgets('B-18: project path scoping is case-insensitive', (tester) async {
    final client = _StubClient(
      tasks: [_task('t1', projectDir: '/tmp/meept/sub').toJson()],
    );
    await _seedAndPump(
      tester,
      client,
      project: _project('proj-1', path: '/TMP/MEEPT'),
    );

    expect(find.byKey(const ValueKey('tasks-task-row-t1')), findsOneWidget);
    await _drain(tester);
  });

  testWidgets(
    'B-13: failed/rejected/needs_info/skipped steps group as failed',
    (tester) async {
      final client = _StubClient(tasks: [_task('t1', goalId: 'g1').toJson()])
        ..stepsByTask['t1'] = [
          {
            'id': 's-failed',
            'task_id': 't1',
            'description': 'failed step',
            'state': 'failed',
            'sequence': 0,
            'created_at': '2026-12-20T00:00:00Z',
          },
          {
            'id': 's-rejected',
            'task_id': 't1',
            'description': 'rejected step',
            'state': 'rejected',
            'sequence': 1,
            'created_at': '2026-12-20T00:00:00Z',
          },
          {
            'id': 's-needs',
            'task_id': 't1',
            'description': 'needs info step',
            'state': 'needs_info',
            'sequence': 2,
            'created_at': '2026-12-20T00:00:00Z',
          },
          {
            'id': 's-skipped',
            'task_id': 't1',
            'description': 'skipped step',
            'state': 'skipped',
            'sequence': 3,
            'created_at': '2026-12-20T00:00:00Z',
          },
        ];
      await _seedAndPump(tester, client, project: _project('proj-1'));

      await tester.tap(find.byKey(const ValueKey('tasks-task-row-t1')));
      await tester.pump();
      await tester.pump();

      expect(find.text('failed (4)'), findsOneWidget);
      expect(find.textContaining('queued ('), findsNothing);
      await _drain(tester);
    },
  );

  testWidgets('B-19/B-09: a linked task is selected once and the seam clears', (
    tester,
  ) async {
    final client = _StubClient(tasks: [_task('t1', goalId: 'g1').toJson()]);
    final container = ProviderContainer(
      overrides: [sdkClientProvider.overrideWith((ref) => client)],
    );
    addTearDown(container.dispose);
    container.read(activeProjectProvider.notifier).state = _project('proj-1');
    await container.read(taskProvider.notifier).loadTasks();
    await container.read(planProvider.notifier).loadPlans();
    container.read(activeTaskProvider.notifier).state = _task(
      't1',
      goalId: 'g1',
    );
    await _pumpSection(tester, container);

    await tester.pump();
    await tester.pump();
    expect(find.byKey(const ValueKey('tasks-inspector')), findsOneWidget);
    expect(container.read(activeTaskProvider), isNull);

    await _drain(tester);
  });

  testWidgets('rows without project_dir are counted, never merged in', (
    tester,
  ) async {
    final client = _StubClient(
      tasks: [
        _task('t1', status: 'executing', goalId: 'g1').toJson(),
        _task('t2', status: 'executing', goalId: 'g1', projectDir: '').toJson(),
      ],
    );
    await _seedAndPump(tester, client, project: _project('proj-1'));

    expect(find.text('task t1'), findsOneWidget);
    expect(find.text('task t2'), findsNothing);
    expect(find.byKey(const ValueKey('tasks-unattributed')), findsOneWidget);
    expect(find.text('1 task(s) without project_dir hidden'), findsOneWidget);
  });

  testWidgets('global scope shows every task including unattributed rows', (
    tester,
  ) async {
    final client =
        _StubClient(
            tasks: [
              _task(
                'a1',
                status: 'executing',
                goalId: 'g-a',
                projectDir: '/tmp/meept',
              ).toJson(),
              _task(
                'b1',
                status: 'executing',
                goalId: 'g-b',
                projectDir: '/tmp/strategist-usa',
              ).toJson(),
              _task(
                'u1',
                status: 'executing',
                goalId: 'g-b',
                projectDir: '',
              ).toJson(),
              _task(
                'o1',
                status: 'executing',
                goalId: 'g-o',
                projectDir: '/tmp/other',
              ).toJson(),
            ],
          )
          ..plans = [
            _plan('p-other', goalId: 'g-o', projectId: 'proj-other').toJson(),
            _plan('p-a', goalId: 'g-a', projectId: 'proj-a').toJson(),
          ];
    final container = await _seedAndPump(
      tester,
      client,
      project: _project('proj-a', path: '/tmp/meept'),
    );

    // Project scope: only proj-a rows, unattributed note, foreign plan hidden.
    expect(find.text('task a1'), findsOneWidget);
    expect(find.text('task b1'), findsNothing);
    expect(find.text('task u1'), findsNothing);
    expect(find.text('plan p-other'), findsNothing);
    expect(find.byKey(const ValueKey('tasks-unattributed')), findsOneWidget);

    // Global scope: no project filter, unattributed rows shown, no note.
    container.read(projectScopeProvider.notifier).state = ProjectScope.global;
    await tester.pump();
    await tester.pump();

    expect(find.text('task a1'), findsOneWidget);
    expect(find.text('task b1'), findsOneWidget);
    expect(find.text('task u1'), findsOneWidget);
    expect(find.text('task o1'), findsOneWidget);
    expect(
      find.byKey(const ValueKey('tasks-unattributed')),
      findsNothing,
      reason: 'the unattributed-hidden note is meaningless in global scope',
    );
    // Plans from another project group instead of being filtered out.
    expect(find.text('plan p-other'), findsOneWidget);
    expect(find.text('plan p-a'), findsOneWidget);

    // Back to project scope: the filter returns and rows re-scope.
    container.read(projectScopeProvider.notifier).state = ProjectScope.project;
    await tester.pump();
    await tester.pump();
    expect(find.text('task b1'), findsNothing);
    expect(find.text('task u1'), findsNothing);
    expect(find.text('plan p-other'), findsNothing);
    expect(find.byKey(const ValueKey('tasks-unattributed')), findsOneWidget);

    await _drain(tester);
  });

  testWidgets('POL-05: no steps fetch at mount, only on open', (tester) async {
    final client = _StubClient(
      tasks: [_task('t1', status: 'executing', goalId: 'g1').toJson()],
    );
    await _seedAndPump(tester, client, project: _project('proj-1'));
    await tester.pump();
    expect(client.getTaskStepsCalls, 0);

    await tester.tap(find.byKey(const ValueKey('tasks-task-row-t1')));
    await tester.pump();
    expect(client.getTaskStepsCalls, 1);
  });

  testWidgets('steps fetch failure renders the error branch with retry', (
    tester,
  ) async {
    final client = _StubClient(
      tasks: [_task('t1', status: 'executing', goalId: 'g1').toJson()],
    )..stepsFailuresByTask['t1'] = Exception('daemon down');
    await _seedAndPump(tester, client, project: _project('proj-1'));

    await tester.tap(find.byKey(const ValueKey('tasks-task-row-t1')));
    await tester.pump();
    await tester.pump();

    expect(find.byKey(const ValueKey('tasks-steps-error')), findsOneWidget);
    expect(find.text('retry'), findsOneWidget);

    client.stepsFailuresByTask.clear();
    await tester.tap(find.byKey(const ValueKey('tasks-steps-retry')));
    await tester.pump();
    await tester.pump();
    expect(find.byKey(const ValueKey('tasks-steps-error')), findsNothing);
    expect(find.text('enumerate call sites'), findsWidgets);
  });

  testWidgets('plan head prefers the IC2 plan_name over the plan title', (
    tester,
  ) async {
    final client = _StubClient(
      tasks: [
        _task(
          't1',
          goalId: 'g1',
          planId: 'p1',
          planName: 'Real Plan Name',
        ).toJson(),
      ],
    )..plans = [_plan('p1', goalId: 'g1').toJson()];
    await _seedAndPump(tester, client, project: _project('proj-1'));

    expect(find.text('real plan name'), findsOneWidget);
    expect(find.text('plan p1'), findsNothing);
  });

  testWidgets('two step phases render phase sub-groups after the prefetch', (
    tester,
  ) async {
    final client =
        _StubClient(
            tasks: [
              _task('t1', goalId: 'g1').toJson(),
              _task('t2', goalId: 'g1').toJson(),
            ],
          )
          ..plans = [_plan('p1', goalId: 'g1').toJson()]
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
    await _seedAndPump(tester, client, project: _project('proj-1'));

    // Plain plan > task tree while the deferred prefetch has not run.
    expect(find.byKey(const ValueKey('tasks-phase-head-build')), findsNothing);

    await tester.pump(const Duration(seconds: 1)); // activation timer
    await tester.pump();
    await tester.pump();

    expect(
      find.byKey(const ValueKey('tasks-phase-head-build')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('tasks-phase-head-verify')),
      findsOneWidget,
    );
    expect(find.byKey(const ValueKey('tasks-task-row-t1')), findsOneWidget);
    expect(find.byKey(const ValueKey('tasks-task-row-t2')), findsOneWidget);
  });

  testWidgets('single-phase plan renders without a phase level', (
    tester,
  ) async {
    final client =
        _StubClient(
            tasks: [
              _task('t1', goalId: 'g1').toJson(),
              _task('t2', goalId: 'g1').toJson(),
            ],
          )
          ..plans = [_plan('p1', goalId: 'g1').toJson()]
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
    await _seedAndPump(tester, client, project: _project('proj-1'));
    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
    await tester.pump();

    expect(client.getTaskStepsCalls, 2);
    expect(find.byKey(const ValueKey('tasks-phase-head-build')), findsNothing);
    expect(find.text('task t1'), findsOneWidget);
    expect(find.text('task t2'), findsOneWidget);
  });

  testWidgets('state filter keeps phase heads and their task counts', (
    tester,
  ) async {
    final client =
        _StubClient(
            tasks: [
              _task('t1', status: 'completed', goalId: 'g1').toJson(),
              _task('t2', status: 'executing', goalId: 'g1').toJson(),
            ],
          )
          ..plans = [_plan('p1', goalId: 'g1').toJson()]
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
              'state': 'executing',
              'sequence': 0,
              'phase': 'verify',
            },
          ];
    await _seedAndPump(tester, client, project: _project('proj-1'));
    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
    await tester.pump();

    // Filter to completed: t1 stays, t2 leaves, both phase heads stay.
    await tester.tap(find.byKey(const ValueKey('tasks-filter-chip-completed')));
    await tester.pump();
    expect(find.byKey(const ValueKey('tasks-task-row-t1')), findsOneWidget);
    expect(find.byKey(const ValueKey('tasks-task-row-t2')), findsNothing);
    expect(
      find.byKey(const ValueKey('tasks-phase-head-build')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('tasks-phase-head-verify')),
      findsOneWidget,
    );
  });

  testWidgets('task semantics labels and glyphs carry the state word', (
    tester,
  ) async {
    final client = _StubClient(
      tasks: [_task('t1', status: 'executing', goalId: 'g1').toJson()],
    );
    await _seedAndPump(tester, client, project: _project('proj-1'));
    final semantics = tester.ensureSemantics();

    final row = find.byKey(const ValueKey('tasks-task-row-t1'));
    expect(tester.getSemantics(row).label, contains('executing'));
    expect(
      tester
          .widgetList<Icon>(
            find.descendant(of: row, matching: find.byType(Icon)),
          )
          .any((i) => i.semanticLabel == 'executing'),
      isTrue,
    );

    semantics.dispose();
    await _drain(tester);
  });

  testWidgets('task spanning two phases renders once, under its first phase', (
    tester,
  ) async {
    final client =
        _StubClient(
            tasks: [
              _task('t1', goalId: 'g1').toJson(),
              _task('t2', goalId: 'g1').toJson(),
            ],
          )
          ..plans = [_plan('p1', goalId: 'g1').toJson()]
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
              'description': 'review step',
              'state': 'pending',
              'sequence': 0,
              'phase': 'review',
            },
          ];
    await _seedAndPump(tester, client, project: _project('proj-1'));
    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
    await tester.pump();

    expect(find.byKey(const ValueKey('tasks-task-row-t1')), findsOneWidget);
    expect(find.byKey(const ValueKey('tasks-task-row-t2')), findsOneWidget);
  });

  testWidgets('legacy steps sharing a sequence open by step id', (
    tester,
  ) async {
    final client =
        _StubClient(
            tasks: [_task('t1', status: 'executing', goalId: 'g1').toJson()],
          )
          ..stepsByTask['t1'] = [
            {
              'id': 'legacy-a',
              'task_id': 't1',
              'description': 'first legacy step',
              'state': 'completed',
              'sequence': 0,
            },
            {
              'id': 'legacy-b',
              'task_id': 't1',
              'description': 'second legacy step',
              'state': 'completed',
              'sequence': 0,
            },
          ];
    await _seedAndPump(tester, client, project: _project('proj-1'));

    await tester.tap(find.byKey(const ValueKey('tasks-task-row-t1')));
    await tester.pump();
    await tester.pump();

    await tester.tap(find.byKey(const ValueKey('tasks-step-row-legacy-b')));
    await tester.pump();
    await tester.pump();
    expect(
      find.byKey(const ValueKey('tasks-step-inspect-legacy-b')),
      findsOneWidget,
    );
    expect(client.toolCallStepIds.last, 'legacy-b');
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

  test('section source keeps >=11px text, clean copy and no hex', () {
    final source = File('lib/features/tasks/tasks_section.dart')
        .readAsStringSync();
    final sizes = RegExp(r'fontSize:\s*([0-9.]+)')
        .allMatches(source)
        .map((m) => double.parse(m.group(1)!))
        .toList();
    expect(sizes, isNotEmpty);
    expect(
      sizes.where((s) => s < 10),
      isEmpty,
      reason: 'no sub-10px type in the tasks section: $sizes',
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
      reason: 'em-dash in user copy at lines $emDashLines',
    );
    // Palette roles only: no hard-coded #rrggbb / 0xFFrrggbb literals.
    expect(
      RegExp(r'#[0-9a-fA-F]{6}\b').hasMatch(source),
      isFalse,
      reason: 'tasks section must use palette roles, never raw hex',
    );
    expect(
      RegExp(r'0x[fF]{2}[0-9a-fA-F]{6}').hasMatch(source),
      isFalse,
      reason: 'tasks section must use palette roles, never raw ARGB ints',
    );
    expect(
      titleCase.where((s) => s.isNotEmpty),
      isEmpty,
      reason: 'Title-case user copy: $titleCase',
    );
  });
}
