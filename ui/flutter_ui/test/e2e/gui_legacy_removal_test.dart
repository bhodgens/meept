// GUI test gate — plans/20261219-gui-rail-shell/00T-gui-test-gate.md
// (section 8, R7/Q1/Q5: the old shells are deleted, not kept).
//
// All three tests are RED today, which is the point:
//   * lib/main_layout_preview.dart imports all five layouts/layout_* files;
//   * lib/ has three `toptabs`/`sidebar` literals (core/router.dart:341,
//     providers/preferences_provider.dart:44,49;
//     features/settings/client_prefs_editor.dart was removed under FQ-9);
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

  // FQ-8 (2026-12-28, issue #501): `LoadingOrContent` was deleted — a tested
  // helper with zero production callers. Every class still exported by
  // lib/widgets/loading.dart must have at least one real call site under
  // lib/features/ (same rule as quotaDetailLines in the adversarial-review
  // pass), so the library cannot regress to a test-only dead widget.
  test('TestLoadingWidgetsHaveProductionCallers: every loading.dart class is '
      'used under lib/features (FQ-8)', () {
    final loading = File(
      '${libDir().path}${Platform.pathSeparator}widgets'
      '${Platform.pathSeparator}loading.dart',
    );
    expect(loading.existsSync(), isTrue);
    final names = RegExp(
      r'^class (\w+)',
      multiLine: true,
    ).allMatches(loading.readAsStringSync()).map((m) => m.group(1)!).toList();
    expect(names, isNotEmpty);
    expect(
      names,
      isNot(contains('LoadingOrContent')),
      reason: 'FQ-8: the dead LoadingOrContent widget must stay deleted',
    );

    final featureFiles = libDartFiles()
        .where((f) => f.path.startsWith('lib/features/'))
        .toList();
    expect(featureFiles, isNotEmpty);
    for (final name in names) {
      final pattern = RegExp('\\b${RegExp.escape(name)}\\b');
      final hasCallSite = featureFiles.any(
        (f) => f.lines.any(
          (line) => !line.trimLeft().startsWith('//') && pattern.hasMatch(line),
        ),
      );
      expect(
        hasCallSite,
        isTrue,
        reason: 'FQ-8: $name has no production call site under lib/features/',
      );
    }
  });

  // FQ-9 (2026-12-28, issue #502): every lib/features/settings/*.dart file
  // imported by a test must be transitively reachable from lib/main.dart or
  // lib/core/router.dart. The dead SettingsPanel/editors are deleted; a new
  // test-only settings surface fails here.
  test('TestSettingsTestImportsReachable: every settings file imported by '
      'tests is reachable from main/router (FQ-9)', () {
    final root = packageRoot().path;
    final sep = Platform.pathSeparator;
    final libFiles = libDartFiles();
    final all = libFiles.map((f) => f.path).toSet();
    final importLine = RegExp(
      r'''^\s*(?:import|export|part)\s+['"]([^'"]+)['"]''',
    );
    final edges = <String, Set<String>>{};
    for (final file in libFiles) {
      final out = <String>{};
      for (final line in file.lines) {
        final m = importLine.firstMatch(line);
        if (m == null) continue;
        final target = m.group(1)!;
        if (target.startsWith('dart:') || target.startsWith('package:')) {
          continue;
        }
        final base = Uri.directory(File('$root$sep${file.path}').parent.path);
        final resolved = Uri.file(
          base.resolve(target).toFilePath(),
        ).toFilePath();
        final rel = resolved.startsWith('$root$sep')
            ? resolved.substring(root.length + 1).replaceAll(sep, '/')
            : resolved.replaceAll(sep, '/');
        if (all.contains(rel)) out.add(rel);
      }
      edges[file.path] = out;
    }
    final reachable = <String>{};
    final worklist = <String>['lib/main.dart', 'lib/core/router.dart'];
    while (worklist.isNotEmpty) {
      final cur = worklist.removeLast();
      if (!reachable.add(cur)) continue;
      worklist.addAll(edges[cur] ?? const <String>{});
    }

    final testRoot = Directory('$root${sep}test');
    final settingsImport = RegExp(
      r'''package:meept_ui/features/settings/([A-Za-z0-9_]+\.dart)''',
    );
    final unreachable = <String>[];
    var scanned = 0;
    for (final entity in testRoot.listSync(recursive: true)) {
      if (entity is! File || !entity.path.endsWith('.dart')) continue;
      scanned++;
      final text = entity.readAsStringSync();
      for (final m in settingsImport.allMatches(text)) {
        final libPath = 'lib/features/settings/${m.group(1)}';
        if (!reachable.contains(libPath)) {
          unreachable.add(
            '${entity.path.substring(root.length + 1)} imports $libPath',
          );
        }
      }
    }
    expect(scanned, greaterThan(100), reason: 'test scan found too few files');
    expect(
      unreachable,
      isEmpty,
      reason:
          'FQ-9: tests import settings surfaces that no user can reach; '
          'delete the dead test or wire the surface into the router',
    );
  });
}
