import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/gui_shell.dart'
    show guiDrawerTabProvider;
import 'package:meept_ui/features/home/widgets/context_drawer.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';

import '../../support/hermetic_sdk_client.dart';

/// Wave B (2026-12-26): the context drawer is the 5-tab consolidation
/// surface — session | plans | trace | tasks | changes. Pins the tab set,
/// the per-tab body key contract, the session/tasks empty states and the
/// trace tab's C-3 race behaviour at the tab level.
class _StubClient extends HermeticSdkClient {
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

/// Plan notifier seeded with a raw SDK error essay (R4-08).
class _ErrorPlans extends PlanNotifier {
  _ErrorPlans() : super(sdkClient: HermeticSdkClient()) {
    state = const PlanState(
      error:
          'SdkApiException: plans read failed (HTTP 500)\n'
          'second line that must not reach the pane',
    );
  }
}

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
  testWidgets('the drawer renders every tab in the consolidation order', (
    tester,
  ) async {
    await pumpDrawer(tester, tab: ContextTab.session, overrides: const []);

    expect(find.byKey(kContextDrawerKey), findsOneWidget);
    expect(find.text('session'), findsOneWidget);
    expect(find.text('plans'), findsOneWidget);
    expect(find.text('branches'), findsOneWidget);
    expect(find.text('trace'), findsOneWidget);
    expect(find.text('changes'), findsOneWidget);
    // The retired tabs are gone: tools (wave B) and tasks (302 rail section).
    expect(find.text('tools'), findsNothing);
    expect(find.byKey(const ValueKey('drawer-tab-tasks')), findsNothing);
    // Body key contract: the switch keyed the session body.
    expect(find.byKey(contextTabBodyKey(ContextTab.session)), findsOneWidget);
  });

  testWidgets('session tab with no active session renders the empty state', (
    tester,
  ) async {
    await pumpDrawer(tester, tab: ContextTab.session, overrides: const []);
    expect(find.text('no active session'), findsOneWidget);
  });

  testWidgets('plans tab error renders one bounded line without SDK noise '
      '(R4-08)', (tester) async {
    await pumpDrawer(
      tester,
      tab: ContextTab.plans,
      overrides: [
        sdkClientProvider.overrideWith((ref) => _StubClient()),
        planProvider.overrideWith((ref) => _ErrorPlans()),
        activeSessionProvider.overrideWith((ref) => null),
      ],
    );
    final error = find.byKey(const ValueKey('drawer-plan-error'));
    expect(error, findsOneWidget);
    final text = tester.widget<Text>(error).data!;
    expect(text, 'plans unavailable: plans read failed');
    expect(text.contains('SdkApiException'), isFalse);
    expect(text.contains('HTTP'), isFalse);
    expect(text.contains('\n'), isFalse);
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

/// Pumps one drawer tab inside a full MaterialApp (the trace case needs the
/// drawer chrome, not a bare body).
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
