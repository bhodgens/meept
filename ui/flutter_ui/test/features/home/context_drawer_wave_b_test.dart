import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/gui_shell.dart'
    show guiDrawerTabProvider;
import 'package:meept_ui/features/home/widgets/context_drawer.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';

/// Wave B (2026-12-26): the context drawer is the 5-tab consolidation
/// surface — session | plans | trace | tasks | changes. Pins the tab set,
/// the per-tab body key contract, the session/tasks empty states and the
/// trace tab's C-3 race behaviour at the tab level.
class _StubClient extends SdkApiClient {
  _StubClient() : super(host: 'localhost', port: 8081);

  @override
  Future<Map<String, dynamic>> getDispatchTrace(String sessionId) async {
    // The trace fetch rides the 1s activation timer; this stub answers
    // slowly on the real event loop so the pending-timer teardown is
    // exercised (POL-05: no mount-time HTTP, dispose cancels cleanly).
    await Future<void>.delayed(const Duration(milliseconds: 400));
    return {
      'entries': [
        {
          'input_summary': 'run the suite',
          'intent_type': 'command',
          'classifier_method': 'regex',
          'confidence': '0.9',
          'handler_case': 'H1',
          'task_id': 't1',
          'turn_id': 'u1',
        },
      ],
      'count': 1,
    };
  }
}

Session _session(String id) =>
    Session(id: id, title: 'wave b probe', createdAt: DateTime(2026, 12, 20));

Future<void> pumpDrawer(
  WidgetTester tester, {
  required ContextTab tab,
  required List<Override> overrides,
}) async {
  await tester.pumpWidget(
    ProviderScope(
      overrides: overrides,
      child: MaterialApp(
        home: Scaffold(
          body: SizedBox(
            width: 340,
            child: ContextDrawer(tab: tab, onTab: (_) {}, onClose: () {}),
          ),
        ),
      ),
    ),
  );
  await tester.pump();
}

void main() {
  testWidgets('the drawer renders all five tabs in the consolidation order', (
    tester,
  ) async {
    await pumpDrawer(tester, tab: ContextTab.session, overrides: const []);

    expect(find.byKey(kContextDrawerKey), findsOneWidget);
    expect(find.text('session'), findsOneWidget);
    expect(find.text('plans'), findsOneWidget);
    expect(find.text('trace'), findsOneWidget);
    expect(find.text('tasks'), findsOneWidget);
    expect(find.text('changes'), findsOneWidget);
    // The retired tools tab is gone.
    expect(find.text('tools'), findsNothing);
    // Body key contract: the switch keyed the session body.
    expect(find.byKey(contextTabBodyKey(ContextTab.session)), findsOneWidget);
  });

  testWidgets('session tab with no active session renders the empty state', (
    tester,
  ) async {
    await pumpDrawer(tester, tab: ContextTab.session, overrides: const []);
    expect(find.text('no active session'), findsOneWidget);
  });

  testWidgets('session tab shows the active session metadata', (tester) async {
    await pumpDrawer(
      tester,
      tab: ContextTab.session,
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-wave-b')),
      ],
    );
    expect(find.text('wave b probe'), findsOneWidget);
    expect(find.text('s-wave-b'), findsOneWidget);
    expect(find.text('origin'), findsOneWidget);
    expect(
      find.byKey(const ValueKey('drawer-session-overview')),
      findsOneWidget,
    );
  });

  testWidgets('tasks tab empty state when the active session has no tasks', (
    tester,
  ) async {
    await pumpDrawer(
      tester,
      tab: ContextTab.tasks,
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-wave-b')),
        sdkClientProvider.overrideWith((ref) => _StubClient()),
      ],
    );
    expect(find.byKey(const ValueKey('drawer-tasks-empty')), findsOneWidget);
  });

  testWidgets('tasks tab lists session-scoped tasks with status chips', (
    tester,
  ) async {
    final tasks = [
      Task(
        id: 't1',
        title: 'sweep evals',
        description: '',
        status: 'completed',
        sessionId: 's-wave-b',
        createdAt: DateTime(2026, 12, 20),
      ),
      Task(
        id: 't2',
        title: 'tune gate',
        description: '',
        status: 'executing',
        sessionId: 's-wave-b',
        createdAt: DateTime(2026, 12, 20),
      ),
      // Another session's task must NOT appear.
      Task(
        id: 't3',
        title: 'other session task',
        description: '',
        status: 'queued',
        sessionId: 's-other',
        createdAt: DateTime(2026, 12, 20),
      ),
    ];

    final client = _SeededClient()..seed(tasks);
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-wave-b')),
        sdkClientProvider.overrideWith((ref) => client),
      ],
    );
    addTearDown(container.dispose);
    // Trigger the one loadTasks fetch the tasks surface owns, then mount the
    // drawer as a pure consumer.
    await container.read(taskProvider.notifier).loadTasks();
    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: const _TaskHost(tab: ContextTab.tasks),
      ),
    );
    await tester.pump();

    expect(find.byKey(const ValueKey('drawer-tasks-body')), findsOneWidget);
    expect(find.text('sweep evals'), findsOneWidget);
    expect(find.text('tune gate'), findsOneWidget);
    expect(find.text('other session task'), findsNothing);
    // Status chips render the REAL state vocabulary verbatim (drawer tasks
    // tab chips), not aliases like 'done'/'run'. Each state appears twice:
    // once on the filter chip, once on the task row's status chip.
    expect(find.text('completed'), findsNWidgets(2));
    expect(find.text('executing'), findsNWidgets(2));
  });

  testWidgets('trace tab: empty state with no active session', (tester) async {
    await pumpDrawer(tester, tab: ContextTab.trace, overrides: const []);
    expect(find.byKey(const ValueKey('drawer-trace-empty')), findsOneWidget);
  });

  testWidgets('trace tab: POL-05 teardown — mount with a session, tear down '
      'before the 1s activation timer fires, no pending timer', (tester) async {
    final client = _StubClient();
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _session('s-wave-b')),
        sdkClientProvider.overrideWith((ref) => client),
      ],
    );
    addTearDown(container.dispose);

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: const _TaskHost(tab: ContextTab.trace),
      ),
    );
    await tester.pump();
    // Pre-fetch: the deferred (1s) fetch has not run, so the tab shows the
    // empty state — never a mount-time spinner or HTTP call.
    expect(find.byKey(const ValueKey('drawer-trace-empty')), findsOneWidget);

    // Tear down BEFORE the 1s timer fires. dispose() cancels the timer; the
    // fake-async env fails the test on any pending timer at test end.
    await tester.pumpWidget(const SizedBox());
    await tester.pumpAndSettle(const Duration(seconds: 3));
    expect(tester.takeException(), isNull);
  });

  test('the default drawer tab is session (wave B pick)', () {
    // The provider lives in gui_shell.dart (app scope — the F-07
    // persistence contract). Its seed IS the default tab.
    final container = ProviderContainer();
    addTearDown(container.dispose);
    expect(container.read(guiDrawerTabProvider), ContextTab.session);
  });
}

/// Stub client that answers listTasks from a mutable seed.
class _SeededClient extends SdkApiClient {
  _SeededClient() : super(host: 'localhost', port: 8081);

  List<Task> _tasks = const [];

  void seed(List<Task> tasks) => _tasks = tasks;

  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async => [for (final t in _tasks) t.toJson()];

  @override
  Future<Map<String, dynamic>> getDispatchTrace(String sessionId) async => {
    'entries': <Map<String, dynamic>>[],
    'count': 0,
  };
}

/// Host that pumps the drawer; its task seeding is done via the stubbed
/// client before pumping.
class _TaskHost extends ConsumerStatefulWidget {
  const _TaskHost({required this.tab});

  final ContextTab tab;

  @override
  ConsumerState<_TaskHost> createState() => _TaskHostState();
}

class _TaskHostState extends ConsumerState<_TaskHost> {
  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      home: Scaffold(
        body: SizedBox(
          width: 340,
          child: ContextDrawer(tab: widget.tab, onTab: (_) {}, onClose: () {}),
        ),
      ),
    );
  }
}
