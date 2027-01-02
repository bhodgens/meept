// 429-storm regression pins (2026-12-25): the overwatch poll must cost a
// CONSTANT number of requests per cycle (one batched missions GET + the
// attention feed), independent of roster size, and the timer must back off
// the tick delay on consecutive failing ticks. Before this, the poll
// issued one missions GET per project — 30-57 projects blew the daemon's
// 120 req/min per-IP limiter every 15s, and the stale banner rendered
// Dio's multi-sentence 429 essay.
// Idiom: real OverwatchNotifier + fake Dio adapter (overwatch_board_test).
import 'dart:async';
import 'dart:convert';

import 'package:dio/dio.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/overwatch/overwatch_provider.dart';
import 'package:meept_ui/services/sdk_client.dart';

/// Counts requests per path; optionally 429s everything.
class _BudgetAdapter implements HttpClientAdapter {
  _BudgetAdapter({this.rateLimited = false});

  bool rateLimited;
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
      // 20 projects x 1 mission, all in ONE payload (batched OW-C1).
      return ResponseBody.fromString(
        jsonEncode({
          'project': null,
          'missions': [
            for (var i = 0; i < 20; i++)
              {
                'project_id': 'p$i',
                'project_name': 'p$i',
                'goal': {
                  'id': 'g-$i',
                  'employee_id': 'e',
                  'state': 'active',
                  'objective': 'o',
                },
                'tasks': const <Object>[],
              },
          ],
          'attention': const <Object>[],
        }),
        200,
        headers: _jsonHeaders,
      );
    }
    if (path == '/api/v1/attention') {
      return ResponseBody.fromString(
        jsonEncode({'items': const <Object>[]}),
        200,
        headers: _jsonHeaders,
      );
    }
    return ResponseBody.fromString('{}', 404, headers: _jsonHeaders);
  }

  @override
  void close({bool force = false}) {}
}

/// Parks the /missions leg until [started] fires, then fails it — the shape a
/// poll in flight takes when its container is disposed and the socket dies.
class _ParkedAdapter implements HttpClientAdapter {
  final Completer<void> _started = Completer<void>();
  final Completer<void> _release = Completer<void>();

  Future<void> get started => _started.future;
  void release() {
    if (!_release.isCompleted) _release.complete();
  }

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<List<int>>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    if (!_started.isCompleted) _started.complete();
    await _release.future;
    throw DioException(requestOptions: options, type: DioExceptionType.unknown);
  }

  @override
  void close({bool force = false}) {}
}

SdkApiClient _clientWith(HttpClientAdapter adapter) {
  final client = SdkApiClient(
    host: '127.0.0.1',
    port: 65432,
    apiKey: 'test-key',
    // The retry interceptor now absorbs 429/503 with backoff; this test pins
    // the overwatch cadence, so collapse the retry wait to keep the 1.6s
    // timer window deterministic.
    retrySleep: (_) async {},
  );
  client.dio.httpClientAdapter = adapter;
  return client;
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('overwatch poll budget (429 storm fix)', () {
    test('one poll cycle costs 2 requests regardless of roster size', () async {
      final adapter = _BudgetAdapter();
      final notifier = OverwatchNotifier(_clientWith(adapter));
      addTearDown(notifier.dispose);

      final ok = await notifier.refresh();
      expect(ok, isTrue);
      // 20 projects on the board, yet exactly two requests went out.
      expect(notifier.state.resultsByProject.length, 20);
      expect(adapter.hits.length, 2);
      expect(adapter.hits['/api/v1/missions'], 1);
      expect(adapter.hits['/api/v1/attention'], 1);
    });

    test(
      'a timer tick keeps the constant budget and backs off on failure',
      () async {
        final adapter = _BudgetAdapter(rateLimited: true);
        final notifier = OverwatchNotifier(_clientWith(adapter));
        addTearDown(notifier.dispose);

        expect(notifier.tickDelay, overwatchPollInterval);
        final ok = await notifier.refresh();
        expect(ok, isFalse);

        // Arm: the 1s initial tick fails -> delay doubles past the floor.
        notifier.setPollingActive(true);
        await Future<void>.delayed(const Duration(milliseconds: 1600));
        expect(
          notifier.tickDelay,
          overwatchPollInterval * 2,
          reason: 'a failing tick must back the cadence off',
        );

        // Heal the transport; manual refresh succeeds and a re-armed tick
        // resets the delay to the floor.
        adapter.rateLimited = false;
        notifier.setPollingActive(false);
        final manualOk = await notifier.refresh();
        expect(manualOk, isTrue);
        notifier.setPollingActive(true);
        await Future<void>.delayed(const Duration(milliseconds: 1600));
        expect(notifier.tickDelay, overwatchPollInterval);
        notifier.setPollingActive(false);
      },
    );

    test(
      'a refresh in flight when the notifier is disposed does not throw',
      () async {
        // The drawer's changes tab arms a 1s activation tick; under load that
        // tick's poll can still be in flight when the container is disposed
        // (test teardown or a closing screen). Before the fix the failed-leg
        // branch read `state` after the await and threw "Tried to use
        // OverwatchNotifier after dispose was called", which flaked
        // gui_change_cards_feed_test under CPU contention.
        final adapter = _ParkedAdapter();
        final notifier = OverwatchNotifier(_clientWith(adapter));

        final inFlight = notifier.refresh();
        await adapter.started;
        notifier.dispose();
        adapter.release();

        await expectLater(inFlight, completion(isFalse));
      },
    );

    test('the stale banner error is short, not a Dio essay', () async {
      final adapter = _BudgetAdapter(rateLimited: true);
      final notifier = OverwatchNotifier(_clientWith(adapter));
      addTearDown(notifier.dispose);
      await notifier.refresh();
      final err = notifier.state.error ?? '';
      expect(err.length, lessThan(120));
      expect(err.contains('validateStatus'), isFalse);
      expect(err.contains('429') || err.contains('rate limit'), isTrue);
    });
  });
}
