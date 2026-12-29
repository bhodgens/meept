// Branch 05 gate tests (00T-lineage-tests.md): Flutter lineage surfaces
// (contract C-E4, F6d). RED until leaf 04-lineage-surfaces lands:
//   * Session parent fields (parentSessionId / parentKind / parentMessageId)
//   * TaskStepDetail.sessionId
//   * SdkApiClient.getSessionLineage + includeLineage on listTasks
//   * session detail dialog Lineage section (keys below)
//   * drawer tasks "include lineage" toggle (ValueKey 'drawer-tasks-include-lineage')
//
// Tests use a stubbed SdkApiClient subclass and provider overrides (mirrors
// session_column_wave_a_test.dart / drawer_tasks_tree_test.dart); no network.

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/widgets/context_drawer.dart';
import 'package:meept_ui/features/home/widgets/session_detail_dialog.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/models/task_step_detail.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';

class _LineageStubClient extends SdkApiClient {
  _LineageStubClient() : super(host: 'localhost', port: 8081);

  final List<Map<String, dynamic>> taskCalls = [];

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
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async {
    taskCalls.add({'session_id': sessionId, 'include_lineage': includeLineage});
    return [
      {
        'id': 't1',
        'name': 'task one',
        'description': '',
        'state': 'executing',
        'created_at': '2026-12-20T00:00:00Z',
        'linked_sessions': ['s-child01'],
      },
    ];
  }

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

void main() {
  test('session wire parent fields parse', () {
    final s = Session.fromJson({
      'id': 's-child01',
      'name': 'child session',
      'created_at': '2026-12-20T00:00:00Z',
      'parent_session_id': 's-parent01',
      'parent_kind': 'fork',
      'parent_message_id': 11,
    });
    expect(s.parentSessionId, 's-parent01');
    expect(s.parentKind, 'fork');
    expect(s.parentMessageId, 11);
  });

  test('task step wire parses session_id provenance', () {
    final step = TaskStepDetail.fromJson({
      'id': 'st1',
      'task_id': 't1',
      'description': 'seeded step',
      'state': 'completed',
      'sequence': 0,
      'session_id': 's-parent01',
      'conversation_id': 'conv-step01',
    });
    expect(step.sessionId, 's-parent01');
    expect(step.conversationId, 'conv-step01');
  });

  testWidgets('session detail dialog renders the lineage section', (
    tester,
  ) async {
    final client = _LineageStubClient();
    final container = ProviderContainer(
      overrides: [sdkClientProvider.overrideWithValue(client)],
    );
    addTearDown(container.dispose);

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: const MaterialApp(
          home: Scaffold(body: SizedBox(width: 420, child: Text('host'))),
        ),
      ),
    );

    unawaited(
      showSessionDetailDialog(
        tester.element(find.text('host')),
        _lineageSession(),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.byKey(const ValueKey('session-detail-dialog')), findsOneWidget);
    expect(
      find.byKey(const ValueKey('session-detail-lineage')),
      findsOneWidget,
      reason: 'session detail dialog must render a Lineage section',
    );
    expect(
      find.byKey(const ValueKey('session-detail-lineage-parent')),
      findsOneWidget,
      reason: 'lineage section must render the parent row',
    );
    expect(
      find.byKey(const ValueKey('session-detail-lineage-child-s-kid01')),
      findsOneWidget,
      reason: 'lineage section must list children (clickable row)',
    );
    expect(find.textContaining('s-parent01'), findsWidgets);
    expect(find.textContaining('kid one'), findsWidgets);
  });

  testWidgets('drawer tasks include-lineage toggle sends include_lineage=true', (
    tester,
  ) async {
    final client = _LineageStubClient();
    final container = ProviderContainer(
      overrides: [
        activeSessionProvider.overrideWith((ref) => _lineageSession()),
        sdkClientProvider.overrideWith((ref) => client),
      ],
    );
    addTearDown(container.dispose);
    await container.read(taskProvider.notifier).loadTasks();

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

    final toggle = find.byKey(const ValueKey('drawer-tasks-include-lineage'));
    expect(
      toggle,
      findsOneWidget,
      reason: 'drawer tasks tab must expose the include lineage toggle',
    );

    await tester.tap(toggle);
    await tester.pump(const Duration(seconds: 1)); // activation timer
    await tester.pumpAndSettle();

    expect(
      client.taskCalls.any((c) => c['include_lineage'] == true),
      isTrue,
      reason:
          'toggling include lineage must request listTasks(includeLineage: true); '
          'calls were ${client.taskCalls}',
    );
  });
}

void _noopTab(ContextTab _) {}
void _noopClose() {}
