// A palette variant change must repaint the WHOLE app at once.
//
// The bug (owner report): switching the palette variant refreshed only some
// elements — the ones that happened to read `Theme.of(context)`, or that sat
// under a build that was re-run for another reason. Everything else kept the
// old colours: route pages GoRouter had already built, subtrees built once
// behind a drawer or an overlay, and every `const` widget instance (the
// framework skips an identical widget in `Element.updateChild`, so a const
// colour-bearing widget can NEVER repaint in place).
//
// This file proves the fix from the outside — through the same entry point the
// settings UI uses (`rendering.ui_theme` -> ClientConfigNotifier.setValue) —
// and asserts on the RENDERED colour of each read path, never on a palette
// field:
//
//   * theme-of   — `Theme.of(context).colorScheme.primary`
//   * static     — a `const` instance reading `CyberpunkColors.orangePrimary`
//   * const      — a real production `const` call site (`LoadingNote`)
//   * lazy       — a drawer body (built only when the drawer is opened)
//   * overlay    — a dialog pushed on the root navigator
//
// RED evidence for the two mechanisms (see the report; reproduce by removing
// the named line):
//   - delete `key: paletteAppKey(palette)` in theme/palette_app.dart -> the
//     `static` / `const` / `lazy` / `overlay` probes keep the meept colours
//     (only `theme-of`, and only if its element was not itself const, follows).
//   - put `const` back on the LoadingNote call site in the page below -> the
//     `const` probe keeps #2A2A2A while every non-const probe updates.
import 'dart:convert';

import 'package:material_ui/material_ui.dart';
import 'package:flutter/rendering.dart'
    show RenderDecoratedBox, RenderParagraph;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:meept_ui/core/client_config_parse.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/theme/app_palette.dart';
import 'package:meept_ui/theme/colors.dart';
import 'package:meept_ui/theme/palette_app.dart';
import 'package:meept_ui/theme/palette_provider.dart';
import 'package:meept_ui/widgets/loading.dart';

import '../support/hermetic_sdk_client.dart';

/// Offline client config, so `setValue('rendering.ui_theme', …)` — the exact
/// call the appearance section's palette row makes — runs without a daemon.
class _StubConfigClient extends HermeticSdkClient {
  _StubConfigClient() : super(host: 'localhost', port: 8081);

  String configText = '{"rendering": {"ui_theme": "meept"}}';

  @override
  Future<String> getClientConfig() async => configText;

  @override
  Future<void> setClientConfig(Map<String, dynamic> patch) async {
    final cfg = parseClientConfig(configText);
    _deepMerge(cfg, patch);
    configText = const JsonEncoder.withIndent('  ').convert(cfg);
  }

  void _deepMerge(Map<String, dynamic> base, Map<String, dynamic> patch) {
    for (final e in patch.entries) {
      if (e.value is Map<String, dynamic> &&
          base[e.key] is Map<String, dynamic>) {
        _deepMerge(
          base[e.key] as Map<String, dynamic>,
          e.value as Map<String, dynamic>,
        );
      } else {
        base[e.key] = e.value;
      }
    }
  }
}

// ---------------------------------------------------------------------------
// Read-path probes. Each renders ONE palette colour into a render object the
// test reads back, so the assertion is on what was actually painted.
// ---------------------------------------------------------------------------

/// `Theme.of` path: the colour comes from the app's ThemeData, not the shim.
class _ThemeOfProbe extends StatelessWidget {
  const _ThemeOfProbe({super.key});

  @override
  Widget build(BuildContext context) {
    return DecoratedBox(
      decoration: BoxDecoration(color: Theme.of(context).colorScheme.primary),
      child: const SizedBox(width: 8, height: 8),
    );
  }
}

/// Static path: a `const` instance reading the forwarding shim in build.
class _StaticProbe extends StatelessWidget {
  const _StaticProbe({super.key});

  @override
  Widget build(BuildContext context) {
    return DecoratedBox(
      decoration: BoxDecoration(color: CyberpunkColors.orangePrimary),
      child: const SizedBox(width: 8, height: 8),
    );
  }
}

/// Static path, different role — used where a sibling probe would hide a
/// half-applied swap (drawer, dialog).
class _BorderProbe extends StatelessWidget {
  const _BorderProbe({super.key});

  @override
  Widget build(BuildContext context) {
    return DecoratedBox(
      decoration: BoxDecoration(color: CyberpunkColors.lightGray),
      child: const SizedBox(width: 8, height: 8),
    );
  }
}

class _DialogBody extends StatelessWidget {
  const _DialogBody();

  @override
  Widget build(BuildContext context) {
    return const AlertDialog(
      content: _BorderProbe(key: ValueKey('probe-overlay')),
    );
  }
}

/// Open the drawer / push the overlay without tapping through them (the
/// drawer's modal barrier covers the page). Driven off the live Scaffold, with
/// no GlobalKey anywhere in the test tree: a GlobalKey would let the framework
/// reparent the old element subtree across the palette remount
/// (`_retakeInactiveElement`) and skip rebuilds inside it, which is precisely
/// the behaviour this file has to rule out.
void _openDrawer(WidgetTester tester) {
  tester.state<ScaffoldState>(find.byType(Scaffold)).openDrawer();
}

void _openOverlay(WidgetTester tester) {
  showDialog<void>(
    context: tester.element(find.byType(Scaffold)),
    builder: (_) => const _DialogBody(),
  );
}

/// The page the router builds. Deliberately a `const` widget with no
/// `ref.watch`: it must be repainted by the palette pipeline, not because it
/// happens to be listening to something that changed.
class _ProbePage extends StatelessWidget {
  const _ProbePage();

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      appBar: AppBar(title: const Text('palette probe')),
      body: const Column(
        children: [
          _ThemeOfProbe(key: ValueKey('probe-theme-of')),
          _StaticProbe(key: ValueKey('probe-static')),
          // A REAL production const call site (context_drawer.dart:381 et al):
          // the framework skips it whenever its parent rebuilds.
          LoadingNote('const note'),
        ],
      ),
      drawer: const Drawer(child: _BorderProbe(key: ValueKey('probe-drawer'))),
    );
  }
}

const _probeRoute = '/probe';

GoRouter _router(GlobalKey<NavigatorState> navigatorKey) => GoRouter(
  navigatorKey: navigatorKey,
  initialLocation: _probeRoute,
  routes: [
    GoRoute(
      path: _probeRoute,
      // The production page shape (core/router.dart): the palette rebuild
      // boundary is on the page CONTENT, not on the page object.
      pageBuilder: (_, _) => palettePage(child: const _ProbePage()),
    ),
  ],
);

Future<ProviderContainer> _container() async {
  final container = ProviderContainer(
    overrides: [sdkClientProvider.overrideWithValue(_StubConfigClient())],
  );
  addTearDown(container.dispose);
  // Same lock main() installs: the static layer follows the provider.
  final binding = bindPaletteToThemeName(container);
  addTearDown(binding.close);
  await container.read(clientConfigProvider.notifier).load();
  return container;
}

/// The palette change itself: the settings appearance row's own write.
Future<void> _switchTo(ProviderContainer container, String name) async {
  await container
      .read(clientConfigProvider.notifier)
      .setValue('rendering.ui_theme', name);
}

/// Frames instead of `pumpAndSettle`: the production [LoadingNote] probe owns
/// an indeterminate spinner, so the tree never reaches "settled".
Future<void> _pumpFrames(WidgetTester tester, [int frames = 6]) async {
  for (var i = 0; i < frames; i++) {
    await tester.pump(const Duration(milliseconds: 100));
  }
}

Color _painted(WidgetTester tester, Key key) {
  final decoration = tester
      .renderObject<RenderDecoratedBox>(
        find.descendant(
          of: find.byKey(key, skipOffstage: false),
          matching: find.byType(DecoratedBox, skipOffstage: false),
          matchRoot: true,
        ),
      )
      .decoration;
  return (decoration as BoxDecoration).color!;
}

Color _paintedText(WidgetTester tester, String label) {
  final paragraph = tester.renderObject<RenderParagraph>(find.text(label));
  return paragraph.text.style!.color!;
}

void main() {
  final meept = AppPalette.forName('meept');
  final midnight = AppPalette.forName('midnight');

  setUp(() {
    // Deterministic start whatever another test in this isolate left behind.
    CyberpunkColors.setActive(meept);
    initialThemeName = 'meept';
  });

  testWidgets('a variant change repaints every colour read path at once', (
    tester,
  ) async {
    final container = await _container();
    final navigatorKey = GlobalKey<NavigatorState>();
    final router = _router(navigatorKey);
    addTearDown(router.dispose);
    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: PaletteApp(routerConfig: router, navigatorKey: navigatorKey),
      ),
    );
    await _pumpFrames(tester);

    // Open the drawer and the overlay BEFORE the swap: both are lazily built
    // subtrees that a naive "rebuild from the top" never reaches.
    _openDrawer(tester);
    await _pumpFrames(tester);
    _openOverlay(tester);
    await _pumpFrames(tester);

    // Sanity: everything starts on the house palette.
    expect(_painted(tester, const ValueKey('probe-theme-of')), meept.primary);
    expect(_painted(tester, const ValueKey('probe-static')), meept.primary);
    expect(_painted(tester, const ValueKey('probe-drawer')), meept.border);
    expect(_painted(tester, const ValueKey('probe-overlay')), meept.border);
    expect(_paintedText(tester, 'const note'), meept.textMuted);

    // The settings appearance row's write, verbatim.
    await _switchTo(container, 'midnight');
    await _pumpFrames(tester);

    // Theme.of path.
    expect(
      _painted(tester, const ValueKey('probe-theme-of')),
      midnight.primary,
      reason: 'Theme.of(context) must follow the variant',
    );
    // Static-getter path, const instance, inside the router-cached page.
    expect(
      _painted(tester, const ValueKey('probe-static')),
      midnight.primary,
      reason: 'a const widget reading CyberpunkColors.* must repaint',
    );
    // Real production const call site (LoadingNote -> CyberpunkColors.active.textMuted).
    expect(
      _paintedText(tester, 'const note'),
      midnight.textMuted,
      reason: 'const LoadingNote must not stay on the old palette',
    );
    // Real production const call site (LoadingNote -> CyberpunkColors.active.textMuted).
    expect(
      _paintedText(tester, 'const note'),
      midnight.textMuted,
      reason: 'const LoadingNote must not stay on the old palette',
    );

    // A modal overlay cannot be repainted in place (it is a route of its own
    // and no page-level rebuild reaches it), so a variant change dismisses it
    // rather than leaving it in the old colours over a new-palette app.
    await _pumpFrames(tester, 8);
    expect(
      find.byKey(const ValueKey('probe-overlay')),
      findsNothing,
      reason: 'a stale modal must not survive the palette change',
    );

    // The lazily built drawer body: opened after the swap it renders the new
    // palette (an open drawer was closed by the same rebuild — a stale copy
    // cannot survive it).
    _openDrawer(tester);
    await _pumpFrames(tester);
    expect(_painted(tester, const ValueKey('probe-drawer')), midnight.border);

    // The same for the overlay, reopened.
    _openOverlay(tester);
    await _pumpFrames(tester);
    expect(_painted(tester, const ValueKey('probe-overlay')), midnight.border);
  });

  testWidgets(
    'the palette is observable to widgets outside the provider tree',
    (tester) async {
      // The escape hatch every leaf widget has instead of a second static: one
      // listenable, same value, no Riverpod required.
      var seen = 0;
      void listener() => seen++;
      paletteListenable.addListener(listener);
      addTearDown(() => paletteListenable.removeListener(listener));

      final container = await _container();
      await _switchTo(container, 'midnight');

      expect(seen, 1, reason: 'one notify per variant change, not per read');
      // Re-assigning the variant already active is not a change.
      await _switchTo(container, 'midnight');
      expect(seen, 1);
    },
  );
}
