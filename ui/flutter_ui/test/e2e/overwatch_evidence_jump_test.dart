// Issue #289 pin: evidence rows are tappable cross-pane links. Tapping a
// resolvable ref selects the referenced goal/task in the drill pane
// (selectedProject/selectedMission providers — the same selection the
// drill detail and task cards read); an unknown id stays inert and
// surfaces a status message instead of a wrong jump.
import 'dart:convert';
import 'dart:ui' show SemanticsAction;

import 'package:dio/dio.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/overwatch/attention_pane.dart';
import 'package:meept_ui/features/overwatch/overwatch_provider.dart';
import 'package:meept_ui/providers/providers.dart' show sdkClientProvider;
import 'package:meept_ui/services/sdk_client.dart';

class _EvidenceAdapter implements HttpClientAdapter {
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
        // Read-only queue call behind the combined attention pane.
        return ResponseBody.fromString(
          jsonEncode({
            'result': {'auto_claims': <Map<String, dynamic>>[], 'total': 0},
          }),
          200,
          headers: _jsonHeaders,
        );
      }
      return ResponseBody.fromString(
        jsonEncode({'ok': true}),
        200,
        headers: _jsonHeaders,
      );
    }
    final body = _body(path);
    if (body == null) {
      return ResponseBody.fromString('{}', 404, headers: _jsonHeaders);
    }
    return ResponseBody.fromString(
      jsonEncode(body),
      200,
      headers: _jsonHeaders,
    );
  }

  Map<String, dynamic>? _body(String path) {
    switch (path) {
      case '/api/v1/reflection/proposals':
        return {'proposals': <Map<String, dynamic>>[]};

      case '/api/v1/projects':
        return {
          'projects': [
            {'id': 'alpha', 'name': 'alpha', 'mode': 'git', 'status': 'active'},
          ],
        };
      case '/api/v1/missions':
        return {
          'project': null,
          'missions': [
            {
              'project_id': 'alpha',
              'project_name': 'alpha',
              'goal': {
                'id': 'g-ev',
                'employee_id': 'forge',
                'state': 'active',
                'objective': 'evidence fixture goal',
                'autonomy_tier': 2,
                'health': 'ok',
                'max_rounds': 5,
                'rounds_started': 1,
              },
              'plans': const <Map<String, dynamic>>[],
              'tasks': [
                {
                  'id': 't-ev',
                  'state': 'executing',
                  'assigned_agent': 'forge',
                  'goal_id': 'g-ev',
                  'progress': {'completed': 0, 'total': 1},
                  'steps': [
                    {
                      'id': 's-ev',
                      'state': 'pending',
                      'depends_on': <String>[],
                      'revision_of': '',
                    },
                  ],
                },
              ],
              'rollup': {
                'cost_usd': 0,
                'tokens_sent': 0,
                'tokens_recv': 0,
                'calls': 0,
                'errors': 0,
              },
              'asks': 0,
            },
          ],
          'attention': const <Map<String, dynamic>>[],
        };
      case '/api/v1/attention':
        return {
          'items': [
            {
              'id': 'att:blocked:ev1',
              'kind': 'blocked',
              'project_id': 'alpha',
              'goal_id': 'g-ev',
              'plan_id': '',
              'task_id': 't-ev',
              'step_id': 's-ev',
              'question': 'task t-ev is blocked?',
              'why': 'step s-ev depends on s0, which failed.',
              'options': [
                {'key': 'A', 'label': 'acknowledge'},
              ],
              'recommendation': null,
              // Three refs: a resolvable step, a resolvable goal, and an
              // id absent from the board payload.
              'evidence': [
                {'kind': 'verdict', 'ref': 's-ev'},
                {'kind': 'gate', 'ref': 'g-ev'},
                {'kind': 'journal', 'ref': 't-nowhere'},
              ],
              'created_at': '2026-12-18T00:00:00Z',
              'age_secs': 60,
              'resolve': {'rpc': '', 'params': <String, dynamic>{}},
            },
          ],
        };
      default:
        return null;
    }
  }

  @override
  void close({bool force = false}) {}
}

Future<ProviderContainer> _pump(WidgetTester tester) async {
  tester.view.physicalSize = const Size(900, 1400);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  final adapter = _EvidenceAdapter();
  final client = SdkApiClient(host: '127.0.0.1', port: 65432);
  client.dio.httpClientAdapter = adapter;
  final container = ProviderContainer(
    overrides: [sdkClientProvider.overrideWith((_) => client)],
  );
  addTearDown(container.dispose);
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: const MaterialApp(home: Scaffold(body: AttentionPane())),
    ),
  );
  await tester.runAsync(
    () => container.read(overwatchProvider.notifier).refresh(),
  );
  await tester.pump();
  return container;
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  testWidgets(
    'tapping a task/step ref drills into the owning project + mission',
    (tester) async {
      final container = await _pump(tester);

      // No selection before the jump.
      expect(container.read(selectedProjectProvider), isNull);

      await tester.tap(
        find.byKey(const ValueKey('overwatch-evidence-att:blocked:ev1-0')),
      );
      await tester.pump();

      expect(container.read(selectedProjectProvider), 'alpha');
      expect(container.read(selectedMissionProvider)?.goal.id, 'g-ev');
      // Status line names the focused task.
      expect(
        tester
            .widget<Text>(
              find.byKey(const ValueKey('overwatch-evidence-jump-status')),
            )
            .data,
        contains('t-ev'),
      );
    },
  );

  testWidgets('tapping a goal ref selects the goal mission', (tester) async {
    final container = await _pump(tester);

    await tester.tap(
      find.byKey(const ValueKey('overwatch-evidence-att:blocked:ev1-1')),
    );
    await tester.pump();

    expect(container.read(selectedProjectProvider), 'alpha');
    expect(container.read(selectedMissionProvider)?.goal.id, 'g-ev');
    expect(
      tester
          .widget<Text>(
            find.byKey(const ValueKey('overwatch-evidence-jump-status')),
          )
          .data,
      contains('g-ev'),
    );
  });

  testWidgets('unknown ref stays inert with a status message', (tester) async {
    final container = await _pump(tester);

    await tester.tap(
      find.byKey(const ValueKey('overwatch-evidence-att:blocked:ev1-2')),
    );
    await tester.pump();

    // No drill selection changed (never a wrong jump).
    expect(container.read(selectedProjectProvider), isNull);
    expect(container.read(selectedMissionProvider), isNull);
    expect(
      tester
          .widget<Text>(
            find.byKey(const ValueKey('overwatch-evidence-jump-status')),
          )
          .data,
      contains('not on this board'),
    );
  });

  testWidgets('evidence ref is a button with a keyboard activation path', (
    tester,
  ) async {
    final handle = tester.ensureSemantics();
    final container = await _pump(tester);

    final ref = find.byKey(
      const ValueKey('overwatch-evidence-att:blocked:ev1-0'),
    );
    expect(ref, findsOneWidget);
    final node = tester.getSemantics(ref);
    final data = node.getSemanticsData();
    expect(data.label, contains('verdict s-ev'));
    expect(node.flagsCollection.isButton, isTrue);
    expect(data.hasAction(SemanticsAction.tap), isTrue);
    handle.dispose();

    Focus.of(
      tester.element(
        find.descendant(of: ref, matching: find.byType(Text)).first,
      ),
    ).requestFocus();
    await tester.pump();
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pump();

    expect(container.read(selectedProjectProvider), 'alpha');
    expect(container.read(selectedMissionProvider)?.goal.id, 'g-ev');
  });
}
