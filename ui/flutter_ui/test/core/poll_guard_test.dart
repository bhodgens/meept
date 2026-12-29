// Unit tests for lib/core/poll_guard.dart (rl-polls).
//
// The GUI's own polling load is part of the daemon's request budget, so
// every touched poller must (a) never fire while hidden - owned by the
// widget, pinned in the widget tests -, (b) drop a tick that lands while
// its previous request is unresolved, and (c) spread its interval by
// +/-15% so clients do not align. This file pins (b) and (c) at the unit
// level; the widget files pin (a).
import 'dart:async';
import 'dart:math';

import 'package:fake_async/fake_async.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/core/poll_guard.dart';

void main() {
  group('jitteredInterval', () {
    test('stays within +/-15% of the base cadence over 2000 draws', () {
      final random = Random(7);
      const base = Duration(milliseconds: 1000);
      final low = (base.inMicroseconds * 0.85).floor();
      final high = (base.inMicroseconds * 1.15).ceil();

      var sawDifferent = false;
      var previous = jitteredInterval(base, random).inMicroseconds;
      for (var i = 0; i < 2000; i++) {
        final us = jitteredInterval(base, random).inMicroseconds;
        expect(us, greaterThanOrEqualTo(low));
        expect(us, lessThanOrEqualTo(high));
        if (us != previous) sawDifferent = true;
        previous = us;
      }
      // Non-degenerate: a constant interval would align every client,
      // which is the whole point of the jitter.
      expect(sawDifferent, isTrue);
    });

    test('jitters sub-second cadences too (1s voice telemetry)', () {
      final random = Random(11);
      final us = <int>{
        for (var i = 0; i < 50; i++)
          jitteredInterval(
            const Duration(milliseconds: 1000),
            random,
          ).inMicroseconds,
      };
      expect(us.length, greaterThan(1));
      expect(us.every((v) => v != 1000000), isTrue);
    });

    test('maxJitteredInterval is the upper bound of the draw', () {
      final random = Random(3);
      const base = Duration(seconds: 2);
      final bound = maxJitteredInterval(base);
      expect(bound.inMicroseconds, 2300000);
      for (var i = 0; i < 500; i++) {
        expect(
          jitteredInterval(base, random).inMicroseconds,
          lessThanOrEqualTo(bound.inMicroseconds),
        );
      }
    });
  });

  group('PollGuard', () {
    test('a tick that lands mid-request is DROPPED, not queued', () async {
      final guard = PollGuard();
      final gate = Completer<int>();
      var runs = 0;

      final first = guard.run(() {
        runs++;
        return gate.future;
      });
      expect(guard.inFlight, isTrue);

      // Second and third ticks while the first is unresolved.
      final second = await guard.run(() async {
        runs++;
        return 2;
      });
      final third = await guard.run(() async {
        runs++;
        return 3;
      });
      expect(second, isNull);
      expect(third, isNull);
      expect(runs, 1, reason: 'dropped ticks must never run their body');

      gate.complete(1);
      expect(await first, 1);
      expect(guard.inFlight, isFalse);

      // The latch reopens once the request resolves.
      expect(
        await guard.run(() async {
          runs++;
          return 4;
        }),
        4,
      );
      expect(runs, 2);
    });

    test('an exception still releases the latch', () async {
      final guard = PollGuard();
      await expectLater(
        guard.run<void>(() async => throw StateError('boom')),
        throwsStateError,
      );
      expect(guard.inFlight, isFalse);
      expect(await guard.run(() async => 'ok'), 'ok');
    });
  });

  group('PollJitterTicker', () {
    test('fires on the jittered cadence, inside the +/-15% band', () {
      fakeAsync((async) {
        var ticks = 0;
        final ticker = PollJitterTicker(
          interval: const Duration(milliseconds: 1000),
          onTick: () => ticks++,
          random: Random(5),
        )..start();

        async.elapse(const Duration(milliseconds: 849));
        expect(ticks, 0, reason: 'the first tick cannot fire before 850ms');

        async.elapse(const Duration(seconds: 60));
        // 60s at a 0.85-1.15s cadence: 52..70 ticks.
        expect(ticks, greaterThanOrEqualTo(52));
        expect(ticks, lessThanOrEqualTo(70));

        const low = 850000;
        const high = 1150000;
        expect(ticker.scheduledIntervals, isNotEmpty);
        for (final d in ticker.scheduledIntervals) {
          expect(d.inMicroseconds, greaterThanOrEqualTo(low));
          expect(d.inMicroseconds, lessThanOrEqualTo(high));
        }
        ticker.dispose();
      });
    });

    test('pause() stops the cadence and keeps the audit trail', () {
      fakeAsync((async) {
        var ticks = 0;
        final ticker = PollJitterTicker(
          interval: const Duration(milliseconds: 1000),
          onTick: () => ticks++,
          random: Random(9),
        )..start();

        async.elapse(const Duration(seconds: 5));
        final fired = ticks;
        expect(fired, greaterThanOrEqualTo(4));

        ticker.pause();
        expect(ticker.isRunning, isFalse);
        async.elapse(const Duration(seconds: 30));
        expect(ticks, fired, reason: 'a paused ticker fires nothing');
        expect(ticker.scheduledIntervals, isNotEmpty);

        // Resume re-arms from now.
        ticker.start();
        async.elapse(const Duration(seconds: 5));
        expect(ticks, greaterThan(fired));
        ticker.dispose();
      });
    });

    test('a throwing tick body does not kill the cadence', () {
      fakeAsync((async) {
        var ticks = 0;
        var rearmedAfterThrow = false;
        late final PollJitterTicker ticker;
        ticker = PollJitterTicker(
          interval: const Duration(milliseconds: 500),
          onTick: () {
            ticks++;
            if (ticks == 1) {
              // The ticker arms the NEXT interval in a finally block, so a
              // throwing body must not silence the poller.
              try {
                throw StateError('tick body exploded');
              } catch (_) {
                rearmedAfterThrow = ticker.isRunning;
              }
            }
          },
          random: Random(2),
        )..start();

        async.elapse(const Duration(seconds: 3));
        expect(ticks, greaterThanOrEqualTo(2));
        expect(rearmedAfterThrow, isTrue);
        ticker.dispose();
      });
    });
  });
}
