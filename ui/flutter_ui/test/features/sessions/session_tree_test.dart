import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/sessions/session_tree.dart';
import 'package:meept_ui/features/sessions/sessions_list.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/session_notifier.dart';

import '../../mocks/mock_websocket_service.dart';

void main() {
  group('C2 bucketFor', () {
    test('returns projectId when non-empty', () {
      final session = Session(
        id: '1',
        title: 'a',
        createdAt: DateTime.utc(2026, 1, 1),
        projectId: 'proj-123',
        projectPath: '/tmp/other',
      );
      expect(bucketFor(session), 'proj-123');
    });

    test('falls back to projectPath when projectId is empty', () {
      final session = Session(
        id: '2',
        title: 'b',
        createdAt: DateTime.utc(2026, 1, 1),
        projectId: '',
        projectPath: '/tmp/my-project',
      );
      expect(bucketFor(session), '/tmp/my-project');
    });

    test('returns unbound when both are empty', () {
      final session = Session(
        id: '3',
        title: 'c',
        createdAt: DateTime.utc(2026, 1, 1),
      );
      expect(bucketFor(session), 'unbound');
    });

    test('returns unbound when both are null', () {
      final session = Session(
        id: '4',
        title: 'd',
        createdAt: DateTime.utc(2026, 1, 1),
        projectId: null,
        projectPath: null,
      );
      expect(bucketFor(session), unboundBucket);
    });

    test('groupSessionsByBucket preserves insertion order', () {
      final sessions = [
        Session(
          id: 'a1',
          title: 'a1',
          createdAt: DateTime.utc(2026, 1, 1),
          projectId: 'proj-a',
        ),
        Session(
          id: 'b1',
          title: 'b1',
          createdAt: DateTime.utc(2026, 1, 1),
          projectId: 'proj-b',
        ),
        Session(
          id: 'a2',
          title: 'a2',
          createdAt: DateTime.utc(2026, 1, 1),
          projectId: 'proj-a',
        ),
      ];
      final grouped = groupSessionsByBucket(sessions);
      expect(grouped.keys.toList(), ['proj-a', 'proj-b']);
      expect(grouped['proj-a']!.map((s) => s.id).toList(), ['a1', 'a2']);
      expect(grouped['proj-b']!.map((s) => s.id).toList(), ['b1']);
    });
  });

  group('sessions tree UI', () {
    testWidgets('groups render as expandable project buckets', (tester) async {
      final bound = Session(
        id: 'bound-1',
        title: 'Bound Session',
        createdAt: DateTime.utc(2026, 1, 1),
        projectId: 'proj-a',
      );
      final free = Session(
        id: 'free-1',
        title: 'Free Session',
        createdAt: DateTime.utc(2026, 1, 1),
      );

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            sessionProvider.overrideWith(
              (ref) => SessionNotifier(
                sdkClient: _TreeTestSdkClient([bound, free]),
                websocket: MockWebSocketService(),
              ),
            ),
          ],
          child: const MaterialApp(
            home: Scaffold(body: SizedBox(height: 600, child: SessionsList())),
          ),
        ),
      );
      // initState post-frame callback loads sessions via the stub.
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 50));
      await tester.pump(const Duration(milliseconds: 50));

      // Two project headers, one per C2 bucket.
      expect(
        find.byKey(const ValueKey('session-bucket-proj:proj-a')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('session-bucket-proj:unbound')),
        findsOneWidget,
      );
      // Children start expanded and are visible.
      expect(find.text('bound session'), findsOneWidget);
      expect(find.text('free session'), findsOneWidget);

      // Collapse the proj-a group via its header; its child hides, the other
      // bucket's child stays visible.
      await tester.tap(
        find.byKey(const ValueKey('session-bucket-label-proj:proj-a')),
      );
      await tester.pump();
      await tester.pumpAndSettle();

      expect(
        find.text('bound session'),
        findsNothing,
        reason: 'collapsing proj-a hides its session tile',
      );
      expect(
        find.text('free session'),
        findsOneWidget,
        reason: 'collapsing one group must not affect another',
      );

      // Re-expand restores the child.
      await tester.tap(
        find.byKey(const ValueKey('session-bucket-label-proj:proj-a')),
      );
      await tester.pumpAndSettle();
      expect(find.text('bound session'), findsOneWidget);
    });
  });

  group('session-origin-views C3 model parsing', () {
    test('parses origin and agents keys', () {
      final s = Session.fromJson({
        'id': 'x',
        'name': 'x',
        'created_at': '2026-01-01T00:00:00Z',
        'origin': 'voice',
        'agents': ['coder', 'chat'],
        'employee_id': 'companion',
      });
      expect(s.origin, 'voice');
      expect(s.agents, ['coder', 'chat']);
      expect(s.employeeId, 'companion');
    });

    test('missing keys (old daemon) default to empty string/list', () {
      final s = Session.fromJson({
        'id': 'x',
        'name': 'x',
        'created_at': '2026-01-01T00:00:00Z',
      });
      expect(s.origin, '');
      expect(s.agents, isEmpty);
      expect(s.employeeId, '');
    });

    test('wrong-typed keys are tolerated, not thrown', () {
      final s = Session.fromJson({
        'id': 'x',
        'name': 'x',
        'created_at': '2026-01-01T00:00:00Z',
        'origin': 7,
        'agents': 'nope',
      });
      expect(s.origin, '');
      expect(s.agents, isEmpty);
    });

    test('agents list drops non-strings and blanks', () {
      final s = Session.fromJson({
        'id': 'x',
        'name': 'x',
        'created_at': '2026-01-01T00:00:00Z',
        'agents': ['coder', '', 5, 'chat'],
      });
      expect(s.agents, ['coder', 'chat']);
    });
  });

  group('session-origin-views C4 group modes', () {
    test('employee bucket uses employeeId else unassigned', () {
      final bound = Session(
        id: 'e1',
        title: 'e1',
        createdAt: DateTime.utc(2026, 1, 1),
        employeeId: 'companion',
      );
      final free = Session(
        id: 'e2',
        title: 'e2',
        createdAt: DateTime.utc(2026, 1, 1),
        projectId: 'proj-ign',
      );
      expect(bucketFor(bound, groupMode: 'employee'), 'companion');
      expect(bucketFor(free, groupMode: 'employee'), unassignedBucket);
    });

    test('project mode keeps unbound name, employee/agent use unassigned', () {
      final free = Session(
        id: 'p1',
        title: 'p1',
        createdAt: DateTime.utc(2026, 1, 1),
      );
      expect(bucketFor(free), 'unbound');
      expect(bucketFor(free, groupMode: 'employee'), 'unassigned');
      expect(bucketFor(free, groupMode: 'agent'), 'unassigned');
    });

    test('agent mode repeats a session under EVERY agent', () {
      final multi = Session(
        id: 'm1',
        title: 'm1',
        createdAt: DateTime.utc(2026, 1, 1),
        agents: ['coder', 'chat'],
      );
      final none = Session(
        id: 'm2',
        title: 'm2',
        createdAt: DateTime.utc(2026, 1, 1),
      );
      final grouped = groupSessionsByBucket([multi, none], groupMode: 'agent');
      expect(grouped.keys.toList(), ['coder', 'chat', unassignedBucket]);
      expect(grouped['coder']!.map((s) => s.id).toList(), ['m1']);
      expect(grouped['chat']!.map((s) => s.id).toList(), ['m1']);
      expect(grouped[unassignedBucket]!.map((s) => s.id).toList(), ['m2']);
    });

    test('collapse keys are namespace-safe across modes', () {
      // Same raw bucket name on different axes must NOT collide.
      expect(collapseKey('project', 'unbound'), 'proj:unbound');
      expect(collapseKey('employee', 'unassigned'), 'emp:unassigned');
      expect(collapseKey('agent', 'unassigned'), 'ag:unassigned');
      expect(collapseKey('employee', 'x'), isNot(collapseKey('agent', 'x')));
      expect(collapseKey('project', 'x'), isNot(collapseKey('employee', 'x')));
    });

    test('visibleBucketCount clamps to cap and bucket size', () {
      expect(visibleBucketCount(25, 20), 20);
      expect(visibleBucketCount(7, 20), 7);
      expect(visibleBucketCount(25, 40), 25);
      expect(visibleBucketCount(25, 5), 20, reason: 'never below the cap');
    });
  });

  group('session-origin-views C4 cap + show more', () {
    List<Session> bucket25Sessions() => [
      for (var i = 0; i < 25; i++)
        Session(
          id: 'bulk-$i',
          title: 'bulk $i',
          createdAt: DateTime.utc(2026, 1, 1),
          projectId: 'proj-bulk',
        ),
    ];

    Future<void> pumpTree(WidgetTester tester, List<Session> sessions) async {
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            sessionProvider.overrideWith(
              (ref) => SessionNotifier(
                sdkClient: _TreeTestSdkClient(sessions),
                websocket: MockWebSocketService(),
              ),
            ),
          ],
          child: const MaterialApp(
            home: Scaffold(body: SizedBox(height: 600, child: SessionsList())),
          ),
        ),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 50));
      await tester.pump(const Duration(milliseconds: 50));
    }

    testWidgets('25-row bucket shows 20 + show more (5)', (tester) async {
      await pumpTree(tester, bucket25Sessions());

      for (var i = 0; i < 20; i++) {
        expect(
          find.byKey(ValueKey('session-tile-bulk-$i')),
          findsOneWidget,
          reason: 'row $i within the 20-cap is rendered',
        );
      }
      expect(
        find.byKey(const ValueKey('session-tile-bulk-20')),
        findsNothing,
        reason: 'row 21 hides behind the cap',
      );
      expect(find.text('show more (5)'), findsOneWidget);

      await tester.ensureVisible(
        find.byKey(const ValueKey('session-show-more-proj:proj-bulk')),
      );
      await tester.pump();
      await tester.tap(
        find.byKey(const ValueKey('session-show-more-proj:proj-bulk')),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 50));

      expect(
        find.byKey(const ValueKey('session-tile-bulk-24')),
        findsOneWidget,
        reason: 'show more extends the slice by 20',
      );
      expect(
        find.text('show more (5)'),
        findsNothing,
        reason: 'tile disappears once the bucket is fully shown',
      );
    });

    testWidgets('group-mode control switches to employee buckets', (
      tester,
    ) async {
      final sessions = [
        Session(
          id: 'emp-1',
          title: 'emp one',
          createdAt: DateTime.utc(2026, 1, 1),
          employeeId: 'companion',
        ),
        Session(
          id: 'emp-2',
          title: 'emp two',
          createdAt: DateTime.utc(2026, 1, 1),
        ),
      ];
      await pumpTree(tester, sessions);

      // Default project view: unbound bucket, not the employee axes.
      expect(
        find.byKey(const ValueKey('session-bucket-proj:unbound')),
        findsOneWidget,
      );

      // Switch group mode to employee via the control.
      await tester.tap(find.byKey(const ValueKey('session-group-mode')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('by: employee').last);
      await tester.pumpAndSettle();

      expect(
        find.byKey(const ValueKey('session-bucket-emp:companion')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('session-bucket-emp:unassigned')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('session-bucket-proj:unbound')),
        findsNothing,
        reason: 'project buckets leave when the axis switches',
      );
    });

    testWidgets('origin dropdown defaults to human and reloads on select', (
      tester,
    ) async {
      final client = _OriginCapturingTreeClient();
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            sessionProvider.overrideWith(
              (ref) => SessionNotifier(
                sdkClient: client,
                websocket: MockWebSocketService(),
              ),
            ),
          ],
          child: const MaterialApp(
            home: Scaffold(body: SizedBox(height: 600, child: SessionsList())),
          ),
        ),
      );
      await tester.pumpAndSettle();

      // Default view = human origins, fetched server-side.
      expect(find.text('origin: human'), findsOneWidget);
      expect(client.lastOrigin, humanOrigins);

      await tester.tap(find.byKey(const ValueKey('session-origin-filter')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('origin: voice').last);
      await tester.pumpAndSettle();

      expect(client.lastOrigin, ['voice']);
      expect(find.text('origin: voice'), findsOneWidget);

      // 'other' fetches ALL (no param) and client-drops known origins.
      await tester.tap(find.byKey(const ValueKey('session-origin-filter')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('origin: other').last);
      await tester.pumpAndSettle();
      expect(client.lastOrigin, isNull);
      expect(
        client.rowsSeen,
        5,
        reason: 'other fetches ALL, drops client-side',
      );
      // Only unknown-origin rows survive: mcp / telegram / legacy('').
      expect(find.text('b'), findsOneWidget);
      expect(find.text('d'), findsOneWidget);
      expect(find.text('a'), findsNothing);
      expect(find.text('e'), findsNothing);
    });
  });
}

/// Captures the origin allow-list passed to listSessions and returns a mix
/// of known/unknown-origin rows for the client-side 'other' drop test.
class _OriginCapturingTreeClient extends SdkApiClient {
  _OriginCapturingTreeClient() : super(host: 'localhost', port: 65432);

  List<String>? lastOrigin;
  int rowsSeen = 0;

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async {
    lastOrigin = origin;
    rowsSeen = 0;
    final rows = [
      {
        'id': 'a',
        'name': 'a',
        'created_at': '2026-01-01T00:00:00Z',
        'origin': 'tui',
      },
      {
        'id': 'b',
        'name': 'b',
        'created_at': '2026-01-01T00:00:00Z',
        'origin': 'mcp',
      },
      {
        'id': 'c',
        'name': 'c',
        'created_at': '2026-01-01T00:00:00Z',
        'origin': '',
      },
      {
        'id': 'd',
        'name': 'd',
        'created_at': '2026-01-01T00:00:00Z',
        'origin': 'telegram',
      },
      {
        'id': 'e',
        'name': 'e',
        'created_at': '2026-01-01T00:00:00Z',
        'origin': 'voice',
      },
    ];
    rowsSeen = rows.length;
    if (origin != null) {
      return rows.where((r) => origin.contains(r['origin'])).toList();
    }
    return rows;
  }
}

/// Stub [SdkApiClient] returning only the seeded sessions, mirroring the real
/// `listSessions({int? limit, List<String>? origin})` signature so the stub cannot silently drift.
class _TreeTestSdkClient extends SdkApiClient {
  _TreeTestSdkClient(this._sessions) : super(host: 'localhost', port: 65432);

  final List<Session> _sessions;

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async => _sessions.map((s) => s.toJson()).toList();
}
