// GUI UI test gate — plans/20261228-collections/02-ui/00T-ui-tests.md (T1;
// master contract C5; matrix F10).
//
// Pins the Flutter collections lane: the sessions|collections lane switch,
// the collections list with derived state text (`hot · never archived`),
// the read-only aging policy row (+ settings link), picking a collection to
// filter the session feed, collection chips on session rows, NO
// per-collection retention controls, and the `+` new-collection dialog with
// a searchable multi-select picker, `N selected` footer and create POST.
//
// RED intent today: none of the C5 widget keys exist
// (`session-lane-collections`, `collections-lane`, `collection-row-<id>`,
// `collection-policy-row`, `new-collection-dialog`, `collection-picker-*`,
// `session-collection-chip-<id>`), so the lane assertions fail RED until
// 02-ui/02-flutter-sessions-collections lands. TESTS ONLY.
//
// Gate-pinned seams (recorded assumptions; C5 pins the keys, not the
// affordance wrappers):
//   * the `+` new-collection control is reached as the `+` text (or an
//     add icon) inside `collections-lane` — C5 names it the `"+" control`.
//   * picking a collection is tapping its `collection-row-<id>`.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'package:meept_ui/core/router.dart' show buildRouter;
import 'package:meept_ui/providers/providers.dart' show sessionProvider;

import 'pump_app.dart';
import 'stub_daemon.dart';

Key k(String name) => ValueKey(name);

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  late ProviderContainer container;
  late GoRouter router;

  Widget app() => UncontrolledProviderScope(
    container: container,
    child: MaterialApp.router(routerConfig: router),
  );

  /// Pump the real shell on the chat route (where the sessions column lives
  /// — owner ruling 2026-12-25) and wait until the session column has data.
  Future<void> pumpChatShell(WidgetTester tester, StubDaemon daemon) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    container = ProviderContainer(overrides: stubOverrides(daemon));
    addTearDown(container.dispose);
    router = buildRouter(initialLocation: '/');
    addTearDown(router.dispose);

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

  /// Wait for [finder] to resolve, letting real dio replies land on the
  /// event loop between frames (the stub answers over loopback).
  Future<void> pumpUntilFound(
    WidgetTester tester,
    Finder finder, {
    Duration timeout = const Duration(seconds: 10),
    String? reason,
  }) async {
    final deadline = DateTime.now().add(timeout);
    while (DateTime.now().isBefore(deadline)) {
      if (finder.evaluate().isNotEmpty) return;
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 20)),
      );
      await tester.pump();
    }
    fail('timed out waiting for $finder${reason == null ? '' : ' ($reason)'}');
  }

  /// Tap [finder] on the real event loop so any HTTP the tap starts can
  /// complete before the next assertion frame.
  Future<void> tapAndSettle(WidgetTester tester, Finder finder) async {
    await tester.runAsync(() async {
      await tester.tap(finder);
      await tester.pump();
      await Future<void>.delayed(const Duration(milliseconds: 250));
    });
    await tester.pump();
  }

  /// All Text under [scope] joined — the rendered strings of one row/lane.
  String textsUnder(WidgetTester tester, Finder scope) {
    return tester
        .widgetList<Text>(
          find.descendant(of: scope, matching: find.byType(Text)),
        )
        .map((t) => t.data ?? t.textSpan?.toPlainText() ?? '')
        .join(' ');
  }

  /// Widgets carrying a key whose name mentions `retention` — the per-
  /// collection retention control C5 forbids.
  Finder retentionKeyedWidgets() => find.byWidgetPredicate((w) {
    const keys = <String>[
      'retention',
      'keep-hot-days',
      'never-archive',
      'roll-together',
    ];
    final key = w.key;
    if (key is ValueKey<String>) {
      return keys.any(key.value.contains);
    }
    return false;
  });

  List<Map<String, dynamic>> laneSessions() => [
    {
      'id': 'sess-alpha',
      'name': 'theme variant work',
      'created_at': '2026-12-28T10:00:00Z',
      'last_activity': '2026-12-28T10:20:00Z',
      'project_path': '/repo/alpha',
    },
    {
      'id': 'sess-beta',
      'name': 'rail shell work',
      'created_at': '2026-12-28T10:01:00Z',
      'last_activity': '2026-12-28T10:21:00Z',
      'project_path': '/repo/beta',
    },
    {
      'id': 'sess-gamma',
      'name': 'overwatch board work',
      'created_at': '2026-12-28T10:02:00Z',
      'last_activity': '2026-12-28T10:22:00Z',
      'project_path': '/repo/beta',
    },
    {
      'id': 'sess-delta',
      'name': 'unclustered scratch work',
      'created_at': '2026-12-28T10:03:00Z',
      'last_activity': '2026-12-28T10:23:00Z',
      'project_path': '/repo/beta',
    },
  ];

  /// Two collections in the C4 wire shape: `work` holds alpha+beta, `side
  /// project` holds gamma, delta belongs to none.
  List<Map<String, dynamic>> twoCollections() => [
    {
      'id': 'coll-work',
      'owner_id': '',
      'name': 'work',
      'description': 'sessions about work',
      'created_at': '2026-12-29T09:00:00Z',
      'updated_at': '2026-12-29T09:00:00Z',
      'member_ids': ['sess-alpha', 'sess-beta'],
      'automation_ids': ['job-morning'],
    },
    {
      'id': 'coll-side',
      'owner_id': '',
      'name': 'side project',
      'description': '',
      'created_at': '2026-12-29T09:01:00Z',
      'updated_at': '2026-12-29T09:01:00Z',
      'member_ids': ['sess-gamma'],
      'automation_ids': <String>[],
    },
  ];

  group('collections lane (C5 / F10)', () {
    late StubDaemon daemon;

    setUp(() async {
      daemon = await StubDaemon.start();
      addTearDown(() async => daemon.dispose());
      daemon.enqueueSessionList(laneSessions());
      daemon.enqueueCollections(twoCollections());
    });

    testWidgets('TestCollectionsLaneSwitchRendersBothTabs', (tester) async {
      await pumpChatShell(tester, daemon);

      await pumpUntilFound(
        tester,
        find.byKey(k('session-lane-collections')),
        reason: 'the sessions column must carry the collections lane tab',
      );
      expect(
        find.byKey(k('session-lane-sessions')),
        findsOneWidget,
        reason: 'C5: lane switch is sessions | collections',
      );
      expect(
        find.byKey(k('session-lane-collections')),
        findsOneWidget,
        reason: 'C5: the collections lane tab exists',
      );

      await tapAndSettle(tester, find.byKey(k('session-lane-collections')));
      await pumpUntilFound(
        tester,
        find.byKey(k('collections-lane')),
        reason: 'tapping the collections tab renders collections-lane',
      );
      expect(find.byKey(k('collections-lane')), findsOneWidget);
    });

    testWidgets('TestCollectionsLaneEmptyStateIsLowercase', (tester) async {
      daemon.enqueueCollections(const []);
      await pumpChatShell(tester, daemon);

      await pumpUntilFound(tester, find.byKey(k('session-lane-collections')));
      await tapAndSettle(tester, find.byKey(k('session-lane-collections')));
      final lane = find.byKey(k('collections-lane'));
      await pumpUntilFound(tester, lane);

      final text = textsUnder(tester, lane).trim();
      expect(
        text,
        isNotEmpty,
        reason: 'the empty collections lane renders an empty-state line',
      );
      expect(
        text,
        text.toLowerCase(),
        reason: 'repo rule: all UI text is lowercase (got: $text)',
      );
      expect(
        find.descendant(of: lane, matching: find.byType(InkWell)),
        findsNothing,
        reason: 'no collection rows exist in the empty state',
      );
    });

    testWidgets('TestCollectionsLaneRowsShowDerivedStateAndPolicyRow', (
      tester,
    ) async {
      await pumpChatShell(tester, daemon);

      await pumpUntilFound(tester, find.byKey(k('session-lane-collections')));
      await tapAndSettle(tester, find.byKey(k('session-lane-collections')));
      final lane = find.byKey(k('collections-lane'));
      await pumpUntilFound(
        tester,
        find.byKey(k('collection-row-coll-work')),
        reason: 'the collections lane lists collection-row-<id> per collection',
      );

      expect(find.byKey(k('collection-row-coll-work')), findsOneWidget);
      expect(find.byKey(k('collection-row-coll-side')), findsOneWidget);

      final workRow = textsUnder(
        tester,
        find.byKey(k('collection-row-coll-work')),
      );
      expect(
        workRow,
        contains('work'),
        reason: 'the row names the collection (got: $workRow)',
      );
      expect(
        workRow,
        contains('hot · never archived'),
        reason:
            'C5: derived state with never_archive_hot absent (effective true) '
            'is exactly `hot · never archived` (got: $workRow)',
      );

      // Owner correction 2026-12-29: the read-only aging policy row (chips +
      // settings link) is no longer rendered inline in the collections lane;
      // the settings page owns it.
      expect(
        find.byKey(k('collection-policy-row')),
        findsNothing,
        reason: 'the inline aging policy row is removed from the lane',
      );
      for (final chip in <String>[
        'keep hot ',
        'never archive',
        'rolls together',
      ]) {
        expect(
          // textContaining for the keep-hot chip because it renders its day
          // count (`keep hot 90d`); derived row text is `hot · never
          // archived`, which matches neither needle.
          chip.endsWith(' ') ? find.textContaining(chip) : find.text(chip),
          findsNothing,
          reason: 'no inline policy chip `$chip` in the lane',
        );
      }

      // C5: NO per-collection retention chips — no retention-keyed widget and
      // no toggle/slider/checkbox anywhere in the lane.
      expect(
        retentionKeyedWidgets(),
        findsNothing,
        reason: 'C5: no per-collection retention control is rendered',
      );
      for (final control in <Type>[Switch, SwitchListTile, Checkbox, Slider]) {
        expect(
          find.descendant(of: lane, matching: find.byType(control)),
          findsNothing,
          reason: 'C5: retention policy is global, never a lane control',
        );
      }
    });

    testWidgets('TestCollectionsPolicyRowRemoved', (tester) async {
      // Owner correction 2026-12-29: the inline policy row and its settings
      // link are gone from the collections lane (the settings page and the
      // rail `settings` entry own that surface).
      await pumpChatShell(tester, daemon);

      await pumpUntilFound(tester, find.byKey(k('session-lane-collections')));
      await tapAndSettle(tester, find.byKey(k('session-lane-collections')));
      await pumpUntilFound(tester, find.byKey(k('collections-lane')));

      expect(find.byKey(k('collection-policy-row')), findsNothing);
      expect(find.byKey(k('collection-policy-settings')), findsNothing);
      expect(
        router.routerDelegate.state.uri.path,
        isNot('/settings'),
        reason: 'nothing in the lane routes to /settings on its own',
      );
    });

    testWidgets('TestCollectionsPickFiltersFeedAndRepickClears', (
      tester,
    ) async {
      await pumpChatShell(tester, daemon);

      await pumpUntilFound(tester, find.byKey(k('session-lane-collections')));
      await tapAndSettle(tester, find.byKey(k('session-lane-collections')));
      await pumpUntilFound(tester, find.byKey(k('collection-row-coll-work')));

      // No collection picked yet: hint only, zero session rows (owner
      // correction 2026-12-29 — non-member rows never render here).
      expect(
        find.byKey(k('collections-hint')),
        findsOneWidget,
        reason: 'collections lane with no active collection shows the hint',
      );
      expect(
        find.text('pick a collection to see its sessions'),
        findsOneWidget,
        reason: 'the hint invites picking a collection',
      );
      for (final id in <String>[
        'sess-alpha',
        'sess-beta',
        'sess-gamma',
        'sess-delta',
      ]) {
        expect(
          find.byKey(k('session-row-$id')),
          findsNothing,
          reason: 'no session rows render before a collection is picked',
        );
      }

      await tapAndSettle(tester, find.byKey(k('collection-row-coll-work')));
      await pumpUntilFound(
        tester,
        find.byKey(k('session-row-sess-alpha')),
        reason: 'picking `work` keeps its member rows in the feed',
      );
      expect(
        find.byKey(k('session-row-sess-alpha')),
        findsOneWidget,
        reason: 'sess-alpha is a member of `work`',
      );
      expect(
        find.byKey(k('session-row-sess-beta')),
        findsOneWidget,
        reason: 'sess-beta is a member of `work`',
      );
      expect(
        find.byKey(k('session-row-sess-gamma')),
        findsNothing,
        reason: 'C5: picking a collection filters the feed to its members',
      );
      expect(
        find.byKey(k('session-row-sess-delta')),
        findsNothing,
        reason: 'a session in no collection is filtered out',
      );

      // Picking the active collection again clears the filter: the lane
      // returns to the empty hint with zero session rows (owner correction:
      // the collections lane never falls back to the full session feed).
      await tapAndSettle(tester, find.byKey(k('collection-row-coll-work')));
      await pumpUntilFound(
        tester,
        find.byKey(k('collections-hint')),
        reason: 're-picking the active collection clears the collection pick',
      );
      expect(find.byKey(k('session-row-sess-alpha')), findsNothing);
      expect(find.byKey(k('session-row-sess-beta')), findsNothing);
      expect(find.byKey(k('session-row-sess-gamma')), findsNothing);
      expect(find.byKey(k('session-row-sess-delta')), findsNothing);
    });

    testWidgets('TestCollectionsLaneNoPickShowsHintZeroRows', (tester) async {
      await pumpChatShell(tester, daemon);

      await pumpUntilFound(tester, find.byKey(k('session-lane-collections')));
      await tapAndSettle(tester, find.byKey(k('session-lane-collections')));
      await pumpUntilFound(tester, find.byKey(k('collection-row-coll-work')));

      expect(find.byKey(k('collections-hint')), findsOneWidget);
      final hintText = textsUnder(tester, find.byKey(k('collections-hint')));
      expect(
        hintText,
        'pick a collection to see its sessions',
        reason: 'owner correction: lowercase hint when no collection is picked',
      );
      expect(hintText, hintText.toLowerCase());
      expect(
        find.byWidgetPredicate(
          (w) =>
              w.key is ValueKey<String> &&
              (w.key! as ValueKey<String>).value.startsWith('session-row-'),
        ),
        findsNothing,
        reason: 'collections lane without a pick renders zero session rows',
      );
    });

    testWidgets('TestCollectionsLaneHeaderPlusOpensNewCollectionDialog', (
      tester,
    ) async {
      await pumpChatShell(tester, daemon);

      await pumpUntilFound(tester, find.byKey(k('session-lane-collections')));
      await tapAndSettle(tester, find.byKey(k('session-lane-collections')));
      await pumpUntilFound(tester, find.byKey(k('collection-row-coll-work')));

      expect(
        find.byKey(k('collection-new')),
        findsNothing,
        reason: 'the duplicate in-lane + was removed; header + is lane-aware',
      );
      final plus = find.byKey(k('session-new'));
      expect(plus, findsOneWidget);
      final semantics = tester.getSemantics(plus);
      expect(semantics.label, contains('new collection'));

      await tapAndSettle(tester, plus);
      await pumpUntilFound(
        tester,
        find.byKey(k('new-collection-dialog')),
        reason: 'header + in collections lane opens the new-collection dialog',
      );
      expect(
        find.byKey(k('session-collection-menu-modify')),
        findsNothing,
        reason: 'no collection picked: + opens the create dialog directly',
      );
    });

    testWidgets(
      'TestCollectionsLanePickedPlusShowsMenuAndNewOpensEmptyDialog',
      (tester) async {
        await pumpChatShell(tester, daemon);

        await pumpUntilFound(tester, find.byKey(k('session-lane-collections')));
        await tapAndSettle(tester, find.byKey(k('session-lane-collections')));
        await pumpUntilFound(tester, find.byKey(k('collection-row-coll-work')));

        // Pick a collection: the header + now opens the context menu.
        await tapAndSettle(tester, find.byKey(k('collection-row-coll-work')));
        await tapAndSettle(tester, find.byKey(k('session-new')));
        await pumpUntilFound(
          tester,
          find.byKey(k('session-collection-menu-modify')),
          reason: 'picked collection: + opens the collections context menu',
        );
        // Finish the menu's open transition so the items are hit-testable.
        await tester.pumpAndSettle();
        expect(
          find.byKey(k('session-collection-menu-new')),
          findsOneWidget,
          reason: 'the menu offers new collection',
        );
        expect(find.text('modify collection'), findsOneWidget);
        expect(find.text('new collection'), findsOneWidget);
        expect(
          find.byKey(k('new-collection-dialog')),
          findsNothing,
          reason: 'the menu opens before any dialog',
        );

        await tapAndSettle(
          tester,
          find.byKey(k('session-collection-menu-new')),
        );
        final dialog = find.byKey(k('new-collection-dialog'));
        await pumpUntilFound(
          tester,
          dialog,
          reason: 'menu new collection opens the empty create dialog',
        );
        expect(
          tester
              .widget<TextField>(find.byKey(k('collection-name-field')))
              .controller
              ?.text,
          isEmpty,
          reason: 'new collection dialog starts empty',
        );
        expect(
          textsUnder(tester, find.byKey(k('collection-picker-count'))),
          contains('0 selected'),
        );

        await tapAndSettle(tester, find.text('cancel'));
        await tester.pumpAndSettle();
        expect(find.byKey(k('new-collection-dialog')), findsNothing);
      },
    );

    testWidgets(
      'TestCollectionsLanePickedModifyPrefilledSavesPatchAndMembershipDiff',
      (tester) async {
        daemon.enqueueSchedulerJobs([
          {
            'id': 'job-morning',
            'name': 'morning digest',
            'schedule': '0 9 * * *',
            'type': 'agent',
            'enabled': true,
          },
          {
            'id': 'job-evening',
            'name': 'evening wrap',
            'schedule': '0 18 * * *',
            'type': 'agent',
            'enabled': true,
          },
        ]);
        await pumpChatShell(tester, daemon);

        await pumpUntilFound(tester, find.byKey(k('session-lane-collections')));
        await tapAndSettle(tester, find.byKey(k('session-lane-collections')));
        await pumpUntilFound(tester, find.byKey(k('collection-row-coll-work')));

        await tapAndSettle(tester, find.byKey(k('collection-row-coll-work')));
        await tapAndSettle(tester, find.byKey(k('session-new')));
        await pumpUntilFound(
          tester,
          find.byKey(k('session-collection-menu-modify')),
        );
        await tester.pumpAndSettle();
        await tapAndSettle(
          tester,
          find.byKey(k('session-collection-menu-modify')),
        );
        final dialog = find.byKey(k('new-collection-dialog'));
        await pumpUntilFound(
          tester,
          dialog,
          reason: 'modify collection opens the shared dialog in edit mode',
        );

        expect(
          find.descendant(of: dialog, matching: find.text('modify collection')),
          findsOneWidget,
          reason: 'edit mode title is lowercase modify collection',
        );
        expect(
          find.descendant(of: dialog, matching: find.text('save')),
          findsOneWidget,
        );
        expect(
          tester
              .widget<TextField>(find.byKey(k('collection-name-field')))
              .controller
              ?.text,
          'work',
          reason: 'edit mode prefills the collection name',
        );
        expect(
          tester
              .widget<TextField>(find.byKey(k('collection-description-field')))
              .controller
              ?.text,
          'sessions about work',
          reason: 'edit mode prefills the description',
        );
        // 2 session members + 1 automation member pre-selected.
        expect(
          textsUnder(tester, find.byKey(k('collection-picker-count'))),
          contains('3 selected'),
          reason: 'footer count is prefilled from members + automations',
        );
        // Source tab starts on sessions and lists the loaded sessions.
        expect(
          find.byKey(k('collection-picker-session-sess-alpha')),
          findsOneWidget,
        );
        expect(
          find.byKey(k('collection-picker-session-sess-delta')),
          findsOneWidget,
        );

        // Edit name + description.
        await tester.runAsync(() async {
          await tester.enterText(
            find.byKey(k('collection-name-field')),
            'work renamed',
          );
          await tester.enterText(
            find.byKey(k('collection-description-field')),
            'work only',
          );
          await tester.pump();
        });
        await tester.pump();

        // Session diff: drop beta, add delta (count stays 3).
        await tapAndSettle(
          tester,
          find.byKey(k('collection-picker-session-sess-beta')),
        );
        await tapAndSettle(
          tester,
          find.byKey(k('collection-picker-session-sess-delta')),
        );
        expect(
          textsUnder(tester, find.byKey(k('collection-picker-count'))),
          contains('3 selected'),
        );

        // Automation diff: drop job-morning, add job-evening.
        await tapAndSettle(
          tester,
          find.byKey(k('collection-picker-tab-automations')),
        );
        final morningRow = find.byKey(
          k('collection-picker-automation-job-morning'),
        );
        final eveningRow = find.byKey(
          k('collection-picker-automation-job-evening'),
        );
        await pumpUntilFound(tester, morningRow);
        await pumpUntilFound(tester, eveningRow);
        await tapAndSettle(tester, morningRow);
        await tapAndSettle(tester, eveningRow);
        expect(
          textsUnder(tester, find.byKey(k('collection-picker-count'))),
          contains('3 selected'),
        );

        await tapAndSettle(tester, find.byKey(k('collection-create-submit')));
        final deadline = DateTime.now().add(const Duration(seconds: 10));
        while (DateTime.now().isBefore(deadline) &&
            (daemon.collectionPatchBodies.isEmpty ||
                daemon.collectionMemberAddBodies.length < 2 ||
                daemon.collectionMemberRemoves.length < 2)) {
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
        }

        expect(
          daemon.collectionPatchBodies,
          hasLength(1),
          reason: 'modify submits one PATCH for the changed fields',
        );
        final patch = daemon.collectionPatchBodies.single;
        expect(patch['name'], 'work renamed');
        expect(patch['description'], 'work only');

        final adds = daemon.collectionMemberAddBodies;
        expect(
          adds.any(
            (b) =>
                b['session_id'] == 'sess-delta' &&
                !b.containsKey('automation_id'),
          ),
          isTrue,
          reason: 'membership diff adds the newly selected session (got $adds)',
        );
        expect(
          adds.any((b) => b['automation_id'] == 'job-evening'),
          isTrue,
          reason:
              'membership diff adds the newly selected automation (got $adds)',
        );
        expect(
          adds.any((b) => b['session_id'] == 'sess-alpha'),
          isFalse,
          reason: 'unchanged session members are not re-added',
        );

        final removes = daemon.collectionMemberRemoves;
        expect(
          removes.any(
            (r) =>
                r['collection_id'] == 'coll-work' &&
                r['member_id'] == 'sess-beta' &&
                r['kind'] == '',
          ),
          isTrue,
          reason: 'membership diff removes the dropped session (got $removes)',
        );
        expect(
          removes.any(
            (r) =>
                r['collection_id'] == 'coll-work' &&
                r['member_id'] == 'job-morning' &&
                r['kind'] == 'automation',
          ),
          isTrue,
          reason: 'automation removal passes ?kind=automation (got $removes)',
        );
        expect(
          removes.any((r) => r['member_id'] == 'sess-alpha'),
          isFalse,
          reason: 'unchanged session members are not removed',
        );

        // The lane reflects the updated name and counts.
        final row = find.byKey(k('collection-row-coll-work'));
        var rowText = '';
        final rowDeadline = DateTime.now().add(const Duration(seconds: 5));
        while (DateTime.now().isBefore(rowDeadline)) {
          rowText = textsUnder(tester, row);
          if (rowText.contains('work renamed')) break;
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
        }
        expect(
          rowText,
          contains('work renamed'),
          reason: 'the lane shows the updated collection name (got $rowText)',
        );
        expect(
          rowText,
          contains('2 sessions · 1 automation'),
          reason: 'the lane shows the reconciled member counts (got $rowText)',
        );
      },
    );

    testWidgets('TestCollectionsLaneSearchFiltersCollectionRowsClientSide', (
      tester,
    ) async {
      await pumpChatShell(tester, daemon);

      await pumpUntilFound(tester, find.byKey(k('session-lane-collections')));
      await tapAndSettle(tester, find.byKey(k('session-lane-collections')));
      await pumpUntilFound(tester, find.byKey(k('collection-row-coll-work')));

      await tapAndSettle(tester, find.byKey(k('session-search')));
      final field = find.byKey(k('session-search-field'));
      await pumpUntilFound(tester, field);

      await tester.runAsync(() async {
        await tester.enterText(field, 'side');
        await tester.pump();
      });
      await tester.pump();
      expect(find.byKey(k('collection-row-coll-side')), findsOneWidget);
      expect(
        find.byKey(k('collection-row-coll-work')),
        findsNothing,
        reason: 'collections-lane search filters rows by name/description',
      );
      expect(
        daemon.searchSemanticBodies,
        isEmpty,
        reason: 'collections-lane search is client-side, not semantic HTTP',
      );

      await tapAndSettle(tester, find.byKey(k('session-search-close')));
      expect(find.byKey(k('session-search-field')), findsNothing);
      expect(find.byKey(k('collection-row-coll-work')), findsOneWidget);
      expect(find.byKey(k('collection-row-coll-side')), findsOneWidget);
    });

    testWidgets('TestNewCollectionDialogPickerSearchCountAndCreate', (
      tester,
    ) async {
      await pumpChatShell(tester, daemon);

      await pumpUntilFound(tester, find.byKey(k('session-lane-collections')));
      await tapAndSettle(tester, find.byKey(k('session-lane-collections')));
      final lane = find.byKey(k('collections-lane'));
      await pumpUntilFound(
        tester,
        find.byKey(k('collection-row-coll-work')),
        reason: 'lane must render before the + control can be tapped',
      );
      expect(
        lane,
        findsOneWidget,
        reason: 'the collections lane is the container those rows live in',
      );

      await tapAndSettle(tester, find.byKey(k('session-new')));
      final dialog = find.byKey(k('new-collection-dialog'));
      await pumpUntilFound(
        tester,
        dialog,
        reason: 'C5: `+` opens the new-collection dialog',
      );

      expect(find.byKey(k('collection-name-field')), findsOneWidget);
      expect(find.byKey(k('collection-description-field')), findsOneWidget);
      expect(find.byKey(k('collection-picker-search')), findsOneWidget);
      expect(
        find.byKey(k('collection-picker-session-sess-alpha')),
        findsOneWidget,
      );
      expect(
        find.byKey(k('collection-picker-session-sess-beta')),
        findsOneWidget,
      );
      expect(
        find.byKey(k('collection-picker-session-sess-gamma')),
        findsOneWidget,
      );
      expect(
        find.byKey(k('collection-picker-session-sess-delta')),
        findsOneWidget,
      );

      // gh-541: the picker carries a sessions | automations source tab.
      expect(
        find.byKey(k('collection-picker-tab-sessions')),
        findsOneWidget,
        reason: 'the picker source tab offers sessions',
      );
      expect(
        find.byKey(k('collection-picker-tab-automations')),
        findsOneWidget,
        reason: 'gh-541: the picker source tab offers automations',
      );

      final count = find.byKey(k('collection-picker-count'));
      expect(
        textsUnder(tester, count),
        contains('0 selected'),
        reason: 'C5: the picker footer starts at 0 selected',
      );

      // The picker search narrows the session rows.
      await tester.runAsync(() async {
        await tester.enterText(
          find.byKey(k('collection-picker-search')),
          'theme',
        );
        await tester.pump();
        await Future<void>.delayed(const Duration(milliseconds: 100));
      });
      await tester.pump();
      expect(
        find.byKey(k('collection-picker-session-sess-alpha')),
        findsOneWidget,
        reason: 'the search keeps rows whose session matches the query',
      );
      expect(
        find.byKey(k('collection-picker-session-sess-gamma')),
        findsNothing,
        reason: 'the search narrows the picker to matching sessions',
      );

      // Pick the matching session: the footer counts the selection.
      await tapAndSettle(
        tester,
        find.byKey(k('collection-picker-session-sess-alpha')),
      );
      expect(
        textsUnder(tester, count),
        contains('1 selected'),
        reason: 'C5: picking one session reads `1 selected`',
      );

      await tester.runAsync(() async {
        await tester.enterText(
          find.byKey(k('collection-name-field')),
          'reading list',
        );
        await tester.enterText(
          find.byKey(k('collection-description-field')),
          'sessions worth rereading',
        );
        await tester.pump();
      });
      await tester.pump();

      await tapAndSettle(tester, find.byKey(k('collection-create-submit')));
      final deadline = DateTime.now().add(const Duration(seconds: 10));
      while (DateTime.now().isBefore(deadline) &&
          daemon.collectionCreateBodies.isEmpty) {
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 20)),
        );
        await tester.pump();
      }
      expect(
        daemon.collectionCreateBodies,
        hasLength(1),
        reason: 'C5: submit POSTs /api/v1/session-collections once',
      );
      final body = daemon.collectionCreateBodies.single;
      expect(body['name'], 'reading list');
      expect(body['description'], 'sessions worth rereading');
      expect(
        (body['session_ids'] as List).map((e) => '$e').toList(),
        ['sess-alpha'],
        reason: 'the picked session ids travel in the create payload',
      );
      expect(
        (body['automation_ids'] as List).map((e) => '$e').toList(),
        isEmpty,
        reason: 'gh-541: create always sends automation_ids (empty allowed)',
      );

      // The new collection appears in the lane.
      expect(daemon.collections, hasLength(3));
      final newId = '${daemon.collections.last['id']}';
      await pumpUntilFound(
        tester,
        find.byKey(k('collection-row-$newId')),
        reason: 'C5: on create the collection appears in the lane',
      );
      expect(
        textsUnder(tester, find.byKey(k('collection-row-$newId'))),
        contains('reading list'),
      );
    });

    testWidgets(
      'TestNewCollectionDialogAutomationsTabCreatesWithAutomationIds',
      (tester) async {
        daemon.enqueueSchedulerJobs([
          {
            'id': 'job-morning',
            'name': 'morning digest',
            'schedule': '0 9 * * *',
            'type': 'agent',
            'enabled': true,
          },
        ]);
        await pumpChatShell(tester, daemon);

        await pumpUntilFound(tester, find.byKey(k('session-lane-collections')));
        await tapAndSettle(tester, find.byKey(k('session-lane-collections')));
        await pumpUntilFound(tester, find.byKey(k('collection-row-coll-work')));

        await tapAndSettle(tester, find.byKey(k('session-new')));
        final dialog = find.byKey(k('new-collection-dialog'));
        await pumpUntilFound(tester, dialog);

        await tapAndSettle(
          tester,
          find.byKey(k('collection-picker-tab-automations')),
        );
        final jobRow = find.byKey(
          k('collection-picker-automation-job-morning'),
        );
        await pumpUntilFound(
          tester,
          jobRow,
          reason: 'gh-541: automations tab lists scheduler jobs by id',
        );

        // Search filters automation jobs by name/id, case-insensitively.
        await tester.runAsync(() async {
          await tester.enterText(
            find.byKey(k('collection-picker-search')),
            'MORNING',
          );
          await tester.pump();
          await Future<void>.delayed(const Duration(milliseconds: 100));
        });
        await tester.pump();
        expect(
          find.byKey(k('collection-picker-automation-job-morning')),
          findsOneWidget,
          reason: 'gh-541: the automation search matches the job name',
        );

        await tapAndSettle(tester, jobRow);
        final count = find.byKey(k('collection-picker-count'));
        expect(
          textsUnder(tester, count),
          contains('1 selected'),
          reason: 'gh-541: the footer counts the automation selection',
        );

        await tester.runAsync(() async {
          await tester.enterText(
            find.byKey(k('collection-name-field')),
            'automation list',
          );
          await tester.pump();
        });
        await tester.pump();

        await tapAndSettle(tester, find.byKey(k('collection-create-submit')));
        final deadline = DateTime.now().add(const Duration(seconds: 10));
        while (DateTime.now().isBefore(deadline) &&
            daemon.collectionCreateBodies.isEmpty) {
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
        }
        expect(daemon.collectionCreateBodies, hasLength(1));
        final body = daemon.collectionCreateBodies.single;
        expect(body['name'], 'automation list');
        expect(
          (body['automation_ids'] as List).map((e) => '$e').toList(),
          ['job-morning'],
          reason: 'gh-541: picked automation ids travel in the create payload',
        );
        expect(
          (body['session_ids'] as List).map((e) => '$e').toList(),
          isEmpty,
        );

        final newId = '${daemon.collections.last['id']}';
        await pumpUntilFound(tester, find.byKey(k('collection-row-$newId')));
        final rowText = textsUnder(
          tester,
          find.byKey(k('collection-row-$newId')),
        );
        expect(
          rowText,
          contains('0 sessions · 1 automation'),
          reason:
              'gh-541: the lane row counts session and automation members '
              '(got: $rowText)',
        );
      },
    );

    testWidgets('TestSessionColumnHeaderPlusSessionsLaneOpensNewSessionModal', (
      tester,
    ) async {
      await pumpChatShell(tester, daemon);

      await pumpUntilFound(tester, find.byKey(k('session-row-sess-alpha')));
      final plus = find.byKey(k('session-new'));
      expect(plus, findsOneWidget);
      final semantics = tester.getSemantics(plus);
      expect(semantics.label, contains('new session'));

      await tapAndSettle(tester, plus);
      await pumpUntilFound(
        tester,
        find.byKey(k('new-session-new-project')),
        reason: 'header + in sessions lane still opens the new-session modal',
      );
    });

    testWidgets('TestCollectionsChipAppearsOnMemberSessionRow', (tester) async {
      await pumpChatShell(tester, daemon);

      // The chips live on the session feed rows (sessions lane).
      await pumpUntilFound(
        tester,
        find.byKey(k('session-collection-chip-sess-alpha')),
        reason: 'C5: a member session row carries session-collection-chip-<id>',
      );
      expect(
        find.byKey(k('session-collection-chip-sess-alpha')),
        findsOneWidget,
      );
      expect(
        find.byKey(k('session-collection-chip-sess-beta')),
        findsOneWidget,
      );
      expect(
        find.byKey(k('session-collection-chip-sess-gamma')),
        findsOneWidget,
      );
      expect(
        find.byKey(k('session-collection-chip-sess-delta')),
        findsNothing,
        reason: 'a session in no collection carries no chip',
      );
    });
  });
}
