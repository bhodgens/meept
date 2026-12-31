// GUI test gate — plans/20261219-gui-rail-shell/00T-gui-test-gate.md
// (section 10) — GUI-C6 / R9: the `meept` house variant.
//
// RED state today: `kTokensData` carries nine variants and none is `meept`,
// so every test here fails at RUNTIME on the missing registry entry. Leaf
// 04-02 (Dart mirror + Flutter fallback) turns them GREEN; the Go half is
// pinned by `theme.TestVariantSet` (10 variants).
//
// Contract values: palette C (plan 20261231-rail-shell-theme-parity, master
// C1; replaces the 2026-12-30 mockup-grey block):
//   info:      #FFAA33   (was #3399FF blueInfo; #FFAA33 is cyberpunk's
//                          orangeGlow)
//   error:     #FF3366   (mockup red; cyberpunk keeps its lifted #FF4F7B)
//   surface #0E0E10, surfaceAlt #16161A, border #2C2C31,
//   textPrimary #E0E0E0, textMuted #8A8F98.
// Everything else must equal `cyberpunk`.
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/theme/app_palette.dart';
import 'package:meept_ui/theme/palette_provider.dart';
import 'package:meept_ui/theme/tokens_data.dart';

void main() {
  // Roles whose house value intentionally differs from `cyberpunk`: amber
  // `info` (GUI-C6), the mockup error red, and the palette C neutral ladder
  // (plan 20261231-rail-shell-theme-parity, master C1).
  // 2026-12-31 contract delta (plan 20261231-rail-shell-theme-parity leaf
  // 01-01): surface/surfaceAlt/border/textMuted joined the differing set and
  // moved from the 2026-12-30 mockup greys to palette C.
  const changedRoles = <String>{
    'info',
    'error',
    'surface',
    'surfaceAlt',
    'border',
    'textMuted',
  };

  Map<String, String>? house() => kTokensData['meept'];
  Map<String, String>? cyber() => kTokensData['cyberpunk'];

  test('TestHouseVariantRegistered: kTokensData carries a meept variant with '
      'the frozen role set', () {
    expect(
      house(),
      isNotNull,
      reason:
          'GUI-C6: a new palette variant named `meept` is the shipped '
          'default for both clients',
    );

    final houseRoles = house()!;
    final cyberRoles = cyber()!;

    // The master says "18 frozen roles"; the frozen registry today carries
    // 19 (the theme-variants tree added `backgroundTint`). Pinning equality
    // with cyberpunk is the invariant that actually matters — a variant that
    // drops `backgroundTint` would fall back to a different surface tint.
    expect(
      houseRoles.keys.toSet(),
      equals(cyberRoles.keys.toSet()),
      reason:
          'GUI-C6: same frozen role set as cyberpunk (master says 18; '
          'the registry also carries backgroundTint, added by the '
          'theme-variants tree)',
    );
    expect(
      houseRoles.length,
      cyberRoles.length,
      reason: 'GUI-C6: role count must match cyberpunk exactly',
    );
    expect(
      houseRoles.length,
      greaterThanOrEqualTo(18),
      reason: 'GUI-C6: the 18 frozen roles are a floor, never fewer',
    );

    // Registry parity with the Go side (TestVariantSet 11 -> 12).
    // 2026-12-31 contract delta (plan 20261231-rail-shell-theme-parity leaf
    // 01-01): 12 variants, `meept-lite` (palette B) added after `meept-clean`.
    expect(
      kTokensData.length,
      12,
      reason:
          'GUI-C6: the tenth variant is `meept` and the eleventh is '
          '`meept-clean` (no built-in background) and the twelfth is '
          '`meept-lite` (palette B) — the Dart mirror must match the Go '
          'registry count',
    );
    expect(AppPalette.palettes.containsKey('meept'), isTrue);
    expect(AppPalette.palettes.containsKey('meept-clean'), isTrue);
    expect(AppPalette.palettes.containsKey('meept-lite'), isTrue);
  });

  test('TestMeeptCleanDuplicatesMeept: meept-clean roles equal meept exactly '
      '(all 19 roles)', () {
    final clean = kTokensData['meept-clean'];
    final house = kTokensData['meept'];
    expect(clean, isNotNull, reason: 'meept-clean variant missing');
    expect(house, isNotNull, reason: 'meept variant missing');
    expect(clean!.keys.toSet(), equals(house!.keys.toSet()));
    expect(clean.length, 19);
    for (final role in house.keys) {
      expect(
        clean[role],
        house[role],
        reason: 'meept-clean.$role must equal meept.$role byte-for-byte',
      );
    }
  });

  test('TestHouseVariantHasNoBlue: no role has a blue channel that beats red '
      'and green by more than 16', () {
    final houseRoles = house();
    expect(houseRoles, isNotNull, reason: 'meept variant missing');

    final blues = <String>[];
    houseRoles!.forEach((role, hex) {
      final value = int.parse(hex.substring(1), radix: 16);
      final r = (value >> 16) & 0xFF;
      final g = (value >> 8) & 0xFF;
      final b = value & 0xFF;
      // #3399FF (blueInfo) is the value the owner excluded; the rule also
      // catches any near-blue, so a future tweak cannot reintroduce one.
      if (b > r + 16 && b > g + 16) {
        blues.add('$role=$hex (r$r g$g b$b)');
      }
    });

    expect(
      blues,
      isEmpty,
      reason:
          'R3/R9: the house variant carries the orange + green motif on '
          'black and no blue role',
    );
  });

  test('TestHouseVariantMatchesCyberpunkExceptListing: only the amber `info` '
      'and the mockup-grey neutral ramp differ from cyberpunk', () {
    final houseRoles = house();
    final cyberRoles = cyber();
    expect(houseRoles, isNotNull, reason: 'meept variant missing');
    expect(cyberRoles, isNotNull);

    final meept = houseRoles!;
    final base = cyberRoles!;

    final diffs = <String>[];
    for (final entry in base.entries) {
      if (changedRoles.contains(entry.key)) continue;
      final actual = meept[entry.key];
      if (actual != entry.value) {
        diffs.add('${entry.key}: meept=$actual cyberpunk=${entry.value}');
      }
    }

    expect(
      diffs,
      isEmpty,
      reason:
          'the house palette keeps cyberpunk\'s accent ramp and diverges '
          'only in info plus its own neutral grey ramp',
    );

    expect(
      meept['info'],
      '#FFAA33',
      reason: 'GUI-C6: info is the orange orangeGlow value, not #3399FF blue',
    );
    // 2026-12-31 contract delta (plan 20261231-rail-shell-theme-parity leaf
    // 01-01): palette C house values (master C1) replace the 2026-12-30
    // mockup block.
    expect(
      meept['surface'],
      '#0E0E10',
      reason: 'palette C (master C1): house card bed',
    );
    expect(
      meept['surfaceAlt'],
      '#16161A',
      reason: 'palette C (master C1): house raised-tile bed',
    );
    expect(
      meept['border'],
      '#2C2C31',
      reason: 'palette C (master C1): house hairline',
    );
    expect(
      meept['textPrimary'],
      '#E0E0E0',
      reason: 'palette C (master C1): house body-text ink',
    );
    expect(
      meept['textMuted'],
      '#8A8F98',
      reason: 'palette C (master C1): house muted grey',
    );
    expect(
      meept['error'],
      '#FF3366',
      reason: 'owner mockup block: house error red (4.04:1 on surfaceAlt)',
    );
  });

  test('TestDefaultVariantIsMeept: with no stored theme, startup resolves to '
      'meept', () {
    expect(
      initialThemeName,
      'meept',
      reason:
          'GUI-C6: the Flutter startup fallback (palette_provider.dart) '
          'flips to the house variant',
    );

    final container = ProviderContainer();
    addTearDown(container.dispose);
    expect(
      container.read(themeNameProvider),
      'meept',
      reason: 'themeNameProvider seeds from initialThemeName',
    );
    expect(
      container.read(paletteProvider).name,
      'meept',
      reason: 'an unknown/absent stored theme must land on the house variant',
    );
    expect(
      AppPalette.forName('meept').info,
      AppPalette.forName('cyberpunk').primaryGlow,
      reason: 'GUI-C6: #FFAA33 is cyberpunk orangeGlow, kept byte-identical',
    );
  });
}
