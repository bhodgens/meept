// Session column hierarchy + `<<` collapse (owner picks, 2026-12-26).
//
// Pins the hierarchy rework on top of the preserved grouping
// (groupSessionsByProject, gate test gui_session_column_test.dart):
//
//   * groups order by their most-recent session's access (already in the
//     grouping — enforced here with sessions OUT of order in the payload),
//   * sessions within a group order by last_activity desc client-side,
//   * the `+/-` header toggle collapses a group; a COLLAPSED group renders
//     its aggregate badge row (review/running/error, xN-multiplied) and
//     hides its rows; state persists across rebuilds (per app session),
//   * the `i` header button opens the project info dialog: path (mono),
//     id, session count, most-recent activity, and the change-directory
//     action (the daemon's project.rebind endpoint powers it),
//   * the sidebar header's `<<` affordance flips the shell's
//     guiColumnOpenProvider to false (the shell renders its chevron-strip
//     reopen state).
//
// Header rework (2026-12-26, owner spec): the header row carries a scoped
// search hand-off (`/tools/search` with SearchScope.sessions, same seam as
// the sessions tab) and the compact `+ new` chip is replaced by a larger
// `+` icon that still opens the new-session modal browser (key
// `session-new` preserved so the modal pins keep working).
//
// Consolidation wave A (2026-12-26): row-level capabilities landed in
// session_column_wave_a_test.dart — row context menu (rename/archive/
// unarchive/copy id/delete permanently, right-click + long-press +
// context-menu key), per-session detail dialog (hover `i`), M14 keyboard
// nav, origin dropdown, search hand-off. The hierarchy/`<<`/modal pins
// below still hold; the row pin "selection is the only write" is now
// "selection is the only write a TAP performs" (menu actions are separate
// gestures).
// Hierarchy-era rework (2026-12-26): pins previously implied by the deleted
// new_session_menu_test.dart (dropdown menu) moved to
// new_session_modal_test.dart.
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/gui_shell.dart'
    show guiColumnOpenProvider;
import 'package:meept_ui/features/home/widgets/session_column.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/session_notifier.dart';
import '../../mocks/mock_websocket_service.dart';
import 'package:go_router/go_router.dart';
import 'package:meept_ui/features/search/search_panel.dart';
import '../../support/hermetic_sdk_client.dart';

class _StubClient extends HermeticSdkClient {
  _StubClient() : super(host: 'localhost', port: 65441);

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => const [];

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async => const [];

  @override
  Future<Map<String, dynamic>> createSession({
    required String title,
    String? agentId,
    String? cwd,
    String? projectId,
  }) async => Session(
    id: 'created-1',
    title: title,
    createdAt: DateTime(2026, 12, 26),
  ).toJson();
}

/// Two projects, three sessions, DELIBERATELY out of order in the payload:
/// project beta is the OLDEST but carries the NEWEST session, so both
/// ordering contracts (groups by recency, sessions within a group by
/// recency) are exercised against a shuffled list. `alpha` carries one
/// running session and two error sessions for the aggregate badges.
List<Session> hierarchySessions() => [
  // beta group — older activity overall.
  Session(
    id: 'sess-beta-1',
    title: 'older beta',
    createdAt: DateTime(2026, 12, 20, 10),
    lastActivity: DateTime(2026, 12, 20, 11),
    projectId: 'proj-beta',
    projectPath: '/repo/beta',
  ),
  // alpha group — newest activity, mixed run states.
  Session(
    id: 'sess-alpha-run',
    title: 'alpha running',
    createdAt: DateTime(2026, 12, 25, 9),
    lastActivity: DateTime(2026, 12, 25, 10),
    projectId: 'proj-alpha',
    projectPath: '/repo/alpha',
  ),
  Session(
    id: 'sess-alpha-err-1',
    title: 'alpha error one',
    createdAt: DateTime(2026, 12, 25, 8),
    lastActivity: DateTime(2026, 12, 25, 8, 30),
    projectId: 'proj-alpha',
    projectPath: '/repo/alpha',
  ),
  // beta's newest — proves beta sorts AFTER alpha as a group but its own
  // sessions sort newest-first within the group.
  Session(
    id: 'sess-beta-2',
    title: 'newer beta',
    createdAt: DateTime(2026, 12, 21, 9),
    lastActivity: DateTime(2026, 12, 21, 10),
    projectId: 'proj-beta',
    projectPath: '/repo/beta',
  ),
  Session(
    id: 'sess-alpha-err-2',
    title: 'alpha error two',
    createdAt: DateTime(2026, 12, 25, 7),
    lastActivity: DateTime(2026, 12, 25, 7, 30),
    projectId: 'proj-alpha',
    projectPath: '/repo/alpha',
  ),
];

Future<ProviderContainer> _pumpColumn(
  WidgetTester tester, {
  List<Session>? sessions,
  Map<String, SessionRunStatus> runStates = const {},
}) async {
  final client = _StubClient();
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWithValue(client),
      sessionProvider.overrideWith(
        (ref) => SessionNotifier(
          sdkClient: client,
          websocket: MockWebSocketService(),
        ),
      ),
      // Project groups keyed by project id: name them through the active
      // project only for the alpha group (beta stays id-keyed, label
      // degrades to the id prefix — exercised in the dialog test).
      activeProjectProvider.overrideWith(
        (_) => const Project(
          id: 'proj-alpha',
          name: 'alpha',
          localPath: '/repo/alpha',
        ),
      ),
    ],
  );
  addTearDown(container.dispose);

  if (sessions != null) {
    container.read(sessionProvider.notifier).updateSessions(sessions);
  }
  if (runStates.isNotEmpty) {
    container.read(sessionRunStatusProvider.notifier).state = runStates;
  }

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: const MaterialApp(
        home: Scaffold(body: SizedBox(width: 320, child: SessionColumn())),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return container;
}

/// Row y-positions in the column's list, in paint order (the ListView keeps
/// document order — the `first` finder respects it).
double rowY(WidgetTester tester, String id) =>
    tester.getRect(find.byKey(ValueKey('session-row-$id'))).top;

double groupY(WidgetTester tester, String label) =>
    tester.getRect(find.byKey(ValueKey('session-group-$label'))).top;

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('hierarchy ordering (owner spec: groups AND sessions by access)', () {
    testWidgets('groups order by their most-recent session (newest first) '
        'and sessions within a group sort last_activity desc, regardless of '
        'payload order', (tester) async {
      tester.view.physicalSize = const Size(480, 1400);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      await _pumpColumn(tester, sessions: hierarchySessions());

      // Group ORDER: alpha (newest member 12-25 10:00) above beta (newest
      // member 12-21 10:00) even though the payload listed beta first.
      expect(
        groupY(tester, 'alpha') < groupY(tester, 'beta'),
        isTrue,
        reason: 'groups sort by their most recent session, newest first',
      );

      // Session ORDER inside alpha: run (10:00) > err-1 (08:30) >
      // err-2 (07:30).
      expect(
        rowY(tester, 'sess-alpha-run') < rowY(tester, 'sess-alpha-err-1'),
        isTrue,
      );
      expect(
        rowY(tester, 'sess-alpha-err-1') < rowY(tester, 'sess-alpha-err-2'),
        isTrue,
      );
      // And inside beta: beta-2 (12-21) > beta-1 (12-20) despite beta-1
      // appearing first in the payload.
      expect(
        rowY(tester, 'sess-beta-2') < rowY(tester, 'sess-beta-1'),
        isTrue,
        reason: 'within-group order is client-side last_activity desc',
      );
    });

    test('groupAggregateBadges: review/running/error aggregate with xN '
        'multipliers, zero counts omitted', () {
      expect(
        groupAggregateBadges(
          runStates: [
            SessionRunStatus.running,
            SessionRunStatus.error,
            SessionRunStatus.error,
          ],
          reviewCount: 3,
        ),
        ['review x3', 'running', 'error x2'],
        reason: 'review counts as xN, x1 omits the multiplier, zeros hide',
      );
      expect(
        groupAggregateBadges(runStates: const [], reviewCount: 0),
        isEmpty,
      );
    });
  });

  group('group collapse (+/- toggle, aggregate badges, persistence)', () {
    testWidgets('collapsing a group hides its rows, keeps the header, and '
        'renders the aggregate badge row from the run-state map', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(480, 1400);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final container = await _pumpColumn(
        tester,
        sessions: hierarchySessions(),
        runStates: const {
          'sess-alpha-run': SessionRunStatus.running,
          'sess-alpha-err-1': SessionRunStatus.error,
          'sess-alpha-err-2': SessionRunStatus.error,
        },
      );

      final headerKey = find.byKey(const ValueKey('session-group-alpha'));
      expect(headerKey, findsOneWidget);

      // Collapse alpha.
      await tester.tap(
        find.byKey(const ValueKey('session-group-alpha-collapse')),
      );
      await tester.pumpAndSettle();

      // Rows hidden, header kept.
      expect(
        find.byKey(const ValueKey('session-row-sess-alpha-run')),
        findsNothing,
      );
      expect(
        find.byKey(const ValueKey('session-row-sess-alpha-err-1')),
        findsNothing,
      );
      expect(headerKey, findsOneWidget);

      // Aggregate badges: 1 running + 2 errors from the run-state map
      // (review stays out — no pending-changes state in this test).
      expect(
        find.byKey(const ValueKey('session-group-alpha-badge-running')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('session-group-alpha-badge-error x2')),
        findsOneWidget,
      );
      // beta rows survive.
      expect(
        find.byKey(const ValueKey('session-row-sess-beta-2')),
        findsOneWidget,
      );

      // Persistence: expand again, then collapse a DIFFERENT group — the
      // provider map keeps both entries (per-project, app-session life).
      await tester.tap(
        find.byKey(const ValueKey('session-group-alpha-collapse')),
      );
      await tester.pumpAndSettle();
      expect(
        find.byKey(const ValueKey('session-row-sess-alpha-run')),
        findsOneWidget,
      );
      expect(
        container.read(sessionGroupCollapseProvider)['proj-alpha'],
        isFalse,
        reason: 'expanded is an explicit false, not an absent key',
      );
    });
  });

  group('project info dialog (the header `i` button)', () {
    testWidgets('dialog carries path (mono), id, session count, most-recent '
        'activity and the change-directory action', (tester) async {
      tester.view.physicalSize = const Size(480, 1400);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final container = await _pumpColumn(
        tester,
        sessions: hierarchySessions()
            .where((s) => s.projectId == 'proj-alpha')
            .toList(),
      );

      await tester.tap(find.byKey(const ValueKey('session-group-alpha-info')));
      await tester.pumpAndSettle();

      // Dialog contents.
      expect(find.byKey(const ValueKey('project-info-title')), findsOneWidget);
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('project-info-path')))
            .data,
        '/repo/alpha',
        reason: 'the group path (mono) from the session projectPath',
      );
      expect(
        tester.widget<Text>(find.byKey(const ValueKey('project-info-id'))).data,
        'proj-alpha',
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('project-info-count')))
            .data,
        '3',
      );
      // Most-recent activity is relativeSessionTime against the newest
      // member — never 'never' for a non-empty group.
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('project-info-activity')))
            .data,
        isNot('never'),
      );
      // The rebind endpoint exists now: the change-directory action is a
      // live button, and the path-only group (no Project row) states WHY
      // it cannot rebind instead of offering the action.
      expect(
        find.byKey(const ValueKey('project-info-change-directory')),
        findsOneWidget,
      );
      expect(find.text('change directory...'), findsOneWidget);
      expect(
        find.byKey(const ValueKey('project-info-norebind-note')),
        findsNothing,
      );

      // Close.
      await tester.tap(find.byKey(const ValueKey('project-info-close')));
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('project-info-title')), findsNothing);
      // Silence the unused-container lint when the dialog needs no reads.
      container.read(sessionGroupCollapseProvider);
    });
  });

  group('<< collapse control (sidebar header -> shell columnOpen)', () {
    testWidgets('the header `<<` flips guiColumnOpenProvider to false (the '
        'shell renders its chevron-strip reopen state)', (tester) async {
      final container = await _pumpColumn(tester, sessions: const []);
      expect(container.read(guiColumnOpenProvider), isTrue);

      await tester.tap(find.byKey(const ValueKey('session-column-collapse')));
      await tester.pumpAndSettle();

      expect(
        container.read(guiColumnOpenProvider),
        isFalse,
        reason:
            'the shell (gui_shell.dart) turns that false into the chevron '
            'strip; the column itself just publishes the state',
      );
    });

    testWidgets('the control is Semantics-labelled for a11y', (tester) async {
      await _pumpColumn(tester, sessions: const []);
      final semantics = tester.getSemantics(
        find.byKey(const ValueKey('session-column-collapse')),
      );
      // Flutter 3.44: the flag surface moved to `flagsCollection`
      // (`SemanticsFlags.isButton`); the per-flag `hasFlag` API is deprecated.
      expect(
        semantics.flagsCollection.isButton,
        isTrue,
        reason: 'an icon-only control must expose a button semantic',
      );
    });
  });

  group('header rework (2026-12-26 owner spec: search + big `+`)', () {
    testWidgets('the header search icon navigates to /tools/search scoped '
        'to sessions (same hand-off as the sessions tab)', (tester) async {
      tester.view.physicalSize = const Size(1200, 800);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final client = _StubClient();
      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWithValue(client),
          sessionProvider.overrideWith(
            (ref) => SessionNotifier(
              sdkClient: client,
              websocket: MockWebSocketService(),
            ),
          ),
        ],
      );
      addTearDown(container.dispose);
      container.read(sessionProvider.notifier).updateSessions(const []);

      final router = GoRouter(
        initialLocation: '/home',
        routes: [
          GoRoute(
            path: '/home',
            builder: (_, __) => const MaterialApp(
              home: Scaffold(
                body: SizedBox(width: 320, child: SessionColumn()),
              ),
            ),
          ),
          GoRoute(
            path: '/tools/search',
            builder: (context, state) {
              final scope = state.extra;
              return Scaffold(
                body: SearchPanel(
                  initialScope: scope is SearchScope ? scope : SearchScope.all,
                ),
              );
            },
          ),
        ],
      );

      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp.router(routerConfig: router),
        ),
      );
      await tester.pumpAndSettle();

      final searchButton = find.byKey(const ValueKey('session-search'));
      expect(searchButton, findsOneWidget);

      await tester.tap(searchButton);
      await tester.pumpAndSettle();

      expect(find.byType(SearchPanel), findsOneWidget);
      final panel = tester.widget<SearchPanel>(find.byType(SearchPanel));
      expect(
        panel.initialScope,
        SearchScope.sessions,
        reason: 'the column hands off the sessions scope, not `all`',
      );
    });

    testWidgets('the bigger `+` replaces the `+ new` chip and still opens '
        'the new-session modal under the preserved key', (tester) async {
      tester.view.physicalSize = const Size(480, 1400);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      // A non-empty list keeps the empty-state `+ new` fallback (out of
      // scope for this rework) off screen, so the absence check is global.
      await _pumpColumn(tester, sessions: hierarchySessions().take(1).toList());

      expect(find.text('+ new'), findsNothing);
      final plus = find.byKey(const ValueKey('session-new'));
      expect(plus, findsOneWidget);
      // At least one Icon(add) of the larger size inside the header button.
      final icon = tester.widget<Icon>(
        find.descendant(of: plus, matching: find.byIcon(Icons.add)),
      );
      expect(
        icon.size,
        greaterThanOrEqualTo(22),
        reason: 'owner spec: a bigger plus glyph (~22-24), not the 10pt chip',
      );
      // Tooltip/Semantics label for a11y.
      final semantics = tester.getSemantics(plus);
      expect(semantics.label, contains('new session'));
      expect(semantics.flagsCollection.isButton, isTrue);

      // Same action: tapping opens the new-session modal browser.
      await tester.tap(plus);
      await tester.pumpAndSettle();
      expect(
        find.byKey(const ValueKey('new-session-new-project')),
        findsOneWidget,
        reason: 'the modal (auto/no-project/project/new-project picker) opens',
      );
    });
  });

  group('C4 compact header (count badge removed, filter popover, lanes)', () {
    testWidgets('header renders no session count badge (C4)', (tester) async {
      tester.view.physicalSize = const Size(480, 1400);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      // Five sessions: the old badge rendered an exact `5` text in the header.
      await _pumpColumn(tester, sessions: hierarchySessions());

      final column = find.byKey(const ValueKey('session-column'));
      expect(column, findsOneWidget);
      expect(
        find.descendant(of: column, matching: find.text('5')),
        findsNothing,
        reason: 'the session count badge is removed from the header (C4)',
      );
    });

    testWidgets('filter button opens one popover with status, origin and '
        'grouping controls (C4)', (tester) async {
      tester.view.physicalSize = const Size(480, 1400);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      await _pumpColumn(tester, sessions: hierarchySessions());

      final filterButton = find.byKey(const ValueKey('session-filter-button'));
      expect(
        filterButton,
        findsOneWidget,
        reason: 'the compact header exposes one filter button',
      );

      // Filter controls are disclosed by the button, not stacked in the
      // header at rest.
      expect(find.text('needs review'), findsNothing);
      expect(find.byKey(const ValueKey('session-origin-filter')), findsNothing);
      expect(find.byKey(const ValueKey('session-grouping')), findsNothing);

      final size = tester.getSize(filterButton);
      expect(size.width, greaterThanOrEqualTo(44));
      expect(size.height, greaterThanOrEqualTo(44));

      await tester.tap(filterButton);
      await tester.pumpAndSettle();

      // Status options.
      expect(find.text('all'), findsWidgets);
      expect(find.text('active'), findsWidgets);
      expect(find.text('needs review'), findsWidgets);
      // Origin and grouping controls live in the same popover.
      expect(
        find.byKey(const ValueKey('session-origin-filter')),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('session-grouping')), findsOneWidget);
    });

    testWidgets('header at rest is <=64px tall (tabs row to first session '
        'row)', (tester) async {
      tester.view.physicalSize = const Size(480, 1400);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      await _pumpColumn(tester, sessions: hierarchySessions());

      final tabsRow = find.byKey(const ValueKey('session-lane-sessions'));
      expect(tabsRow, findsOneWidget);
      // Gate addendum 2026-12-29: measure the HEADER (tabs row top to filter
      // row bottom), not to the first session row - the project group header
      // (>=44px tap target + padding) is not part of the header. Assertions on
      // the numbers are unchanged.
      final filterRow = find.byKey(const ValueKey('session-filter-button'));
      expect(filterRow, findsOneWidget);
      final height =
          tester.getRect(filterRow).bottom - tester.getRect(tabsRow).top;
      expect(
        height,
        lessThanOrEqualTo(64),
        reason:
            'header at rest is the tabs row plus one compact filter row '
            '(got $height px)',
      );
    });

    testWidgets('lane tabs render only when grouping is three lanes (C4)', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(480, 1400);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final container = await _pumpColumn(
        tester,
        sessions: hierarchySessions(),
      );

      // Default identity feed: no lane tab row.
      expect(find.byKey(const ValueKey('session-lane-tabs')), findsNothing);
      expect(find.byKey(const ValueKey('session-lane-projects')), findsNothing);

      // Three lanes: row appears with the three lane keys.
      container.read(sessionColumnModeProvider.notifier).state =
          SessionColumnMode.lanes;
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('session-lane-tabs')), findsOneWidget);
      expect(
        find.byKey(const ValueKey('session-lane-projects')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('session-lane-employees')),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('session-lane-agents')), findsOneWidget);

      // Project only: the row hides again.
      container.read(sessionColumnModeProvider.notifier).state =
          SessionColumnMode.projectOnly;
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('session-lane-tabs')), findsNothing);
      expect(find.byKey(const ValueKey('session-lane-projects')), findsNothing);
      expect(
        find.byKey(const ValueKey('session-lane-employees')),
        findsNothing,
      );
      expect(find.byKey(const ValueKey('session-lane-agents')), findsNothing);
    });
  });
}
