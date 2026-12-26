// Issue #286 (GUI half): the drawer's change cards read the OW-C2 attention
// feed's `changes` kind, honour the option-level resolve envelope, and apply
// the disabled-option rule.
//
// Pins:
//   * the card list's DATA SOURCE is GET /api/v1/attention — a render leaves
//     the pending-changes route untouched (`pendingChangesRequestCount` 0);
//   * the payload -> card mapping (id, kind tag, question, why, options,
//     recommendation, age), with no invented recommendation;
//   * option B dispatches the OPTION's own `changes.reject` rpc exactly once;
//   * option A takes the accept path the changes tool panel takes
//     (POST /api/v1/pending-changes/{id}/accept);
//   * an option the feed gives no resolve renders disabled (leaf-07 rule);
//   * zero `changes` items renders the empty state, and the count chip agrees
//     with the feed.
//
// Driven against the in-process StubDaemon (real sockets + the real provider
// graph), the same idiom as the other gui e2e suites.
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/home/widgets/change_card.dart';
import 'package:meept_ui/features/home/widgets/context_drawer.dart';
import 'package:meept_ui/features/overwatch/overwatch_provider.dart';
import 'package:meept_ui/models/api_models.dart' show Session;
import 'package:meept_ui/providers/providers.dart' show activeSessionProvider;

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
  StubDaemon daemon,
) async {
  tester.view.physicalSize = const Size(420, 900);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  late ProviderContainer container;
  await tester.runAsync(() async {
    container = ProviderContainer(overrides: stubOverrides(daemon));
    addTearDown(container.dispose);
    // Owner decision 2026-12-20: the drawer's queue is SESSION-scoped, so the
    // harness must bind a session or every card is correctly filtered out.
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
  await tester.runAsync(() => c.read(overwatchProvider.notifier).refresh());
  await tester.pump();
}

/// Press an option row. The row is an InkWell whose onTap is null when the
/// option is disabled — the disabled assertion rides the same lookup.
Future<void> tapOption(WidgetTester tester, String optionKey) async {
  final ink = tester.widget<InkWell>(
    find.byKey(ValueKey('card-option-$optionKey')),
  );
  expect(ink.onTap, isNotNull, reason: 'option $optionKey must be live');
  await tester.runAsync(() async {
    ink.onTap!();
    await Future<void>.delayed(const Duration(milliseconds: 250));
  });
  await tester.pump();
}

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

  group('change cards read the attention feed', () {
    testWidgets('TestChangeCardFromAttentionFeed: one changes item renders one '
        'card with its question and both options live', (tester) async {
      daemon.enqueueAttentionItems([changesItem()]);
      final container = await pumpChangesTab(tester, daemon);
      await refreshFeed(tester, container);

      expect(
        find.byKey(const ValueKey('change-card-att:changes:sess-1:chg-1')),
        findsOneWidget,
        reason: 'the card id is the feed item id',
      );
      // The server sentence-cases the question; every UI string is lowercase.
      expect(
        find.text(
          'accept the staged change to ui/flutter_ui/lib/theme/a.dart?',
        ),
        findsOneWidget,
      );
      expect(
        find.descendant(
          of: find.byKey(
            const ValueKey('change-card-att:changes:sess-1:chg-1'),
          ),
          matching: find.text('changes'),
        ),
        findsOneWidget,
        reason: 'the kind tag reads the feed kind',
      );
      expect(find.textContaining('why: session sess-1 staged'), findsOneWidget);

      // Both options resolve for the changes kind: A at item level
      // (changes.accept), B at option level (changes.reject).
      for (final key in ['A', 'B']) {
        final ink = tester.widget<InkWell>(
          find.byKey(ValueKey('card-option-$key')),
        );
        expect(ink.onTap, isNotNull, reason: 'option $key must be live');
      }

      // One source of truth: the drawer never touched the pending registry.
      expect(
        daemon.pendingChangesRequestCount,
        0,
        reason: 'the card list must not read /sessions/{id}/pending-changes',
      );
      // ... while the feed itself was read.
      expect(container.read(overwatchProvider).attention, hasLength(1));
    });

    testWidgets('TestChangeRejectDispatchesOptionRpc: option B calls '
        'changes.reject exactly once', (tester) async {
      daemon.enqueueAttentionItems([changesItem()]);
      final container = await pumpChangesTab(tester, daemon);
      await refreshFeed(tester, container);

      await tapOption(tester, 'B');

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
        reason: 'option B must not fall through to accept',
      );
    });

    testWidgets('TestChangeAcceptUsesPanelPath: option A takes the accept '
        'call the changes panel takes', (tester) async {
      daemon.enqueueAttentionItems([changesItem()]);
      final container = await pumpChangesTab(tester, daemon);
      await refreshFeed(tester, container);

      await tapOption(tester, 'A');

      expect(daemon.acceptedChangeIds, ['chg-1']);
      expect(
        daemon.busCalls.where((call) => call['method'] == 'changes.accept'),
        isEmpty,
        reason: 'accept keeps the dedicated client call',
      );
    });

    testWidgets('TestChangeOptionWithoutResolveDisabled: an option with no '
        'resolve envelope renders disabled with a tooltip', (tester) async {
      daemon.enqueueAttentionItems([
        changesItem(optionResolve: false, withRecommendation: false),
      ]);
      final container = await pumpChangesTab(tester, daemon);
      await refreshFeed(tester, container);

      final acceptRow = tester.widget<InkWell>(
        find.byKey(const ValueKey('card-option-A')),
      );
      final rejectRow = tester.widget<InkWell>(
        find.byKey(const ValueKey('card-option-B')),
      );
      expect(acceptRow.onTap, isNotNull, reason: 'A keeps the item resolve');
      expect(
        rejectRow.onTap,
        isNull,
        reason: 'leaf-07 rule: no resolve rpc, no live button',
      );
      expect(
        find.byKey(const ValueKey('card-option-disabled-B')),
        findsOneWidget,
        reason: 'the disabled row explains itself in a tooltip',
      );
      // A recommendation the payload does not carry is never invented.
      expect(find.byKey(const ValueKey('card-recommendation')), findsNothing);
    });

    testWidgets('TestChangeCardDisappearsAfterResolve: the post-resolve '
        're-poll drops the card and empties the chip', (tester) async {
      daemon.enqueueAttentionItems([changesItem()]);
      final container = await pumpChangesTab(tester, daemon);
      await refreshFeed(tester, container);
      expect(find.byType(ChangeCard), findsOneWidget);

      // The daemon no longer serves the change once it is accepted: the
      // re-poll the resolve triggers is what must clear the card.
      daemon.enqueueAttentionItems(const []);
      await tapOption(tester, 'A');
      await refreshFeed(tester, container);

      expect(daemon.acceptedChangeIds, ['chg-1']);
      expect(find.byType(ChangeCard), findsNothing);
      expect(find.byKey(const ValueKey('changes-empty')), findsOneWidget);
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('drawer-changes-count')),
          matching: find.text('0 changes'),
        ),
        findsOneWidget,
      );
    });

    testWidgets('TestChangeCardsEmptyWithoutChangesItems: a feed with no '
        'changes items renders the empty state and a zero chip', (
      tester,
    ) async {
      daemon.enqueueAttentionItems([taskApprovalItem()]);
      final container = await pumpChangesTab(tester, daemon);
      await refreshFeed(tester, container);

      expect(
        container.read(overwatchProvider).attention,
        hasLength(1),
        reason: 'the feed itself is populated',
      );
      expect(find.byType(ChangeCard), findsNothing);
      expect(find.byKey(const ValueKey('changes-empty')), findsOneWidget);
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('drawer-changes-count')),
          matching: find.text('0 changes'),
        ),
        findsOneWidget,
      );
    });

    testWidgets('TestChangeCountChipAgreesWithFeed: the chip counts the same '
        'cards the pane renders', (tester) async {
      daemon.enqueueAttentionItems([
        changesItem(),
        changesItem(id: 'chg-2', path: 'ui/flutter_ui/lib/theme/b.dart'),
        taskApprovalItem(),
      ]);
      final container = await pumpChangesTab(tester, daemon);
      await refreshFeed(tester, container);

      expect(find.byType(ChangeCard), findsNWidgets(2));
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
    'TestChangeCardsScopedToActiveSession: another session\'s staged write is '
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
        find.byKey(const ValueKey('change-card-att:changes:sess-1:chg-1')),
        findsOneWidget,
        reason: 'the active session card renders',
      );
      expect(
        find.byKey(const ValueKey('change-card-att:changes:sess-2:chg-other')),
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
}
