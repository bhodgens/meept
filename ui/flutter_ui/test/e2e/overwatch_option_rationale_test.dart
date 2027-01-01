// Issue #288 pin: decision options carry the server's one-line pro/con
// rationale and render it as a muted second line per option row.
//
// Driven through the REAL OverwatchNotifier against a fake Dio adapter
// (idiom: test/e2e/overwatch_attention_test.dart). Covers:
//   - AttentionOption.fromJson parses the additive `rationale` key and
//     defaults to '' on older payloads (backward shape tolerance);
//   - a rationale-bearing option renders its rationale text (its own
//     ValueKey row) under the label;
//   - a rationale-less option keeps the label-only row (no invented text).
// Colors ride the OverwatchColors getters only — the no-hex gate stays
// green by construction.
import 'dart:async';
import 'dart:convert';

import 'package:dio/dio.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/overwatch/attention_pane.dart';
import 'package:meept_ui/features/overwatch/overwatch_models.dart';
import 'package:meept_ui/features/overwatch/overwatch_provider.dart';
import 'package:meept_ui/providers/providers.dart' show sdkClientProvider;
import 'package:meept_ui/services/sdk_client.dart';

class _RationaleAdapter implements HttpClientAdapter {
  _RationaleAdapter();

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
          'missions': const <Map<String, dynamic>>[],
          'attention': const <Map<String, dynamic>>[],
        };
      case '/api/v1/attention':
        return {
          'items': [
            // Option A carries the #288 rationale; option B is the
            // legacy label-only shape (no rationale key at all).
            {
              'id': 'att:task_approval:r1',
              'kind': 'task_approval',
              'project_id': 'alpha',
              'goal_id': 'g-r1',
              'plan_id': 'p-r1',
              'task_id': 't-r1',
              'step_id': '',
              'question': 'approve the plan for task r1?',
              'why': 'task t-r1 is parked in state awaiting_approval.',
              'options': [
                {
                  'key': 'A',
                  'label': 'approve',
                  'rationale':
                      'plan matches the goal scope; executing now keeps the mission on schedule',
                },
                {'key': 'B', 'label': 'reject'},
              ],
              'recommendation': {
                'key': 'A',
                'rationale': 'plan matches the goal scope',
              },
              'evidence': const <Map<String, dynamic>>[],
              'created_at': '2026-12-18T00:00:00Z',
              'age_secs': 120,
              'resolve': {
                'rpc': 'task.approve',
                'params': {'task_id': 't-r1'},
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

SdkApiClient _clientWith(_RationaleAdapter adapter) {
  final client = SdkApiClient(host: '127.0.0.1', port: 65432);
  client.dio.httpClientAdapter = adapter;
  return client;
}

Future<ProviderContainer> _pumpPane(
  WidgetTester tester,
  _RationaleAdapter adapter,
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

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('#288 option rationale model', () {
    test('fromJson parses the additive rationale key', () {
      final opt = AttentionOption.fromJson({
        'key': 'A',
        'label': 'approve',
        'rationale': 'plan matches the goal scope',
      });
      expect(opt.key, 'A');
      expect(opt.label, 'approve');
      expect(opt.rationale, 'plan matches the goal scope');
    });

    test('older payloads without the key parse as empty string', () {
      final opt = AttentionOption.fromJson({'key': 'B', 'label': 'reject'});
      expect(opt.rationale, isEmpty);
    });

    test('toJson omits the rationale when empty, carries it when set', () {
      expect(const AttentionOption(key: 'B', label: 'reject').toJson(), {
        'key': 'B',
        'label': 'reject',
      });
      expect(
        const AttentionOption(
          key: 'A',
          label: 'approve',
          rationale: 'why',
        ).toJson(),
        {'key': 'A', 'label': 'approve', 'rationale': 'why'},
      );
    });
  });

  group('#288 option rationale render', () {
    testWidgets(
      'rationale-bearing option renders the muted pro/con line under the label',
      (tester) async {
        final adapter = _RationaleAdapter();
        await _pumpPane(tester, adapter);

        // The rationale text renders (muted second line, keyed row).
        expect(
          find.byKey(
            const ValueKey('overwatch-option-rationale-att:task_approval:r1-A'),
          ),
          findsOneWidget,
        );
        expect(
          find.text(
            'plan matches the goal scope; executing now keeps the mission on schedule',
          ),
          findsOneWidget,
        );
        // The label row still renders above it.
        expect(find.text('approve'), findsOneWidget);
      },
    );

    testWidgets(
      'rationale-less option keeps the label-only row (no invented line)',
      (tester) async {
        final adapter = _RationaleAdapter();
        await _pumpPane(tester, adapter);

        expect(
          find.byKey(
            const ValueKey('overwatch-option-rationale-att:task_approval:r1-B'),
          ),
          findsNothing,
        );
        expect(find.text('reject'), findsOneWidget);
      },
    );
  });
}
