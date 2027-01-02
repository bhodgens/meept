// QA/UAT sweep 2026-12-27 — GUI shell, navigation, drawers, tools hub,
// keyboard, help/palette, route table, and the settings modal route.
//
// Data: the reusable mock dataset at tool/mock_daemon/mock_dataset.json
// (in-process via qa_helpers.dart) plus the existing in-process StubDaemon
// for the real-router/socket flows. Hermetic: no shared servers.
import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import '../support/material_finders.dart';

import 'package:go_router/go_router.dart';

import 'package:meept_ui/core/router.dart' show buildRouter;
import 'package:meept_ui/features/home/gui_shell.dart';
import 'package:meept_ui/features/home/tools_dropdown.dart'
    show kToolCategoryOrder, kToolEntries, toolRoutePaths;
import 'package:meept_ui/features/home/widgets/context_drawer.dart';
import 'package:meept_ui/features/home/widgets/gui_rail.dart'
    show kRailContainerKey, kRailWidthCompact, kRailWidthExpanded;
import 'package:meept_ui/features/home/widgets/help_dialog.dart' show kHelpRows;
import 'package:meept_ui/features/overwatch/overwatch_models.dart';
import 'package:meept_ui/features/overwatch/overwatch_provider.dart';
import 'package:meept_ui/features/settings/settings_page.dart';
import 'package:meept_ui/features/tasks/tasks_section.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/providers/status_message_provider.dart';
import 'package:meept_ui/providers/tool_exit_guard.dart';
import 'package:meept_ui/services/route_restore.dart' show gRestoredRoute;
import 'package:meept_ui/widgets/background_image.dart' show BackgroundImage;
import 'package:meept_ui/widgets/command_palette.dart' show CommandPalette;
import 'package:meept_ui/widgets/destructive_confirmation_dialog.dart';
import 'package:meept_ui/widgets/tool_panel_shell.dart' show ToolPanelShell;

import '../e2e/pump_app.dart';
import '../e2e/stub_daemon.dart';
import 'qa_helpers.dart';

/// Seeded overwatch notifier so the drawer's changes tab reads deterministic
/// mock attention items without touching the network.
class _SeededOverwatch extends OverwatchNotifier {
  _SeededOverwatch(this.items, {this.failure}) : super(OfflineSdkClient()) {
    state = OverwatchState(attention: items, isLoading: false, error: failure);
  }

  final List<AttentionItem> items;
  final String? failure;

  @override
  Future<bool?> refresh() async {
    state = OverwatchState(attention: items, isLoading: false, error: failure);
    return failure == null;
  }
}

/// One `changes` attention item derived from a mock-dataset pending change.
AttentionItem _changeAttentionItem(Map<String, dynamic> change) =>
    AttentionItem.fromJson({
      'id': 'att:changes:qa-chat-long:${change['id']}',
      'kind': 'changes',
      'project_id': 'qa-project-1',
      'session_id': 'qa-chat-long',
      'question': 'accept the staged change to ${change['file_path']}?',
      'why': 'qa fixture staged write',
      'options': [
        {'key': 'A', 'label': 'accept change'},
        {'key': 'B', 'label': 'reject change'},
      ],
      'recommendation': {'key': 'A', 'rationale': 'qa recommended'},
      'evidence': [
        {'kind': 'change', 'ref': change['id']},
      ],
      'created_at': change['created_at'],
      'age_secs': 120,
      'resolve': {
        'rpc': 'changes.accept',
        'params': {'id': change['id']},
      },
    });

Session _datasetSession(String id) => Session.fromJson(
  (mockDataset['sessions'] as List).cast<Map<String, dynamic>>().firstWhere(
    (s) => s['id'] == id,
  ),
);

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  late StubDaemon daemon;

  setUp(() async {
    daemon = await StubDaemon.start();
    addTearDown(() async => daemon.dispose());
  });

  // Bounded settle: live tickers (tasks duration ticker, polls) keep
  // scheduling frames once real daemon data lands; on a slow CI runner the
  // data can arrive mid-pumpAndSettle, which then burns its 10-minute fake
  // timeout. Fixed pumps always terminate and still flush animations.
  Future<void> settleFrames(WidgetTester tester) async {
    for (var i = 0; i < 20; i++) {
      await tester.pump(const Duration(milliseconds: 100));
    }
  }

  Future<void> runReal(WidgetTester tester, Future<void> Function() fn) async {
    await tester.runAsync(() async {
      await fn();
      await Future<void>.delayed(const Duration(milliseconds: 160));
    });
    await settleFrames(tester);
  }

  /// Real app router against the StubDaemon (real HTTP/socket event loop).
  Future<GoRouter> pumpReal(
    WidgetTester tester,
    String location, {
    Size size = const Size(1440, 900),
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);
    final container = ProviderContainer(overrides: stubOverrides(daemon));
    addTearDown(container.dispose);
    final router = buildRouter(initialLocation: location);
    addTearDown(router.dispose);
    await runReal(tester, () async {
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp.router(routerConfig: router),
        ),
      );
      await tester.pump();
    });
    return router;
  }

  /// Hermetic shell on a minimal router (offline clients, no daemon).
  Future<(GoRouter, ProviderContainer)> pumpOffline(
    WidgetTester tester, {
    String initialLocation = '/',
    Size size = const Size(1440, 900),
    Widget? Function(GuiSection section)? bodyBuilder,
    List<Override> extraOverrides = const [],
  }) async {
    final router = GoRouter(
      initialLocation: initialLocation,
      routes: [
        for (final entry in kSectionRoutes.entries)
          GoRoute(
            path: entry.value,
            builder: (_, __) => GuiShell(
              section: entry.key,
              body: bodyBuilder?.call(entry.key),
            ),
          ),
      ],
    );
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);
    final container = ProviderContainer(
      overrides: [...offlineOverrides(), ...extraOverrides],
    );
    addTearDown(container.dispose);
    addTearDown(router.dispose);
    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp.router(routerConfig: router),
      ),
    );
    await tester.pump();
    return (router, container);
  }

  // -------------------------------------------------------------------------
  // Rail
  // -------------------------------------------------------------------------
  group('rail entries / order / keys / labels / highlight', () {
    testWidgets('entries render in GuiSection order then tools and settings, '
        'with lowercase labels and the active section highlighted', (
      tester,
    ) async {
      final router = await pumpReal(tester, '/');

      final order = <String>[
        for (final s in GuiSection.values) s.name,
        'tools',
        'settings',
      ];
      double? lastTop;
      for (final name in order) {
        final rect = tester.getRect(find.byKey(ValueKey('rail-$name')));
        expect(
          rect.top,
          isNotNull,
          reason: 'every rail entry must be laid out ($name)',
        );
        if (lastTop != null) {
          expect(
            rect.top,
            greaterThan(lastTop),
            reason: 'rail order drift at $name',
          );
        }
        lastTop = rect.top;
      }

      expect(railEntrySelected(tester, 'chat'), isTrue);
      for (final s in GuiSection.values.where((s) => s != GuiSection.chat)) {
        expect(railEntrySelected(tester, s.name), isFalse);
      }
      expect(railEntrySelected(tester, 'tools'), isFalse);
      expect(railEntrySelected(tester, 'settings'), isFalse);

      // Labels are lowercase kSectionLabels.
      for (final s in GuiSection.values) {
        final label = find.descendant(
          of: find.byKey(ValueKey('rail-${s.name}')),
          matching: find.byType(Text),
        );
        final text = tester.widget<Text>(label).data!;
        expect(text, kSectionLabels[s]);
        expect(text, text.toLowerCase());
      }

      // Tapping plans moves the highlight and the route.
      await runReal(tester, () async {
        await tester.tap(find.byKey(const ValueKey('rail-plans')));
        await tester.pump();
      });
      expect(router.state.uri.path, '/plans');
      expect(railEntrySelected(tester, 'plans'), isTrue);
      expect(railEntrySelected(tester, 'chat'), isFalse);
    });

    testWidgets('automations shows no letter hint (gui-only a, F-03)', (
      tester,
    ) async {
      await pumpReal(tester, '/');
      final tooltip = tester.widget<Tooltip>(
        find.descendant(
          of: find.byKey(const ValueKey('rail-automations')),
          matching: find.byType(Tooltip),
        ),
      );
      expect(tooltip.message, 'automations');
      // The TUI-parity letters remain on the rail.
      final queueTip = tester.widget<Tooltip>(
        find.descendant(
          of: find.byKey(const ValueKey('rail-queue')),
          matching: find.byType(Tooltip),
        ),
      );
      expect(queueTip.message, 'queue · q');
    });

    testWidgets('compact rail repositions the session-column chevrons to '
        'the compact rail edge', (tester) async {
      await pumpReal(tester, '/', size: const Size(1440, 640));
      final rail = tester.getRect(find.byKey(kRailContainerKey));
      expect(rail.width, kRailWidthCompact);

      final strip = find.byKey(const ValueKey('session-column-collapse'));
      final rects = [
        for (var i = 0; i < strip.evaluate().length; i++)
          tester.getRect(strip.at(i)),
      ];
      expect(
        rects.any(
          (r) =>
              r.width == 22 &&
              r.right <= kRailWidthCompact + kContextColumnWidth &&
              r.height > 100,
        ),
        isTrue,
        reason:
            'collapse chevron must be a 22px hit strip inside the column edge '
            '(${kRailWidthCompact + kContextColumnWidth}); rects=$rects',
      );
    });

    testWidgets('expanded rail keeps its 68 rail / 356 column edge', (
      tester,
    ) async {
      await pumpReal(tester, '/');
      final rail = tester.getRect(find.byKey(kRailContainerKey));
      expect(rail.width, kRailWidthExpanded);
      final strip = find.byKey(const ValueKey('session-column-collapse'));
      final rects = [
        for (var i = 0; i < strip.evaluate().length; i++)
          tester.getRect(strip.at(i)),
      ];
      expect(
        rects.any(
          (r) =>
              r.width == 22 &&
              r.right <= kRailWidthExpanded + kContextColumnWidth &&
              r.height > 100,
        ),
        isTrue,
        reason: 'rects=$rects',
      );
    });
  });

  // -------------------------------------------------------------------------
  // Top bar + footer
  // -------------------------------------------------------------------------
  group('top bar and footer', () {
    testWidgets('breadcrumb reads section / active project name lowercase', (
      tester,
    ) async {
      final (_, container) = await pumpOffline(
        tester,
        initialLocation: '/',
        bodyBuilder: (_) => const SizedBox.shrink(),
      );
      container.read(activeProjectProvider.notifier).state = const Project(
        id: 'p-long',
        name: 'A VERY LONG PROJECT NAME',
      );
      await tester.pump();

      final crumb = find.byKey(const ValueKey('topbar-breadcrumb'));
      final text = tester
          .widgetList<Text>(
            find.descendant(of: crumb, matching: find.byType(Text)),
          )
          .map((t) => t.data ?? '')
          .join();
      expect(text.startsWith('sessions/'), isTrue);
      expect(text, text.toLowerCase());
      expect(
        text,
        contains('a very long project name'),
        reason: 'the top-bar project selector names the active project',
      );
    });

    testWidgets('top bar search opens the palette, find opens search, the '
        'drawer toggle closes/opens, and the connection chip shows details', (
      tester,
    ) async {
      final router = await pumpReal(tester, '/');

      // A-17/R4-09: the search chip advertises the bound palette chord.
      expect(find.text('ctrl+x'), findsOneWidget);
      expect(find.text('cmd k'), findsNothing);

      await runReal(tester, () async {
        await tester.tap(find.text('search sessions, plans, tasks…'));
        await tester.pump();
      });
      expect(find.text('command palette'), findsOneWidget);
      await runReal(tester, () async {
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pump();
      });
      expect(find.text('command palette'), findsNothing);

      await runReal(tester, () async {
        await tester.tap(findByTooltip('find'));
        await tester.pump();
      });
      expect(router.state.uri.path, '/tools/search');

      await runReal(tester, () async {
        await tester.tap(findByTooltip('back (esc)'));
        await tester.pump();
      });
      expect(router.state.uri.path, '/');

      // Drawer toggle (top bar icon) collapses and leaves the reopen strip.
      await runReal(tester, () async {
        await tester.tap(findByTooltip('context drawer'));
        await tester.pump();
      });
      expect(find.byKey(kContextDrawerKey), findsNothing);
      expect(
        find.byKey(const ValueKey('context-drawer-reopen')),
        findsOneWidget,
      );
      await runReal(tester, () async {
        await tester.tap(find.byKey(const ValueKey('context-drawer-reopen')));
        await tester.pump();
      });
      expect(find.byKey(kContextDrawerKey), findsOneWidget);

      // Connection chip opens the connection status window.
      await runReal(tester, () async {
        await tester.tap(findByTooltip('connection details'));
        await tester.pump();
      });
      // 2026-12-31 contract delta: the chip now opens the state-aware
      // connection status window (title `connection` + one of the
      // disconnected / connecting / connected views) instead of the old
      // read-only `connection details` dialog.
      expect(
        find.byKey(const ValueKey('connection-status-dialog')),
        findsOneWidget,
      );
      expect(find.text('connection'), findsWidgets);
      expect(
        find.byKey(const ValueKey('connection-close-button')),
        findsOneWidget,
      );
      await runReal(tester, () async {
        await tester.tap(find.byKey(const ValueKey('connection-close-button')));
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 300));
      });
      expect(
        find.byKey(const ValueKey('connection-status-dialog')),
        findsNothing,
      );
    });

    testWidgets('footer shows per-section hint, verbosity chip, changes chip '
        'and transient status messages', (tester) async {
      final (router, container) = await pumpOffline(
        tester,
        initialLocation: '/plans',
        bodyBuilder: (_) => const SizedBox.shrink(),
        extraOverrides: [
          verbosityProvider.overrideWith((ref) => VerbosityNotifier()),
        ],
      );
      expect(router.state.uri.path, '/plans');
      expect(find.byKey(const ValueKey('footer-state')), findsOneWidget);
      expect(
        tester.widget<Text>(find.byKey(const ValueKey('footer-hint'))).data,
        kSectionHints[GuiSection.plans],
      );
      expect(
        tester
            .widget<Text>(
              find.descendant(
                of: find.byKey(const ValueKey('footer-chip-verbosity')),
                matching: find.byType(Text),
              ),
            )
            .data,
        'verbosity normal',
      );

      // Ctrl+V cycles verbosity and its feedback is visible in the footer on
      // a non-chat section (the composer's status line is not mounted there).
      await pressCtrl(tester, LogicalKeyboardKey.keyV);
      expect(
        tester
            .widget<Text>(
              find.descendant(
                of: find.byKey(const ValueKey('footer-chip-verbosity')),
                matching: find.byType(Text),
              ),
            )
            .data,
        'verbosity verbose',
      );
      expect(
        tester.widget<Text>(find.byKey(const ValueKey('footer-hint'))).data,
        'verbosity: verbose',
      );
      expect(router.state.uri.path, '/plans');

      // Transient message takes over the hint zone until it clears.
      container.read(statusMessageProvider.notifier).state =
          'no active session';
      await tester.pump();
      expect(
        tester.widget<Text>(find.byKey(const ValueKey('footer-hint'))).data,
        'no active session',
      );

      // Wait out the transient 2.5s auto-clear so no timer is pending.
      container.read(statusMessageProvider.notifier).state = null;
      await tester.pump();
      await tester.pump(const Duration(seconds: 3));
      expect(
        tester.widget<Text>(find.byKey(const ValueKey('footer-hint'))).data,
        kSectionHints[GuiSection.plans],
      );
    });
  });

  // -------------------------------------------------------------------------
  // Sessions column collapse/reopen + narrow yield
  // -------------------------------------------------------------------------
  group('sessions column chevrons and narrow yield', () {
    testWidgets('collapse chevron hides the column and shows the reopen '
        'chevron at the rail edge; reopen restores the column', (tester) async {
      final (_, container) = await pumpOffline(tester);
      expect(find.byKey(const ValueKey('session-column')), findsOneWidget);

      Map<String, Rect> railEntryRects() => {
        for (final s in GuiSection.values)
          s.name: tester.getRect(find.byKey(ValueKey('rail-${s.name}'))),
        'tools': tester.getRect(find.byKey(const ValueKey('rail-tools'))),
        'settings': tester.getRect(find.byKey(const ValueKey('rail-settings'))),
      };
      final openEntryRects = railEntryRects();

      final collapse = find.byKey(const ValueKey('session-column-collapse'));
      await tester.tap(collapse.last);
      await tester.pump();
      expect(find.byKey(const ValueKey('session-column')), findsNothing);
      expect(
        container.read(guiColumnOpenProvider),
        isFalse,
        reason: 'the collapse control writes the app-scope provider',
      );
      final reopen = find.byKey(const ValueKey('session-column-reopen'));
      expect(reopen, findsOneWidget);
      final reopenRect = tester.getRect(reopen.last);
      expect(
        reopenRect.width,
        22,
        reason: 'the reopen chevron hit strip is narrowed to 22px (C3)',
      );
      expect(
        reopenRect.height,
        48,
        reason: 'the handle is a header-height tab (C3, 2026-12-29)',
      );
      expect(
        reopenRect.right,
        kRailWidthExpanded,
        reason:
            'the closed-sidebar reopen tab sits left of the rail/sidebar '
            'border (owner correction 2026-12-30)',
      );
      // A-06/R4-04: the strip overlays the rail's right edge, so the rail's
      // entries must be inset by the hit width — none of their tap rects may
      // reach under the reopen strip.
      for (final entry in railEntryRects().entries) {
        expect(
          entry.value.right,
          lessThanOrEqualTo(reopenRect.left),
          reason:
              'the reopen strip must not cover rail-${entry.key} '
              '(right ${entry.value.right} > strip left ${reopenRect.left})',
        );
      }

      await tester.tap(reopen.last);
      await tester.pump();
      expect(find.byKey(const ValueKey('session-column')), findsOneWidget);
      expect(container.read(guiColumnOpenProvider), isTrue);
      expect(
        railEntryRects(),
        openEntryRects,
        reason: 'with the column open the rail entries keep full width',
      );
    });

    testWidgets('narrow window: opening the drawer yields the column and the '
        'column chevron reverses it', (tester) async {
      final (_, container) = await pumpOffline(
        tester,
        size: const Size(1100, 900),
      );
      // Toggle once to fire the yield rule below the threshold.
      await tester.tap(findByTooltip('context drawer'));
      await tester.pump();
      await tester.tap(findByTooltip('context drawer'));
      await tester.pump();
      expect(container.read(guiDrawerOpenProvider), isTrue);
      expect(container.read(guiColumnOpenProvider), isFalse);
      final reopen = find.byKey(const ValueKey('session-column-reopen'));
      expect(reopen, findsOneWidget);
      expect(
        tester.getRect(reopen.last).width,
        22,
        reason: 'the yielded column reopen strip keeps the 22px hit width',
      );
    });
  });

  // -------------------------------------------------------------------------
  // Context drawer (mock dataset)
  // -------------------------------------------------------------------------
  group('context drawer (4 tabs, mock dataset)', () {
    Future<ProviderContainer> pumpDrawer(
      WidgetTester tester, {
      required ContextTab tab,
      required DatasetSdkClient client,
      Session? session,
      List<Override> extra = const [],
      bool seedTasks = true,
      bool seedPlans = true,
    }) async {
      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWithValue(client),
          websocketProvider.overrideWithValue(OfflineWebSocket()),
          if (session != null)
            activeSessionProvider.overrideWith((ref) => session),
          ...extra,
        ],
      );
      addTearDown(container.dispose);
      if (seedTasks) await container.read(taskProvider.notifier).loadTasks();
      if (seedPlans) await container.read(planProvider.notifier).loadPlans();
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp(
            home: Scaffold(
              body: SizedBox(
                width: 340,
                child: ContextDrawer(tab: tab, onTab: (_) {}, onClose: () {}),
              ),
            ),
          ),
        ),
      );
      await tester.pump();
      return container;
    }

    testWidgets('all five tabs render in consolidation order and switch '
        'through the pill row', (tester) async {
      final client = DatasetSdkClient(mockDataset);
      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWithValue(client),
          websocketProvider.overrideWithValue(OfflineWebSocket()),
        ],
      );
      addTearDown(container.dispose);
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: const _DrawerTabHost(),
        ),
      );
      await tester.pump();
      for (final tab in ContextTab.values) {
        expect(find.byKey(contextTabKey(tab)), findsOneWidget);
      }
      // Tasks retired to the full-width rail section: no drawer tasks pill.
      expect(find.byKey(const ValueKey('drawer-tab-tasks')), findsNothing);
      // The tasks tab RETIRED with the 302 rail section (four tabs now):
      // the pill strip must still switch bodies through the surviving tab.
      await tester.ensureVisible(find.byKey(contextTabKey(ContextTab.plans)));
      await tester.pump();
      await tester.tap(find.byKey(contextTabKey(ContextTab.plans)));
      await tester.pump();
      expect(find.byKey(contextTabBodyKey(ContextTab.plans)), findsOneWidget);
      expect(find.byKey(contextTabBodyKey(ContextTab.session)), findsNothing);
    });

    testWidgets('session tab renders the mock active session metadata and '
        'the cached daemon default model', (tester) async {
      final session = _datasetSession('qa-chat-long');
      final client = DatasetSdkClient(mockDataset);
      await pumpDrawer(
        tester,
        tab: ContextTab.session,
        client: client,
        session: session,
      );
      expect(
        find.byKey(const ValueKey('drawer-session-overview')),
        findsOneWidget,
      );
      expect(find.text(session.title.toLowerCase()), findsOneWidget);
      expect(find.text('qa-chat-long'), findsOneWidget);
      expect(find.text('gui'), findsOneWidget);
      expect(find.text('420'), findsOneWidget);
      expect(find.text('qa-project-1'), findsOneWidget);
      // Model row is fetched by the 1s activation timer (POL-05).
      expect(find.text('-'), findsWidgets);
      await tester.pump(const Duration(seconds: 1));
      await tester.pump();
      expect(find.text('qa-model-1'), findsOneWidget);
    });

    testWidgets('plans tab renders the mock plan, phase, leaf and owner rows', (
      tester,
    ) async {
      final client = DatasetSdkClient(mockDataset);
      await pumpDrawer(
        tester,
        tab: ContextTab.plans,
        client: client,
        session: _datasetSession('qa-chat-long'),
      );
      expect(find.text('qa ui sweep'), findsOneWidget);
      expect(find.text('1 verify'), findsOneWidget);
      expect(find.text('step 2/4'), findsOneWidget);
      expect(find.text('qa-agent'), findsOneWidget);
      expect(find.text('verify'), findsOneWidget);
      expect(find.text('none.'), findsOneWidget);
    });

    // The drawer Tasks tab RETIRED (302-tree-outline ship): the rail Tasks
    // section is the only tasks surface and it is PROJECT-scoped. These two
    // cases carry the drawer cases' intent onto that surface.
    Future<ProviderContainer> pumpTasksSection(
      WidgetTester tester, {
      required DatasetSdkClient client,
    }) async {
      tester.view.physicalSize = const Size(1400, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);
      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWithValue(client),
          websocketProvider.overrideWithValue(OfflineWebSocket()),
          activeProjectProvider.overrideWith(
            (ref) => const Project(
              id: 'qa-project-1',
              name: 'qa-project-1',
              localPath: '/Volumes/tmp/qa-project-1',
            ),
          ),
        ],
      );
      addTearDown(container.dispose);
      await container.read(taskProvider.notifier).loadTasks();
      await container.read(planProvider.notifier).loadPlans();
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: const MaterialApp(home: Scaffold(body: TasksSection())),
        ),
      );
      await tester.pump();
      return container;
    }

    Future<void> drainSection(WidgetTester tester) async {
      await tester.pumpWidget(const SizedBox());
      await tester.pump(const Duration(seconds: 2));
    }

    testWidgets('tasks section groups the project dataset under its plan and '
        'filters by state', (tester) async {
      final client = DatasetSdkClient(mockDataset);
      await pumpTasksSection(tester, client: client);

      expect(find.byKey(const ValueKey('tasks-tree')), findsOneWidget);
      // plan-qa-1 heads its tasks; the ungrouped task-qa-3 still renders.
      expect(find.text('qa ui sweep'), findsOneWidget);
      expect(find.text('verify chat scroll restoration'), findsOneWidget);
      expect(find.text('verify tasks drawer tree'), findsOneWidget);
      // task-qa-4 lives in qa-project-2: out of the active project's scope.
      expect(find.text('failed task fixture'), findsNothing);
      expect(client.stepRequests, isEmpty);

      // Filter chip narrows the rows (the plan head stays).
      await tester.tap(
        find.byKey(const ValueKey('tasks-filter-chip-completed')),
      );
      await tester.pump();
      expect(find.text('verify chat scroll restoration'), findsNothing);
      expect(find.text('verify settings modal exit paths'), findsOneWidget);
      expect(find.text('qa ui sweep'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('tasks-filter-chip-all')));
      await tester.pump();
      expect(find.text('verify chat scroll restoration'), findsOneWidget);

      await drainSection(tester);
    });

    testWidgets('tasks section inspector reads the steps route and the '
        'per-step tool-call timeline', (tester) async {
      final client = DatasetSdkClient(mockDataset);
      await pumpTasksSection(tester, client: client);

      await tester.tap(find.byKey(const ValueKey('tasks-task-row-task-qa-1')));
      await tester.pump();
      await tester.pump();
      expect(client.stepRequests, contains('task-qa-1'));
      expect(find.byKey(const ValueKey('tasks-inspector')), findsOneWidget);
      expect(find.text('build mock daemon'), findsWidgets);

      // IC1: attribution is per-step (step-qa-1-1), never the task's linked
      // session transcript.
      await tester.tap(
        find.byKey(const ValueKey('tasks-step-row-step-qa-1-1')),
      );
      await tester.pump();
      await tester.pump();
      expect(client.stepToolCallRequests, contains('step-qa-1-1'));
      expect(client.messageRequests, isEmpty);
      expect(find.text('file_write'), findsOneWidget);
      expect(find.textContaining('exit status 1'), findsOneWidget);

      await drainSection(tester);
    });

    testWidgets('trace tab loads after its activation timer, renders rows, '
        'and refetches when the active session switches', (tester) async {
      final client = DatasetSdkClient(
        mockDataset,
        traces: {
          'qa-chat-long': [
            {
              'input_summary': 'run the qa sweep',
              'intent_type': 'command',
              'classifier_method': 'regex',
              'confidence': '0.9',
              'handler_case': 'H1',
              'task_id': 'task-qa-1',
              'turn_id': 'turn-1',
            },
          ],
          'qa-chat-short': [
            {
              'input_summary': 'summarize the mock dataset layout',
              'intent_type': 'chat',
              'classifier_method': 'model',
              'confidence': '0.8',
              'handler_case': 'H2',
              'task_id': '',
              'turn_id': 'turn-2',
            },
          ],
        },
      );
      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWithValue(client),
          websocketProvider.overrideWithValue(OfflineWebSocket()),
          activeSessionProvider.overrideWith(
            (ref) => _datasetSession('qa-chat-long'),
          ),
        ],
      );
      addTearDown(container.dispose);
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: const MaterialApp(
            home: Scaffold(
              body: SizedBox(
                width: 340,
                child: ContextDrawer(
                  tab: ContextTab.trace,
                  onTab: _noopTab,
                  onClose: _noopClose,
                ),
              ),
            ),
          ),
        ),
      );
      await tester.pump();
      expect(client.traceRequests, isEmpty, reason: 'POL-05: no mount fetch');
      await tester.pump(const Duration(seconds: 1));
      await tester.pump();
      expect(client.traceRequests, ['qa-chat-long']);
      expect(find.text('run the qa sweep'), findsOneWidget);

      // Switch active session: rows reset and the new session is fetched.
      container.read(activeSessionProvider.notifier).state = _datasetSession(
        'qa-chat-short',
      );
      await tester.pump();
      await tester.pump();
      await tester.pump();
      expect(client.traceRequests, contains('qa-chat-short'));
      expect(find.text('summarize the mock dataset layout'), findsOneWidget);
      expect(find.text('run the qa sweep'), findsNothing);
    });

    testWidgets('trace tab error state renders the one-line error', (
      tester,
    ) async {
      final client = DatasetSdkClient(mockDataset, failTrace: true);
      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWithValue(client),
          websocketProvider.overrideWithValue(OfflineWebSocket()),
          activeSessionProvider.overrideWith(
            (ref) => _datasetSession('qa-chat-long'),
          ),
        ],
      );
      addTearDown(container.dispose);
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: const MaterialApp(
            home: Scaffold(
              body: SizedBox(
                width: 340,
                child: ContextDrawer(
                  tab: ContextTab.trace,
                  onTab: _noopTab,
                  onClose: _noopClose,
                ),
              ),
            ),
          ),
        ),
      );
      await tester.pump();
      await tester.pump(const Duration(seconds: 1));
      await tester.pump();
      expect(find.byKey(const ValueKey('drawer-trace-error')), findsOneWidget);
    });

    testWidgets('changes tab shows the empty state for the mock dataset '
        '(no changes-kind attention items)', (tester) async {
      final client = DatasetSdkClient(mockDataset);
      final seeded = _SeededOverwatch(const []);
      await pumpDrawer(
        tester,
        tab: ContextTab.changes,
        client: client,
        session: _datasetSession('qa-chat-long'),
        extra: [overwatchProvider.overrideWith((ref) => seeded)],
      );
      // The changes tab's activation timer fires after 1s; the empty state is
      // not shown before that (C-10).
      await tester.pump(const Duration(seconds: 1));
      await tester.pump();
      expect(
        find.byKey(const ValueKey('drawer-changes-count')),
        findsOneWidget,
      );
      expect(find.text('0 changes'), findsOneWidget);
      expect(find.text('nothing pending for this session.'), findsOneWidget);
    });

    testWidgets('changes tab renders a file row derived from the mock pending '
        'change and counts it in the chip', (tester) async {
      final changes =
          (mockDataset['pending_changes'] as Map)['qa-chat-long'] as List;
      final items = [
        _changeAttentionItem(Map<String, dynamic>.from(changes.first as Map)),
      ];
      final client = DatasetSdkClient(mockDataset);
      final seeded = _SeededOverwatch(items);
      await pumpDrawer(
        tester,
        tab: ContextTab.changes,
        client: client,
        session: _datasetSession('qa-chat-long'),
        extra: [overwatchProvider.overrideWith((ref) => seeded)],
      );
      // The review surface pluralizes: one staged file reads `1 change`.
      expect(find.text('1 change'), findsOneWidget);
      expect(find.byKey(const ValueKey('drawer-changes-body')), findsOneWidget);
      expect(
        find.byKey(const ValueKey('drawer-change-path-chg-qa-1')),
        findsOneWidget,
        reason: 'one feed item is one file row',
      );
      expect(find.textContaining('readme.md'), findsWidgets);
    });

    testWidgets('changes tab error state surfaces the feed error', (
      tester,
    ) async {
      final client = DatasetSdkClient(mockDataset);
      final seeded = _SeededOverwatch(const [], failure: 'feed down');
      await pumpDrawer(
        tester,
        tab: ContextTab.changes,
        client: client,
        session: _datasetSession('qa-chat-long'),
        extra: [overwatchProvider.overrideWith((ref) => seeded)],
      );
      expect(
        find.byKey(const ValueKey('drawer-changes-error')),
        findsOneWidget,
      );
      expect(
        find.textContaining('changes unavailable: feed down'),
        findsOneWidget,
      );
    });
  });

  // -------------------------------------------------------------------------
  // Tools hub + tool panel routes
  // -------------------------------------------------------------------------
  group('tools hub and tool panel navigation', () {
    testWidgets('tools hub highlights the tools rail entry, hides the session '
        'column, and esc returns to the remembered origin', (tester) async {
      final router = await pumpReal(tester, '/plans');
      await runReal(tester, () async {
        await tester.tap(find.byKey(const ValueKey('rail-tools')));
        await tester.pump();
      });
      expect(router.state.uri.path, '/tools');
      expect(railEntrySelected(tester, 'tools'), isTrue);
      expect(railEntrySelected(tester, 'chat'), isFalse);
      expect(
        find.byKey(const ValueKey('session-column')),
        findsNothing,
        reason: 'the tools hub is not a chat pane',
      );
      expect(
        find.byKey(const ValueKey('session-column-collapse')),
        findsNothing,
      );
      expect(find.text('tools'), findsWidgets);
      expect(find.byKey(const ValueKey('tools-hub-title')), findsOneWidget);

      await runReal(tester, () async {
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pump();
      });
      expect(router.state.uri.path, '/plans');
    });

    testWidgets('tool shortcut from another section returns to that origin on '
        'esc', (tester) async {
      final router = await pumpReal(tester, '/plans');
      await runReal(tester, () async {
        await tester.tap(findByTooltip('find'));
        await tester.pump();
      });
      expect(router.state.uri.path, '/tools/search');
      await runReal(tester, () async {
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pump();
      });
      expect(
        router.state.uri.path,
        '/plans',
        reason: 'the shared back control must return to the origin section',
      );
    });

    testWidgets('direct /tools esc falls back to chat home', (tester) async {
      final router = await pumpReal(tester, '/tools');
      expect(router.state.uri.path, '/tools');
      await runReal(tester, () async {
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pump();
      });
      expect(router.state.uri.path, '/');
    });

    testWidgets('hub lists the 10 tools across the category nav, filters, '
        'switches panel and the back control leaves the hub', (tester) async {
      final router = await pumpReal(tester, '/');

      // Enter hub from chat via the rail; origin remembered as '/'.
      await runReal(tester, () async {
        await tester.tap(find.byKey(const ValueKey('rail-tools')));
        await tester.pump();
      });
      expect(router.state.uri.path, '/tools');

      for (final category in kToolCategoryOrder) {
        expect(
          find.byKey(ValueKey('tools-category-$category')),
          findsOneWidget,
          reason: 'the category nav must render "$category"',
        );
      }
      for (final entry in kToolEntries) {
        expect(find.byKey(ValueKey('tool-row-${entry.id}')), findsOneWidget);
      }

      // Select search: pane title/description follow.
      await runReal(tester, () async {
        await tester.tap(find.byKey(const ValueKey('tool-row-search')));
        await tester.pump();
      });
      expect(
        tester.widget<Text>(find.byKey(const ValueKey('tools-hub-title'))).data,
        'search',
      );
      expect(find.byKey(const ValueKey('tools-hub-card')), findsOneWidget);

      // Filter narrows the row list.
      await runReal(tester, () async {
        await tester.enterText(
          find.byKey(const ValueKey('surface-filter-search')),
          'calendar',
        );
        await tester.pump();
      });
      expect(find.byKey(const ValueKey('tool-row-calendar')), findsOneWidget);
      expect(find.byKey(const ValueKey('tool-row-search')), findsNothing);
      // The category nav stays put (categories are not rows); the ROWS are
      // what narrows.
      expect(find.byKey(const ValueKey('tools-category-nav')), findsOneWidget);

      // Back control returns to the origin route.
      await runReal(tester, () async {
        await tester.tap(find.byKey(const ValueKey('tools-hub-back')));
        await tester.pump();
      });
      expect(router.state.uri.path, '/');
    });

    testWidgets('every tool directory route is registered and every /tools/ '
        'panel opens with the shared back control', (tester) async {
      final router = buildRouter(initialLocation: '/');
      addTearDown(router.dispose);
      final paths = router.configuration.routes
          .whereType<GoRoute>()
          .map((r) => r.path)
          .toSet();
      expect(paths, contains('/tools'));
      expect(paths, contains('/settings'));
      for (final entry in kToolEntries) {
        expect(
          paths,
          contains(toolRoutePaths[entry.id]),
          reason: '${entry.id} route missing from router',
        );
      }

      // Deep-link one /tools route and back out with esc.
      final real = await pumpReal(tester, '/tools/search');
      expect(real.state.uri.path, '/tools/search');
      expect(find.byType(ToolPanelShell), findsOneWidget);
      expect(findByTooltip('back (esc)'), findsOneWidget);
      await runReal(tester, () async {
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pump();
      });
      expect(real.state.uri.path, '/');
    });
  });

  // -------------------------------------------------------------------------
  // Keyboard, command palette, help
  // -------------------------------------------------------------------------
  group('keyboard shortcuts, palette and help', () {
    testWidgets('ctrl+1..7 switch sections in GuiSection order and ctrl+\\ '
        'toggles the context drawer', (tester) async {
      final router = await pumpReal(tester, '/');
      const keys = [
        LogicalKeyboardKey.digit1,
        LogicalKeyboardKey.digit2,
        LogicalKeyboardKey.digit3,
        LogicalKeyboardKey.digit4,
        LogicalKeyboardKey.digit5,
        LogicalKeyboardKey.digit6,
        LogicalKeyboardKey.digit7,
      ];
      for (var i = 0; i < GuiSection.values.length; i++) {
        await runReal(tester, () async {
          await pressCtrl(tester, keys[i]);
        });
        expect(
          router.state.uri.path,
          kSectionRoutes[GuiSection.values[i]],
          reason: 'ctrl+${i + 1} must land on ${GuiSection.values[i].name}',
        );
      }
      await runReal(tester, () async {
        await pressCtrl(tester, LogicalKeyboardKey.digit1);
      });
      expect(router.state.uri.path, '/');
      final drawerBefore = find.byKey(kContextDrawerKey).evaluate().isNotEmpty;
      await runReal(tester, () async {
        await pressCtrl(tester, LogicalKeyboardKey.backslash);
      });
      expect(
        find.byKey(kContextDrawerKey).evaluate().isNotEmpty,
        !drawerBefore,
      );
      await runReal(tester, () async {
        await pressCtrl(tester, LogicalKeyboardKey.backslash);
      });
      expect(find.byKey(kContextDrawerKey).evaluate().isNotEmpty, drawerBefore);
    });

    testWidgets('bare section keys s l t e o q a work; c opens collections', (
      tester,
    ) async {
      final router = await pumpReal(tester, '/');
      final cases = <LogicalKeyboardKey, String>{
        LogicalKeyboardKey.keyS: '/',
        LogicalKeyboardKey.keyL: '/plans',
        LogicalKeyboardKey.keyT: '/tasks',
        LogicalKeyboardKey.keyE: '/agents',
        LogicalKeyboardKey.keyO: '/overwatch',
        LogicalKeyboardKey.keyQ: '/queue',
        LogicalKeyboardKey.keyA: '/automations',
      };
      for (final entry in cases.entries) {
        await runReal(tester, () async {
          await pressKey(tester, entry.key);
        });
        expect(router.state.uri.path, entry.value);
      }
      // c (palette-only collections lane) lands back on the sessions home.
      await runReal(tester, () async {
        await pressKey(tester, LogicalKeyboardKey.keyC);
      });
      expect(router.state.uri.path, '/');
    });

    testWidgets('a refused exit guard stops Ctrl+K / Ctrl+F side effects on '
        'another section', (tester) async {
      final (router, container) = await pumpOffline(
        tester,
        initialLocation: '/plans',
        bodyBuilder: (_) => const SizedBox.shrink(),
      );
      final session = Session(
        id: 's-guard',
        title: 'guard probe',
        createdAt: DateTime.utc(2026, 12, 1),
      );
      container.read(activeSessionProvider.notifier).state = session;
      container.read(toolExitGuardProvider).register(() async => false);

      await pressCtrl(tester, LogicalKeyboardKey.keyK);
      expect(router.state.uri.path, '/plans');
      expect(container.read(focusInputRequestProvider), isFalse);

      await pressCtrl(tester, LogicalKeyboardKey.keyF);
      expect(router.state.uri.path, '/plans');
      expect(container.read(findBarVisibleProvider(session.id)), isFalse);
    });

    testWidgets('ctrl+k on the chat route arms the composer focus request', (
      tester,
    ) async {
      final (router, container) = await pumpOffline(tester);
      await pressCtrl(tester, LogicalKeyboardKey.keyK);
      expect(router.state.uri.path, '/');
      expect(container.read(focusInputRequestProvider), isTrue);
    });

    testWidgets('command palette: ctrl+x opens, filters, enter activates the '
        'selected section row and esc closes', (tester) async {
      final router = await pumpReal(tester, '/');
      await runReal(tester, () async {
        await pressCtrl(tester, LogicalKeyboardKey.keyX);
      });
      expect(find.text('command palette'), findsOneWidget);
      expect(find.text('sessions'), findsWidgets);
      expect(find.text('find…'), findsOneWidget);

      await runReal(tester, () async {
        await tester.enterText(find.byType(TextField).last, 'plans');
        await tester.pump();
      });
      await runReal(tester, () async {
        await tester.sendKeyEvent(LogicalKeyboardKey.enter);
        await tester.pump();
      });
      expect(router.state.uri.path, '/plans');
      expect(find.text('command palette'), findsNothing);

      // Esc closes without activating.
      await runReal(tester, () async {
        await pressCtrl(tester, LogicalKeyboardKey.keyX);
      });
      await runReal(tester, () async {
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pump();
      });
      expect(find.text('command palette'), findsNothing);
      expect(router.state.uri.path, '/plans');
    });

    testWidgets('? opens the shortcut reference listing the real bindings', (
      tester,
    ) async {
      await pumpOffline(tester, bodyBuilder: (_) => const SizedBox.shrink());
      // Shift+slash on a US layout reports logicalKey slash with a '?'
      // character. The simulator needs the character passed explicitly.
      await tester.sendKeyDownEvent(
        LogicalKeyboardKey.shiftLeft,
        platform: 'linux',
      );
      await tester.sendKeyDownEvent(
        LogicalKeyboardKey.slash,
        platform: 'linux',
        character: '?',
      );
      await tester.sendKeyUpEvent(LogicalKeyboardKey.slash, platform: 'linux');
      await tester.sendKeyUpEvent(
        LogicalKeyboardKey.shiftLeft,
        platform: 'linux',
      );
      await settleFrames(tester);
      expect(find.text('keyboard shortcuts'), findsOneWidget);
      expect(find.text('ctrl+1..7'), findsOneWidget);
      expect(find.text('ctrl+\\'), findsOneWidget);
      expect(find.text('ctrl+s'), findsOneWidget);
      // 2026-12-31 owner directive: sessions = 's' again (chat section) and
      // 'c' is the palette-only collections lane row.
      expect(find.text('s l t e o q'), findsOneWidget);
      expect(find.text('c'), findsWidgets);
      expect(find.text('?'), findsWidgets);
      expect(find.textContaining('cmd+x'), findsNothing);
      await tester.tap(find.text('close'));
      await settleFrames(tester);
      expect(find.text('keyboard shortcuts'), findsNothing);
    });

    testWidgets('typing ? in a focused text field does not open help', (
      tester,
    ) async {
      await pumpOffline(
        tester,
        bodyBuilder: (_) => const Center(
          child: Material(child: SizedBox(width: 300, child: TextField())),
        ),
      );
      await tester.tap(find.byType(TextField));
      await tester.pump();
      await tester.enterText(find.byType(TextField), 'why?');
      await tester.pump();
      expect(find.text('keyboard shortcuts'), findsNothing);
    });
  });

  // -------------------------------------------------------------------------
  // Route table, deep links, restore
  // -------------------------------------------------------------------------
  group('route registration / deep links / restore', () {
    test('router registers every section, redirect, tool, settings and '
        'auxiliary route', () {
      final r = buildRouter(initialLocation: '/');
      addTearDown(r.dispose);
      final paths = r.configuration.routes
          .whereType<GoRoute>()
          .map((route) => route.path)
          .toSet();
      for (final path in kSectionRoutes.values) {
        expect(paths, contains(path));
      }
      expect(
        paths,
        containsAll([
          '/sessions',
          '/settings',
          '/tools',
          '/activity',
          '/intake',
          '/kanban',
          '/automations/detail',
          '/tools/search',
          '/tools/branches',
          '/tools/skills',
          '/tools/memory',
          '/tools/memory-review',
          '/tools/users',
          '/tools/reflection',
          '/tools/changes',
          '/tools/prompts',
          '/tools/calendar',
          '/tools/metrics',
          '/tools/voice',
        ]),
      );
      // Retired terminal route stays gone.
      expect(paths, isNot(contains('/tools/terminal')));
    });

    test('buildRouter honours explicit initialLocation, gRestoredRoute, and '
        'falls back to / for garbage', () {
      final oldSeam = gRestoredRoute;
      addTearDown(() => gRestoredRoute = oldSeam);
      gRestoredRoute = '/plans';
      final restored = buildRouter();
      addTearDown(restored.dispose);
      expect(restored.routeInformationProvider.value.uri.path, '/plans');

      final explicit = buildRouter(initialLocation: '/tasks');
      addTearDown(explicit.dispose);
      expect(explicit.routeInformationProvider.value.uri.path, '/tasks');

      gRestoredRoute = 'not-a-path';
      final fallback = buildRouter();
      addTearDown(fallback.dispose);
      expect(fallback.routeInformationProvider.value.uri.path, '/');
    });

    testWidgets('deep-linked /sessions renders the chat shell with the '
        'session column forced open', (tester) async {
      final router = await pumpReal(tester, '/sessions');
      expect(router.state.uri.path, '/sessions');
      expect(railEntrySelected(tester, 'chat'), isTrue);
      expect(find.byKey(const ValueKey('session-column')), findsOneWidget);
    });

    testWidgets('unknown route renders the 404 page and go home returns to '
        'the shell', (tester) async {
      final router = await pumpReal(tester, '/no/such/route');
      expect(find.text('404'), findsOneWidget);
      expect(find.text('route not found'), findsOneWidget);
      await runReal(tester, () async {
        await tester.tap(find.text('go home'));
        await tester.pump();
      });
      expect(router.state.uri.path, '/');
      expect(find.byType(GuiShell), findsOneWidget);
    });
  });

  // -------------------------------------------------------------------------
  // Settings modal
  // -------------------------------------------------------------------------
  group('settings modal route', () {
    final settingsSurface = find.byKey(
      const ValueKey('settings-modal-surface'),
    );
    final scrim = find.byWidgetPredicate(
      (w) => w is ModalBarrier && w.semanticsLabel == 'settings open',
    );

    Future<void> openSettings(WidgetTester tester) async {
      await runReal(tester, () async {
        await tester.tap(find.byKey(const ValueKey('rail-settings')));
        await tester.pump();
      });
    }

    Future<void> makeDirty(WidgetTester tester) async {
      await runReal(tester, () async {
        await tester.tap(
          find.byKey(const ValueKey('settings-section-appearance')),
        );
        await tester.pump();
      });
      final row = find.byKey(const ValueKey('settings-row-rendering.markdown'));
      expect(row, findsOneWidget);
      await tester.ensureVisible(row);
      await settleFrames(tester);
      await runReal(tester, () async {
        await tester.tap(
          find.descendant(of: row, matching: find.byType(Switch)),
        );
        await tester.pump();
      });
      for (
        var i = 0;
        i < 20 && find.text('1 unsaved change').evaluate().isEmpty;
        i++
      ) {
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 50)),
        );
        await tester.pump();
      }
      await settleFrames(tester);
      expect(find.text('1 unsaved change'), findsOneWidget);
    }

    testWidgets('deep-linked /settings: backdrop shell is IgnorePointer + '
        'ExcludeSemantics + ExcludeFocus; scrim is present', (tester) async {
      await pumpReal(tester, '/settings');
      expect(settingsSurface, findsOneWidget);
      expect(scrim, findsOneWidget);
      final shell = find.byType(GuiShell);
      expect(shell, findsOneWidget);

      for (final finder in [
        find.ancestor(of: shell, matching: find.byType(IgnorePointer)),
        find.ancestor(of: shell, matching: find.byType(ExcludeSemantics)),
        find.ancestor(of: shell, matching: find.byType(ExcludeFocus)),
      ]) {
        expect(
          finder,
          findsWidgets,
          reason:
              'fallback backdrop shell must be inert for pointers, a11y '
              'and keyboard focus',
        );
      }
      // The backdrop's rail is not in the semantics tree.
      final semantics = tester.ensureSemantics();
      expect(find.bySemanticsLabel('sessions'), findsNothing);
      semantics.dispose();
    });

    testWidgets('deep-linked /settings: esc exits even when focus sits on a '
        'non-panel element (root Focus backstop)', (tester) async {
      final router = await pumpReal(tester, '/settings');
      expect(settingsSurface, findsOneWidget);

      // Move primary focus out of the settings panel onto the modal's root
      // Focus node (the non-panel element the backstop wraps).
      final rootNode = Focus.of(tester.element(scrim));
      rootNode.requestFocus();
      await tester.pump();
      expect(rootNode.hasPrimaryFocus, isTrue);
      final focusedContext = FocusManager.instance.primaryFocus?.context;
      expect(
        focusedContext?.findAncestorWidgetOfExactType<SettingsPage>(),
        isNull,
        reason: 'precondition: focus is NOT inside the settings panel',
      );

      await runReal(tester, () async {
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pump();
      });
      expect(settingsSurface, findsNothing);
      expect(router.state.uri.path, '/');
    });

    testWidgets('deep-linked /settings: backdrop shell cannot take focus and '
        'bare shortcuts do not navigate the app behind the modal', (
      tester,
    ) async {
      final router = await pumpReal(tester, '/settings');
      final brand = find.descendant(
        of: find.byType(GuiShell),
        matching: find.text('meept'),
      );
      final backdropNode = Focus.of(tester.element(brand.first));
      backdropNode.requestFocus();
      await tester.pump();
      expect(
        backdropNode.hasPrimaryFocus,
        isFalse,
        reason: 'ExcludeFocus keeps the backdrop shell out of the focus tree',
      );

      await runReal(tester, () async {
        await tester.sendKeyEvent(LogicalKeyboardKey.keyL);
        await tester.pump();
      });
      expect(
        router.state.uri.path,
        '/settings',
        reason: 'a bare rail letter on the backdrop must not leave settings',
      );
      expect(settingsSurface, findsOneWidget);

      // Backdrop attempt still leaves settings on esc.
      await runReal(tester, () async {
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pump();
      });
      expect(router.state.uri.path, '/');
    });

    testWidgets('pushed settings: esc returns to the previous route', (
      tester,
    ) async {
      final router = await pumpReal(tester, '/plans');
      await openSettings(tester);
      expect(router.state.uri.path, '/settings');
      expect(settingsSurface, findsOneWidget);
      await runReal(tester, () async {
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pump();
      });
      expect(settingsSurface, findsNothing);
      expect(router.state.uri.path, '/plans');
    });

    testWidgets('pushed settings: back arrow returns to the previous route', (
      tester,
    ) async {
      final router = await pumpReal(tester, '/plans');
      await openSettings(tester);
      await runReal(tester, () async {
        await tester.tap(findByTooltip('back (esc)'));
        await tester.pump();
      });
      expect(settingsSurface, findsNothing);
      expect(router.state.uri.path, '/plans');
    });

    testWidgets('deep-linked settings: back arrow exits to chat home', (
      tester,
    ) async {
      final router = await pumpReal(tester, '/settings');
      await runReal(tester, () async {
        await tester.tap(findByTooltip('back (esc)'));
        await tester.pump();
      });
      expect(settingsSurface, findsNothing);
      expect(router.state.uri.path, '/');
    });

    testWidgets('unsaved edits guard holds through esc on a pushed route', (
      tester,
    ) async {
      final router = await pumpReal(tester, '/plans');
      await openSettings(tester);
      await makeDirty(tester);

      await runReal(tester, () async {
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pump();
      });
      expect(find.text('discard unsaved edits?'), findsOneWidget);
      expect(router.state.uri.path, '/settings');
      // Cancel keeps the modal and the edits.
      await runReal(tester, () async {
        await tester.tap(find.text('cancel'));
        await tester.pump();
      });
      expect(settingsSurface, findsOneWidget);
      expect(find.text('discard unsaved edits?'), findsNothing);

      // Esc again then confirm the discard exits to the origin route.
      await runReal(tester, () async {
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pump();
      });
      expect(find.text('discard unsaved edits?'), findsOneWidget);
      await runReal(tester, () async {
        await tester.tap(find.text('discard and exit'));
        await tester.pump();
      });
      expect(settingsSurface, findsNothing);
      expect(router.state.uri.path, '/plans');
    });

    testWidgets('unsaved edits guard holds through esc on a deep link and '
        'through the back arrow', (tester) async {
      final router = await pumpReal(tester, '/settings');
      await makeDirty(tester);

      await runReal(tester, () async {
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pump();
      });
      expect(find.text('discard unsaved edits?'), findsOneWidget);
      expect(router.state.uri.path, '/settings');

      await runReal(tester, () async {
        await tester.tap(find.text('cancel'));
        await tester.pump();
      });
      expect(settingsSurface, findsOneWidget);

      // Back arrow asks the same guard.
      await runReal(tester, () async {
        await tester.tap(findByTooltip('back (esc)'));
        await tester.pump();
      });
      expect(find.text('discard unsaved edits?'), findsOneWidget);
      await runReal(tester, () async {
        await tester.tap(find.text('discard and exit'));
        await tester.pump();
      });
      expect(settingsSurface, findsNothing);
      expect(router.state.uri.path, '/');
    });

    testWidgets('esc during an in-flight route exit request shares the one '
        'ask instead of stacking a second guard call', (tester) async {
      final router = await pumpReal(tester, '/settings');
      final container = ProviderScope.containerOf(
        tester.element(find.byType(SettingsPage)),
        listen: false,
      );
      container
          .read(toolExitGuardProvider)
          .release(container.read(toolExitGuardProvider).guard!);
      var asked = 0;
      final gate = Completer<bool>();
      container.read(toolExitGuardProvider).register(() {
        asked++;
        return gate.future;
      });

      // System back starts the exit request (the guard is now in flight).
      final pop = router.routerDelegate.popRoute();
      await tester.pump();
      expect(asked, 1);

      // Esc while it is pending must share the request, not ask again.
      await runReal(tester, () async {
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pump();
      });
      expect(asked, 1, reason: 'one in-flight request, one guard ask');

      gate.complete(false);
      await settleFrames(tester);
      expect(await pop, isTrue);
      expect(router.state.uri.path, '/settings');
      expect(settingsSurface, findsOneWidget);
    });
  });

  // -------------------------------------------------------------------------
  // Background single mount + copy/token law regressions
  // -------------------------------------------------------------------------
  group('background single-mount, lowercase copy, token law', () {
    testWidgets('no-session chat landing mounts exactly one BackgroundImage', (
      tester,
    ) async {
      await pumpOffline(tester, bodyBuilder: (_) => null);
      // bodyBuilder null => GuiShell body null => SectionContent(chat) with
      // no active session renders the placeholder.
      expect(find.text('no session'), findsOneWidget);
      expect(find.byType(BackgroundImage), findsOneWidget);
    });

    testWidgets('destructive confirmation dialog uses lowercase old/new '
        'labels and a hyphenated title', (tester) async {
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: Builder(
              builder: (context) => TextButton(
                onPressed: () => showDialog<void>(
                  context: context,
                  builder: (_) => const DestructiveConfirmationDialog(
                    response: {
                      'action': 'mark_superseded',
                      'summary': 'supersede the old claim',
                      'reversible': true,
                      'details': {
                        'old_preview': 'old value',
                        'new_preview': 'new value',
                      },
                    },
                  ),
                ),
                child: const Text('open'),
              ),
            ),
          ),
        ),
      );
      await tester.tap(find.text('open'));
      await settleFrames(tester);
      expect(find.text('mark_superseded - confirm action'), findsOneWidget);
      expect(find.text('old:'), findsOneWidget);
      expect(find.text('new:'), findsOneWidget);
      expect(find.text('OLD:'), findsNothing);
      expect(find.text('NEW:'), findsNothing);
      expect(find.textContaining('—'), findsNothing);
    });
  });

  // -------------------------------------------------------------------------
  // UX-10 help dialog rows vs live bindings
  // -------------------------------------------------------------------------
  test('help rows advertise only live bindings (UX-10)', () {
    final allKeys = <String>{
      ...kSectionKeys.values,
      ...CommandPalette.keyIndex.keys,
    };
    // '?' is the shell's help trigger, not a palette/section binding.
    const special = {'?'};
    final advertisedSingleKeys = <String>{};

    for (final row in kHelpRows) {
      final tokens = row.keys.split(RegExp(r'\s*/\s*|\s+'));
      for (final token in tokens) {
        if (token.isEmpty) continue;
        if (token.length == 1) {
          expect(
            allKeys.contains(token) || special.contains(token),
            isTrue,
            reason:
                'help row "${row.description}" advertises dead key "$token"',
          );
          if (!special.contains(token)) advertisedSingleKeys.add(token);
        }
      }
    }

    // The section row lists exactly the rail section keys minus the
    // GUI-only automations 'a' (which has its own row): s l t e o q.
    final sectionRow = kHelpRows.firstWhere(
      (row) => row.description == 'switch section' && row.keys.contains('l'),
    );
    final sectionKeys = sectionRow.keys.split(' ').toSet();
    final expectedSectionKeys = kSectionKeys.values.toSet()..remove('a');
    expect(sectionKeys, equals(expectedSectionKeys));
    expect(sectionKeys, contains('s'));
    // 2026-12-31 owner directive: sessions = s (chat section + palette row),
    // collections = c (palette-only row), each letter bound exactly once.
    expect(advertisedSingleKeys, contains('s'));
    expect(advertisedSingleKeys, contains('c'));
    expect(kSectionKeys[GuiSection.chat], 's');
    expect(CommandPalette.keyIndex['s']!.label, 'sessions');
    expect(CommandPalette.keyIndex['c']!.label, 'collections');
  });

  // -------------------------------------------------------------------------
  // UX-8 GUI/TUI parity manifest vs CommandPalette.defaultItems
  // -------------------------------------------------------------------------
  test('gui_inventory.json palette rows match CommandPalette (UX-8)', () {
    final inv = _guiInventory();
    final rows = (inv['palette_commands'] as List).cast<Map<String, dynamic>>();
    final deviations = (inv['deviations'] as Map).cast<String, dynamic>();
    final guiByLabel = {
      for (final item in CommandPalette.defaultItems)
        _normalisePaletteLabel(item.label): item,
    };
    final manifestLabels = {
      for (final row in rows) _normalisePaletteLabel(row['label'] as String),
    };

    for (final row in rows.where((r) => r['gui'] == true)) {
      final label = row['label'] as String;
      final item = guiByLabel[_normalisePaletteLabel(label)];
      final dev = deviations['palette:$label'] as String?;
      if (item == null) {
        // queue: the GUI palette deliberately omits the row (rail/single-key
        // only) and the deviation records that.
        expect(
          dev,
          isNotNull,
          reason:
              'gui:true manifest row "$label" has no GUI palette item and '
              'no deviations entry',
        );
        continue;
      }
      if (row['key'] != item.keybinding) {
        expect(
          dev,
          isNotNull,
          reason:
              'palette "$label" key ${row['key']} != GUI '
              '"${item.keybinding}"; document it in deviations',
        );
        expect(
          dev,
          contains("keybinding '${item.keybinding}'"),
          reason: 'deviation must record the GUI keybinding delta for "$label"',
        );
      }
      if (row['description'] != item.description) {
        expect(
          dev,
          isNotNull,
          reason:
              'palette "$label" description drifted from the GUI; update the '
              'row or document the delta in deviations',
        );
        expect(dev, contains(item.description));
      }
      if (label != item.label) {
        expect(
          dev,
          isNotNull,
          reason:
              'palette label "$label" differs from GUI "${item.label}"; '
              'document the glyph delta in deviations',
        );
        expect(dev, contains(item.label));
      }
    }

    // Every GUI-only palette label must carry a deviations entry.
    for (final item in CommandPalette.defaultItems) {
      if (manifestLabels.contains(_normalisePaletteLabel(item.label))) {
        continue;
      }
      final dev = deviations['palette:${item.label}'] as String?;
      expect(
        dev,
        isNotNull,
        reason:
            'GUI-only palette label "${item.label}" needs a '
            '"palette:${item.label}" deviations entry',
      );
      expect(dev!.trim(), isNotEmpty);
    }
  });
}

/// Load the checked-in TUI/GUI parity manifest, walking up from the package
/// CWD (same idiom as test/e2e/overwatch_no_hex_test.dart).
Map<String, dynamic> _guiInventory() {
  var dir = Directory.current;
  for (var i = 0; i < 8; i++) {
    final manifest = File(
      '${dir.path}${Platform.pathSeparator}internal'
      '${Platform.pathSeparator}tui${Platform.pathSeparator}testdata'
      '${Platform.pathSeparator}gui_inventory.json',
    );
    if (manifest.existsSync()) {
      return jsonDecode(manifest.readAsStringSync()) as Map<String, dynamic>;
    }
    dir = dir.parent;
  }
  throw StateError(
    'gui_inventory.json not found from ${Directory.current.path}',
  );
}

/// Normalise the ellipsis glyph so the GUI's `find…` (U+2026) compares to the
/// manifest/TUI ASCII `find...` (documented as a glyph delta in deviations).
String _normalisePaletteLabel(String label) => label.replaceAll('…', '...');

void _noopTab(ContextTab _) {}
void _noopClose() {}

/// Drawer host that owns tab selection for the tab-switch test.
class _DrawerTabHost extends StatefulWidget {
  const _DrawerTabHost();

  @override
  State<_DrawerTabHost> createState() => _DrawerTabHostState();
}

class _DrawerTabHostState extends State<_DrawerTabHost> {
  ContextTab _tab = ContextTab.session;

  @override
  Widget build(BuildContext context) => MaterialApp(
    home: Scaffold(
      body: SizedBox(
        width: 340,
        child: ContextDrawer(
          tab: _tab,
          onTab: (tab) => setState(() => _tab = tab),
          onClose: () {},
        ),
      ),
    ),
  );
}
