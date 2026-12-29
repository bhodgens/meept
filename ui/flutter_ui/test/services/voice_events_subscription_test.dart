// Unit tests for VoiceEventsSubscription (bughunt C-12): the bounded
// per-call voice.local.events poller that mirrors the CLI's
// voiceEventTracker semantics (cursor advance by assignment, silent
// error/timeout ticks, truncated gap note, found=false only ends a feed
// that was ever seen).
//
// DRIVEN BY FAKE TIME, NOT THE WALL CLOCK. The poller's cadence, its
// per-round-trip timeout and a wedged-RPC fake are all `Timer`s, so every
// poller test runs inside `fakeAsync` and advances the clock by explicit
// TICK WINDOWS ([_pumpTicks]). Each window is the ticker's own upper
// jitter bound ([maxJitteredInterval]), which by construction contains
// exactly ONE tick (two would need `2 * (1 - 15%)` of the base), so the
// number of poll round-trips a test observes is a property of the test,
// not of the machine: a loaded CI runner cannot add or drop a tick, and
// the suite costs no real waiting at all. Wall-clock sleeps here were
// both the tree's slowest suite (~38 s) and its least deterministic.
import 'dart:async';
import 'dart:math';

import 'package:fake_async/fake_async.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/core/poll_guard.dart';
import 'package:meept_ui/services/voice_service.dart';

class _ScriptedService implements VoiceServiceContract {
  _ScriptedService();

  final List<VoiceLocalEventsResult> batches = [];
  final List<int> requestedLimits = [];

  /// Cursor as RECEIVED by the service seam, in call order: the poller
  /// must thread the cursor it advanced (finding D-2 pin).
  final List<int?> requestedCursors = [];
  VoiceServiceException? error;

  /// When the script is exhausted, polls return an empty cursor echo
  /// with found set to this (mirrors a daemon answering no-new-events;
  /// set false to simulate the call being evicted/teared down).
  bool terminalFound = true;
  int _lastCursor = 0;

  @override
  Future<VoiceLocalOpenResult> open(String employeeId, String label) async {
    throw UnimplementedError();
  }

  @override
  Future<bool> end(String callId) async => true;

  @override
  Future<List<VoiceSessionRow>> status() async => const [];

  @override
  Future<VoiceLocalEventsResult> events(
    String callId, {
    int? cursor,
    int? limit,
  }) async {
    requestedLimits.add(limit ?? -1);
    requestedCursors.add(cursor);
    final err = error;
    if (err != null) throw err;
    if (batches.isNotEmpty) {
      final res = batches.removeAt(0);
      _lastCursor = res.cursor;
      return res;
    }
    // Cursor echo: no new events since _lastCursor.
    return VoiceLocalEventsResult(
      callId: callId,
      events: const [],
      cursor: _lastCursor,
      found: terminalFound,
    );
  }

  @override
  Future<String> mainConfigRaw() async => '';
}

/// Events service whose RPC hangs forever (a wedged connection): the
/// subscription must bound each round-trip itself and abandon it.
class _SlowEventsService implements VoiceServiceContract {
  int callsStarted = 0;

  @override
  Future<VoiceLocalOpenResult> open(String employeeId, String label) async {
    throw UnimplementedError();
  }

  @override
  Future<bool> end(String callId) async => true;

  @override
  Future<List<VoiceSessionRow>> status() async => const [];

  @override
  Future<VoiceLocalEventsResult> events(
    String callId, {
    int? cursor,
    int? limit,
  }) async {
    callsStarted++;
    // Longer than voiceEventsCallTimeout: the subscription's own
    // .timeout is what unblocks the tick.
    await Future<void>.delayed(voiceEventsCallTimeout * 4);
    return VoiceLocalEventsResult(
      callId: callId,
      events: const [],
      cursor: 0,
      found: true,
    );
  }

  @override
  Future<String> mainConfigRaw() async => '';
}

/// Events service whose reads stay UNRESOLVED until the test completes
/// them: the single-flight pin (a tick landing mid-read must be dropped).
class _HeldEventsService implements VoiceServiceContract {
  int calls = 0;
  final List<Completer<VoiceLocalEventsResult>> held = [];

  @override
  Future<VoiceLocalOpenResult> open(String employeeId, String label) async {
    throw UnimplementedError();
  }

  @override
  Future<bool> end(String callId) async => true;

  @override
  Future<List<VoiceSessionRow>> status() async => const [];

  @override
  Future<VoiceLocalEventsResult> events(
    String callId, {
    int? cursor,
    int? limit,
  }) {
    calls++;
    final completer = Completer<VoiceLocalEventsResult>();
    held.add(completer);
    return completer.future;
  }

  @override
  Future<String> mainConfigRaw() async => '';
}

/// Ring model mirroring the daemon's voice.local.events handler
/// (internal/rpc/voice_local.go handleEvents): rows come back only when
/// `seq > cursor`, and the result cursor echoes the request cursor when
/// nothing new was returned. The request cursor arrives through the
/// SERVICE SEAM, so this fake pins the exact value the poller threads
/// (finding D-2).
///
/// [omitCursorKey] simulates an old/foreign daemon whose reply carries no
/// `cursor` key: the Dart model parses that as 0, which must never rewind
/// the poller into re-serving rows it already delivered.
class _RingService implements VoiceServiceContract {
  /// The ring's seq space, ascending.
  final List<int> seqs = <int>[];

  /// Cursor received per events() call, in order (null = omitted).
  final List<int?> cursors = <int?>[];

  /// Also record the call id per request (the poller must bind the
  /// cursor to ONE call).
  final List<String> callIds = <String>[];

  bool omitCursorKey = false;

  @override
  Future<VoiceLocalOpenResult> open(String employeeId, String label) async {
    throw UnimplementedError();
  }

  @override
  Future<bool> end(String callId) async => true;

  @override
  Future<List<VoiceSessionRow>> status() async => const [];

  @override
  Future<VoiceLocalEventsResult> events(
    String callId, {
    int? cursor,
    int? limit,
  }) async {
    cursors.add(cursor);
    callIds.add(callId);
    final from = cursor ?? 0;
    final fresh = seqs.where((s) => s > from).toList(growable: false);
    var highest = from;
    for (final s in fresh) {
      if (s > highest) highest = s;
    }
    return VoiceLocalEventsResult(
      callId: callId,
      events: [for (final s in fresh) _ev(s, 'heard', text: 'r$s')],
      cursor: omitCursorKey ? 0 : highest,
      found: true,
    );
  }

  @override
  Future<String> mainConfigRaw() async => '';
}

/// Advances the fake clock until [sub] has fired exactly [ticks] more ticks,
/// stopping ON the tick that satisfies the count. This is the deterministic
/// seam: the assertion is on TICK COUNT, and the amount of fake time needed
/// is whatever the jitter drew — a slow host cannot add or drop a tick.
void _pumpTicks(FakeAsync async, VoiceEventsSubscription sub, int ticks) {
  const step = Duration(milliseconds: 50);
  for (var i = 0; i < ticks; i++) {
    final before = sub.scheduledIntervals.length;
    var steps = 0;
    while (sub.scheduledIntervals.length == before) {
      async.elapse(step);
      async.flushMicrotasks();
      if (++steps > 100) {
        fail('no poll tick within 5s of fake time');
      }
    }
  }
}

/// Advances [windows] full jitter windows WITHOUT expecting a tick (the
/// "nothing may happen here" assertions: a hidden or stopped feed).
void _elapseWindows(FakeAsync async, int windows) {
  for (var i = 0; i < windows; i++) {
    async.elapse(maxJitteredInterval(voiceEventsPollInterval));
    async.flushMicrotasks();
  }
}

/// The ticks [VoiceEventsSubscription] has actually fired so far, read
/// from the ticker's audit trail (one armed interval per tick, plus the
/// one armed for the next).
int _tickCount(VoiceEventsSubscription sub) {
  final armed = sub.scheduledIntervals.length;
  return armed == 0 ? 0 : armed - 1;
}

VoiceCallEvent _ev(int seq, String kind, {String text = ''}) {
  return VoiceCallEvent(
    seq: seq,
    kind: kind,
    at: '2026-11-07T12:00:01Z',
    text: text,
  );
}

void main() {
  test('fromEvent renders CLI-shaped lines (voiceEventRender parity)', () {
    String line(
      String kind, {
      String text = '',
      int words = 0,
      int ms = 0,
      String reason = '',
      String source = '',
    }) {
      return VoiceEventRow.fromEvent(
        VoiceCallEvent(
          seq: 1,
          kind: kind,
          at: '2026-11-07T12:34:56.789Z',
          text: text,
          words: words,
          ms: ms,
          reason: reason,
          source: source,
        ),
      ).line;
    }

    expect(line('heard', text: 'hi'), '12:34:56 heard: hi');
    // Speaker attribution (additive): a source-carrying said row names
    // the voice; the old-daemon shape ('' source) stays plain.
    expect(line('said', text: 'Sure.'), '12:34:56 said: Sure.');
    expect(
      line('said', text: 'One moment.', source: 'clip'),
      '12:34:56 said (clip): One moment.',
    );
    expect(
      line('said', text: 'How can I help?', source: 'qwen3'),
      '12:34:56 said (qwen3): How can I help?',
    );
    expect(
      line('said', text: 'How can I help?', source: 'qwen3/vc_ce7d47c6'),
      '12:34:56 said (qwen3/vc_ce7d47c6): How can I help?',
    );
    // Haru's self-text speech + the deaf call (mirror the CLI lines).
    expect(
      line('haru_said', text: 'hey! hi!'),
      '12:34:56 [haru] said: hey! hi!',
    );
    expect(
      line('stt_deaf', reason: 'dial tcp: connect refused'),
      '12:34:56 STT UNAVAILABLE (deaf call): dial tcp: connect refused',
    );
    expect(
      line('stt_deaf'),
      '12:34:56 STT UNAVAILABLE (deaf call): stt stream open permanently failed',
    );
    expect(
      line('prompt_dispatch', text: 'ok', words: 3),
      '12:34:56 thinking (3 words): ok',
    );
    expect(
      line('turn_final', words: 12, ms: 850),
      '12:34:56 replied (12 words, 850ms)',
    );
    expect(line('barge_in'), '12:34:56 >> barge-in');
    expect(
      line('call_ended', reason: 'user hangup'),
      '12:34:56 call ended: user hangup',
    );
    expect(line('prompt_held', text: 'x'), '12:34:56 held (peer speaking): x');
    expect(line('prompt_released', text: 'x'), '12:34:56 released: x');
    expect(
      line('prompt_dropped', reason: 'superseded', text: 'x'),
      '12:34:56 dropped (superseded): x',
    );
    // Unknown kinds render the raw kind.
    expect(line('floor_watchdog'), '12:34:56 floor_watchdog');
  });

  test('haru leg kinds render at TUI parity (leaf 06 T2)', () {
    String line(String kind, {String reason = ''}) {
      return VoiceEventRow.fromEvent(
        VoiceCallEvent(
          seq: 1,
          kind: kind,
          at: '2026-11-29T10:01:02.000Z',
          reason: reason,
        ),
      ).line;
    }

    // These strings are pinned byte-exact against the TUI mirror
    // (internal/tui/haru_status.go haruKindLabels). The TUI Go test
    // TestHaruLineDartParitySource greps this file for the same
    // strings — change both in the same commit.
    expect(line('haru_leg_attached'), '10:01:02 haru: leg attached');
    expect(
      line('haru_duck_start'),
      '10:01:02 haru: duck start (employee speaking)',
    );
    expect(line('haru_duck_end'), '10:01:02 haru: duck end');
    expect(line('haru_inject_done'), '10:01:02 haru: inject done');
    expect(
      line('haru_duck_cap_reengaged'),
      '10:01:02 haru: duck cap hit, haru re-engaged',
    );
    expect(line('haru_resume'), '10:01:02 haru: resumed');
    expect(
      line('haru_resume', reason: 'barge-in clear'),
      '10:01:02 haru: resumed (barge-in clear)',
    );
    expect(
      line('haru_pool_unavailable'),
      '10:01:02 haru: pool unavailable, call continues on cascade leg',
    );
    // Omni leg degrade (bughunt 2026-12-11 F5/M25): omni_leg_closed
    // renders the TUI parity strings (internal/tui/omni_status.go).
    // The Go test TestOmniLineDartParitySource greps this file for the
    // same strings — change both in the same commit. RED-PROOF:
    // deleting the Dart string fails the Go parity test; deleting the
    // Go string fails this expect.
    expect(
      line('omni_leg_closed'),
      '10:01:02 omni: leg closed, call continues on cascade',
    );
    expect(
      line('omni_leg_closed', reason: 'Session Closed by Vendor'),
      '10:01:02 omni: leg closed (session closed by vendor)',
    );
    // Every haru line is lowercase (repo UI rule).
    for (final kind in const [
      'haru_leg_attached',
      'haru_duck_start',
      'haru_duck_end',
      'haru_inject_done',
      'haru_duck_cap_reengaged',
      'haru_resume',
      'haru_pool_unavailable',
    ]) {
      final rendered = line(kind);
      expect(
        rendered,
        rendered.toLowerCase(),
        reason: 'kind $kind not lowercase',
      );
    }
  });

  test('barge-in rows expose the attention marker; synthetic kinds do not', () {
    final barge = VoiceEventRow.fromEvent(_ev(1, 'barge_in'));
    expect(barge.isBargeIn, isTrue);
    const gap = VoiceEventRow(kind: VoiceEventRow.gapKind, line: 'x');
    expect(gap.isBargeIn, isFalse);
    const ended = VoiceEventRow(kind: VoiceEventRow.endedKind, line: 'x');
    expect(ended.isBargeIn, isFalse);
  });

  test('wire decode: fromJson tolerates omitted kind-dependent fields', () {
    final res = VoiceLocalEventsResult.fromJson({
      'call_id': 'c1',
      'events': [
        {
          'seq': 7,
          'kind': 'heard',
          'at': '2026-11-07T12:00:00.123456789Z',
          'text': 'hey',
        },
        {'seq': 8, 'kind': 'turn_final', 'at': 'x', 'words': 4, 'ms': 300},
      ],
      'cursor': 8,
      'found': true,
    });
    expect(res.callId, 'c1');
    expect(res.cursor, 8);
    expect(res.found, isTrue);
    expect(res.truncated, isFalse);
    expect(res.hasMore, isFalse);
    expect(res.events, hasLength(2));
    expect(res.events[0].seq, 7);
    expect(res.events[0].text, 'hey');
    expect(res.events[0].words, 0);
    expect(res.events[1].words, 4);
    expect(res.events[1].ms, 300);
  });

  test('subscription: appends rows once, advances cursor by assignment, '
      'never re-appends an empty poll', () {
    fakeAsync((async) {
      final service = _ScriptedService()
        ..batches.add(
          VoiceLocalEventsResult(
            callId: 'c1',
            events: [_ev(1, 'heard', text: 'a')],
            cursor: 1,
            found: true,
          ),
        );
      final seen = <VoiceEventRow>[];
      final sub = VoiceEventsSubscription(
        voiceService: service,
        callId: 'c1',
        onRows: seen.addAll,
      )..start();

      // Six ticks: the first consumes the batch, the other five see only
      // the echoed (empty) reply and must append nothing. The count is
      // tick-driven, so a slow host cannot shorten or lengthen it.
      _pumpTicks(async, sub, 6);
      expect(_tickCount(sub), 6, reason: 'six poll ticks fired');
      expect(service.requestedLimits, hasLength(6));
      final heardRows = seen.where((r) => r.line.contains('heard: a')).length;
      expect(heardRows, 1);
      expect(sub.cursor, 1);
      expect(sub.ended, isFalse);
      // limit stays unset by default (the CLI leaves it unset too).
      expect(service.requestedLimits.first, -1);
      sub.stop();
    });
  });

  test('subscription: truncated batch surfaces a gap note row', () {
    fakeAsync((async) {
      final service = _ScriptedService()
        ..batches.add(
          VoiceLocalEventsResult(
            callId: 'c1',
            events: [_ev(2, 'heard', text: 'b')],
            cursor: 2,
            truncated: true,
            found: true,
          ),
        );
      final seen = <VoiceEventRow>[];
      final sub = VoiceEventsSubscription(
        voiceService: service,
        callId: 'c1',
        onRows: seen.addAll,
      )..start();

      _pumpTicks(async, sub, 3);
      expect(seen.where((r) => r.kind == VoiceEventRow.gapKind), hasLength(1));
      expect(seen.any((r) => r.line.contains('backlog truncated')), isTrue);
      sub.stop();
    });
  });

  test('subscription: one RPC round-trip per tick, bounded by '
      'voiceEventsCallTimeout', () {
    fakeAsync((async) {
      final service = _SlowEventsService();
      final seen = <VoiceEventRow>[];
      final sub = VoiceEventsSubscription(
        voiceService: service,
        callId: 'c1',
        onRows: seen.addAll,
      )..start();

      // Two ticks in: one call started and still in flight (the fake's own
      // latency is a Timer, so fake time drives it too).
      _pumpTicks(async, sub, 2);
      expect(service.callsStarted, 1);
      expect(seen, isEmpty); // nothing printed while the call is in flight
      // The bound fires 5s after the tick began; the abandoned future's
      // late completion prints nothing even after the tick moved on.
      async.elapse(voiceEventsCallTimeout + const Duration(milliseconds: 2500));
      async.flushMicrotasks();
      expect(seen, isEmpty); // abandoned window: never prints
      expect(sub.ended, isFalse);
      expect(service.callsStarted, greaterThanOrEqualTo(2)); // retry next tick
      sub.stop();
    });
  });

  test('subscription: found=false before any event keeps ticking '
      '(lazy ring), found=false after events ends the feed', () {
    fakeAsync((async) {
      // Batch 1: found=false at cursor 0 (ring not yet created) - must
      // NOT end the feed. Batch 2: real events. Then every later poll
      // returns the evicted envelope (found=false) - with events
      // consumed, the feed must end with one ended row.
      final service = _ScriptedService()
        ..terminalFound = false
        ..batches.addAll([
          const VoiceLocalEventsResult(
            callId: 'c1',
            events: [],
            cursor: 0,
            found: false,
          ),
          VoiceLocalEventsResult(
            callId: 'c1',
            events: [_ev(1, 'heard', text: 'c')],
            cursor: 1,
            found: true,
          ),
        ]);
      final seen = <VoiceEventRow>[];
      final sub = VoiceEventsSubscription(
        voiceService: service,
        callId: 'c1',
        onRows: seen.addAll,
      )..start();

      // Tick 1: found=false at cursor 0 -> the lazy ring keeps polling.
      _pumpTicks(async, sub, 1);
      expect(sub.ended, isFalse);
      expect(seen, isEmpty);
      // Tick 2: the real event lands, the feed is still alive.
      _pumpTicks(async, sub, 1);
      expect(sub.ended, isFalse);
      expect(seen.any((r) => r.line.contains('heard: c')), isTrue);
      // Tick 3: found=false with events already consumed -> the feed ends.
      _pumpTicks(async, sub, 1);
      expect(sub.ended, isTrue);
      expect(
        seen.where((r) => r.kind == VoiceEventRow.endedKind),
        hasLength(1),
      );
      // The ended subscription makes no further requests: the ticker is
      // stopped, so this is a blind advance (no tick can fire).
      final callsAtEnd = service.requestedLimits.length;
      _elapseWindows(async, 3);
      expect(service.requestedLimits.length, callsAtEnd);
      sub.stop();
    });
  });

  test('subscription: errored ticks are silent and retried next cycle', () {
    fakeAsync((async) {
      final service = _ScriptedService()
        ..error = const VoiceServiceException(message: 'boom', statusCode: 500);
      final seen = <VoiceEventRow>[];
      final sub = VoiceEventsSubscription(
        voiceService: service,
        callId: 'c1',
        onRows: seen.addAll,
      )..start();

      _pumpTicks(async, sub, 6);
      expect(seen, isEmpty);
      expect(sub.ended, isFalse);
      // The error path never kills the poller: every tick retried.
      expect(service.requestedLimits.length, greaterThanOrEqualTo(2));
      sub.stop();
    });
  });

  // ---------------------------------------------------------------------
  // rl-polls: the poller's own load on the daemon's request budget.
  // ---------------------------------------------------------------------

  test('subscription: a hidden (never activated) feed issues NO request '
      'and resumes on activation', () {
    fakeAsync((async) {
      final service = _ScriptedService();
      final seen = <VoiceEventRow>[];
      final sub = VoiceEventsSubscription(
        voiceService: service,
        callId: 'c1',
        onRows: seen.addAll,
      );

      // Constructed but not activated: the visibility gate keeps the ticker
      // cold, so a page that is mounted-but-hidden costs zero requests. No
      // tick is expected, so this is a blind advance, not a tick pump.
      _elapseWindows(async, 3);
      expect(sub.isActive, isFalse);
      expect(_tickCount(sub), 0, reason: 'no window armed while hidden');
      expect(service.requestedLimits, isEmpty);
      expect(seen, isEmpty);

      // Shown: the cadence arms.
      sub.setActive(true);
      _pumpTicks(async, sub, 2);
      expect(sub.isActive, isTrue);
      expect(service.requestedLimits, isNotEmpty);

      // Hidden again: the count freezes (paused, not merely slowed).
      sub.setActive(false);
      final frozen = service.requestedLimits.length;
      _elapseWindows(async, 3);
      expect(service.requestedLimits.length, frozen);
      sub.stop();
    });
  });

  test('subscription: a tick that fires while the previous read is '
      'unresolved is DROPPED (one in flight at most)', () {
    fakeAsync((async) {
      final service = _HeldEventsService();
      final sub = VoiceEventsSubscription(
        voiceService: service,
        callId: 'c1',
        onRows: (_) {},
      )..start();

      // Three ticks pass with the first read still unresolved: the guard
      // drops every tick instead of stacking overlapping RPCs.
      _pumpTicks(async, sub, 3);
      expect(_tickCount(sub), 3, reason: 'three ticks fired, three dropped');
      expect(service.calls, 1);
      expect(service.held, hasLength(1));

      // Resolving it reopens the latch: the next tick goes through.
      service.held.single.complete(
        VoiceLocalEventsResult(
          callId: 'c1',
          events: [_ev(1, 'heard', text: 'x')],
          cursor: 1,
          found: true,
        ),
      );
      _pumpTicks(async, sub, 3);
      expect(service.calls, greaterThanOrEqualTo(2));
      sub.stop();
    });
  });

  test('subscription: cadence holds at the 1s base within the +/-15% '
      'jitter band', () {
    // rl-polls: 500ms -> 1000ms halves this poller's 120 req/min, and the
    // cadence must stay inside the jitter band rather than collapsing.
    expect(voiceEventsPollInterval, const Duration(milliseconds: 1000));

    fakeAsync((async) {
      final service = _ScriptedService();
      final sub = VoiceEventsSubscription(
        voiceService: service,
        callId: 'c1',
        onRows: (_) {},
        random: Random(4),
      )..start();

      // Five exact tick windows: the armed interval for every one of them
      // is inside the band, so five ticks is the count by construction.
      _pumpTicks(async, sub, 5);

      final scheduled = sub.scheduledIntervals;
      expect(scheduled.length, greaterThanOrEqualTo(4));
      expect(_tickCount(sub), 5, reason: 'five ticks fired');
      final low = (voiceEventsPollInterval.inMicroseconds * 0.85).floor();
      final high = (voiceEventsPollInterval.inMicroseconds * 1.15).ceil();
      for (final d in scheduled) {
        expect(d.inMicroseconds, greaterThanOrEqualTo(low));
        expect(d.inMicroseconds, lessThanOrEqualTo(high));
      }
      // Non-degenerate jitter: identical intervals would re-align clients.
      expect(scheduled.toSet().length, greaterThan(1));
      // And the requests kept flowing on that cadence.
      expect(service.requestedLimits, isNotEmpty);
      sub.stop();
    });
  });

  // ---------------------------------------------------------------------
  // finding D-2: the poller advances a cursor AND sends it.
  // ---------------------------------------------------------------------
  group('voice.local.events cursor threading (finding D-2)', () {
    test('pin 1: the first poll sends NO cursor', () {
      fakeAsync((async) {
        final ring = _RingService()..seqs.addAll([1, 2]);
        final sub = VoiceEventsSubscription(
          voiceService: ring,
          callId: 'c1',
          onRows: (_) {},
        )..start();

        _pumpTicks(async, sub, 1);
        expect(ring.cursors, hasLength(1));
        expect(ring.cursors.first, isNull);
        expect(ring.callIds.first, 'c1');
        // The seam was handed the from-the-beginning value; the service is
        // what keeps the key off the wire (pinned in the VoiceService
        // suite).
        expect(sub.cursor, 2, reason: 'first batch consumed');
        sub.stop();
      });
    });

    test('pin 2: the next poll carries the cursor the response carried', () {
      fakeAsync((async) {
        final ring = _RingService()..seqs.addAll([1, 2, 3]);
        final sub = VoiceEventsSubscription(
          voiceService: ring,
          callId: 'c1',
          onRows: (_) {},
        )..start();

        _pumpTicks(async, sub, 2);
        expect(ring.cursors, hasLength(2));
        expect(ring.cursors[0], isNull);
        expect(ring.cursors[1], 3);
        // The echoed poll (nothing new) keeps sending it: a poller that
        // dropped the cursor after an empty batch would re-read the ring.
        _pumpTicks(async, sub, 1);
        expect(ring.cursors, hasLength(3));
        expect(ring.cursors[2], 3);
        expect(sub.cursor, 3);
        sub.stop();
      });
    });

    test('pin 3: switching the call id starts from NO cursor', () {
      fakeAsync((async) {
        final ringA = _RingService()..seqs.addAll([1, 2, 3]);
        final subA = VoiceEventsSubscription(
          voiceService: ringA,
          callId: 'c1',
          onRows: (_) {},
        )..start();
        _pumpTicks(async, subA, 2);
        expect(subA.cursor, 3);

        // A call-id switch is a NEW subscription (the voice page keys one
        // per live call id): the ring's seq space is per-call, so c2's
        // first poll must not carry c1's cursor.
        final ringB = _RingService()..seqs.addAll([1, 2]);
        final subB = VoiceEventsSubscription(
          voiceService: ringB,
          callId: 'c2',
          onRows: (_) {},
        )..start();

        _pumpTicks(async, subB, 1);
        expect(ringB.cursors, hasLength(1));
        expect(ringB.cursors.first, isNull);
        expect(ringB.callIds.first, 'c2');
        // And c1's poller kept its own progress, untouched by the switch.
        expect(subA.cursor, 3);
        subA.stop();
        subB.stop();
      });
    });

    test('pin 4: a response WITHOUT a cursor never rewinds the poller', () {
      fakeAsync((async) {
        // Daemon contract at this HEAD (internal/rpc/voice_local.go
        // handleEvents): the result's `cursor` key has NO omitempty and is
        // seeded from the request, so a conforming daemon ALWAYS echoes it.
        // A reply with no key (legacy/foreign peer) parses as 0; advancing
        // by assignment would drop the poller to 0 and re-read the whole
        // ring. The poller therefore advances monotonically - the TUI's
        // `if res.Cursor > m.eventsCursor` rule.
        final ring = _RingService()..seqs.addAll([1, 2, 3]);
        final seen = <VoiceEventRow>[];
        final sub = VoiceEventsSubscription(
          voiceService: ring,
          callId: 'c1',
          onRows: seen.addAll,
        )..start();

        // Phase 1: a conforming daemon - the cursor advances to 3.
        _pumpTicks(async, sub, 2);
        expect(ring.cursors, hasLength(2));
        expect(ring.cursors[1], 3);

        // Phase 2: the peer starts omitting the key mid-call.
        ring.omitCursorKey = true;
        _pumpTicks(async, sub, 2);
        expect(ring.cursors, hasLength(4));

        // The request cursor never moved backwards, so the ring never
        // resent rows 1..3.
        expect(
          ring.cursors.skip(1).every((c) => c == 3),
          isTrue,
          reason: 'request cursors after the first = ${ring.cursors}',
        );
        expect(sub.cursor, 3);
        for (final seq in [1, 2, 3]) {
          expect(
            seen.where((r) => r.line.contains('heard: r$seq')).length,
            1,
            reason: 'row $seq must be consumed exactly once',
          );
        }
        sub.stop();
      });
    });
  });
}
