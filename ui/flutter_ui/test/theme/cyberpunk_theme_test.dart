import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/theme/app_palette.dart';
import 'package:meept_ui/theme/colors.dart';
import 'package:meept_ui/theme/cyberpunk_theme.dart';

/// The circular radius of a rounded shape border, or fails the test when the
/// shape is not a [RoundedRectangleBorder] with a [BorderRadius].
double _radiusOf(ShapeBorder? shape, String label) {
  expect(shape, isA<RoundedRectangleBorder>(), reason: '$label shape');
  final borderRadius =
      (shape as RoundedRectangleBorder).borderRadius as BorderRadius;
  return borderRadius.topLeft.x;
}

void main() {
  test('build(midnight) and build(cyberpunk) primaryColor differ', () {
    final midnight = CyberpunkTheme.build(AppPalette.forName('midnight'));
    final cyber = CyberpunkTheme.build(AppPalette.forName('cyberpunk'));

    expect(midnight.primaryColor, isNot(cyber.primaryColor));
    expect(cyber.primaryColor, const Color(0xFFFF6600));
    expect(midnight.primaryColor, const Color(0xFF7DC4FF));
  });

  test('scaffoldBackgroundColor follows background role', () {
    final midnight = CyberpunkTheme.build(
      AppPalette.forName('midnight'),
    ).scaffoldBackgroundColor;
    expect(midnight, const Color(0xFF1A1B26));

    final cyber = CyberpunkTheme.build(
      AppPalette.forName('cyberpunk'),
    ).scaffoldBackgroundColor;
    expect(cyber, const Color(0xFF000000));
  });

  // R9 (20261231-rail-shell-theme-parity, C8): cards and panels radius 6,
  // buttons radius 6 (was card 4, button 2).
  test('card theme radius is 6', () {
    final theme = CyberpunkTheme.build(AppPalette.forName('meept'));
    expect(_radiusOf(theme.cardTheme.shape, 'cardTheme'), 6);
  });

  test('elevated and outlined button radii are 6', () {
    final theme = CyberpunkTheme.build(AppPalette.forName('meept'));
    final styles = <String, ButtonStyle?>{
      'elevatedButtonTheme': theme.elevatedButtonTheme.style,
      'outlinedButtonTheme': theme.outlinedButtonTheme.style,
    };
    for (final entry in styles.entries) {
      final shape = entry.value?.shape?.resolve(<WidgetState>{});
      expect(
        _radiusOf(shape, entry.key),
        6,
        reason: '${entry.key} radius must be 6',
      );
    }
  });

  test('darkTheme delegates to the active palette', () {
    // Default (cyberpunk) — no explicit setActive needed for a cold start.
    expect(
      CyberpunkTheme.darkTheme.scaffoldBackgroundColor,
      const Color(0xFF000000),
    );

    // After activating midnight the legacy accessor follows along.
    final saved = AppPalette.forName('cyberpunk');
    CyberpunkColors.setActive(AppPalette.forName('midnight'));
    expect(
      CyberpunkTheme.darkTheme.scaffoldBackgroundColor,
      const Color(0xFF1A1B26),
    );

    CyberpunkColors.setActive(saved);
    expect(
      CyberpunkTheme.darkTheme.scaffoldBackgroundColor,
      const Color(0xFF000000),
    );
  });
}
