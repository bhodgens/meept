// Issue #278 (Dart half) — one shared default variant constant.
//
// The Go side names its default once (`DefaultUITheme = "meept"`,
// internal/tui/config.go) and guards against re-hard-coding variant names with
// `TestNoHardcodedVariantLists` (internal/tui/theme_registry_guard_test.go).
// The Dart side used to seed `CyberpunkColors._active` from the literal
// 'cyberpunk' while the provider initial state and the forName fallback said
// 'meept' — so an uninitialized read and a stored-nothing cold start could
// resolve DIFFERENT palettes. This file is the Dart twin of that guard:
//
//   * a pre-init read of the static colour layer must equal the variant the
//     post-init default (initialThemeName / forName's fallback) resolves to;
//   * no file under lib/theme (except the constant itself and the tokens
//     mirror, whose keys ARE the registry) may spell a variant name.
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/theme/app_palette.dart';
import 'package:meept_ui/theme/colors.dart';
import 'package:meept_ui/theme/palette_provider.dart';
import 'package:meept_ui/theme/theme_default.dart';
import 'package:meept_ui/theme/tokens_data.dart';

void main() {
  test('TestDefaultVariantSeed: a pre-init read resolves the same variant the '
      'post-init default does', () {
    // FIRST read of the static layer in this isolate: nothing has called
    // setActive, so this is exactly the cold-start value.
    final preInit = CyberpunkColors.active;

    expect(
      preInit.name,
      kDefaultPaletteName,
      reason:
          'issue #278: the static colour layer must seed from the shared '
          'default constant, not its own literal',
    );
    expect(
      initialThemeName,
      kDefaultPaletteName,
      reason: 'the provider initial state is the same shared default',
    );
    expect(
      AppPalette.forName(initialThemeName).name,
      preInit.name,
      reason:
          'post-init default and pre-init read must resolve to the SAME '
          'variant (this is the bug #278 fixed)',
    );
    expect(
      AppPalette.forName('no-such-variant').name,
      preInit.name,
      reason: 'unknown/stale theme names fall back to the same default',
    );
    expect(
      AppPalette.palettes.containsKey(kDefaultPaletteName),
      isTrue,
      reason: 'the shared default must exist in the palette registry',
    );
  });

  test('TestNoHardcodedVariantNamesInTheme: lib/theme spells no variant name '
      'outside the shared constant and the tokens mirror', () {
    final dir = Directory('lib/theme');
    expect(
      dir.existsSync(),
      isTrue,
      reason: 'run `flutter test` from ui/flutter_ui',
    );

    // Source-of-truth exemptions, each with its reason (the Go test's
    // guardExemptPaths, mirrored):
    //   lib/theme/theme_default.dart - the ONE allowed home of the name
    //   lib/theme/tokens_data.dart   - the const mirror of tokens.json5;
    //                                  the variant keys ARE the data
    const exempt = <String>{
      'lib/theme/theme_default.dart',
      'lib/theme/tokens_data.dart',
    };

    final variantNames = kTokensData.keys.toSet();
    expect(
      variantNames.length,
      greaterThanOrEqualTo(9),
      reason: 'registry unexpectedly small — the guard would be near-vacuous',
    );

    final hits = <String>[];
    var scanned = 0;
    final files = dir
        .listSync(recursive: true)
        .whereType<File>()
        .where((f) => f.path.endsWith('.dart'));

    for (final file in files) {
      final rel = file.path.replaceAll(r'\', '/');
      if (exempt.contains(rel)) continue;
      scanned++;

      // Comments may DISCUSS a variant (docs routinely do); only real string
      // literals are violations, so strip block then line comments first.
      var text = file.readAsStringSync();
      text = text.replaceAll(RegExp(r'/\*[\s\S]*?\*/'), '');
      text = text.replaceAll(RegExp(r'//[^\n]*'), '');

      for (final m in RegExp(r'''(['"])([a-z0-9_\-]+)\1''').allMatches(text)) {
        final name = m.group(2);
        if (name != null && variantNames.contains(name)) {
          hits.add('$rel: ${m.group(0)}');
        }
      }
    }

    expect(scanned, greaterThanOrEqualTo(5), reason: 'the scan found no files');
    expect(
      hits,
      isEmpty,
      reason:
          'issue #278: use kDefaultPaletteName or the registry instead of a '
          'literal variant name. Violations: ${hits.join(', ')}',
    );
  });
}
