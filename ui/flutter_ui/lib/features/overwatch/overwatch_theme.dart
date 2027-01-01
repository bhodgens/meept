/// Overwatch role→color mapping (leaf 03, OW-C3 / R4).
///
/// Widgets in this feature reference ONLY these getters (plus the
/// CyberpunkColors/AppPalette getters they delegate to) — the gate
/// test/e2e/overwatch_no_hex_test.dart forbids literal hex color
/// constructors under lib/features/overwatch/. Adding a role here is the
/// sanctioned way to introduce a new color; hard-coding hex in a widget is
/// not.
library;

import 'package:material_ui/material_ui.dart';

import '../../theme/colors.dart';

/// Semantic roles the overwatch shell + panes (leaves 04/05/06) paint with.
abstract final class OverwatchColors {
  // Shell
  static Color get background => CyberpunkColors.black;
  static Color get surface => CyberpunkColors.darkGray;
  static Color get surfaceAlt => CyberpunkColors.midGray;
  static Color get border => CyberpunkColors.lightGray;
  static Color get textPrimary => CyberpunkColors.veryLightGray;
  static Color get textMuted => CyberpunkColors.midGray;

  // Brand accents
  static Color get accent => CyberpunkColors.orangePrimary;
  static Color get accentBright => CyberpunkColors.orangeBright;
  static Color get accentGlow => CyberpunkColors.orangeGlow;

  // Attention/status roles (master: amber attention, red error, cyan info,
  // green success)
  static Color get attention => CyberpunkColors.yellowWarning;
  static Color get error => CyberpunkColors.redAlert;
  static Color get info => CyberpunkColors.cyanAccent;
  static Color get success => CyberpunkColors.greenSuccess;
  static Color get staleBanner => CyberpunkColors.yellowWarning;

  // Mission-state roles for 04/05 chips
  static Color get stateCompleted => CyberpunkColors.greenSuccess;
  static Color get stateActive => CyberpunkColors.cyanAccent;
  static Color get statePending => CyberpunkColors.midGray;
  static Color get stateFailed => CyberpunkColors.redAlert;
  static Color get terminalReadout => CyberpunkColors.terminalGreen;
}
