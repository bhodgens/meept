import 'dart:convert';
import 'dart:io';

import 'package:flutter/foundation.dart' show debugPrint;
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/theme/contrast.dart';
import 'package:meept_ui/theme/tokens_data.dart';
import 'package:meept_ui/theme/user_tokens.dart';

/// UX-3 (2026-12-28): user-variant contrast validation.
///
/// `loadUserTokens` keeps the C6 merge contract (user file wins, complete
/// valid variants merge) and validates contrast as an ADVISORY: every AA
/// shortfall from lib/theme/contrast.dart is logged via debugPrint so an
/// unreadable `~/.meept/theme.json5` variant is visible instead of silent.
void main() {
  final originalDebugPrint = debugPrint;

  /// Reads the merged registry without importing AppPalette in this file.
  bool hasMergedVariant(String name) => mergedTokensData.containsKey(name);

  const roles = <String>[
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

  Map<String, String> allSame(String hex) => {for (final r in roles) r: hex};

  Map<String, String> readableVariant() => {
    ...allSame('#101010'),
    'background': '#000000',
    'surface': '#1A1A1A',
    'surfaceAlt': '#2A2A2A',
    'textPrimary': '#E0E0E0',
    'textMuted': '#8A93A3',
    'error': '#FFB3BC',
    'secondary': '#00FFAA',
    'warning': '#FFCC00',
    'primary': '#FF6600',
    'accent': '#FFAA33',
    'success': '#00FFAA',
    'info': '#66B3FF',
  };

  group('contrast math (lib/theme/contrast.dart)', () {
    test('black/white extremes and known house ratios', () {
      expect(relativeLuminance('#000000'), closeTo(0.0, 1e-9));
      expect(relativeLuminance('#FFFFFF'), closeTo(1.0, 1e-9));
      expect(contrastRatio('#000000', '#FFFFFF'), closeTo(21.0, 0.01));
      expect(kAaTextFloor, 4.5);
      expect(kAaUiFloor, 3.0);
      // House textMuted on surface (pinned in tokens_data comments / Go gate).
      expect(contrastRatio('#8A93A3', '#1A1A1A'), closeTo(5.62, 0.01));
    });

    test('readable variant has no violations', () {
      expect(contrastViolations(readableVariant()), isEmpty);
    });

    test('all-same-color variant flags every role/bed pair', () {
      final v = contrastViolations(allSame('#333333'));
      expect(v.length, kTextRoleFloors.length * kContrastBeds.length);
      expect(v.first.toString(), contains('textPrimary/background'));
    });

    test('house variant meept has no contrast violations', () {
      // Palette option 1 (2026-12-29): every built-in variant, including the
      // house meept palette, clears every floor on every bed.
      expect(contrastViolations(kTokensData['meept']!), isEmpty);
    });
  });

  group('loadUserTokens contrast advisory', () {
    late Directory tempHome;
    late List<String> logs;

    setUp(() async {
      tempHome = await Directory.systemTemp.createTemp('user_theme_contrast');
      logs = [];
      debugPrint = (String? message, {int? wrapWidth}) {
        logs.add(message ?? '');
      };
    });

    tearDown(() async {
      debugPrint = originalDebugPrint;
      resetUserTokens();
      await tempHome.delete(recursive: true);
    });

    test('low-contrast user variant is logged but still merged (C6)', () async {
      final variants = <String, Map<String, String>>{
        'lowcontrast': allSame('#333333'),
      };
      await File(
        '${tempHome.path}/theme.json5',
      ).writeAsString(jsonEncode(variants));

      await loadUserTokens(tempHome.path);

      expect(
        hasMergedVariant('lowcontrast'),
        isTrue,
        reason:
            'C6 merge semantics stay: user variant wins even if low contrast',
      );
      expect(
        logs.where(
          (l) => l.contains('lowcontrast') && l.contains('low-contrast'),
        ),
        isNotEmpty,
        reason: 'a low-contrast user variant must warn loudly (UX-3)',
      );
      expect(logs.join('\n'), contains('error/surfaceAlt'));
    });

    test('readable user variant merges with no contrast warning', () async {
      final variants = <String, Map<String, String>>{
        'readable': readableVariant(),
      };
      await File(
        '${tempHome.path}/theme.json5',
      ).writeAsString(jsonEncode(variants));

      await loadUserTokens(tempHome.path);

      expect(hasMergedVariant('readable'), isTrue);
      expect(logs.where((l) => l.contains('low-contrast')), isEmpty);
    });

    test('built-in mirror is untouched by the advisory check', () async {
      await loadUserTokens(tempHome.path); // no file -> silent no-op
      expect(
        mergedTokensData['meept']?['textMuted'],
        kTokensData['meept']!['textMuted'],
      );
      expect(logs, isEmpty);
    });
  });
}
