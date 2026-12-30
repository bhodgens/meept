// SURFACE COVERAGE GATE.
//
// The systemic gap this closes: every other e2e test proves ONE surface, and
// nothing anywhere proved that every surface HAD a test. A new GuiSection
// member, a new tool in the directory, or a deleted test file all landed
// silently green.
//
// What this gate does:
//  1. Enumerates the app's surfaces FROM THE APP, not from a list in a test:
//       * every `GuiSection.values` member            -> 'section:<name>'
//       * every tool panel the tools surface can open -> 'tool:<id>'
//         (`toolRoutePaths`, i.e. kToolEntries + the rail-only settings)
//  2. Requires a mapping entry for each in test/e2e/surface_map.json that
//     names at least one test FILE, where:
//       * every named file EXISTS on disk,
//       * every named file MENTIONS the surface (id, Dart identifier or class
//         name — the check is spelling-agnostic),
//       * every named file is a real test file (it declares a test body),
//       * the entry's route matches the LIVE route (kSectionRoutes /
//         toolRouteFor), so a surface that moves fails here too.
//  3. Reports EVERY violation in one failure, never one at a time — a gate
//     that stops at the first missing surface makes you re-run it once per
//     surface.
//
// Deliberate non-failure (documented in surface_map.json): the deeper e2e
// files owned by the parallel e2e units cannot exist in this worktree. An
// ABSENT pending file is reported (printed) as a known gap; the surfaces it
// covers already own real coverage here. The moment a pending file lands it
// must be registered under 'surfaces' for the surfaces it declares, or this
// gate fails with the exact line to add — so the pending list cannot rot.
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/core/gui_section.dart';
import 'package:meept_ui/features/home/tools_dropdown.dart' show toolRoutePaths;

/// Path of the map, relative to the package root (ui/flutter_ui).
const String kSurfaceMapPath = 'test/e2e/surface_map.json';

/// One violation of the coverage contract.
class SurfaceViolation {
  SurfaceViolation(this.surface, this.problem);

  final String surface;
  final String problem;

  @override
  String toString() => '  $surface: $problem';
}

/// The repo root, resolved by walking up from the package CWD until the
/// TUI/GUI parity manifest is found (same idiom as
/// test/features/home/tools_directory_test.dart).
Directory repoRoot() {
  var dir = Directory.current;
  for (var i = 0; i < 8; i++) {
    final manifest = File(
      '${dir.path}${Platform.pathSeparator}internal'
      '${Platform.pathSeparator}tui${Platform.pathSeparator}testdata'
      '${Platform.pathSeparator}gui_inventory.json',
    );
    if (manifest.existsSync()) return dir;
    dir = dir.parent;
  }
  throw StateError(
    'repo root (internal/tui/testdata/gui_inventory.json) '
    'not found from ${Directory.current.path}',
  );
}

/// The live surface inventory: 'section:<enum name>' for every rail section
/// and 'tool:<id>' for every tool panel the tools surface can open.
Map<String, String> liveSurfaces() {
  final out = <String, String>{};
  for (final section in GuiSection.values) {
    out['section:${section.name}'] = kSectionRoutes[section]!;
  }
  for (final entry in toolRoutePaths.entries) {
    out['tool:${entry.key}'] = entry.value;
  }
  return out;
}

/// Mention of [surfaceName] in [text], in any spelling the codebase uses for
/// it: the id ('memory-review'), the Dart identifier ('memory_review') and the
/// class name ('MemoryReviewPanel') all count. Both sides are reduced to
/// lowercase alphanumerics, which collapses every one of those spellings to the
/// same slug — so the check is "does this file talk about this surface", not
/// "does it guess the one spelling the gate likes".
bool mentionsSurface(String text, String surfaceName) {
  final needle = _slug(surfaceName);
  if (needle.isEmpty) return false;
  return _slug(text).contains(needle);
}

String _slug(String value) =>
    value.toLowerCase().replaceAll(RegExp('[^a-z0-9]'), '');

void main() {
  test('every GUI surface is mapped to at least one existing test file that '
      'mentions it', () {
    final root = Directory.current;
    final mapFile = File(
      '${root.path}${Platform.pathSeparator}$kSurfaceMapPath',
    );
    expect(
      mapFile.existsSync(),
      isTrue,
      reason:
          'the surface map ($kSurfaceMapPath) is missing — the coverage '
          'gate cannot run without it',
    );
    final raw = jsonDecode(mapFile.readAsStringSync()) as Map<String, dynamic>;
    final mapped = (raw['surfaces'] as Map<String, dynamic>? ?? const {}).map(
      (k, v) => MapEntry(k, v as Map<String, dynamic>),
    );

    final live = liveSurfaces();
    final violations = <SurfaceViolation>[];

    // 1. Every live surface must be mapped.
    for (final entry in live.entries) {
      if (!mapped.containsKey(entry.key)) {
        violations.add(
          SurfaceViolation(
            entry.key,
            'NO MAPPING ENTRY — add "${entry.key}": {"route": '
            '"${entry.value}", "files": [...]} to $kSurfaceMapPath',
          ),
        );
      }
    }

    // 2. Every mapped surface must point at real, mentioning test files, and
    //    its route must still match the code.
    for (final entry in mapped.entries) {
      final surface = entry.key;
      final spec = entry.value;
      final liveRoute = live[surface];
      if (liveRoute == null) {
        violations.add(
          SurfaceViolation(
            surface,
            'STALE ENTRY — no such surface in the app any more (the enum, '
            'kToolEntries or toolRoutePaths dropped it); delete or rename it',
          ),
        );
        continue;
      }
      final route = spec['route'] as String?;
      if (route != liveRoute) {
        violations.add(
          SurfaceViolation(
            surface,
            'ROUTE DRIFT — the map says "$route" but the code resolves '
            '"$liveRoute"',
          ),
        );
      }
      final files = (spec['files'] as List?)?.cast<String>() ?? const [];
      if (files.isEmpty) {
        violations.add(
          SurfaceViolation(
            surface,
            'MAPPED WITHOUT A TEST FILE — "files" must name at least one',
          ),
        );
        continue;
      }
      for (final path in files) {
        final file = File('${root.path}${Platform.pathSeparator}$path');
        if (!file.existsSync()) {
          violations.add(
            SurfaceViolation(surface, 'MISSING FILE — $path does not exist'),
          );
          continue;
        }
        final text = file.readAsStringSync();
        if (!RegExp(r'\btest(Widgets)?\(').hasMatch(text)) {
          violations.add(
            SurfaceViolation(
              surface,
              'NOT A TEST FILE — $path declares no test( / testWidgets( body',
            ),
          );
        }
        if (!mentionsSurface(text, surface.split(':').last)) {
          violations.add(
            SurfaceViolation(
              surface,
              'SILENT COVERAGE — $path never mentions this surface (its id, '
              'its snake_case identifier or its widget class)',
            ),
          );
        }
      }
    }

    // 3. A pending parallel-unit test that has LANDED must be registered, so
    //    the deeper e2e suite cannot appear without becoming part of the map.
    final pending =
        (raw['pending_parallel_e2e'] as Map<String, dynamic>? ?? const {})
            .entries
            .where((e) => !e.key.startsWith('_'))
            .toList();
    final absentGaps = <String>[];
    for (final entry in pending) {
      final path = entry.key;
      final file = File('${root.path}${Platform.pathSeparator}$path');
      final surfaces = (entry.value as List).cast<String>();
      if (!file.existsSync()) {
        absentGaps.add('$path -> ${surfaces.join(', ')}');
        continue;
      }
      for (final surface in surfaces) {
        final files =
            (mapped[surface]?['files'] as List?)?.cast<String>() ?? const [];
        if (!files.contains(path)) {
          violations.add(
            SurfaceViolation(
              surface,
              'PENDING TEST LANDED — $path exists now; add it to '
              '"$surface".files in $kSurfaceMapPath',
            ),
          );
        }
      }
    }

    if (violations.isNotEmpty) {
      fail(
        'SURFACE COVERAGE GATE: ${violations.length} violation(s) across '
        '${mapped.length} mapped / ${live.length} live surfaces.\n'
        '${violations.join('\n')}\n'
        'Every surface of the app (rail sections + tool panels) must map to a '
        'test file that exists and mentions it. Uncovered surfaces are how a '
        'feature ships without a single test noticing.',
      );
    }

    // Honest bookkeeping for the reader: the parallel units' deeper e2e files
    // are not in this worktree yet. Not a failure (their surfaces already have
    // real coverage here), but it must not be silent either.
    if (absentGaps.isNotEmpty) {
      // ignore: avoid_print
      print(
        'SURFACE COVERAGE GATE: ${live.length} live surfaces all mapped. '
        'Pending parallel e2e files not yet in this worktree: '
        '${absentGaps.join('; ')}',
      );
    }
  });

  test('every GUI surface is also inventoried in the TUI/GUI parity manifest '
      '(internal/tui/testdata/gui_inventory.json gui_surfaces)', () {
    final manifest = File(
      '${repoRoot().path}${Platform.pathSeparator}internal'
      '${Platform.pathSeparator}tui${Platform.pathSeparator}testdata'
      '${Platform.pathSeparator}gui_inventory.json',
    );
    final json =
        jsonDecode(manifest.readAsStringSync()) as Map<String, dynamic>;
    final inventory =
        (json['gui_surfaces'] as Map<String, dynamic>? ?? const {}).map(
          (k, v) => MapEntry(k, v as Map<String, dynamic>),
        );

    final live = liveSurfaces();
    final violations = <String>[];
    for (final entry in live.entries) {
      final name = entry.key.split(':').last;
      final spec = inventory[name];
      if (spec == null) {
        violations.add(
          '  ${entry.key}: missing from gui_surfaces — add "$name" '
          '(route "${entry.value}") to the manifest',
        );
        continue;
      }
      if (spec['gui'] != true) {
        violations.add('  ${entry.key}: gui_surfaces["$name"].gui is not true');
      }
      if (spec['route'] != entry.value) {
        violations.add(
          '  ${entry.key}: manifest route "${spec['route']}" != live '
          '"${entry.value}"',
        );
      }
      final description = spec['description'];
      if (description is! String || description.trim().length < 40) {
        violations.add(
          '  ${entry.key}: gui_surfaces["$name"] needs a real description '
          '(it is the cross-surface contract, not a placeholder)',
        );
      }
    }
    // A section and a tool sharing a bare name would make the flat manifest
    // key ambiguous; fail loudly instead of silently collapsing them.
    final names = live.keys.map((k) => k.split(':').last).toList();
    if (names.toSet().length != names.length) {
      violations.add(
        '  ambiguous surface names across sections and tools: '
        '$names',
      );
    }
    expect(
      violations,
      isEmpty,
      reason:
          'SURFACE INVENTORY GATE: the parity manifest must describe every '
          'GUI surface the coverage gate enumerates.\n${violations.join('\n')}',
    );
  });
}
