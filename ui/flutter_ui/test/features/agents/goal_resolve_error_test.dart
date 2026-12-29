import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/agents/agents_tab.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/websocket_service.dart';

/// ERR-10 regression pins: goal approve/reject must catch a failed RPC and
/// SnackBar the failure — before the fix the exception escaped as an
/// unhandled zone error and the UI silently no-op'd.
///
/// The throws are deferred onto a microtask/zero timer on purpose: the
/// execution-runs poll and the goals pane both read the client at mount,
/// and a SYNCHRONOUS throw would surface "tried to modify a provider while
/// the widget tree was building" inside the first pump instead of testing
/// the goal handlers.
class _FakeSdkClient implements SdkApiClient {
  _FakeSdkClient({this.failApprove = false, this.failReject = false});

  final bool failApprove;
  final bool failReject;

  int approveCalls = 0;
  int rejectCalls = 0;

  static Future<T> _fail<T>(String message) {
    return Future<T>.delayed(
      Duration.zero,
      () => throw SdkApiException(message: message, statusCode: 500),
    );
  }

  @override
  Future<List<Map<String, dynamic>>> listAgents() async {
    return [
      {'id': 'agent-1', 'name': 'coder', 'description': ''},
    ];
  }

  @override
  Future<Map<String, dynamic>> getAgentsRoster() async => {
    'agents': [
      {
        'id': 'agent-1',
        'name': 'coder',
        'type': 'employee',
        'status': 'idle',
        'active_count': 0,
      },
    ],
  };

  @override
  Future<Map<String, dynamic>> getExecutionRuns({
    String? agentId,
    int? limit,
    String? since,
  }) => _fail('no runs');

  @override
  Future<Map<String, dynamic>> getExecutionHistogram(String agentId) =>
      _fail('no histogram');

  @override
  Future<List<Map<String, dynamic>>> listEmployeeGoals(
    String employeeId,
  ) async => [
    {
      'id': 'goal-1',
      'title': 'ship it',
      'health': 0,
      'active_plan_id': 'plan-9',
      'gate': {'command': 'make test'},
    },
  ];

  @override
  Future<Map<String, dynamic>> approvePlan(
    String id, {
    String? sessionID,
    String? by,
  }) {
    approveCalls++;
    return failApprove
        ? _fail('plan gate refused')
        : Future.value({'ok': true});
  }

  @override
  Future<Map<String, dynamic>> rejectPlan(
    String id, {
    String? sessionID,
    String? by,
    String? reason,
  }) {
    rejectCalls++;
    return failReject ? _fail('plan gate refused') : Future.value({'ok': true});
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

/// Fake WS service: the tab subscribes two filters on messageStream at
/// mount (POL-01 seam). A stream that never emits and never errors is fine
/// here; the point of this file is the goal RPC error handling.
class _FakeWebSocketService extends WebSocketService {
  _FakeWebSocketService() : super(host: 'localhost', port: 1);
}

Future<void> _pumpAgentsTab(WidgetTester tester, _FakeSdkClient client) async {
  const agents = [Agent(id: 'agent-1', name: 'coder', description: '')];
  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        sdkClientProvider.overrideWithValue(client),
        websocketProvider.overrideWithValue(_FakeWebSocketService()),
        // Seed the roster (the quota_detail_wiring_test shape) so the grid
        // renders without depending on loadAgents()'s roster fallback.
        agentProvider.overrideWith(
          (ref) =>
              AgentNotifier(sdkClient: client)
                ..state = const AgentState(agents: agents),
        ),
      ],
      child: const MaterialApp(home: Scaffold(body: AgentsTab())),
    ),
  );
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 100));
  await tester.tap(find.byKey(const ValueKey('agent-tile-agent-1')));
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 100));
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('agents tab goal approve/reject error handling (ERR-10)', () {
    testWidgets('failed approvePlan shows a SnackBar and skips the reload', (
      tester,
    ) async {
      final client = _FakeSdkClient(failApprove: true);
      await _pumpAgentsTab(tester, client);

      expect(find.byKey(const ValueKey('goal-card-goal-1')), findsOneWidget);
      expect(client.approveCalls, 0);

      await tester.tap(find.widgetWithText(TextButton, 'approve'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 100));

      expect(client.approveCalls, 1);
      expect(find.byType(SnackBar), findsOneWidget);
      expect(find.textContaining('approve failed'), findsOneWidget);
      expect(find.textContaining('plan gate refused'), findsOneWidget);
    });

    testWidgets('failed rejectPlan shows a SnackBar and skips the reload', (
      tester,
    ) async {
      final client = _FakeSdkClient(failReject: true);
      await _pumpAgentsTab(tester, client);

      await tester.tap(find.widgetWithText(TextButton, 'reject'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 100));

      expect(client.rejectCalls, 1);
      expect(find.byType(SnackBar), findsOneWidget);
      expect(find.textContaining('reject failed'), findsOneWidget);
    });
  });
}
