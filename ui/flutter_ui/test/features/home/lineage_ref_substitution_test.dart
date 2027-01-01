// D-9 pin: when a lineage click-through cannot fetch the real session, the
// fabricated `_syntheticSessionFromRef` row is installed as the active session
// (the click must not be a dead end) — but the substitution is now VISIBLE.
//
// Before the fix the catch block silently replaced the fetched row with a
// stand-in, so a daemon error looked exactly like a successful click-through:
// the active session switched and the dialog closed with no signal that the
// details were synthesized from a SessionRef (no conversation id, origin,
// project, message count or agents).
//
// Contract pinned here:
//   - fetch failure  -> the synthetic row is still installed, the dialog
//     closes, AND a snackbar names the session and warns the details may be
//     incomplete.
//   - fetch success  -> the real row is installed and NO such warning appears
//     (the positive control: a blanket "always warn" would fail this half).

import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/widgets/session_detail_dialog.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';

import '../../support/hermetic_sdk_client.dart';

const _parentId = 's-parent01';

class _LineageRefStub extends HermeticSdkClient {
  _LineageRefStub({required this.failGetSession})
    : super(host: 'localhost', port: 8081);

  final bool failGetSession;
  int getSessionCalls = 0;

  @override
  Future<Map<String, dynamic>> getSessionLineage(String id) async => {
    'ancestors': [
      {
        'id': _parentId,
        'name': 'root',
        'description': 'root desc',
        'origin': 'cli',
        'parent_kind': '',
        'created_at': '2026-12-20T00:00:00Z',
        'last_activity': '2026-12-20T00:00:00Z',
      },
    ],
    'children': <Map<String, dynamic>>[],
  };

  @override
  Future<Map<String, dynamic>> getSession(String id) async {
    getSessionCalls++;
    if (failGetSession) {
      throw Exception('daemon unavailable');
    }
    return {
      'id': id,
      'name': 'root',
      'description': 'root desc',
      'conversation_id': 'conv-root',
      'origin': 'cli',
      'created_at': '2026-12-20T00:00:00Z',
      'last_activity': '2026-12-20T00:00:00Z',
    };
  }

  @override
  Future<Map<String, dynamic>> getDispatchTrace(String sessionId) async => {
    'entries': <Map<String, dynamic>>[],
    'count': 0,
  };

  @override
  Future<Map<String, dynamic>> getUsageSession(String sessionId) async => {
    'session_id': sessionId,
    'totals': <String, dynamic>{},
    'by_model': <Map<String, dynamic>>[],
  };

  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async => const [];

  @override
  Future<List<Map<String, dynamic>>> getTaskSteps(String id) async => const [];
}

Session _dialogSession() => Session(
  id: 's-child01',
  title: 'child session',
  description: 'child session',
  conversationId: 'conv-child01',
  createdAt: DateTime.utc(2026, 12, 20),
  lastActivity: DateTime.utc(2026, 12, 25),
);

Future<ProviderContainer> _openDialog(
  WidgetTester tester,
  _LineageRefStub client,
) async {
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
      _dialogSession(),
    ),
  );
  await tester.pumpAndSettle();
  return container;
}

void main() {
  testWidgets('a failed ancestor fetch installs the stand-in BUT warns', (
    tester,
  ) async {
    final client = _LineageRefStub(failGetSession: true);
    final container = await _openDialog(tester, client);

    await tester.tap(
      find.byKey(const ValueKey('session-detail-lineage-parent')),
    );
    await tester.pumpAndSettle();

    expect(
      client.getSessionCalls,
      1,
      reason: 'the real-session fetch must be attempted',
    );
    // The click-through still landed (no dead end)...
    expect(container.read(activeSessionProvider)?.id, _parentId);
    // ...and the dialog closed.
    expect(find.byKey(const ValueKey('session-detail-dialog')), findsNothing);
    // ...and the substitution is announced.
    expect(
      find.textContaining('could not load session $_parentId'),
      findsOneWidget,
      reason: 'a synthesized session must not pass for a real click-through',
    );
    expect(find.textContaining('details may be incomplete'), findsOneWidget);
  });

  testWidgets('a successful ancestor fetch installs the real row, no warning', (
    tester,
  ) async {
    final client = _LineageRefStub(failGetSession: false);
    final container = await _openDialog(tester, client);

    await tester.tap(
      find.byKey(const ValueKey('session-detail-lineage-parent')),
    );
    await tester.pumpAndSettle();

    expect(container.read(activeSessionProvider)?.id, _parentId);
    expect(
      container.read(activeSessionProvider)?.conversationId,
      'conv-root',
      reason: 'the fetched row carries the real conversation id',
    );
    expect(
      find.textContaining('could not load session'),
      findsNothing,
      reason: 'a successful fetch must not warn',
    );
  });
}
