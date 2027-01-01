import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/theme/app_palette.dart';
import 'package:meept_ui/theme/cyberpunk_theme.dart';
import 'package:meept_ui/theme/typography.dart';

/// UX-2 (2026-12-28): `CyberpunkTypography.bodySmall` used to hard-code
/// `Colors.grey` (#9E9E9E, ~2.5:1 on the light variant) and override the
/// widget theme's text colour. It now carries no colour and inherits the
/// theme's merged colour.
void main() {
  test('bodySmall has no hard-coded colour', () {
    expect(CyberpunkTypography.bodySmall.color, isNull);
  });

  test('theme bodySmall colour is not the old Material grey', () {
    for (final name in ['meept', 'sociopath']) {
      final theme = CyberpunkTheme.build(AppPalette.forName(name));
      final color = theme.textTheme.bodySmall?.color;
      expect(
        color,
        isNot(const Color(0xFF9E9E9E)),
        reason: '$name bodySmall must not render the old Colors.grey',
      );
      expect(
        color,
        isNotNull,
        reason: '$name bodySmall should inherit a merged theme colour',
      );
    }
  });

  // R9 (20261231-rail-shell-theme-parity, C8): body type is the platform
  // sans (no fontFamily); labels, buttons and code keep the mono family.
  test(
    'bodyLarge/bodyMedium/bodySmall use the platform sans (fontFamily null)',
    () {
      final body = <String, TextStyle>{
        'bodyLarge': CyberpunkTypography.bodyLarge,
        'bodyMedium': CyberpunkTypography.bodyMedium,
        'bodySmall': CyberpunkTypography.bodySmall,
      };
      for (final entry in body.entries) {
        expect(
          entry.value.fontFamily,
          isNull,
          reason: '${entry.key} must leave fontFamily null (platform sans)',
        );
      }
    },
  );

  test('label, button and code keep SourceCodePro', () {
    final mono = <String, TextStyle>{
      'label': CyberpunkTypography.label,
      'button': CyberpunkTypography.button,
      'code': CyberpunkTypography.code,
    };
    for (final entry in mono.entries) {
      expect(
        entry.value.fontFamily,
        'SourceCodePro',
        reason: '${entry.key} must stay mono SourceCodePro',
      );
    }
  });

  test('lib/theme/typography.dart uses no raw Material Colors.*', () {
    final lines = File('lib/theme/typography.dart').readAsLinesSync();
    final raw = RegExp(r'\bColors\.[A-Za-z0-9_]+');
    final offenders = <String>[];
    for (var i = 0; i < lines.length; i++) {
      final trimmed = lines[i].trimLeft();
      if (trimmed.startsWith('//') || trimmed.startsWith('*')) continue;
      if (raw.hasMatch(lines[i])) {
        offenders.add('typography.dart:${i + 1}: ${lines[i].trim()}');
      }
    }
    expect(offenders, isEmpty, reason: offenders.join('\n'));
  });
}
