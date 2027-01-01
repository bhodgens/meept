// Leaf 06 attention-pane pins (F6 / T-G2 attention pins, plans/20261218-
// overwatch-tab/06-fe-attention-pane.md): card anatomy + ordering, the
// option->resolve.rpc mapping with journaled strip, and inline-error / ALL
// CLEAR / stale states — driven through the REAL OverwatchNotifier against a
// fake Dio adapter (idiom: test/e2e/overwatch_board_test.dart).
import 'dart:async';
import 'dart:convert';

import 'package:dio/dio.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/overwatch/attention_combined_provider.dart';
import 'package:meept_ui/features/overwatch/attention_pane.dart';
import 'package:meept_ui/features/overwatch/overwatch_provider.dart';
import 'package:meept_ui/providers/providers.dart' show sdkClientProvider;
import 'package:meept_ui/services/sdk_client.dart';

class _AttentionAdapter implements HttpClientAdapter {
  _AttentionAdapter({
    this.failResolve = false,
    this.attentionItems,
    this.claims = const [],
    this.proposals = const [],
  });

  final bool failResolve;
  final List<Map<String, dynamic>>? attentionItems;

  /// Pending memory claims served by the `memory.reviewQueue` bus call the
  /// combined attention queue makes (default empty: the feed-only fixtures
  /// below stay valid).
  final List<Map<String, dynamic>> claims;

  /// Pending reflection proposals served by `/api/v1/reflection/proposals`.
  final List<Map<String, dynamic>> proposals;

  Completer<void>? park;

  /// Bus-call payloads the pane POSTed, in tap order.
  final List<Map<String, dynamic>> resolves = [];

  /// Every other POST path the pane issued (memory claim verdicts,
  /// reflection apply/skip) — the combined queue's side-source seams.
  final List<String> posts = [];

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
    if (park != null) await park!.future;
    if (options.method == 'POST' && path == '/api/v1/bus/call') {
      final data = options.data;
      if (data is Map<String, dynamic> &&
          data['method'] == 'memory.reviewQueue') {
        // Read-only queue call behind the combined attention pane; never a
        // resolve, so it must not land in [resolves].
        return ResponseBody.fromString(
          jsonEncode({
            'result': {'auto_claims': claims, 'total': claims.length},
          }),
          200,
          headers: _jsonHeaders,
        );
      }
      if (data is Map<String, dynamic>) resolves.add(data);
      if (failResolve) {
        throw DioException(
          requestOptions: options,
          response: Response(requestOptions: options, statusCode: 500),
        );
      }
      return ResponseBody.fromString(
        jsonEncode({'ok': true}),
        200,
        headers: _jsonHeaders,
      );
    }
    if (options.method == 'POST') {
      // Side-source verdicts (claim promote/reject, proposal apply/skip).
      posts.add(path);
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
        return {'proposals': proposals};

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
          'items':
              attentionItems ??
              [taskApproval('a', 480), budget('b', 2460), blocked('c', 7200)],
        };
      default:
        return null;
    }
  }

  /// task_approval: resolve.rpc = task.approve, options approve/reject.
  static Map<String, dynamic> taskApproval(String id, int ageSecs) => {
    'id': 'att:task_approval:$id',
    'kind': 'task_approval',
    'project_id': 'alpha',
    'goal_id': 'g-$id',
    'plan_id': 'p-$id',
    'task_id': 't-$id',
    'step_id': 's1',
    'question': 'approve the plan for task $id?',
    'why': 'task t-$id is parked in state awaiting_approval.',
    'options': [
      {'key': 'A', 'label': 'approve'},
      {'key': 'B', 'label': 'reject'},
    ],
    'recommendation': {'key': 'A', 'rationale': 'plan matches the goal scope'},
    'evidence': [
      {'kind': 'verdict', 'ref': 't-$id'},
    ],
    'created_at': '2026-12-18T00:00:00Z',
    'age_secs': ageSecs,
    'resolve': {
      'rpc': 'task.approve',
      'params': {'task_id': 't-$id'},
    },
  };

  /// budget: resolve.rpc = task.cancel, options continue/stop task.
  static Map<String, dynamic> budget(String id, int ageSecs) => {
    'id': 'att:budget:$id',
    'kind': 'budget',
    'project_id': 'alpha',
    'goal_id': 'g-$id',
    'plan_id': 'p-$id',
    'task_id': 't-$id',
    'step_id': '',
    'question': 'task t-$id is over its cost cap — keep it running?',
    'why': 'live in-memory budget snapshot: 12.4000 vs the 10.0000 cap.',
    'options': [
      {'key': 'A', 'label': 'continue'},
      {'key': 'B', 'label': 'stop task'},
    ],
    'recommendation': null,
    'evidence': [
      {'kind': 'journal', 'ref': 't-$id'},
    ],
    'created_at': '2026-12-18T00:00:00Z',
    'age_secs': ageSecs,
    'resolve': {
      'rpc': 'task.cancel',
      'params': {'task_id': 't-$id'},
    },
  };

  /// blocked: read-only item — resolve is null/empty.
  static Map<String, dynamic> blocked(String id, int ageSecs) => {
    'id': 'att:blocked:$id',
    'kind': 'blocked',
    'project_id': 'alpha',
    'goal_id': 'g-$id',
    'plan_id': '',
    'task_id': 't-$id',
    'step_id': 's2',
    'question': 'task t-$id is blocked on a dead dependency?',
    'why': 'step s2 depends on s1, which failed terminally.',
    'options': [
      {'key': 'A', 'label': 'acknowledge'},
      {'key': 'B', 'label': 'cancel task'},
    ],
    'recommendation': null,
    'evidence': [
      {'kind': 'verdict', 'ref': 's1'},
    ],
    'created_at': '2026-12-18T00:00:00Z',
    'age_secs': ageSecs,
    'resolve': {'rpc': '', 'params': <String, dynamic>{}},
  };

  /// Pending memory claim — `memory.reviewQueue` auto_claims[] shape.
  static Map<String, dynamic> claim(String id, DateTime createdAt) => {
    'id': id,
    'content': 'user prefers table tests over mocks ($id)',
    'type': 'preference',
    'category': 'testing',
    'metadata': {'status': 'auto', 'confidence': 0.82},
    'created_at': createdAt.toUtc().toIso8601String(),
  };

  /// Pending reflection proposal — `/api/v1/reflection/proposals` shape.
  static Map<String, dynamic> proposal(String id, DateTime createdAt) => {
    'id': id,
    'type': 'skill_create',
    'target': '.meept/skills/retry-ladder/SKILL.md',
    'change': '# retry ladder',
    'justification': 'the same retry bug recurred three times this week',
    'confidence': 0.7,
    'source': 'turn:s1',
    'status': 'pending',
    'created_at': createdAt.toUtc().toIso8601String(),
  };

  @override
  void close({bool force = false}) {}
}

SdkApiClient _clientWith(_AttentionAdapter adapter) {
  final client = SdkApiClient(host: '127.0.0.1', port: 65432, apiKey: '***');
  client.dio.httpClientAdapter = adapter;
  return client;
}

Future<ProviderContainer> _pumpPane(
  WidgetTester tester,
  _AttentionAdapter adapter,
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
  return container;
}

/// Poll once through the real notifier (runAsync: the fake adapter's Dio
/// futures are REAL-async — see the board test's same-idiom note). The poll's
/// success also kicks the combined queue's side-source load (claims +
/// reflection proposals), so drain that in the same real-async window.
Future<void> _refresh(WidgetTester tester, ProviderContainer c) async {
  await tester.runAsync(() async {
    await c.read(overwatchProvider.notifier).refresh();
    await c.read(attentionSourcesProvider.notifier).load();
  });
  await tester.pump();
}

/// Press an option button via its onPressed (the card list scrolls;
/// coordinate taps can land offscreen). The fire-and-forget resolve POST
/// runs on the REAL event loop — pressing inside runAsync and draining
/// there keeps its continuation out of the fake-async zone (the board
/// test's same-idiom note: fake-zone capture deadlocks Dio futures).
Future<void> _pressOption(WidgetTester tester, String keyId) async {
  final button = tester.widget<OutlinedButton>(find.byKey(ValueKey(keyId)));
  expect(button.onPressed, isNotNull, reason: '$keyId must be live');
  await _drain(tester, () async {
    button.onPressed!();
  });
}

/// Run [action] on the real event loop and drain its futures, then rebuild.
Future<void> _drain(WidgetTester tester, Future<void> Function() action) async {
  await tester.runAsync(() async {
    await action();
    await Future<void>.delayed(const Duration(milliseconds: 100));
  });
  await tester.pump();
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('card list + anatomy (T1)', () {
    testWidgets('one card per item with kind/ref/age/question/why/options', (
      tester,
    ) async {
      final adapter = _AttentionAdapter();
      final container = await _pumpPane(tester, adapter);
      await _refresh(tester, container);

      expect(
        find.byKey(
          const ValueKey('overwatch-attention-card-att:task_approval:a'),
        ),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('overwatch-attention-card-att:budget:b')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('overwatch-attention-card-att:blocked:c')),
        findsOneWidget,
      );
      expect(find.text('approve the plan for task a?'), findsOneWidget);
      // kind tag lowercased + underscores spaced.
      expect(find.text('task approval'), findsOneWidget);
      expect(find.text('budget'), findsWidgets);
      // age formatted from age_secs (480s -> 8m 0s, 7200 -> 2h 0m).
      expect(
        find.byKey(
          const ValueKey('overwatch-attention-age-att:task_approval:a'),
        ),
        findsOneWidget,
      );
      expect(find.text('8m 0s'), findsOneWidget);
      expect(find.text('2h 0m'), findsOneWidget);
      // why line + rec marker + both option buttons render.
      expect(find.textContaining('why: task t-a is parked'), findsOneWidget);
      expect(
        find.byKey(const ValueKey('overwatch-option-att:task_approval:a-A')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('overwatch-option-att:task_approval:a-B')),
        findsOneWidget,
      );
      // header count line.
      expect(find.text('3 open · 0 journaled'), findsOneWidget);
    });

    testWidgets('newest first, read-only blocked kind sinks last', (
      tester,
    ) async {
      final adapter = _AttentionAdapter();
      final container = await _pumpPane(tester, adapter);
      await _refresh(tester, container);

      final cards = tester
          .widgetList<Container>(
            find.byWidgetPredicate(
              (w) =>
                  w is Container &&
                  (w.key as ValueKey<String>?)?.value.startsWith(
                        'overwatch-attention-card-',
                      ) ==
                      true,
            ),
          )
          .map((w) => (w.key as ValueKey<String>).value)
          .toList();
      expect(cards.length, 3);
      expect(cards.last, 'overwatch-attention-card-att:blocked:c');
      // remaining two ordered NEWEST-first (480s before 2460s) — the combined
      // queue's one ordering rule (attention_combined_provider.dart); leaf 06
      // used to sort oldest-first on the feed alone.
      expect(cards[0], 'overwatch-attention-card-att:task_approval:a');
      expect(cards[1], 'overwatch-attention-card-att:budget:b');
    });

    testWidgets('read-only blocked card renders both options disabled', (
      tester,
    ) async {
      final adapter = _AttentionAdapter();
      final container = await _pumpPane(tester, adapter);
      await _refresh(tester, container);

      final acknowledge = tester.widget<OutlinedButton>(
        find.byKey(const ValueKey('overwatch-option-att:blocked:c-A')),
      );
      final cancel = tester.widget<OutlinedButton>(
        find.byKey(const ValueKey('overwatch-option-att:blocked:c-B')),
      );
      expect(acknowledge.onPressed, isNull);
      expect(cancel.onPressed, isNull);
    });
  });

  group('resolve flow (T2)', () {
    testWidgets('tapping the rpc-matching option posts that rpc + params', (
      tester,
    ) async {
      final adapter = _AttentionAdapter();
      final container = await _pumpPane(tester, adapter);
      await _refresh(tester, container);

      await _pressOption(tester, 'overwatch-option-att:task_approval:a-A');

      expect(adapter.resolves, hasLength(1));
      expect(adapter.resolves.first['method'], 'task.approve');
      expect(adapter.resolves.first['params'], {'task_id': 't-a'});
    });

    testWidgets('budget card live option is the one naming task.cancel', (
      tester,
    ) async {
      final adapter = _AttentionAdapter();
      final container = await _pumpPane(tester, adapter);
      await _refresh(tester, container);

      // option A ('continue') does not name the rpc -> disabled.
      final continueBtn = tester.widget<OutlinedButton>(
        find.byKey(const ValueKey('overwatch-option-att:budget:b-A')),
      );
      expect(continueBtn.onPressed, isNull);

      await _pressOption(tester, 'overwatch-option-att:budget:b-B');
      expect(adapter.resolves.first['method'], 'task.cancel');
    });

    testWidgets('resolved card becomes a journaled strip and drops from open', (
      tester,
    ) async {
      final adapter = _AttentionAdapter();
      final container = await _pumpPane(tester, adapter);
      await _refresh(tester, container);

      // Press the live option; the success path re-polls (the item comes
      // back from the feed unchanged), so the journaled set — not the
      // feed — is what keeps it out of the open list. _pressOption + one
      // extra settle flush the real-async POST and re-poll legs.
      await _pressOption(tester, 'overwatch-option-att:task_approval:a-A');
      await _drain(tester, () async {});

      expect(
        find.byKey(
          const ValueKey('overwatch-attention-card-att:task_approval:a'),
        ),
        findsNothing,
      );
      expect(
        find.byKey(const ValueKey('overwatch-journaled-att:task_approval:a')),
        findsOneWidget,
      );
      expect(find.textContaining('journaled: option a'), findsOneWidget);
      expect(find.text('2 open · 1 journaled'), findsOneWidget);
    });
  });

  group('error / all clear / stale (T3)', () {
    testWidgets('failed resolve shows an inline error and keeps the card', (
      tester,
    ) async {
      final adapter = _AttentionAdapter(failResolve: true);
      final container = await _pumpPane(tester, adapter);
      await _refresh(tester, container);

      await _pressOption(tester, 'overwatch-option-att:task_approval:a-A');
      // the failure path also fires a re-poll before the error state lands.
      await _drain(tester, () async {});

      expect(
        find.byKey(
          const ValueKey('overwatch-resolve-error-att:task_approval:a'),
        ),
        findsOneWidget,
      );
      expect(find.textContaining('resolve failed'), findsWidgets);
      // card not lost: options are tappable again.
      expect(
        find.byKey(
          const ValueKey('overwatch-attention-card-att:task_approval:a'),
        ),
        findsOneWidget,
      );
    });

    testWidgets('empty feed -> ALL CLEAR state', (tester) async {
      final adapter = _AttentionAdapter(attentionItems: const []);
      final container = await _pumpPane(tester, adapter);
      await _refresh(tester, container);

      expect(
        find.byKey(const ValueKey('overwatch-attention-allclear')),
        findsOneWidget,
      );
      expect(find.text('all clear'), findsOneWidget);
      expect(find.text('queue drained'), findsOneWidget);
    });

    testWidgets('failed attention leg keeps last cards behind a stale banner', (
      tester,
    ) async {
      // First poll succeeds, then the feed leg fails: OW-C3 keeps the last
      // list and raises stale+error, so the pane must still show the cards.
      final good = _AttentionAdapter();
      final container = await _pumpPane(tester, good);
      await _refresh(tester, container);

      // Swap to a failing feed without rebuilding the widget.
      final failing = _AttentionAdapter();
      container.read(sdkClientProvider).dio.httpClientAdapter =
          _FailingFeedAdapter(failing);
      await _refresh(tester, container);

      expect(
        find.byKey(const ValueKey('overwatch-attention-stale')),
        findsOneWidget,
      );
      expect(find.textContaining('stale:'), findsWidgets);
      expect(
        find.byKey(
          const ValueKey('overwatch-attention-card-att:task_approval:a'),
        ),
        findsOneWidget,
      );
    });

    testWidgets('spinner while the first poll is in flight', (tester) async {
      final adapter = _AttentionAdapter();
      adapter.park = Completer<void>();
      tester.view.physicalSize = const Size(900, 1400);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);
      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWith((_) => _clientWith(adapter)),
        ],
      );
      addTearDown(container.dispose);
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: const MaterialApp(home: Scaffold(body: AttentionPane())),
        ),
      );
      container.read(overwatchProvider.notifier).refresh();
      await tester.pump();

      expect(
        find.byKey(const ValueKey('overwatch-attention-loading')),
        findsOneWidget,
      );

      adapter.park!.complete();
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 100));
      expect(
        find.byKey(const ValueKey('overwatch-attention-loading')),
        findsNothing,
      );
      // The landed poll kicks the side-source load in this fake zone; advance
      // the clock so its dio legs settle instead of leaving timers at
      // teardown.
      await tester.pump(const Duration(milliseconds: 300));
      await tester.pump(const Duration(milliseconds: 300));
    });
  });

  group('combined queue: memory + reflection (one list)', () {
    testWidgets('claims and proposals join the feed, newest first, with '
        'origin chips and their own verbs', (tester) async {
      final now = DateTime.now();
      final adapter = _AttentionAdapter(
        claims: [
          _AttentionAdapter.claim(
            'mc1',
            now.subtract(const Duration(minutes: 2)),
          ),
        ],
        proposals: [
          _AttentionAdapter.proposal(
            'rp1',
            now.subtract(const Duration(minutes: 5)),
          ),
        ],
      );
      final container = await _pumpPane(tester, adapter);
      await _refresh(tester, container);

      // Every origin renders through the same card anatomy.
      expect(
        find.byKey(const ValueKey('overwatch-attention-card-memory:mc1')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('overwatch-attention-card-reflection:rp1')),
        findsOneWidget,
      );
      // Origin chip + the source's own kind chip on each side-source card.
      expect(
        tester
            .widget<Text>(
              find.byKey(
                const ValueKey('overwatch-attention-origin-memory:mc1'),
              ),
            )
            .data,
        'memory',
      );
      expect(
        tester
            .widget<Text>(
              find.byKey(const ValueKey('overwatch-attention-kind-memory:mc1')),
            )
            .data,
        'memory claim',
      );
      expect(
        tester
            .widget<Text>(
              find.byKey(
                const ValueKey('overwatch-attention-origin-reflection:rp1'),
              ),
            )
            .data,
        'reflection',
      );
      expect(
        tester
            .widget<Text>(
              find.byKey(
                const ValueKey('overwatch-attention-kind-reflection:rp1'),
              ),
            )
            .data,
        'reflection skill create',
      );
      // One ordered list: claim (2m) -> proposal (5m) -> feed a (8m) ->
      // feed b (41m) -> blocked c read-only last (2h).
      final cards = tester
          .widgetList<Container>(
            find.byWidgetPredicate(
              (w) =>
                  w is Container &&
                  (w.key as ValueKey<String>?)?.value.startsWith(
                        'overwatch-attention-card-',
                      ) ==
                      true,
            ),
          )
          .map((w) => (w.key as ValueKey<String>).value)
          .toList();
      expect(cards, [
        'overwatch-attention-card-memory:mc1',
        'overwatch-attention-card-reflection:rp1',
        'overwatch-attention-card-att:task_approval:a',
        'overwatch-attention-card-att:budget:b',
        'overwatch-attention-card-att:blocked:c',
      ]);
      // Header: total open split by origin.
      expect(
        find.text('5 open · 0 journaled · 1 memory · 1 reflection'),
        findsOneWidget,
      );
      // Only the verbs each feature owns — no invented promote/reject pair.
      expect(
        find.byKey(const ValueKey('overwatch-option-memory:mc1-promote')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('overwatch-option-memory:mc1-reject')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('overwatch-option-reflection:rp1-apply')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('overwatch-option-reflection:rp1-skip')),
        findsOneWidget,
      );
    });

    testWidgets('a reflection proposal resolves through the reflection verb, '
        'never through resolveAttention', (tester) async {
      final adapter = _AttentionAdapter(
        proposals: [
          _AttentionAdapter.proposal(
            'rp1',
            DateTime.now().subtract(const Duration(minutes: 5)),
          ),
        ],
      );
      final container = await _pumpPane(tester, adapter);
      await _refresh(tester, container);

      await _pressOption(tester, 'overwatch-option-reflection:rp1-apply');
      await _drain(tester, () async {});

      // The reflection seam, not the attention bus call.
      expect(adapter.posts, ['/api/v1/reflection/proposals/rp1/apply']);
      expect(adapter.resolves, isEmpty);
      expect(
        find.byKey(const ValueKey('overwatch-journaled-reflection:rp1')),
        findsOneWidget,
      );
      expect(find.textContaining('journaled: option apply'), findsOneWidget);
    });

    testWidgets('a memory claim resolves through the review verbs, never '
        'through resolveAttention', (tester) async {
      final adapter = _AttentionAdapter(
        claims: [
          _AttentionAdapter.claim(
            'mc1',
            DateTime.now().subtract(const Duration(minutes: 2)),
          ),
        ],
      );
      final container = await _pumpPane(tester, adapter);
      await _refresh(tester, container);

      await _pressOption(tester, 'overwatch-option-memory:mc1-reject');
      await _drain(tester, () async {});

      expect(adapter.posts, ['/api/v1/memory/claims/mc1/reject']);
      expect(adapter.resolves, isEmpty);
      expect(
        find.byKey(const ValueKey('overwatch-journaled-memory:mc1')),
        findsOneWidget,
      );
    });
  });
}

/// Adapter that serves everything from [delegate] except the feed leg.
class _FailingFeedAdapter implements HttpClientAdapter {
  _FailingFeedAdapter(this.delegate);

  final _AttentionAdapter delegate;

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<List<int>>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    if (options.uri.path == '/api/v1/attention') {
      throw DioException(
        requestOptions: options,
        response: Response(requestOptions: options, statusCode: 500),
      );
    }
    return delegate.fetch(options, requestStream, cancelFuture);
  }

  @override
  void close({bool force = false}) {}
}
