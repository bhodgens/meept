// Dependency-light structural guards (#535 / TH-7).
//
// These guards used to live ONLY in test/qa/feature_surfaces_qa_test.dart,
// which loads through SurfaceSdkClient (test/qa/qa_support.dart). When the
// shared SdkApiClient signature drifted (TH-1, fixed by #529), that file
// stopped compiling and all of its structural guards went dark with it. This
// file deliberately imports NO SDK client, NO widget pump and NO qa_support
// helper: only dart:io, the shipped router, the tool directory, and
// tool/mock_daemon/mock_dataset.json. A future SDK signature change cannot
// blind route registration, palette, error-branch, or fixture presence here.
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:meept_ui/core/router.dart';
import 'package:meept_ui/features/home/tools_dropdown.dart';

/// Feature directories owned by the GUI surface sweep. Mirrors the owned list
/// in feature_surfaces_qa_test.dart's palette guard.
const List<String> _ownedSurfaceDirs = [
  'plans',
  'tasks',
  'agents',
  'overwatch',
  'queue',
  'automations',
  'activity',
  'intake',
  'kanban',
  'memory',
  'reflection',
  'prompts',
  'calendar',
  'metrics',
  'search',
  'skills',
  'voice',
  'pairing',
];
// 2026-12-30: `changes` and `projects` left this list with their panels. The
// changes review surface (pending + the accepted-diff journal) is the drawer's
// changes tab (`home/widgets/context_drawer.dart`), whose error branches are
// pinned by test/features/home/context_drawer_journal_test.dart and the
// gui_change_cards_feed e2e; `features/changes/changes_models.dart` is a model
// file with no branch to guard, and `features/projects/` is now empty.

/// Every owned surface route that must stay reachable in the shipped router.
const List<String> _expectedSurfaceRoutes = [
  '/',
  '/tasks',
  '/plans',
  '/agents',
  '/overwatch',
  '/activity',
  '/intake',
  '/kanban',
  '/queue',
  '/automations',
  '/automations/detail',
  '/settings',
  '/tools',
  '/tools/search',
  '/tools/branches',
  '/tools/skills',
  '/tools/memory',
  '/tools/reflection',
  '/tools/changes',
  '/tools/prompts',
  '/tools/calendar',
  '/tools/metrics',
  '/tools/voice',
];

/// One surface's explicit error branch: the file that renders the daemon-down
/// / fetch-failure state and a source marker that only exists when that branch
/// is present. Removing the error branch (or moving the rendering out of this
/// file) fails the guard below.
class _SurfaceErrorGuard {
  const _SurfaceErrorGuard(this.dir, this.file, this.marker);

  final String dir;
  final String file;
  final String marker;
}

/// True when [marker] appears in [source] on a line of LIVE code — that is,
/// outside a `//` line comment and outside a `/* ... */` block (including one
/// spanning several lines). A marker mentioned only in a comment no longer
/// satisfies an error-branch guard (D-10): commenting an error branch out, or
/// describing it in prose, is exactly the regression these guards exist to
/// catch, and `contains` matched both.
///
/// Heuristic, deliberately small: `//` inside a string literal is treated as a
/// comment start. Every marker registered today is an expression fragment, not
/// a URL or a regex, so this cannot produce a false negative on any of them.
bool _markerInLiveCode(String source, String marker) {
  var inBlockComment = false;
  for (final raw in source.split('\n')) {
    final code = StringBuffer();
    var i = 0;
    while (i < raw.length) {
      if (inBlockComment) {
        final end = raw.indexOf('*/', i);
        if (end < 0) {
          i = raw.length;
        } else {
          inBlockComment = false;
          i = end + 2;
        }
      } else {
        final start = raw.indexOf('/*', i);
        if (start < 0) {
          code.write(raw.substring(i));
          i = raw.length;
        } else {
          code.write(raw.substring(i, start));
          inBlockComment = true;
          i = start + 2;
        }
      }
    }
    final live = code.toString();
    if (live.trimLeft().startsWith('//')) {
      continue; // whole line is a line comment
    }
    if (live.contains(marker)) {
      return true;
    }
  }
  return false;
}

const List<_SurfaceErrorGuard> _surfaceErrorGuards = [
  _SurfaceErrorGuard('plans', 'plans/plans_tab.dart', 'error != null'),
  _SurfaceErrorGuard(
    'tasks',
    'tasks/tasks_section.dart',
    'taskState.error != null',
  ),
  _SurfaceErrorGuard(
    'agents',
    'agents/agents_tab.dart',
    'agentState.error != null',
  ),
  _SurfaceErrorGuard(
    'overwatch',
    'overwatch/attention_pane.dart',
    'state.error != null',
  ),
  // The queue's explicit error branch moved into the surface root when the
  // surface was rebuilt on the shared kit: the tab renders the error band and
  // passes `hasError` down, so the guard follows the branch.
  _SurfaceErrorGuard('queue', 'queue/queue_tab.dart', 'view.error != null'),
  _SurfaceErrorGuard(
    'automations',
    'automations/automations_list.dart',
    'state.error != null',
  ),
  _SurfaceErrorGuard(
    'activity',
    'activity/activity_list.dart',
    'activityState.error != null',
  ),
  _SurfaceErrorGuard(
    'intake',
    'intake/intake_status_view.dart',
    'st.error != null',
  ),
  // The kanban error branch moved into the surface root for the same reason
  // as the queue's: the tab now owns the load, so it renders the explicit
  // error state and the board view is only a renderer. The guard follows the
  // branch (board_view.dart no longer holds state at all).
  _SurfaceErrorGuard('kanban', 'kanban/kanban_tab.dart', '_error != null'),
  _SurfaceErrorGuard('memory', 'memory/memory_panel.dart', 'ErrorBanner('),
  _SurfaceErrorGuard(
    'reflection',
    'reflection/reflection_panel.dart',
    '_error != null',
  ),
  _SurfaceErrorGuard('prompts', 'prompts/prompt_panel.dart', '_error != null'),
  _SurfaceErrorGuard(
    'calendar',
    'calendar/calendar_panel.dart',
    'ErrorBanner(',
  ),
  _SurfaceErrorGuard(
    'metrics',
    'metrics/metrics_panel.dart',
    'state.error != null',
  ),
  _SurfaceErrorGuard('search', 'search/search_panel.dart', '_error != null'),
  _SurfaceErrorGuard('skills', 'skills/skill_panel.dart', '_error != null'),
  _SurfaceErrorGuard('voice', 'voice/voice_page.dart', 'state.error != null'),
  _SurfaceErrorGuard(
    'pairing',
    'pairing/pairing_gate.dart',
    'errorText: _error',
  ),
];

/// Sections the surface sweep/contract relies on in mock_dataset.json.
const Map<String, Type> _surfaceFixtureSections = {
  'tasks': List,
  'plans': List,
  'agents_roster': Map,
  'employees': List,
  'skills': List,
  'prompts': List,
  'projects': List,
  'queue_jobs': List,
  'scheduler_jobs': List,
  'memory': List,
  'proposals': List,
  'changes_journal': List,
  'calendar_events': List,
  'intake_status': Map,
  'metrics_live': Map,
};

String get _sep => Platform.pathSeparator;

/// Walks up from the test working directory to the flutter_ui package root
/// (the directory holding lib/features).
Directory _packageRoot() {
  var dir = Directory.current;
  for (var i = 0; i < 8; i++) {
    final candidate = Directory('${dir.path}${_sep}lib${_sep}features');
    if (candidate.existsSync()) return dir;
    dir = dir.parent;
  }
  throw StateError('lib/features not found from ${Directory.current.path}');
}

/// All .dart files under the owned feature surface directories.
List<File> _ownedFeatureFiles() {
  final features = Directory('${_packageRoot().path}${_sep}lib${_sep}features');
  final out = <File>[];
  for (final name in _ownedSurfaceDirs) {
    final d = Directory('${features.path}$_sep$name');
    if (!d.existsSync()) continue;
    for (final e in d.listSync(recursive: true)) {
      if (e is File && e.path.endsWith('.dart')) out.add(e);
    }
  }
  return out;
}

Map<String, dynamic> _loadMockDataset() {
  final root = _packageRoot().path;
  final file = File(
    '$root${_sep}tool${_sep}mock_daemon$_sep'
    'mock_dataset.json',
  );
  expect(
    file.existsSync(),
    isTrue,
    reason:
        'mock dataset fixture must ship at tool/mock_daemon/mock_dataset.json',
  );
  return Map<String, dynamic>.from(jsonDecode(file.readAsStringSync()) as Map);
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('route registration (dependency-light)', () {
    test('every surface route is registered in the shipped router', () {
      final routes = router.configuration.routes
          .whereType<GoRoute>()
          .map((r) => r.path)
          .toSet();
      for (final path in _expectedSurfaceRoutes) {
        expect(routes, contains(path), reason: 'missing route $path');
      }
    });

    test('tool directory entries resolve to registered routes', () {
      final routes = router.configuration.routes
          .whereType<GoRoute>()
          .map((r) => r.path)
          .toSet();
      for (final entry in kToolEntries) {
        expect(
          toolRouteFor(entry.id),
          entry.route,
          reason: '${entry.id} must resolve through toolRouteFor',
        );
        expect(
          routes,
          contains(entry.route),
          reason: 'tool ${entry.id} route ${entry.route} not registered',
        );
      }
      // Kanban is a route-only tool: reachable from the menu and routed.
      expect(routeOnlyTools.containsKey('kanban'), isTrue);
      expect(toolRouteFor('kanban'), '/kanban');
    });
  });

  group('palette law (dependency-light)', () {
    test(
      'no raw Material Colors.* or literal hex in owned feature surfaces',
      () {
        // CyberpunkColors/OverwatchColors are the sanctioned palettes; raw
        // Material color constants are not. The repo's no-hex gate only scans
        // Color(0x literals, so this guard also catches `Colors.orange` etc.
        final rawMaterial = RegExp(
          r'(?<![A-Za-z_.])Colors\.[A-Za-z]+|Color\(0x[0-9a-fA-F]+\)',
        );
        final offenders = <String>[];
        for (final file in _ownedFeatureFiles()) {
          final lines = file.readAsLinesSync();
          for (var i = 0; i < lines.length; i++) {
            final line = lines[i];
            if (line.trimLeft().startsWith('//')) continue;
            if (rawMaterial.hasMatch(line)) {
              offenders.add('${file.path}:${i + 1}: ${line.trim()}');
            }
          }
        }
        expect(
          offenders,
          isEmpty,
          reason:
              'use CyberpunkColors / OverwatchColors palette roles instead of '
              'raw Material colors:\n${offenders.join('\n')}',
        );
      },
    );
  });

  group('error-branch presence (dependency-light)', () {
    test('every owned feature directory has an error-branch guard entry', () {
      expect(
        _surfaceErrorGuards.map((g) => g.dir).toSet(),
        _ownedSurfaceDirs.toSet(),
        reason:
            'add a new owned surface to _surfaceErrorGuards so its '
            'daemon-down error branch is structurally guarded',
      );
    });

    test('every owned surface keeps its explicit error branch', () {
      final features = '${_packageRoot().path}${_sep}lib${_sep}features';
      for (final guard in _surfaceErrorGuards) {
        final file = File('$features$_sep${guard.file.replaceAll('/', _sep)}');
        expect(
          file.existsSync(),
          isTrue,
          reason: 'surface ${guard.dir} source file is missing: ${guard.file}',
        );
        // D-10: `contains` alone matched the marker in a COMMENT or an
        // unrelated condition, so an error branch could be commented out (or
        // mentioned in prose) and the guard would still pass. The marker must
        // now appear on a line of LIVE code.
        expect(
          _markerInLiveCode(file.readAsStringSync(), guard.marker),
          isTrue,
          reason:
              'surface ${guard.dir} lost its explicit error branch '
              '(`$guard.marker` not found in live code of ${guard.file}); a '
              'daemon-down render must stay an explicit error, never a blank '
              'state. A match only in a comment does not count.',
        );
      }
    });

    test('the live-code matcher rejects comment-only occurrences', () {
      // The discrimination the guard above depends on: the same marker text
      // satisfies it in code and fails it in a line or block comment.
      expect(
        _markerInLiveCode('Text(error != null ? a : b)', 'error != null'),
        isTrue,
      );
      expect(
        _markerInLiveCode(
          'if (state.error != null) {\n  return ErrorText();\n}',
          'error != null',
        ),
        isTrue,
      );
      expect(
        _markerInLiveCode(
          '// if (error != null) render error',
          'error != null',
        ),
        isFalse,
      );
      expect(
        _markerInLiveCode('    // error != null', 'error != null'),
        isFalse,
      );
      expect(
        _markerInLiveCode(
          '/* error != null\n   still a comment */\nreturn null;',
          'error != null',
        ),
        isFalse,
      );
      expect(
        _markerInLiveCode(
          '/* block */ if (error != null) return e;',
          'error != null',
        ),
        isTrue,
        reason: 'code after a closed block comment is still live code',
      );
      expect(
        _markerInLiveCode(
          'final code = 1; /* error != null */',
          'error != null',
        ),
        isFalse,
        reason: 'a marker inside a same-line block comment is not live code',
      );
    });
  });

  group('dataset fixture presence (dependency-light)', () {
    test('mock dataset exposes the fixture sections the surfaces consume', () {
      final ds = _loadMockDataset();
      for (final entry in _surfaceFixtureSections.entries) {
        final value = ds[entry.key];
        final matcher = entry.value == List ? isA<List>() : isA<Map>();
        expect(
          value,
          matcher,
          reason:
              '${entry.key} must be a JSON '
              '${entry.value == List ? 'array' : 'object'}',
        );
        if (value is List) {
          expect(value, isNotEmpty, reason: '${entry.key} must not be empty');
        }
        if (value is Map) {
          expect(value, isNotEmpty, reason: '${entry.key} must not be empty');
        }
      }
      // Deeper section/model contract lives in
      // test/qa/mock_dataset_contract_test.dart (#536 / TH-8).
    });
  });
}
