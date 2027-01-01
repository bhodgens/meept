// E2E tier: THE DRAWER AS A KEYBOARD SURFACE.
//
// The drawer shipped with mouse-only coverage: `tap the pill`, `tap the row`.
// Nothing proved the thing can be driven from the keyboard, and nothing proved
// a collapse round-trip keeps the operator where they were. This file drives
// the REAL shell (`GuiShell` + the REAL `ContextDrawer`, both wired to the app
// scope providers the shell itself owns — no wrapper that imitates the tab
// contract) and pins:
//
//   focus order   Tab walks the header pills in render order — session, plans,
//                 branches, trace, changes — and reaches the collapse control
//                 after them, so the drawer is one keyboard scope.
//   enter         Enter on a focused pill SWITCHES the tab (an InkWell
//                 activation, not a pointer tap).
//   escape        Escape collapses the drawer only while the drawer subtree
//                 holds focus (`GuiShell._closeDrawerOnEscape`); pressed with
//                 focus elsewhere it must leave the drawer alone.
//   collapse      collapsing and re-opening the drawer RESTORES the tab that
//                 was selected — the choice lives in `guiDrawerTabProvider`,
//                 not in the (unmounted) drawer body.
//   tab state     a cross-tab switch keeps one drawer tab's own context: the
//                 branches pane still describes the same plan/project, and the
//                 changes pane keeps the row selected inside the
//                 `pending | journal` switch.
//   j / k         NOT a drawer binding: pressing them with the drawer focused
//                 must not navigate a section away under the operator's feet.
//                 (j/k row navigation ships on the queue / automations / agents
//                 lists, which own their own Focus handlers — recorded in the
//                 report as a drawer gap, not asserted as a feature here.)
//
// Data: the changes feed/journal/diff bytes come from the shared in-process
// `StubDaemon` (the other gui e2e suites' harness); the plan and the project's
// branches are provider overrides (the stub serves neither route), which is
// the same seam context_drawer_branches_tab_test.dart uses.
import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/home/gui_shell.dart'
    show
        GuiSection,
        GuiShell,
        guiDrawerOpenProvider,
        guiDrawerTabProvider,
        kContextDrawerFocusKey,
        kContextDrawerSlotKey;
import 'package:meept_ui/features/home/widgets/context_drawer.dart'
    show ContextTab, contextTabBodyKey, contextTabKey, kContextDrawerKey;
import 'package:meept_ui/models/api_models.dart'
    show BranchInfo, Plan, PlanPhase, Session;
import 'package:meept_ui/providers/branch_provider.dart'
    show projectBranchesProvider;
import 'package:meept_ui/providers/plan_provider.dart'
    show PlanNotifier, PlanState;
import 'package:meept_ui/providers/providers.dart'
    show activeSessionProvider, planProvider, sdkClientProvider, ttsProvider;
import 'package:meept_ui/services/sdk_client.dart';

import '../mocks/fake_tts_notifier.dart';
import 'stub_daemon.dart' show StubDaemon, useRealHttp;

const String _apiKey = 'e2e-drawer-key';

/// The drawer's header controls in render order — the order Tab must walk.
const List<String> kDrawerFocusOrder = [
  'drawer-tab-session',
  'drawer-tab-plans',
  'drawer-tab-branches',
  'drawer-tab-trace',
  'drawer-tab-changes',
  'drawer-close',
];

// ---------------------------------------------------------------------------
// Fixtures
// ---------------------------------------------------------------------------

Session _session(String id) => Session(
  id: id,
  title: 'drawer grammar',
  createdAt: DateTime.utc(2026, 12, 30, 8),
  lastActivity: DateTime.utc(2026, 12, 30, 9),
);

PlanPhase _phase(String planId) => PlanPhase(
  id: '$planId-phase',
  planID: planId,
  name: 'phase one',
  sequence: 1,
  totalSteps: 2,
  completedSteps: 1,
  state: 'pending',
);

/// A NON-live plan bound to the active session: the drawer's selection rule
/// then follows the session, which is what the branches pane describes.
Plan _plan() => Plan(
  id: 'plan-1',
  title: 'drawer grammar plan',
  projectID: 'proj-1',
  state: 'draft',
  sourceSession: 'sess-1',
  createdAt: DateTime.utc(2026, 12, 30, 8),
  updatedAt: DateTime.utc(2026, 12, 30, 9),
  phases: [_phase('plan-1')],
);

/// `planProvider` is a StateNotifierProvider, so the seeded roster is a
/// notifier seeded at construction; the real `drawerActivePlanProvider`
/// derivation then runs over it.
class _SeededPlans extends PlanNotifier {
  _SeededPlans(List<Plan> plans, SdkApiClient client)
    : super(sdkClient: client) {
    state = PlanState(plans: plans);
  }
}

/// One `changes` attention item (internal/rpc/attention.go
/// changesAttentionItems shape) — the drawer's review rows read this feed.
Map<String, dynamic> _changesItem({
  required String id,
  required String path,
}) => {
  'id': 'att:changes:sess-1:$id',
  'kind': 'changes',
  'project_id': 'proj-1',
  'goal_id': 'goal-1',
  'plan_id': 'plan-1',
  'task_id': '',
  'step_id': '',
  'question': 'Accept the staged change to $path?',
  'why':
      'Session sess-1 staged a write to $path (2 added, 1 removed lines). '
      'Accepting applies it through the shared accept path; rejecting leaves '
      'the file untouched.',
  'options': [
    {'key': 'A', 'label': 'accept change'},
    {
      'key': 'B',
      'label': 'reject change',
      'resolve': {
        'rpc': 'changes.reject',
        'params': {'id': id},
      },
    },
  ],
  'recommendation': {'key': 'A', 'rationale': 'the staged change is the ask'},
  'evidence': [
    {'kind': 'change', 'ref': id},
  ],
  'created_at': '2026-12-30T08:00:00Z',
  'age_secs': 120,
  'resolve': {
    'rpc': 'changes.accept',
    'params': {'id': id},
  },
};

/// One pending-changes registry row: the diff BYTES the feed does not carry.
Map<String, dynamic> _pendingChange({
  required String id,
  required String path,
  required String diff,
}) => {
  'id': id,
  'file_path': path,
  'diff': diff,
  'created_at': '2026-12-30T08:00:00Z',
  'expires_at': '2026-12-30T09:00:00Z',
};

/// One accepted-change journal row (journalListItem,
/// internal/comm/http/changes_handlers.go).
Map<String, dynamic> _journalEntry(String id, String path) => {
  'id': id,
  'session_id': 'sess-1',
  'file_path': path,
  'post_sha': 'abcdef1234567890',
  'applied_at': '2026-12-30T07:30:00Z',
  'change_ids': ['chg-9'],
  'pre_image_size': 128,
};

Map<String, dynamic> _jobFileFirst() =>
    _changesItem(id: 'chg-1', path: 'ui/flutter_ui/lib/first.dart');
Map<String, dynamic> _jobFileSecond() =>
    _changesItem(id: 'chg-2', path: 'ui/flutter_ui/lib/second.dart');

const String kFirstPath = 'ui/flutter_ui/lib/first.dart';
const String kSecondPath = 'ui/flutter_ui/lib/second.dart';

// ---------------------------------------------------------------------------
// Harness
// ---------------------------------------------------------------------------

final List<ProviderContainer> _live = [];

/// Unmount the tree, dispose every provider graph (its notifiers cancel their
/// polls) AND the SDK client (its dio timers are the ones that outlive a
/// teardown), then drain the fake clock so no real-socket timer is still
/// pending when the binding checks its invariants.
Future<void> _drain(WidgetTester tester) async {
  await tester.pumpWidget(const SizedBox());
  for (final container in _live.toList()) {
    final client = container.read(sdkClientProvider);
    container.dispose();
    client.dispose();
  }
  _live.clear();
  await tester.pump();
  await tester.pump(const Duration(minutes: 6));
  await tester.pump();
}

void drawerTest(String name, Future<void> Function(WidgetTester tester) body) {
  testWidgets(name, (tester) async {
    try {
      await body(tester);
    } finally {
      await _drain(tester);
    }
  });
}

/// Pump the REAL shell on the chat section with the REAL drawer mounted,
/// against [daemon].
///
/// The shell's own slots are stubbed (a marker body, no session column) so the
/// assertions are about the drawer and the shell's keyboard surface, not about
/// the chat transcript's I/O.
Future<ProviderContainer> _pumpShell(
  WidgetTester tester,
  StubDaemon daemon, {
  ContextTab tab = ContextTab.session,
}) async {
  tester.view.physicalSize = const Size(1600, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWith(
        (ref) => SdkApiClient(
          host: '127.0.0.1',
          port: daemon.port,
          apiKey: _apiKey,
          scheme: 'http',
        ),
      ),
      // No socket: the shell's reconnect listener is not the subject here, and
      // a silent service keeps its poll loop out of the test.
      ttsProvider.overrideWith((ref) => FakeTtsNotifier()),
      planProvider.overrideWith(
        (ref) => _SeededPlans([_plan()], ref.watch(sdkClientProvider)),
      ),
      projectBranchesProvider('proj-1').overrideWith(
        (ref) async => const [
          BranchInfo(name: 'main', isCurrent: true),
          BranchInfo(name: 'feat/drawer'),
        ],
      ),
    ],
  );
  _live.add(container);
  container.read(activeSessionProvider.notifier).state = _session('sess-1');
  container.read(guiDrawerTabProvider.notifier).state = tab;
  container.read(guiDrawerOpenProvider.notifier).state = true;

  await tester.runAsync(() async {
    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: const MaterialApp(
          home: GuiShell(
            section: GuiSection.chat,
            body: Center(child: Text('chat-body-marker')),
            column: SizedBox.shrink(),
          ),
        ),
      ),
    );
    // Let the drawer's deferred activation reads (POL-05's one-shot 1s timer)
    // and the stub's sockets settle on the real event loop.
    await Future<void>.delayed(const Duration(milliseconds: 1400));
  });
  await tester.pump();
  return container;
}

/// Bounded condition poll: alternate real time (the stub's data arrives on the
/// real event loop) with frames (the widget rebuild). Never a sleep.
Future<void> _settle(
  WidgetTester tester,
  bool Function() ready, {
  required String reason,
  Duration timeout = const Duration(seconds: 20),
}) async {
  final deadline = DateTime.now().add(timeout);
  while (DateTime.now().isBefore(deadline)) {
    if (ready()) {
      await tester.pump();
      return;
    }
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 20)),
    );
    await tester.pump(const Duration(milliseconds: 16));
  }
  fail('drawer e2e: timed out waiting for $reason');
}

Future<void> _settleFrames(WidgetTester tester, {int rounds = 6}) async {
  for (var i = 0; i < rounds; i++) {
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 40)),
    );
    await tester.pump();
  }
}

bool _present(String key) => find.byKey(ValueKey(key)).evaluate().isNotEmpty;

/// The drawer key the PRIMARY FOCUS currently sits in (a focused InkWell or
/// IconButton reports its own internal Focus node, so the key is found by
/// walking the ancestors of the focused element), or null when focus is
/// outside every keyed drawer control.
String? _focusedDrawerKey() {
  final context = FocusManager.instance.primaryFocus?.context;
  if (context == null) return null;
  String? found;
  // The focused element's own widget can carry the key (a KeyedSubtree) …
  final ownKey = context.widget.key;
  if (ownKey is ValueKey<String> && ownKey.value.startsWith('drawer-')) {
    found = ownKey.value;
  }
  if (found != null) return found;
  // … otherwise the nearest keyed drawer ancestor is the control. Non-drawer
  // keys (the top bar's picker, the rail entries) are skipped: the trail this
  // feeds is the DRAWER's focus order, not the whole shell's.
  context.visitAncestorElements((element) {
    final key = element.widget.key;
    if (key is ValueKey<String> && key.value.startsWith('drawer-')) {
      found = key.value;
      return false;
    }
    return true;
  });
  return found;
}

/// Tab forward until focus lands on [key] (bounded), returning the drawer keys
/// seen on the way — the traversal trail the focus-order test asserts on.
Future<List<String>> _tabTo(
  WidgetTester tester,
  String key, {
  int maxPresses = 80,
}) async {
  final trail = <String>[];
  for (var i = 0; i < maxPresses; i++) {
    await tester.sendKeyEvent(LogicalKeyboardKey.tab);
    await tester.pump();
    final focused = _focusedDrawerKey();
    if (focused == null) continue;
    if (trail.isEmpty || trail.last != focused) trail.add(focused);
    if (focused == key) return trail;
  }
  fail('drawer e2e: Tab never reached $key (trail: $trail)');
}

/// Tap a drawer tab pill, scrolling the horizontal pill strip first: the
/// drawer is 340px wide and the last pill can sit outside the strip's visible
/// window, where a blind centre-tap would land on the collapse control.
Future<void> _tapTab(WidgetTester tester, ContextTab tab) async {
  final pill = find.byKey(contextTabKey(tab));
  await tester.ensureVisible(pill);
  await tester.pump();
  await tester.tap(pill);
  await tester.pump();
}

String _textOf(WidgetTester tester, String key) {
  final finder = find.byKey(ValueKey(key));
  if (finder.evaluate().isEmpty) return '';
  final widget = tester.widget(finder);
  return widget is Text ? (widget.data ?? '') : '';
}

/// The `name` of the header pill the drawer reports as SELECTED (its Semantics
/// `selected`), so the restored tab is read from the surface rather than from
/// private state. Returns null when no pill claims selection.
String? _selectedPill() {
  for (final tab in ContextTab.values) {
    final pill = find.byKey(contextTabKey(tab));
    if (pill.evaluate().isEmpty) continue;
    // The pill's own Semantics wraps its InkWell; InkWell contributes a
    // flagless Semantics of its own, so take the first node that carries the
    // flag.
    for (final finder in [
      find.descendant(of: pill, matching: find.byType(Semantics)),
      find.ancestor(of: pill, matching: find.byType(Semantics)),
    ]) {
      for (final element in finder.evaluate()) {
        final selected = (element.widget as Semantics).properties.selected;
        if (selected == true) return tab.name;
        if (selected == false) break;
      }
    }
  }
  return null;
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  late StubDaemon daemon;

  setUp(() async {
    daemon = await StubDaemon.start();
    daemon.enqueueAttentionItems([_jobFileFirst(), _jobFileSecond()]);
    daemon.enqueuePendingChanges('sess-1', [
      _pendingChange(
        id: 'chg-1',
        path: kFirstPath,
        diff: '--- a/$kFirstPath\n+++ b/$kFirstPath\n+one\n-two\n',
      ),
      _pendingChange(
        id: 'chg-2',
        path: kSecondPath,
        diff: '--- a/$kSecondPath\n+++ b/$kSecondPath\n+three\n-four\n',
      ),
    ]);
    daemon.scriptJournal([_journalEntry('j-1', kFirstPath)]);
  });

  tearDown(() async {
    await daemon.dispose();
  });

  drawerTest(
    'TestDrawerTabFocusOrder: Tab walks ALL FIVE pills in render order, each '
    'one is keyboard-activatable, and a focused pill is scrolled into view',
    (tester) async {
      await _pumpShell(tester, daemon);
      expect(
        find.byKey(kContextDrawerKey),
        findsOneWidget,
        reason: 'the drawer is mounted and open on the chat section',
      );

      // Walk to the collapse control and read the whole trail back. Every
      // header control — all five pills, then the collapse button — must be a
      // stop, in render order: the pill strip is wider than the drawer, and a
      // plain scroll view let the geometry interleave `drawer-close` between
      // the pills (session, plans, branches, close, trace, close, changes), so
      // two of five tabs could not be picked from the keyboard.
      final trail = await _tabTo(tester, 'drawer-close');

      expect(
        trail,
        equals(kDrawerFocusOrder),
        reason:
            'the drawer is ONE keyboard scope: Tab walks its header in render '
            'order, all five pills then the collapse control. got $trail',
      );

      // Every pill is keyboard-activatable, and the traversal callback scrolls
      // the focused pill into the strip's visible window, so a keyboard user
      // sees the control they landed on instead of an invisible focus.
      await _tabTo(tester, 'drawer-tab-session');
      final drawer = tester.getRect(find.byKey(kContextDrawerKey));
      for (final tab in ContextTab.values) {
        final key = 'drawer-tab-${tab.name}';
        // One Tab per pill: consecutive pills are adjacent stops, which is the
        // ordering claim above, re-proved one activation at a time.
        if (_focusedDrawerKey() != key) {
          await _tabTo(tester, key, maxPresses: 2);
        }
        expect(_focusedDrawerKey(), key, reason: 'Tab must STOP on $key');

        final pill = tester.getRect(find.byKey(contextTabKey(tab)));
        expect(
          pill.left,
          greaterThanOrEqualTo(drawer.left),
          reason: 'a focused pill is scrolled into the drawer: $key at $pill',
        );
        expect(
          pill.right,
          lessThanOrEqualTo(drawer.right),
          reason: 'a focused pill is scrolled into the drawer: $key at $pill',
        );

        await tester.sendKeyEvent(LogicalKeyboardKey.enter);
        await tester.pump();
        expect(
          find.byKey(contextTabBodyKey(tab)),
          findsOneWidget,
          reason: 'Enter on the focused $key pill switches to that tab',
        );
        expect(
          _selectedPill(),
          tab.name,
          reason: 'the activated pill is the selected one',
        );
      }
    },
  );

  drawerTest(
    'TestDrawerEscapeClosesOnlyFromInside: Escape collapses a focused drawer '
    'and leaves an unfocused one alone',
    (tester) async {
      await _pumpShell(tester, daemon);

      // (a) Focus is still on the shell root: Escape is not the drawer's.
      expect(
        _focusedDrawerKey(),
        isNull,
        reason: 'the shell root holds focus right after mount',
      );
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pump();
      expect(
        find.byKey(kContextDrawerKey),
        findsOneWidget,
        reason:
            'Esc from outside the drawer must NOT collapse it (the shell '
            'claims Escape only while the drawer subtree holds focus)',
      );
      // Non-vacuous: the drawer's body really is on screen.
      expect(find.byKey(contextTabBodyKey(ContextTab.session)), findsOneWidget);

      // (b) Focus inside the drawer: Escape collapses it.
      await _tabTo(tester, 'drawer-close');
      expect(_focusedDrawerKey(), 'drawer-close');
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pump();
      expect(
        find.byKey(kContextDrawerKey),
        findsNothing,
        reason: 'Esc from inside the drawer collapses it',
      );
      expect(
        _present('context-drawer-reopen'),
        isTrue,
        reason: 'a collapsed drawer must leave its reopen strip behind',
      );
    },
  );

  drawerTest(
    'TestDrawerEnterSwitchesAndCollapseRestores: Enter activates a pill and '
    'the collapse round-trip brings that tab back',
    (tester) async {
      final container = await _pumpShell(tester, daemon);

      // Keyboard activation, not a pointer tap.
      await _tabTo(tester, 'drawer-tab-branches');
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pump();
      expect(
        find.byKey(contextTabBodyKey(ContextTab.branches)),
        findsOneWidget,
        reason: 'Enter on a focused pill switches the drawer tab',
      );
      expect(container.read(guiDrawerTabProvider), ContextTab.branches);
      expect(_selectedPill(), 'branches');

      // Collapse from the keyboard …
      await _tabTo(tester, 'drawer-close');
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pump();
      expect(
        find.byKey(kContextDrawerKey),
        findsNothing,
        reason: 'the collapse control is keyboard-activatable',
      );
      expect(
        container.read(guiDrawerOpenProvider),
        isFalse,
        reason: 'the shell owns the open flag and recorded the collapse',
      );

      // … and re-open with the strip: the tab choice survives, because the
      // selected tab lives in an app-scope provider, not in the unmounted body.
      await tester.tap(find.byKey(const ValueKey('context-drawer-reopen')));
      await tester.pump();
      expect(
        find.byKey(kContextDrawerKey),
        findsOneWidget,
        reason: 'the reopen strip expands the drawer again',
      );
      expect(
        find.byKey(contextTabBodyKey(ContextTab.branches)),
        findsOneWidget,
        reason:
            'collapsing and re-opening restores the SELECTED tab — the drawer '
            'must not silently fall back to `session`',
      );
      expect(_selectedPill(), 'branches');
      await _settle(
        tester,
        () => _present('drawer-branch-row:main'),
        reason: 'the restored branches body\'s rows',
      );
      expect(
        find.byKey(const ValueKey('drawer-branch-row:main')),
        findsOneWidget,
        reason: 'the restored tab renders its own body, not an empty shell',
      );
      expect(
        find.byKey(kContextDrawerSlotKey),
        findsOneWidget,
        reason: 'the slot keeps its handle while open',
      );
    },
  );

  drawerTest(
    'TestDrawerJKMovesNothing: the drawer has no j/k binding, so the keys '
    'must not navigate a section out from under the drawer',
    (tester) async {
      final container = await _pumpShell(tester, daemon);
      await _tabTo(tester, 'drawer-tab-changes');
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pump();

      for (final key in const [
        LogicalKeyboardKey.keyJ,
        LogicalKeyboardKey.keyK,
      ]) {
        await tester.sendKeyEvent(key);
        await tester.pump();
      }

      // The section did not change, the drawer did not close, and the tab is
      // still the one the operator chose. (j/k row navigation ships on the
      // queue / automations / agents LISTS — the drawer does not implement it,
      // which the report records as a gap.)
      expect(
        container.read(guiDrawerTabProvider),
        ContextTab.changes,
        reason: 'j/k are unbound in the drawer; they must be no-ops there',
      );
      expect(
        find.byKey(kContextDrawerKey),
        findsOneWidget,
        reason: 'j/k must not dismiss the drawer',
      );
      expect(
        find.byKey(contextTabBodyKey(ContextTab.changes)),
        findsOneWidget,
        reason: 'the changes tab is still the mounted body',
      );
    },
  );

  drawerTest(
    'TestDrawerKeepsEachTabsContext: the branches scope and the pending row '
    'selection survive the switches inside and across tabs',
    (tester) async {
      await _pumpShell(tester, daemon, tab: ContextTab.changes);

      // The changes tab's rows come from the attention feed on its one-shot
      // activation timer; wait for them on a condition, not a sleep.
      await _settle(
        tester,
        () => _present('drawer-change-row-chg-1'),
        reason: 'the change rows from the attention feed',
      );
      await _settleFrames(tester);
      expect(
        _textOf(tester, 'drawer-changes-detail-path'),
        kFirstPath,
        reason: 'the detail pane opens on the first row',
      );

      // Select the SECOND row, then flip to the journal half and back.
      await tester.tap(find.byKey(const ValueKey('drawer-change-row-chg-2')));
      await tester.pump();
      expect(_textOf(tester, 'drawer-changes-detail-path'), kSecondPath);

      await tester.tap(
        find.byKey(const ValueKey('drawer-changes-mode-journal')),
      );
      await _settle(
        tester,
        () => _present('drawer-journal-row-j-1'),
        reason: 'the journal rows',
      );
      expect(
        _textOf(tester, 'drawer-journal-path-j-1'),
        kFirstPath,
        reason: 'the journal half lists the accepted entry',
      );

      await tester.tap(
        find.byKey(const ValueKey('drawer-changes-mode-pending')),
      );
      await tester.pump();
      await _settleFrames(tester);
      expect(
        _textOf(tester, 'drawer-changes-detail-path'),
        kSecondPath,
        reason:
            'switching pending ↔ journal must preserve the row selected in '
            'the review half (the two halves are one tab body, one State)',
      );

      // Now cross tabs: branches, then back to changes.
      await _tapTab(tester, ContextTab.branches);
      await _settle(
        tester,
        () => _present('drawer-branch-row:main'),
        reason: 'the branch rows',
      );
      expect(
        find.byKey(contextTabBodyKey(ContextTab.branches)),
        findsOneWidget,
        reason: 'the branches tab mounts its own body',
      );
      expect(
        find.byKey(const ValueKey('drawer-branch-row:feat/drawer')),
        findsOneWidget,
        reason: 'every branch of the planned project is listed',
      );
      final scopeBefore = find
          .byKey(const ValueKey('drawer-branches-scope'))
          .evaluate()
          .isNotEmpty;
      expect(scopeBefore, isTrue);

      await _tapTab(tester, ContextTab.changes);
      await _settleFrames(tester);

      // The branches tab's scope is derived from providers, so it is identical
      // after the round trip; the changes rows come back from the same feed.
      expect(
        find.byKey(contextTabBodyKey(ContextTab.changes)),
        findsOneWidget,
        reason: 'the changes tab re-mounts its body',
      );
      await _settle(
        tester,
        () => _present('drawer-change-row-chg-1'),
        reason: 'the change rows after the round trip',
      );
      expect(
        _present('drawer-change-row-chg-2'),
        isTrue,
        reason: 'both staged files are still listed after the round trip',
      );

      await _tapTab(tester, ContextTab.branches);
      await _settle(
        tester,
        () => _present('drawer-branch-row:main'),
        reason: 'the branch rows after the round trip',
      );
      expect(
        _textOf(tester, 'surface-topbar-eyebrow'),
        '',
        reason:
            'the drawer is not a kit surface — it must not print a rail '
            'eyebrow (documents the boundary the kit keeps)',
      );
      expect(
        find.byKey(const ValueKey('drawer-branches-scope')),
        findsOneWidget,
        reason:
            'the branches scope survives the tab round trip (it is derived '
            'from the shared plan/session providers)',
      );
      expect(
        find.byKey(const ValueKey('drawer-branches-no-plan')),
        findsNothing,
        reason: 'the plan derivation still resolves after the round trip',
      );
    },
  );

  drawerTest(
    'TestDrawerReferencesFocusAnchor: the shell publishes the drawer focus '
    'anchor key that Escape checks',
    (tester) async {
      await _pumpShell(tester, daemon);
      expect(
        find.byKey(kContextDrawerFocusKey),
        findsOneWidget,
        reason:
            'the drawer is wrapped in the shell\'s focus anchor — the node '
            '`esc` tests before it collapses anything',
      );
      final focus = tester.widget<Focus>(find.byKey(kContextDrawerFocusKey));
      expect(
        focus.focusNode,
        isNotNull,
        reason: 'the anchor carries the shell\'s own FocusNode',
      );
      expect(
        focus.focusNode!.hasFocus,
        isFalse,
        reason: 'nothing inside the drawer holds focus at mount',
      );
    },
  );

  // -------------------------------------------------------------------
  // the journal half's revert memory (M6)
  // -------------------------------------------------------------------

  /// Tap a control whose handler performs an HTTP call, and let the real
  /// request land (a tap dispatched from the fake clock would leave it in
  /// flight forever).
  Future<void> tapOverHttp(WidgetTester tester, Finder target) async {
    await tester.runAsync(() async {
      await tester.tap(target);
      await Future<void>.delayed(const Duration(milliseconds: 400));
    });
    await tester.pump();
    await _settleFrames(tester);
  }

  /// Open the changes tab and its `journal` half.
  Future<void> openJournal(WidgetTester tester) async {
    await _settle(
      tester,
      () => _present('drawer-change-row-chg-1'),
      reason: 'the changes tab body',
    );
    await tester.tap(find.byKey(const ValueKey('drawer-changes-mode-journal')));
    await tester.pump();
    await _settle(
      tester,
      () => _present('drawer-journal-row-j-1'),
      reason: 'the journal rows',
    );
  }

  drawerTest(
    'TestDrawerRevertStaysReverted: a reverted entry is never offered again, '
    'even after another tab re-reads the journal',
    (tester) async {
      await _pumpShell(tester, daemon, tab: ContextTab.changes);
      await openJournal(tester);

      // Confirm-gated revert over real HTTP.
      await tapOverHttp(
        tester,
        find.byKey(const ValueKey('drawer-journal-revert-j-1')),
      );
      expect(
        daemon.revertedJournalIds,
        isEmpty,
        reason: 'arming is not a call',
      );
      await tapOverHttp(
        tester,
        find.byKey(const ValueKey('drawer-journal-confirm-j-1')),
      );
      expect(daemon.revertedJournalIds, ['j-1']);

      // The row stays, reading `reverted`, with no action left.
      expect(
        _textOf(tester, 'drawer-journal-status-j-1'),
        'reverted',
        reason: 'the entry is closed even though the wire reports accepted',
      );
      expect(
        find.byKey(const ValueKey('drawer-journal-revert-j-1')),
        findsNothing,
      );

      // Leave the tab and come back: the body is re-mounted and RE-READS the
      // journal, and the daemon still reports the entry as accepted (a revert
      // restores the file; it does not rewrite the journal row).
      final readsBefore = daemon.journalRequestCount;
      await _tapTab(tester, ContextTab.branches);
      await _settle(
        tester,
        () => _present('drawer-branch-row:main'),
        reason: 'the branches body',
      );
      await _tapTab(tester, ContextTab.changes);
      await _settle(
        tester,
        () => daemon.journalRequestCount > readsBefore,
        reason: 'the journal re-read on the re-mounted body',
      );
      await _settle(
        tester,
        () => _present('drawer-journal-row-j-1'),
        reason: 'the journal row after the re-read',
      );

      // The drawer's own memory of the revert survived, so the surface does not
      // re-offer an action whose retry the daemon answers 409 (drift).
      expect(
        _textOf(tester, 'drawer-journal-status-j-1'),
        'reverted',
        reason: 'the re-read entry still reads reverted',
      );
      expect(
        find.byKey(const ValueKey('drawer-journal-revert-j-1')),
        findsNothing,
        reason: 'no revert control on an entry this drawer already reverted',
      );
      expect(
        daemon.revertedJournalIds,
        ['j-1'],
        reason: 'exactly one revert was dispatched in total',
      );
      expect(
        _present('drawer-journal-result'),
        isFalse,
        reason: 'no retry means no 409 failure line',
      );
    },
  );

  // -------------------------------------------------------------------
  // session scope (M7)
  // -------------------------------------------------------------------

  drawerTest(
    'TestDrawerJournalFollowsTheSession: switching sessions drops the previous '
    "session's rows instead of leaving a live revert on them",
    (tester) async {
      final container = await _pumpShell(
        tester,
        daemon,
        tab: ContextTab.changes,
      );
      await openJournal(tester);
      expect(
        _textOf(tester, 'drawer-journal-meta-j-1'),
        contains('session sess-1'),
        reason: 'the row belongs to the session that was active',
      );

      // Session 2 has its own accepted entry; session 1's must not linger.
      daemon.scriptJournal([
        _journalEntry('j-2', kSecondPath)..['session_id'] = 'sess-2',
      ]);
      container.read(activeSessionProvider.notifier).state = _session('sess-2');
      await _settleFrames(tester);

      expect(
        _present('drawer-journal-row-j-1'),
        isFalse,
        reason: "session 1's accepted entry cannot stay under session 2",
      );
      expect(
        find.byKey(const ValueKey('drawer-journal-revert-j-1')),
        findsNothing,
        reason: 'and neither can a live revert button for it',
      );

      // The surface starts the new session on its default half; its own
      // journal is read for THAT session.
      await tester.tap(
        find.byKey(const ValueKey('drawer-changes-mode-journal')),
      );
      await tester.pump();
      await _settle(
        tester,
        () => _present('drawer-journal-row-j-2'),
        reason: "session 2's journal rows",
      );
      expect(daemon.lastJournalQuery['session'], 'sess-2');
      expect(
        _textOf(tester, 'drawer-journal-meta-j-2'),
        contains('session sess-2'),
      );
    },
  );

  // -------------------------------------------------------------------
  // the changes view survives a TAB round trip
  // -------------------------------------------------------------------

  drawerTest(
    'TestDrawerKeepsChangesSelection: the row selected in the review half '
    'survives changes -> branches -> changes',
    (tester) async {
      await _pumpShell(tester, daemon, tab: ContextTab.changes);
      await _settle(
        tester,
        () => _present('drawer-change-row-chg-2'),
        reason: 'the staged rows',
      );
      await _settleFrames(tester);
      expect(
        _textOf(tester, 'drawer-changes-detail-path'),
        kFirstPath,
        reason: 'the detail pane opens on the first row',
      );

      await tester.tap(find.byKey(const ValueKey('drawer-change-row-chg-2')));
      await tester.pump();
      expect(_textOf(tester, 'drawer-changes-detail-path'), kSecondPath);

      // A tab switch UNMOUNTS the changes body; the selection lives in the
      // drawer-session provider, so it comes back with the body.
      await _tapTab(tester, ContextTab.branches);
      await _settle(
        tester,
        () => _present('drawer-branch-row:main'),
        reason: 'the branches body',
      );
      await _tapTab(tester, ContextTab.changes);
      await _settle(
        tester,
        () => _present('drawer-change-row-chg-2'),
        reason: 'the staged rows after the round trip',
      );

      expect(
        _textOf(tester, 'drawer-changes-detail-path'),
        kSecondPath,
        reason: 'the row selected before the tab switch is still selected',
      );
      expect(
        _selectedPill(),
        'changes',
        reason: 'and the changes pill is still the drawer tab',
      );
    },
  );
}
