import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/theme/app_palette.dart';
import 'package:meept_ui/theme/colors.dart';
import 'package:meept_ui/theme/palette_app.dart' show PaletteLiveHost;
import 'package:meept_ui/theme/tokens_data.dart';
import 'package:meept_ui/theme/user_tokens.dart';

void main() {
  group('AppPalette.forName', () {
    test('midnight returns midnight hexes', () {
      final p = AppPalette.forName('midnight');
      expect(p.name, 'midnight');
      expect(p.primary, const Color(0xFF7DC4FF));
      expect(p.primaryBright, const Color(0xFFA5D8FF));
      expect(p.primaryDark, const Color(0xFF4B79A8));
      expect(p.primaryGlow, const Color(0xFF9ECE6A));
      expect(p.accent, const Color(0xFFC0CAF5));
      expect(p.secondary, const Color(0xFF9ECE6A));
      expect(p.success, const Color(0xFF9ECE6A));
      expect(p.warning, const Color(0xFFE0AF68));
      expect(p.error, const Color(0xFFF7768E));
      expect(p.info, const Color(0xFF7AA2F7));
      expect(p.background, const Color(0xFF1A1B26));
      expect(p.surface, const Color(0xFF24283B));
      expect(p.surfaceAlt, const Color(0xFF2F334D));
      expect(p.border, const Color(0xFF414868));
      expect(p.textPrimary, const Color(0xFFC0CAF5));
      // Owner ruling (d) 2026-12-19: textMuted #565F89 -> #767FA8; palette
      // option 1 (2026-12-29): #767FA8 -> #979CB2 for 4.5:1 on every bed.
      expect(p.textMuted, const Color(0xFF979CB2));
      expect(p.terminalGreen, const Color(0xFF73DACA));
      expect(p.terminalAmber, const Color(0xFFE0AF68));
    });

    test('unknown name falls back to the house variant meept', () {
      final fallback = AppPalette.forName('no-such-variant');
      final house = AppPalette.forName('meept');
      expect(fallback.name, 'meept');
      expect(fallback.primary, house.primary);
      expect(fallback.background, house.background);
      // Spot-check a frozen hex (meept keeps cyberpunk's orange primary).
      expect(fallback.primary, const Color(0xFFFF6600));
      expect(fallback.info, const Color(0xFFFFAA33));
    });

    test('palettes covers every variant in tokens data', () {
      // 2026-12-31 contract delta (plan 20261231-rail-shell-theme-parity leaf
      // 01-01): 11 -> 12 variants; `meept-lite` (palette B) added after
      // `meept-clean`.
      expect(AppPalette.palettes.keys.toSet(), {
        'cyberpunk',
        'meept',
        'meept-clean',
        'meept-lite',
        'midnight',
        'solarized',
        'nord',
        'gruvbox',
        'dracula',
        'acid',
        'ember',
        'sociopath',
      });
    });
  });

  group('CyberpunkColors.setActive', () {
    test('setActive swaps orangePrimary value', () {
      CyberpunkColors.setActive(AppPalette.forName('cyberpunk'));
      expect(CyberpunkColors.orangePrimary, const Color(0xFFFF6600));

      CyberpunkColors.setActive(AppPalette.forName('midnight'));
      expect(CyberpunkColors.orangePrimary, const Color(0xFF7DC4FF));

      // Restore the default so other tests are unaffected.
      CyberpunkColors.setActive(AppPalette.forName('cyberpunk'));
      expect(CyberpunkColors.orangePrimary, const Color(0xFFFF6600));
    });

    test('legacy members forward to mapped roles after swap', () {
      final midnight = AppPalette.forName('midnight');
      CyberpunkColors.setActive(midnight);
      expect(CyberpunkColors.black, midnight.background);
      expect(CyberpunkColors.darkGray, midnight.surface);
      expect(CyberpunkColors.midGray, midnight.surfaceAlt);
      expect(CyberpunkColors.lightGray, midnight.border);
      expect(CyberpunkColors.blueInfo, midnight.info);

      CyberpunkColors.setActive(AppPalette.forName('cyberpunk'));
    });

    test(
      'setActive applies a same-name colour edit (palette editor save)',
      () async {
        // Bug pin: setActive used to bail when the variant NAME matched, so a
        // user theme overriding 'meept' with new hexes never reached the
        // CyberpunkColors static layer ("the colour picker has no effect").
        final dir = await Directory.systemTemp.createTemp('meept_same_name_');
        addTearDown(() async {
          resetUserTokens();
          CyberpunkColors.setActive(AppPalette.forName('meept'));
          await dir.delete(recursive: true);
        });

        CyberpunkColors.setActive(AppPalette.forName('meept'));
        expect(CyberpunkColors.orangePrimary, const Color(0xFFFF6600));

        final roles = Map<String, String>.of(kTokensData['meept']!);
        roles['primary'] = '#112233';
        expect(
          await saveUserThemeVariant(
            name: 'meept',
            roles: roles,
            dir: dir.path,
          ),
          PaletteSaveStatus.saved,
        );

        final edited = AppPalette.forName('meept');
        expect(edited.primary, const Color(0xFF112233));
        CyberpunkColors.setActive(edited);
        expect(
          CyberpunkColors.orangePrimary,
          const Color(0xFF112233),
          reason: 'a same-name colour edit must reach the static colour layer',
        );
      },
    );

    test('PaletteLiveHost key changes on a palette revision bump', () {
      expect(
        PaletteLiveHost.keyFor('meept', 1),
        isNot(PaletteLiveHost.keyFor('meept', 0)),
        reason: 'same-name edits rebuild the page subtree via the revision',
      );
    });
  });
}
