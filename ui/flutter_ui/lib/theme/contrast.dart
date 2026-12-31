/// WCAG 2.x contrast math over `#RRGGBB` role values.
///
/// Shared by the per-variant contrast gate (`test/theme/variants_gate_test.dart`)
/// and the advisory user-variant contrast check in `user_tokens.dart` (UX-3).
/// Pure string math: no `Color` values, no palette lookups, no variant names.
library contrast;

import 'dart:math' as math;

/// AA normal-text floor (WCAG 2.x 1.4.3) for body copy.
const double kAaTextFloor = 4.5;

/// Error-role floor (owner mockup ruling 2026-12-30): the house `meept`
/// palette uses the design-mockup red #FF3366, which measures 4.04:1 on
/// surfaceAlt. It clears 1.4.3 AA large-text/UI (3.0) and sits just under the
/// 4.5 body floor, so error carries a 4.0 floor rather than 4.5.
const double kAaErrorFloor = 4.0;

/// AA non-text / UI-component floor (WCAG 2.x 1.4.11).
const double kAaUiFloor = 3.0;

/// The three beds text actually renders on: the page, a panel, a raised tile.
const List<String> kContrastBeds = ['background', 'surface', 'surfaceAlt'];

/// Foreground roles and the floor each must clear against every bed in
/// [kContrastBeds].
///
/// Text-carrying roles (`textPrimary`, `textMuted`, `error`, `secondary`,
/// `warning`, `primary`) hold the AA normal-text floor 4.5:1. `primary` is
/// included as link/body ink, and `secondary`/`warning` render status copy
/// (not just marks) on every bed.
///
/// UI-only roles (`accent`, `success`, `info`) are status marks/chips and
/// non-body accents: they hold the AA non-text floor 3.0:1. Body copy never
/// uses them; if a role starts carrying body text, move it to the 4.5:1
/// group here.
const Map<String, double> kTextRoleFloors = {
  'textPrimary': kAaTextFloor,
  'textMuted': kAaTextFloor,
  'error': kAaErrorFloor,
  'secondary': kAaTextFloor,
  'warning': kAaTextFloor,
  'primary': kAaTextFloor,
  'accent': kAaUiFloor,
  'success': kAaUiFloor,
  'info': kAaUiFloor,
};

/// WCAG relative luminance (0.0 black .. 1.0 white) of a `#RRGGBB` hex string.
double relativeLuminance(String hex) {
  final v = int.parse(hex.substring(1), radix: 16);
  double channel(int c) {
    final s = c / 255.0;
    return s <= 0.03928
        ? s / 12.92
        : math.pow((s + 0.055) / 1.055, 2.4).toDouble();
  }

  final r = channel((v >> 16) & 0xFF);
  final g = channel((v >> 8) & 0xFF);
  final b = channel(v & 0xFF);
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

/// Symmetric WCAG contrast ratio between two `#RRGGBB` hex strings.
double contrastRatio(String a, String b) {
  final la = relativeLuminance(a);
  final lb = relativeLuminance(b);
  final hi = math.max(la, lb);
  final lo = math.min(la, lb);
  return (hi + 0.05) / (lo + 0.05);
}

/// One measured contrast shortfall for a foreground role on a bed.
class ContrastViolation {
  final String foreground;
  final String bed;
  final double ratio;
  final double floor;

  const ContrastViolation({
    required this.foreground,
    required this.bed,
    required this.ratio,
    required this.floor,
  });

  /// Stable violation key shape used by gates/diagnostics:
  /// `<variant>|<foreground>|<bed>`.
  String ledgerKey(String variant) => '$variant|$foreground|$bed';

  @override
  String toString() =>
      '$foreground/$bed ${ratio.toStringAsFixed(2)}:1 < '
      '${floor.toStringAsFixed(1)}:1';
}

/// Every AA shortfall for a complete role map, in deterministic order
/// ([kTextRoleFloors] order x [kContrastBeds] order).
///
/// Throws if a required role is missing or not a `#RRGGBB` hex — callers
/// validate shape first (the user-theme loader does).
List<ContrastViolation> contrastViolations(Map<String, String> roles) {
  final out = <ContrastViolation>[];
  for (final entry in kTextRoleFloors.entries) {
    final fgHex = roles[entry.key]!;
    for (final bed in kContrastBeds) {
      final ratio = contrastRatio(fgHex, roles[bed]!);
      if (ratio < entry.value) {
        out.add(
          ContrastViolation(
            foreground: entry.key,
            bed: bed,
            ratio: ratio,
            floor: entry.value,
          ),
        );
      }
    }
  }
  return out;
}
