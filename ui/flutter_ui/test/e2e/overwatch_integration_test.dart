// Leaf 07 integration pin (plans/20261218-overwatch-tab/07-integration-
// polish-docs.md T2, plus the second-steer option-level resolve wiring):
// the FULL composed tab — fake HTTP layer returning OW-C1/C2 fixtures
// (including the leaf-07 verdicts[] fold-in and per-option resolve
// envelopes) -> pump OverwatchTab -> board cards -> tap project mission ->
// drill (MissionPanes + AttentionPane side by side) -> VERDICTS tab renders
// real judge rows -> resolve via option A (item task.approve) and option B
// (OPTION task.reject) -> journaled strips -> back to board -> and the
// ALL CLEAR path on an empty feed.
//
// Idiom: the REAL OverwatchNotifier against a fake Dio adapter (same as
// overwatch_board_test.dart); runAsync drains the adapter's real-async
// futures. New file (leaf-07 authored) — the frozen gate files stay intact.
import 'dart:async';
import 'dart:convert';
import 'dart:ui' show Tristate;

import 'package:dio/dio.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/overwatch/attention_pane.dart';
import 'package:meept_ui/features/overwatch/board_view.dart';
import 'package:meept_ui/features/overwatch/mission_panes.dart';
import 'package:meept_ui/features/overwatch/overwatch_provider.dart';
import 'package:meept_ui/features/overwatch/overwatch_tab.dart';
import 'package:meept_ui/providers/providers.dart'
    show
        ProjectScope,
        activeProjectProvider,
        projectScopeProvider,
        sdkClientProvider;
import 'package:meept_ui/services/sdk_client.dart';

/// OW-C1/C2 fixture routes, with the leaf-07 additions:
///  - missions[].verdicts[] (C3 GoalGraphVerdict shape, real judge ids);
///  - task_approval option B carries its own resolve (task.reject).
class _OwAdapter implements HttpClientAdapter {
  _OwAdapter({this.emptyAttention = false});

  final bool emptyAttention;

  /// Bus-call payloads the tab POSTed, in tap order.
  final List<Map<String, dynamic>> resolves = [];

  static final Map<String, List<String>> _jsonHeaders = {
    Headers.contentTypeHeader: [Headers.jsonContentType],
  };

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<List<int>>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    final path = options.uri.path;
    if (options.method == 'POST' && path == '/api/v1/bus/call') {
      final data = options.data;
      if (data is Map<String, dynamic> &&
          data['method'] == 'memory.reviewQueue') {
        // Read-only queue call behind the combined attention pane: an empty
        // queue, and never a resolve (so it must not land in [resolves]).
        return ResponseBody.fromString(
          jsonEncode({
            'result': {'auto_claims': <Map<String, dynamic>>[], 'total': 0},
          }),
          200,
          headers: _jsonHeaders,
        );
      }
      if (data is Map<String, dynamic>) resolves.add(data);
      return ResponseBody.fromString(
        jsonEncode({'ok': true}),
        200,
        headers: _jsonHeaders,
      );
    }
    if (options.method == 'POST') {
      // Side-source verdicts (claim promote/reject, proposal apply/skip).
      return ResponseBody.fromString('{}', 200, headers: _jsonHeaders);
    }
    final body = _routes[path];
    if (body == null) {
      return ResponseBody.fromString('{}', 404, headers: _jsonHeaders);
    }
    return ResponseBody.fromString(
      jsonEncode(body),
      200,
      headers: _jsonHeaders,
    );
  }

  late final Map<String, dynamic> _routes = {
    '/api/v1/reflection/proposals': {'proposals': <Map<String, dynamic>>[]},
    '/api/v1/projects': {
      'projects': [
        {'id': 'alpha', 'name': 'alpha', 'mode': 'git', 'status': 'active'},
      ],
    },
    '/api/v1/missions': {
      'project': null,
      'missions': [
        {
          'project_id': 'alpha',
          'project_name': 'alpha',
          'goal': {
            'id': 'g-a1',
            'employee_id': 'forge',
            'state': 'awaiting_approval',
            'objective': 'integration sweep',
            'autonomy_tier': 2,
            'health': 'ok',
            'max_rounds': 5,
            'rounds_started': 3,
          },
          'plans': [
            {
              'id': 'p1',
              'title': 'plan one',
              'state': 'active',
              'phases': [
                {'name': '01', 'state': 'done', 'depends_on': <String>[]},
              ],
            },
          ],
          'tasks': [
            {
              'id': 't-a',
              'state': 'awaiting_approval',
              'assigned_agent': 'forge',
              'goal_id': 'g-a1',
              'progress': {'completed': 1, 'total': 2},
              'steps': [
                {
                  'id': 's-a1',
                  'state': 'approved',
                  'depends_on': <String>[],
                  'revision_of': '',
                },
                {
                  'id': 's-a2',
                  'state': 'pending',
                  'depends_on': <String>[],
                  'revision_of': '',
                },
              ],
            },
          ],
          'rollup': {
            'cost_usd': 3.5,
            'tokens_sent': 10,
            'tokens_recv': 20,
            'calls': 2,
            'errors': 0,
          },
          'asks': 2,
          // Leaf-07 gap-1 fold-in: real verdict rows ride the payload.
          'verdicts': [
            {
              'subject_id': 's-a1',
              'verdict': 'pass',
              'judge_model_id': 'judge-alpha',
              'created_at': '2026-12-18T09:00:00Z',
            },
            {
              'subject_id': 's-a2',
              'verdict': 'logic_error',
              'judge_model_id': 'judge-beta',
              'created_at': '2026-12-18T09:05:00Z',
            },
          ],
        },
      ],
      'attention': emptyAttention
          ? const <Map<String, dynamic>>[]
          : [_taskApproval('a'), _taskApproval('b')],
    },
    '/api/v1/attention': {
      'items': emptyAttention
          ? const <Map<String, dynamic>>[]
          : [_taskApproval('a'), _taskApproval('b')],
    },
  };

  static Map<String, dynamic> _taskApproval(String id) => {
    'id': 'att:task_approval:$id',
    'kind': 'task_approval',
    'project_id': 'alpha',
    'goal_id': 'g-a1',
    'plan_id': 'p1',
    'task_id': 't-$id',
    'step_id': '',
    'question': 'approve the plan for task $id?',
    'why': 'task t-$id is parked in state awaiting_approval.',
    'options': [
      {'key': 'A', 'label': 'approve'},
      {
        'key': 'B',
        'label': 'reject',
        // Leaf-07 option-level wiring: reject has a backend rpc.
        'resolve': {
          'rpc': 'task.reject',
          'params': {'task_id': 't-$id'},
        },
      },
    ],
    'recommendation': {'key': 'A', 'rationale': 'plan matches goal scope'},
    'evidence': const <Map<String, dynamic>>[],
    'created_at': '2026-12-18T00:00:00Z',
    'age_secs': 600,
    'resolve': {
      'rpc': 'task.approve',
      'params': {'task_id': 't-$id'},
    },
  };

  @override
  void close({bool force = false}) {}
}

SdkApiClient _clientWith(_OwAdapter adapter) {
  final client = SdkApiClient(host: '127.0.0.1', port: 65432);
  client.dio.httpClientAdapter = adapter;
  return client;
}

/// Pump the COMPOSED tab (not the panes individually — this is the wiring
/// pin) and poll once through the real notifier.
Future<ProviderContainer> _pumpTab(
  WidgetTester tester,
  _OwAdapter adapter,
) async {
  tester.view.physicalSize = const Size(1500, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  final container = ProviderContainer(
    overrides: [sdkClientProvider.overrideWith((_) => _clientWith(adapter))],
  );
  addTearDown(container.dispose);
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: const MaterialApp(home: Scaffold(body: OverwatchTab())),
    ),
  );
  await tester.runAsync(
    () => container.read(overwatchProvider.notifier).refresh(),
  );
  await tester.pump();
  return container;
}

/// Run [action] on the real event loop and drain its futures, then rebuild
/// (board/attention test idiom — fake-zone capture deadlocks Dio futures).
Future<void> _drain(WidgetTester tester, Future<void> Function() action) async {
  await tester.runAsync(() async {
    await action();
    await Future<void>.delayed(const Duration(milliseconds: 100));
  });
  await tester.pump();
}

Future<void> _pressKey(WidgetTester tester, String keyId) async {
  final button = tester.widget<OutlinedButton>(find.byKey(ValueKey(keyId)));
  expect(button.onPressed, isNotNull, reason: '$keyId must be live');
  await _drain(tester, () async => button.onPressed!());
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('composed tab (board -> drill -> resolve -> back)', () {
    testWidgets('board renders rail + mission card with asks badge', (
      tester,
    ) async {
      final adapter = _OwAdapter();
      await _pumpTab(tester, adapter);

      expect(find.byType(BoardView), findsOneWidget);
      expect(
        find.byKey(const ValueKey('overwatch-project-card-alpha')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('overwatch-mission-card-g-a1')),
        findsOneWidget,
      );
      // Header asks chip reads the SAME attention feed (2 items).
      expect(find.text('2 asks'), findsOneWidget);
    });

    testWidgets('mission-card tap drills into MissionPanes + AttentionPane', (
      tester,
    ) async {
      final adapter = _OwAdapter();
      await _pumpTab(tester, adapter);

      await tester.tap(
        find.byKey(const ValueKey('overwatch-mission-card-g-a1')),
      );
      await tester.pump();

      // Drill composition: panes side by side, board gone, back affordance.
      expect(find.byType(BoardView), findsNothing);
      expect(find.byType(MissionPanes), findsOneWidget);
      expect(find.byType(AttentionPane), findsOneWidget);
      expect(find.byKey(const ValueKey('overwatch-back')), findsOneWidget);
      // Goal header rides the selected mission.
      expect(find.textContaining('integration sweep'), findsWidgets);
      // Attention cards render (2 open).
      expect(
        find.byKey(
          const ValueKey('overwatch-attention-card-att:task_approval:a'),
        ),
        findsOneWidget,
      );
    });

    testWidgets('R1-01: drilling from the ALL view opens the drill pane', (
      tester,
    ) async {
      final adapter = _OwAdapter();
      final container = await _pumpTab(tester, adapter);
      // ALL view = app-wide global scope; overwatch renders the all-projects
      // board and the scope id is null.
      container.read(projectScopeProvider.notifier).state = ProjectScope.global;
      await tester.pump();
      expect(container.read(overwatchScopeProjectIdProvider), isNull);
      expect(find.byType(BoardView), findsOneWidget);

      await tester.tap(
        find.byKey(const ValueKey('overwatch-mission-card-g-a1')),
      );
      await tester.pump();

      // The drill actually opens: the tap leaves global scope and adopts the
      // mission's project.
      expect(container.read(projectScopeProvider), ProjectScope.project);
      expect(container.read(activeProjectProvider)?.id, 'alpha');
      expect(find.byType(BoardView), findsNothing);
      expect(find.byType(MissionPanes), findsOneWidget);
      expect(find.byKey(const ValueKey('overwatch-back')), findsOneWidget);
      expect(container.read(selectedProjectProvider), 'alpha');
    });

    testWidgets('VERDICTS tab renders payload verdict rows (fold-in)', (
      tester,
    ) async {
      final adapter = _OwAdapter();
      await _pumpTab(tester, adapter);
      await tester.tap(
        find.byKey(const ValueKey('overwatch-mission-card-g-a1')),
      );
      await tester.pump();

      await tester.tap(
        find.byKey(const ValueKey('overwatch-pane-tab-verdicts')),
      );
      await tester.pump();

      // Real judge model ids + timestamps from the folded-in verdicts[].
      expect(find.textContaining('judge judge-alpha'), findsOneWidget);
      expect(find.textContaining('judge judge-beta'), findsOneWidget);
      expect(find.textContaining('2026-12-18T09:00:00Z'), findsOneWidget);
      // Gap note suppressed when the payload carries verdicts.
      expect(
        find.byKey(const ValueKey('overwatch-verdicts-gapnote')),
        findsNothing,
      );
      expect(
        find.byKey(const ValueKey('overwatch-verdict-row-s-a1')),
        findsOneWidget,
      );
    });

    testWidgets('pane tabs expose button/selected semantics and activate with '
        'Enter', (tester) async {
      final handle = tester.ensureSemantics();
      final adapter = _OwAdapter();
      await _pumpTab(tester, adapter);
      await tester.tap(
        find.byKey(const ValueKey('overwatch-mission-card-g-a1')),
      );
      await tester.pump();

      final graphTab = find.byKey(const ValueKey('overwatch-pane-tab-graph'));
      final costTab = find.byKey(const ValueKey('overwatch-pane-tab-cost'));
      final graphNode = tester.getSemantics(graphTab);
      expect(graphNode.label, contains('graph'));
      expect(graphNode.flagsCollection.isButton, isTrue);
      expect(graphNode.flagsCollection.isSelected, Tristate.isTrue);
      handle.dispose();

      Focus.of(
        tester.element(
          find.descendant(of: costTab, matching: find.byType(Text)).first,
        ),
      ).requestFocus();
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pump();

      expect(find.byKey(const ValueKey('overwatch-cost-body')), findsOneWidget);
      expect(find.byKey(const ValueKey('overwatch-graph-body')), findsNothing);
    });

    testWidgets('option A dispatches item task.approve; option B dispatches '
        'OPTION task.reject; cards journal', (tester) async {
      final adapter = _OwAdapter();
      await _pumpTab(tester, adapter);
      await tester.tap(
        find.byKey(const ValueKey('overwatch-mission-card-g-a1')),
      );
      await tester.pump();

      // Paired B is now LIVE (leaf-07 option-level wiring) — was disabled
      // in leaf 06 because no seam could carry a different rpc.
      final bBtn = tester.widget<OutlinedButton>(
        find.byKey(const ValueKey('overwatch-option-att:task_approval:a-B')),
      );
      expect(bBtn.onPressed, isNotNull);

      // Card a: approve via option A -> item.resolve (task.approve).
      await _pressKey(tester, 'overwatch-option-att:task_approval:a-A');
      expect(adapter.resolves.first['method'], 'task.approve');
      expect(adapter.resolves.first['params'], {'task_id': 't-a'});

      // Card b: reject via option B -> option-level resolve (task.reject).
      await _pressKey(tester, 'overwatch-option-att:task_approval:b-B');
      expect(adapter.resolves.last['method'], 'task.reject');
      expect(adapter.resolves.last['params'], {'task_id': 't-b'});

      // Journaled strips replace the open cards (resolve -> no lingering
      // cards without waiting a poll — invalidate path is the re-poll).
      expect(
        find.byKey(const ValueKey('overwatch-journaled-att:task_approval:a')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('overwatch-journaled-att:task_approval:b')),
        findsOneWidget,
      );
      expect(
        find.byKey(
          const ValueKey('overwatch-attention-card-att:task_approval:a'),
        ),
        findsNothing,
      );
    });

    testWidgets('back affordance returns to the board', (tester) async {
      final adapter = _OwAdapter();
      await _pumpTab(tester, adapter);
      await tester.tap(
        find.byKey(const ValueKey('overwatch-mission-card-g-a1')),
      );
      await tester.pump();
      expect(find.byType(MissionPanes), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('overwatch-back')));
      await tester.pump();

      expect(find.byType(BoardView), findsOneWidget);
      expect(find.byType(MissionPanes), findsNothing);
      expect(find.byType(AttentionPane), findsNothing);
      // Selection providers cleared on back.
      final container = ProviderScope.containerOf(
        tester.element(find.byType(BoardView)),
      );
      expect(container.read(selectedProjectProvider), isNull);
      expect(container.read(selectedMissionProvider), isNull);
    });
  });

  group('all-clear path', () {
    testWidgets('empty attention feed -> ALL CLEAR inside the composed drill', (
      tester,
    ) async {
      final adapter = _OwAdapter(emptyAttention: true);
      await _pumpTab(tester, adapter);
      await tester.tap(
        find.byKey(const ValueKey('overwatch-mission-card-g-a1')),
      );
      await tester.pump();

      expect(
        find.byKey(const ValueKey('overwatch-attention-allclear')),
        findsOneWidget,
      );
      expect(find.text('queue drained'), findsOneWidget);
    });
  });
}
