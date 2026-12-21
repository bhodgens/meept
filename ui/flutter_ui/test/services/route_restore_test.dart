// Route persistence + startup restore tests (leaf 00T-flutter-tests,
// updated for issue #299 fix A: volatile route state moved OUT of
// client.json5 into the machine-owned ui-state.json5, served at
// /api/v1/config/ui-state).
//
// Contract now:
//   - STATE store (GET/PUT /api/v1/config/ui-state):
//     {"last_view": {"tui": "...", "flutter": "<route>"}} — machine-owned,
//     no hand edits; a read-modify-write PUT keeps the tui sibling alive.
//   - client.json5 keeps only the user's toggle: ui.restore.flutter
//     (absent = enabled). Hand-written comments there survive navigations
//     because the GUI no longer writes client.json5 on a route change.
//   - The saved route is a router path starting with "/".
//   - Deep links keep priority over the restored route.
//
// Harness: dio HttpClientAdapter swapped on the existing SdkApiClient
// (dispatch_popover_test pattern). A single fake adapter serves BOTH
// endpoints and records every request.

import 'dart:async';
import 'dart:convert';

import 'package:dio/dio.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:meept_ui/services/route_restore.dart';
import 'package:meept_ui/services/sdk_client.dart';

/// Captures requests and serves canned bodies for the two endpoints
/// route_restore touches: config/client (the restore gate) and
/// config/ui-state (the saved-route store). Returning [null] from
/// [uiStateOf] simulates a state-fetch failure (DioException).
class _ConfigAdapter implements HttpClientAdapter {
  _ConfigAdapter({this.restoreFlutter, this.uiStateOf});

  final bool? restoreFlutter;
  final String? Function()? uiStateOf;
  final requests = <RequestOptions>[];

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<List<int>>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    requests.add(options);
    final path = options.uri.path;

    // The restore GATE: client config, only ui.restore.flutter matters.
    if (options.method == 'GET' && path.endsWith('/api/v1/config/client')) {
      final ui = <String, dynamic>{
        if (restoreFlutter != null) 'restore': {'flutter': restoreFlutter},
      };
      return ResponseBody.fromString(
        jsonEncode({
          'content': jsonEncode({'ui': ui}),
        }),
        200,
        headers: {
          Headers.contentTypeHeader: [Headers.jsonContentType],
        },
      );
    }

    // The STATE store: read + write, both shapes.
    if (path.endsWith('/api/v1/config/ui-state')) {
      if (options.method == 'PUT') {
        return ResponseBody.fromString(
          jsonEncode({'status': 'saved'}),
          200,
          headers: {
            Headers.contentTypeHeader: [Headers.jsonContentType],
          },
        );
      }
      final content = uiStateOf?.call();
      if (content == null) {
        throw DioException(
          requestOptions: options,
          type: DioExceptionType.connectionError,
          error: 'simulated ui-state fetch failure',
        );
      }
      return ResponseBody.fromString(
        jsonEncode({'content': content}),
        200,
        headers: {
          Headers.contentTypeHeader: [Headers.jsonContentType],
        },
      );
    }

    // Anything else: generic 200.
    return ResponseBody.fromString(
      '{}',
      200,
      headers: {
        Headers.contentTypeHeader: [Headers.jsonContentType],
      },
    );
  }

  @override
  void close({bool force = false}) {}
}

(SdkApiClient, _ConfigAdapter) _wiredClient({
  bool? restoreFlutter,
  required String? Function() uiStateOf,
}) {
  final adapter = _ConfigAdapter(
    restoreFlutter: restoreFlutter,
    uiStateOf: uiStateOf,
  );
  final client = SdkApiClient(host: 'localhost', port: 8081, scheme: 'http');
  client.dio.httpClientAdapter = adapter;
  return (client, adapter);
}

/// Every PUT body that hit the ui-state endpoint, unwrapped from the
/// {"content": "<json>"} envelope into the state object itself.
List<Map<String, dynamic>> _putBodies(_ConfigAdapter adapter) => [
  for (final req in adapter.requests)
    if (req.method == 'PUT' &&
        req.uri.path.endsWith('/api/v1/config/ui-state')) ...[
      () {
        final dynamic raw = req.data is String
            ? jsonDecode(req.data as String)
            : req.data;
        final envelope = raw as Map<String, dynamic>;
        final inner = envelope['content'];
        return inner is String
            ? jsonDecode(inner) as Map<String, dynamic>
            : (inner as Map).cast<String, dynamic>();
      }(),
    ],
];

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  tearDown(() {
    // gRestoredRoute is module state: never leak between tests.
    gRestoredRoute = null;
  });

  group('loadRestoredRoute (C1 wire contract)', () {
    test('returns saved route from the state store when ui.restore.flutter '
        'is absent (absent = enabled)', () async {
      final (client, _) = _wiredClient(
        uiStateOf: () => jsonEncode({
          'last_view': {'tui': 'chat', 'flutter': '/agents'},
        }),
      );
      final route = await loadRestoredRoute(client: client);
      expect(route, '/agents');
    });

    test('returns saved route when ui.restore.flutter is true', () async {
      final (client, _) = _wiredClient(
        restoreFlutter: true,
        uiStateOf: () => jsonEncode({
          'last_view': {'flutter': '/sessions'},
        }),
      );
      final route = await loadRestoredRoute(client: client);
      expect(route, '/sessions');
    });

    test('returns null when ui.restore.flutter is false', () async {
      final (client, _) = _wiredClient(
        restoreFlutter: false,
        uiStateOf: () => jsonEncode({
          'last_view': {'flutter': '/agents'},
        }),
      );
      final route = await loadRestoredRoute(client: client);
      expect(route, isNull);
    });

    test(
      'returns null when last_view.flutter key is absent from the store',
      () async {
        final (client, _) = _wiredClient(
          restoreFlutter: true,
          uiStateOf: () => jsonEncode({
            'last_view': {'tui': 'chat'},
          }),
        );
        final route = await loadRestoredRoute(client: client);
        expect(route, isNull);
      },
    );

    test('returns null when the value is not a "/"-prefixed path', () async {
      final (client, _) = _wiredClient(
        uiStateOf: () => jsonEncode({
          'last_view': {'flutter': 'agents'},
        }),
      );
      final route = await loadRestoredRoute(client: client);
      expect(route, isNull);
    });

    test('returns null when the value is not a string', () async {
      final (client, _) = _wiredClient(
        uiStateOf: () => jsonEncode({
          'last_view': {'flutter': 42},
        }),
      );
      final route = await loadRestoredRoute(client: client);
      expect(route, isNull);
    });

    test(
      'returns null on state-store API failure (resilient: never throws)',
      () async {
        final (client, _) = _wiredClient(uiStateOf: () => null);
        final route = await loadRestoredRoute(client: client);
        expect(route, isNull);
      },
    );

    test('returns null on malformed state content (parse failure)', () async {
      final (client, _) = _wiredClient(uiStateOf: () => 'not json {{{');
      final route = await loadRestoredRoute(client: client);
      expect(route, isNull);
    });

    test('hits GET /api/v1/config/ui-state', () async {
      final (client, adapter) = _wiredClient(
        uiStateOf: () => jsonEncode({
          'last_view': {'flutter': '/sessions'},
        }),
      );
      await loadRestoredRoute(client: client);
      expect(
        adapter.requests.any(
          (r) =>
              r.method == 'GET' &&
              r.uri.path.endsWith('/api/v1/config/ui-state'),
        ),
        isTrue,
        reason: 'restore must read the ui-state store API',
      );
    });
  });

  group('buildRouter / gRestoredRoute (restore-on-launch, F3)', () {
    test('no restore state: initial location is "/" (today behavior)', () {
      final r = buildRouter();
      addTearDown(r.dispose);
      expect(r.routeInformationProvider.value.location, '/');
    });

    test('gRestoredRoute set: router starts at the restored route', () {
      gRestoredRoute = '/sessions';
      final r = buildRouter();
      addTearDown(r.dispose);
      expect(
        r.routeInformationProvider.value.location,
        '/sessions',
        reason:
            'main must be able to seed the restored route via '
            'gRestoredRoute before buildRouter()',
      );
    });

    test('explicit initialLocation overrides gRestoredRoute', () {
      gRestoredRoute = '/sessions';
      final r = buildRouter(initialLocation: '/tools/metrics');
      addTearDown(r.dispose);
      expect(r.routeInformationProvider.value.location, '/tools/metrics');
    });
  });

  group('attachRoutePersistence (persist-on-navigate, F4)', () {
    testWidgets('tab navigation PUTs the new route', (tester) async {
      final (client, adapter) = _wiredClient(
        uiStateOf: () => jsonEncode({
          'last_view': {'tui': 'chat', 'flutter': '/'},
        }),
      );
      final r = buildRouter();
      addTearDown(r.dispose);

      attachRoutePersistence(router: r, client: client);
      // Whatever the initial-location side does, let the debounce window
      // elapse before we start watching.
      await tester.pump(const Duration(milliseconds: 700));
      adapter.requests.clear();

      r.go('/sessions');
      await tester.pump(const Duration(milliseconds: 700));

      final bodies = _putBodies(adapter);
      expect(
        bodies,
        isNotEmpty,
        reason: 'navigating to /sessions must PUT the persisted route',
      );
      final lastView = bodies.last['last_view'] as Map;
      expect(lastView['flutter'], '/sessions');
    });

    testWidgets('tool-panel navigation PUTs the new route', (tester) async {
      final (client, adapter) = _wiredClient(
        uiStateOf: () => jsonEncode({
          'last_view': {'flutter': '/'},
        }),
      );
      final r = buildRouter();
      addTearDown(r.dispose);

      attachRoutePersistence(router: r, client: client);
      await tester.pump(const Duration(milliseconds: 700));
      adapter.requests.clear();

      r.go('/tools/metrics');
      await tester.pump(const Duration(milliseconds: 700));

      final bodies = _putBodies(adapter);
      expect(bodies, isNotEmpty);
      final lastView = bodies.last['last_view'] as Map;
      expect(lastView['flutter'], '/tools/metrics');
    });

    testWidgets('PUT preserves the tui sibling key (read-modify-write)', (
      tester,
    ) async {
      final (client, adapter) = _wiredClient(
        uiStateOf: () => jsonEncode({
          'last_view': {'tui': 'chat', 'flutter': '/'},
        }),
      );
      final r = buildRouter();
      addTearDown(r.dispose);

      attachRoutePersistence(router: r, client: client);
      await tester.pump(const Duration(milliseconds: 700));
      adapter.requests.clear();

      r.go('/tasks');
      await tester.pump(const Duration(milliseconds: 700));

      final bodies = _putBodies(adapter);
      expect(bodies, isNotEmpty);
      for (final body in bodies) {
        expect(body.keys, [
          'last_view',
        ], reason: 'PUT replaces the state file root');
        final lastView = body['last_view'] as Map;
        expect(
          lastView['tui'],
          'chat',
          reason: 'the TUI sibling key must survive the read-modify-write',
        );
        expect(
          lastView['flutter'],
          startsWith('/'),
          reason: 'persisted value must be a router path',
        );
      }
    });

    testWidgets('deep-link navigation wins over the restored route', (
      tester,
    ) async {
      final (client, adapter) = _wiredClient(
        uiStateOf: () => jsonEncode({
          'last_view': {'flutter': '/sessions'},
        }),
      );
      gRestoredRoute = '/sessions';
      final r = buildRouter();
      addTearDown(r.dispose);
      expect(
        r.routeInformationProvider.value.location,
        '/sessions',
        reason: 'precondition: router restored to /sessions',
      );

      attachRoutePersistence(router: r, client: client);
      await tester.pump(const Duration(milliseconds: 700));
      adapter.requests.clear();

      // A deep link resolves to an explicit location; restoring the last
      // view must not hijack subsequent explicit/deep-link navigation.
      r.go('/tools/prompts');
      await tester.pump(const Duration(milliseconds: 700));

      expect(r.routeInformationProvider.value.location, '/tools/prompts');
      final bodies = _putBodies(adapter);
      expect(bodies, isNotEmpty);
      final lastView = bodies.last['last_view'] as Map;
      expect(lastView['flutter'], '/tools/prompts');
    });
  });
}
