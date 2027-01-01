// FQ-6 regression pins: lineage click-through must activate the REAL session
// (preserving conversation_id / origin / project / metadata) and seed the
// session list, instead of fabricating a metadata-less Session from the
// lineage SessionRef payload.
import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/widgets/session_detail_dialog.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/session_notifier.dart' show SessionNotifier;

import '../../mocks/mock_websocket_service.dart';
import '../../support/hermetic_sdk_client.dart';

class _LineageClickStubClient extends HermeticSdkClient {
  _LineageClickStubClient() : super(host: 'localhost', port: 8082);

  final List<String> getSessionCalls = [];
  Map<String, dynamic>? fetchedSession;
  Object? getSessionError;

  @override
  Future<Map<String, dynamic>> getSessionLineage(String id) async => {
    'ancestors': [
      {
        'id': 's-parent01',
        'name': 'root',
        'description': 'root desc',
        'origin': 'cli',
        'parent_kind': '',
        'created_at': '2026-12-20T00:00:00Z',
        'last_activity': '2026-12-20T00:00:00Z',
      },
    ],
    'children': [
      {
        'id': 's-kid01',
        'name': 'kid one',
        'description': 'kid one',
        'origin': 'agent',
        'parent_kind': 'delegate',
        'created_at': '2026-12-20T00:00:01Z',
        'last_activity': '2026-12-20T00:00:02Z',
      },
    ],
  };

  @override
  Future<Map<String, dynamic>> getSession(String id) async {
    getSessionCalls.add(id);
    final error = getSessionError;
    if (error != null) throw error;
    return fetchedSession ??
        {
          'id': id,
          'name': 'kid one',
          'description': 'kid one',
          'created_at': '2026-12-20T00:00:01Z',
          'last_activity': '2026-12-20T00:00:02Z',
        };
  }

  @override
  Future<Map<String, dynamic>> getUsageSession(String sessionId) async => {
    'totals': {
      'calls': 0,
      'input_tokens': 0,
      'output_tokens': 0,
      'cached_tokens': 0,
      'reasoning_tokens': 0,
      'cost_usd': 0.0,
    },
  };

  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async => const [];

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => const [];

  @override
  Future<List<Map<String, dynamic>>> listPlans({
    String? projectId,
    int limit = 50,
  }) async => const [];

  @override
  Future<Map<String, dynamic>> getDispatchTrace(String sessionId) async => {
    'entries': <Map<String, dynamic>>[],
    'count': 0,
  };
}

Session _lineageSession() => Session(
  id: 's-child01',
  title: 'child session',
  description: 'child session',
  conversationId: 'conv-child01',
  createdAt: DateTime.utc(2026, 12, 20),
  lastActivity: DateTime.utc(2026, 12, 25),
  parentSessionId: 's-parent01',
  parentKind: 'fork',
  parentMessageId: 11,
);

Session _seededKid() => Session(
  id: 's-kid01',
  title: 'Kid Seeded',
  description: 'Kid Seeded',
  conversationId: 'conv-kid01',
  createdAt: DateTime.utc(2026, 12, 20, 0, 0, 1),
  lastActivity: DateTime.utc(2026, 12, 20, 0, 0, 2),
  origin: 'agent',
  employeeId: 'emp-1',
  projectId: 'proj-kid',
  projectPath: '/repo/Kid',
  messageCount: 3,
);

Future<ProviderContainer> _pumpDialogWithSessions(
  WidgetTester tester, {
  required _LineageClickStubClient client,
  required List<Session> sessions,
}) async {
  tester.view.physicalSize = const Size(800, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWithValue(client),
      sessionProvider.overrideWith(
        (ref) => SessionNotifier(
          sdkClient: client,
          websocket: MockWebSocketService(),
        ),
      ),
    ],
  );
  addTearDown(container.dispose);
  container.read(sessionProvider.notifier).updateSessions(sessions);

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: const MaterialApp(
        home: Scaffold(
          body: Center(
            child: SizedBox(
              width: 460,
              child: Text('host', key: ValueKey('lineage-host')),
            ),
          ),
        ),
      ),
    ),
  );

  unawaited(
    showSessionDetailDialog(
      tester.element(find.byKey(const ValueKey('lineage-host'))),
      _lineageSession(),
    ),
  );
  await tester.pumpAndSettle();
  await tester.pumpAndSettle();
  return container;
}

Future<void> _tapChildRef(WidgetTester tester) async {
  final child = find.byKey(
    const ValueKey('session-detail-lineage-child-s-kid01'),
  );
  expect(child, findsOneWidget);
  await tester.ensureVisible(child);
  await tester.pumpAndSettle();
  await tester.tap(child);
  await tester.pumpAndSettle();
  await tester.pumpAndSettle();
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  testWidgets('lineage ref click-through activates the seeded real session '
      'and preserves conversationId/origin/metadata', (tester) async {
    final client = _LineageClickStubClient();
    final kid = _seededKid();
    final container = await _pumpDialogWithSessions(
      tester,
      client: client,
      sessions: [_lineageSession(), kid],
    );

    await _tapChildRef(tester);

    final active = container.read(activeSessionProvider);
    expect(active, isNotNull);
    expect(active!.id, 's-kid01');
    expect(active.conversationId, 'conv-kid01');
    expect(active.origin, 'agent');
    expect(active.employeeId, 'emp-1');
    expect(active.projectId, 'proj-kid');
    expect(active.projectPath, '/repo/Kid');
    expect(active.messageCount, 3);
    expect(
      container.read(sessionProvider).sessions.any((s) => s.id == 's-kid01'),
      isTrue,
      reason: 'the resolved session row stays in the list',
    );
    expect(
      client.getSessionCalls,
      isEmpty,
      reason: 'a seeded session is resolved without a fetch',
    );
    expect(find.byKey(const ValueKey('session-detail-dialog')), findsNothing);
  });

  testWidgets('lineage ref click-through fetches + seeds the real session '
      'when it is not in the list', (tester) async {
    final client = _LineageClickStubClient()
      ..fetchedSession = {
        'id': 's-kid01',
        'name': 'Kid One',
        'description': 'Kid One',
        'conversation_id': 'conv-kid01',
        'origin': 'agent',
        'employee_id': 'emp-1',
        'project_id': 'proj-kid',
        'project_path': '/repo/Kid',
        'message_count': 3,
        'created_at': '2026-12-20T00:00:01Z',
        'last_activity': '2026-12-20T00:00:02Z',
      };
    final container = await _pumpDialogWithSessions(
      tester,
      client: client,
      sessions: [_lineageSession()],
    );

    await _tapChildRef(tester);

    expect(client.getSessionCalls, ['s-kid01']);
    final active = container.read(activeSessionProvider);
    expect(active, isNotNull);
    expect(active!.id, 's-kid01');
    expect(active.conversationId, 'conv-kid01');
    expect(active.origin, 'agent');
    expect(active.projectId, 'proj-kid');
    expect(active.projectPath, '/repo/Kid');
    expect(active.messageCount, 3);

    final sessions = container.read(sessionProvider).sessions;
    final seeded = sessions.where((s) => s.id == 's-kid01').toList();
    expect(
      seeded,
      hasLength(1),
      reason: 'click-through seeds the resolved session into sessionProvider',
    );
    expect(seeded.first.conversationId, 'conv-kid01');
  });

  testWidgets('lineage ref click-through falls back to the ref payload when '
      'the fetch fails', (tester) async {
    final client = _LineageClickStubClient()
      ..getSessionError = SdkApiException(
        message: 'not found',
        statusCode: 404,
      );
    final container = await _pumpDialogWithSessions(
      tester,
      client: client,
      sessions: [_lineageSession()],
    );

    await _tapChildRef(tester);

    expect(client.getSessionCalls, ['s-kid01']);
    final active = container.read(activeSessionProvider);
    expect(active, isNotNull);
    expect(active!.id, 's-kid01');
    expect(active.origin, 'agent');
    expect(active.parentKind, 'delegate');
    expect(find.byKey(const ValueKey('session-detail-dialog')), findsNothing);
  });
}
