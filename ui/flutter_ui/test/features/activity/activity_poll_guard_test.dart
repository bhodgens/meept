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
import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/core/poll_guard.dart';
import 'package:meept_ui/features/activity/activity_recent_panel.dart';
import 'package:meept_ui/providers/providers.dart';
import '../../support/hermetic_sdk_client.dart';

/// Upper bound of one jittered 2s window: pumping this guarantees the tick
/// fired whatever the jitter draw was. It can also carry TWO ticks when it
/// starts on a due boundary (the next tick is as little as 1.7s away), so
/// it is safe only where extra ticks are harmless (dropped fetches, frozen
/// counts) - count pins drive [_pumpTick].
final Duration _window = maxJitteredInterval(const Duration(seconds: 2));

/// Fires exactly ONE cadence tick, whatever the jitter drew, by pumping the
/// interval the ticker armed ([ActivityRecentPanelState.debugPollIntervals]).
/// A fixed [_window] here carried two ticks whenever it started near a due
/// boundary, which flaked the post-release count ("Expected: <2> Actual:
/// <3>").
Future<void> _pumpTick(WidgetTester tester) async {
  final panel = tester.state<ActivityRecentPanelState>(
    find.byType(ActivityRecentPanel),
  );
  await tester.pump(panel.debugPollIntervals.last);
  await tester.pump();
}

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

      // The 2s cadence runs while visible.
      await tester.pump(_window);
      await tester.pump();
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

      // Three cadence windows with it still unresolved: all dropped.
      await tester.pump(_window * 3);
      await tester.pump();
      expect(client.calls, 1);
      expect(client.held, hasLength(1));

      // Resolving reopens the latch: the next tick goes through - exactly
      // one tick (the armed interval), not a window that may carry two.
      client.hold = false;
      client.held.single.complete(<String, dynamic>{
        'records': const [],
        'dropped': 0,
        'total': 0,
      });
      await tester.pump();
      await _pumpTick(tester);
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
      await tester.pump(_window);
      await tester.pump();
      expect(client.calls, 2);
      expect(find.text('no recent events'), findsOneWidget);
    });
  });
}
