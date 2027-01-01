import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart' show NoTransitionPage;

import 'app_palette.dart';
import 'palette_provider.dart';

/// Route-content root: the subtree that must be BUILT AGAIN when the palette
/// variant changes.
///
/// ## Why the key has to sit here and not only on `MaterialApp`
///
/// A palette swap is published two ways, and neither on its own repaints
/// everything:
///
///  * `MaterialApp`'s theme changes, which rebuilds only the widgets that
///    depend on `Theme` (`Theme.of(context)`) — every direct
///    `CyberpunkColors.*` read is invisible to the framework.
///  * Keying `MaterialApp` (`paletteAppKey`) replaces the app element, but
///    `GoRouter` owns a `GlobalKey<NavigatorState>`, so the framework
///    *re-parents* the existing `Navigator` element instead of re-inflating it
///    (`Element._retakeInactiveElement`). The pages the router already built
///    come across untouched — their `build()` is not re-run, so a
///    `CyberpunkColors.*` colour read inside them stays on the previous
///    palette. (Measured: with only the `MaterialApp` key in place, a page's
///    `DecoratedBox` kept the old role colour while `Theme.of` moved.)
///
/// Changing THIS key replaces the page's element subtree, so every descendant
/// — `const` instances included, because a freshly inflated element has no
/// previous widget for `Element.updateChild` to skip — builds against the new
/// palette in the same frame as the theme swap.
///
/// ## Cost, and why it is worth it
///
/// Replacing the page subtree drops the State below it: scroll positions reset
/// and an open drawer/sheet closes. That is the deliberate trade for "the
/// variant change repaints the whole app at once" — a half-repainted page is
/// the bug. The route itself is untouched (the location lives on the router),
/// so the user stays on the same screen.
class PaletteLiveHost extends ConsumerWidget {
  const PaletteLiveHost({super.key, required this.child});

  /// The page content to keep on the active palette.
  final Widget child;

  /// Stable key for the palette-driven element at [name].
  ///
  /// [revision] folds in [paletteRevisionProvider] so a same-name colour edit
  /// (user theme override reloaded with new hexes) re-inflates the subtree
  /// exactly like a variant swap does.
  static ValueKey<String> keyFor(String name, [int revision = 0]) =>
      ValueKey('palette-live-$name-r$revision');

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final name = ref.watch(paletteNameProvider);
    final revision = ref.watch(paletteRevisionProvider);
    return KeyedSubtree(key: keyFor(name, revision), child: child);
  }
}

/// A page whose content is palette-live.
///
/// This is the shape every route in `core/router.dart` uses: the page object
/// itself carries no palette state (it is rebuilt by the router only when the
/// location changes), so the rebuild boundary lives on the content, where a
/// variant change can replace it.
Page<void> palettePage({required Widget child, LocalKey? key}) =>
    NoTransitionPage<void>(
      key: key,
      child: PaletteLiveHost(child: child),
    );

/// The app's [MaterialApp], kept as the outer half of the palette rebuild.
///
/// `PaletteLiveHost` is what reaches route pages (see its doc for why the
/// `MaterialApp` key alone cannot); this key additionally re-inflates the
/// hosts mounted ABOVE the navigator (`AcpPermissionDialogHost`,
/// `DeepLinkListenerHost`), which a page-level rebuild cannot reach.
class PaletteApp extends ConsumerWidget {
  const PaletteApp({
    super.key,
    required this.routerConfig,
    this.navigatorKey,
    this.title,
    this.builder,
  });

  /// The root navigator the router mounts, so a palette change can drop modal
  /// routes (they cannot be repainted in place — see [build]).
  final GlobalKey<NavigatorState>? navigatorKey;

  /// Router configuration; `routerConfig` (not `home`) because the app is
  /// route-driven, and re-mounting the app must keep the current location.
  final RouterConfig<Object> routerConfig;

  /// Window/app title (`meept gui client v…`), null for tests.
  final String? title;

  /// Wraps every route (the permission-dialog and deep-link hosts).
  final TransitionBuilder? builder;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = ref.watch(paletteProvider);
    // A modal overlay (dialog, bottom sheet, menu) is a route on the root
    // navigator, so no page-level rebuild reaches it and it would sit over a
    // new-palette app in the old colours. It cannot be repainted in place, so
    // it is dismissed instead: reopening it builds it against the new palette.
    // Pages are untouched (only `PopupRoute`s are popped off the stack).
    ref.listen<String>(themeNameProvider, (previous, next) {
      if (previous == next) return;
      navigatorKey?.currentState?.popUntil((route) => route is! PopupRoute);
    });
    return MaterialApp.router(
      key: paletteAppKey(palette),
      routerConfig: routerConfig,
      title: title,
      debugShowCheckedModeBanner: false,
      theme: ref.watch(appThemeProvider),
      builder: builder,
    );
  }
}

/// Key on the app's [MaterialApp] element, derived from the palette variant.
///
/// Name-only on purpose: a same-name colour edit is republished through
/// [PaletteLiveHost]'s revision-keyed page subtree, never by re-inflating the
/// whole MaterialApp (which would re-mount the shell from every editor save).
ValueKey<String> paletteAppKey(AppPalette palette) =>
    ValueKey<String>('app-palette-${palette.name}');
