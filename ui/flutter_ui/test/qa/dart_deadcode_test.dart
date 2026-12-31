// Dart deadcode gate: fail on a public declaration nothing outside its own
// file can name, whose declaring file nothing in the tree imports.
//
// WHY (the class of bug this closes)
// ----------------------------------
// Three Flutter panels - `branches_panel.dart`, `changes_panel.dart`,
// `memory_review_panel.dart` - became fully unreferenced from `lib/` and
// nothing failed. The repo's deadcode gate is Go-only
// (`.githooks/pre-commit-deadcode`, golang.org/x/tools/cmd/deadcode +
// baselines), and `dart analyze` does not report an unused public class:
// a public class is part of the package's API surface, so the analyzer stays
// quiet. An orphaned widget is therefore invisible until somebody greps by
// hand.
//
// WHAT IS COUNTED
// ---------------
// 1. Walk every `lib/**/*.dart` file and parse its TOP-LEVEL declarations of
//    `class`, `enum`, `mixin`, `extension` and `typedef` that are PUBLIC (no
//    leading underscore). Source scan, not `dart:mirrors` (unavailable under
//    `flutter test`; precedent: `test/services/sdk_fake_surface_test.dart`,
//    which parses `SdkApiClient` the same way).
// 2. For each symbol count REFERENTS - word-boundary identifier matches of
//    its name - across `lib/` AND `test/`, EXCLUDING the declaring file
//    itself (a declaration and its own in-file plumbing are not usage).
//    Comments and string literals do not count as referents: a symbol named
//    only in a doc comment or a `'...'` message is dead code with an
//    epitaph (this is exactly how `lib/services/skills_service.dart` died -
//    its only mention in the tree is a comment in `chat_input.dart`).
// 3. A symbol with zero such referents is an ORPHAN CANDIDATE.
//
// WHY AN ORPHAN CANDIDATE ALSO HAS TO BE UN-IMPORTED TO FAIL
// ---------------------------------------------------------
// The raw candidate rule alone flags 71 of 430 public declarations on this
// tree, and 69 of those are live: a public helper/State/Notifier declared
// and consumed entirely inside its own file (`PlatformService`,
// `SessionFilter`, `RenderingPrefs`, ...). That is encapsulation inside a
// file some other file imports, not dead code, and force-allowing 69 live
// symbols is precisely how a reviewed allowlist stops meaning anything.
//
// So the failing rule is the reachability one behind it: if NOTHING imports
// the declaring file, no code path can construct the class, and every
// public declaration in it is dead. Candidates inside an imported file are
// reported as informational (`file-local`) and never gate. This is the shape
// the three deleted panels had: an unimported file full of public widgets.
// The census that introduced this gate found exactly one such file - the two
// declarations in `lib/services/skills_service.dart` - parked them in the
// allowlist, and they have since been deleted with the file, so the rule now
// leaves zero orphans on this tree.
//
// WHAT IS NEVER FLAGGED
// ---------------------
//   * `lib/main.dart` - the entry point (it declares the app root widget and
//     the framework-contract `WindowListener`; `main()` is a root).
//   * generated sources: `*.g.dart`, `*.freezed.dart`, `*.mocks.dart`,
//     `*.chopper.dart`, anything under a `generated/` directory.
//   * any symbol named in `test/qa/dart_deadcode_allowlist.txt`. Every line
//     there is `Symbol  # reason`; a reasonless line fails this file (the
//     allowlist is a ledger, not a dumping ground), and an entry whose
//     symbol is no longer an orphan fails too (no stale entries).
//
// The scan is source-only: no build, no codegen, no analyzer. It reads the
// same ~470 files once and is deterministic.

import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

/// Declaring-file roots scanned for public declarations.
const String _libDir = 'lib';

/// Referent roots (LIB + the `test/` tree): a name used anywhere in them is
/// wired. The walk itself is `_dartFiles()` over both roots in
/// `_PackageIndex.load`.
const String _allowlistPath = 'test/qa/dart_deadcode_allowlist.txt';

/// Entry point. Nothing in it is a deadcode candidate: `main()` is a root and
/// the widgets it declares are reached by `runApp`, not by name.
const String _entryPointPath = 'lib/main.dart';

/// Generated sources never declare a candidate - they are produced by
/// build_runner and are not hand-edited.
const List<String> _generatedSuffixes = <String>[
  '.g.dart',
  '.freezed.dart',
  '.mocks.dart',
  '.chopper.dart',
];

/// Generated directories, matched against the slash-prefixed path.
const List<String> _generatedDirs = <String>['/generated/'];

/// Top-level declaration header: optional modifiers/`mixin`, then the kind,
/// then the name. `dart format` puts top-level declarations at column 0, and
/// Dart has no nested type declarations, so an unindented match is the
/// top-level one.
final RegExp _declarationLine = RegExp(
  r'^(?:(?:abstract|base|final|sealed|interface|mixin)\s+)*'
  r'(class|enum|mixin|extension|typedef)\s+([A-Za-z_]\w*)',
);

/// Identifier token (word boundary included by construction).
final RegExp _identifier = RegExp(r'[A-Za-z_]\w*');

/// A whole `import`/`export`/`part` statement, `;`-terminated. `[^;]` crosses
/// newlines, which is what a conditional-import statement needs:
///   import 'voice_audio_stub.dart'
///       if (dart.library.js_interop) 'voice_audio_browser.dart';
final RegExp _directiveStatement = RegExp(
  r'''^\s*(?:import|export|part)\s+[^;]*;''',
  multiLine: true,
);

/// Every quoted `.dart` target inside one directive statement. A conditional
/// import carries one target per condition, and the DEFAULT target is not the
/// one the web build compiles - missing these made the pure-web audio
/// implementation look orphaned.
final RegExp _quotedDartTarget = RegExp(r'''['"]([^'"]+\.dart)['"]''');

/// `part of` target (part files inherit their library's importers).
final RegExp _partOfDirective = RegExp(r'''^\s*part\s+of\s+['"]([^'"]+)['"]''');

/// One public top-level declaration found by the scan.
class _Declaration {
  const _Declaration(this.name, this.path, this.line, this.kind);

  final String name;
  final String path;
  final int line;
  final String kind;

  String get site => '$path:$line: $name ($kind)';
}

/// One reviewed allowlist line.
class _AllowEntry {
  const _AllowEntry(this.symbol, this.reason, this.line);

  final String symbol;
  final String reason;
  final int line;
}

/// Walks up from the current directory to the package root (the directory
/// holding `lib/`). Same lookup as `test/qa/structural_guards_test.dart` so
/// the gate runs from the package root or a nested cwd.
Directory _packageRoot() {
  var dir = Directory.current;
  for (var i = 0; i < 8; i++) {
    if (Directory('${dir.path}${Platform.pathSeparator}lib').existsSync()) {
      return dir;
    }
    if (dir.parent.path == dir.path) break;
    dir = dir.parent;
  }
  throw StateError(
    'Cannot find the package root (lib/) from ${Directory.current.path}.',
  );
}

/// Every `.dart` file under [root], sorted, skipping tool/build output.
List<File> _dartFiles(Directory root) {
  if (!root.existsSync()) return const <File>[];
  final files = <File>[];
  for (final entity in root.listSync(recursive: true, followLinks: false)) {
    if (entity is! File || !entity.path.endsWith('.dart')) continue;
    final path = entity.path.replaceAll(Platform.pathSeparator, '/');
    if (path.contains('/.dart_tool/') || path.contains('/build/')) continue;
    files.add(entity);
  }
  files.sort((a, b) => a.path.compareTo(b.path));
  return files;
}

/// Returns [source] with comments removed and string literals (their text)
/// replaced by spaces, keeping newlines and the CODE inside `${...}` /
/// `$identifier` interpolations.
///
/// This is the "live code only" view the referent count runs over: a name in
/// a `//` comment, a `/* */` block or a `'...'` literal is not a reference.
/// Interpolation bodies are real code and are kept - discarding them would
/// turn a used class into a false orphan, the one error this gate must not
/// make.
String _stripToCode(String source) {
  final out = StringBuffer();
  var i = 0;
  final n = source.length;

  String charAt(int index) => index < n ? source[index] : '';

  while (i < n) {
    final c = source[i];
    final next = charAt(i + 1);

    // Line comment: drop through end of line (the newline itself is kept).
    if (c == '/' && next == '/') {
      while (i < n && source[i] != '\n') {
        i++;
      }
      continue;
    }

    // Block comment: drop, keeping newlines so line numbers stay aligned.
    // Dart block comments nest.
    if (c == '/' && next == '*') {
      var depth = 1;
      i += 2;
      while (i < n && depth > 0) {
        if (source[i] == '/' && charAt(i + 1) == '*') {
          depth++;
          i += 2;
        } else if (source[i] == '*' && charAt(i + 1) == '/') {
          depth--;
          i += 2;
        } else {
          if (source[i] == '\n') out.write('\n');
          i++;
        }
      }
      continue;
    }

    // Raw string prefix: r'...' / r"..." - no escapes, no interpolation.
    var raw = false;
    var quote = c;
    if (c == 'r' && (next == "'" || next == '"') && i + 1 < n) {
      raw = true;
      i++;
      quote = source[i];
    }

    if (quote == "'" || quote == '"') {
      final triple = source.startsWith(quote * 3, i);
      final delimiter = triple ? quote * 3 : quote;
      i += delimiter.length;
      while (i < n) {
        if (!raw && source[i] == r'\') {
          i += 2;
          continue;
        }
        if (source.startsWith(delimiter, i)) {
          i += delimiter.length;
          break;
        }
        if (!raw && source[i] == r'$' && i + 1 < n) {
          if (source[i + 1] == '{') {
            // Keep the interpolation body as code.
            var depth = 1;
            var j = i + 2;
            final start = j;
            while (j < n && depth > 0) {
              if (source[j] == '{') {
                depth++;
              } else if (source[j] == '}') {
                depth--;
              }
              j++;
            }
            out
              ..write(' ')
              ..write(_stripToCode(source.substring(start, j - 1)))
              ..write(' ');
            i = j;
            continue;
          }
          final match = _identifier.matchAsPrefix(source, i + 1);
          if (match != null) {
            out
              ..write(' ')
              ..write(match.group(0))
              ..write(' ');
            i = match.end;
            continue;
          }
        }
        if (!triple && source[i] == '\n') {
          // Unterminated single-line literal (malformed source): bail out of
          // the literal rather than swallow the rest of the file.
          break;
        }
        i++;
      }
      continue;
    }

    out.write(c);
    i++;
  }

  return out.toString();
}

/// Parses public top-level type declarations out of already-stripped [code].
List<_Declaration> _parseDeclarations(String path, String code) {
  final found = <_Declaration>[];
  final lines = code.split('\n');
  for (var index = 0; index < lines.length; index++) {
    final match = _declarationLine.firstMatch(lines[index]);
    if (match == null) continue;
    final kind = match.group(1)!;
    var name = match.group(2)!;
    // `extension type Foo(int x)` - the name is the token after `type`.
    if (kind == 'extension' && name == 'type') {
      final rest = lines[index].substring(match.end);
      final inner = _identifier.firstMatch(rest);
      if (inner == null) continue;
      name = inner.group(0)!;
    }
    // `extension on Foo` is an unnamed extension: nothing to look up.
    if (name == 'on' || name == 'type') continue;
    // Private declarations are not API surface and are not this gate's job.
    if (name.startsWith('_')) continue;
    found.add(_Declaration(name, path, index + 1, kind));
  }
  return found;
}

/// Reviewed allowlist: `Symbol  # reason`, one per line, `#` comment lines and
/// blank lines ignored.
List<_AllowEntry> _parseAllowlist(String text) {
  final entries = <_AllowEntry>[];
  final lines = text.split('\n');
  for (var index = 0; index < lines.length; index++) {
    final raw = lines[index];
    final trimmed = raw.trim();
    if (trimmed.isEmpty || trimmed.startsWith('#')) continue;
    final match = RegExp(r'^(\S+)\s*#\s*(\S.*)$').firstMatch(trimmed);
    if (match == null) {
      throw FormatException(
        'reasonless allowlist line ${index + 1}: "$raw" '
        '(every entry needs "Symbol  # reason")',
      );
    }
    entries.add(
      _AllowEntry(match.group(1)!, match.group(2)!.trim(), index + 1),
    );
  }
  return entries;
}

/// True when [path] never declares a deadcode candidate: the entry point,
/// build_runner output, and anything under a generated directory.
bool _isSkippedDeclaringFile(String path) {
  if (path == _entryPointPath) return true;
  for (final suffix in _generatedSuffixes) {
    if (path.endsWith(suffix)) return true;
  }
  for (final dir in _generatedDirs) {
    if ('/$path'.contains(dir)) return true;
  }
  return false;
}

/// The whole-package source index: stripped code per file, declaration
/// candidates, and the import graph the reachability verdict needs.
class _PackageIndex {
  _PackageIndex._(this.root, this.code, this.importers, this.partLibrary);

  /// Builds the index from the tree under [root].
  factory _PackageIndex.load(Directory root) {
    final sep = Platform.pathSeparator;
    final paths = <String, File>{};
    for (final file in _dartFiles(Directory('${root.path}${sep}lib'))) {
      paths[_relative(root, file)] = file;
    }
    for (final file in _dartFiles(Directory('${root.path}${sep}test'))) {
      paths[_relative(root, file)] = file;
    }

    final code = <String, String>{};
    final importers = <String, Set<String>>{};
    final partLibrary = <String, String>{};

    for (final entry in paths.entries) {
      final path = entry.key;
      final source = entry.value.readAsStringSync();
      code[path] = _stripToCode(source);

      // Directives are read from the RAW source: stripToCode drops the quoted
      // target along with the literal, and an `// import ...` line never
      // matches (the regex anchors on the keyword at line start), so a
      // commented-out import cannot make a dead file look imported.
      final partOf = _partOfDirective.firstMatch(source);
      if (partOf != null) {
        final library = _resolve(path, partOf.group(1)!, paths);
        if (library != null) partLibrary[path] = library;
      }

      for (final statement in _directiveStatement.allMatches(source)) {
        final text = statement.group(0)!;
        if (text.trimLeft().startsWith('part of')) continue;
        for (final target in _quotedDartTarget.allMatches(text)) {
          final resolved = _resolve(path, target.group(1)!, paths);
          if (resolved == null) continue; // package: / external target
          if (resolved == path) continue;
          (importers[resolved] ??= <String>{}).add(path);
        }
      }
    }

    return _PackageIndex._(root, code, importers, partLibrary);
  }

  final Directory root;
  final Map<String, String> code;
  final Map<String, Set<String>> importers;
  final Map<String, String> partLibrary;

  /// Package-relative path ('lib/features/x.dart') of [file].
  static String _relative(Directory root, File file) {
    final rootPath = root.path.replaceAll('\\', '/');
    final filePath = file.path.replaceAll('\\', '/');
    return filePath.startsWith('$rootPath/')
        ? filePath.substring(rootPath.length + 1)
        : filePath;
  }

  /// Resolves a relative import [target] from [from] against the index.
  static String? _resolve(String from, String target, Map<String, File> paths) {
    if (target.startsWith('package:') || target.startsWith('dart:')) {
      return null;
    }
    final base = from.contains('/')
        ? from.substring(0, from.lastIndexOf('/'))
        : '';
    final segments = <String>[...base.split('/'), ...target.split('/')];
    final resolved = <String>[];
    for (final segment in segments) {
      if (segment.isEmpty || segment == '.') continue;
      if (segment == '..') {
        if (resolved.isNotEmpty) resolved.removeLast();
        continue;
      }
      resolved.add(segment);
    }
    final path = resolved.join('/');
    return paths.containsKey(path) ? path : null;
  }

  /// Every public top-level declaration in the scanned `lib/` sources.
  List<_Declaration> declarations() {
    final found = <_Declaration>[];
    for (final entry in code.entries) {
      final path = entry.key;
      if (!path.startsWith('$_libDir/')) continue;
      if (_isSkippedDeclaringFile(path)) continue;
      found.addAll(_parseDeclarations(path, entry.value));
    }
    found.sort(
      (a, b) => a.path != b.path
          ? a.path.compareTo(b.path)
          : a.line.compareTo(b.line),
    );
    return found;
  }

  /// Files that import (or export, or `part`) [path]. A `part of` file
  /// inherits its library's importers.
  Set<String> importersOf(String path) {
    final library = partLibrary[path];
    if (library == null) return importers[path] ?? const <String>{};
    return <String>{...?importers[path], ...?importers[library]};
  }

  /// Referents of each candidate name outside its declaring file(s).
  ///
  /// One pass over every file's stripped code: identifier tokens are counted
  /// per file, so the whole-tree scan stays linear rather than
  /// symbol-by-symbol over 470 files.
  Map<String, int> externalReferents(Iterable<_Declaration> candidates) {
    final byName = <String, Set<String>>{};
    for (final declaration in candidates) {
      (byName[declaration.name] ??= <String>{}).add(declaration.path);
    }
    final total = <String, int>{};
    final own = <String, int>{};
    for (final entry in code.entries) {
      for (final match in _identifier.allMatches(entry.value)) {
        final token = match.group(0)!;
        final declaring = byName[token];
        if (declaring == null) continue;
        if (declaring.contains(entry.key)) {
          own[token] = (own[token] ?? 0) + 1;
        } else {
          total[token] = (total[token] ?? 0) + 1;
        }
      }
    }
    return <String, int>{
      for (final name in byName.keys) name: total[name] ?? 0,
    };
  }
}

void main() {
  final root = _packageRoot();
  final sep = Platform.pathSeparator;

  group('dart deadcode gate', () {
    test('the source scan sees declarations, referents and imports', () {
      // Non-vacuity floors: a parser break must fail here, not turn the gate
      // green. The tree carries 430 public declarations today.
      final index = _PackageIndex.load(root);
      final declarations = index.declarations();
      expect(
        declarations.length,
        greaterThan(250),
        reason:
            'Source scan found only ${declarations.length} public '
            'declarations under lib/ - the parser or the file layout '
            'changed. Fix the scan before trusting its verdict.',
      );
      expect(index.code.length, greaterThan(300));
      expect(
        declarations.map((d) => d.kind).toSet(),
        containsAll(<String>['class']),
      );

      // Freshness: the entry point and generated sources are excluded on
      // purpose, and a verdict of "orphan" there would be a false positive.
      expect(_isSkippedDeclaringFile(_entryPointPath), isTrue);
      expect(_isSkippedDeclaringFile('lib/models/api_models.g.dart'), isTrue);
    });

    test('_stripToCode drops comments and literals but keeps code', () {
      // The one discrimination the referent count depends on: a name that
      // appears only in a comment or a string is NOT a referent, while the
      // same name in code - including inside a `${...}` interpolation - is.
      expect(_stripToCode('class Foo {}').contains('class Foo'), isTrue);
      expect(_stripToCode('// class Foo {}').contains('Foo'), isFalse);
      expect(_stripToCode('    // Foo\n').contains('Foo'), isFalse);
      expect(
        _stripToCode('/* Foo\n   still comment */\nBar();').contains('Foo'),
        isFalse,
      );
      expect(_stripToCode("name: 'Foo'").contains('Foo'), isFalse);
      expect(_stripToCode(r'name: "Foo $x"').contains('Foo'), isFalse);
      expect(_stripToCode("'''\nFoo\n'''").contains('Foo'), isFalse);
      expect(_stripToCode("'prefix \${Foo()} suffix'").contains('Foo'), isTrue);
      expect(_stripToCode("'x \$Foo'").contains('Foo'), isTrue);
      expect(_stripToCode("r'Foo \$bar'").contains('Foo'), isFalse);
      // Escapes do not end a literal early, so the rest of the line is still
      // literal text, and code after the literal survives.
      expect(_stripToCode(r"'it\'s Foo' + Bar").contains('Foo'), isFalse);
      expect(_stripToCode(r"'it\'s Foo' + Bar").contains('Bar'), isTrue);
    });

    test('every allowlist line carries a reason', () {
      final allowlist = File(
        '${root.path}$sep${_allowlistPath.replaceAll('/', sep)}',
      );
      expect(
        allowlist.existsSync(),
        isTrue,
        reason:
            'Missing $_allowlistPath. The gate needs its reviewed ledger '
            '(one "Symbol  # reason" per line).',
      );
      final entries = _parseAllowlist(allowlist.readAsStringSync());
      for (final entry in entries) {
        expect(
          entry.reason.trim(),
          isNotEmpty,
          reason:
              'allowlist line ${entry.line} (${entry.symbol}) has no reason. '
              'Every entry states WHY the scan cannot judge that symbol.',
        );
      }
      // The parser must refuse a reasonless line: a ledger that accepts
      // "Symbol" with no justification is a place to hide dead code.
      expect(
        () => _parseAllowlist('SomePanel\n'),
        throwsA(isA<FormatException>()),
      );
      expect(
        _parseAllowlist('SomePanel  # wired from main() only').single.reason,
        'wired from main() only',
      );
    });

    test('no orphaned public widget/class remains', () {
      final index = _PackageIndex.load(root);
      final declarations = index.declarations();
      final allowlist = _parseAllowlist(
        File(
          '${root.path}$sep${_allowlistPath.replaceAll('/', sep)}',
        ).readAsStringSync(),
      );
      final allowed = allowlist.map((e) => e.symbol).toSet();

      final referents = index.externalReferents(declarations);

      final dead = <_Declaration>[];
      final fileLocal = <_Declaration>[];
      for (final declaration in declarations) {
        if (allowed.contains(declaration.name)) continue;
        if ((referents[declaration.name] ?? 0) > 0) continue;
        if (index.importersOf(declaration.path).isEmpty) {
          dead.add(declaration);
        } else {
          fileLocal.add(declaration);
        }
      }

      // Informational: candidates whose declaring file IS imported. Their
      // names are not used outside the file, but the file is live, so this
      // is file-scoped encapsulation (a public helper that could be private),
      // not dead code - it does not gate.
      // ignore: avoid_print
      print(
        'dart-deadcode: ${declarations.length} public declarations, '
        '${dead.length} orphan(s), ${fileLocal.length} file-local '
        '(informational, not gating), ${allowed.length} allowlisted',
      );

      expect(
        dead,
        isEmpty,
        reason:
            'Orphaned public declaration(s) - nothing outside the declaring '
            'file names them AND nothing in the tree imports that file, so '
            'no code path can reach them. This is the shape the deleted '
            'branches_panel/changes_panel/memory_review_panel had:\n'
            '${dead.map((d) => '  ${d.site}').join('\n')}\n'
            'Wire each one into a call path (import + use) or delete it. '
            'Adding it to $_allowlistPath is only for a symbol the scan '
            'genuinely cannot judge, and every entry needs a "# reason".',
      );
    });

    test('the allowlist has no stale entries', () {
      final index = _PackageIndex.load(root);
      final declarations = index.declarations();
      final allowlist = _parseAllowlist(
        File(
          '${root.path}$sep${_allowlistPath.replaceAll('/', sep)}',
        ).readAsStringSync(),
      );
      final referents = index.externalReferents(declarations);
      final declaring = <String, Set<String>>{};
      for (final declaration in declarations) {
        (declaring[declaration.name] ??= <String>{}).add(declaration.path);
      }

      final stale = <String>[];
      for (final entry in allowlist) {
        final files = declaring[entry.symbol];
        if (files == null) {
          stale.add(
            '${entry.symbol} (line ${entry.line}): no such public '
            'declaration in lib/',
          );
          continue;
        }
        final external = referents[entry.symbol] ?? 0;
        final imported = files.any(
          (path) => index.importersOf(path).isNotEmpty,
        );
        if (external > 0 || imported) {
          stale.add(
            '${entry.symbol} (line ${entry.line}): no longer an '
            'orphan (${external > 0 ? '$external referent(s) outside its '
                      'file' : 'its file is imported again'})',
          );
        }
      }
      expect(
        stale,
        isEmpty,
        reason:
            'Stale allowlist entr(y/ies) in $_allowlistPath - the symbol is '
            'reachable again, so the exemption must go. The ledger only '
            'holds symbols the scan cannot judge TODAY:\n'
            '${stale.map((s) => '  $s').join('\n')}',
      );
    });
  });
}
