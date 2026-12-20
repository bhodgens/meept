import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/agents/agents_tab.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/agent_provider.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';

/// Bughunt C-5 (GUI half) pins: the SupervisorStatusWidget must actually
/// render on the agents tab goals pane (the agent-detail surface) when
/// the event-sourced category is present — and stay absent when it is
/// not. Before the mount, the Dart mirror existed only in tests (zero
/// mount sites), so the GUI operator had no surface for the element the
/// TUI detail view renders.

/// Fake SdkApiClient (the quota_detail_wiring_test shape).
class _FakeSdkClient implements SdkApiClient {
  final List<Agent> agents;
  _FakeSdkClient({this.agents = const []});

  @override
  Future<List<Map<String, dynamic>>> listAgents() async {
    return agents
        .map(
          (a) => <String, dynamic>{
            'id': a.id,
            'name': a.name,
            'description': a.description,
          },
        )
        .toList();
  }

  @override
  Future<List<Map<String, dynamic>>> listEmployeeGoals(String employeeId) =>
      Future.value(const []);

  @override
  Future<Map<String, dynamic>> getAgentsRoster() async =>
      throw SdkApiException(message: 'not found', statusCode: 404);

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

Future<void> _pumpAgentsTab(
  WidgetTester tester,
  List<Agent> agents,
  Map<String, String> supervisorCategories,
) async {
  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        agentProvider.overrideWith(
          (ref) => AgentNotifier(sdkClient: _FakeSdkClient(agents: agents))
            ..state = AgentState(
              agents: agents,
              supervisorCategories: supervisorCategories,
            ),
        ),
      ],
      child: const MaterialApp(home: Scaffold(body: AgentsTab())),
    ),
  );
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 100));
  if (agents.isNotEmpty) {
    await tester.tap(find.byKey(ValueKey('agent-tile-${agents.first.id}')));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 100));
  }
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('agents tab supervisor status mount (bughunt C-5 GUI half)', () {
    testWidgets('event-sourced category renders the parity element', (
      tester,
    ) async {
      final agents = [const Agent(id: 'agent-1', name: 'coder')];
      await _pumpAgentsTab(tester, agents, {'agent-1': 'soft_decline'});

      // The byte-parity text the TUI renders (supervisorStatusLine) —
      // lowercase per the repo UI rule.
      expect(find.text('supervisor: soft_decline'), findsOneWidget);
    });

    testWidgets('no category renders no element (T1 gate)', (tester) async {
      final agents = [const Agent(id: 'agent-1', name: 'coder')];
      await _pumpAgentsTab(tester, agents, const {});

      expect(find.textContaining('supervisor:'), findsNothing);
    });

    testWidgets('category is scoped per agent', (tester) async {
      const agents = [
        Agent(id: 'agent-1', name: 'coder'),
        Agent(id: 'agent-2', name: 'dispatcher'),
      ];
      await _pumpAgentsTab(tester, agents, {'agent-2': 'policy_redirect'});

      // The goals pane shows agent-1 (first tile selected): no element.
      expect(find.textContaining('supervisor:'), findsNothing);
    });
  });
}
