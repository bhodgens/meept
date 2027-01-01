// GUI test gate — plans/20261219-gui-rail-shell/00T-gui-test-gate.md
// (section 6).
//
// Pins GUI-C1/C5 session-column behaviour: project grouping (the old
// sidebar's grouping, kept per Q1 "the session list is preserved as the new
// session column"), the `needs review` filter, and selection driving the top
// bar breadcrumb.
//
// RED state today: features/home/widgets/session_column.dart does not exist,
// so this file fails at COMPILE on the import below. Leaf 03-01 (session
// column) turns it GREEN.
//
// Gate-pinned seams (recorded as assumptions in the leaf report):
//   * keys: the column is `session-column`, a group header is
//     `session-group-<project basename>`, a row is `session-row-<id>`, the
//     filter chip is `session-filter-needs-review`, and the top bar crumb is
//     `topbar-breadcrumb`.
//   * `sessionNeedsReview` is the filter predicate as a pure function: the
//     drawer/column combine the per-session pending-change count with the
//     pending-claim count, and only that combination is the filter. Pinning
//     it as a function keeps the three states (none / changes / claims)
//     testable without scripting two stub endpoints.
//
// Consolidation wave A (2026-12-26): rows gained a trailing hover `i`
// detail-dialog button (session_detail_dialog.dart), so the row-text
// finders below skip the `i` glyph (see the rowText helper in the
// message-count group). Keys above are unchanged.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'package:meept_ui/core/router.dart';
import 'package:meept_ui/features/home/widgets/session_column.dart';
import 'package:meept_ui/providers/providers.dart'
    show sessionProvider, activeProjectProvider;

import 'pump_app.dart';
import 'stub_daemon.dart';

Key k(String name) => ValueKey(name);

/// Two sessions in two distinct projects; ids/titles are lowercase like every
/// other fixture in this repo.
List<Map<String, dynamic>> twoProjects() => [
  {
    'id': 'sess-alpha',
    'name': 'theme variant work',
    'created_at': '2026-12-19T10:00:00Z',
    'last_activity': '2026-12-19T10:20:00Z',
    'project_path': '/repo/alpha',
  },
  {
    'id': 'sess-beta',
    'name': 'rail shell work',
    'created_at': '2026-12-19T10:01:00Z',
    'last_activity': '2026-12-19T10:21:00Z',
    'project_path': '/repo/beta',
  },
  {
    'id': 'sess-beta-2',
    'name': 'drawer work',
    'created_at': '2026-12-19T10:02:00Z',
    'last_activity': '2026-12-19T10:22:00Z',
    'project_path': '/repo/beta',
  },
];

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  /// The pumped shell, rebuilt by [app] when a test needs another frame on
  /// the real event loop (see [pumpSessions]).
  late ProviderContainer container;
  late GoRouter router;

  Widget app() => UncontrolledProviderScope(
    container: container,
    child: MaterialApp.router(routerConfig: router),
  );

  /// Pump the shell on the chat route and settle its real daemon calls.
  ///
  /// Owner ruling 2026-12-25: the sessions sidebar is a CHAT-PANE panel —
  /// it never mounts on the sessions section — so these column tests pump
  /// `/chat`. The session list arrives over HTTP from the StubDaemon,
  /// triggered by the sessions view's post-frame load. Only `runAsync`
  /// gives dio a real event loop, so the pump and the wait happen inside it
  /// (the discipline gui_flows_test.dart uses). Each row's `N msgs` count
  /// rides the SAME list payload (`message_count`, issue #283), so there is
  /// no per-row work to seed here: a row that mounted a message-count
  /// request would be the bug.
  Future<void> pumpSessions(WidgetTester tester, StubDaemon daemon) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    container = ProviderContainer(overrides: stubOverrides(daemon));
    addTearDown(container.dispose);
    router = buildRouter(initialLocation: '/');
    addTearDown(router.dispose);

    // Owner ruling 2026-12-25: the sidebar only mounts on the chat pane,
    // and nothing on the chat route loads the session list (the sessions
    // section's view used to do it). Kick the same load explicitly inside
    // the real event loop (dio needs runAsync), so the column under test
    // has data.
    await tester.runAsync(() async {
      await container.read(sessionProvider.notifier).loadSessions();
      await tester.pumpWidget(app());
      final deadline = DateTime.now().add(const Duration(seconds: 10));
      while (DateTime.now().isBefore(deadline)) {
        if (container.read(sessionProvider).sessions.isNotEmpty) break;
        await Future<void>.delayed(const Duration(milliseconds: 10));
      }
    });
    await tester.pump();
  }

  group('session column (Q1 preserved session list)', () {
    late StubDaemon daemon;

    setUp(() async {
      daemon = await StubDaemon.start();
      addTearDown(() async => daemon.dispose());
      daemon.enqueueSessionList(twoProjects());
      daemon.enqueueProjectList([
        {
          'id': 'proj-alpha',
          'name': 'alpha',
          'local_path': '/repo/alpha',
          'status': 'active',
        },
        {
          'id': 'proj-beta',
          'name': 'beta',
          'local_path': '/repo/beta',
          'status': 'active',
        },
      ]);
    });

    testWidgets('TestSessionColumnProjectGroups: two projects render two '
        'group headers', (tester) async {
      await pumpSessions(tester, daemon);

      expect(find.byKey(k('session-column')), findsOneWidget);
      expect(
        find.byKey(k('session-group-alpha')),
        findsOneWidget,
        reason: 'Q1: grouping by project survives the shell change',
      );
      expect(
        find.byKey(k('session-group-beta')),
        findsOneWidget,
        reason: 'two distinct projects mean two group headers, not one',
      );
      expect(find.byKey(k('session-row-sess-alpha')), findsOneWidget);
      expect(find.byKey(k('session-row-sess-beta')), findsOneWidget);
      expect(find.byKey(k('session-row-sess-beta-2')), findsOneWidget);
    });

    testWidgets(
      'TestTopbarProjectPickerSelectsProjectNameInSessionList: picking a '
      'project in the top bar selects the matching project group',
      (tester) async {
        await pumpSessions(tester, daemon);

        expect(find.byKey(k('topbar-project-picker')), findsOneWidget);
        await tester.runAsync(() async {
          await tester.tap(find.byKey(k('topbar-project-picker')));
          await tester.pump();
          await Future<void>.delayed(const Duration(milliseconds: 200));
        });
        await tester.pump(const Duration(milliseconds: 100));

        expect(
          find.byKey(k('project-picker-search')),
          findsOneWidget,
          reason: 'the project dropdown opens with a typeahead search field',
        );
        await tester.enterText(find.byKey(k('project-picker-search')), 'beta');
        await tester.pump();
        await tester.runAsync(() async {
          await tester.tap(find.byKey(k('project-option-proj-beta')));
          await tester.pump();
          await Future<void>.delayed(const Duration(milliseconds: 50));
        });
        await tester.pumpAndSettle();

        expect(container.read(activeProjectProvider)?.id, 'proj-beta');
        final header = tester.widget<Container>(
          find.byKey(k('session-group-beta')),
        );
        final decoration = header.decoration as BoxDecoration?;
        expect(
          decoration?.color,
          isNot(Colors.transparent),
          reason:
              'the selected project name is highlighted in the session list',
        );
      },
    );

    testWidgets(
      'TestSessionGroupNameSelectsProject: tapping a project group name '
      'sets the shared project context',
      (tester) async {
        await pumpSessions(tester, daemon);

        await tester.runAsync(() async {
          await tester.tap(find.byKey(k('session-group-beta-project-select')));
          await tester.pump();
          await Future<void>.delayed(const Duration(milliseconds: 200));
        });
        await tester.pump();

        expect(container.read(activeProjectProvider)?.id, 'proj-beta');
      },
    );

    testWidgets('TestSessionColumnSelectionUpdatesHeader: selecting a session '
        'syncs the top-bar project', (tester) async {
      await pumpSessions(tester, daemon);

      final crumb = find.byKey(k('topbar-breadcrumb'));
      expect(crumb, findsOneWidget);
      final before = tester
          .widgetList<Text>(
            find.descendant(of: crumb, matching: find.byType(Text)),
          )
          .map((t) => t.data ?? '')
          .join();
      expect(
        before.contains('rail shell work'),
        isFalse,
        reason: 'nothing is selected before the tap',
      );

      // Select on the real event loop: the tap mounts the overview detail
      // pane, whose initState fetches tasks/plans/trace. Starting those on
      // the fake clock would leave dio's timers pending forever, so tap,
      // render the selected frame and let the replies land inside runAsync
      // (the same discipline pumpSessions uses).
      await tester.runAsync(() async {
        await tester.tap(find.byKey(k('session-row-sess-beta')));
        await tester.pumpWidget(app());
        await Future<void>.delayed(const Duration(milliseconds: 300));
      });
      await tester.pump();

      final after = tester
          .widgetList<Text>(
            find.descendant(of: crumb, matching: find.byType(Text)),
          )
          .map((t) => t.data ?? '')
          .join();
      expect(
        after,
        contains('beta'),
        reason: 'the project context follows the selected session project',
      );
      expect(
        after,
        after.toLowerCase(),
        reason: 'repo rule: all UI text is lowercase',
      );
    });
  });

  group('needs review filter', () {
    // The stub must start OUTSIDE the widget-test fake clock: its HttpServer
    // arms a 2-minute idleTimeout Timer, and one created inside the test
    // body's fake zone is still pending at teardown (setUp runs on the real
    // event loop, which is why the other groups start it there too).
    late StubDaemon daemon;

    setUp(() async {
      daemon = await StubDaemon.start();
      addTearDown(() async => daemon.dispose());
      daemon.enqueueSessionList(twoProjects());
    });

    test('TestSessionColumnFilters: only pending changes or claims pass', () {
      expect(
        sessionNeedsReview(pendingChanges: 0, pendingClaims: 0),
        isFalse,
        reason: 'a session with nothing pending is not in the filter',
      );
      expect(
        sessionNeedsReview(pendingChanges: 2, pendingClaims: 0),
        isTrue,
        reason: 'pending file changes qualify',
      );
      expect(
        sessionNeedsReview(pendingChanges: 0, pendingClaims: 1),
        isTrue,
        reason: 'pending claims qualify',
      );
    });

    testWidgets('TestSessionColumnHasNeedsReviewChip: the filter is reachable '
        'from the column', (tester) async {
      await pumpSessions(tester, daemon);

      // Header rework 2026-12-29 (C4): status filters live in the filter popover.
      await tester.tap(find.byKey(k('session-filter-button')));
      await tester.pumpAndSettle();

      expect(
        find.byKey(k('session-filter-needs-review')),
        findsOneWidget,
        reason: 'the session column carries the needs-review filter',
      );
      expect(find.text('needs review'), findsOneWidget);
    });
  });

  /// Three sessions with distinct `message_count`s, one of them ZERO — the
  /// value that must render as `0 msgs` rather than being hidden.
  List<Map<String, dynamic>> countedSessions() => [
    {
      'id': 'sess-count-high',
      'name': 'theme variant work',
      'created_at': '2026-12-19T10:00:00Z',
      'last_activity': '2026-12-19T10:20:00Z',
      'project_path': '/repo/alpha',
      'message_count': 7,
    },
    {
      'id': 'sess-count-zero',
      'name': 'fresh session',
      'created_at': '2026-12-19T10:01:00Z',
      'last_activity': '2026-12-19T10:21:00Z',
      'project_path': '/repo/alpha',
      'message_count': 0,
    },
    {
      'id': 'sess-count-mid',
      'name': 'rail shell work',
      'created_at': '2026-12-19T10:02:00Z',
      'last_activity': '2026-12-19T10:22:00Z',
      'project_path': '/repo/beta',
      'message_count': 12,
    },
  ];

  group('header layout + inline search (owner correction 2026-12-29)', () {
    late StubDaemon daemon;

    setUp(() async {
      daemon = await StubDaemon.start();
      addTearDown(() async => daemon.dispose());
      daemon.enqueueSessionList(twoProjects());
    });

    testWidgets('TestSessionColumnHeaderRowOrderAndSpacing', (tester) async {
      await pumpSessions(tester, daemon);

      final tabs = find.byKey(k('session-header-tabs'));
      final icons = find.byKey(k('session-header-icons'));
      final filter = find.byKey(k('session-header-filter'));
      expect(tabs, findsOneWidget);
      expect(icons, findsOneWidget);
      expect(filter, findsOneWidget);

      final columnTop = tester.getTopLeft(find.byKey(k('session-column'))).dy;
      final tabsTop = tester.getTopLeft(tabs).dy;
      final iconsTop = tester.getTopLeft(icons).dy;
      final filterTop = tester.getTopLeft(filter).dy;
      expect(
        tabsTop,
        greaterThan(columnTop),
        reason: 'owner: add space above the sessions/collections tabs',
      );
      expect(
        tabsTop - columnTop,
        greaterThanOrEqualTo(12),
        reason: 'owner: the tabs row carries ~16px of top whitespace above it',
      );
      expect(
        iconsTop,
        greaterThanOrEqualTo(tabsTop),
        reason: 'icons row sits beneath the lane tabs',
      );
      expect(
        filterTop,
        greaterThan(iconsTop),
        reason: 'filter summary line sits beneath the icons row',
      );
      expect(
        find.descendant(of: icons, matching: find.byKey(k('session-search'))),
        findsOneWidget,
      );
      expect(
        find.descendant(of: icons, matching: find.byKey(k('session-new'))),
        findsOneWidget,
      );
      expect(
        find.descendant(
          of: icons,
          matching: find.byKey(k('session-column-collapse')),
        ),
        findsOneWidget,
      );
      expect(
        find.descendant(
          of: filter,
          matching: find.byKey(k('session-filter-button')),
        ),
        findsOneWidget,
      );
    });

    testWidgets('TestSessionColumnInlineSemanticSearchFiltersAndCloses', (
      tester,
    ) async {
      daemon.enqueueSearchResults([
        {
          'type': 'session',
          'id': 'sess-alpha',
          'title': 'theme variant work',
          'snippet': '',
          'relevance': 1.0,
        },
      ]);
      await pumpSessions(tester, daemon);

      expect(find.byKey(k('session-search-field')), findsNothing);
      await tester.tap(find.byKey(k('session-search')));
      await tester.pump();

      final field = find.byKey(k('session-search-field'));
      expect(field, findsOneWidget, reason: 'search icon opens the inline box');
      expect(find.byKey(k('session-search-close')), findsOneWidget);
      expect(find.byKey(k('session-search-clear')), findsOneWidget);
      expect(
        tester.widget<TextField>(field).decoration?.hintText,
        'search sessions',
        reason: 'lowercase contextual hint',
      );
      expect(
        router.routerDelegate.state.uri.path,
        isNot('/tools/search'),
        reason: 'search icon toggles the inline box, never routes away',
      );

      await tester.runAsync(() async {
        await tester.enterText(field, 'theme');
        await tester.pump();
        await tester.testTextInput.receiveAction(TextInputAction.done);
        final deadline = DateTime.now().add(const Duration(seconds: 10));
        while (DateTime.now().isBefore(deadline)) {
          if (find.byKey(k('session-row-sess-beta')).evaluate().isEmpty) break;
          await Future<void>.delayed(const Duration(milliseconds: 20));
          await tester.pump();
        }
      });
      await tester.pump();

      expect(daemon.searchSemanticBodies, hasLength(1));
      final body = daemon.searchSemanticBodies.single;
      expect(body['query'], 'theme');
      expect(body['scope'], 'sessions');
      expect(find.byKey(k('session-row-sess-alpha')), findsOneWidget);
      expect(
        find.byKey(k('session-row-sess-beta')),
        findsNothing,
        reason: 'semantic result ids filter the visible session rows',
      );
      expect(find.byKey(k('session-row-sess-beta-2')), findsNothing);

      await tester.runAsync(() async {
        await tester.tap(find.byKey(k('session-search-close')));
        await tester.pump();
      });
      await tester.pump();
      expect(find.byKey(k('session-search-field')), findsNothing);
      expect(find.byKey(k('session-row-sess-alpha')), findsOneWidget);
      expect(
        find.byKey(k('session-row-sess-beta')),
        findsOneWidget,
        reason: 'closing the search box restores the unfiltered list',
      );
      expect(find.byKey(k('session-row-sess-beta-2')), findsOneWidget);
    });
  });

  group('message count from the session list payload (issue #283)', () {
    late StubDaemon daemon;

    setUp(() async {
      daemon = await StubDaemon.start();
      addTearDown(() async => daemon.dispose());
    });

    testWidgets('TestSessionColumnCountsFromListPayload: N sessions render N '
        'counts with ZERO per-session message requests', (tester) async {
      daemon.enqueueSessionList(countedSessions());
      await pumpSessions(tester, daemon);

      Text rowText(String id) {
        final texts = tester.widgetList<Text>(
          find.descendant(
            of: find.byKey(k('session-row-$id')),
            matching: find.byType(Text),
          ),
        );
        // Consolidation wave A (2026-12-26): rows carry a trailing hover `i`
        // detail button after the meta line — take the last CONTENT text
        // (the `N msgs · when` sub-line), skipping the `i` glyph.
        final content = texts
            .where((t) => !(t.data != null && t.data!.trim() == 'i'))
            .toList();
        return content.last;
      }

      expect(
        rowText('sess-count-high').data,
        contains('7 msgs'),
        reason: 'the count comes from message_count on the list row',
      );
      expect(
        rowText('sess-count-mid').data,
        contains('12 msgs'),
        reason: 'every row renders its own count',
      );
      expect(
        rowText('sess-count-zero').data,
        contains('0 msgs'),
        reason:
            'issue #283: zero is a real count and renders `0 msgs`, never a '
            'hidden sub-line',
      );
      expect(
        find.textContaining('— msgs'),
        findsNothing,
        reason: 'the placeholder died with the per-row fetch',
      );
      expect(
        daemon.sessionMessagesRequestCount,
        0,
        reason:
            'N+1 proof: three rendered rows, zero GET /sessions/{id}/messages '
            'calls — the list payload already carried every count',
      );
    });

    testWidgets('TestSessionColumnLegacyPayloadHidesCount: a list without '
        'message_count hides the count instead of fetching', (tester) async {
      // Old-daemon shape: the key is absent entirely.
      daemon.enqueueSessionList([
        for (final session in countedSessions())
          {...session}..remove('message_count'),
      ]);
      await pumpSessions(tester, daemon);

      expect(
        find.textContaining('msgs'),
        findsNothing,
        reason:
            'issue #283 fallback: an absent count hides the sub-line rather '
            'than firing N requests',
      );
      expect(
        find.byKey(k('session-row-sess-count-high')),
        findsOneWidget,
        reason: 'the row itself still renders — only the count is unknown',
      );
      expect(
        daemon.sessionMessagesRequestCount,
        0,
        reason: 'the fallback must NEVER be a per-session fetch',
      );
    });

    test('TestSessionMetaLine: the sub-line omits an unknown count and keeps '
        'a zero', () {
      expect(
        sessionMetaLine(messageCount: null, when: '2m ago'),
        '2m ago',
        reason: 'unknown count (old daemon) = timestamp only',
      );
      expect(
        sessionMetaLine(messageCount: 0, when: '2m ago'),
        '0 msgs · 2m ago',
        reason: 'zero is a count, not an absence',
      );
      expect(
        sessionMetaLine(messageCount: 31, when: '2m ago'),
        '31 msgs · 2m ago',
        reason: 'the normal shape',
      );
    });
  });
}
