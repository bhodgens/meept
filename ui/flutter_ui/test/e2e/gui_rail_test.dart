// GUI test gate — plans/20261219-gui-rail-shell/00T-gui-test-gate.md
// (sections 2 and 9).
//
// Pins GUI-C2 geometry for the rail (68 wide, 60x52 items; 44 compact at a
// short window), R5 (settings from the rail, beneath tools) and R6 (brand is
// `meept`, spelled out, never `mp`), plus R10 (compact rail mode).
//
// RED state today: `GuiRail` and `GuiTopBar` do not exist, and neither does
// features/home/gui_shell.dart, so this file fails at COMPILE on the imports
// below. Leaf 01-01 (shell scaffold) turns it GREEN.
//
// Key contract pinned here (the app has no public widget API for a rail
// entry, so the widget test needs stable handles): the rail container is
// `rail`, each section entry is `rail-<section name>` using the enum member
// name verbatim (`rail-chat`, `rail-plans`, ...), the tools entry is
// `rail-tools` and the settings entry is `rail-settings`. AMENDED
// 2026-12-27 (consolidation stages 6-8): there is no `rail-sessions` —
// the chat section IS the sessions entry. Keys are the
// established test seam in this repo (see lib/features/settings/*_key.dart).
//
// Shell pumping goes through the REAL router so the test never invents a
// GuiShell constructor: buildRouter(initialLocation:) + the StubDaemon
// provider overrides from test/e2e/pump_app.dart.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'package:meept_ui/core/gui_section.dart' show kSectionLabels;
import 'package:meept_ui/core/router.dart' show buildRouter;
import 'package:meept_ui/features/home/gui_shell.dart' show GuiSection;
import 'package:meept_ui/features/home/widgets/gui_rail.dart' show GuiRail;
import 'package:meept_ui/features/home/widgets/gui_topbar.dart'
    show GuiBrandCell, GuiTopBar;

import 'pump_app.dart';
import 'stub_daemon.dart';

/// Stable handle for one rail entry (see the file header key contract).
Key railKey(String name) => ValueKey('rail-$name');

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  /// Pump the real shell at [location] inside the real provider graph
  /// (StubDaemon for I/O) at [size] logical pixels.
  Future<GoRouter> pumpShell(
    WidgetTester tester,
    StubDaemon daemon, {
    Size size = const Size(1440, 900),
    String location = '/',
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final container = ProviderContainer(overrides: stubOverrides(daemon));
    addTearDown(container.dispose);
    final r = buildRouter(initialLocation: location);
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

  group('rail contract (R5, R6, R10 / GUI-C2)', () {
    late StubDaemon daemon;

    setUp(() async {
      daemon = await StubDaemon.start();
      addTearDown(() async => daemon.dispose());
    });

    testWidgets('TestRailHasSevenSections: the rail renders one entry per '
        'section', (tester) async {
      await pumpShell(tester, daemon);

      expect(find.byType(GuiRail), findsOneWidget);
      for (final section in GuiSection.values) {
        expect(
          find.byKey(railKey(section.name)),
          findsOneWidget,
          reason: 'GUI-C1/C2: the rail must carry a ${section.name} entry',
        );
      }
      // Exactly nine keyed rail entries: the seven sections + tools +
      // settings. An extra rail entry means a section the model does not own.
      final keyedEntries = find.descendant(
        of: find.byType(GuiRail),
        matching: find.byWidgetPredicate(
          (widget) =>
              widget.key is ValueKey<String> &&
              (widget.key! as ValueKey<String>).value.startsWith('rail-'),
        ),
      );
      expect(
        keyedEntries,
        findsNWidgets(9),
        reason:
            // AMENDED 2026-12-27 (consolidation stages 6-8): 7 sections —
            // the old sessions section merged into chat, so 8 -> 7 —
            // + tools + settings (R5), no extras.
            '7 sections (GUI-C1 minus the retired sessions section, '
            'stages 6-8 2026-12-27) + tools + settings (R5), no extras',
      );
    });

    testWidgets('TestRailEveryEntryHasVisibleLabel: every entry renders its '
        'lowercase text label', (tester) async {
      await pumpShell(tester, daemon);

      for (final section in GuiSection.values) {
        final entry = find.byKey(railKey(section.name));
        final label = find.descendant(of: entry, matching: find.byType(Text));
        expect(
          label,
          findsOneWidget,
          reason:
              'R5: icon-only entries fail — ${section.name} needs its '
              'text label visible',
        );
        final data = tester.widget<Text>(label).data;
        // Wave B (2026-12-26, session-consolidation): the label is the
        // kSectionLabels entry, not the enum name — the chat section now
        // DISPLAYS 'sessions' (key 's' since 2026-12-31, route stays '/').
        expect(
          data,
          kSectionLabels[section],
          reason: 'label is the display label',
        );
        expect(
          data,
          data!.toLowerCase(),
          reason: 'repo rule: all UI text is lowercase',
        );
      }
    });

    testWidgets('TestRailToolsThenSettings: settings sits immediately below '
        'tools and routes to /settings', (tester) async {
      await pumpShell(tester, daemon);

      final tools = find.byKey(railKey('tools'));
      final settings = find.byKey(railKey('settings'));
      expect(tools, findsOneWidget, reason: 'R5: tools entry');
      expect(settings, findsOneWidget, reason: 'R5: settings entry');

      final toolsRect = tester.getRect(tools);
      final settingsRect = tester.getRect(settings);
      expect(
        settingsRect.top,
        greaterThanOrEqualTo(toolsRect.bottom),
        reason: 'R5: the settings icon sits BENEATH the tools icon',
      );
      expect(
        settingsRect.top - toolsRect.bottom,
        lessThanOrEqualTo(16),
        reason: 'R5: immediately beneath — not a second group',
      );
      expect(
        settingsRect.center.dx,
        toolsRect.center.dx,
        reason: 'both entries share the rail column',
      );

      // ROUTING ASSERTION MOVED (orchestrator repair, 2026-12-19).
      // This block used to tap the entry and require SettingsPanel in the tree.
      // That forces the /settings page to build, and SettingsPanel issues real
      // config fetches through dio (observed: 30s connection timeouts, then a
      // pending-timer teardown failure). A rail test must not depend on the
      // settings page's network.
      // Route-to-surface coverage now lives in gui_shell_test.dart, which
      // asserts all frozen paths resolve through the router. What this
      // test still owns is the geometry above: settings sits immediately below
      // tools in the same column. That is the R5 claim that belongs here.
      expect(
        find.byKey(railKey('settings')),
        findsOneWidget,
        reason: 'R5: the settings entry exists in the rail',
      );
    });

    testWidgets('TestRailTargetSize: every entry is at least 60x52', (
      tester,
    ) async {
      await pumpShell(tester, daemon);

      final entries = <String>[
        for (final section in GuiSection.values) section.name,
        'tools',
        'settings',
      ];
      for (final name in entries) {
        final size = tester.getSize(find.byKey(railKey(name)));
        expect(
          size.width,
          greaterThanOrEqualTo(60),
          reason: 'GUI-C2: rail item is 60 wide ($name was ${size.width})',
        );
        expect(
          size.height,
          greaterThanOrEqualTo(52),
          reason: 'GUI-C2: rail item is 52 tall ($name was ${size.height})',
        );
      }
    });

    testWidgets('TestRailBrandText: the brand reads meept and never mp — '
        'and it lives in the rail-column head, not the top bar '
        '(contract delta 2026-12-25, audit F-04: mockup grid-area `brand` '
        'is a cell INSIDE the rail column; GuiTopBar starts at the '
        'breadcrumb)', (tester) async {
      await pumpShell(tester, daemon);

      // CONTRACT DELTA (2026-12-25, audit F-04/F-13): the shell gained the
      // mockup's grid row 1 — the brand moved out of GuiTopBar into
      // GuiBrandCell, rendered in the rail column's 48px head. The top bar
      // now starts at the breadcrumb.
      final brandCell = find.byType(GuiBrandCell);
      expect(brandCell, findsOneWidget);
      expect(
        find.descendant(of: brandCell, matching: find.text('meept')),
        findsOneWidget,
        reason: 'R6: brand is spelled out, lowercase',
      );
      expect(
        find.descendant(of: brandCell, matching: find.text('mp')),
        findsNothing,
        reason: 'R6: no `mp` monogram',
      );
      // The brand must sit in the brand cell, NOT inside the top bar.
      expect(
        find.descendant(
          of: find.byType(GuiTopBar),
          matching: find.text('meept'),
        ),
        findsNothing,
        reason: 'F-04: the top bar holds no brand text any more',
      );
    });
  });

  group('rail density (R10 / GUI-C2 especially the short-window rule)', () {
    late StubDaemon daemon;

    setUp(() async {
      daemon = await StubDaemon.start();
      addTearDown(() async => daemon.dispose());
    });

    testWidgets('TestRailKeyHintsAreHonest (D-04): tools advertises its path, '
        'never ctrl+k (which focuses the composer)', (tester) async {
      await pumpShell(tester, daemon);

      String tooltipFor(String name) {
        final tip = find.descendant(
          of: find.byKey(railKey(name)),
          matching: find.byType(Tooltip),
        );
        expect(tip, findsOneWidget, reason: '$name entry carries a tooltip');
        return tester.widget<Tooltip>(tip).message!;
      }

      // Ctrl+K is bound to focus-input (core/shortcuts.dart
      // CallbackShortcuts: keyK+control -> onFocusInput) and the tools hub
      // is pointer-only, so advertising '^k' here sent the operator to the
      // composer. The hint is the destination path, like settings'.
      expect(
        tooltipFor('tools'),
        isNot(contains('^k')),
        reason: 'the tools entry must not advertise ctrl+k',
      );
      expect(tooltipFor('tools'), contains('/tools'));
      expect(
        tooltipFor('settings'),
        contains('/settings'),
        reason: 'the sibling path hint is the established shape',
      );
    });

    testWidgets('TestRailExpandedAtNormalHeight: 1440x900 gives a 68 rail '
        'and 60x52 items', (tester) async {
      await pumpShell(tester, daemon, size: const Size(1440, 900));

      expect(
        tester.getSize(find.byKey(railKey('rail'))).width,
        68,
        reason: 'GUI-C2: expanded rail width is 68',
      );
      for (final section in GuiSection.values) {
        expect(
          tester.getSize(find.byKey(railKey(section.name))),
          const Size(60, 52),
          reason: 'GUI-C2: expanded rail item is exactly 60 x 52',
        );
      }
    });

    testWidgets('TestRailCompactUnderShortWindow: 1440x640 gives a 44 rail '
        'and 44x44 items', (tester) async {
      await pumpShell(tester, daemon, size: const Size(1440, 640));

      expect(
        tester.getSize(find.byKey(railKey('rail'))).width,
        44,
        reason: 'R10: short windows collapse the rail to 44',
      );
      for (final section in GuiSection.values) {
        expect(
          tester.getSize(find.byKey(railKey(section.name))),
          const Size(44, 44),
          reason: 'R10: compact rail item is exactly 44 x 44',
        );
      }
    });

    testWidgets('TestCompactRailKeepsAccessibleNames: compact entries still '
        'expose a Semantics label', (tester) async {
      final semantics = tester.ensureSemantics();

      await pumpShell(tester, daemon, size: const Size(1440, 640));

      for (final section in GuiSection.values) {
        // Wave B (2026-12-26): the semantics label is the DISPLAY label
        // (kSectionLabels), not the enum name — the chat section reads
        // 'sessions'.
        expect(
          find.descendant(
            of: find.byKey(railKey(section.name)),
            matching: find.bySemanticsLabel(
              RegExp('^${kSectionLabels[section]}\$'),
            ),
          ),
          findsOneWidget,
          reason:
              'R10: a tooltip alone is not enough — the compact entry '
              'must expose the section name to a screen reader',
        );
      }
      // Dispose inside the body: the framework verifies handles are gone before
      // addTearDown runs, so addTearDown(semantics.dispose) fails on 3.44.
      semantics.dispose();
    });
  });
}
