// Session detail dialog UAC 2026-12-28 regression pins:
//   * FQ-7  — lineage/usage failures name their stored cause; an absent
//             `cost_usd` renders `not reported`, never a fake `$0.00`.
//   * UX-6  — user-authored data (title, project path, task title, lineage
//             names) renders verbatim, not lowercased.
//   * UX-7  — the tasks error renders fixed user copy (`tasks unavailable`)
//             and never the raw exception/URL string (same copy as trace).
//   * UX-13 — dialog tabs expose the tab role and are NOT headings.
//   * UX-4  — hit targets in the dialog are >= 44x44.
//   * UX-12 — no explicit type below the 11px floor anywhere in the dialog.
import 'dart:async';
import 'dart:ui' show SemanticsAction, SemanticsRole;

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/widgets/session_detail_dialog.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';

import '../../support/hermetic_sdk_client.dart';

class _DialogStubClient extends HermeticSdkClient {
  _DialogStubClient() : super(host: 'localhost', port: 8081);

  Object? lineageError;
  Object? usageError;
  Object? tasksError;
  Object? traceError;
  Map<String, dynamic>? usage;
  Map<String, dynamic> lineage = {'ancestors': [], 'children': []};
  List<Map<String, dynamic>> taskRows = [];
  List<Map<String, dynamic>> traceRows = [];

  @override
  Future<Map<String, dynamic>> getSessionLineage(String id) async {
    final error = lineageError;
    if (error != null) throw error;
    return lineage;
  }

  @override
  Future<Map<String, dynamic>> getUsageSession(String sessionId) async {
    final error = usageError;
    if (error != null) throw error;
    return usage ??
        {
          'totals': {
            'calls': 1,
            'input_tokens': 10,
            'output_tokens': 4,
            'cached_tokens': 0,
            'reasoning_tokens': 0,
            'cost_usd': 0.12,
          },
        };
  }

  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async {
    final error = tasksError;
    if (error != null) throw error;
    return taskRows;
  }

  @override
  Future<Map<String, dynamic>> getDispatchTrace(String sessionId) async {
    final error = traceError;
    if (error != null) throw error;
    return {'entries': traceRows, 'count': traceRows.length};
  }

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => const [];

  @override
  Future<List<Map<String, dynamic>>> listPlans({
    String? projectId,
    int limit = 50,
  }) async => const [];
}

Session _session({String title = 'detail target'}) => Session(
  id: 's1',
  title: title,
  description: title,
  conversationId: 'conv-s1',
  createdAt: DateTime.utc(2026, 12, 20, 10),
  lastActivity: DateTime.utc(2026, 12, 25, 9),
  origin: 'tui',
  messageCount: 7,
  projectId: 'proj-alpha',
  projectPath: '/Users/caimlas/Repo',
);

const _hostKey = ValueKey('dialog-host');

Future<ProviderContainer> _pumpDialog(
  WidgetTester tester, {
  required _DialogStubClient client,
  Session? session,
}) async {
  tester.view.physicalSize = const Size(800, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final container = ProviderContainer(
    overrides: [sdkClientProvider.overrideWithValue(client)],
  );
  addTearDown(container.dispose);

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: const MaterialApp(
        home: Scaffold(
          body: Center(
            child: SizedBox(width: 460, child: Text('host', key: _hostKey)),
          ),
        ),
      ),
    ),
  );

  unawaited(
    showSessionDetailDialog(
      tester.element(find.byKey(_hostKey)),
      session ?? _session(),
    ),
  );
  await tester.pumpAndSettle();
  await tester.pumpAndSettle();
  return container;
}

void expectMinTapTarget(WidgetTester tester, Finder finder, {String? reason}) {
  final size = tester.getSize(finder);
  expect(
    size.width,
    greaterThanOrEqualTo(44.0),
    reason: '${reason ?? finder}: width ${size.width} < 44',
  );
  expect(
    size.height,
    greaterThanOrEqualTo(44.0),
    reason: '${reason ?? finder}: height ${size.height} < 44',
  );
}

void expectMinFontSize(WidgetTester tester, double floor) {
  for (final text in tester.widgetList<Text>(find.byType(Text))) {
    final size = text.style?.fontSize;
    if (size == null) continue;
    final label = text.data ?? text.textSpan?.toPlainText() ?? '';
    expect(
      size,
      greaterThanOrEqualTo(floor),
      reason: 'text "$label" renders at ${size}px (< ${floor}px)',
    );
  }
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('FQ-7 error causes + absent cost', () {
    testWidgets('usage and lineage failures name the stored cause', (
      tester,
    ) async {
      final client = _DialogStubClient()
        ..usageError = SdkApiException(message: 'forbidden', statusCode: 403)
        ..lineageError = SdkApiException(message: 'forbidden', statusCode: 403);

      await _pumpDialog(tester, client: client);

      final usage = tester
          .widget<Text>(
            find.byKey(const ValueKey('session-detail-usage-error')),
          )
          .data!;
      expect(usage, startsWith('usage unavailable'));
      expect(usage, contains('forbidden'));
      expect(usage, isNot('usage unavailable'));

      final lineage = tester
          .widget<Text>(
            find.byKey(const ValueKey('session-detail-lineage-error')),
          )
          .data!;
      expect(lineage, startsWith('lineage unavailable'));
      expect(lineage, contains('forbidden'));
      expect(lineage, isNot('lineage unavailable'));
    });

    testWidgets('totals without cost_usd render not reported, not \$0.00', (
      tester,
    ) async {
      final client = _DialogStubClient()
        ..usage = {
          'totals': {'calls': 2, 'input_tokens': 5, 'output_tokens': 7},
        };

      await _pumpDialog(tester, client: client);

      expect(
        tester
            .widget<Text>(
              find.byKey(const ValueKey('session-detail-usage-cost')),
            )
            .data,
        'not reported',
      );
      expect(find.textContaining('\$0.00'), findsNothing);
    });
  });

  group('UX-6 user-authored case preserved', () {
    testWidgets('mixed-case title, project path, task title and lineage '
        'names render verbatim', (tester) async {
      final session = _session(title: 'Fix OAuth Callback');
      final client = _DialogStubClient()
        ..lineage = {
          'ancestors': [
            {
              'id': 's-parent01',
              'name': 'Kid MixedCase Parent',
              'description': 'Kid MixedCase Parent',
              'origin': 'cli',
              'parent_kind': '',
              'created_at': '2026-12-20T00:00:00Z',
              'last_activity': '2026-12-20T00:00:00Z',
            },
          ],
          'children': [
            {
              'id': 's-kid01',
              'name': 'Child MixedCase',
              'description': 'Child MixedCase',
              'origin': 'agent',
              'parent_kind': 'delegate',
              'created_at': '2026-12-20T00:00:01Z',
              'last_activity': '2026-12-20T00:00:02Z',
            },
          ],
        }
        ..taskRows = [
          Task(
            id: 't-mixed',
            title: 'Fix Mixed Case Task',
            description: '',
            status: 'executing',
            sessionId: 's1',
            createdAt: DateTime.utc(2026, 12, 20),
          ).toJson(),
        ];

      await _pumpDialog(tester, client: client, session: session);

      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('session-detail-name')))
            .data,
        'Fix OAuth Callback',
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('session-detail-project')))
            .data,
        '/Users/caimlas/Repo',
      );
      expect(find.textContaining('Child MixedCase'), findsOneWidget);
      expect(find.textContaining('child mixedcase'), findsNothing);

      await tester.tap(find.byKey(const ValueKey('session-detail-tab-tasks')));
      await tester.pumpAndSettle();
      expect(find.text('Fix Mixed Case Task'), findsOneWidget);
      expect(find.text('fix mixed case task'), findsNothing);
    });
  });

  group('UX-7 tasks error copy', () {
    testWidgets('tasks failure renders fixed copy without the raw exception '
        'or URL; trace copy stays fixed too', (tester) async {
      final client = _DialogStubClient()
        ..tasksError = Exception(
          'Exception: daemon down at https://localhost:65442/api/v1/tasks',
        )
        ..traceError = Exception(
          'DioException https://localhost:65442/api/v1/sessions/s1/'
          'dispatch-trace',
        );

      await _pumpDialog(tester, client: client);

      await tester.tap(find.byKey(const ValueKey('session-detail-tab-tasks')));
      await tester.pumpAndSettle();

      final tasksError = tester
          .widget<Text>(
            find.byKey(const ValueKey('session-detail-tasks-error')),
          )
          .data!;
      expect(tasksError, 'tasks unavailable');
      expect(tasksError, isNot(contains('Exception')));
      expect(tasksError, isNot(contains('http')));
      expect(find.textContaining('daemon down'), findsNothing);

      await tester.tap(find.byKey(const ValueKey('session-detail-tab-trace')));
      await tester.pumpAndSettle();

      final traceError = tester
          .widget<Text>(
            find.byKey(const ValueKey('session-detail-trace-error')),
          )
          .data!;
      expect(traceError, 'dispatch trace unavailable');
      expect(find.textContaining('DioException'), findsNothing);
    });
  });

  group('UX-13 dialog tab semantics', () {
    testWidgets('each tab exposes the tab role and is not a heading', (
      tester,
    ) async {
      final handle = tester.ensureSemantics();

      await _pumpDialog(tester, client: _DialogStubClient());

      for (final name in ['overview', 'tasks', 'trace']) {
        final finder = find.byKey(ValueKey('session-detail-tab-$name'));
        final node = tester.getSemantics(finder);
        expect(
          node.flagsCollection.isHeader,
          isFalse,
          reason: '$name tab must not be wrapped in Semantics(header: true)',
        );
        expect(
          node.role,
          SemanticsRole.tab,
          reason: '$name must expose the tab role',
        );
        expect(
          node.getSemanticsData().hasAction(SemanticsAction.tap),
          isTrue,
          reason: '$name tab must be activatable',
        );
        expect(node.getSemanticsData().label, contains(name));
      }
      handle.dispose();
    });
  });

  group('UX-4 dialog hit targets', () {
    testWidgets('close, plans link and lineage ref rows are >= 44px', (
      tester,
    ) async {
      final client = _DialogStubClient()
        ..lineage = {
          'ancestors': [
            {
              'id': 's-parent01',
              'name': 'root',
              'description': 'root',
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

      await _pumpDialog(tester, client: client);

      expectMinTapTarget(
        tester,
        find.byKey(const ValueKey('session-detail-close')),
      );
      expectMinTapTarget(
        tester,
        find.byKey(const ValueKey('session-detail-plans-open')),
      );
      expectMinTapTarget(
        tester,
        find.byKey(const ValueKey('session-detail-lineage-parent')),
      );
      expectMinTapTarget(
        tester,
        find.byKey(const ValueKey('session-detail-lineage-child-s-kid01')),
      );
    });
  });

  group('UX-12 dialog type floor', () {
    testWidgets('no explicit type is smaller than 11px across all tabs', (
      tester,
    ) async {
      final client = _DialogStubClient()
        ..lineage = {
          'ancestors': [
            {
              'id': 's-parent01',
              'name': 'root',
              'description': 'root',
              'created_at': '2026-12-20T00:00:00Z',
            },
          ],
          'children': [
            {
              'id': 's-kid01',
              'name': 'kid one',
              'description': 'kid one',
              'created_at': '2026-12-20T00:00:01Z',
            },
          ],
        }
        ..taskRows = [
          Task(
            id: 't1',
            title: 'a task',
            description: '',
            status: 'executing',
            sessionId: 's1',
            createdAt: DateTime.utc(2026, 12, 20),
            totalJobs: 2,
            completedJobs: 1,
          ).toJson(),
        ]
        ..traceRows = [
          {
            'input_summary': 'run the tests',
            'intent_type': 'command',
            'classifier_method': 'llm',
            'confidence': 0.9,
            'handler_case': 'run_tests',
            'task_id': 't1',
            'turn_id': 'turn-1',
          },
        ];

      await _pumpDialog(tester, client: client);

      final tabBar = tester.widget<TabBar>(find.byType(TabBar));
      expect(tabBar.labelStyle?.fontSize, greaterThanOrEqualTo(11));
      expect(tabBar.unselectedLabelStyle?.fontSize, greaterThanOrEqualTo(11));

      expectMinFontSize(tester, 11);

      await tester.tap(find.byKey(const ValueKey('session-detail-tab-tasks')));
      await tester.pumpAndSettle();
      expectMinFontSize(tester, 11);

      await tester.tap(find.byKey(const ValueKey('session-detail-tab-trace')));
      await tester.pumpAndSettle();
      expect(find.textContaining('run the tests'), findsOneWidget);
      expectMinFontSize(tester, 11);
    });
  });
}
