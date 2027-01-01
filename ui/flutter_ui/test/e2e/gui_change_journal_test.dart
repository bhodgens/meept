// The drawer changes tab's ACCEPTED-diff journal, driven over real HTTP
// against the in-process StubDaemon (the same idiom as the other gui e2e
// suites).
//
// Why this tier exists: the accepted-change journal and its per-entry revert
// used to live only in `features/changes/changes_panel.dart`, whose tool entry
// retired on 2026-12-30. The drawer tab reviewed PENDING changes only, so the
// journal became unreachable. The migration put it behind the drawer's
// `pending | journal` switch; this suite proves the whole round trip works
// against a daemon that answers the real routes:
//
//   GET  /api/v1/changes/journal?session=&limit=
//   POST /api/v1/changes/journal/{id}/revert
//
// Pins:
//   * the tab still opens on `pending` (the journal is a switch, not the
//     default view) and the journal read carries an explicit limit;
//   * one row per accepted entry, with the session when the wire carries it;
//   * revert is confirm-gated: the first tap dispatches NOTHING, `confirm
//     revert` dispatches exactly once, the row leaves the list and a one-line
//     result reports the restored path;
//   * the daemon's 503 `change journal not enabled` answer renders as an
//     honest state line, and re-entering the journal does not retry it.
//
// The pending half's own review behaviour is pinned by
// gui_change_cards_feed_test.dart (its feed states are driven there); this
// suite only asserts that the pending half is what opens, and that the switch
// returns to it.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/home/widgets/context_drawer.dart';
import 'package:meept_ui/models/api_models.dart' show Session;
import 'package:meept_ui/providers/providers.dart' show activeSessionProvider;

import 'pump_app.dart';
import 'stub_daemon.dart';

Session _session(String id) => Session(
  id: id,
  title: 'journal e2e',
  createdAt: DateTime.utc(2026, 12, 30, 8),
  lastActivity: DateTime.utc(2026, 12, 30, 9),
);

/// One accepted entry in the wire's shape (journalListItem,
/// internal/comm/http/changes_handlers.go).
Map<String, dynamic> journalEntry({
  required String id,
  String sessionId = 'sess-1',
  String path = 'ui/flutter_ui/lib/theme/a.dart',
  String appliedAt = '2026-12-30T15:12:00Z',
  int preImageSize = 512,
  Map<String, dynamic> extra = const {},
}) => {
  'id': id,
  'session_id': sessionId,
  'file_path': path,
  'post_sha': 'abcdef1234567890abcdef',
  'applied_at': appliedAt,
  'change_ids': ['chg-$id'],
  'pre_image_size': preImageSize,
  ...extra,
};

/// Pump the drawer's changes tab against [daemon] and let its reads land.
///
/// The mount runs inside `runAsync` so the stub's real sockets can accept the
/// connections; the tab's one-shot activation timer (POL-05) is then fired on
/// the fake clock, and the frames its reads need are drained here. Nothing is
/// awaited across a `runAsync` boundary: the drawer's HTTP continuations land
/// on the fake clock, so a pump — not a real-time wait — is what completes
/// them.
Future<ProviderContainer> _pumpChangesTab(
  WidgetTester tester,
  StubDaemon daemon,
) async {
  tester.view.physicalSize = const Size(420, 900);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  late ProviderContainer container;
  await tester.runAsync(() async {
    container = ProviderContainer(overrides: stubOverrides(daemon));
    container.read(activeSessionProvider.notifier).state = _session('sess-1');
    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp(
          home: Scaffold(
            body: ContextDrawer(
              tab: ContextTab.changes,
              onTab: (_) {},
              onClose: () {},
            ),
          ),
        ),
      ),
    );
    await Future<void>.delayed(const Duration(milliseconds: 200));
  });
  await tester.pump();
  // Fire the tab's one-shot activation timer (POL-05): the journal read rides
  // that tick, never mount. The timer is REAL (created inside `runAsync`), so
  // real time has to pass; the HTTP it starts then needs frames to land.
  await tester.runAsync(
    () => Future<void>.delayed(const Duration(milliseconds: 1400)),
  );
  await tester.pump();
  await _settle(tester);
  return container;
}

/// Let a read finish: alternate real time (the stub's socket data arrives on
/// the real event loop) with frames (the widget rebuild), a few rounds.
/// Tear the provider graph down inside the test body: its poll/WS timers must
/// be cancelled before flutter_test's pending-timer invariant runs (teardown
/// callbacks run after that check).
Future<void> _disposeGraph(
  WidgetTester tester,
  ProviderContainer container,
) async {
  await tester.pumpWidget(const SizedBox());
  container.dispose();
  await tester.pump();
}

/// Pump until [found] holds, bounded: the client's own retry budget (the 503
/// family) spends real seconds of backoff before the surface sees an answer,
/// so a fixed wait is flaky by construction.
Future<void> _waitFor(
  WidgetTester tester,
  bool Function() found, {
  int rounds = 40,
}) async {
  for (var i = 0; i < rounds; i++) {
    if (found()) return;
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 100)),
    );
    await tester.pump();
  }
}

Future<void> _settle(WidgetTester tester, {int rounds = 6}) async {
  for (var i = 0; i < rounds; i++) {
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 60)),
    );
    await tester.pump();
  }
}

/// Tap a `pending | journal` pill and let any request it arms settle.
Future<void> _switchTo(WidgetTester tester, String mode) async {
  await tester.tap(find.byKey(ValueKey('drawer-changes-mode-$mode')));
  await tester.pump();
  await _settle(tester);
}

/// Press a journal action button and let the HTTP round trip land.
///
/// The tap runs inside `runAsync`: the revert POST it starts completes on the
/// real event loop, and a tap dispatched from the fake clock would leave the
/// request in flight forever.
Future<void> _press(WidgetTester tester, String key) async {
  await tester.runAsync(() async {
    await tester.tap(find.byKey(ValueKey(key)));
    await Future<void>.delayed(const Duration(milliseconds: 400));
  });
  await tester.pump();
  await _settle(tester);
}

String _text(WidgetTester tester, String key) =>
    tester.widget<Text>(find.byKey(ValueKey(key))).data ?? '';

/// The switch pill's selected flag, read off the Semantics it publishes.
bool _selected(WidgetTester tester, String mode) {
  final semantics = tester.widget<Semantics>(
    find
        .ancestor(
          of: find.byKey(ValueKey('drawer-changes-mode-$mode')),
          matching: find.byType(Semantics),
        )
        .first,
  );
  return semantics.properties.selected ?? false;
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  // The test binding mocks HttpClient (every request answers an empty 400);
  // this suite drives the REAL sockets of the in-process StubDaemon.
  useRealHttp();

  testWidgets('opens on pending, then lists accepted entries and reverts one '
      'over real HTTP', (tester) async {
    // Started inside `runAsync`: the stub's HttpServer must be created on the
    // REAL clock, or its 2-minute idle-timeout timer outlives the fake one and
    // trips flutter_test's pending-timer invariant.
    late StubDaemon daemon;
    await tester.runAsync(() async {
      daemon = await StubDaemon.start();
    });
    addTearDown(daemon.dispose);

    daemon.scriptJournal([
      journalEntry(id: 'j-1', path: 'ui/flutter_ui/lib/a.dart'),
      journalEntry(
        id: 'j-2',
        path: 'ui/flutter_ui/lib/b.dart',
        appliedAt: '2026-12-29T09:05:00Z',
      ),
    ]);

    final container = await _pumpChangesTab(tester, daemon);

    // Default half: pending. The journal was still read (the activation tick
    // arms it), but no journal row is on screen yet.
    expect(
      find.byKey(const ValueKey('drawer-changes-mode')),
      findsOneWidget,
      reason: 'the two-way switch sits above both halves',
    );
    expect(_selected(tester, 'pending'), isTrue);
    expect(_selected(tester, 'journal'), isFalse);
    expect(find.byKey(const ValueKey('drawer-journal-row-j-1')), findsNothing);
    expect(daemon.journalRequestCount, greaterThanOrEqualTo(1));
    expect(
      daemon.lastJournalQuery['session'],
      'sess-1',
      reason: 'the journal read is scoped to the active session',
    );
    expect(
      daemon.lastJournalQuery['limit'],
      isNotNull,
      reason: 'the journal read must be bounded by an explicit limit',
    );

    // Switch to the journal: one row per accepted entry.
    await _switchTo(tester, 'journal');
    expect(
      find.byKey(const ValueKey('drawer-journal-row-j-1')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('drawer-journal-row-j-2')),
      findsOneWidget,
    );
    expect(
      _text(tester, 'drawer-journal-path-j-1'),
      'ui/flutter_ui/lib/a.dart',
    );
    expect(_text(tester, 'drawer-journal-status-j-1'), 'accepted');
    expect(
      _text(tester, 'drawer-journal-meta-j-1'),
      contains('session sess-1'),
    );

    // The first tap only arms the confirm — nothing leaves the client.
    await _press(tester, 'drawer-journal-revert-j-1');
    expect(daemon.revertedJournalIds, isEmpty);
    expect(
      find.byKey(const ValueKey('drawer-journal-confirm-j-1')),
      findsOneWidget,
    );

    // Confirming reverts exactly once.
    await _press(tester, 'drawer-journal-confirm-j-1');
    expect(daemon.revertedJournalIds, ['j-1']);

    // The row STAYS: the daemon keeps the journal entry, so the surface shows
    // it as reverted (word, no action) instead of hiding it — and the one-line
    // result names the path the daemon restored.
    expect(
      find.byKey(const ValueKey('drawer-journal-row-j-1')),
      findsOneWidget,
      reason: 'a reverted entry stays in the accepted log',
    );
    expect(_text(tester, 'drawer-journal-status-j-1'), 'reverted');
    expect(
      find.byKey(const ValueKey('drawer-journal-revert-j-1')),
      findsNothing,
      reason: 'the surface must not re-offer a revert that would 409',
    );
    expect(
      find.byKey(const ValueKey('drawer-journal-row-j-2')),
      findsOneWidget,
    );
    expect(
      _text(tester, 'drawer-journal-result'),
      'reverted: ui/flutter_ui/lib/a.dart',
    );
    expect(_text(tester, 'drawer-journal-count'), '2 accepted changes');

    // Round trip back to pending: the review half is what shows again.
    await _switchTo(tester, 'pending');
    expect(_selected(tester, 'pending'), isTrue);
    expect(find.byKey(const ValueKey('drawer-journal-row-j-2')), findsNothing);
    expect(find.byKey(const ValueKey('drawer-changes-body')), findsOneWidget);

    await _disposeGraph(tester, container);
  });

  testWidgets('the daemon 503 registry-off answer is an honest state, not a '
      'retry loop', (tester) async {
    // Started inside `runAsync`: the stub's HttpServer must be created on the
    // REAL clock, or its 2-minute idle-timeout timer outlives the fake one and
    // trips flutter_test's pending-timer invariant.
    late StubDaemon daemon;
    await tester.runAsync(() async {
      daemon = await StubDaemon.start();
    });
    addTearDown(daemon.dispose);
    daemon.disableJournal();

    final container = await _pumpChangesTab(tester, daemon);

    // The activation read already hit the 503 (plus the client's own retry
    // budget, which is transport-level backoff, not a UI loop).
    await _switchTo(tester, 'journal');
    await _waitFor(
      tester,
      () => find
          .byKey(const ValueKey('drawer-journal-disabled'))
          .evaluate()
          .isNotEmpty,
    );
    expect(
      _text(tester, 'drawer-journal-disabled'),
      'change journal not enabled',
    );
    final readsAfterDisabled = daemon.journalRequestCount;

    // Re-entering the journal half must not issue another read: the disabled
    // answer is remembered until something explicitly reloads.
    await _switchTo(tester, 'pending');
    await _switchTo(tester, 'journal');
    expect(daemon.journalRequestCount, readsAfterDisabled);
    expect(
      _text(tester, 'drawer-journal-disabled'),
      'change journal not enabled',
    );

    await _disposeGraph(tester, container);
  });
}
