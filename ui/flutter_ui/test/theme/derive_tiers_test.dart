// plans/20261231-rail-shell-theme-parity leaf 00T (T4, master C3).
//
// Dart mirror of theme.DeriveTier:
//   dim        = mix(textMuted, surface, 0.55)
//   ruleStrong = mix(border, surfaceAlt, 0.50)
// Returned as upper-case #RRGGBB, or null for any other role / missing source
// roles. RED at HEAD: ui/flutter_ui/lib/theme/derive_tiers.dart is missing.
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/theme/derive_tiers.dart';
import 'package:meept_ui/theme/tokens_data.dart';

void main() {
  test('deriveTier pins palette C dim and ruleStrong for meept', () {
    final meept = kTokensData['meept'];
    expect(meept, isNotNull, reason: 'meept variant missing from tokens_data');
    expect(
      deriveTier('dim', meept!),
      '#52555B',
      reason: 'dim = mix(textMuted #8A8F98, surface #0E0E10, 0.55)',
    );
    expect(
      deriveTier('ruleStrong', meept),
      '#212126',
      reason: 'ruleStrong = mix(border #2C2C31, surfaceAlt #16161A, 0.50)',
    );
  });

  test('deriveTier returns null for non-derived and unknown roles', () {
    final meept = kTokensData['meept']!;
    for (final role in ['panel', 'raised', 'rule', 'nope', '', 'Dim']) {
      expect(
        deriveTier(role, meept),
        isNull,
        reason: 'role "$role" is not a derived tier',
      );
    }
  });

  test('deriveTier returns null when source roles are missing', () {
    expect(
      deriveTier('dim', {'textMuted': '#8A8F98'}),
      isNull,
      reason: 'dim needs surface',
    );
    expect(
      deriveTier('dim', {'surface': '#0E0E10'}),
      isNull,
      reason: 'dim needs textMuted',
    );
    expect(
      deriveTier('ruleStrong', {'border': '#2C2C31'}),
      isNull,
      reason: 'ruleStrong needs surfaceAlt',
    );
    expect(
      deriveTier('ruleStrong', {'surfaceAlt': '#16161A'}),
      isNull,
      reason: 'ruleStrong needs border',
    );
    expect(deriveTier('dim', <String, String>{}), isNull);
  });

  test('deriveTier mix formula on dim: #FFFFFF over #000000 at 0.55', () {
    expect(
      deriveTier('dim', {'textMuted': '#FFFFFF', 'surface': '#000000'}),
      '#8C8C8C',
      reason: 'round(255 * 0.55) = 140 = 0x8C per channel',
    );
  });
}
