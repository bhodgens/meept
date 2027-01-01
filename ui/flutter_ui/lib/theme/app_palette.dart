import 'package:material_ui/material_ui.dart';

import 'theme_default.dart';
import 'tokens_data.dart';
import 'user_tokens.dart';

/// Immutable runtime palette: one entry per variant in `theme/tokens.json5`.
///
/// Fields map 1:1 to the 19 frozen roles. Built from the merged registry
/// (the const [kTokensData] mirror of `theme/tokens.json5` folded with
/// `~/.meept/theme.json5` per C6); see [palettes] for all known variants
/// and [forName] for the unknown-name fallback.
class AppPalette {
  final String name;

  final Color primary;
  final Color primaryBright;
  final Color primaryDark;
  final Color primaryGlow;
  final Color accent;
  final Color secondary;
  final Color success;
  final Color warning;
  final Color error;
  final Color info;
  final Color background;
  final Color surface;
  final Color surfaceAlt;
  final Color border;
  final Color textPrimary;
  final Color textMuted;
  final Color terminalGreen;
  final Color terminalAmber;
  final Color backgroundTint;

  const AppPalette({
    required this.name,
    required this.primary,
    required this.primaryBright,
    required this.primaryDark,
    required this.primaryGlow,
    required this.accent,
    required this.secondary,
    required this.success,
    required this.warning,
    required this.error,
    required this.info,
    required this.background,
    required this.surface,
    required this.surfaceAlt,
    required this.border,
    required this.textPrimary,
    required this.textMuted,
    required this.terminalGreen,
    required this.terminalAmber,
    required this.backgroundTint,
  });

  /// Parse a `#RRGGBB` hex string into an opaque [Color].
  static Color _hex(String hex) =>
      Color(int.parse(hex.substring(1), radix: 16) | 0xFF000000);

  /// Value equality over the variant name and all 19 role colours.
  ///
  /// Used by [CyberpunkColors.setActive] to detect a same-name colour edit
  /// (registry reloaded with new hexes for an existing variant) without
  /// notifying on an identical republish.
  @override
  bool operator ==(Object other) =>
      identical(this, other) ||
      other is AppPalette &&
          other.name == name &&
          other.primary == primary &&
          other.primaryBright == primaryBright &&
          other.primaryDark == primaryDark &&
          other.primaryGlow == primaryGlow &&
          other.accent == accent &&
          other.secondary == secondary &&
          other.success == success &&
          other.warning == warning &&
          other.error == error &&
          other.info == info &&
          other.background == background &&
          other.surface == surface &&
          other.surfaceAlt == surfaceAlt &&
          other.border == border &&
          other.textPrimary == textPrimary &&
          other.textMuted == textMuted &&
          other.terminalGreen == terminalGreen &&
          other.terminalAmber == terminalAmber &&
          other.backgroundTint == backgroundTint;

  @override
  int get hashCode => Object.hashAll(<Object>[
    name,
    primary,
    primaryBright,
    primaryDark,
    primaryGlow,
    accent,
    secondary,
    success,
    warning,
    error,
    info,
    background,
    surface,
    surfaceAlt,
    border,
    textPrimary,
    textMuted,
    terminalGreen,
    terminalAmber,
    backgroundTint,
  ]);

  /// Build a palette from one variant of the merged registry (built-ins +
  /// valid user-file variants, C6). Throws if the variant is missing (the
  /// tokens file is guarded by tests).
  factory AppPalette.fromTokens(String name) {
    final roles = mergedTokensData[name]!;
    return AppPalette(
      name: name,
      primary: AppPalette._hex(roles['primary']!),
      primaryBright: AppPalette._hex(roles['primaryBright']!),
      primaryDark: AppPalette._hex(roles['primaryDark']!),
      primaryGlow: AppPalette._hex(roles['primaryGlow']!),
      accent: AppPalette._hex(roles['accent']!),
      secondary: AppPalette._hex(roles['secondary']!),
      success: AppPalette._hex(roles['success']!),
      warning: AppPalette._hex(roles['warning']!),
      error: AppPalette._hex(roles['error']!),
      info: AppPalette._hex(roles['info']!),
      background: AppPalette._hex(roles['background']!),
      surface: AppPalette._hex(roles['surface']!),
      surfaceAlt: AppPalette._hex(roles['surfaceAlt']!),
      border: AppPalette._hex(roles['border']!),
      textPrimary: AppPalette._hex(roles['textPrimary']!),
      textMuted: AppPalette._hex(roles['textMuted']!),
      terminalGreen: AppPalette._hex(roles['terminalGreen']!),
      terminalAmber: AppPalette._hex(roles['terminalAmber']!),
      backgroundTint: AppPalette._hex(roles['backgroundTint']!),
    );
  }

  /// All known palettes, keyed by variant name — the resolved registry:
  /// built-ins merged with valid user-file variants (C6, leaf 08).
  static Map<String, AppPalette> get palettes => {
    for (final name in mergedTokensData.keys) name: AppPalette.fromTokens(name),
  };

  /// Resolve a stored theme name; unknown names fall back to the house
  /// variant [kDefaultPaletteName], so a stale preference can never produce
  /// an invalid palette. User variants (once `loadUserTokens` has merged
  /// them, C6) resolve here too.
  static AppPalette forName(String name) {
    if (mergedTokensData.containsKey(name)) return AppPalette.fromTokens(name);
    return AppPalette.fromTokens(kDefaultPaletteName);
  }
}

/// Registry-driven variant names in tokens-file order (C4). The settings
/// dropdown renders from this list instead of a hard-coded set, so adding a
/// variant to `theme/tokens.json5` (and regenerating the mirror) is all it
/// takes for it to appear in the UI.
List<String> get paletteVariantNames =>
    List.unmodifiable(AppPalette.palettes.keys);
