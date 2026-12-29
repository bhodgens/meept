// S-04 (UAC #510) transport tests: the kanban bridge presents a daemon-minted,
// short-lived, board-only token to the cleartext-loopback sidecar and NEVER
// the installation dev key. Covers: mint-once caching, pre-expiry refresh,
// 401 re-mint retry, WS subprotocol token, WS reconnect re-mint, and the
// provider wiring end-to-end (daemon mint over the authenticated channel).

import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/kanban/kanban_models.dart';
import 'package:meept_ui/features/kanban/kanban_provider.dart';
import 'package:meept_ui/features/kanban/kanban_service.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/storage_service.dart';

class _ScriptedAdapter implements HttpClientAdapter {
  final List<(int, Object)> answers = [];
  final List<RequestOptions> captured = [];

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<Uint8List>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    captured.add(options);
    final (status, body) = answers.isEmpty
        ? (200, <String, dynamic>{})
        : answers.removeAt(0);
    return ResponseBody.fromString(
      body is String ? body : jsonEncode(body),
      status,
      headers: {
        Headers.contentTypeHeader: [Headers.jsonContentType],
      },
    );
  }

  @override
  void close({bool force = false}) {}
}

class _FakeSocket implements KanbanEventSocket {
  _FakeSocket(this.uri, this.protocols);

  final Uri uri;
  final List<String> protocols;
  final controller = StreamController<dynamic>.broadcast();

  @override
  Stream<dynamic> get messages => controller.stream;

  @override
  Future<void> close() async {
    await controller.close();
  }
}

Dio _sidecarDio(_ScriptedAdapter adapter) => Dio(
  BaseOptions(
    baseUrl: 'http://127.0.0.1:8790',
    validateStatus: (status) => status != null && status < 500,
  ),
)..httpClientAdapter = adapter;

KanbanBoardToken _token(String value, {required DateTime expiresAt}) =>
    KanbanBoardToken(token: value, expiresAt: expiresAt);

void main() {
  group('KanbanService minted board token (S-04)', () {
    test(
      'uses the minted board token on REST, caches it, never the dev key',
      () async {
        final adapter = _ScriptedAdapter();
        var mints = 0;
        final svc = KanbanService(
          host: '127.0.0.1',
          port: 8790,
          dio: _sidecarDio(adapter),
          tokenMinter: () async {
            mints++;
            return _token(
              'board-tok-1',
              expiresAt: DateTime.now().add(const Duration(hours: 1)),
            );
          },
        );

        adapter.answers.add((200, {'boards': <Object>[]}));
        await svc.listBoards();
        adapter.answers.add((200, {'cards': <Object>[]}));
        await svc.listCards(boardId: 'b1');

        expect(mints, 1, reason: 'cached board token must be reused');
        expect(adapter.captured, hasLength(2));
        for (final req in adapter.captured) {
          expect(req.headers['Authorization'], 'Bearer board-tok-1');
          expect(req.headers.toString(), isNot(contains('dev-key')));
        }
      },
    );

    test('re-mints once on a 401 and retries with the fresh token', () async {
      final adapter = _ScriptedAdapter();
      final minted = ['board-tok-old', 'board-tok-new'];
      var mints = 0;
      final svc = KanbanService(
        host: '127.0.0.1',
        port: 8790,
        dio: _sidecarDio(adapter),
        tokenMinter: () async {
          final next = minted[mints++];
          return _token(
            next,
            expiresAt: DateTime.now().add(const Duration(hours: 1)),
          );
        },
      );

      adapter.answers.add((401, {'error': 'unknown bearer token'}));
      adapter.answers.add((200, {'boards': <Object>[]}));
      await svc.listBoards();

      expect(mints, 2);
      expect(adapter.captured, hasLength(2));
      expect(
        adapter.captured[0].headers['Authorization'],
        'Bearer board-tok-old',
      );
      expect(
        adapter.captured[1].headers['Authorization'],
        'Bearer board-tok-new',
      );
    });

    test('refreshes before expiry using the injected clock', () async {
      final adapter = _ScriptedAdapter();
      var now = DateTime.utc(2026, 12, 29, 12);
      final minted = ['board-tok-1', 'board-tok-2'];
      var mints = 0;
      final svc = KanbanService(
        host: '127.0.0.1',
        port: 8790,
        dio: _sidecarDio(adapter),
        clock: () => now,
        tokenMinter: () async {
          final next = minted[mints++];
          return _token(
            next,
            // First token lives 10 minutes; the refresh skew is 60s.
            expiresAt: now.add(const Duration(minutes: 10)),
          );
        },
      );

      adapter.answers.add((200, {'boards': <Object>[]}));
      await svc.listBoards();
      adapter.answers.add((200, {'boards': <Object>[]}));
      await svc.listBoards();
      expect(mints, 1, reason: 'fresh token is cached across calls');

      // Move within the 60s pre-expiry skew: next call must mint again.
      now = now.add(const Duration(minutes: 9, seconds: 30));
      adapter.answers.add((200, {'boards': <Object>[]}));
      await svc.listBoards();

      expect(mints, 2);
      expect(adapter.captured, hasLength(3));
      expect(
        adapter.captured[0].headers['Authorization'],
        'Bearer board-tok-1',
      );
      expect(
        adapter.captured[1].headers['Authorization'],
        'Bearer board-tok-1',
      );
      expect(
        adapter.captured[2].headers['Authorization'],
        'Bearer board-tok-2',
      );
    });

    test(
      'WS auth uses the minted board token in the subprotocol lane',
      () async {
        final sockets = <_FakeSocket>[];
        var mints = 0;
        final svc = KanbanService(
          host: '127.0.0.1',
          port: 8790,
          dio: _sidecarDio(_ScriptedAdapter()),
          tokenMinter: () async {
            mints++;
            return _token(
              'board-tok-ws',
              expiresAt: DateTime.now().add(const Duration(hours: 1)),
            );
          },
          eventConnector: (uri, protocols) async {
            final s = _FakeSocket(uri, protocols);
            sockets.add(s);
            return s;
          },
        );

        final sub = svc.boardEvents().listen((_) {});
        await Future<void>.delayed(Duration.zero);
        await Future<void>.delayed(Duration.zero);

        expect(mints, 1);
        expect(sockets, hasLength(1));
        expect(sockets.single.protocols, ['bearer.board-tok-ws']);
        expect(sockets.single.protocols.toString(), isNot(contains('dev-key')));

        await sub.cancel();
        await svc.dispose();
      },
    );

    test('WS reconnect re-mints after a drop', () async {
      final sockets = <_FakeSocket>[];
      var mints = 0;
      final svc = KanbanService(
        host: '127.0.0.1',
        port: 8790,
        dio: _sidecarDio(_ScriptedAdapter()),
        tokenMinter: () async {
          mints++;
          return _token(
            'board-tok-$mints',
            expiresAt: DateTime.now().add(const Duration(hours: 1)),
          );
        },
        eventConnector: (uri, protocols) async {
          final s = _FakeSocket(uri, protocols);
          sockets.add(s);
          return s;
        },
      );

      final events = <KanbanBoardEvent>[];
      final sub = svc.boardEvents().listen(events.add);
      await Future<void>.delayed(Duration.zero);
      await Future<void>.delayed(Duration.zero);
      expect(sockets.single.protocols, ['bearer.board-tok-1']);

      // Simulate a server-side close (e.g. expired token after restart).
      await sockets.single.controller.close();
      // Reconnect delay is 2s for the first attempt.
      await Future<void>.delayed(const Duration(milliseconds: 2300));

      expect(sockets, hasLength(2));
      expect(sockets[1].protocols, ['bearer.board-tok-2']);
      expect(mints, 2);

      await sub.cancel();
      await svc.dispose();
    });
  });

  group('kanbanServiceProvider wiring (S-04)', () {
    test(
      'mints a board token over the daemon channel and never sends the dev key to the sidecar',
      () async {
        const devKey = 'dev-key-SECRET-installation-credential';
        final storage = _FakeStorage(key: devKey);

        final daemonAdapter = _ScriptedAdapter();
        final expires = DateTime.now().toUtc().add(const Duration(hours: 1));
        daemonAdapter.answers.add((
          200,
          {
            'result': {
              'token': 'board-tok-provider',
              'grants': ['board.read', 'board.mutate', 'board.takeover'],
              'expires_at': expires.toIso8601String(),
            },
          },
        ));
        final sdk = SdkApiClient(host: 'localhost', port: 8081, apiKey: devKey);
        sdk.dio.httpClientAdapter = daemonAdapter;

        final sidecarAdapter = _ScriptedAdapter();
        sidecarAdapter.answers.add((200, {'boards': <Object>[]}));

        final container = ProviderContainer(
          overrides: [
            storageProvider.overrideWithValue(storage),
            sdkClientProvider.overrideWithValue(sdk),
            kanbanSidecarDioProvider.overrideWithValue(
              _sidecarDio(sidecarAdapter),
            ),
          ],
        );
        addTearDown(container.dispose);

        final service = container.read(kanbanServiceProvider);
        await service.listBoards();

        // 1. Mint went to the daemon's authenticated bus/call RPC with the
        // daemon credential over the SdkApiClient (pinned HTTPS) client.
        expect(daemonAdapter.captured, hasLength(1));
        final mintReq = daemonAdapter.captured.single;
        expect(mintReq.uri.path, '/api/v1/bus/call');
        expect((mintReq.data as Map)['method'], 'kanban.token.mint');
        expect(mintReq.headers['Authorization'], 'Bearer $devKey');

        // 2. The sidecar request carried ONLY the minted board token.
        expect(sidecarAdapter.captured, hasLength(1));
        final sidecarReq = sidecarAdapter.captured.single;
        expect(
          sidecarReq.headers['Authorization'],
          'Bearer board-tok-provider',
        );
        expect(sidecarReq.headers.toString(), isNot(contains(devKey)));
        expect(sidecarReq.headers.toString(), isNot(contains('dev-key')));

        service.dispose();
      },
    );

    test('rebuilds on credential rotation so board tokens are re-minted', () {
      final storage = _FakeStorage(key: 'dev-key-one');
      final container = ProviderContainer(
        overrides: [
          storageProvider.overrideWithValue(storage),
          sdkClientProvider.overrideWithValue(
            SdkApiClient(host: 'localhost', port: 8081, apiKey: 'dev-key-one'),
          ),
        ],
      );
      addTearDown(container.dispose);

      final first = container.read(kanbanServiceProvider);
      storage.rotate('dev-key-two');
      final second = container.read(kanbanServiceProvider);
      expect(identical(first, second), isFalse);
    });
  });
}

/// Minimal StorageService stand-in (same shape as provider_key_rotation_test).
class _FakeStorage implements StorageService {
  _FakeStorage({this.key = 'key-one'});

  String? key;
  int _revision = 0;
  final List<void Function()> _listeners = [];

  @override
  String? getApiKey() => key;

  @override
  String? getApiHost() => '127.0.0.1';

  @override
  int? getApiPort() => 8081;

  @override
  int get identityRevision => _revision;

  @override
  void addIdentityListener(void Function() listener) =>
      _listeners.add(listener);

  @override
  void removeIdentityListener(void Function() listener) =>
      _listeners.remove(listener);

  void rotate(String? next) {
    key = next;
    _revision++;
    for (final listener in List<void Function()>.of(_listeners)) {
      listener();
    }
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}
