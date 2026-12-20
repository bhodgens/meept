import 'dart:io';
import 'dart:math' as math;

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/theme/app_palette.dart';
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
  // The ten variants pinned by the plan (C4, plus the `meept` house variant
  // from GUI-C6 / leaf 04-02).
  const variants = <String>[
    'cyberpunk',
    'meept',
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

  // --- WCAG relative-luminance helpers (computed from hex strings so they
  // work on the mirror today and on any palette later; direction-agnostic
  // contrast ratio). ---
  double channel(double c) =>
      c <= 0.03928 ? c / 12.92 : math.pow((c + 0.055) / 1.055, 2.4).toDouble();

  double relLum(String hex) {
    final v = int.parse(hex.substring(1), radix: 16);
    final r = channel(((v >> 16) & 0xFF) / 255.0);
    final g = channel(((v >> 8) & 0xFF) / 255.0);
    final b = channel((v & 0xFF) / 255.0);
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  }

  double contrast(String a, String b) {
    final la = relLum(a);
    final lb = relLum(b);
    final hi = math.max(la, lb);
    final lo = math.min(la, lb);
    return (hi + 0.05) / (lo + 0.05);
  }

  group('C4 mirror + registry', () {
    test('tokens_data mirror contains all ten variants', () {
      expect(
        kTokensData.keys.toSet(),
        containsAll(variants),
        reason: 'tokens_data.dart must mirror the 10-variant registry',
      );
      expect(kTokensData.length, 10);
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

    test('midnight textMuted is the owner-ruling-d value #767FA8', () {
      // Owner ruling d: midnight textMuted nudged #565F89 -> #767FA8 to
      // clear the 3.0:1 muted-text floor against #1A1B26.
      expect(kTokensData['midnight']?['textMuted'], '#767FA8');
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
        expect(AppPalette.palettes.length, 10);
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
      test('$name passes contrast floors against its background', () {
        final roles = kTokensData[name];
        expect(
          roles,
          isNotNull,
          reason: '$name missing from mirror — contrast untestable',
        );
        final bg = roles!['background']!;
        expect(
          contrast(roles['textPrimary']!, bg),
          greaterThanOrEqualTo(4.5),
          reason: '$name textPrimary vs background below 4.5:1',
        );
        expect(
          contrast(roles['textMuted']!, bg),
          greaterThanOrEqualTo(3.0),
          reason: '$name textMuted vs background below 3.0:1',
        );
        expect(
          contrast(roles['primary']!, bg),
          greaterThanOrEqualTo(3.0),
          reason: '$name primary vs background below 3.0:1',
        );
      });
    }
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

    test('all eight dark variants keep Brightness.dark', () {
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
      'settings_panel.dart no longer hard-codes the three variant items',
      () {
        const candidates = [
          '../../lib/features/settings/settings_panel.dart',
          '../lib/features/settings/settings_panel.dart',
          'lib/features/settings/settings_panel.dart',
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
          reason: 'settings_panel.dart not found relative to test cwd',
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
