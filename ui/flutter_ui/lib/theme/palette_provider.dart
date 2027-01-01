import 'package:flutter/foundation.dart' show ValueListenable;
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'app_palette.dart';
import 'colors.dart';
import 'cyberpunk_theme.dart';
import 'theme_default.dart';

/// Name of the active ui theme variant — any name in the palette registry
/// (built-ins from the tokens mirror plus user-file variants).
///
/// Initial state comes from [initialThemeName], populated at startup from
/// storage before runApp; defaults to the shared house variant
/// [kDefaultPaletteName] when nothing was stored.
final themeNameProvider = StateProvider<String>((ref) => initialThemeName);

/// Revision counter for the palette registry (contract C1). Bump this after
/// a user-theme reload (e.g. a same-name colour edit saved to theme.json5)
/// so [paletteProvider] recomputes even though the variant name did not
/// change.
final paletteRevisionProvider = StateProvider<int>((ref) => 0);

/// Palette resolved from [themeNameProvider]; unknown names fall back to
/// [kDefaultPaletteName] via [AppPalette.forName]. Also watches
/// [paletteRevisionProvider] so a same-name colour edit republishes.
final paletteProvider = Provider<AppPalette>((ref) {
  ref.watch(paletteRevisionProvider);
  return AppPalette.forName(ref.watch(themeNameProvider));
});

/// Just the variant name, for widgets that only need to know *that* the
/// variant changed (rebuild keys) — watching this avoids rebuilding on a
/// same-name palette whose colours were reloaded from tokens.
final paletteNameProvider = Provider<String>(
  (ref) => ref.watch(paletteProvider.select((p) => p.name)),
);

/// Full app ThemeData derived from the active palette. Watching this in
/// MaterialApp rebuilds the whole widget tree on a theme swap.
final appThemeProvider = Provider<ThemeData>(
  (ref) => CyberpunkTheme.build(ref.watch(paletteProvider)),
);

/// Default variant when nothing was stored: [kDefaultPaletteName], the same
/// value `CyberpunkColors` seeds its static layer with and the same value
/// `AppPalette.forName` falls back to, so a pre-init read and the post-init
/// default can never diverge (issue #278).
String initialThemeName = kDefaultPaletteName;

/// Apply [name] to *both* halves of the palette state and return it.
///
/// The palette has two readers, so a swap has two halves and they must never
/// diverge:
///
///  * widgets on the provider path (ThemeData from [appThemeProvider], and any
///    `ref.watch(paletteProvider)`), and
///  * the ~1,100 direct `CyberpunkColors.*` reads in build(), which see the
///    static forwarding layer ([CyberpunkColors.setActive]).
///
/// [setThemeName] publishes the provider half; callers pass
/// `(n) => ref.read(themeNameProvider.notifier).state = n` because `Ref` and
/// `WidgetRef` share no `read` base type. The static half is written here so
/// every entry point (settings UI, startup, tests) is one function.
AppPalette activatePaletteName(
  String name, {
  required void Function(String name) setThemeName,
}) {
  final palette = AppPalette.forName(name);
  CyberpunkColors.setActive(palette);
  setThemeName(palette.name);
  return palette;
}

/// Lock the static forwarding layer to [themeNameProvider] for [container].
///
/// [activatePaletteName] already writes both halves, so this is the guard for
/// writes that go straight to the provider (`ref.read(themeNameProvider
/// .notifier).state = …` in tests, or any future caller): the static layer
/// follows whatever the provider says, so a colour read can never be one
/// variant behind the theme. Idempotent — a repeated variant is a no-op in
/// [CyberpunkColors.setActive].
///
/// [main] installs it once on the app container; widget tests that drive
/// palette changes install it on their own container for the same guarantee.
ProviderSubscription<String> bindPaletteToThemeName(
  ProviderContainer container,
) => container.listen<String>(
  themeNameProvider,
  (_, next) => CyberpunkColors.setActive(AppPalette.forName(next)),
  fireImmediately: true,
);

/// Apply [name] everywhere: static forwarding layer + provider state.
///
/// Kept for call-sites that already hold a [WidgetRef]; it is the same write
/// as [activatePaletteName].
void applyTheme(WidgetRef ref, String name) {
  activatePaletteName(
    name,
    setThemeName: (n) => ref.read(themeNameProvider.notifier).state = n,
  );
}

/// The active palette as a listenable, for widgets that cannot read Riverpod.
///
/// Same value as `ref.watch(paletteProvider)`, published by
/// [activatePaletteName] via [CyberpunkColors.activeListenable].
ValueListenable<AppPalette> get paletteListenable =>
    CyberpunkColors.activeListenable;
