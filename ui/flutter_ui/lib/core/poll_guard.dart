// poll_guard.dart - shared polling hygiene for GUI timers (rl-polls).
//
// The GUI's own pollers are part of the daemon's request budget: every
// timer that interpolates a daemon RPC must
//
//  1. not fire while its surface is hidden (the caller owns this through
//     Visibility.of / TickerMode plus pause()/resume() - see
//     agents_list_tab.dart and features/tasks/tasks_section.dart for the
//     pattern),
//  2. drop a tick that lands while its OWN previous request is still
//     unresolved - dropped, never queued ([PollGuard]),
//  3. spread its interval, so N clients do not align ticks on the same
//     millisecond ([jitteredInterval], [PollJitterTicker]).
//
// Keep this file dumb and dependency-free apart from dart:async/dart:math
// so unit tests can drive it with fake_async directly.
import 'dart:async';
import 'dart:math';

import 'package:flutter/foundation.dart';

/// Jitter applied to every poll interval: +/- 15% of the base cadence.
const double pollJitterFraction = 0.15;

/// [base] scaled by a random factor in `[1 - fraction, 1 + fraction]`.
///
/// The fraction is applied to MICROSECONDS so sub-second cadences (the
/// 1s voice telemetry poll) jitter as well as multi-second ones.
Duration jitteredInterval(
  Duration base,
  Random random, {
  double fraction = pollJitterFraction,
}) {
  final span = (base.inMicroseconds * fraction).round();
  if (span <= 0) return base;
  final delta = random.nextInt(span * 2 + 1) - span;
  return Duration(microseconds: base.inMicroseconds + delta);
}

/// Largest interval [jitteredInterval] can return for [base] (rounded up).
///
/// This is the window a test must pump to guarantee one tick fired.
Duration maxJitteredInterval(
  Duration base, {
  double fraction = pollJitterFraction,
}) {
  return Duration(microseconds: (base.inMicroseconds * (1 + fraction)).ceil());
}

/// Single-flight latch: a tick that fires while the previous request from
/// the SAME poller is unresolved is DROPPED, not queued.
///
/// This is the shared form of the hand-rolled `bool _inFlight` flags the
/// GUI pollers each grew separately (POL-04 and friends). It is
/// deliberately tiny: the poller calls [run] and ignores the null result.
class PollGuard {
  bool _inFlight = false;

  /// True while a [run] body is unresolved (test pin).
  bool get inFlight => _inFlight;

  /// Runs [task] unless a previous run has not finished; returns null when
  /// the call was dropped. Exceptions propagate to the caller unchanged.
  Future<T?> run<T>(Future<T> Function() task) async {
    if (_inFlight) return null;
    _inFlight = true;
    try {
      return await task();
    } finally {
      _inFlight = false;
    }
  }
}

/// Self-re-arming ticker whose EVERY interval is jittered.
///
/// A `Timer.periodic` fires on a fixed cadence, so every client that
/// starts on the same second keeps colliding forever; this arms a one-shot
/// timer per cycle with [jitteredInterval]. [pause] stops it without
/// losing the audit trail, [start] resumes, and [scheduledIntervals]
/// carries the last scheduled durations so tests can pin the bounds.
class PollJitterTicker {
  PollJitterTicker({
    required Duration interval,
    required VoidCallback onTick,
    Random? random,
    double fraction = pollJitterFraction,
  }) : _base = interval,
       _onTick = onTick,
       _random = random ?? Random(),
       _fraction = fraction;

  final Duration _base;
  final VoidCallback _onTick;
  final Random _random;
  final double _fraction;

  /// Scheduled intervals kept for the audit trail (bounded ring).
  static const int _historyLimit = 32;

  final List<Duration> _scheduled = <Duration>[];
  Timer? _timer;
  bool _running = false;

  /// The UNJITTERED cadence this ticker was built with.
  Duration get interval => _base;

  /// True while a tick is armed (test pin).
  bool get isRunning => _running;

  /// The durations scheduled so far, oldest first (bounded).
  List<Duration> get scheduledIntervals => List.unmodifiable(_scheduled);

  /// Arms the ticker. Idempotent: a second call while running is a no-op.
  void start() {
    if (_running) return;
    _running = true;
    _arm();
  }

  /// Stops ticking. The interval history is KEPT so a resumed ticker still
  /// reports its full jitter record.
  void pause() {
    _running = false;
    _timer?.cancel();
    _timer = null;
  }

  /// Terminal stop; same as [pause] (kept for symmetry with the disposal
  /// sites that read better as dispose()).
  void dispose() => pause();

  void _arm() {
    if (!_running) return;
    final next = jitteredInterval(_base, _random, fraction: _fraction);
    _scheduled.add(next);
    if (_scheduled.length > _historyLimit) {
      _scheduled.removeAt(0);
    }
    _timer = Timer(next, () {
      _timer = null;
      if (!_running) return;
      try {
        _onTick();
      } finally {
        // Re-arm AFTER the tick so the next interval starts at fire time;
        // a throwing tick body must not kill the cadence.
        _arm();
      }
    });
  }
}
