// ActivityRecentPanel polling-load guards (rl-polls).
//
// The 2s activity/recent poll was the one 2s GUI poller with no visibility
// gate: a panel kept alive in a hidden IndexedStack child kept hammering
// the daemon. These pins hold the panel to the three rules every touched
// poller obeys:
//
//  (a) NO request while the surface is hidden,
//  (b) at most ONE in-flight request (a tick landing on an unresolved
//      fetch is dropped, never queued),
//  (c) cadence preserved at the 2s base (bounds proven in
//      test/core/poll_guard_test.dart; here the flow itself).
//
// TICK COUNT, NOT WINDOW WIDTH (flake2 lesson). Every count here is a count
// of TICKS, and a max-jitter window is not one tick: after a fire the next
// one is armed only `base * 0.85` later, so a single `maxJitteredInterval`
// pump can carry two ticks and turn `Expected: <2>` into `Actual: <3>`
// whenever the draw lands the first of them early in the window. Ticks are
// therefore driven one at a time by [_pumpNextPoll], which steps the fake
// clock until the panel actually issues its next fetch and then stops. The
// upper-bound window survives only where extra ticks are HARMLESS (the
// dropped-while-in-flight pin, where every tick is dropped by the latch).
import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/core/poll_guard.dart';
import 'package:meept_ui/features/activity/activity_recent_panel.dart';
import 'package:meept_ui/providers/providers.dart';
import '../../support/hermetic_sdk_client.dart';

/// Upper bound of one jittered 2s window. Pumping it guarantees AT LEAST one
/// tick fired, whatever the jitter draw was - but NOT that only one did, so
/// it is only safe where the assertion tolerates extra ticks (a
/// dropped/baseline check). Never use it to advance "by one tick".
final Duration _window = maxJitteredInterval(const Duration(seconds: 2));

/// Greatest slack one jittered 2s window can shave off the base
/// (`base * 15%`): no tick can be due before `2s - _slack`.
final Duration _slack = Duration(
  microseconds: (const Duration(seconds: 2).inMicroseconds * pollJitterFraction)
      .round(),
);

/// The floor of the jittered cadence, minus a millisecond of margin: pumping
/// this proves the next tick is NOT yet due, i.e. the cadence was not
/// shortened to the test's pumping granularity. This is the cadence pin -
/// asserting the configured 2s interval instead of sleeping a whole window
/// for it and calling the sleep the assertion.
final Duration _beforeFirstTick =
    const Duration(seconds: 2) - _slack - const Duration(milliseconds: 1);

class _CountingSdkClient extends HermeticSdkClient {
  _CountingSdkClient() : super(host: 'localhost', port: 8080);

  int calls = 0;

  /// When true, every getActivityRecent returns a freshly minted pending
  /// future the test resolves by hand.
  bool hold = false;
  final List<Completer<Map<String, dynamic>>> held = [];

  @override
  Future<Map<String, dynamic>> getActivityRecent({int? limit = 20}) {
    calls++;
    if (hold) {
      final completer = Completer<Map<String, dynamic>>();
      held.add(completer);
      return completer.future;
    }
    return Future<Map<String, dynamic>>.value(<String, dynamic>{
      'records': const [],
      'dropped': 0,
      'total': 0,
    });
  }
}

Widget _host({required int index, required Widget child}) {
  return MaterialApp(
    home: Scaffold(
      body: IndexedStack(
        index: index,
        children: [
          const SizedBox(key: Key('elsewhere')),
          child,
        ],
      ),
    ),
  );
}

/// Drives exactly ONE activity poll tick: steps the fake clock in small
/// increments until the panel actually issues its next `getActivityRecent`
/// (its own call counter is the audit trail here - the ticker itself is
/// private to the panel state), then stops. One call = one tick, whatever
/// the jitter drew.
///
/// WHY THIS EXISTS: a fixed [maxJitteredInterval] window is NOT one tick.
/// After a fire the ticker re-arms at up to `base * 0.85` = 1.7s, so a
/// window that starts within ~0.6s of a due boundary delivers a SECOND tick;
/// the cadence pins then read `Expected: <2> Actual: <3>` under a full
/// parallel run. The tick COUNT is the contract, so the test advances by
/// ticks instead of betting a window width against a random draw. It also
/// bounds the wait: a ticker that never fires fails here, not by hanging.
Future<void> _pumpNextPoll(
  WidgetTester tester,
  _CountingSdkClient client,
) async {
  const step = Duration(milliseconds: 50);
  final before = client.calls;
  var steps = 0;
  while (client.calls == before) {
    await tester.pump(step);
    if (++steps > 100) {
      fail('the activity poller issued no request within 5s of fake time');
    }
  }
  await tester.pump();
}

void main() {
  group('ActivityRecentPanel poll load (rl-polls)', () {
    testWidgets('hidden panel performs NO request; showing it arms the poll, '
        'hiding it pauses the poll again', (tester) async {
      final client = _CountingSdkClient();
      late StateSetter setIndex;
      var index = 0;

      await tester.pumpWidget(
        ProviderScope(
          overrides: [sdkClientProvider.overrideWithValue(client)],
          child: StatefulBuilder(
            builder: (context, setState) {
              setIndex = setState;
              return _host(index: index, child: const ActivityRecentPanel());
            },
          ),
        ),
      );
      await tester.pump();

      // Mounted but hidden: even the immediate fetch is gated, and 10s of
      // cadence produce nothing.
      await tester.pump(const Duration(seconds: 10));
      expect(client.calls, 0);
      // Mounted, just not painted (IndexedStack keeps the hidden subtree
      // offstage): the gate, not the mount, is what silences the poll.
      expect(find.text('recent activity', skipOffstage: false), findsOneWidget);

      // Shown: one immediate fetch.
      setIndex(() => index = 1);
      await tester.pump();
      await tester.pump();
      expect(client.calls, 1);

      // The 2s cadence runs while visible. Nothing may be due before the
      // jitter floor (2s - 15%), so the count is still 1 there: the tick
      // below is a cadence tick, not the mount fetch repeating.
      await tester.pump(_beforeFirstTick);
      expect(client.calls, 1);

      // Exactly ONE more tick, exactly one more call - counted, not timed.
      await _pumpNextPoll(tester, client);
      expect(client.calls, 2);

      // Hidden again: the count freezes.
      setIndex(() => index = 0);
      await tester.pump();
      await tester.pump(const Duration(seconds: 12));
      expect(client.calls, 2);
    });

    testWidgets('at most one in-flight fetch: ticks landing on an unresolved '
        'request are dropped', (tester) async {
      final client = _CountingSdkClient()..hold = true;

      await tester.pumpWidget(
        ProviderScope(
          overrides: [sdkClientProvider.overrideWithValue(client)],
          child: const MaterialApp(home: Scaffold(body: ActivityRecentPanel())),
        ),
      );
      await tester.pump();
      await tester.pump();

      // The immediate visible fetch is open on its completer.
      expect(client.calls, 1);
      expect(client.held, hasLength(1));

      // Three cadence windows with it still unresolved: every tick is
      // dropped by the latch. The upper-bound window is legitimate HERE and
      // only here - a window that carries four ticks instead of three is
      // still four drops, so no count can flip. (That the ticker kept
      // firing at all is proven after the resolve, below.)
      await tester.pump(_window * 3);
      await tester.pump();
      expect(client.calls, 1);
      expect(client.held, hasLength(1));

      // Resolving reopens the latch: the next tick goes through - exactly
      // one tick, exactly one call.
      client.hold = false;
      client.held.single.complete(<String, dynamic>{
        'records': const [],
        'dropped': 0,
        'total': 0,
      });
      await tester.pump();
      await _pumpNextPoll(tester, client);
      expect(client.calls, 2);
    });

    testWidgets('a successful visible poll renders the rows (cadence alive)', (
      tester,
    ) async {
      final client = _CountingSdkClient();

      await tester.pumpWidget(
        ProviderScope(
          overrides: [sdkClientProvider.overrideWithValue(client)],
          child: const MaterialApp(home: Scaffold(body: ActivityRecentPanel())),
        ),
      );
      await tester.pump();
      await tester.pump();
      expect(client.calls, 1);

      // Cadence alive: nothing due before the jitter floor, then exactly one
      // more tick and one more call - counted, not timed.
      await tester.pump(_beforeFirstTick);
      expect(client.calls, 1);
      await _pumpNextPoll(tester, client);
      expect(client.calls, 2);
      expect(find.text('no recent events'), findsOneWidget);
    });
  });
}
