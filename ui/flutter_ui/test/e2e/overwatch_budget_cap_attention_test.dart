// Issue #290 resolve wiring pin: a live budget_cap attention card renders
// with its three options live (A rides the feed's goal.budget_continue
// envelope, the resolve action posts agents.goals.set_budget_cap with the
// raised cap, C seams goal.pause), and a tap actually dispatches.
//
// Widget test over AttentionPane with a dio adapter fixture — same idiom
// as overwatch_budget_continue_test.dart (#292).
import 'dart:async';
import 'dart:convert';

import 'package:dio/dio.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/overwatch/attention_pane.dart';
import 'package:meept_ui/features/overwatch/overwatch_provider.dart';
import 'package:meept_ui/providers/providers.dart' show sdkClientProvider;
import 'package:meept_ui/services/sdk_client.dart';

class _CapAdapter implements HttpClientAdapter {
  /// Bus-call payloads POSTed, in tap order.
  final List<Map<String, dynamic>> calls = [];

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
        // Read-only queue call behind the combined attention pane — never a
        // resolve, so it must not land in [calls].
        return ResponseBody.fromString(
          jsonEncode({
            'result': {'auto_claims': <Map<String, dynamic>>[], 'total': 0},
          }),
          200,
          headers: _jsonHeaders,
        );
      }
      if (data is Map<String, dynamic>) calls.add(data);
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
                'id': 'g-290',
                'employee_id': 'forge',
                'state': 'active',
                'objective': 'budget cap fixture',
                'autonomy_tier': 2,
                'health': 'ok',
                'max_rounds': 5,
                'rounds_started': 2,
              },
              'plans': const <Map<String, dynamic>>[],
              'tasks': const <Map<String, dynamic>>[],
              'rollup': {
                'cost_usd': 25.0,
                'tokens_sent': 100,
                'tokens_recv': 50,
                'calls': 2,
                'errors': 0,
              },
              'asks': 1,
            },
          ],
          'attention': const <Map<String, dynamic>>[],
        };
      case '/api/v1/attention':
        return {
          'items': [
            {
              'id': 'att:budget_cap:g-290',
              'kind': 'budget_cap',
              'project_id': 'alpha',
              'goal_id': 'g-290',
              'plan_id': 'p-1',
              'task_id': '',
              'step_id': '',
              'question':
                  'Goal g-290 has spent \$25.00 of its \$20.00 budget cap — continue, raise the cap, or stop?',
              'why': 'the recorded spend crossed the budget cap set on it',
              'options': [
                {
                  'key': 'A',
                  'label': 'continue (raise the per-task cap)',
                  'rationale':
                      'raises the per-task cost cap (2x current) and resumes the goal through goal.budget_continue',
                  'resolve': {
                    'rpc': 'goal.budget_continue',
                    'params': {
                      'goal_id': 'g-290',
                      'task_id': '',
                      'new_cap_usd': 40.0,
                      'reason':
                          'operator continue from the overwatch budget-cap trip',
                    },
                  },
                },
                {
                  'key': 'B',
                  'label': 'raise the goal budget cap',
                  'rationale':
                      'sets a new per-goal cap through agents.goals.set_budget_cap; the trip re-arms and stays quiet until the new cap is crossed',
                },
                {
                  'key': 'C',
                  'label': 'stop the goal',
                  'rationale':
                      'pauses the goal through goal.pause; spend freezes at the recorded total',
                },
              ],
              'recommendation': {
                'key': 'B',
                'rationale':
                    'raising the per-goal cap keeps the mission running under a bound you choose; the trip re-arms on the new cap',
              },
              'evidence': [
                {'kind': 'journal', 'ref': 'g-290'},
              ],
              'created_at': '2026-12-23T00:00:00Z',
              'age_secs': 30,
              'resolve': {
                'rpc': 'agents.goals.set_budget_cap',
                'params': {'id': 'g-290', 'budget_cap_usd': 40.0},
              },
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

SdkApiClient _clientWith(_CapAdapter adapter) {
  final client = SdkApiClient(host: '127.0.0.1', port: 65432);
  client.dio.httpClientAdapter = adapter;
  return client;
}

Future<ProviderContainer> _pump(
  WidgetTester tester,
  _CapAdapter adapter,
) async {
  tester.view.physicalSize = const Size(900, 1400);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  final container = ProviderContainer(
    overrides: [sdkClientProvider.overrideWith((_) => _clientWith(adapter))],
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

/// Press a live OutlinedButton via onPressed and drain its real-async
/// futures (the board/attention test idiom).
Future<void> _press(WidgetTester tester, Key key) async {
  final button = tester.widget<OutlinedButton>(find.byKey(key));
  expect(button.onPressed, isNotNull, reason: '$key must be live');
  await tester.runAsync(() async {
    button.onPressed!();
    await Future<void>.delayed(const Duration(milliseconds: 100));
  });
  await tester.pump();
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  testWidgets('budget_cap card renders all three options live', (tester) async {
    final adapter = _CapAdapter();
    await _pump(tester, adapter);

    expect(
      find.byKey(
        const ValueKey('overwatch-attention-card-att:budget_cap:g-290'),
      ),
      findsOneWidget,
    );
    // The kind tag renders (never an unknown-kind fall-through).
    expect(find.text('budget cap'), findsOneWidget);
    // The item's resolve (agents.goals.set_budget_cap) makes the resolve
    // option live; A carries its own envelope; C seams goal.pause.
    for (final opt in ['A', 'B', 'C']) {
      final button = tester.widget<OutlinedButton>(
        find.byKey(ValueKey('overwatch-option-att:budget_cap:g-290-$opt')),
      );
      expect(button.onPressed, isNotNull, reason: 'option $opt must be live');
    }
    // The recommendation marker rides the existing rendering.
    expect(
      find.byKey(
        const ValueKey('overwatch-attention-rec-att:budget_cap:g-290'),
      ),
      findsOneWidget,
    );
  });

  testWidgets('tapping the resolve option posts agents.goals.set_budget_cap '
      'with the raised cap', (tester) async {
    final adapter = _CapAdapter();
    await _pump(tester, adapter);

    await _press(
      tester,
      const ValueKey('overwatch-option-att:budget_cap:g-290-B'),
    );

    expect(adapter.calls, hasLength(1));
    final call = adapter.calls.first;
    expect(call['method'], 'agents.goals.set_budget_cap');
    final params = call['params'] as Map<String, dynamic>;
    expect(params['id'], 'g-290');
    // The raised cap from the feed's resolve envelope (2x the old cap).
    expect((params['budget_cap_usd'] as num).toDouble(), closeTo(40.0, 1e-9));
  });

  testWidgets('tapping option A posts the feed goal.budget_continue envelope', (
    tester,
  ) async {
    final adapter = _CapAdapter();
    await _pump(tester, adapter);

    await _press(
      tester,
      const ValueKey('overwatch-option-att:budget_cap:g-290-A'),
    );

    expect(adapter.calls, hasLength(1));
    expect(adapter.calls.first['method'], 'goal.budget_continue');
    final params = adapter.calls.first['params'] as Map<String, dynamic>;
    expect(params['goal_id'], 'g-290');
    expect((params['new_cap_usd'] as num).toDouble(), closeTo(40.0, 1e-9));
  });

  testWidgets('tapping option C posts goal.pause with the goal_id', (
    tester,
  ) async {
    final adapter = _CapAdapter();
    await _pump(tester, adapter);

    await _press(
      tester,
      const ValueKey('overwatch-option-att:budget_cap:g-290-C'),
    );

    expect(adapter.calls, hasLength(1));
    expect(adapter.calls.first['method'], 'goal.pause');
    expect(adapter.calls.first['params'], {'goal_id': 'g-290'});
  });
}
