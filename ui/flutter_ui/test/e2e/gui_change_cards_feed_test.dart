// Issue #286 (GUI half) + the 04-changes review surface (variant B): the
// drawer's changes tab is a master/detail review surface.
//
// Data seam: the ROWS and their decision envelopes are the OW-C2 attention
// feed's `changes` kind (one item per staged file, session-scoped, each with
// its option-level resolve rpcs). The feed carries no diff BYTES, so the file
// bodies are joined in from the pending-changes registry — one aggregate read
// per activation, never at mount (POL-05: the reads ride the 1s one-shot
// activation timer).
//
// Pins:
//   * one `changes` feed item renders one file row (status dot + status WORD +
//     path + `+a/-r`), and the detail pane opens on the first row;
//   * the registry is NOT read at mount; the diff join fires on the activation
//     timer only (the master list is feed-driven);
//   * selecting a row swaps the detail pane's diff;
//   * per-file accept takes the accept path the changes tool panel takes
//     (POST /api/v1/pending-changes/{id}/accept) exactly once, for THAT file;
//   * option-level reject dispatches `changes.reject` over the bus exactly
//     once (its HTTP twin stays untouched);
//   * an option the feed gives no resolve renders disabled (leaf-07 rule), and
//     a build with no reject verb renders the one-line note instead of a
//     button;
//   * zero `changes` items renders the empty state, the count chip agrees with
//     the feed, and a set past the drawer's cap folds into `+n more`.
//
// Driven against the in-process StubDaemon (real sockets + the real provider
// graph), the same idiom as the other gui e2e suites.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/home/widgets/context_drawer.dart';
import 'package:meept_ui/features/overwatch/overwatch_provider.dart';
import 'package:meept_ui/models/api_models.dart' show Session;
import 'package:meept_ui/providers/providers.dart'
    show activeSessionProvider, changesRejectRpcProvider;

import 'pump_app.dart';
import 'stub_daemon.dart';

/// One `changes` attention item, shaped like the Go handler emits it
/// (internal/rpc/attention.go changesAttentionItems): item-level
/// `resolve` = changes.accept, option B carries `changes.reject` at OPTION
/// level.
Session _session(String id) => Session(
  id: id,
  title: 'changes feed',
  createdAt: DateTime.utc(2026, 12, 20, 8),
  lastActivity: DateTime.utc(2026, 12, 20, 8, 30),
);

Map<String, dynamic> changesItem({
  String id = 'chg-1',
  String sessionId = 'sess-1',
  String path = 'ui/flutter_ui/lib/theme/a.dart',
  int ageSecs = 240,
  bool optionResolve = true,
  bool withRecommendation = true,
}) => {
  'id': 'att:changes:$sessionId:$id',
  'kind': 'changes',
  'project_id': 'proj-1',
  'goal_id': 'goal-1',
  'plan_id': 'plan-1',
  'task_id': '',
  'step_id': '',
  'question': 'Accept the staged change to $path?',
  'why':
      'Session $sessionId staged a write to $path (3 added, 1 removed lines). '
      'Accepting applies it through the shared accept path (fence re-check, '
      'drift check, write, journal record); rejecting leaves the file '
      'untouched. The change expires on its own if left alone.',
  'options': [
    {'key': 'A', 'label': 'accept change'},
    {
      'key': 'B',
      'label': 'reject change',
      if (optionResolve)
        'resolve': {
          'rpc': 'changes.reject',
          'params': {'id': id},
        },
    },
  ],
  'recommendation': withRecommendation
      ? {
          'key': 'A',
          'rationale':
              'the staged change is the agent proposed write; accepting is '
              'the decision the user is being asked for',
        }
      : null,
  'evidence': [
    {'kind': 'change', 'ref': id},
  ],
  'created_at': '2026-12-20T00:00:00Z',
  'age_secs': ageSecs,
  'resolve': {
    'rpc': 'changes.accept',
    'params': {'id': id},
  },
};

/// A non-changes item: it belongs to the attention pane, never to a card.
Map<String, dynamic> taskApprovalItem({String id = 'task-1'}) => {
  'id': 'att:task_approval:$id',
  'kind': 'task_approval',
  'project_id': 'proj-1',
  'goal_id': 'goal-1',
  'plan_id': 'plan-1',
  'task_id': id,
  'step_id': 's1',
  'question': 'approve the plan for task $id?',
  'why': 'task $id is parked in state awaiting_approval.',
  'options': [
    {'key': 'A', 'label': 'approve'},
    {'key': 'B', 'label': 'reject'},
  ],
  'recommendation': {'key': 'A', 'rationale': 'plan matches the goal scope'},
  'evidence': [
    {'kind': 'verdict', 'ref': id},
  ],
  'created_at': '2026-12-20T00:00:00Z',
  'age_secs': 60,
  'resolve': {
    'rpc': 'task.approve',
    'params': {'task_id': id},
  },
};

/// Pump the context drawer's changes tab against [daemon].
Future<ProviderContainer> pumpChangesTab(
  WidgetTester tester,
  StubDaemon daemon, {
  List<Override> extra = const [],
}) async {
  tester.view.physicalSize = const Size(420, 900);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  late ProviderContainer container;
  await tester.runAsync(() async {
    container = ProviderContainer(
      overrides: [...stubOverrides(daemon), ...extra],
    );
    addTearDown(container.dispose);
    // Owner decision 2026-12-20: the drawer's queue is SESSION-scoped, so the
    // harness must bind a session or every row is correctly filtered out.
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
    // The tab asks for one feed read on mount; give the stub's real sockets
    // time to answer on the real event loop.
    await Future<void>.delayed(const Duration(milliseconds: 200));
  });
  await tester.pump();
  return container;
}

/// Poll the feed once more through the real notifier.
Future<void> refreshFeed(WidgetTester tester, ProviderContainer c) async {
  // Pump inside runAsync: the re-poll callback can schedule the changes
  // tab's C-06 diff re-read from a post-frame callback, and that HTTP must
  // start in the real zone so it settles before teardown.
  await tester.runAsync(() async {
    await c.read(overwatchProvider.notifier).refresh();
    await tester.pump();
    await Future<void>.delayed(const Duration(milliseconds: 120));
  });
  await tester.pump();
}

/// Fire the tab's one-shot activation timer (POL-05) and let the real sockets
/// answer, so the registry diff join lands in the surface.
///
/// The harness pumps the widget inside `runAsync`, so the tab's Timer is a
/// REAL 1s timer — real time has to pass before it fires, and the HTTP it
/// starts needs a beat after that.
Future<void> activate(WidgetTester tester) async {
  await tester.runAsync(
    () => Future<void>.delayed(const Duration(milliseconds: 1400)),
  );
  await tester.pump();
}

/// Press one of the detail pane's per-file decision buttons.
Future<void> tapDecision(WidgetTester tester, String key) async {
  final button = tester.widget<TextButton>(find.byKey(ValueKey(key)));
  expect(button.onPressed, isNotNull, reason: '$key must be live');
  await tester.runAsync(() async {
    button.onPressed!();
    // The accept/reject path re-reads pending changes and journals; pump
    // INSIDE runAsync so those HTTP futures are created in the real zone and
    // can settle here instead of leaving fake timers pending at teardown.
    await tester.pump();
    await Future<void>.delayed(const Duration(milliseconds: 250));
  });
  await tester.pump();
}

/// Select a file row in the master list.
Future<void> selectRow(WidgetTester tester, String changeId) async {
  await tester.tap(find.byKey(ValueKey('drawer-change-row-$changeId')));
  await tester.pump();
}

/// The detail pane's diff body as rendered.
String diffBody(WidgetTester tester) {
  final text = tester.widget<SelectableText>(
    find.descendant(
      of: find.byKey(const ValueKey('drawer-changes-diff')),
      matching: find.byType(SelectableText),
    ),
  );
  return text.data ?? '';
}

String rowText(WidgetTester tester, String key) =>
    tester.widget<Text>(find.byKey(ValueKey(key))).data ?? '';

/// Text inside a chip container (the summary chips are keyed on their box).
String chipText(WidgetTester tester, String key) =>
    tester
        .widget<Text>(
          find.descendant(
            of: find.byKey(ValueKey(key)),
            matching: find.byType(Text),
          ),
        )
        .data ??
    '';

/// One staged row as the registry serves it (`{id, file_path, diff, ...}`).
Map<String, dynamic> pendingEntry({
  String id = 'chg-1',
  String path = 'ui/flutter_ui/lib/theme/a.dart',
  String diff = '',
}) => {
  'id': id,
  'file_path': path,
  'diff': diff,
  'created_at': '2026-12-20T00:00:00Z',
  'expires_at': '2026-12-20T00:30:00Z',
};

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  late StubDaemon daemon;

  setUp(() async {
    daemon = await StubDaemon.start();
    daemon.enqueueProjectList(const []);
  });

  tearDown(() async {
    await daemon.dispose();
  });

  group('change rows read the attention feed', () {
    testWidgets('TestChangeRowFromAttentionFeed: one changes item renders one '
        'file row with both decisions live', (tester) async {
      daemon.enqueueAttentionItems([changesItem()]);
      final container = await pumpChangesTab(tester, daemon);
      await refreshFeed(tester, container);

      expect(
        find.byKey(const ValueKey('drawer-change-row-chg-1')),
        findsOneWidget,
        reason: 'one feed item is one staged file row',
      );
      expect(
        rowText(tester, 'drawer-change-path-chg-1'),
        'ui/flutter_ui/lib/theme/a.dart',
        reason: 'the path comes from the item (registry join not landed yet)',
      );
      expect(
        find.byKey(const ValueKey('drawer-change-status-chg-1')),
        findsOneWidget,
        reason: 'every row carries a status WORD',
      );
      expect(
        rowText(tester, 'drawer-change-counts-chg-1'),
        '+3/-1',
        reason: "the feed's own facts line carries the counts before any bytes",
      );

      // The detail pane opens on the first row, with both per-file decisions
      // live: A at item level (changes.accept), B at option level
      // (changes.reject).
      expect(
        find.byKey(const ValueKey('drawer-changes-detail-path')),
        findsOneWidget,
      );
      for (final key in ['drawer-change-accept', 'drawer-change-reject']) {
        final button = tester.widget<TextButton>(find.byKey(ValueKey(key)));
        expect(button.onPressed, isNotNull, reason: '$key must be live');
      }

      // POL-05: the registry (the diff join) is NOT read at mount — only the
      // activation timer may start it.
      expect(
        daemon.pendingChangesRequestCount,
        0,
        reason: 'no mount-time registry read; the diff join rides the 1s timer',
      );
      // ... while the feed itself was read.
      expect(container.read(overwatchProvider).attention, hasLength(1));
    });

    testWidgets('TestChangeRejectDispatchesOptionRpc: per-file reject calls '
        'changes.reject exactly once', (tester) async {
      daemon.enqueueAttentionItems([changesItem()]);
      final container = await pumpChangesTab(tester, daemon);
      await refreshFeed(tester, container);

      await tapDecision(tester, 'drawer-change-reject');

      final rejectCalls = daemon.busCalls
          .where((call) => call['method'] == 'changes.reject')
          .toList();
      expect(
        rejectCalls,
        hasLength(1),
        reason: 'the option-level resolve rpc is dispatched exactly once',
      );
      expect(rejectCalls.single['params'], {'id': 'chg-1'});
      expect(
        daemon.rejectedChangeIds,
        isEmpty,
        reason: 'reject routes through its rpc, not the http reject twin',
      );
      expect(
        daemon.acceptedChangeIds,
        isEmpty,
        reason: 'reject must not fall through to accept',
      );
    });

    testWidgets('TestChangeAcceptUsesPanelPath: per-file accept takes the '
        'accept call the changes panel takes', (tester) async {
      daemon.enqueueAttentionItems([changesItem()]);
      final container = await pumpChangesTab(tester, daemon);
      await refreshFeed(tester, container);

      await tapDecision(tester, 'drawer-change-accept');

      expect(daemon.acceptedChangeIds, ['chg-1']);
      expect(
        daemon.busCalls.where((call) => call['method'] == 'changes.accept'),
        isEmpty,
        reason: 'accept keeps the dedicated client call',
      );
    });

    testWidgets('TestChangeOptionWithoutResolveDisabled: a row with no '
        'resolve envelope renders its reject control disabled', (tester) async {
      daemon.enqueueAttentionItems([
        changesItem(optionResolve: false, withRecommendation: false),
      ]);
      final container = await pumpChangesTab(tester, daemon);
      await refreshFeed(tester, container);

      final acceptButton = tester.widget<TextButton>(
        find.byKey(const ValueKey('drawer-change-accept')),
      );
      final rejectButton = tester.widget<TextButton>(
        find.byKey(const ValueKey('drawer-change-reject')),
      );
      expect(acceptButton.onPressed, isNotNull, reason: 'A keeps the resolve');
      expect(
        rejectButton.onPressed,
        isNull,
        reason: 'leaf-07 rule: no resolve rpc, no live button',
      );
      expect(
        find.byKey(const ValueKey('drawer-change-reject-disabled')),
        findsOneWidget,
        reason: 'the disabled control explains itself in a tooltip',
      );
      // A recommendation the payload does not carry is never invented: the
      // review surface renders no recommendation row at all (the card widget's
      // own pin lives in gui_change_card_test.dart).
      expect(find.byKey(const ValueKey('card-recommendation')), findsNothing);
    });

    testWidgets('TestChangeRowDisappearsAfterResolve: the post-resolve '
        're-poll drops the row and empties the chip', (tester) async {
      daemon.enqueueAttentionItems([changesItem()]);
      final container = await pumpChangesTab(tester, daemon);
      await refreshFeed(tester, container);
      await activate(tester);
      expect(
        find.byKey(const ValueKey('drawer-change-row-chg-1')),
        findsOneWidget,
      );

      // The daemon no longer serves the change once it is accepted: the
      // re-poll the resolve triggers is what must clear the row.
      daemon.enqueueAttentionItems(const []);
      await tapDecision(tester, 'drawer-change-accept');
      await refreshFeed(tester, container);

      expect(daemon.acceptedChangeIds, ['chg-1']);
      // Drain the changes tab's C-06 diff re-read (started from a post-frame
      // callback during the settle pump); its HTTP completes against the
      // stub once the fake zone advances.
      await tester.pump(const Duration(milliseconds: 200));
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 250)),
      );
      await tester.pump(const Duration(milliseconds: 200));
      expect(
        find.byKey(const ValueKey('drawer-change-row-chg-1')),
        findsNothing,
      );
      expect(find.byKey(const ValueKey('changes-empty')), findsOneWidget);
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('drawer-changes-count')),
          matching: find.text('0 changes'),
        ),
        findsOneWidget,
      );
    });

    testWidgets('TestChangeRowsEmptyWithoutChangesItems: a feed with no '
        'changes items renders the empty state and a zero chip', (
      tester,
    ) async {
      daemon.enqueueAttentionItems([taskApprovalItem()]);
      final container = await pumpChangesTab(tester, daemon);
      await refreshFeed(tester, container);
      await activate(tester);

      expect(
        container.read(overwatchProvider).attention,
        hasLength(1),
        reason: 'the feed itself is populated',
      );
      expect(
        find.byKey(const ValueKey('drawer-change-row-chg-1')),
        findsNothing,
        reason: 'a non-changes item is never a file row',
      );
      expect(find.byKey(const ValueKey('changes-empty')), findsOneWidget);
      expect(find.text('nothing pending for this session.'), findsOneWidget);
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('drawer-changes-count')),
          matching: find.text('0 changes'),
        ),
        findsOneWidget,
      );
    });

    testWidgets('TestChangeCountChipAgreesWithFeed: the chip counts the same '
        'rows the pane renders', (tester) async {
      daemon.enqueueAttentionItems([
        changesItem(),
        changesItem(id: 'chg-2', path: 'ui/flutter_ui/lib/theme/b.dart'),
        taskApprovalItem(),
      ]);
      final container = await pumpChangesTab(tester, daemon);
      await refreshFeed(tester, container);

      expect(
        find.byKey(const ValueKey('drawer-change-row-chg-1')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('drawer-change-row-chg-2')),
        findsOneWidget,
      );
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('drawer-changes-count')),
          matching: find.text('2 changes'),
        ),
        findsOneWidget,
      );
    });
  });

  testWidgets(
    'TestChangeRowsScopedToActiveSession: another session\'s staged write is '
    'not in this session queue (owner decision 2026-12-20)',
    (tester) async {
      daemon.enqueueAttentionItems([
        changesItem(),
        changesItem(id: 'chg-other', sessionId: 'sess-2'),
      ]);

      // POL-05 (2026-12-25): the tab's feed read is deferred onto a one-shot
      // 1s timer (mount-time HTTP is forbidden by the overwatch activation
      // contract), so the test drives the read explicitly like its siblings.
      final container = await pumpChangesTab(tester, daemon);
      await refreshFeed(tester, container);

      expect(
        find.byKey(const ValueKey('drawer-change-row-chg-1')),
        findsOneWidget,
        reason: 'the active session row renders',
      );
      expect(
        find.byKey(const ValueKey('drawer-change-row-chg-other')),
        findsNothing,
        reason: 'a change staged by another session stays out of this queue',
      );
      expect(
        find.textContaining('2 changes'),
        findsNothing,
        reason: 'the chip counts this session only, not the whole feed',
      );
    },
  );

  // ---------------------------------------------------------------------------
  // review surface pin set (sketch contextual-moves/04-changes, variant B)
  // ---------------------------------------------------------------------------

  group('the changes tab is a review surface', () {
    testWidgets('TestRowSelectSwapsTheDiff: selecting a file row swaps the '
        'detail pane diff', (tester) async {
      daemon.enqueueAttentionItems([
        changesItem(),
        changesItem(id: 'chg-2', path: 'ui/flutter_ui/lib/theme/b.dart'),
      ]);
      daemon.enqueuePendingChanges('sess-1', [
        pendingEntry(
          id: 'chg-1',
          diff:
              '@@ -1,2 +1,3 @@\n+final accent = CyberpunkColors.orangePrimary;',
        ),
        pendingEntry(
          id: 'chg-2',
          path: 'ui/flutter_ui/lib/theme/b.dart',
          diff: '--- /dev/null\n+++ b.dart\n@@ -0,0 +1 @@\n+class B {}',
        ),
      ]);
      final container = await pumpChangesTab(tester, daemon);
      await refreshFeed(tester, container);
      await activate(tester);

      expect(
        rowText(tester, 'drawer-changes-detail-path'),
        'ui/flutter_ui/lib/theme/a.dart',
        reason: 'the first row is selected by default',
      );
      expect(
        diffBody(tester),
        contains('+final accent = CyberpunkColors.orangePrimary;'),
        reason: 'the detail pane renders the selected file diff',
      );
      // Summary header counts by status: one modify (chg-1), one add (chg-2).
      expect(chipText(tester, 'drawer-changes-status-modify'), '1 modify');
      expect(chipText(tester, 'drawer-changes-status-add'), '1 add');

      await selectRow(tester, 'chg-2');

      expect(
        rowText(tester, 'drawer-changes-detail-path'),
        'ui/flutter_ui/lib/theme/b.dart',
        reason: 'the detail pane follows the selection',
      );
      expect(
        diffBody(tester),
        contains('+class B {}'),
        reason: 'selecting a row swaps the diff',
      );
      expect(
        diffBody(tester),
        isNot(contains('CyberpunkColors.orangePrimary')),
        reason: 'the previous file diff is gone',
      );
      expect(
        rowText(tester, 'drawer-change-status-chg-2'),
        'add',
        reason: 'the status word comes from the diff creation header',
      );
    });

    testWidgets('TestPerFileAcceptCallsTheVerbOnce: accepting one row calls '
        'changes.accept once, for that file only', (tester) async {
      daemon.enqueueAttentionItems([
        changesItem(),
        changesItem(id: 'chg-2', path: 'ui/flutter_ui/lib/theme/b.dart'),
      ]);
      daemon.enqueuePendingChanges('sess-1', [
        pendingEntry(id: 'chg-1'),
        pendingEntry(
          id: 'chg-2',
          path: 'ui/flutter_ui/lib/theme/b.dart',
          diff: '@@ -1 +1 @@\n+second file only',
        ),
      ]);
      final container = await pumpChangesTab(tester, daemon);
      await refreshFeed(tester, container);
      await activate(tester);

      await selectRow(tester, 'chg-2');
      await tapDecision(tester, 'drawer-change-accept');

      expect(
        daemon.acceptedChangeIds,
        ['chg-2'],
        reason: 'exactly one accept, binding the selected file payload',
      );
    });

    testWidgets('TestNoRejectVerbRendersTheNote: without a reject verb the '
        'surface shows the note, never an invented call', (tester) async {
      daemon.enqueueAttentionItems([
        changesItem(optionResolve: false, withRecommendation: false),
      ]);
      final container = await pumpChangesTab(
        tester,
        daemon,
        extra: [changesRejectRpcProvider.overrideWith((ref) => null)],
      );
      await refreshFeed(tester, container);

      expect(
        find.text('reject is not available: no changes.reject verb'),
        findsOneWidget,
        reason: 'the note names the missing verb',
      );
      expect(
        tester
            .widget<TextButton>(
              find.byKey(const ValueKey('drawer-change-reject')),
            )
            .onPressed,
        isNull,
        reason: 'no live reject control without a verb',
      );
      expect(
        tester
            .widget<TextButton>(
              find.byKey(const ValueKey('drawer-change-accept')),
            )
            .onPressed,
        isNotNull,
        reason: 'accept is unaffected',
      );
    });

    testWidgets('TestChangeSetTooLargeFolds: a set past the drawer cap lists '
        'the first files and folds the tail into n more', (tester) async {
      daemon.enqueueAttentionItems([
        for (var i = 1; i <= 10; i++)
          changesItem(id: 'chg-$i', path: 'src/file_$i.dart'),
      ]);
      final container = await pumpChangesTab(tester, daemon);
      await refreshFeed(tester, container);

      expect(
        find.byKey(const ValueKey('drawer-change-row-chg-8')),
        findsOneWidget,
        reason: 'the drawer lists the first 8 files',
      );
      expect(
        find.byKey(const ValueKey('drawer-change-row-chg-9')),
        findsNothing,
        reason: 'the tail is folded, not dumped into the drawer',
      );
      expect(
        rowText(tester, 'drawer-changes-more'),
        '+2 more',
        reason: 'the fold names how many files are left',
      );
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('drawer-changes-count')),
          matching: find.text('10 changes'),
        ),
        findsOneWidget,
        reason: 'the header still counts the whole set',
      );
    });
  });
}
