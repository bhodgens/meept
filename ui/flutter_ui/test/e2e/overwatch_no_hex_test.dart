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
}
