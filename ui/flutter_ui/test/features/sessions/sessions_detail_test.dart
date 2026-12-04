import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/sessions/sessions_detail.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';

/// Stub [SdkApiClient] that returns canned [Session] JSON for `getSession`
/// and empty arrays for the related-item endpoints.
///
/// Subclasses override the endpoint methods directly so no network call is
/// made; the base constructor's host/port are unused but required.
class _StubClient extends SdkApiClient {
  final Map<String, Session> sessions;

  /// Canned dispatch-trace payloads keyed by session id (D-2 trace
  /// panel): a session present here answers its route with these rows.
  final Map<String, List<Map<String, dynamic>>> traces;

  _StubClient(this.sessions, {this.traces = const {}})
    : super(host: 'localhost', port: 8081);

  @override
  Future<Map<String, dynamic>> getSession(String id) async {
    final s = sessions[id];
    if (s == null) throw Exception('session not found: $id');
    return s.toJson();
  }

  @override
  Future<List<Map<String, dynamic>>> listTasks({String? sessionId}) async => [];

  @override
  Future<List<Map<String, dynamic>>> listPlansBySession(String sessionId) =>
      Future.value([]);

  @override
  Future<List<Map<String, dynamic>>> listPlans({
    String? projectId,
    int limit = 50,
  }) => Future.value([]);

  @override
  Future<Map<String, dynamic>> getDispatchTrace(String sessionId) async {
    final rows = traces[sessionId];
    if (rows == null) throw Exception('no trace recorded for $sessionId');
    return {'entries': rows, 'count': rows.length};
  }
}

void main() {
  group('SessionsDetailPane sessionDetailFamily wiring', () {
    testWidgets('when sessionId provided, pane consumes sessionDetailFamily '
        'and replaces fallback once cache resolves', (tester) async {
      final fallback = Session(
        id: 's1',
        title: 'fallback-title',
        createdAt: DateTime(2025, 1, 1),
      );
      final fresh = Session(
        id: 's1',
        title: 'fresh-from-cache',
        createdAt: DateTime(2025, 1, 2),
      );
      final client = _StubClient({'s1': fresh});

      await tester.pumpWidget(
        ProviderScope(
          overrides: [sdkClientProvider.overrideWithValue(client)],
          child: MaterialApp(
            home: Scaffold(
              body: Row(
                children: [
                  Expanded(
                    child: SessionsDetailPane(
                      session: fallback,
                      sessionId: 's1',
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
      );

      // After the family resolves: the cached title replaces the fallback.
      // We don't assert the intermediate loading state because the stub's
      // async getSession may resolve synchronously before the first frame.
      await tester.pumpAndSettle();
      expect(find.textContaining('fresh-from-cache'), findsWidgets);
      // The fallback title must NOT be visible — proves the family was consumed.
      expect(find.textContaining('fallback-title'), findsNothing);
    });

    testWidgets('without sessionId, pane uses the passed session directly', (
      tester,
    ) async {
      final session = Session(
        id: 's2',
        title: 'direct-session',
        createdAt: DateTime(2025, 1, 1),
      );
      final client = _StubClient({});

      await tester.pumpWidget(
        ProviderScope(
          overrides: [sdkClientProvider.overrideWithValue(client)],
          child: MaterialApp(
            home: Scaffold(
              body: Row(
                children: [
                  Expanded(child: SessionsDetailPane(session: session)),
                ],
              ),
            ),
          ),
        ),
      );

      await tester.pumpAndSettle();
      expect(find.textContaining('direct-session'), findsWidgets);
    });
  });

  group(
    'SessionsDetailPane dispatch trace panel (09-cli-affordances task 6 GUI slice, D-2)',
    () {
      Session paneSession(String id) => Session(
        id: id,
        title: 'trace-session',
        createdAt: DateTime(2025, 1, 1),
      );

      testWidgets(
        'show trace fetches the C5 route and renders the routing evidence',
        (tester) async {
          final client = _StubClient(
            const {},
            traces: {
              's-trace': [
                {
                  'session_id': 's-trace',
                  'turn_id': 'turn-1',
                  'input_summary': 'dispatch the quartz work',
                  'intent_type': 'code',
                  'agent_id': 'executor',
                  'confidence': 0.95,
                  'classifier_method': 'llm',
                  'handler_case': 'task_dispatch',
                  'task_id': 'task-42',
                },
              ],
            },
          );

          await tester.pumpWidget(
            ProviderScope(
              overrides: [sdkClientProvider.overrideWithValue(client)],
              child: MaterialApp(
                home: Scaffold(
                  body: Row(
                    children: [
                      Expanded(
                        child: SessionsDetailPane(
                          session: paneSession('s-trace'),
                        ),
                      ),
                    ],
                  ),
                ),
              ),
            ),
          );
          await tester.pumpAndSettle();

          // The affordance exists in the pane (sessions_detail had zero trace
          // references before the D-2 wiring).
          expect(find.text('dispatch trace'), findsOneWidget);
          await tester.tap(find.text('show trace'));
          await tester.pumpAndSettle();

          // The frozen C5 row fields render.
          expect(find.textContaining('dispatch the quartz work'), findsWidgets);
          expect(find.textContaining('task_dispatch'), findsWidgets);
          expect(find.textContaining('code'), findsWidgets);
        },
      );

      testWidgets(
        'an unreachable trace renders the inline degraded row, never invented evidence',
        (tester) async {
          final client = _StubClient(const {}); // no traces: route throws

          await tester.pumpWidget(
            ProviderScope(
              overrides: [sdkClientProvider.overrideWithValue(client)],
              child: MaterialApp(
                home: Scaffold(
                  body: Row(
                    children: [
                      Expanded(
                        child: SessionsDetailPane(
                          session: paneSession('s-none'),
                        ),
                      ),
                    ],
                  ),
                ),
              ),
            ),
          );
          await tester.pumpAndSettle();

          await tester.tap(find.text('show trace'));
          await tester.pumpAndSettle();

          expect(find.text('dispatch trace unavailable'), findsOneWidget);
          // No fabricated rows.
          expect(find.textContaining('intent:'), findsNothing);
        },
      );

      testWidgets('switching sessions drops the stale trace rows', (
        tester,
      ) async {
        final client = _StubClient(
          const {},
          traces: {
            's-a': [
              {
                'session_id': 's-a',
                'turn_id': 'turn-a',
                'input_summary': 'session a evidence',
                'intent_type': 'code',
                'classifier_method': 'llm',
                'handler_case': 'task_dispatch',
              },
            ],
          },
        );

        await tester.pumpWidget(
          ProviderScope(
            overrides: [sdkClientProvider.overrideWithValue(client)],
            child: MaterialApp(
              home: Scaffold(
                body: Row(
                  children: [
                    Expanded(
                      child: SessionsDetailPane(session: paneSession('s-a')),
                    ),
                  ],
                ),
              ),
            ),
          ),
        );
        await tester.pumpAndSettle();
        await tester.tap(find.text('show trace'));
        await tester.pumpAndSettle();
        expect(find.textContaining('session a evidence'), findsWidgets);

        // didUpdateWidget with a different session must clear the rows
        // (the previously-selected session's routing evidence never leaks).
        await tester.pumpWidget(
          ProviderScope(
            overrides: [sdkClientProvider.overrideWithValue(client)],
            child: MaterialApp(
              home: Scaffold(
                body: Row(
                  children: [
                    Expanded(
                      child: SessionsDetailPane(session: paneSession('s-b')),
                    ),
                  ],
                ),
              ),
            ),
          ),
        );
        await tester.pumpAndSettle();
        expect(find.textContaining('session a evidence'), findsNothing);
        expect(find.text('show trace'), findsOneWidget);
      });

      testWidgets(
        'bughunt C-3: fetch A resolving AFTER the switch must not touch session B pane',
        (tester) async {
          // Deferred-completion stubs: BOTH fetches park on Completers the
          // test controls, so A's response can resolve while B's pane is
          // EXPANDED and LOADING - the observable in-flight window the C-3
          // generation guard exists for (the stale apply would otherwise
          // clear B's loading row and paint A's routing evidence).
          final pendingA = Completer<Map<String, dynamic>>();
          final pendingB = Completer<Map<String, dynamic>>();
          final controlled = _DeferredTraceClient(
            traces: {
              's-b': [
                {
                  'session_id': 's-b',
                  'turn_id': 'turn-b',
                  'input_summary': 'session b evidence',
                  'intent_type': 'code',
                  'classifier_method': 'llm',
                  'handler_case': 'task_dispatch',
                },
              ],
            },
          );
          controlled.deferred['s-a'] = () => pendingA.future;
          controlled.deferred['s-b'] = () => pendingB.future;

          Future<void> pumpControlledPane(String id) async {
            await tester.pumpWidget(
              ProviderScope(
                overrides: [sdkClientProvider.overrideWithValue(controlled)],
                child: MaterialApp(
                  home: Scaffold(
                    body: Row(
                      children: [
                        Expanded(
                          child: SessionsDetailPane(session: paneSession(id)),
                        ),
                      ],
                    ),
                  ),
                ),
              ),
            );
            await tester.pumpAndSettle();
          }

          // Session A: expand the trace - the fetch starts and parks.
          await pumpControlledPane('s-a');
          await tester.tap(find.text('show trace'));
          await tester.pump(); // run the fetch up to its await
          expect(find.text('loading dispatch trace...'), findsOneWidget);

          // Switch to session B: the synchronous reset runs while A's
          // fetch is still parked.
          await pumpControlledPane('s-b');
          expect(find.textContaining('session a evidence'), findsNothing);

          // Expand B's trace: its own fetch starts and parks too. The
          // pane now shows the loading row (observable state the stale
          // apply would clobber).
          await tester.tap(find.text('show trace'));
          await tester.pump();
          expect(find.text('loading dispatch trace...'), findsOneWidget);

          // NOW A's fetch resolves: the generation guard must discard the
          // stale result - B's pane stays loading, never paints A's rows.
          pendingA.complete({
            'entries': [
              {
                'session_id': 's-a',
                'turn_id': 'turn-a',
                'input_summary': 'session a evidence',
                'intent_type': 'code',
                'classifier_method': 'llm',
                'handler_case': 'task_dispatch',
              },
            ],
            'count': 1,
          });
          await tester.pumpAndSettle();

          expect(
            find.textContaining('session a evidence'),
            findsNothing,
            reason:
                'the in-flight session-A fetch resolved while session-B '
                'pane was loading; the generation guard must discard it (C-3)',
          );
          expect(
            find.text('loading dispatch trace...'),
            findsOneWidget,
            reason: 'the stale apply must not clear B fetch loading state',
          );

          // B's own fetch then resolves and renders normally - the guard
          // discards only the stale generation, not the pane itself.
          pendingB.complete({
            'entries': [
              {
                'session_id': 's-b',
                'turn_id': 'turn-b',
                'input_summary': 'session b evidence',
                'intent_type': 'code',
                'classifier_method': 'llm',
                'handler_case': 'task_dispatch',
              },
            ],
            'count': 1,
          });
          await tester.pumpAndSettle();
          expect(find.textContaining('session b evidence'), findsWidgets);
        },
      );
    },
  );
}

/// C-3 test double: session ids registered in [deferred] park their
/// fetch on the test-controlled future factory; every other id answers
/// from the canned [traces] immediately.
class _DeferredTraceClient extends _StubClient {
  _DeferredTraceClient({super.traces}) : super(const {});

  final Map<String, Future<Map<String, dynamic>> Function()> deferred = {};

  @override
  Future<Map<String, dynamic>> getDispatchTrace(String sessionId) {
    final factory = deferred[sessionId];
    if (factory != null) return factory();
    return super.getDispatchTrace(sessionId);
  }
}
