// GUI test gate — plans/20261219-gui-rail-shell/00T-gui-test-gate.md
// (section 4).
//
// Pins GUI-C3 (R3): accents come from AppPalette roles only; the `info` role
// is BANNED in the new shell (it is #3399FF blue in `cyberpunk`, which the
// owner excluded); zero new hex literals in lib/.
//
// RED state: the seven shell files do not exist yet, so this scan has nothing
// to read and is registered SKIPPED (never green). Once leaf 01-01 et al
// create the files the scan goes live, and any `info` use or `0x` literal
// turns it RED. Absence is deliberately not a failure here — the shell/rail
// suites and the extended overwatch_no_hex guard already fail while the files
// are missing.
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

/// The seven new shell widget files, verbatim from master.md `## Architecture`
/// (NEW markers only — home_screen.dart and tab_content.dart are edits, not
/// new files, and are covered by the diff review).
const shellFiles = <String>[
  'lib/features/home/gui_shell.dart',
  'lib/features/home/widgets/gui_rail.dart',
  'lib/features/home/widgets/gui_topbar.dart',
  'lib/features/home/widgets/gui_footer.dart',
  'lib/features/home/widgets/session_column.dart',
  'lib/features/home/widgets/context_drawer.dart',
  'lib/features/home/widgets/change_card.dart',
];

/// Package root, resolved from the test CWD (flutter test runs from
/// ui/flutter_ui) with a walk-back loop, the same discovery idiom as
/// test/e2e/overwatch_no_hex_test.dart.
Directory packageRoot() {
  var dir = Directory.current;
  for (var i = 0; i < 6; i++) {
    if (Directory('${dir.path}${Platform.pathSeparator}lib').existsSync()) {
      return dir;
    }
    dir = dir.parent;
  }
  return Directory.current;
}

File fileAt(String relative) =>
    File('${packageRoot().path}${Platform.pathSeparator}$relative');

void main() {
  final hexLiteral = RegExp(r'0x[0-9A-Fa-f]{8}');
  final present = shellFiles.where((p) => fileAt(p).existsSync()).toList();
  final skipReason = present.isEmpty
      ? 'none of the seven shell files exist yet — leaf 01-01 creates them; '
            'this scan goes live with the first file'
      : null;

  test('TestNoInfoRoleInNewShell: no CyberpunkColors.info / AppPalette.info '
      'in the seven new shell files', () {
    final offenders = <String>[];
    for (final path in present) {
      final lines = fileAt(path).readAsLinesSync();
      for (var i = 0; i < lines.length; i++) {
        final line = lines[i];
        if (line.contains('CyberpunkColors.info') ||
            line.contains('AppPalette.info')) {
          offenders.add('$path:${i + 1}: ${line.trim()}');
        }
      }
    }

    expect(
      offenders,
      isEmpty,
      reason:
          'GUI-C3: the info role is banned in the new shell (it is '
          '#3399FF blue in cyberpunk) — tool traces and informational marks '
          'use secondary instead. Scanned ${present.length} of '
          '${shellFiles.length} files',
    );
  }, skip: skipReason);

  test('TestNoHexInNewFiles: zero 0xNNNNNNNN literals in the seven new shell '
      'files', () {
    final offenders = <String>[];
    for (final path in present) {
      final lines = fileAt(path).readAsLinesSync();
      for (var i = 0; i < lines.length; i++) {
        if (hexLiteral.hasMatch(lines[i])) {
          offenders.add('$path:${i + 1}: ${lines[i].trim()}');
        }
      }
    }

    expect(
      offenders,
      isEmpty,
      reason:
          'GUI-C3: theme comes from CyberpunkColors/AppPalette getters '
          'only — no literal colors in the shell',
    );
  }, skip: skipReason);
}
