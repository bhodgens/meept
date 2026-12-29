// Single-flight refresh pins (the 429 class): concurrent loadSessions() /
// overwatch refresh() calls must dedupe to ONE network cycle, and the
// dedupe must be distinguishable from a failure (the overwatch tick's
// failure-backoff used to double the cadence on a DEDUPED tick).
import 'dart:async';

import 'package:dio/dio.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/overwatch/overwatch_provider.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/session_notifier.dart';
import '../mocks/mock_websocket_service.dart';
import '../support/hermetic_sdk_client.dart';

/// Dio adapter counting requests, with a controllable first-leg delay so a
/// concurrent caller can arrive while one poll is in flight.
class _CountingAdapter implements HttpClientAdapter {
  _CountingAdapter({
    this.legDelay = const Duration(milliseconds: 40),
    this.rateLimited = false,
  });

  final Duration legDelay;
  final bool rateLimited;
  final Map<String, int> hits = {};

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
    hits[path] = (hits[path] ?? 0) + 1;
    await Future<void>.delayed(legDelay);
    if (rateLimited) {
      throw DioException(
        requestOptions: options,
        response: Response(
          requestOptions: options,
          statusCode: 429,
          data: {'error': 'rate limit exceeded'},
        ),
        type: DioExceptionType.badResponse,
      );
    }
    if (path == '/api/v1/missions') {
      return ResponseBody.fromString(
        '{"missions": [], "attention": []}',
        200,
        headers: _jsonHeaders,
      );
    }
    if (path == '/api/v1/attention') {
      return ResponseBody.fromString(
        '{"items": []}',
        200,
        headers: _jsonHeaders,
      );
    }
    return ResponseBody.fromString('{}', 404, headers: _jsonHeaders);
  }

  @override
  void close({bool force = false}) {}
}

SdkApiClient _clientWith(HttpClientAdapter adapter) {
  final client = SdkApiClient(
    host: '127.0.0.1',
    port: 65432,
    apiKey: 'test-key',
  );
  client.dio.httpClientAdapter = adapter;
  return client;
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('SessionNotifier.loadSessions single-flight', () {
    test('concurrent calls share one GET', () async {
      var listCalls = 0;
      final notifier = SessionNotifier(
        sdkClient: _ListCountingClient(() => listCalls++),
        websocket: MockWebSocketService(),
      );
      addTearDown(notifier.dispose);

      await Future.wait([
        notifier.loadSessions(),
        notifier.loadSessions(),
        notifier.loadSessions(),
      ]);

      expect(listCalls, 1, reason: 'three callers, ONE network list');
    });

    test('a later call after completion is a fresh fetch', () async {
      var listCalls = 0;
      final notifier = SessionNotifier(
        sdkClient: _ListCountingClient(() => listCalls++),
        websocket: MockWebSocketService(),
      );
      addTearDown(notifier.dispose);

      await notifier.loadSessions();
      await notifier.loadSessions();
      expect(listCalls, 2, reason: 'sequential calls are NOT deduped');
    });
  });

  group('OverwatchNotifier.refresh single-flight + backoff truth', () {
    test('a caller arriving mid-poll is deduped to the same cycle', () async {
      final adapter = _CountingAdapter();
      final notifier = OverwatchNotifier(_clientWith(adapter));
      addTearDown(notifier.dispose);

      // First caller starts; second arrives while the legs are still slow.
      final first = notifier.refresh();
      await Future<void>.delayed(const Duration(milliseconds: 5));
      final second = notifier.refresh();
      final results = await Future.wait([first, second]);

      expect(results[0], isTrue, reason: 'the poll itself succeeded');
      expect(
        results[1],
        isNull,
        reason: 'the DEDUPED caller gets null, not a failure verdict',
      );
      expect(adapter.hits['/api/v1/missions'], 1, reason: 'one cycle, not two');
      expect(adapter.hits['/api/v1/attention'], 1);
    });

    test(
      'a tick overlapping a manual refresh does NOT back off the cadence',
      () async {
        final adapter = _CountingAdapter(
          legDelay: const Duration(milliseconds: 60),
        );
        final notifier = OverwatchNotifier(_clientWith(adapter));
        addTearDown(notifier.dispose);

        // The manual poll holds _refreshInFlight; the timer's tick arrives
        // during it and must be treated as DEDUPED, not failed.
        final manual = notifier.refresh();
        await Future<void>.delayed(const Duration(milliseconds: 5));
        await notifier.debugTick();
        expect(
          notifier.tickDelay,
          overwatchPollInterval,
          reason:
              'a deduped tick is not a failure; the cadence stays at the '
              'floor (before the fix this doubled the delay on a healthy '
              'daemon)',
        );

        await manual;
      },
    );

    test(
      'a REAL failing tick still doubles the delay (429 backoff intact)',
      () async {
        final adapter = _CountingAdapter(rateLimited: true);
        final notifier = OverwatchNotifier(_clientWith(adapter));
        addTearDown(notifier.dispose);

        await notifier.debugTick();
        expect(
          notifier.tickDelay,
          overwatchPollInterval * 2,
          reason: 'the limiter backoff must survive the dedupe change',
        );
      },
    );
  });
}

/// Stub client for the session list: counts calls, slow enough to race.
class _ListCountingClient extends HermeticSdkClient {
  _ListCountingClient(this.onCall) : super(host: 'localhost', port: 65441);

  final void Function() onCall;

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async {
    onCall();
    await Future<void>.delayed(const Duration(milliseconds: 20));
    return const [];
  }
}
