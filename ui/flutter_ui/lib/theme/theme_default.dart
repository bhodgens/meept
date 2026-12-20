/// The house palette variant — the single Dart source of truth for the
/// default theme NAME (issue #278, Dart half).
///
/// Mirrors the Go default (`DefaultUITheme = "meept"`, internal/tui/config.go)
/// and the registry's house entry (`theme/tokens.json5` → `tokens_data.dart`).
///
/// Every seed site reads THIS constant:
///   * `CyberpunkColors._active` — the palette a cold start forwards to,
///   * `AppPalette.forName` — the unknown/stale-name fallback,
///   * `initialThemeName` — the provider initial state before storage is read,
///   * the settings form's theme-field fallback.
///
/// This file is the ONE place under `lib/theme` allowed to spell a variant
/// name. `test/e2e/theme_default_variant_test.dart` scans the directory and
/// fails if a literal variant name reappears anywhere else — the Dart twin of
/// the Go `TestNoHardcodedVariantLists` guard.
const String kDefaultPaletteName = 'meept';
