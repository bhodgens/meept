// GUI test gate — plans/20261219-gui-rail-shell/00T-gui-test-gate.md
// (section 8, R7/Q1/Q5: the old shells are deleted, not kept).
//
// All three tests are RED today, which is the point:
//   * lib/main_layout_preview.dart imports all five layouts/layout_* files;
//   * lib/ has three `toptabs`/`sidebar` literals (core/router.dart:341,
//     providers/preferences_provider.dart:44,49,
//     features/settings/client_prefs_editor.dart:44);
//   * lib/features/home/sidebar_home_screen.dart exists.
// Leaf 01-04 (legacy removal) turns them GREEN.
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

/// Package root, resolved from the test CWD with a walk-back loop (same idiom
/// as test/e2e/overwatch_no_hex_test.dart).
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

Directory libDir() =>
    Directory('${packageRoot().path}${Platform.pathSeparator}lib');

/// Every .dart file under lib/, recursively, path-relative to the package
/// root so failure messages stay short.
List<({String path, List<String> lines})> libDartFiles() {
  final root = packageRoot().path;
  final out = <({String path, List<String> lines})>[];
  for (final entity in libDir().listSync(recursive: true, followLinks: false)) {
    if (entity is! File || !entity.path.endsWith('.dart')) continue;
    out.add((
      path: entity.path.replaceFirst('$root${Platform.pathSeparator}', ''),
      lines: entity.readAsLinesSync(),
    ));
  }
  out.sort((a, b) => a.path.compareTo(b.path));
  return out;
}

void main() {
  final previewPattern = RegExp(r'main_layout_preview|layouts/layout_');
  final importLine = RegExp(r'^\s*(import|export|part)\b');
  final layoutPrefPattern = RegExp(r"'toptabs'|'sidebar'");

  test('TestNoLayoutPreviewImports: nothing under lib/ imports the deleted '
      'layout preview or a layouts/layout_* file', () {
    final files = libDartFiles();
    expect(
      files,
      isNotEmpty,
      reason: 'lib/ scan found no dart files — wrong working directory',
    );

    final offenders = <String>[];
    for (final file in files) {
      for (var i = 0; i < file.lines.length; i++) {
        final line = file.lines[i];
        if (!importLine.hasMatch(line)) continue;
        if (previewPattern.hasMatch(line)) {
          offenders.add('${file.path}:${i + 1}: ${line.trim()}');
        }
      }
    }

    expect(
      offenders,
      isEmpty,
      reason:
          'Q5: variant A is the only shell — the layout preview and the '
          'five layouts/layout_* files are deleted in 01-04',
    );
  });

  test('TestNoGuiLayoutPref: the toptabs/sidebar layout preference literals '
      'are gone from lib/', () {
    final offenders = <String>[];
    for (final file in libDartFiles()) {
      for (var i = 0; i < file.lines.length; i++) {
        if (layoutPrefPattern.hasMatch(file.lines[i])) {
          offenders.add('${file.path}:${i + 1}: ${file.lines[i].trim()}');
        }
      }
    }

    expect(
      offenders,
      isEmpty,
      reason:
          "Q1/Q5: the one-shell world has no 'toptabs' / 'sidebar' "
          'layout switch — the pref, its notifier and the settings dropdown '
          'choice are removed in 01-04',
    );
  });

  test('TestNoSidebarShell: sidebar_home_screen.dart no longer exists', () {
    final sidebar = File(
      '${libDir().path}${Platform.pathSeparator}features'
      '${Platform.pathSeparator}home${Platform.pathSeparator}'
      'sidebar_home_screen.dart',
    );
    expect(
      sidebar.existsSync(),
      isFalse,
      reason:
          'Q1: the session list is preserved as the new session column; '
          'the sidebar shell file itself is deleted',
    );
  });
}
