import 'dart:io';

import 'package:flutter/material.dart';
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

  // --- WCAG relative-luminance helpers now live in lib/theme/contrast.dart
  // (shared with the user-variant advisory check in user_tokens.dart); these
  // thin aliases keep the existing test bodies readable. ---
  double relLum(String hex) => relativeLuminance(hex);
  double contrast(String a, String b) => contrastRatio(a, b);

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

  // --- UX-3 (2026-12-28): contrast gate across EVERY bed body text renders
  // on (background, surface, surfaceAlt): AA normal-text 4.5:1 for
  // textPrimary / textMuted / error, and the 3.0:1 UI-component floor for
  // primary.
  //
  // The built-in palette is FROZEN by owner decision (2026-12-27, recorded in
  // theme/tokens_gate_test.go) and pinned byte-for-byte against
  // theme/tokens.json5 by tokens_data_parity_test.dart; changing a hex here
  // would break the Go gate (mutedSurfaceKnownFail ratios and
  // TestCyberpunkMatchesTodayGUI). So instead of silently editing token values
  // this gate carries a two-way-pinned ledger of the measured shortfalls:
  //   * an UNLISTED (variant, role, bed) pair below its floor fails;
  //   * a LISTED pair that now clears its floor fails (the ledger must shrink);
  //   * a LISTED pair whose ratio drifts by > 0.01 fails (the recorded
  //     evidence must stay true).
  // Keys are `<variant>|<foreground>|<bed>` (ContrastViolation.ledgerKey).
  const knownFails = <String, double>{
    'solarized|textPrimary|surfaceAlt': 4.04,
    'midnight|textMuted|background': 4.37,
    'midnight|textMuted|surface': 3.73,
    'midnight|textMuted|surfaceAlt': 3.16,
    'solarized|textMuted|background': 3.37,
    'solarized|textMuted|surface': 2.92,
    'solarized|textMuted|surfaceAlt': 2.43,
    'nord|textMuted|surface': 3.96,
    'nord|textMuted|surfaceAlt': 3.39,
    'gruvbox|textMuted|surfaceAlt': 4.06,
    'acid|textMuted|surfaceAlt': 4.40,
    'sociopath|textMuted|surfaceAlt': 4.44,
    'solarized|error|background': 3.25,
    'solarized|error|surface': 2.81,
    'solarized|error|surfaceAlt': 2.34,
    'nord|error|background': 3.05,
    'nord|error|surface': 2.46,
    'nord|error|surfaceAlt': 2.11,
    'gruvbox|error|background': 4.29,
    'gruvbox|error|surface': 3.37,
    'gruvbox|error|surfaceAlt': 2.56,
    'dracula|error|surface': 3.75,
    'dracula|error|surfaceAlt': 2.91,
    'cyberpunk|error|surfaceAlt': 4.04,
    'meept|error|surfaceAlt': 4.04,
    'ember|error|surfaceAlt': 4.31,
    'sociopath|error|surface': 4.28,
    'sociopath|error|surfaceAlt': 3.94,
  };

  group('WCAG contrast floors across background/surface/surfaceAlt (UX-3)', () {
    test('every variant clears its role floors on all beds or is ledgered', () {
      final offenders = <String>[];
      for (final name in variants) {
        final roles = kTokensData[name]!;
        for (final role in kTextRoleFloors.keys) {
          final floor = kTextRoleFloors[role]!;
          for (final bed in kContrastBeds) {
            final ratio = contrastRatio(roles[role]!, roles[bed]!);
            final key = '$name|$role|$bed';
            final recorded = knownFails[key];
            if (recorded == null) {
              if (ratio < floor) {
                offenders.add(
                  '$key ${ratio.toStringAsFixed(2)}:1 '
                  '< ${floor.toStringAsFixed(1)}:1',
                );
              }
            } else if (ratio >= floor) {
              offenders.add(
                '$key now clears ${floor.toStringAsFixed(1)}:1 '
                '(${ratio.toStringAsFixed(2)}:1) — remove it from knownFails',
              );
            } else if ((ratio - recorded).abs() > 0.01) {
              offenders.add(
                '$key measured ${ratio.toStringAsFixed(2)}:1, recorded '
                '${recorded.toStringAsFixed(2)}:1 — re-measure the ledger',
              );
            }
          }
        }
      }
      expect(
        offenders,
        isEmpty,
        reason:
            'UX-3 contrast gate (AA text 4.5:1, UI 3.0:1 on '
            '${kContrastBeds.join('/')}):\n${offenders.join('\n')}',
      );
    });

    test('ledger keys and ratios equal measured contrastViolations()', () {
      final measured = <String, double>{};
      for (final name in variants) {
        for (final v in contrastViolations(kTokensData[name]!)) {
          measured[v.ledgerKey(name)] = double.parse(
            v.ratio.toStringAsFixed(2),
          );
        }
      }
      expect(
        measured.keys.toSet(),
        knownFails.keys.toSet(),
        reason:
            'the frozen-palette ledger must list exactly the measured AA '
            'shortfalls (lib/theme/contrast.dart)',
      );
      for (final entry in measured.entries) {
        expect(
          (entry.value - knownFails[entry.key]!).abs(),
          lessThanOrEqualTo(0.01),
          reason:
              '${entry.key}: measured ${entry.value}, recorded '
              '${knownFails[entry.key]}',
        );
      }
    });

    test(
      'muted-on-surface ledger mirrors the Go gate mutedSurfaceKnownFail',
      () {
        // theme/tokens_gate_test.go mutedSurfaceKnownFail — both surfaces must
        // agree on which variants are below 4.5:1 for textMuted on surface.
        const goLedger = <String, double>{
          'midnight': 3.73,
          'nord': 3.96,
          'solarized': 2.92,
        };
        final dartLedger = <String, double>{
          for (final entry in knownFails.entries)
            if (entry.key.endsWith('|textMuted|surface'))
              entry.key.split('|')[0]: entry.value,
        };
        expect(
          dartLedger,
          goLedger,
          reason:
              'Dart and Go contrast gates must record the same muted-on-surface '
              'known failures (theme/tokens_gate_test.go)',
        );
      },
    );

    test('house default meept: body text clears AA on every bed', () {
      final roles = kTokensData['meept']!;
      for (final bed in kContrastBeds) {
        expect(
          contrastRatio(roles['textPrimary']!, roles[bed]!),
          greaterThanOrEqualTo(kAaTextFloor),
          reason: 'meept textPrimary on $bed below 4.5:1',
        );
        expect(
          contrastRatio(roles['textMuted']!, roles[bed]!),
          greaterThanOrEqualTo(kAaTextFloor),
          reason: 'meept textMuted on $bed below 4.5:1',
        );
        expect(
          contrastRatio(roles['primary']!, roles[bed]!),
          greaterThanOrEqualTo(kAaUiFloor),
          reason: 'meept primary on $bed below 3.0:1',
        );
      }
      expect(
        contrastRatio(roles['error']!, roles['background']!),
        greaterThanOrEqualTo(kAaTextFloor),
      );
      expect(
        contrastRatio(roles['error']!, roles['surface']!),
        greaterThanOrEqualTo(kAaTextFloor),
      );
      // The one ledgered house gap (audit UX-3): error on surfaceAlt is
      // 4.04:1 — pinned in the ledger, not silently waived.
      expect(knownFails['meept|error|surfaceAlt'], closeTo(4.04, 0.01));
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
