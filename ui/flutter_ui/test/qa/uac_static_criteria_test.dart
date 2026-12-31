// UAC 2026-12-28 static criteria pins.
//
// These tests record missing UAC criteria from the 2026-12-28 GUI audit:
//   - theme law must cover raw Material Colors.* across all of lib/ (UX-2),
//   - injected-content render sinks must stay inert (S-01/T7),
//   - every palette page route must resolve through the tool route maps (FQ-5).
//
// Open findings may be RED until the fix wave lands. Do not weaken a pin to
// make it pass; the reason text names the finding id and report.
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:meept_ui/core/router.dart' show buildRouter;
import 'package:meept_ui/features/home/tools_dropdown.dart';
import 'package:meept_ui/features/home/widgets/palette_dialog.dart';

Directory _pkgRoot() {
  var dir = Directory.current;
  for (var i = 0; i < 8; i++) {
    if (Directory('${dir.path}${Platform.pathSeparator}lib').existsSync()) {
      return dir;
    }
    dir = dir.parent;
  }
  throw StateError('package root not found from ${Directory.current.path}');
}

Iterable<File> _libDartFiles() {
  final lib = Directory('${_pkgRoot().path}${Platform.pathSeparator}lib');
  return lib
      .listSync(recursive: true, followLinks: false)
      .whereType<File>()
      .where((f) => f.path.endsWith('.dart'));
}

bool _isCommentLine(String line) {
  final trimmed = line.trimLeft();
  return trimmed.startsWith('//') || trimmed.startsWith('*');
}

void main() {
  test('theme law: no raw Material Colors.* (except transparent) or '
      'Color.fromARGB/RGBO outside lib/theme (OPEN UX-2)', () {
    final themeDir =
        '${Platform.pathSeparator}lib${Platform.pathSeparator}theme'
        '${Platform.pathSeparator}';
    final raw = RegExp(
      r'\bColors\.(?!transparent\b)[A-Za-z0-9_]+|'
      r'Color\.from(?:ARGB|RGBO)\(',
    );
    final offenders = <String>[];
    var scanned = 0;
    for (final file in _libDartFiles()) {
      if (file.path.contains(themeDir)) continue;
      scanned++;
      final lines = file.readAsLinesSync();
      for (var i = 0; i < lines.length; i++) {
        if (_isCommentLine(lines[i])) continue;
        if (raw.hasMatch(lines[i])) {
          final rel = file.path.substring(_pkgRoot().path.length + 1);
          offenders.add('$rel:${i + 1}: ${lines[i].trim()}');
        }
      }
    }
    expect(scanned, greaterThanOrEqualTo(100));
    expect(
      offenders,
      isEmpty,
      reason:
          'OPEN UX-2: the whole-tree theme guard only checks Color(0x; '
          'raw Material Colors.* still escape it. Offenders:\n'
          '${offenders.join('\n')}',
    );
  });

  test('injected-content render sinks stay inert and every MarkdownBody has '
      'an imageBuilder (S-01/T7)', () {
    final forbidden = RegExp(
      r'\bHtml\(|\bWebView\b|package:url_launcher|'
      r'\bImage\.network\(|\bNetworkImage\(|\bImage\.file\(',
    );
    final offenders = <String>[];
    var markdownFiles = 0;
    for (final file in _libDartFiles()) {
      final lines = file.readAsLinesSync();
      final content = lines.join('\n');
      if (content.contains('MarkdownBody(')) {
        markdownFiles++;
        expect(
          content.contains('imageBuilder:'),
          isTrue,
          reason:
              'every MarkdownBody must pass an inert imageBuilder '
              '(finding C1/UX render-sink guard): ${file.path}',
        );
      }
      for (var i = 0; i < lines.length; i++) {
        if (_isCommentLine(lines[i])) continue;
        if (forbidden.hasMatch(lines[i])) {
          final rel = file.path.substring(_pkgRoot().path.length + 1);
          offenders.add('$rel:${i + 1}: ${lines[i].trim()}');
        }
      }
    }
    expect(markdownFiles, greaterThan(0), reason: 'scan must not be vacuous');
    expect(
      offenders,
      isEmpty,
      reason: 'forbidden render sinks:\n${offenders.join('\n')}',
    );
  });

  test(
    'every tool directory route resolves through toolRoutePaths (baseline)',
    () {
      final unresolved = kToolEntries
          .where((entry) => !toolRoutePaths.values.contains(entry.route))
          .map((entry) => '${entry.id} -> ${entry.route}')
          .toList();
      expect(unresolved, isEmpty);
    },
  );

  test('every palette page route target is registered in the router '
      '(OPEN FQ-5)', () {
    // AMENDED 2026-12-30 (duplicate-surface retirement): a palette page row may
    // now target a non-tool home - `memory review` opens the overwatch
    // attention queue - so the pin is "the target is a REGISTERED route", not
    // "the target is a tools-directory route". A target that only exists in a
    // paragraph of prose still fails here.
    final router = buildRouter(initialLocation: '/');
    addTearDown(router.dispose);
    final paths = router.configuration.routes
        .whereType<GoRoute>()
        .map((route) => route.path)
        .toSet();
    final missing = <String>[];
    for (final entry in palettePageRoutes.entries) {
      if (!paths.contains(entry.value) &&
          !toolRoutePaths.values.contains(entry.value)) {
        missing.add('${entry.key} -> ${entry.value}');
      }
    }
    expect(
      missing,
      isEmpty,
      reason:
          'OPEN FQ-5: palette page routes missing from the router: '
          '${missing.join(', ')}',
    );
  });
}
