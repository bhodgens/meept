// Gate T-G2 / R4 theme pin (plans/20261218-overwatch-tab/master.md): OW-C3
// forbids literal hex colors in the overwatch feature widgets — theme comes
// from CyberpunkColors/AppPalette getters only ("no new hex literals in
// widgets"; review checklist: "grep the leaf diff for literal Color(0x →
// reject if found").
//
// RED state (test-first gate): lib/features/overwatch/ does not exist yet
// (created by leaf 03), so the dir-exists assertion fails at RUNTIME — a
// clean RED for the right reason. GREEN later: dir exists AND zero
// `Color(0x` matches in every *.dart file under it.
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

void main() {
  // Resolve from the test CWD (flutter test runs from the package root:
  // ui/flutter_ui) and fall back to walking up, mirroring repo scan-test
  // idiom, so the file is CWD-robust under `flutter test test/e2e/...`.
  Directory featureDir() {
    var dir = Directory.current;
    for (var i = 0; i < 6; i++) {
      final candidate = Directory(
        '${dir.path}${Platform.pathSeparator}lib${Platform.pathSeparator}features${Platform.pathSeparator}overwatch',
      );
      if (candidate.existsSync()) return candidate;
      dir = dir.parent;
    }
    return Directory(
      '${Directory.current.path}${Platform.pathSeparator}lib${Platform.pathSeparator}features${Platform.pathSeparator}overwatch',
    );
  }

  test('lib/features/overwatch exists (RED until leaf 03 creates it)', () {
    expect(
      featureDir().existsSync(),
      isTrue,
      reason:
          'OW-C3: new dir lib/features/overwatch/ (overwatch_tab.dart'
          ' + feature sources); gate RED while the dir is absent',
    );
  });

  test('no literal Color(0x hex values in lib/features/overwatch', () {
    final dir = featureDir();
    // Tolerate absence for THIS test only: the dir-exists test above is the
    // RED signal; here we just must not crash before leaf 03 lands.
    if (!dir.existsSync()) return;

    final offenders = <String>[];
    for (final entity in dir.listSync(recursive: true, followLinks: false)) {
      if (entity is! File || !entity.path.endsWith('.dart')) continue;
      final lines = entity.readAsLinesSync();
      for (var i = 0; i < lines.length; i++) {
        if (lines[i].contains('Color(0x')) {
          offenders.add('${entity.path}:${i + 1}: ${lines[i].trim()}');
        }
      }
    }
    expect(
      offenders,
      isEmpty,
      reason:
          'theme getter rule (R4/OW-C3): CyberpunkColors/AppPalette '
          'getters only — literal hex found in overwatch feature code',
    );
  });

  // GUI rail shell (plans/20261219-gui-rail-shell GUI-C3, R3): the same guard
  // was extended to the shell on 2026-12-25 (audit finding F-10) with a
  // directory walk instead of a hard-coded file list.
  //
  // Extended again on 2026-12-26 (TX-1): the raw-Material-colors audit found
  // 108 `Colors.*` bypasses across lib/ OUTSIDE the previously-walked
  // surfaces (the 776 grep figure includes sanctioned CyberpunkColors/
  // OverwatchColors call sites). The scan now walks ALL *.dart files under
  // lib/ EXCEPT lib/theme/ (where the palette tokens themselves live), so
  // no future surface can escape the guard by not being on a list. The
  // minimum-count assertion keeps a shrinking scan (empty dir, wrong CWD)
  // failing loudly rather than passing vacuously.
  test('no literal Color(0x hex values anywhere in lib/ except lib/theme/', () {
    // Same walk-up discovery as featureDir() above.
    var pkg = Directory.current;
    for (var i = 0; i < 6; i++) {
      if (Directory('${pkg.path}${Platform.pathSeparator}lib').existsSync()) {
        break;
      }
      pkg = pkg.parent;
    }

    final libDir = Directory('${pkg.path}${Platform.pathSeparator}lib');
    expect(
      libDir.existsSync(),
      isTrue,
      reason:
          'TX-1: lib/ must exist for the whole-tree scan; the walk found '
          'nothing, so the guard would pass vacuously',
    );

    final files = libDir
        .listSync(recursive: true, followLinks: false)
        .whereType<File>()
        .where(
          (f) =>
              f.path.endsWith('.dart') &&
              !f.path.contains(
                '${Platform.pathSeparator}lib'
                '${Platform.pathSeparator}theme'
                '${Platform.pathSeparator}',
              ),
        )
        .toList();

    // Shrinking-scan pin (F-10, carried over): the GUI spans well over 100
    // dart files today; if the walk drops below this floor, the guard is
    // broken (empty dir / wrong CWD), not green.
    expect(
      files.length,
      greaterThanOrEqualTo(100),
      reason:
          'TX-1 scan must cover all of lib/ minus lib/theme/: '
          '${files.length} files found — far fewer means the walk failed',
    );

    final offenders = <String>[];
    var scanned = 0;
    for (final file in files) {
      if (!file.existsSync()) continue;
      scanned++;
      final lines = file.readAsLinesSync();
      for (var i = 0; i < lines.length; i++) {
        if (lines[i].contains('Color(0x')) {
          offenders.add('${file.path}:${i + 1}: ${lines[i].trim()}');
        }
      }
    }
    expect(
      offenders,
      isEmpty,
      reason:
          'GUI-C3/R4 theme getter rule for ALL of lib/ minus lib/theme/ — '
          'scanned $scanned of ${files.length} files',
    );
  });

  // UX-2 (2026-12-28): the `Color(0x` literal scan above could not see raw
  // Material `Colors.<Name>` constants or `Color.fromARGB/fromRGBO(` calls;
  // only a partial feature-dir guard caught some `Colors.*`, leaving
  // lib/widgets, lib/core, lib/features/{chat,home,settings,tools} and the
  // rest unguarded (a live `Colors.redAccent` shipped in thread_selector).
  // This second whole-tree scan mirrors the UAC static pin
  // (test/qa/uac_static_criteria_test.dart, OPEN UX-2) exactly:
  //   * regex: `\bColors\.(?!transparent\b)[A-Za-z0-9_]+|Color\.from(?:ARGB|RGBO)\(`
  //   * `Colors.transparent` is allowed (render-sink sentinel, e.g. chat_input)
  //   * comment lines (`//` or `*`) are skipped, as in the pin
  //   * walk is all of lib/ minus lib/theme/ (palette token files live there
  //     and are covered by the theme tests instead)
  // The same >=100 file floor keeps a broken walk from passing vacuously.
  test('no raw Material Colors.* (except transparent) or Color.fromARGB/RGBO '
      'anywhere in lib/ except lib/theme/ (UX-2)', () {
    var pkg = Directory.current;
    for (var i = 0; i < 6; i++) {
      if (Directory('${pkg.path}${Platform.pathSeparator}lib').existsSync()) {
        break;
      }
      pkg = pkg.parent;
    }

    final libDir = Directory('${pkg.path}${Platform.pathSeparator}lib');
    expect(
      libDir.existsSync(),
      isTrue,
      reason: 'UX-2: lib/ must exist for the whole-tree scan',
    );

    final files = libDir
        .listSync(recursive: true, followLinks: false)
        .whereType<File>()
        .where(
          (f) =>
              f.path.endsWith('.dart') &&
              !f.path.contains(
                '${Platform.pathSeparator}lib'
                '${Platform.pathSeparator}theme'
                '${Platform.pathSeparator}',
              ),
        )
        .toList();

    expect(
      files.length,
      greaterThanOrEqualTo(100),
      reason:
          'UX-2 scan must cover all of lib/ minus lib/theme/: '
          '${files.length} files found — far fewer means the walk failed',
    );

    final raw = RegExp(
      r'\bColors\.(?!transparent\b)[A-Za-z0-9_]+|'
      r'Color\.from(?:ARGB|RGBO)\(',
    );
    bool isCommentLine(String line) {
      final trimmed = line.trimLeft();
      return trimmed.startsWith('//') || trimmed.startsWith('*');
    }

    final offenders = <String>[];
    var scanned = 0;
    for (final file in files) {
      if (!file.existsSync()) continue;
      scanned++;
      final lines = file.readAsLinesSync();
      for (var i = 0; i < lines.length; i++) {
        if (isCommentLine(lines[i])) continue;
        if (raw.hasMatch(lines[i])) {
          offenders.add('${file.path}:${i + 1}: ${lines[i].trim()}');
        }
      }
    }
    expect(
      offenders,
      isEmpty,
      reason:
          'UX-2 theme law for ALL of lib/ minus lib/theme/ — raw Material '
          'Colors.* / Color.fromARGB / Color.fromRGBO found (use AppPalette '
          'roles or CyberpunkColors getters; Colors.transparent is allowed); '
          'scanned $scanned of ${files.length} files:\n'
          '${offenders.join('\n')}',
    );
  });
}
