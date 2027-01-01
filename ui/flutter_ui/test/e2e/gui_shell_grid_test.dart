// Shell grid shape + panel-state persistence (2026-12-25 fix wave).
//
// Audit refs (.scratch/ui-rail-audit-2026-12-25.md):
//   F-04/F-13 — the shell must mirror the mockup grid
//     (sketches/gui-layouts/02-variant-a-rail-split.html `.app`):
//     row 1 = 48px [brand | topbar], row 2 = [rail | ctx | main | drawer],
//     row 3 = 32px footer spanning the FULL width beneath all regions.
//     Before this fix the shell was one flat Row with the top bar and
//     footer buried inside the centre pane.
//   F-07 — drawer/column open state must survive section switches (it
//     used to live on the per-route shell state, so every navigation
//     reset it). The narrow-window yield rule must be reversible via the
//     reopen chevrons landed in a46f9aa97.
//   F-12 — the chat centre pane must carry exactly ONE 48px header bar
//     (the two-stack GuiTopBar + ChatView header used to measure 96px).
//
// Hermetic: shell slots stubbed like gui_key_dispatch_test.dart.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import '../support/material_finders.dart';

import 'package:go_router/go_router.dart';

import 'package:meept_ui/features/home/gui_shell.dart';
import 'package:meept_ui/features/home/widgets/gui_footer.dart'
    show GuiFooter, kFooterHeight;
import 'package:meept_ui/features/home/widgets/gui_topbar.dart'
    show GuiBrandCell, GuiTopBar, kTopBarHeight;
import 'package:meept_ui/providers/providers.dart'
    show sdkClientProvider, websocketProvider;
import 'package:meept_ui/services/websocket_service.dart';

import '../support/hermetic_sdk_client.dart';

class _OfflineSdkClient extends HermeticSdkClient {
  _OfflineSdkClient() : super(host: 'localhost', port: 65530);

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => [];

  @override
  Future<String> getClientConfig() async => '';
}

class _OfflineWebSocket extends WebSocketService {
  _OfflineWebSocket() : super(host: 'localhost', port: 65530);

  @override
  Future<void> connect({String? path}) async {}
  @override
  void disconnect() {}
  @override
  void send(Map<String, dynamic> message) {}

  @override
  bool get isConnected => false;
}

Widget _marker(String path) =>
    Scaffold(body: Center(child: Text('marker:$path')));

GoRouter _router() {
  return GoRouter(
    initialLocation: '/',
    routes: [
      for (final entry in kSectionRoutes.entries)
        GoRoute(
          path: entry.value,
          builder: (_, __) => GuiShell(
            section: entry.key,
            body: _marker(entry.value),
            column: const SizedBox.shrink(),
            drawer: const SizedBox.shrink(),
          ),
        ),
    ],
  );
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  Future<(GoRouter, ProviderContainer)> pumpShell(
    WidgetTester tester, {
    Size size = const Size(1440, 900),
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final r = _router();
    addTearDown(r.dispose);
    final container = ProviderContainer(
      overrides: [
        sdkClientProvider.overrideWith((_) => _OfflineSdkClient()),
        websocketProvider.overrideWith((_) => _OfflineWebSocket()),
      ],
    );
    addTearDown(container.dispose);

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp.router(routerConfig: r),
      ),
    );
    await tester.pump();
    return (r, container);
  }

  group('shell grid shape (F-04 / F-13, 2026-12-25)', () {
    testWidgets('TestGridRowOne: a 48px brand+topbar band spans the shell '
        'top, with the brand cell inside the rail column', (tester) async {
      await pumpShell(tester);

      final shell = tester.getSize(find.byType(GuiShell));
      // Row 1: the brand cell and the top bar both sit in the top 48px.
      expect(
        tester.getTopRight(find.byType(GuiTopBar)).dy,
        lessThanOrEqualTo(kTopBarHeight),
      );
      expect(tester.getBottomRight(find.byType(GuiTopBar)).dy, kTopBarHeight);
      expect(
        tester.getBottomRight(find.byType(GuiBrandCell)).dy,
        kTopBarHeight,
      );
      // Brand cell occupies the rail column's width at the far left.
      final brandRect = tester.getRect(find.byType(GuiBrandCell));
      expect(brandRect.left, 0);
      expect(brandRect.width, 68, reason: 'mockup --rail:68px brand track');
      // The top bar spans everything RIGHT of the brand cell (ctx+main+drawer).
      final barRect = tester.getRect(find.byType(GuiTopBar));
      expect(barRect.left, 68);
      expect(barRect.right, shell.width);
      // The brand no longer renders inside the top bar (F-04).
      expect(
        find.descendant(
          of: find.byType(GuiTopBar),
          matching: find.text('meept'),
        ),
        findsNothing,
      );
    });

    testWidgets('TestGridRowThree: the 32px footer spans the FULL shell '
        'width beneath ALL regions (F-13)', (tester) async {
      await pumpShell(tester);

      final shell = tester.getSize(find.byType(GuiShell));
      final footer = tester.getRect(find.byType(GuiFooter));
      expect(footer.height, kFooterHeight);
      expect(
        footer.width,
        shell.width,
        reason:
            'F-13: the foot band spans all four columns, not just '
            'the centre pane',
      );
      expect(footer.bottom, shell.height);
      // It sits BELOW the rail, the column and the drawer (full-width band).
      expect(footer.top, greaterThan(kTopBarHeight));
      // The rail extends down to the footer's top edge (row 2 is 1fr).
      final rail = tester.getRect(find.byKey(const ValueKey('rail-rail')));
      expect(rail.bottom, footer.top);
    });

    testWidgets('TestTopBarSpansDrawerTrack: the top bar keeps its span '
        'while the drawer is open (grid-area topbar covers ctx+main+drawer)', (
      tester,
    ) async {
      await pumpShell(tester); // drawer defaults open

      final shell = tester.getSize(find.byType(GuiShell));
      final barRect = tester.getRect(find.byType(GuiTopBar));
      expect(barRect.right, shell.width);
    });
  });

  group('panel state persistence (F-07, 2026-12-25)', () {
    testWidgets('TestDrawerStateSurvivesSectionSwitch: a closed drawer '
        'stays closed after switching sections and back', (tester) async {
      final (r, container) = await pumpShell(tester);

      // Close the drawer through the top bar toggle (the toggle itself
      // stays visible when closed — the observable is the reopen strip).
      await tester.tap(findByTooltip('context drawer'));
      await tester.pump();
      final strips = find.byKey(const ValueKey('context-drawer-reopen'));
      expect(
        strips,
        findsWidgets,
        reason: 'sanity: closing the drawer leaves the reopen strip',
      );
      final countBefore = tester.widgetList(strips).length;

      // Switch to sessions and back to chat — a full shell rebuild
      // (per-route _LayoutShell instances).
      r.go('/sessions');
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));
      r.go('/');
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      expect(
        tester
            .widgetList(find.byKey(const ValueKey('context-drawer-reopen')))
            .length,
        countBefore,
        reason:
            'F-07: the closed drawer must NOT silently re-open on '
            'navigation (the old per-route state reset would render zero '
            'reopen strips after switching back); during the 300ms route '
            'transition two shells can legally coexist, so the count is '
            'compared, not pinned to 1',
      );
    });

    testWidgets('TestDrawerTabSurvivesSectionSwitch: the selected drawer '
        'tab outlives the shell instance', (tester) async {
      final (r, container) = await pumpShell(tester);

      // Wave B (2026-12-26): the drawer is the 5-tab surface (session |
      // plans | trace | tasks | changes). This harness stubs the drawer
      // (drawer: SizedBox.shrink), so pick the tab through the provider —
      // the same seam _selectDrawerTab writes — instead of tapping a pill.
      container.read(guiDrawerTabProvider.notifier).state = ContextTab.trace;
      await tester.pump();
      final before = container.read(guiDrawerTabProvider);

      r.go('/sessions');
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));
      r.go('/');
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      final after = container.read(guiDrawerTabProvider);
      expect(
        after,
        before,
        reason:
            'F-07: the drawer tab lives above the shell, so a section '
            'switch cannot reset it to the default',
      );
    });

    testWidgets('TestYieldRuleIsReversible: below the competing-panels '
        'threshold opening the drawer yields the column, and the column '
        'chevron brings it back', (tester) async {
      final (r, container) = await pumpShell(tester);
      tester.view.physicalSize = const Size(1100, 900);
      tester.view.devicePixelRatio = 1.0;
      await tester.pump();

      // The yield fires on TOGGLE (both panels start open on mount): cycle
      // the drawer closed->open so _setDrawerOpen(true) runs at 1100px.
      await tester.tap(findByTooltip('context drawer'));
      await tester.pump();
      await tester.tap(findByTooltip('context drawer'));
      await tester.pump();

      expect(
        find.byKey(const ValueKey('session-column-reopen')),
        findsOneWidget,
        reason: 'the yielded column leaves its reopen chevron',
      );

      // Reversible: click the chevron, the column comes back (and the
      // drawer yields back per the same rule).
      await tester.tap(find.byKey(const ValueKey('session-column-reopen')));
      await tester.pump();
      expect(
        find.byKey(const ValueKey('session-column-collapse')),
        findsOneWidget,
        reason: 'the column reopened — the yield is not a one-way door',
      );
      expect(
        find.byKey(const ValueKey('context-drawer-reopen')),
        findsNothing,
        reason:
            'the yield rule lives on the DRAWER toggle only '
            '(_setDrawerOpen): reopening the column does not close the '
            'drawer — both panels are simply open again',
      );

      // And the restored state survives a section switch too.
      r.go('/sessions');
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));
      r.go('/');
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));
      expect(
        find.byKey(const ValueKey('session-column-collapse')),
        findsOneWidget,
        reason: 'F-07: column open state persists across sections',
      );
    });

    // Session-citizens owner ruling 2026-12-28: the context drawer is
    // session-specific. It renders on the sessions (chat) section only and
    // must be absent on plans, tasks, agents, overwatch, queue, automations.
    testWidgets(
      'TestDrawerScopedToSessions: drawer present on chat, absent on every '
      'other section (no slot, no toggle, no reopen strip)',
      (tester) async {
        final (r, _) = await pumpShell(tester);

        // chat: drawer slot + topbar toggle present.
        expect(find.byKey(kContextDrawerSlotKey), findsOneWidget);
        expect(findByTooltip('context drawer'), findsOneWidget);

        for (final section in GuiSection.values) {
          if (section == GuiSection.chat) continue;
          r.go(kSectionRoutes[section]!);
          await tester.pump();
          await tester.pumpAndSettle();
          expect(
            find.byKey(kContextDrawerSlotKey),
            findsNothing,
            reason: 'no drawer slot on ${section.name}',
          );
          expect(
            findByTooltip('context drawer'),
            findsNothing,
            reason: 'no drawer toggle on ${section.name}',
          );
          expect(
            find.byKey(const ValueKey('context-drawer-reopen')),
            findsNothing,
            reason: 'no drawer reopen strip on ${section.name}',
          );
        }

        // Back on chat: the drawer still renders (state preserved).
        r.go('/');
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 400));
        expect(find.byKey(kContextDrawerSlotKey), findsOneWidget);
      },
    );

    testWidgets('TestCompetingPanelsWidthIsTheComposition (D-03): the yield '
        'threshold equals rail + column + drawer + 720px of centre', (
      tester,
    ) async {
      // The doc claimed rail + column + drawer + 720 of centre while the
      // constant said 1200: windows 1200-1415 kept both panels open over a
      // 504-719px centre, below the documented contract.
      expect(kCompetingPanelsWidth, 68 + kContextColumnWidth + 340 + 720);
      expect(kCompetingPanelsWidth, 1416);
    });

    testWidgets('TestYieldRunsOnMount (D-03): a fresh shell below the '
        'threshold yields the column with NO toggle', (tester) async {
      // 1300 is above the old 1200 constant and below the real 1416
      // composition: exactly the band the bug covered.
      final (_, container) = await pumpShell(
        tester,
        size: const Size(1300, 900),
      );
      await tester.pump();
      await tester.pump();

      expect(
        container.read(guiDrawerOpenProvider),
        isTrue,
        reason: 'the drawer keeps the space',
      );
      expect(
        container.read(guiColumnOpenProvider),
        isFalse,
        reason:
            'the yield must run on MOUNT, not only on a toggle — both '
            'panels default to open, so a first frame kept them both',
      );
    });

    testWidgets('TestNoYieldOnWideMount (D-03): a wide mount keeps both '
        'panels open', (tester) async {
      final (_, container) = await pumpShell(tester); // 1440 wide
      await tester.pump();
      await tester.pump();

      expect(container.read(guiDrawerOpenProvider), isTrue);
      expect(container.read(guiColumnOpenProvider), isTrue);
    });
  });
}
