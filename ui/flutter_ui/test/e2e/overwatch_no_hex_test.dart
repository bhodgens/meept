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
  // is extended to the shell so ONE scan covers it. Extended further on
  // 2026-12-25 (audit finding F-10): instead of a hard-coded file list —
  // which silently skipped new/renamed shell files — the scan now walks
  // ALL *.dart files under lib/features/home/ plus the chat composer/view
  // files. A minimum-count assertion keeps a shrinking scan (empty dir,
  // wrong CWD) failing loudly rather than passing vacuously. The assertions
  // above are untouched.
  const chatComposerFiles = <String>[
    'lib/features/chat/chat_input.dart',
    'lib/features/chat/chat_view.dart',
    'lib/features/chat/chat_message_bubble.dart',
    'lib/features/chat/chat_message_list.dart',
  ];

  test('no literal Color(0x hex values in the gui shell', () {
    // Same walk-up discovery as featureDir() above.
    var pkg = Directory.current;
    for (var i = 0; i < 6; i++) {
      if (Directory('${pkg.path}${Platform.pathSeparator}lib').existsSync()) {
        break;
      }
      pkg = pkg.parent;
    }

    final homeDir = Directory(
      '${pkg.path}${Platform.pathSeparator}lib'
      '${Platform.pathSeparator}features'
      '${Platform.pathSeparator}home',
    );
    expect(
      homeDir.existsSync(),
      isTrue,
      reason:
          'GUI-C3: lib/features/home/ must exist for the shell scan; '
          'the walk found nothing, so the guard would pass vacuously',
    );

    final files = <File>{
      // Directory walk: every *.dart file under home/, recursively, so a new
      // shell file cannot escape the guard by not being on a list.
      ...homeDir
          .listSync(recursive: true, followLinks: false)
          .whereType<File>(),
      // Plus the chat composer/view files (architecture table, master.md).
      ...chatComposerFiles.map(
        (relative) => File(
          '${pkg.path}${Platform.pathSeparator}'
          '${relative.replaceAll('/', Platform.pathSeparator)}',
        ),
      ),
    };

    // Shrinking-scan pin (F-10): if the walk drops below the files the shell
    // is known to span, the guard is broken, not green.
    expect(
      files.length,
      greaterThanOrEqualTo(15),
      reason:
          'GUI-C3 scan must cover the shell: ${files.length} files found '
          '(walked lib/features/home/ recursively + ${chatComposerFiles.length} '
          'chat composer files) — far fewer means the walk failed',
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
          'GUI-C3/R3: theme getters only in the rail shell — scanned '
          '$scanned of ${files.length} shell files',
    );
  });
}
