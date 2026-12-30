// Error honesty (2026-12-29): the rate-limit wave mapped EVERY 429/502/503/504
// to the fixed string 'daemon is busy -- try again in a moment', discarding the
// server's own message. That made a PERMANENT 503 - "calendar service not
// available", which every /api/v1/calendar/* route answers when the daemon
// booted with `calendar.enabled = false` - read as a transient busy signal.
// Nothing is busy, and retrying never helps: the operator chases a false
// "try again in a moment" forever instead of switching the feature on.
//
// Pins, one per requirement:
//   EH-01  503 {"error":"calendar service not available"} surfaces THAT text
//          (typed as serviceUnavailable), never the calm wording.
//   EH-02  429 still reads calm after the retries are exhausted - even when the
//          limiter's body carries text (the rate-limit contract survives).
//   EH-03  a 503 with an EMPTY body still gets the calm fallback.
//   EH-04  a transient 503 with its own text (no "service not available")
//          surfaces that text and is still retried.
//   EH-05  the permanent 503 is not retried at all: one transport call.
import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/services/sdk_client.dart';

/// One canned HTTP reply.
class _Reply {
  const _Reply(
    this.status,
    this.body, {
    this.contentType = Headers.jsonContentType,
  });

  final int status;

  /// A String body (sent verbatim) or a Map (JSON-encoded).
  final Object body;
  final String contentType;
}

/// Walks a reply script, one entry per transport call (the last entry
/// repeats) and counts every call, so attempt-count assertions are measured at
/// the transport, not taken from the interceptor's own bookkeeping.
class _ScriptedAdapter implements HttpClientAdapter {
  _ScriptedAdapter(this.replies);

  final List<_Reply> replies;
  int calls = 0;

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<Uint8List>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    calls++;
    final reply = replies[(calls - 1).clamp(0, replies.length - 1)];
    final body = reply.body is String
        ? reply.body as String
        : jsonEncode(reply.body);
    return ResponseBody.fromString(
      body,
      reply.status,
      headers: {
        Headers.contentTypeHeader: [reply.contentType],
      },
    );
  }

  @override
  void close({bool force = false}) {}
}

/// Records backoff waits instead of sleeping, so no test actually waits.
class _SleepRecorder {
  final List<Duration> durations = <Duration>[];

  Future<void> call(Duration duration) async {
    durations.add(duration);
  }
}

({SdkApiClient client, _ScriptedAdapter adapter, List<Duration> sleeps})
_client(List<_Reply> replies) {
  final adapter = _ScriptedAdapter(replies);
  final sleeps = _SleepRecorder();
  final client = SdkApiClient(
    host: 'localhost',
    port: 8081,
    retrySleep: sleeps.call,
  );
  client.dio.httpClientAdapter = adapter;
  return (client: client, adapter: adapter, sleeps: sleeps.durations);
}

Future<SdkApiException> _calendarError(
  _ScriptedAdapter adapter,
  SdkApiClient client,
) async {
  try {
    await client.getCalendarTodayRaw();
  } on SdkApiException catch (e) {
    return e;
  }
  fail('expected SdkApiException');
}

void main() {
  group('EH-01 a permanent 503 surfaces the server message', () {
    test('calendar 503 is NOT reported as "daemon is busy"', () async {
      final t = _client([
        const _Reply(503, {'error': 'calendar service not available'}),
      ]);
      final e = await _calendarError(t.adapter, t.client);

      expect(e.statusCode, 503);
      expect(
        e.message,
        'calendar service not available',
        reason: 'the server said why; that text must reach the user',
      );
      expect(e.message, isNot(contains('daemon is busy')));
      expect(e.isServiceUnavailable, isTrue);
      expect(e.isBusy, isFalse);
      expect(e.serverMessage, 'calendar service not available');
      t.client.dispose();
    });

    test('the typed marker does not depend on the feature name', () async {
      // Any feature gated off answers the same shape; the marker must hold for
      // every "<feature> service not available" body, not just calendar.
      final t = _client([
        const _Reply(503, {'error': 'prompts service not available'}),
      ]);
      final e = await _calendarError(t.adapter, t.client);
      expect(e.message, 'prompts service not available');
      expect(e.isServiceUnavailable, isTrue);
      t.client.dispose();
    });
  });

  group('EH-02 429 keeps the calm wording', () {
    test(
      'exhausted 429 reads calm even with limiter text in the body',
      () async {
        final t = _client([
          const _Reply(429, {'error': 'limiter'}),
        ]);
        final e = await _calendarError(t.adapter, t.client);

        expect(e.statusCode, 429);
        expect(e.message, 'daemon is busy -- try again in a moment');
        expect(e.message, isNot(contains('429')));
        expect(e.message.toLowerCase(), isNot(contains('slow down')));
        expect(e.isBusy, isTrue);
        expect(e.isServiceUnavailable, isFalse);
        expect(t.adapter.calls, 4, reason: '1 original + 3 retries');
        expect(t.sleeps, hasLength(3));
        t.client.dispose();
      },
    );
  });

  group('EH-03 an empty 503 body keeps the calm fallback', () {
    test('empty text body -> calm wording, busy kind', () async {
      final t = _client([
        const _Reply(503, '', contentType: 'text/plain; charset=utf-8'),
      ]);
      final e = await _calendarError(t.adapter, t.client);

      expect(e.statusCode, 503);
      expect(e.message, 'daemon is busy -- try again in a moment');
      expect(e.isBusy, isTrue);
      expect(e.isServiceUnavailable, isFalse);
      expect(e.serverMessage, isNull);
      t.client.dispose();
    });

    test('an envelope with no message -> calm wording', () async {
      final t = _client([
        const _Reply(503, {'code': 'x'}),
      ]);
      final e = await _calendarError(t.adapter, t.client);
      expect(e.message, 'daemon is busy -- try again in a moment');
      expect(e.isBusy, isTrue);
      t.client.dispose();
    });
  });

  group('EH-04 a transient 503 still surfaces text and still retries', () {
    test('503 with its own message -> that message, retried once', () async {
      final t = _client([
        const _Reply(503, {'error': 'upstream overloaded'}),
        const _Reply(200, {'events': <Object>[]}),
      ]);
      final result = await t.client.getCalendarTodayRaw();

      expect(result['events'], isEmpty);
      expect(t.adapter.calls, 2, reason: 'transient 503 is still retried');
      expect(t.sleeps, hasLength(1));
      t.client.dispose();
    });

    test('502 with a message surfaces the message', () async {
      final t = _client([
        const _Reply(502, {'error': 'bad gateway'}),
      ]);
      final e = await _calendarError(t.adapter, t.client);
      expect(e.statusCode, 502);
      expect(e.message, 'bad gateway');
      expect(e.isServiceUnavailable, isFalse);
      t.client.dispose();
    });
  });

  group('EH-05 the permanent 503 is not retried', () {
    test('exactly one transport call for the switch-off 503', () async {
      final t = _client([
        const _Reply(503, {'error': 'calendar service not available'}),
      ]);
      await _calendarError(t.adapter, t.client);

      expect(t.adapter.calls, 1, reason: 'a permanent 503 must not be retried');
      expect(t.sleeps, isEmpty);
      t.client.dispose();
    });
  });
}
