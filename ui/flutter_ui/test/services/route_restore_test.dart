// ui-view-restore TEST-GATE leaf 00T-flutter-tests (master contracts C1, C3;
// features F3 restore-on-launch, F4 persist-on-navigate).
//
// Pins the Flutter half of the view-restore contract BEFORE the
// implementation exists (leaf 02-flutter-route-restore implements; this
// file is the gate and must not be modified by it).
//
// Wire contract (C1): GET /api/v1/config/client returns
// {content: "<json5 string>"}; inside it
//   ui.restore.flutter     (bool, ABSENT = enabled)
//   ui.last_view.flutter   (string, a router path starting with "/")
// PATCH /api/v1/config/client carries the merge-patch
//   {"ui": {"last_view": {"flutter": "<route>"}}}.
//
// ---------------------------------------------------------------
// PINNED SEAMS (chosen per leaf instructions; the impl leaf must
// expose exactly these):
//
// 1. HTTP seam: SdkApiClient with `dio.httpClientAdapter` swapped for a
//    captured fake - the established test pattern
//    (test/features/dispatch_popover_test.dart, test/kanban/).
//    Consequently the C3 signatures grow OPTIONAL NAMED injection
//    params, call-compatible with the pinned no-arg forms:
//      Future<String?> loadRestoredRoute({SdkApiClient? client})
//      void attachRoutePersistence({GoRouter? router, SdkApiClient? client})
//    (null -> the impl constructs its production default.)
//
// 2. Router seam: the global `final GoRouter router` in
//    core/router.dart cannot be re-constructed in tests (it is built
//    at import time with a hardcoded '/'), so per the leaf's fallback
//    the tests pin a parameterized constructor seam on the C3 module:
//      GoRouter buildRouter({String? initialLocation})
//      String? gRestoredRoute            // module-level, C3 option A
//    buildRouter() with no explicit initialLocation reads
//    gRestoredRoute, defaulting to '/'; an explicit argument wins.
//    main.dart's restore path is therefore: loadRestoredRoute() ->
//    gRestoredRoute = route -> buildRouter() -> MaterialApp.router.
//
// RED today: lib/services/route_restore.dart does not exist - every
// group below fails to compile with undefined-symbol errors (missing
// file / undefined gRestoredRoute, buildRouter, loadRestoredRoute,
// attachRoutePersistence). No syntax errors.
//
// Debounce: tests never pin the ~500ms value - they only require the
// PATCH to land within a generous 700ms pump window.

import 'dart:convert';

import 'package:dio/dio.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:meept_ui/services/route_restore.dart';
import 'package:meept_ui/services/sdk_client.dart';

/// Captures every request and answers GET /api/v1/config/client from
/// [contentOf] (null => simulate an API failure by throwing), and
/// accepts any PATCH with an empty merged-config body.
class _ConfigAdapter implements HttpClientAdapter {
  _ConfigAdapter(this.contentOf);

  final String? Function() contentOf;
  final requests = <RequestOptions>[];

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<List<int>>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    requests.add(options);
    final path = options.uri.path;
    if (options.method == 'GET' && path.endsWith('/api/v1/config/client')) {
      final content = contentOf();
      if (content == null) {
        throw DioException(
          requestOptions: options,
          type: DioExceptionType.connectionError,
          error: 'simulated config fetch failure',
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
    // PATCH /api/v1/config/client (and anything else): merged config.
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

/// JSON5-style tolerant decode is the impl's business; every config
/// body in this suite is strict JSON so plain jsonDecode works.
String _configContent({
  bool? restoreFlutter,
  Object? lastView,
}) {
  final ui = <String, dynamic>{
    if (restoreFlutter != null) 'restore': {'flutter': restoreFlutter},
    if (lastView != null) 'last_view': {'flutter': lastView},
  };
  return jsonEncode({'ui': ui});
}

(SdkApiClient, _ConfigAdapter) _wiredClient(String? Function() contentOf) {
  final adapter = _ConfigAdapter(contentOf);
  final client = SdkApiClient(
    host: 'localhost',
    port: 8081,
    scheme: 'http',
  );
  client.dio.httpClientAdapter = adapter;
  return (client, adapter);
}

/// Every PATCH body that hit the config/client endpoint, decoded.
List<Map<String, dynamic>> _patchBodies(_ConfigAdapter adapter) => [
  for (final req in adapter.requests)
    if (req.method == 'PATCH' &&
        req.uri.path.endsWith('/api/v1/config/client'))
      req.data is String
          ? jsonDecode(req.data as String) as Map<String, dynamic>
          : req.data as Map<String, dynamic>,
];

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  tearDown(() {
    // gRestoredRoute is module state: never leak between tests.
    gRestoredRoute = null;
  });

  group('loadRestoredRoute (C1 wire contract)', () {
    test('returns saved route when ui.restore.flutter is absent '
        '(absent = enabled)', () async {
      final (client, _) = _wiredClient(
        () => _configContent(lastView: '/agents'),
      );
      final route = await loadRestoredRoute(client: client);
      expect(route, '/agents');
    });

    test('returns saved route when ui.restore.flutter is true', () async {
      final (client, _) = _wiredClient(
        () => _configContent(restoreFlutter: true, lastView: '/sessions'),
      );
      final route = await loadRestoredRoute(client: client);
      expect(route, '/sessions');
    });

    test('returns null when ui.restore.flutter is false', () async {
      final (client, _) = _wiredClient(
        () => _configContent(restoreFlutter: false, lastView: '/agents'),
      );
      final route = await loadRestoredRoute(client: client);
      expect(route, isNull);
    });

    test('returns null when ui.last_view.flutter key is absent', () async {
      final (client, _) = _wiredClient(
        () => _configContent(restoreFlutter: true),
      );
      final route = await loadRestoredRoute(client: client);
      expect(route, isNull);
    });

    test('returns null when the value is not a "/"-prefixed path', () async {
      final (client, _) = _wiredClient(
        () => _configContent(lastView: 'agents'),
      );
      final route = await loadRestoredRoute(client: client);
      expect(route, isNull);
    });

    test('returns null when the value is not a string', () async {
      final (client, _) = _wiredClient(
        () => _configContent(lastView: 42),
      );
      final route = await loadRestoredRoute(client: client);
      expect(route, isNull);
    });

    test('returns null on API failure (resilient: never throws)', () async {
      final (client, _) = _wiredClient(() => null); // adapter throws
      final route = await loadRestoredRoute(client: client);
      expect(route, isNull);
    });

    test('returns null on malformed config content (parse failure)',
        () async {
      final (client, _) = _wiredClient(() => 'not json {{{');
      final route = await loadRestoredRoute(client: client);
      expect(route, isNull);
    });

    test('hits GET /api/v1/config/client', () async {
      final (client, adapter) = _wiredClient(
        () => _configContent(lastView: '/sessions'),
      );
      await loadRestoredRoute(client: client);
      expect(
        adapter.requests.any(
          (r) =>
              r.method == 'GET' &&
              r.uri.path.endsWith('/api/v1/config/client'),
        ),
        isTrue,
        reason: 'restore must read the client config API',
      );
    });
  });

  group('buildRouter / gRestoredRoute (restore-on-launch, F3)', () {
    test('no restore state: initial location is "/" (today behavior)',
        () {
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
    testWidgets('tab navigation PATCHes the new route', (tester) async {
      final (client, adapter) = _wiredClient(
        () => _configContent(lastView: '/'),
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

      final bodies = _patchBodies(adapter);
      expect(
        bodies,
        isNotEmpty,
        reason: 'navigating to /sessions must PATCH the persisted route',
      );
      expect(bodies.last, {
        'ui': {
          'last_view': {'flutter': '/sessions'},
        },
      });
    });

    testWidgets('tool-panel navigation PATCHes the new route', (tester) async {
      final (client, adapter) = _wiredClient(
        () => _configContent(lastView: '/'),
      );
      final r = buildRouter();
      addTearDown(r.dispose);

      attachRoutePersistence(router: r, client: client);
      await tester.pump(const Duration(milliseconds: 700));
      adapter.requests.clear();

      r.go('/tools/metrics');
      await tester.pump(const Duration(milliseconds: 700));

      final bodies = _patchBodies(adapter);
      expect(
        bodies,
        isNotEmpty,
        reason:
            'navigating to /tools/metrics must PATCH the persisted route',
      );
      expect(bodies.last, {
        'ui': {
          'last_view': {'flutter': '/tools/metrics'},
        },
      });
    });

    testWidgets('PATCH payload is exactly the C1 merge-patch shape',
        (tester) async {
      final (client, adapter) = _wiredClient(
        () => _configContent(lastView: '/'),
      );
      final r = buildRouter();
      addTearDown(r.dispose);

      attachRoutePersistence(router: r, client: client);
      await tester.pump(const Duration(milliseconds: 700));
      adapter.requests.clear();

      r.go('/tasks');
      await tester.pump(const Duration(milliseconds: 700));

      final bodies = _patchBodies(adapter);
      expect(bodies, isNotEmpty);
      for (final body in bodies) {
        expect(body.keys, ['ui'], reason: 'merge-patch touches only ui');
        expect(
          body['ui'].keys,
          ['last_view'],
          reason: 'merge-patch touches only ui.last_view',
        );
        expect(
          body['ui']['last_view'].keys,
          ['flutter'],
          reason: 'merge-patch touches only ui.last_view.flutter',
        );
        expect(
          body['ui']['last_view']['flutter'],
          startsWith('/'),
          reason: 'persisted value must be a router path',
        );
      }
    });

    testWidgets('deep-link navigation wins over the restored route',
        (tester) async {
      final (client, adapter) = _wiredClient(
        () => _configContent(lastView: '/sessions'),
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
      final bodies = _patchBodies(adapter);
      expect(bodies, isNotEmpty);
      expect(bodies.last, {
        'ui': {
          'last_view': {'flutter': '/tools/prompts'},
        },
      });
    });
  });
}
