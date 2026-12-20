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
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'package:meept_ui/core/router.dart';
import 'package:meept_ui/features/home/widgets/session_column.dart';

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

  Future<GoRouter> pumpSessions(WidgetTester tester, StubDaemon daemon) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final container = ProviderContainer(overrides: stubOverrides(daemon));
    addTearDown(container.dispose);
    final r = buildRouter(initialLocation: '/sessions');
    addTearDown(r.dispose);

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp.router(routerConfig: r),
      ),
    );
    await tester.pump();
    return r;
  }

  group('session column (Q1 preserved session list)', () {
    late StubDaemon daemon;

    setUp(() async {
      daemon = await StubDaemon.start();
      addTearDown(() async => daemon.dispose());
      daemon.enqueueSessionList(twoProjects());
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

    testWidgets('TestSessionColumnSelectionUpdatesHeader: selecting a session '
        'rewrites the top bar breadcrumb', (tester) async {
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

      await tester.tap(find.byKey(k('session-row-sess-beta')));
      await tester.pump();

      final after = tester
          .widgetList<Text>(
            find.descendant(of: crumb, matching: find.byType(Text)),
          )
          .map((t) => t.data ?? '')
          .join();
      expect(
        after,
        contains('rail shell work'),
        reason: 'the breadcrumb names the selected session',
      );
      expect(
        after,
        after.toLowerCase(),
        reason: 'repo rule: all UI text is lowercase',
      );
    });
  });

  group('needs review filter', () {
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
      final daemon = await StubDaemon.start();
      addTearDown(() async => daemon.dispose());
      daemon.enqueueSessionList(twoProjects());

      await pumpSessions(tester, daemon);

      expect(
        find.byKey(k('session-filter-needs-review')),
        findsOneWidget,
        reason: 'the session column carries the needs-review filter',
      );
      expect(find.text('needs review'), findsOneWidget);
    });
  });
}
