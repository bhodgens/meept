// Rate-limit absorb (2026-12-29): the SDK client must turn a daemon 429 /
// 502 / 503 / 504 into a short in-UI retry that resolves itself, never into a
// user-facing error toast ("Rate limited (HTTP 429) -- slow down").
//
// Pins, one per requirement:
//   RL-01  429 then 200 -> one visible success, zero exceptions, exactly one
//          retry (adapter call count).
//   RL-02  429 x4 -> still fails, but after exactly 3 retries and with the
//          calm message (no '429', no 'slow down').
//   RL-03  Retry-After: 1 and retry_after_ms: 300 are honored (recorded sleep).
//   RL-04  identical concurrent GETs share ONE adapter call (dedupe, no cache).
//   RL-05  the reconnect notifier flips true during the retry and false after
//          the retry succeeds.
import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/services/retry_interceptor.dart';
import 'package:meept_ui/services/sdk_client.dart';

/// One canned HTTP reply.
class _Reply {
  _Reply(this.status, this.body, {this.headers});

  final int status;
  final Object body;
  final Map<String, List<String>>? headers;
}

/// Adapter that walks a reply script, one entry per transport call (the last
/// entry repeats). Records every call so tests can assert the real attempt
/// count instead of trusting the interceptor's own bookkeeping.
class _ScriptedAdapter implements HttpClientAdapter {
  _ScriptedAdapter(this.replies);

  final List<_Reply> replies;
  int calls = 0;
  final List<String> paths = <String>[];
  final List<Map<String, dynamic>> queries = <Map<String, dynamic>>[];

  /// When set, the FIRST transport call blocks until it completes - lets a
  /// test observe the client mid-retry.
  Completer<void>? holdFirstCall;

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<Uint8List>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    calls++;
    paths.add(options.uri.path);
    queries.add(Map<String, dynamic>.from(options.queryParameters));
    final hold = holdFirstCall;
    if (hold != null && calls == 1) await hold.future;
    final reply = replies[(calls - 1).clamp(0, replies.length - 1)];
    return ResponseBody.fromString(
      jsonEncode(reply.body),
      reply.status,
      headers: {
        Headers.contentTypeHeader: [Headers.jsonContentType],
        ...?reply.headers,
      },
    );
  }

  @override
  void close({bool force = false}) {}
}

/// Records (and instantly completes) every backoff sleep the interceptor asks
/// for, so delay assertions never actually wait.
class _SleepRecorder {
  final List<Duration> durations = <Duration>[];

  Future<void> call(Duration duration) async {
    durations.add(duration);
  }
}

({SdkApiClient client, _ScriptedAdapter adapter, _SleepRecorder sleeps})
_client(
  List<_Reply> replies, {
  ReconnectState? reconnectState,
  _SleepRecorder? sleeps,
}) {
  final adapter = _ScriptedAdapter(replies);
  final recorder = sleeps ?? _SleepRecorder();
  final client = SdkApiClient(
    host: 'localhost',
    port: 8081,
    reconnectState: reconnectState,
    retrySleep: recorder.call,
  );
  client.dio.httpClientAdapter = adapter;
  return (client: client, adapter: adapter, sleeps: recorder);
}

Map<String, dynamic> get _ok => const {'status': 'ok'};
Map<String, dynamic> get _busy => const {'error': 'limiter'};

void main() {
  group('RL-01 rate limit absorbed (429 then 200)', () {
    test('one success, zero exceptions, exactly one retry', () async {
      final t = _client([_Reply(429, _busy), _Reply(200, _ok)]);
      final result = await t.client.getDaemonStatusRaw();

      expect(result['status'], 'ok', reason: 'caller sees a normal success');
      expect(t.adapter.calls, 2, reason: 'original + exactly one retry');
      expect(t.sleeps.durations, hasLength(1));
      t.client.dispose();
    });

    test(
      'the retried call hits the same path (not a redirect target)',
      () async {
        final t = _client([_Reply(503, _busy), _Reply(200, _ok)]);
        await t.client.getDaemonStatusRaw();
        expect(t.adapter.paths, [
          '/api/v1/daemon/status',
          '/api/v1/daemon/status',
        ]);
        t.client.dispose();
      },
    );

    test('an error-free request never retries', () async {
      final t = _client([_Reply(200, _ok)]);
      await t.client.getDaemonStatusRaw();
      expect(t.adapter.calls, 1);
      expect(t.sleeps.durations, isEmpty);
      t.client.dispose();
    });
  });

  group('RL-02 exhausted retries fail calm', () {
    test('429 x4 -> 3 retries, calm message, no 429 / slow down', () async {
      final t = _client([_Reply(429, _busy)]);
      Object? thrown;
      try {
        await t.client.getDaemonStatusRaw();
      } catch (e) {
        thrown = e;
      }

      expect(thrown, isA<SdkApiException>(), reason: 'type unchanged');
      final e = thrown as SdkApiException;
      expect(e.statusCode, 429);
      expect(
        t.adapter.calls,
        4,
        reason: '1 original + exactly 3 retries (maxRetries)',
      );
      expect(t.sleeps.durations, hasLength(3));
      expect(e.message, 'daemon is busy -- try again in a moment');
      expect(e.message, isNot(contains('429')));
      expect(e.message.toLowerCase(), isNot(contains('slow down')));
      t.client.dispose();
    });

    test('503 with an empty body also reads calm', () async {
      // Error honesty (2026-12-29): a 503 that CARRIES a message now surfaces
      // it (see sdk_client_service_unavailable_test.dart); the calm wording is
      // the fallback for a body-less busy/restarting 503 only.
      final t = _client([_Reply(503, '')]);
      Object? thrown;
      try {
        await t.client.getDaemonStatusRaw();
      } catch (e) {
        thrown = e;
      }
      final e = thrown as SdkApiException;
      expect(e.statusCode, 503);
      expect(e.message, 'daemon is busy -- try again in a moment');
      expect(e.message, isNot(contains('503')));
      expect(e.isBusy, isTrue);
      t.client.dispose();
    });

    test(
      'a non-busy status is not retried and keeps its own message',
      () async {
        final t = _client([
          _Reply(500, {'error': 'boom'}),
        ]);
        Object? thrown;
        try {
          await t.client.getDaemonStatusRaw();
        } catch (e) {
          thrown = e;
        }
        expect(t.adapter.calls, 1);
        expect((thrown as SdkApiException).message, 'boom');
        t.client.dispose();
      },
    );
  });

  group('RL-03 server hints are honored', () {
    test('Retry-After: 1 waits one second', () async {
      final t = _client([
        _Reply(
          429,
          _busy,
          headers: {
            'retry-after': ['1'],
          },
        ),
        _Reply(200, _ok),
      ]);
      await t.client.getDaemonStatusRaw();
      expect(t.sleeps.durations.single, const Duration(seconds: 1));
      t.client.dispose();
    });

    test('retry_after_ms: 300 waits 300 ms', () async {
      final t = _client([
        _Reply(429, {'retry_after_ms': 300}),
        _Reply(200, _ok),
      ]);
      await t.client.getDaemonStatusRaw();
      expect(t.sleeps.durations.single, const Duration(milliseconds: 300));
      t.client.dispose();
    });

    test('body hint wins over the header hint', () async {
      final t = _client([
        _Reply(
          429,
          {'retry_after_ms': 300},
          headers: {
            'retry-after': ['5'],
          },
        ),
        _Reply(200, _ok),
      ]);
      await t.client.getDaemonStatusRaw();
      expect(t.sleeps.durations.single, const Duration(milliseconds: 300));
      t.client.dispose();
    });

    test('no hint -> jittered exponential backoff around 200 ms', () async {
      final t = _client([_Reply(429, _busy), _Reply(200, _ok)]);
      await t.client.getDaemonStatusRaw();
      final delay = t.sleeps.durations.single;
      expect(delay.inMilliseconds, inInclusiveRange(160, 240));
      t.client.dispose();
    });

    test('backoff grows per attempt and respects the 2 s cap', () async {
      final t = _client([_Reply(429, _busy)]);
      try {
        await t.client.getDaemonStatusRaw();
      } on SdkApiException {
        // expected: exhausted
      }
      expect(t.sleeps.durations, hasLength(3));
      expect(t.sleeps.durations[0].inMilliseconds, inInclusiveRange(160, 240));
      expect(t.sleeps.durations[1].inMilliseconds, inInclusiveRange(320, 480));
      expect(t.sleeps.durations[2].inMilliseconds, inInclusiveRange(640, 960));
      expect(
        t.sleeps.durations.every((d) => d <= const Duration(seconds: 2)),
        isTrue,
      );
      t.client.dispose();
    });

    test('a hostile hint is clamped to the 2 s cap', () async {
      final t = _client([
        _Reply(429, {'retry_after_ms': 60000}),
        _Reply(200, _ok),
      ]);
      await t.client.getDaemonStatusRaw();
      expect(t.sleeps.durations.single, const Duration(seconds: 2));
      t.client.dispose();
    });
  });

  group('RL-04 in-flight GET dedupe', () {
    test('two concurrent identical GETs make one adapter call', () async {
      final t = _client([_Reply(200, _ok)]);
      t.adapter.holdFirstCall = Completer<void>();

      final first = t.client.getDaemonStatusRaw();
      final second = t.client.getDaemonStatusRaw();
      await pumpEventQueue();
      expect(
        t.adapter.calls,
        1,
        reason: 'identical in-flight GET must share one future',
      );

      t.adapter.holdFirstCall!.complete();
      final results = await Future.wait([first, second]);
      expect(results[0]['status'], 'ok');
      expect(results[1]['status'], 'ok');
      expect(t.adapter.calls, 1);
      t.client.dispose();
    });

    test(
      'dedupe is not a cache: a later GET goes to the daemon again',
      () async {
        final t = _client([
          _Reply(200, _ok),
          _Reply(200, {'status': 'ok', 'second': true}),
        ]);
        await t.client.getDaemonStatusRaw();
        final second = await t.client.getDaemonStatusRaw();
        expect(t.adapter.calls, 2, reason: 'no stale response after settle');
        expect(second['second'], isTrue);
        t.client.dispose();
      },
    );

    test('different query strings are not deduped together', () async {
      final t = _client([_Reply(200, _ok)]);
      t.adapter.holdFirstCall = Completer<void>();
      final a = t.client.getSchedulerJobHistory('job-1', limit: 10);
      final b = t.client.getSchedulerJobHistory('job-1', limit: 20);
      await pumpEventQueue();
      expect(t.adapter.calls, 2, reason: 'different query -> different key');
      t.adapter.holdFirstCall!.complete();
      await Future.wait([a, b]);
      t.client.dispose();
    });
  });

  group('RL-08 non-idempotent requests are never retried', () {
    test('POST 502 makes exactly one transport call', () async {
      final t = _client([_Reply(502, _busy), _Reply(200, _ok)]);
      Object? thrown;
      try {
        await t.client.dio.post<Map<String, dynamic>>(
          '/api/v1/chat',
          data: const {'content': 'hi'},
        );
      } catch (e) {
        thrown = e;
      }
      expect(thrown, isA<DioException>());
      expect(t.adapter.calls, 1, reason: 'a POST must not be replayed');
      expect(t.sleeps.durations, isEmpty);
      t.client.dispose();
    });

    test('PATCH 503 makes exactly one transport call', () async {
      final t = _client([_Reply(503, _busy), _Reply(200, _ok)]);
      Object? thrown;
      try {
        await t.client.dio.patch<Map<String, dynamic>>(
          '/api/v1/sessions/s1',
          data: const {'description': 'x'},
        );
      } catch (e) {
        thrown = e;
      }
      expect(thrown, isA<DioException>());
      expect(t.adapter.calls, 1, reason: 'a PATCH must not be replayed');
      expect(t.sleeps.durations, isEmpty);
      t.client.dispose();
    });

    test('PUT 503 is idempotent and still retried', () async {
      final t = _client([_Reply(503, _busy), _Reply(200, _ok)]);
      final response = await t.client.dio.put<Map<String, dynamic>>(
        '/api/v1/things/t1',
        data: const {},
      );
      expect(response.statusCode, 200);
      expect(t.adapter.calls, 2);
      t.client.dispose();
    });
  });

  group('RL-05 reconnect notifier', () {
    test('flips true during the retry and false after success', () async {
      final state = ReconnectState();
      final sleepGate = Completer<void>();
      final adapter = _ScriptedAdapter([_Reply(429, _busy), _Reply(200, _ok)]);
      final client = SdkApiClient(
        host: 'localhost',
        port: 8081,
        reconnectState: state,
        retrySleep: (d) => sleepGate.future,
      );
      client.dio.httpClientAdapter = adapter;

      expect(state.isReconnecting, isFalse);
      final future = client.getDaemonStatusRaw();
      // First transport call has answered 429; the interceptor is now
      // "sleeping" inside the gate.
      await pumpEventQueue();
      expect(adapter.calls, 1);
      expect(state.isReconnecting, isTrue, reason: 'retry in flight');
      expect(state.inFlightRetries, 1);

      sleepGate.complete();
      await future;
      expect(state.isReconnecting, isFalse, reason: 'chain ended in success');
      expect(state.inFlightRetries, 0);

      client.dispose();
      state.dispose();
    });

    test('clears again when the chain gives up', () async {
      final state = ReconnectState();
      final client = SdkApiClient(
        host: 'localhost',
        port: 8081,
        reconnectState: state,
        retrySleep: (d) async {},
      );
      client.dio.httpClientAdapter = _ScriptedAdapter([_Reply(429, _busy)]);
      try {
        await client.getDaemonStatusRaw();
      } on SdkApiException {
        // expected
      }
      expect(state.isReconnecting, isFalse, reason: 'no stuck spinner');
      expect(state.inFlightRetries, 0);
      client.dispose();
      state.dispose();
    });
  });
}
