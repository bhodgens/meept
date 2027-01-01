import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/theme/app_palette.dart';
import 'package:meept_ui/theme/contrast.dart';
import 'package:meept_ui/theme/cyberpunk_theme.dart';
import 'package:meept_ui/theme/tokens_data.dart';

/// Gate tests for plan 20261219-theme-variants (leaf 00TF).
///
/// Pins C4 (9-variant mirror + registry, `backgroundTint` role), the owner
/// ruling d textMuted nudge, and the F12 light-brightness rule, plus the
/// registry-driven settings dropdown. Owner 04 (`04-flutter-palette-sync`)
/// turns these GREEN.
///
/// RED-by-design rule for this leaf: every failure is a runtime `expect()`
/// failure or a `dynamic` member NoSuchMethodError — never an undefined
/// symbol at compile time — so `flutter analyze` stays clean pre-landing.
///
/// Note: the cross-surface parity test (`tokens_data_parity_test.dart`)
/// already pins mirror-vs-tokens.json5 equality; this file covers the NEW
/// contract assertions only.
void main() {
  // The twelve variants pinned by the plan (C4, plus the `meept` house variant
  // from GUI-C6 / leaf 04-02, its `meept-clean` colour twin, and `meept-lite`
  // palette B from plan 20261231-rail-shell-theme-parity leaf 01-01).
  const variants = <String>[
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
  ];

  // The 19 frozen roles: the 18 original + `backgroundTint` (C4).
  const frozenRoles = <String>[
    'primary',
    'primaryBright',
    'primaryDark',
    'primaryGlow',
    'accent',
    'secondary',
    'success',
    'warning',
    'error',
    'info',
    'background',
    'backgroundTint',
    'surface',
    'surfaceAlt',
    'border',
    'textPrimary',
    'textMuted',
    'terminalGreen',
    'terminalAmber',
  ];

  final hexPattern = RegExp(r'^#[0-9A-Fa-f]{6}$');

  // --- WCAG relative-luminance helpers now live in lib/theme/contrast.dart
  // (shared with the user-variant advisory check in user_tokens.dart); these
  // thin aliases keep the existing test bodies readable. ---
  double relLum(String hex) => relativeLuminance(hex);

  group('C4 mirror + registry', () {
    test('tokens_data mirror contains all twelve variants', () {
      expect(
        kTokensData.keys.toSet(),
        containsAll(variants),
        reason: 'tokens_data.dart must mirror the 12-variant registry',
      );
      // 2026-12-31 contract delta (plan 20261231-rail-shell-theme-parity leaf
      // 01-01): 11 -> 12 variants (`meept-lite` palette B).
      expect(kTokensData.length, 12);
    });

    test('every variant defines all 19 frozen roles incl backgroundTint', () {
      for (final name in variants) {
        final roles = kTokensData[name];
        expect(
          roles,
          isNotNull,
          reason: 'variant $name missing from kTokensData',
        );
        expect(
          roles!.keys.toSet(),
          containsAll(frozenRoles),
          reason: '$name is missing one or more frozen roles',
        );
        expect(
          roles.keys.length,
          19,
          reason: '$name must define exactly the 19 frozen roles',
        );
      }
    });

    test('midnight textMuted is the palette-option-1 value #979CB2', () {
      // Owner ruling d lifted textMuted to #767FA8; palette option 1
      // (2026-12-29) lifted it again to #979CB2 for 4.5:1 on every bed.
      expect(kTokensData['midnight']?['textMuted'], '#979CB2');
    });

    test('backgroundTint is a parseable #RRGGBB hex in every variant', () {
      for (final name in variants) {
        final tint = kTokensData[name]?['backgroundTint'];
        expect(
          tint,
          isNotNull,
          reason: '$name has no backgroundTint role in the mirror',
        );
        expect(
          hexPattern.hasMatch(tint!),
          isTrue,
          reason: '$name.backgroundTint "$tint" is not #RRGGBB',
        );
      }
    });

    test(
      'AppPalette.forName resolves sociopath with a backgroundTint field',
      () {
        // forName silently falls back to cyberpunk for unknown names, so pin
        // the resolution first (RED today), then the new field. `backgroundTint`
        // is read via `dynamic` so the missing getter fails at RUNTIME (this
        // test) instead of breaking analyze before 04 adds the field.
        final palette = AppPalette.forName('sociopath');
        expect(
          palette.name,
          'sociopath',
          reason: 'forName fell back to cyberpunk: sociopath not in registry',
        );
        final dynamic p = palette;
        final dynamic tint = p.backgroundTint;
        expect(tint, isNotNull);
        expect(tint, isA<Color>());
      },
    );

    test(
      'AppPalette.palettes registry is mirror-sized and name-consistent',
      () {
        // Proxy for the C4 `paletteVariantNames` helper (a static top-level
        // getter, not expressible without the symbol): the registry the
        // dropdown must render from.
        // 2026-12-31 contract delta (plan 20261231-rail-shell-theme-parity
        // leaf 01-01): 11 -> 12 variants.
        expect(AppPalette.palettes.length, 12);
        expect(
          AppPalette.palettes.keys.toSet(),
          kTokensData.keys.toSet(),
          reason: 'registry keys must equal mirror keys exactly',
        );
      },
    );
  });

  group('WCAG contrast floors per variant', () {
    for (final name in variants) {
      test('$name clears every floor on every bed', () {
        final roles = kTokensData[name];
        expect(
          roles,
          isNotNull,
          reason: '$name missing from mirror — contrast untestable',
        );
        final violations = contrastViolations(roles!);
        expect(
          violations,
          isEmpty,
          reason: '$name has AA contrast shortfalls:\n${violations.join('\n')}',
        );
      });
    }
  });

  // --- UX-3 (2026-12-28), tightened by palette option 1 (2026-12-29):
  // contrast gate across EVERY bed text renders on (background, surface,
  // surfaceAlt). Text roles hold AA normal-text 4.5:1; UI-only status marks
  // (accent/success/info) hold the 3.0:1 non-text floor. There is NO
  // allow-list: every built-in variant must clear every floor on every bed.
  group('WCAG contrast floors across background/surface/surfaceAlt', () {
    test('floor map pins text roles at 4.5:1 and UI marks at 3.0:1', () {
      for (final role in [
        'textPrimary',
        'textMuted',
        'secondary',
        'warning',
        'primary',
      ]) {
        expect(
          kTextRoleFloors[role],
          kAaTextFloor,
          reason: '$role carries text and must hold the 4.5:1 AA floor',
        );
      }
      // Owner mockup ruling 2026-12-30: error is the mockup red #FF3366
      // (4.04:1 on surfaceAlt), so it holds a 4.0 floor.
      expect(kTextRoleFloors['error'], kAaErrorFloor);
      for (final role in ['accent', 'success', 'info']) {
        expect(
          kTextRoleFloors[role],
          kAaUiFloor,
          reason: '$role is a non-body UI mark and holds the 3.0:1 floor',
        );
      }
      expect(kContrastBeds, ['background', 'surface', 'surfaceAlt']);
    });

    test('every built-in variant passes every floor on every bed', () {
      final offenders = <String>[];
      for (final name in variants) {
        final roles = kTokensData[name]!;
        for (final entry in kTextRoleFloors.entries) {
          final floor = entry.value;
          for (final bed in kContrastBeds) {
            final ratio = contrastRatio(roles[entry.key]!, roles[bed]!);
            if (ratio < floor) {
              offenders.add(
                '$name|${entry.key}|$bed ${ratio.toStringAsFixed(2)}:1 '
                '< ${floor.toStringAsFixed(1)}:1',
              );
            }
          }
        }
      }
      expect(
        offenders,
        isEmpty,
        reason:
            'AA contrast gate (text 4.5:1, UI 3.0:1 on '
            '${kContrastBeds.join('/')}):\n${offenders.join('\n')}',
      );
    });

    test(
      'contrastViolations reports no shortfall for any built-in variant',
      () {
        for (final name in variants) {
          expect(
            contrastViolations(kTokensData[name]!),
            isEmpty,
            reason: '$name still has contrastViolations entries',
          );
        }
      },
    );

    test('house default meept: body and status text clear AA on every bed', () {
      final roles = kTokensData['meept']!;
      for (final role in [
        'textPrimary',
        'textMuted',
        'error',
        'secondary',
        'warning',
        'primary',
      ]) {
        final floor = kTextRoleFloors[role]!;
        for (final bed in kContrastBeds) {
          expect(
            contrastRatio(roles[role]!, roles[bed]!),
            greaterThanOrEqualTo(floor),
            reason:
                'meept $role on $bed below its ${floor.toStringAsFixed(1)}:1 '
                'floor',
          );
        }
      }
    });
  });

  group('F12 brightness rule', () {
    test('sociopath (light background) builds a Brightness.light theme', () {
      // Today CyberpunkTheme.build() hard-codes Brightness.dark. RED via
      // the registry assertions first (forName falls back; the sociopath
      // mirror entry is absent), then the brightness itself. The rule:
      // brightness == light exactly when background rel-luminance > 0.5.
      final palette = AppPalette.forName('sociopath');
      expect(palette.name, 'sociopath');
      final bgHex = kTokensData['sociopath']?['background'];
      expect(bgHex, isNotNull, reason: 'sociopath missing from mirror');
      expect(
        relLum(bgHex!),
        greaterThan(0.5),
        reason: 'owner ruling: sociopath background must be light-side',
      );
      expect(
        CyberpunkTheme.build(palette).brightness,
        Brightness.light,
        reason: 'light-luminance background must yield Brightness.light',
      );
    });

    test('all non-sociopath dark variants keep Brightness.dark', () {
      for (final name in variants.where((v) => v != 'sociopath')) {
        final palette = AppPalette.forName(name);
        expect(
          palette.name,
          name,
          reason: 'forName fell back for $name — not in registry yet',
        );
        expect(
          CyberpunkTheme.build(palette).brightness,
          Brightness.dark,
          reason: '$name is a dark variant; brightness must stay dark',
        );
      }
    });
  });

  group('settings dropdown is registry-driven (C4)', () {
    // Scope guard from the leaf: the dropdown is not extractable to a pure
    // function today, so assert via source-text grep (same relative-path
    // discovery as tokens_data_parity_test.dart).
    test(
      'settings_client_sections.dart no longer hard-codes the three variant items',
      () {
        const candidates = [
          '../../lib/features/settings/settings_client_sections.dart',
          '../lib/features/settings/settings_client_sections.dart',
          'lib/features/settings/settings_client_sections.dart',
        ];
        String? src;
        for (final path in candidates) {
          final f = File(path);
          if (f.existsSync()) {
            src = f.readAsStringSync();
            break;
          }
        }
        expect(
          src,
          isNotNull,
          reason:
              'settings_client_sections.dart not found relative to test cwd',
        );
        expect(
          src!.contains("value: 'midnight'"),
          isFalse,
          reason: 'dropdown items must come from the registry, not literals',
        );
        expect(
          src.contains("value: 'solarized'"),
          isFalse,
          reason: 'dropdown items must come from the registry, not literals',
        );
        expect(
          src.contains('paletteVariantNames'),
          isTrue,
          reason: 'dropdown must build items from C4 paletteVariantNames',
        );
      },
    );
  });
}
