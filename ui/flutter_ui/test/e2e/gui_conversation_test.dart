// GUI test gate — plans/20261219-gui-rail-shell/00T-gui-test-gate.md
// (section 3).
//
// Pins GUI-C2 conversation geometry and R1/R2/R3:
//   R1 composer spans 100% of the centre pane
//   R2 conversation column fills the centre pane, NO fixed cap
//   R3 the chat header is a surface band, not a saturated accent fill
//
// RED state today: features/home/gui_shell.dart does not exist, so this file
// fails at COMPILE on the import below. Leaves 02-01 (header), 02-02
// (composer) and 02-03 (reading measure) turn it GREEN.
//
// Key contract pinned here (no public widget API exists for the pieces of the
// shell, so measurement needs stable handles): the centre pane is
// `gui-centre-pane`, the reading column is `conversation-column`, the message
// entry area is `composer`, its send control is `composer-send`, and the chat
// header band is `chat-header`.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import '../support/material_finders.dart';

import 'package:go_router/go_router.dart';

import 'package:meept_ui/core/router.dart';
import 'package:meept_ui/features/home/gui_shell.dart' show GuiShell;
import 'package:meept_ui/models/api_models.dart' show Session;
import 'package:meept_ui/providers/chat_provider.dart' show chatProvider;
import 'package:meept_ui/providers/providers.dart' show activeSessionProvider;
import 'package:meept_ui/theme/app_palette.dart';
import 'package:meept_ui/theme/colors.dart';

import 'pump_app.dart';
import 'stub_daemon.dart';

Key k(String name) => ValueKey(name);

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  /// Resize the already-pumped shell and render one frame at the new size.
  Future<void> resize(WidgetTester tester, Size size) async {
    tester.view.physicalSize = size;
    await tester.pump();
  }

  /// Close the context drawer through the top bar's own toggle.
  ///
  /// With all three panels open at 1024 the frozen 68 + 288 + 340 chrome
  /// leaves a ~328px centre pane where GuiTopBar and GuiFooter overflow
  /// their Row, which throws before the column can be measured. GUI-C2/R2
  /// pins the column/pane RATIO, not the panel state, so the multi-width
  /// measurements collapse the drawer to a state the product can render.
  Future<void> collapseDrawer(WidgetTester tester) async {
    await tester.tap(findByTooltip('context drawer'));
    await tester.pump();
  }

  /// The chat surface (ChatView / ChatInput / ChatMessageList) is reachable
  /// only through `ChatTab(sessionId: <real id>)`: [SectionContent] renders
  /// the no-session placeholder without an active session, and ChatTab
  /// forbids a fabricated id (chat_tab.dart:19-21). Seed the active session
  /// with an id the StubDaemon answers for, so every request the surface
  /// fires (message page, thread list, client config) resolves.
  Session testSession() => Session(
    id: 'e2e-session',
    title: 'conversation geometry',
    createdAt: DateTime.utc(2026, 12, 19, 10),
    lastActivity: DateTime.utc(2026, 12, 19, 10, 20),
  );

  Future<GoRouter> pumpShell(
    WidgetTester tester,
    StubDaemon daemon, {
    required Size size,
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final session = testSession();
    final container = ProviderContainer(
      overrides: [
        ...stubOverrides(daemon),
        activeSessionProvider.overrideWith((ref) => session),
      ],
    );
    addTearDown(container.dispose);
    final r = buildRouter(initialLocation: '/');
    addTearDown(r.dispose);

    // The chat surface performs REAL HTTP on first build (message page,
    // thread list, client config). Under the widget-test fake clock dio's
    // response never lands and its timeout Timer stays pending, which fails
    // teardown — so pump and settle inside runAsync, the same discipline
    // gui_flows_test.dart uses for its real-socket flows.
    await tester.runAsync(() async {
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp.router(routerConfig: r),
        ),
      );
      final deadline = DateTime.now().add(const Duration(seconds: 10));
      while (DateTime.now().isBefore(deadline)) {
        if (!container.read(chatProvider(session.id)).isLoading) break;
        await Future<void>.delayed(const Duration(milliseconds: 10));
      }
      // The thread list and client-config reads run beside the message
      // page; give them the same real-event-loop window before the frame
      // that renders the resolved tree.
      await Future<void>.delayed(const Duration(milliseconds: 50));
    });
    await tester.pump();
    return r;
  }

  /// True when [finder]'s element chain up to the app root is painted with
  /// [color] by a Container or a Material fill.
  bool filledWith(WidgetTester tester, Finder finder, Color color) {
    for (final c in tester.widgetList<Container>(
      find.ancestor(of: finder, matching: find.byType(Container)),
    )) {
      if (c.color == color) return true;
    }
    for (final m in tester.widgetList<Material>(
      find.ancestor(of: finder, matching: find.byType(Material)),
    )) {
      if (m.color == color) return true;
    }
    return false;
  }

  group('conversation geometry (R1, R2, R3 / GUI-C2)', () {
    late StubDaemon daemon;

    setUp(() async {
      daemon = await StubDaemon.start();
      addTearDown(() async => daemon.dispose());
    });

    testWidgets('TestComposerSpansCentrePane: at 1440x900 the composer is the '
        'centre pane width', (tester) async {
      await pumpShell(tester, daemon, size: const Size(1440, 900));

      expect(find.byType(GuiShell), findsOneWidget);
      final pane = tester.getSize(find.byKey(k('gui-centre-pane'))).width;
      final composer = tester.getSize(find.byKey(k('composer'))).width;
      expect(
        (composer - pane).abs(),
        lessThanOrEqualTo(1),
        reason:
            'R1: the message entry area fills the entire bottom middle '
            'pane (composer $composer vs pane $pane)',
      );
    });

    testWidgets('TestConversationColumnFillsCentrePane: column width and left '
        'edge match the centre pane at 1440/1280/1024', (tester) async {
      await pumpShell(tester, daemon, size: const Size(1440, 900));
      await collapseDrawer(tester);

      for (final width in <double>[1440, 1280, 1024]) {
        await resize(tester, Size(width, 900));

        final pane = tester.getRect(find.byKey(k('gui-centre-pane')));
        final column = tester.getRect(find.byKey(k('conversation-column')));
        expect(
          (column.width - pane.width).abs(),
          lessThanOrEqualTo(1),
          reason:
              'C1: conversation column fills the centre pane width at $width '
              'wide (column ${column.width}, pane ${pane.width})',
        );
        expect(
          (column.left - pane.left).abs(),
          lessThanOrEqualTo(1),
          reason:
              'C1: conversation column left edge matches the centre pane at '
              '$width wide (column ${column.left}, pane ${pane.left})',
        );
      }
    });

    testWidgets('TestNoFixedWidthCap: the column grows with the window', (
      tester,
    ) async {
      await pumpShell(tester, daemon, size: const Size(1440, 900));
      await collapseDrawer(tester);

      final widths = <double, double>{};
      for (final width in <double>[1440, 1280, 1024]) {
        await resize(tester, Size(width, 900));
        widths[width] = tester
            .getSize(find.byKey(k('conversation-column')))
            .width;
      }

      expect(
        widths.values.toSet().length,
        3,
        reason:
            'R2: a fixed 760 cap would render one constant width — the '
            'cap is removed, not raised ($widths)',
      );
      expect(
        widths[1440]! > widths[1280]! && widths[1280]! > widths[1024]!,
        isTrue,
        reason: 'the column must scale monotonically with the pane ($widths)',
      );
    });

    testWidgets('TestSendButtonSize: the send control measures 44x44', (
      tester,
    ) async {
      await pumpShell(tester, daemon, size: const Size(1440, 900));

      expect(
        tester.getSize(find.byKey(k('composer-send'))),
        const Size(44, 44),
        reason: 'GUI-C2: send button is 44 x 44',
      );
    });

    testWidgets('TestChatHeaderIsNotFilledAccent: the header band is a '
        'surface role, not primary', (tester) async {
      await pumpShell(tester, daemon, size: const Size(1440, 900));

      final header = find.byKey(k('chat-header'));
      expect(header, findsOneWidget);
      final accent = AppPalette.forName('cyberpunk').primary;
      expect(
        filledWith(tester, header, accent),
        isFalse,
        reason:
            'R3: no saturated accent band — the header is a surface '
            'role (accent was $accent)',
      );
      expect(
        filledWith(tester, header, CyberpunkColors.orangePrimary),
        isFalse,
        reason: 'R3: the legacy orange header fill must be gone',
      );
    });
  });
}
