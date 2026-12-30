// Palette-repaint law: pins the three invariants that make a palette variant
// change repaint the WHOLE app, so the "only some elements change" bug cannot
// come back through a later edit.
//
// The runtime proof lives in test/theme/palette_live_repaint_test.dart. This
// file is the static half: it reads lib/ and fails on the shapes that silently
// reintroduce a stale colour.
//
//   1. NO `const` instance of a colour-bearing widget. A const widget is
//      canonicalised, so `Element.updateChild` skips it when its parent
//      rebuilds (`child.widget == newWidget`): the instance keeps the colour it
//      read from the palette the first time it was built and can NEVER repaint.
//      Measured (test/theme/palette_live_repaint_test.dart report, RED B): a
//      `const LoadingNote` inside a page that rebuilds in place stays on
//      #2A2A2A while its non-const sibling moves to the new variant's role.
//      Removing `const` is what lets it follow the palette.
//
//   2. ONE MaterialApp, built by [PaletteApp]. The MaterialApp element is the
//      outer half of the rebuild (it covers the hosts mounted above the
//      navigator). A second `MaterialApp` built anywhere else would carry its
//      own theme and re-create the split this fix removes.
//
//   3. ONE writer of the static forwarding layer: `CyberpunkColors.setActive`.
//      Both halves of the palette state (provider + observable static) are
//      written by `activatePaletteName`; a second writer is how the two drift
//      apart.
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

/// Package root, walked back from the test CWD (flutter test runs from
/// ui/flutter_ui), the same discovery idiom as the other law tests.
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

List<String> libFiles() {
  final root = Directory('${packageRoot().path}${Platform.pathSeparator}lib');
  return root
      .listSync(recursive: true)
      .whereType<File>()
      .where((f) => f.path.endsWith('.dart'))
      .map((f) => f.path)
      .toList()
    ..sort();
}

String relative(String absolutePath) => absolutePath
    .split('${Platform.pathSeparator}lib${Platform.pathSeparator}')
    .last;

/// `(name, bodyStart, bodyEnd)` for every class declaration in [source].
List<(String, int, int)> classBodies(String source) {
  final out = <(String, int, int)>[];
  for (final m in RegExp(r'^class (\w+)', multiLine: true).allMatches(source)) {
    final name = m.group(1)!;
    final open = source.indexOf('{', m.end);
    if (open < 0) continue;
    var depth = 0;
    for (var i = open; i < source.length; i++) {
      if (source[i] == '{') depth++;
      if (source[i] == '}') {
        depth--;
        if (depth == 0) {
          out.add((name, open, i));
          break;
        }
      }
    }
  }
  return out;
}

/// Class names whose build/paint reads a palette colour through the static
/// forwarding layer — the widgets a `const` instance would freeze.
Set<String> colourBearingClasses(Map<String, String> sources) {
  final names = <String>{};
  for (final source in sources.values) {
    if (!source.contains('CyberpunkColors.')) continue;
    for (final (name, start, end) in classBodies(source)) {
      if (source.substring(start, end).contains('CyberpunkColors.')) {
        names.add(name);
      }
    }
  }
  return names;
}

/// Nesting depth of `{`/`}` between [from] and [at].
int depthAt(String source, int from, int at) {
  var depth = 0;
  for (var i = from; i < at; i++) {
    if (source[i] == '}') depth--;
    if (source[i] == '{') depth++;
  }
  return depth;
}

void main() {
  final sources = {
    for (final path in libFiles())
      relative(path): File(path).readAsStringSync(),
  };
  final colourClasses = colourBearingClasses(sources);

  test('palette law: no const instance of a colour-bearing widget in lib/', () {
    final offenders = <String>[];
    for (final entry in sources.entries) {
      final source = entry.value;
      final bodies = classBodies(source);
      for (final m in RegExp(r'\bconst\s+(\w+)\s*\(').allMatches(source)) {
        final name = m.group(1)!;
        if (!colourClasses.contains(name)) continue;
        // A constructor DECLARATION is fine (and wanted): only instances of a
        // colour widget are frozen by canonicalisation.
        final declaring = bodies.where(
          (b) => b.$1 == name && b.$2 < m.start && m.start < b.$3,
        );
        if (declaring.isNotEmpty &&
            depthAt(source, declaring.first.$2, m.start) <= 1) {
          continue;
        }
        final line = source.substring(0, m.start).split('\n').length;
        offenders.add('lib/${entry.key}:$line: const $name(…)');
      }
    }
    expect(
      offenders,
      isEmpty,
      reason:
          'A const instance of a widget that reads CyberpunkColors.* is '
          'canonicalised, so the framework skips it whenever its parent '
          'rebuilds and it keeps the palette it was first built with. Drop the '
          '`const` (and the `// ignore: prefer_const_constructors` line goes '
          'with it). Offenders:\n${offenders.join('\n')}',
    );
  });

  test('palette law: MaterialApp is built only by PaletteApp', () {
    final offenders = <String>[];
    for (final entry in sources.entries) {
      if (entry.key == 'theme/palette_app.dart') continue;
      final matches = RegExp(
        r'MaterialApp(\.router)?\(',
      ).allMatches(entry.value);
      for (final m in matches) {
        final line = entry.value.substring(0, m.start).split('\n').length;
        offenders.add('lib/${entry.key}:$line: ${m.group(0)}');
      }
    }
    expect(
      offenders,
      isEmpty,
      reason:
          'PaletteApp owns the MaterialApp so the palette rebuild rule has one '
          'implementation (the desktop and web entry points both mount it). '
          'A second MaterialApp carries its own theme and reintroduces the '
          'half-repainted app. Offenders:\n${offenders.join('\n')}',
    );
  });

  test('palette law: CyberpunkColors.setActive has exactly one writer', () {
    const owner = 'theme/palette_provider.dart';
    final offenders = <String>[];
    for (final entry in sources.entries) {
      if (entry.key == owner) continue;
      final matches = RegExp(
        r'CyberpunkColors\.setActive\(',
      ).allMatches(entry.value);
      for (final m in matches) {
        final line = entry.value.substring(0, m.start).split('\n').length;
        offenders.add('lib/${entry.key}:$line');
      }
    }
    expect(
      offenders,
      isEmpty,
      reason:
          'The palette has two readers (the provider and the observable static '
          'layer) and one writer: activatePaletteName in lib/$owner. A second '
          'writer is how the theme and the direct colour reads drift apart. '
          'Offenders:\n${offenders.join('\n')}',
    );
  });

  test('palette law: every route page content is palette-live', () {
    final router = sources['core/router.dart'];
    expect(router, isNotNull, reason: 'router.dart moved? update this law');
    // Every page root in the router must go through the palette-live wrapper.
    final barePages = RegExp(r'(?<!palette)NoTransitionPage(<?[^>]*>)?\s*\(')
        .allMatches(router!)
        .where(
          (m) => !router
              .substring(m.start > 60 ? m.start - 60 : 0, m.start)
              .contains('Page<void> palettePage('),
        )
        .map((m) => router.substring(0, m.start).split('\n').length)
        .toList();
    expect(
      barePages,
      isEmpty,
      reason:
          'A route built with a bare NoTransitionPage is not wrapped in '
          'PaletteLiveHost, so its page content keeps the old palette. Use '
          'palettePage(child: …) (or wrap the child in PaletteLiveHost). '
          'Lines: $barePages',
    );
  });
}
