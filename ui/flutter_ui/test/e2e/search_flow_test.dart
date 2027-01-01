// E2E search tier (#533 / #530): real SearchPanel + real SdkApiClient against
// the in-process StubDaemon, whose POST /api/v1/search and
// POST /api/v1/search/semantic handlers mirror SearchService's wire shapes
// (internal/services/search_service.go): results carry `type`, `id`,
// `title`, `snippet`, `relevance` (plus `session_id` on message rows); the
// keyword envelope is {results, count}; the semantic envelope carries
// {results, mode, err}.
//
// Flow pinned here: type query -> semantic results render -> tapping a
// session result fetches the session and navigates to the chat route with
// that session active. Also pins the #530 contract that GUI searches omit
// the daemon `mode` parameter.
//
// DO NOT import from production code — test/e2e only.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'package:meept_ui/features/search/search_panel.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/websocket_service.dart';

import 'stub_daemon.dart';
import '../mocks/fake_tts_notifier.dart';

/// Dead WebSocket: the search-to-session flow only checks that the chat
/// provider is constructed; a silent socket keeps the e2e tier free of the
/// real reconnect/timer loop (covered by gui_flows_test.dart).
class _NoopWebSocket extends WebSocketService {
  _NoopWebSocket(String host, int port)
    : super(host: host, port: port, apiKey: 'e2e-stub-key', scheme: 'ws');

  @override
  Future<void> connect({String? path}) async {}

  @override
  void disconnect() {}

  @override
  void send(Map<String, dynamic> message) {}

  @override
  bool get isConnected => false;
}

const _sessionRow = <String, dynamic>{
  'id': 'e2e-session-1',
  'name': 'e2e session',
  'description': 'e2e search hit session',
  'conversation_id': 'conv-e2e-1',
  'created_at': '2026-12-27T09:00:00Z',
  'archived': false,
  'project_id': 'proj-e2e',
  'project_path': '/tmp/proj-e2e',
};

Future<
  ({ProviderContainer container, GoRouter router, void Function() dispose})
>
_pumpSearchFlow(WidgetTester tester, StubDaemon daemon) async {
  final uri = Uri.parse(daemon.baseUrl);
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWith(
        (ref) => SdkApiClient(
          host: uri.host,
          port: uri.port,
          apiKey: 'e2e-stub-key',
          scheme: 'http',
        ),
      ),
      websocketProvider.overrideWith(
        (ref) => _NoopWebSocket(uri.host, uri.port),
      ),
      ttsProvider.overrideWith((ref) => FakeTtsNotifier()),
    ],
  );
  final router = GoRouter(
    initialLocation: '/tools/search',
    routes: [
      GoRoute(
        path: '/tools/search',
        builder: (context, state) => const Scaffold(body: SearchPanel()),
      ),
      GoRoute(
        path: '/',
        builder: (context, state) => Scaffold(
          body: Consumer(
            builder: (context, ref, _) {
              final session = ref.watch(activeSessionProvider);
              return Text(
                'active session: ${session?.id ?? 'none'}',
                key: const ValueKey('chat-route'),
              );
            },
          ),
        ),
      ),
    ],
  );
  var disposed = false;
  void dispose() {
    if (disposed) return;
    disposed = true;
    container.dispose();
    router.dispose();
  }

  addTearDown(dispose);

  tester.view.physicalSize = const Size(1600, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp.router(routerConfig: router),
    ),
  );
  await tester.pump(const Duration(milliseconds: 50));
  return (container: container, router: router, dispose: dispose);
}

/// Let real HTTP replies land and the tree rebuild until [condition] holds.
Future<void> _waitFor(
  WidgetTester tester,
  bool Function() condition, {
  Duration timeout = const Duration(seconds: 10),
}) async {
  final deadline = DateTime.now().add(timeout);
  while (DateTime.now().isBefore(deadline)) {
    if (condition()) return;
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 25)),
    );
    await tester.pump(const Duration(milliseconds: 20));
  }
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  group('search wire shapes (StubDaemon mirrors SearchService)', () {
    test(
      'typed client models decode search responses; mode is opt-in',
      () async {
        final daemon = await StubDaemon.start();
        addTearDown(daemon.dispose);
        final client = SdkApiClient(
          host: '127.0.0.1',
          port: daemon.port,
          apiKey: 'e2e-stub-key',
          scheme: 'http',
        );
        addTearDown(client.dispose);

        daemon.enqueueSearchResults(const [
          {
            'type': 'session',
            'id': 'e2e-session-1',
            'title': 'e2e search hit',
            'snippet': 'match snippet',
            'relevance': 0.9,
          },
          {
            'type': 'message',
            'id': 'e2e-session-1:42',
            'title': 'assistant',
            'snippet': 'message snippet',
            'relevance': 0.7,
            'session_id': 'e2e-session-1',
          },
        ], semanticMode: 'semantic');

        final semantic = await client.searchSemantic(
          query: 'e2e',
          scope: SearchScope.all,
        );
        expect(semantic.mode, 'semantic');
        expect(semantic.err, '');
        expect(semantic.results, hasLength(2));
        expect(semantic.results.first.type, SearchResultType.session);
        expect(semantic.results.first.title, 'e2e search hit');
        expect(semantic.results.first.sessionId, isEmpty);
        expect(semantic.results.last.type, SearchResultType.message);
        expect(semantic.results.last.id, 'e2e-session-1:42');
        // #531 TH-3: the message row's `session_id` wire key must land in
        // SearchResultItem.sessionId (pre-fix it decoded as empty).
        expect(semantic.results.last.sessionId, 'e2e-session-1');
        expect(daemon.searchSemanticBodies.single['query'], 'e2e');
        expect(daemon.searchSemanticBodies.single['scope'], '');
        expect(daemon.searchSemanticBodies.single['limit'], 20);
        expect(daemon.searchSemanticBodies.single.containsKey('mode'), isFalse);

        // Keyword route filters by scope server-side and decodes typed rows.
        final keyword = await client.searchWithScope(
          query: 'e2e',
          scope: SearchScope.sessions,
        );
        expect(keyword.results, hasLength(1));
        expect(keyword.results.single.type, SearchResultType.session);
        expect(daemon.searchKeywordBodies.single['scope'], 'sessions');
        expect(daemon.searchKeywordBodies.single.containsKey('mode'), isFalse);

        // All-scope keyword search returns the message row too; its session
        // link must decode from the wire `session_id` key (#531 TH-3).
        final keywordAll = await client.searchWithScope(query: 'e2e');
        expect(keywordAll.results, hasLength(2));
        final keywordMessage = keywordAll.results.firstWhere(
          (r) => r.type == SearchResultType.message,
        );
        expect(keywordMessage.id, 'e2e-session-1:42');
        expect(keywordMessage.sessionId, 'e2e-session-1');

        // The API still forwards `mode` when a caller explicitly asks for it
        // (substring FTS5 trigram); the GUI never does (see widget tests).
        final substring = await client.searchWithScope(
          query: 'e2e',
          mode: 'substring',
        );
        expect(substring.results, hasLength(2));
        expect(daemon.searchKeywordBodies.last['mode'], 'substring');
      },
    );
  });

  group('search panel e2e flow', () {
    late StubDaemon daemon;

    setUp(() async {
      daemon = await StubDaemon.start();
      daemon.enqueueSessionList([_sessionRow]);
    });

    tearDown(() async {
      await daemon.dispose();
    });

    testWidgets('query -> results render -> result tap navigates to session', (
      tester,
    ) async {
      daemon.enqueueSearchResults(const [
        {
          'type': 'session',
          'id': 'e2e-session-1',
          'title': 'e2e search hit',
          'snippet': 'match snippet',
          'relevance': 0.9,
        },
      ], semanticMode: 'semantic');

      final env = await _pumpSearchFlow(tester, daemon);

      await tester.enterText(find.byType(TextField).first, 'e2e');
      await tester.pump(const Duration(milliseconds: 350));
      await tester.pump();

      await _waitFor(
        tester,
        () => find.text('e2e search hit').evaluate().isNotEmpty,
      );
      expect(find.text('e2e search hit'), findsOneWidget);
      expect(find.text('match snippet'), findsOneWidget);
      expect(find.text('sessions'), findsWidgets);

      // GUI semantic search hits /search/semantic without a `mode` key.
      expect(daemon.searchSemanticBodies, hasLength(1));
      final body = daemon.searchSemanticBodies.single;
      expect(body['query'], 'e2e');
      expect(body['scope'], '');
      expect(body.containsKey('mode'), isFalse);
      expect(daemon.searchKeywordBodies, isEmpty);

      await tester.tap(find.text('e2e search hit'));
      await tester.pump();

      await _waitFor(
        tester,
        () =>
            env.router.state.uri.path == '/' &&
            env.container.read(activeSessionProvider)?.id == 'e2e-session-1' &&
            find.byKey(const ValueKey('chat-route')).evaluate().isNotEmpty,
      );
      expect(env.router.state.uri.path, '/');
      expect(env.container.read(activeSessionProvider)?.id, 'e2e-session-1');
      expect(find.byKey(const ValueKey('chat-route')), findsOneWidget);
      expect(find.text('active session: e2e-session-1'), findsOneWidget);

      // Tear the tree and container down before the binding's pending-timer
      // invariant: closes the Dio client and the ChatNotifier's WS retry.
      await tester.pumpWidget(const SizedBox());
      env.dispose();
      await tester.pump();
      // Drain fake-async connection-pool / request-timeout timers that were
      // armed while the tree was live (dispose cancels their effects).
      await tester.pump(const Duration(minutes: 6));
      await tester.pump();
    });

    testWidgets('keyword toggle searches /api/v1/search and omits mode', (
      tester,
    ) async {
      daemon.enqueueSearchResults(const [
        {
          'type': 'task',
          'id': 'task-e2e-1',
          'title': 'e2e keyword task',
          'snippet': 'keyword snippet',
          'relevance': 0.8,
        },
      ], semanticMode: 'semantic');

      final env = await _pumpSearchFlow(tester, daemon);
      await tester.pump();

      await tester.tap(find.byType(Switch));
      await tester.pump();
      expect(tester.widget<Switch>(find.byType(Switch)).value, isFalse);

      await tester.enterText(find.byType(TextField).first, 'e2e');
      await tester.pump(const Duration(milliseconds: 350));
      await tester.pump();

      await _waitFor(
        tester,
        () => find.text('e2e keyword task').evaluate().isNotEmpty,
      );
      expect(find.text('e2e keyword task'), findsOneWidget);

      expect(daemon.searchSemanticBodies, isEmpty);
      expect(daemon.searchKeywordBodies, hasLength(1));
      final body = daemon.searchKeywordBodies.single;
      expect(body['query'], 'e2e');
      // SearchScope.all serializes scope as null/omitted on the keyword
      // route (searchWithScope -> sdk.SearchRequest with scope = null).
      expect(body['scope'], isNull);
      expect(body.containsKey('mode'), isFalse);

      await tester.pumpWidget(const SizedBox());
      env.dispose();
      await tester.pump();
      // Drain fake-async connection-pool / request-timeout timers that were
      // armed while the tree was live (dispose cancels their effects).
      await tester.pump(const Duration(minutes: 6));
      await tester.pump();
    });
  });
}
