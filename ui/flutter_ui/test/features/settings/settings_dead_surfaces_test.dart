// FQ-9 pin (2026-12-28, issue #502): after deleting the legacy SettingsPanel
// and its three editors, every remaining lib/features/settings/*.dart file is
// reachable from lib/main.dart or lib/core/router.dart. A new unreachable
// settings surface fails here.
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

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

String _rel(String root, String path) {
  final norm = Uri.file(path).toFilePath();
  final rootNorm = Uri.file(root).toFilePath();
  final sep = Platform.pathSeparator;
  if (norm.startsWith('$rootNorm$sep')) {
    return norm.substring(rootNorm.length + 1).replaceAll(sep, '/');
  }
  return norm.replaceAll(sep, '/');
}

final _importLine = RegExp(
  r'''^\s*(?:import|export|part)\s+['"]([^'"]+)['"]''',
);

Set<String> _libEdges(String root, String file) {
  final out = <String>{};
  for (final line in File(file).readAsLinesSync()) {
    final m = _importLine.firstMatch(line);
    if (m == null) continue;
    final target = m.group(1)!;
    if (target.startsWith('dart:') || target.startsWith('package:')) continue;
    final base = Uri.directory(File(file).parent.path);
    final resolved = _rel(root, base.resolve(target).toFilePath());
    if (File('$root${Platform.pathSeparator}$resolved').existsSync()) {
      out.add(resolved);
    }
  }
  return out;
}

void main() {
  test('FQ-9: every settings lib file is reachable from main/router', () {
    final root = packageRoot().path;
    final libDir = '$root${Platform.pathSeparator}lib';
    final all = <String>[];
    for (final entity in Directory(
      libDir,
    ).listSync(recursive: true, followLinks: false)) {
      if (entity is File && entity.path.endsWith('.dart')) {
        all.add(_rel(root, entity.path));
      }
    }
    expect(all, isNotEmpty, reason: 'lib/ scan found no dart files');
    final edges = <String, Set<String>>{
      for (final f in all)
        f: _libEdges(root, '$root${Platform.pathSeparator}$f'),
    };
    final reachable = <String>{};
    final worklist = <String>['lib/main.dart', 'lib/core/router.dart'];
    while (worklist.isNotEmpty) {
      final cur = worklist.removeLast();
      if (!reachable.add(cur)) continue;
      worklist.addAll(edges[cur] ?? const <String>{});
    }
    final unreachable = all
        .where(
          (f) =>
              f.startsWith('lib/features/settings/') && !reachable.contains(f),
        )
        .toSet();
    expect(
      unreachable,
      isEmpty,
      reason: 'FQ-9: unreachable settings surfaces must be deleted or wired',
    );
  });
}
