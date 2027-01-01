import 'package:flutter/foundation.dart' show ValueListenable;
import 'package:material_ui/material_ui.dart';

import 'app_palette.dart';
import 'theme_default.dart';

/// ORANGE VOID color palette — forwarding shim over the active [AppPalette].
///
/// Member names are frozen: ~1,100 call-sites across lib/ reference these
/// getters directly and must keep compiling without edits. Values follow the
/// runtime palette set via [setActive]; a cold start without initialization
/// resolves [kDefaultPaletteName] — the SAME variant the post-init default
/// (initialThemeName, AppPalette.forName) resolves to — so an uninitialized
/// read and a stored-nothing start can never disagree (issue #278).
///
/// OBSERVABILITY (palette-repaint fix): the active palette lives in a
/// [ValueNotifier], not a bare `static AppPalette`. A static field is
/// invisible to the framework — nothing can watch it, so a swap only repainted
/// the widgets that happened to read it inside a build() that was *also*
/// re-run for another reason (`Theme.of` dependents, an invalidated provider),
/// and left the rest - route pages GoRouter had cached, subtrees built behind
/// a drawer or an overlay, and every `const` widget that was skipped as an
/// identical instance - on the old colours. That is the owner's "only some of
/// the elements change". [activeListenable] is the same state made watchable,
/// so the theme layer publishes a variant change to *everything* that renders
/// a colour instead of hoping a rebuild cascades.
///
/// Writes go through [setActive] only; [palette_provider.dart] owns that call
/// ([PaletteActivation], `activatePaletteName`) so a swap cannot half-apply.
///
/// Legacy member → role mapping:
///   black→background, darkGray→surface, midGray→surfaceAlt,
///   lightGray→border, veryLightGray→textPrimary,
///   orangePrimary→primary, orangeBright→primaryBright,
///   orangeDark→primaryDark, orangeGlow→primaryGlow, orangeAccent→accent,
///   cyanAccent/blueInfo→info, greenSuccess→success, redAlert→error,
///   yellowWarning→warning, terminalGreen→terminalGreen,
///   terminalAmber→terminalAmber.
abstract class CyberpunkColors {
  /// The palette every getter forwards to. Never null; defaults to the shared
  /// house variant [kDefaultPaletteName] (issue #278).
  ///
  /// A [ValueNotifier] the framework can watch: see [activeListenable].
  static final ValueNotifier<AppPalette> _active = ValueNotifier<AppPalette>(
    AppPalette.forName(kDefaultPaletteName),
  );

  /// Observable face of [active]: fires once per variant swap.
  ///
  /// Widgets that cannot read Riverpod (leaf widgets with no `ref`, dialogs
  /// opened outside the provider tree) can wrap their colour-bearing content
  /// in a [ValueListenableBuilder] over this instead of being left stale.
  /// Riverpod call-sites keep using `paletteProvider`; both are the same value
  /// published from the one write in
  /// `theme/palette_provider.dart:activatePaletteName`.
  static ValueListenable<AppPalette> get activeListenable => _active;

  /// Swap the palette all [CyberpunkColors] getters read from.
  ///
  /// Call once at startup with the stored theme and again whenever the
  /// theme changes, so direct `CyberpunkColors.*` call-sites follow along.
  /// Re-assigning the variant already active is a no-op: [AppPalette.forName]
  /// rebuilds the palette from the same registry entry, and a notify with no
  /// change would rebuild the whole app for nothing.
  static void setActive(AppPalette palette) {
    // Compare by value, not just by name: a same-name colour edit (a user
    // theme overriding 'meept' in ~/.meept/theme.json5) produces a new palette
    // with the same name, and a name-only guard swallowed it — the picker
    // "saved" colours that never reached the CyberpunkColors static layer.
    if (_active.value == palette) return;
    _active.value = palette;
  }

  /// Currently active palette (exposed for tests/debug tooling).
  static AppPalette get active => _active.value;

  // Base colors
  static Color get black => _active.value.background;
  static Color get darkGray => _active.value.surface;
  static Color get midGray => _active.value.surfaceAlt;

  /// Direct role access (used by newer call-sites like find_bar).
  static Color get surfaceAlt => _active.value.surfaceAlt;
  static Color get lightGray => _active.value.border;
  static Color get veryLightGray =>
      _active.value.textPrimary; // For verbosity text

  // Primary - Orange spectrum
  static Color get orangePrimary => _active.value.primary;
  static Color get orangeBright => _active.value.primaryBright;
  static Color get orangeDark => _active.value.primaryDark;
  static Color get orangeGlow => _active.value.primaryGlow;
  static Color get orangeAccent => _active.value.accent;

  // Secondary accents
  static Color get cyanAccent => _active.value.info;
  static Color get greenSuccess => _active.value.success;
  static Color get redAlert => _active.value.error;
  static Color get yellowWarning => _active.value.warning;
  static Color get blueInfo => _active.value.info;

  // Terminal colors
  static Color get terminalGreen => _active.value.terminalGreen;
  static Color get terminalAmber => _active.value.terminalAmber;

  // Background matte role (C4): theme-matched tint drawn over gui-bg.png.
  static Color get backgroundTint => _active.value.backgroundTint;

  // Transparent variants
  static Color orangeTransparent(double opacity) =>
      orangePrimary.withValues(alpha: opacity);
  static Color blackTransparent(double opacity) =>
      black.withValues(alpha: opacity);

  // Gradients
  static List<Color> get orangeGradient => [
    orangePrimary,
    orangeBright,
    orangeDark,
  ];

  static List<Color> get darkGradient => [black, darkGray, midGray];
}
