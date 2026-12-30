import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:meept_ui/features/agents/agents_list_tab.dart';
import 'package:meept_ui/features/agents/agents_surface.dart';
import 'package:meept_ui/features/agents/agents_tab.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/session_notifier.dart';
import 'package:meept_ui/services/voice_service.dart';

import '../../mocks/mock_websocket_service.dart';
import '../../support/hermetic_sdk_client.dart';

class _FakeSdkClient extends HermeticSdkClient {
  _FakeSdkClient({required this.roster, this.goals = const {}});

  List<Map<String, dynamic>> roster;
  Map<String, List<Map<String, dynamic>>> goals;
  final List<Map<String, dynamic>> createdBodies = [];
  Object? createError;
  int rosterFetches = 0;

  @override
  Future<Map<String, dynamic>> getAgentsRoster() async {
    rosterFetches++;
    return <String, dynamic>{'agents': roster};
  }

  @override
  Future<List<Map<String, dynamic>>> listAgents() async => roster;

  @override
  Future<List<Map<String, dynamic>>> listEmployeeGoals(
    String employeeId,
  ) async {
    return goals[employeeId] ?? const [];
  }

  @override
  Future<Map<String, dynamic>> getExecutionRuns({
    String? agentId,
    int? limit,
    String? since,
  }) async => <String, dynamic>{'runs': const [], 'total': 0};

  @override
  Future<Map<String, dynamic>> getExecutionHistogram(String agentId) async =>
      <String, dynamic>{'cells': const []};

  @override
  Future<Map<String, dynamic>> createEmployee(Map<String, dynamic> body) async {
    createdBodies.add(body);
    final error = createError;
    if (error != null) throw error;
    return <String, dynamic>{'id': body['id'], 'status': 'hired'};
  }
}

class _FakeVoiceService implements VoiceServiceContract {
  _FakeVoiceService({List<VoiceSessionRow>? rows}) : rows = rows ?? const [];

  List<VoiceSessionRow> rows;
  final List<String> endedCalls = [];

  @override
  Future<List<VoiceSessionRow>> status() async => rows;

  @override
  Future<bool> end(String callId) async {
    endedCalls.add(callId);
    rows = rows.where((r) => r.callId != callId).toList(growable: false);
    return true;
  }

  @override
  Future<VoiceLocalOpenResult> open(String employeeId, String label) =>
      throw UnimplementedError();

  @override
  Future<VoiceLocalEventsResult> events(
    String callId, {
    int? cursor,
    int? limit,
  }) => throw UnimplementedError();

  @override
  Future<String> mainConfigRaw() async => '';
}

Map<String, dynamic> _rosterRow({
  required String id,
  required String name,
  required String type,
  String status = 'idle',
  int activeCount = 0,
  int dailyCostCents = 0,
  String role = '',
  String description = '',
  List<Map<String, dynamic>> voiceLegs = const [],
}) {
  return <String, dynamic>{
    'id': id,
    'name': name,
    'type': type,
    'status': status,
    'active_count': activeCount,
    'daily_cost_cents': dailyCostCents,
    'role': role,
    'description': description,
    if (voiceLegs.isNotEmpty) 'voice_legs': voiceLegs,
  };
}

final _roster = <Map<String, dynamic>>[
  _rosterRow(
    id: 'eve',
    name: 'Eve',
    type: 'employee',
    status: 'running',
    activeCount: 1,
    dailyCostCents: 42,
    role: 'Secretary',
    description: 'keeps the owner day on track',
    voiceLegs: const [
      {'leg': 'local', 'tts_voice': 'qwen3'},
    ],
  ),
  _rosterRow(
    id: 'rex',
    name: 'Rex',
    type: 'employee',
    status: 'idle',
    dailyCostCents: 10,
    role: 'Researcher',
    description: 'reads the web',
  ),
  _rosterRow(
    id: 'scout',
    name: 'Scout',
    type: 'agent',
    status: 'running',
    activeCount: 1,
    dailyCostCents: 3,
  ),
];

List<Session> _sessions() {
  final now = DateTime.now();
  return [
    Session(
      id: 's-voice',
      title: 'inbound call · +1 605 555 0100',
      createdAt: now.subtract(const Duration(minutes: 10)),
      lastActivity: now.subtract(const Duration(minutes: 5)),
      origin: 'voice',
      employeeId: 'eve',
      messageCount: 4,
    ),
    Session(
      id: 's-voice-rex',
      title: 'outbound call · +1 605 555 0123',
      createdAt: now.subtract(const Duration(minutes: 40)),
      lastActivity: now.subtract(const Duration(minutes: 35)),
      origin: 'voice',
      employeeId: 'rex',
      messageCount: 6,
    ),
    Session(
      id: 's-chat',
      title: 'standing chat',
      createdAt: now.subtract(const Duration(minutes: 30)),
      lastActivity: now.subtract(const Duration(minutes: 25)),
      origin: 'employee',
      employeeId: 'eve',
      messageCount: 2,
    ),
    Session(
      id: 's-agent',
      title: 'delegate repo map',
      createdAt: now.subtract(const Duration(hours: 1)),
      lastActivity: now.subtract(const Duration(minutes: 40)),
      origin: 'agent',
      agents: const ['scout'],
      messageCount: 3,
    ),
  ];
}

Map<String, List<Map<String, dynamic>>> _goals() => {
  'eve': [
    {
      'id': 'goal-1',
      'title': 'keep the owner day on track',
      'health': 'healthy',
      'active_plan_id': 'plan-1',
      'gate': {'command': 'make test'},
    },
  ],
};

class _Harness {
  _Harness({
    required this.client,
    required this.voice,
    required this.container,
  });

  final _FakeSdkClient client;
  final _FakeVoiceService voice;
  final ProviderContainer container;
}

Future<_Harness> _pumpSurface(
  WidgetTester tester, {
  _FakeSdkClient? client,
  _FakeVoiceService? voice,
  List<Session>? sessions,
}) async {
  tester.view.physicalSize = const Size(1400, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final fakeClient = client ?? _FakeSdkClient(roster: _roster, goals: _goals());
  final fakeVoice = voice ?? _FakeVoiceService();
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWithValue(fakeClient),
      voiceServiceProvider.overrideWithValue(fakeVoice),
      websocketProvider.overrideWithValue(MockWebSocketService()),
      sessionProvider.overrideWith(
        (ref) => SessionNotifier(
          sdkClient: fakeClient,
          websocket: MockWebSocketService(),
        ),
      ),
    ],
  );
  addTearDown(container.dispose);
  container
      .read(sessionProvider.notifier)
      .updateSessions(sessions ?? _sessions());

  final router = GoRouter(
    initialLocation: '/agents',
    routes: [
      GoRoute(
        path: '/agents',
        builder: (context, state) => const Scaffold(body: AgentsSurface()),
      ),
      GoRoute(
        path: '/',
        builder: (context, state) => const Scaffold(body: Text('chat home')),
      ),
    ],
  );

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp.router(routerConfig: router),
    ),
  );
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 50));
  return _Harness(client: fakeClient, voice: fakeVoice, container: container);
}

Future<void> _settle(WidgetTester tester) async {
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 50));
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  testWidgets('list is the default tab; activity mounts the agents grid', (
    tester,
  ) async {
    await _pumpSurface(tester);

    expect(find.byKey(const ValueKey('agents-top-tab-list')), findsOneWidget);
    expect(
      find.byKey(const ValueKey('agents-top-tab-activity')),
      findsOneWidget,
    );
    expect(find.byKey(const ValueKey('agent-roster-row-eve')), findsOneWidget);
    expect(find.byKey(const ValueKey('agents-new-employee')), findsOneWidget);
    expect(find.text('employees 2 · agents 1 · bots 0'), findsOneWidget);
    // Honest project context label: agents are daemon-wide (no fake filter).
    expect(
      find.byKey(const ValueKey('agents-project-context')),
      findsOneWidget,
    );
    expect(find.textContaining('daemon-wide'), findsOneWidget);
    expect(find.byType(AgentsTab), findsNothing);

    await tester.tap(find.byKey(const ValueKey('agents-top-tab-activity')));
    await _settle(tester);
    expect(find.byType(AgentsTab), findsOneWidget);
    expect(find.byKey(const ValueKey('agent-tile-eve')), findsOneWidget);
  });

  testWidgets('global scope labels the agents context all projects', (
    tester,
  ) async {
    final h = await _pumpSurface(tester);
    expect(
      tester
          .widget<Text>(find.byKey(const ValueKey('agents-project-context')))
          .data,
      contains('daemon-wide'),
    );

    h.container.read(projectScopeProvider.notifier).state = ProjectScope.global;
    await _settle(tester);
    expect(
      tester
          .widget<Text>(find.byKey(const ValueKey('agents-project-context')))
          .data,
      'context: global · all projects',
    );

    h.container.read(projectScopeProvider.notifier).state =
        ProjectScope.project;
    await _settle(tester);
    expect(
      tester
          .widget<Text>(find.byKey(const ValueKey('agents-project-context')))
          .data,
      isNot('context: global · all projects'),
    );
  });

  testWidgets('roster rows select an agent and the dashboard follows', (
    tester,
  ) async {
    final h = await _pumpSurface(tester, voice: _FakeVoiceService());

    expect(find.text('Eve'.toLowerCase()), findsWidgets);
    expect(find.byKey(const ValueKey('agent-type-badge-eve')), findsOneWidget);

    await tester.tap(find.byKey(const ValueKey('agent-roster-row-rex')));
    await _settle(tester);
    expect(h.container.read(activeAgentProvider)?.id, 'rex');
    expect(find.text('reads the web'), findsOneWidget);

    await tester.tap(find.byKey(const ValueKey('agent-roster-row-scout')));
    await _settle(tester);
    expect(h.container.read(activeAgentProvider)?.id, 'scout');
  });

  testWidgets('overview shows now/today/next cards and recent sessions', (
    tester,
  ) async {
    await _pumpSurface(tester);

    expect(find.byKey(const ValueKey('agent-overview-now')), findsOneWidget);
    expect(find.byKey(const ValueKey('agent-overview-today')), findsOneWidget);
    expect(find.byKey(const ValueKey('agent-overview-next')), findsOneWidget);
    expect(
      find.byKey(const ValueKey('agent-recent-row-s-chat')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('agent-recent-row-s-voice')),
      findsOneWidget,
    );
  });

  testWidgets(
    'calls tab live card shows live badge and hang up ends the call',
    (tester) async {
      final voice = _FakeVoiceService(
        rows: [
          VoiceSessionRow(
            callId: 'call-1',
            employeeId: 'eve',
            target: 'local:eve',
            targetDisplay: 'local:eve',
            sinceRfc3339: DateTime.now().toIso8601String(),
            leg: 'local',
          ),
        ],
      );
      final h = await _pumpSurface(tester, voice: voice);

      await tester.tap(find.byKey(const ValueKey('agent-dash-tab-calls')));
      await _settle(tester);

      expect(
        find.byKey(const ValueKey('agent-call-card-live-call-1')),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('agent-live-badge')), findsOneWidget);
      expect(find.text('live'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('agent-call-hangup-call-1')));
      await _settle(tester);
      expect(h.voice.endedCalls, ['call-1']);
      expect(
        find.byKey(const ValueKey('agent-call-card-live-call-1')),
        findsNothing,
      );
      expect(find.byKey(const ValueKey('agent-live-badge')), findsNothing);
      // The paired voice session remains as an ended card with open call.
      expect(
        find.byKey(const ValueKey('agent-call-card-session-s-voice')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('agent-call-open-s-voice')),
        findsOneWidget,
      );
    },
  );

  testWidgets('calls tab live cards are never paired to a voice session', (
    tester,
  ) async {
    final voice = _FakeVoiceService(
      rows: [
        VoiceSessionRow(
          callId: 'call-1',
          employeeId: 'eve',
          target: 'local:eve',
          sinceRfc3339: DateTime.now().toIso8601String(),
          leg: 'local',
        ),
        VoiceSessionRow(
          callId: 'call-2',
          employeeId: 'eve',
          target: 'local:eve',
          sinceRfc3339: DateTime.now().toIso8601String(),
          leg: 'local',
        ),
      ],
    );
    final h = await _pumpSurface(tester, voice: voice);

    await tester.tap(find.byKey(const ValueKey('agent-dash-tab-calls')));
    await _settle(tester);

    expect(
      find.byKey(const ValueKey('agent-call-card-live-call-1')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('agent-call-card-live-call-2')),
      findsOneWidget,
    );
    // FQ-14: the live status row carries no session id, so no live card
    // offers a positional "open call" guess.
    expect(find.byKey(const ValueKey('agent-call-open-call-1')), findsNothing);
    expect(find.byKey(const ValueKey('agent-call-open-call-2')), findsNothing);

    // The ended voice session keeps its own open action.
    expect(
      find.byKey(const ValueKey('agent-call-card-session-s-voice')),
      findsOneWidget,
    );
    await tester.tap(find.byKey(const ValueKey('agent-call-open-s-voice')));
    await _settle(tester);
    expect(h.container.read(activeSessionProvider)?.id, 's-voice');
    expect(find.text('chat home'), findsOneWidget);
  });

  testWidgets('ended call cards offer open call', (tester) async {
    final h = await _pumpSurface(tester);

    await tester.tap(find.byKey(const ValueKey('agent-dash-tab-calls')));
    await _settle(tester);
    expect(
      find.byKey(const ValueKey('agent-call-card-session-s-voice')),
      findsOneWidget,
    );
    await tester.tap(find.byKey(const ValueKey('agent-call-open-s-voice')));
    await _settle(tester);
    expect(h.container.read(activeSessionProvider)?.id, 's-voice');
    expect(find.text('chat home'), findsOneWidget);
  });

  testWidgets('sessions tab filters out voice origin and opens the session', (
    tester,
  ) async {
    final h = await _pumpSurface(tester);

    await tester.tap(find.byKey(const ValueKey('agent-dash-tab-sessions')));
    await _settle(tester);
    expect(
      find.byKey(const ValueKey('agent-session-row-s-chat')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('agent-session-row-s-voice')),
      findsNothing,
    );

    // Scout's agent-authored session is reachable through the agents list.
    await tester.tap(find.byKey(const ValueKey('agent-roster-row-scout')));
    await _settle(tester);
    expect(
      find.byKey(const ValueKey('agent-session-row-s-agent')),
      findsOneWidget,
    );

    await tester.tap(find.byKey(const ValueKey('agent-roster-row-eve')));
    await _settle(tester);
    await tester.tap(find.byKey(const ValueKey('agent-session-row-s-chat')));
    await _settle(tester);
    expect(h.container.read(activeSessionProvider)?.id, 's-chat');
    expect(find.text('chat home'), findsOneWidget);
  });

  testWidgets('goals tab loads employee goals and shows the empty state', (
    tester,
  ) async {
    await _pumpSurface(tester);

    await tester.tap(find.byKey(const ValueKey('agent-dash-tab-goals')));
    await _settle(tester);
    expect(
      find.byKey(const ValueKey('agent-goal-card-goal-1')),
      findsOneWidget,
    );
    expect(find.text('gate: make test'), findsOneWidget);

    await tester.tap(find.byKey(const ValueKey('agent-roster-row-rex')));
    await _settle(tester);
    expect(find.text('no goals'), findsOneWidget);
  });

  testWidgets('new employee modal submits the hire body and reloads roster', (
    tester,
  ) async {
    final h = await _pumpSurface(tester);
    final before = h.client.rosterFetches;

    await tester.tap(find.byKey(const ValueKey('agents-new-employee')));
    await _settle(tester);
    expect(find.byKey(const ValueKey('new-employee-modal')), findsOneWidget);

    await tester.enterText(
      find.byKey(const ValueKey('new-employee-id')),
      'nova',
    );
    await tester.enterText(
      find.byKey(const ValueKey('new-employee-name')),
      'Nova',
    );
    await tester.enterText(
      find.byKey(const ValueKey('new-employee-description')),
      'keeps the inbox clean',
    );
    await tester.enterText(
      find.byKey(const ValueKey('new-employee-role')),
      'mail triage',
    );
    await tester.enterText(
      find.byKey(const ValueKey('new-employee-prompt')),
      'be terse',
    );
    await tester.enterText(
      find.byKey(const ValueKey('new-employee-model')),
      'claude-sonnet',
    );
    await tester.enterText(
      find.byKey(const ValueKey('new-employee-tools')),
      'memory_search, project_info',
    );
    await tester.tap(find.byKey(const ValueKey('new-employee-submit')));
    await _settle(tester);
    await tester.pump(const Duration(milliseconds: 400));

    expect(h.client.createdBodies, hasLength(1));
    final body = h.client.createdBodies.single;
    expect(body['id'], 'nova');
    expect(body['name'], 'Nova');
    expect(body['description'], 'keeps the inbox clean');
    expect(body['prompt'], 'be terse');
    expect(body['model'], 'claude-sonnet');
    expect(body['enabled'], isTrue);
    expect(body['tools'], ['memory_search', 'project_info']);
    final constitution = body['constitution'] as Map<String, dynamic>;
    expect(constitution['purpose'], 'keeps the inbox clean');
    expect(constitution['role'], 'mail triage');
    expect(constitution['charter'], 'be terse');
    expect(constitution['autonomy_tier'], 'tier_1_reactive');
    expect(constitution['escalates_to'], ['user']);
    final constraints = constitution['constraints'] as Map<String, dynamic>;
    expect(constraints['tools_allowed'], ['memory_search', 'project_info']);
    expect(constraints['tools_forbidden'], isEmpty);
    final amendment = constitution['amendment_policy'] as Map<String, dynamic>;
    expect(amendment['frozen_fields'], isEmpty);

    expect(find.byKey(const ValueKey('new-employee-modal')), findsNothing);
    expect(h.client.rosterFetches, greaterThan(before));
  });

  testWidgets('new employee modal shows server errors inline and stays open', (
    tester,
  ) async {
    final client = _FakeSdkClient(roster: _roster, goals: _goals())
      ..createError = SdkApiException(
        message: 'employee id already exists',
        statusCode: 409,
      );
    await _pumpSurface(tester, client: client);

    await tester.tap(find.byKey(const ValueKey('agents-new-employee')));
    await _settle(tester);
    await tester.enterText(
      find.byKey(const ValueKey('new-employee-id')),
      'eve',
    );
    await tester.enterText(
      find.byKey(const ValueKey('new-employee-name')),
      'Eve',
    );
    await tester.tap(find.byKey(const ValueKey('new-employee-submit')));
    await _settle(tester);

    expect(find.byKey(const ValueKey('new-employee-error')), findsOneWidget);
    expect(find.text('employee id already exists'), findsOneWidget);
    expect(find.byKey(const ValueKey('new-employee-modal')), findsOneWidget);
  });
}
