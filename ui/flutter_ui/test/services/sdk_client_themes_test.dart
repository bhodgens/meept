// SdkApiClient themes endpoints: parse/serialize contract pinned by the
// daemon lane (GET/POST /api/v1/themes).
import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/services/sdk_client.dart';

/// Fake [HttpClientAdapter] that replies per-path with canned status/body.
class _FakeAdapter implements HttpClientAdapter {
  _FakeAdapter(this.routes);

  final Map<String, ({int status, Object? body})> routes;
  final capturedPaths = <String>[];
  final capturedMethods = <String>[];
  final capturedBodies = <Map<String, dynamic>>[];

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<Uint8List>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    capturedPaths.add(options.uri.path);
    capturedMethods.add(options.method);
    final data = options.data;
    if (data is Map) {
      capturedBodies.add(Map<String, dynamic>.from(data));
    }
    final route = routes[options.uri.path];
    if (route == null) {
      return ResponseBody.fromString(
        jsonEncode({'error': 'not found'}),
        404,
        headers: {
          Headers.contentTypeHeader: [Headers.jsonContentType],
        },
      );
    }
    return ResponseBody.fromString(
      jsonEncode(route.body),
      route.status,
      headers: {
        Headers.contentTypeHeader: [Headers.jsonContentType],
      },
    );
  }

  @override
  void close({bool force = false}) {}
}

SdkApiClient _clientWith(_FakeAdapter adapter) {
  final client = SdkApiClient(host: 'localhost', port: 8081);
  client.dio.httpClientAdapter = adapter;
  return client;
}

void main() {
  group('SdkApiClient.listUserThemes', () {
    test('parses the themes map and drops malformed entries', () async {
      final adapter = _FakeAdapter({
        '/api/v1/themes': (
          status: 200,
          body: {
            'themes': {
              'my-theme': {'primary': '#112233', 'background': '#000000'},
              'not-a-map': 'oops',
              'bad-role': {'primary': 42},
              '': {'primary': '#112233'},
            },
          },
        ),
      });
      final client = _clientWith(adapter);

      final themes = await client.listUserThemes();

      expect(adapter.capturedMethods, ['GET']);
      expect(adapter.capturedPaths, ['/api/v1/themes']);
      expect(themes, {
        'my-theme': {'primary': '#112233', 'background': '#000000'},
      });
    });

    test('absent themes key returns an empty map', () async {
      final adapter = _FakeAdapter({
        '/api/v1/themes': (status: 200, body: {'status': 'ok'}),
      });
      final client = _clientWith(adapter);

      expect(await client.listUserThemes(), isEmpty);
    });
  });

  group('SdkApiClient.saveUserTheme', () {
    test('POSTs name and roles and tolerates the saved envelope', () async {
      final adapter = _FakeAdapter({
        '/api/v1/themes': (
          status: 200,
          body: {'status': 'saved', 'name': 'my-theme'},
        ),
      });
      final client = _clientWith(adapter);

      await client.saveUserTheme(
        name: 'my-theme',
        roles: {'primary': '#112233'},
      );

      expect(adapter.capturedMethods, ['POST']);
      expect(adapter.capturedPaths, ['/api/v1/themes']);
      expect(adapter.capturedBodies.single, {
        'name': 'my-theme',
        'roles': {'primary': '#112233'},
      });
    });

    test('400 validation envelope surfaces as SdkApiException', () async {
      final adapter = _FakeAdapter({
        '/api/v1/themes': (
          status: 400,
          body: {
            'error': {'code': 'validation', 'message': 'bad role set'},
          },
        ),
      });
      final client = _clientWith(adapter);

      await expectLater(
        client.saveUserTheme(name: 'my-theme', roles: const {}),
        throwsA(
          isA<SdkApiException>()
              .having((e) => e.statusCode, 'statusCode', 400)
              .having((e) => e.message, 'message', 'bad role set'),
        ),
      );
    });
  });
}
