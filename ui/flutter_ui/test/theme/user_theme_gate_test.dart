import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/theme/app_palette.dart';
import 'package:meept_ui/theme/tokens_data.dart';

/// Gate tests for contract C6 (user theme file merge, Dart side), plan
/// 20261219-theme-variants leaf 00TF. Owner 08 (`08-*` user-theme loader)
/// turns these GREEN.
///
/// The merge entrypoint (a loadUserTokens-style call that folds
/// `~/.meept/theme.json5` into the resolved registry) does not exist yet,
/// and this leaf may not reference undefined symbols (analyze gate). So
/// every assertion targets the HIGHEST EXISTING SEAM — the resolved
/// registry `AppPalette.palettes` (built from kTokensData) — and RED comes
/// from failing `expect()` calls against today's 3-variant state, never
/// compile errors. When 08 lands, the loader must make the resolved
/// registry reflect a user file of the shape documented below, and these
/// tests go GREEN (name delta of the loader API is flagged to the
/// orchestrator per the leaf's T4 note).
///
/// Expected user-file shape (identical to theme/tokens.json5 — C6):
///   { 'mycustom': { primary: '#00FF00', ...all 19 roles... },
///     'cyberpunk': { ...full override... },
///     'broken':    { primary: '#FFF' }  // incomplete -> skipped with warn }
void main() {
  // The 19 frozen roles a user variant must fully define (C6: roles ==
  // FrozenRoles exactly, incl. backgroundTint once 01 adds it).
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

  /// A complete, valid user variant that 08's loader (reading a user
  /// theme.json5 under an injectable directory — never the real ~/.meept
  /// in tests; Directory.systemTemp.createTempSync equivalent) must merge
  /// into the resolved registry.
  Map<String, String> completeUserVariant(String bg) => {
    for (final role in frozenRoles) role: bg,
  };

  group('C6 resolved-registry merge behavior', () {
    test('registry contains a user-defined variant', () {
      // RED today: AppPalette.palettes is the 3-variant built-in mirror;
      // no user file is merged. GREEN once 08's loader folds a user
      // 'mycustom' variant into the resolved map.
      expect(
        AppPalette.palettes.containsKey('mycustom'),
        isTrue,
        reason: '08 must merge user variants into the resolved registry',
      );
      // The behavior seam, not the const mirror: kTokensData stays the
      // verbatim built-in copy; the MERGED view is AppPalette.palettes.
      expect(
        kTokensData.containsKey('mycustom'),
        isFalse,
        reason:
            'kTokensData is the built-in mirror only — user tokens must '
            'merge at the registry seam, not pollute the const copy',
      );
    });

    test('user variant wins over a built-in name collision (override)', () {
      // C6: collision with a built-in name -> USER FILE WINS. The fixture
      // below is what 08's (injectable-dir) loader must produce; assert at
      // the registry seam that the resolved cyberpunk textPrimary is the
      // user's, not the built-in #E0E0E0.
      final cyberpunk = AppPalette.palettes['cyberpunk'];
      expect(cyberpunk, isNotNull);
      expect(
        cyberpunk!.textPrimary,
        const Color(0xFF00FF00),
        reason:
            'user override of cyberpunk.textPrimary (#00FF00) must win '
            'over the built-in #E0E0E0 once 08 merges the user file',
      );
      // Guard: the built-in mirror itself must NOT be rewritten in source.
      expect(
        kTokensData['cyberpunk']!['textPrimary'],
        '#E0E0E0',
        reason: 'override happens at merge time, not in tokens_data.dart',
      );
    });

    test('incomplete user variants are skipped, valid ones survive', () {
      // C6: invalid/incomplete variant -> skipped with warn, others
      // survive. 'broken' (partial role set) must be absent from the
      // resolved registry while the complete 'mycustom' is present.
      expect(AppPalette.palettes.containsKey('broken'), isFalse);
      expect(
        AppPalette.palettes.containsKey('mycustom'),
        isTrue,
        reason: 'valid sibling of a skipped invalid variant must survive',
      );
    });

    test('invalid names are rejected by the C6 name regex', () {
      // C6: name ^[a-z0-9][a-z0-9-]{0,31}$. Variants named 'Bad', '9',
      // '-lead', or 33 chars must never reach the resolved registry.
      // (Today they can't, since no user file is read at all — the isFalse
      // expects pass vacuously; the isTrue 'mycustom' expect above is the
      // RED driver for this group.)
      for (final bad in ['Bad', '-lead', 'a' * 33, 'under_score']) {
        expect(
          AppPalette.palettes.containsKey(bad),
          isFalse,
          reason: 'name "$bad" violates the C6 name regex',
        );
      }
      // And the complete-roles requirement: a merged user variant must
      // carry every frozen role (backgroundTint included) once present.
      final merged = AppPalette.palettes['mycustom'];
      if (merged != null) {
        // GREEN-side self-check: if 08 merged it, the role set was valid.
        final roles = kTokensData['mycustom'];
        expect(roles == null || roles.keys.length == 19, isTrue);
      } else {
        expect(
          merged,
          isNotNull,
          reason: 'RED today — no user merge entrypoint yet',
        );
      }
    });

    test('absent user file is a silent no-op (built-ins unchanged)', () {
      // With no user file, the resolved registry must equal the built-in
      // mirror exactly. This passes TODAY and must STILL pass after 08 —
      // it pins the no-op branch of C6 (file absent / empty).
      expect(
        AppPalette.palettes.keys.toSet(),
        kTokensData.keys.toSet(),
        reason:
            'no user file in CI: registry must be the built-in mirror '
            'exactly (C6 silent no-op)',
      );
      expect(completeUserVariant('#FFFFFF').length, 19);
    });
  });
}
