// UAC 2026-12-28 chat/overwatch/misc fix pins:
//   * UX-9  (#522) — no em-dashes in user-facing copy of the owned files;
//                    lowercase UI copy; copy gate over owned sources.
//   * UX-4  (#517) — hit targets >= 44px for the owned controls not covered
//                    by the shell sweep (directory dialog, change-card bulk
//                    row, plans retry/dropdowns).
//   * UX-11 (#524) — bare GestureDetector affordances carry button semantics
//                    and a keyboard activation path.
import 'dart:io';
import 'dart:ui' show SemanticsAction;

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/core/gui_section.dart';
import 'package:meept_ui/dialogs/directory_browser_dialog.dart';
import 'package:meept_ui/dialogs/project_prompt_dialog.dart';
import 'package:meept_ui/features/home/section_content.dart';
import 'package:meept_ui/features/home/widgets/change_card.dart';
import 'package:meept_ui/features/home/widgets/connection_status.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';

// UX-9 copy gate scope (#522): every user-facing String in lib/, not just
// the files this wave touched. lib/theme is excluded because its syntax
// palette/effect strings and their diagnostics are intentional. Comments
// and debugPrint call arguments are skipped by the scanner below.
const _copyGateSkippedDirs = <String>['lib/theme'];

/// The bare one-character em-dash placeholder used for a missing value in
/// connection rows. Cross-domain residual (#522 follow-up): these predate
/// the gate and live outside this wave's ownership in
/// lib/providers/providers.dart (lines 204, 228) and
/// lib/services/websocket_service.dart (line 142). The gate tolerates ONLY
/// this single-character placeholder literal and still fails on any prose
/// em-dash anywhere in lib/, so no new violation can slip through.
const _placeholderGlyph = '\u2014';

/// Strips a trailing `//` comment that is not inside a string literal.
String _stripLineComment(String line) {
  var inSingle = false;
  var inDouble = false;
  var escaped = false;
  for (var i = 0; i < line.length; i++) {
    final ch = line[i];
    if (escaped) {
      escaped = false;
      continue;
    }
    if ((inSingle || inDouble) && ch == r'\') {
      escaped = true;
      continue;
    }
    if (!inDouble && ch == "'") {
      inSingle = !inSingle;
      continue;
    }
    if (!inSingle && ch == '"') {
      inDouble = !inDouble;
      continue;
    }
    if (!inSingle &&
        !inDouble &&
        ch == '/' &&
        i + 1 < line.length &&
        line[i + 1] == '/') {
      return line.substring(0, i);
    }
  }
  return line;
}

/// User-facing source lines of [path] with comments removed.
List<String> _codeLines(String path) {
  final out = <String>[];
  var inBlock = false;
  for (final raw in File(path).readAsLinesSync()) {
    var line = raw;
    if (inBlock) {
      final end = line.indexOf('*/');
      if (end < 0) continue;
      line = line.substring(end + 2);
      inBlock = false;
    }
    final start = line.indexOf('/*');
    if (start >= 0) {
      final end = line.indexOf('*/', start + 2);
      if (end < 0) {
        line = line.substring(0, start);
        inBlock = true;
      } else {
        line = line.substring(0, start) + line.substring(end + 2);
      }
    }
    final stripped = _stripLineComment(line).trim();
    if (stripped.isEmpty || stripped.startsWith('//')) continue;
    out.add(stripped);
  }
  return out;
}

/// Every Dart source under lib/, excluding the skipped directories, as
/// repo-relative forward-slash paths.
Iterable<String> _libDartFiles() sync* {
  for (final entity in Directory('lib').listSync(recursive: true)) {
    if (entity is! File || !entity.path.endsWith('.dart')) continue;
    final rel = entity.path.replaceAll(r'\', '/');
    if (_copyGateSkippedDirs.any(
      (dir) => rel == dir || rel.startsWith('$dir/'),
    )) {
      continue;
    }
    yield rel;
  }
}

/// Net parenthesis count on [line], ignoring parens inside string literals.
int _parenDelta(String line) {
  var delta = 0;
  String? quote;
  var escaped = false;
  for (var i = 0; i < line.length; i++) {
    final ch = line[i];
    if (escaped) {
      escaped = false;
      continue;
    }
    if (quote != null) {
      if (ch == r'\') {
        escaped = true;
      } else if (ch == quote) {
        quote = null;
      }
      continue;
    }
    if (ch == "'" || ch == '"') {
      quote = ch;
      continue;
    }
    if (ch == '(') delta++;
    if (ch == ')') delta--;
  }
  return delta;
}

/// User-facing code lines of [path]: comments stripped, and the arguments
/// of `debugPrint(...)` calls dropped (logs are not UI copy).
List<String> _userFacingLines(String path) {
  final out = <String>[];
  var debugDepth = 0;
  final call = RegExp(r'\bdebugPrint\s*\(');
  for (final line in _codeLines(path)) {
    if (debugDepth > 0) {
      debugDepth += _parenDelta(line);
      if (debugDepth < 0) debugDepth = 0;
      continue;
    }
    final match = call.firstMatch(line);
    if (match != null) {
      debugDepth = _parenDelta(line.substring(match.end - 1));
      if (debugDepth < 0) debugDepth = 0;
      continue;
    }
    out.add(line);
  }
  return out;
}

/// True when every em-dash on [line] is a bare placeholder literal
/// (`'—'` / `"—"`), not prose punctuation inside a longer string.
bool _onlyPlaceholderGlyphs(String line) {
  final stripped = line
      .replaceAll("'$_placeholderGlyph'", '')
      .replaceAll('"$_placeholderGlyph"', '');
  return !stripped.contains(_placeholderGlyph);
}

class _BrowseStubClient extends SdkApiClient {
  _BrowseStubClient() : super(host: 'localhost', port: 8081);

  @override
  Future<Map<String, dynamic>> browseDirectories({String? path}) async => {
    'path': path ?? '/home/tester',
    'parent': '/home',
    'entries': [
      {'name': 'project', 'path': '/home/tester/project'},
    ],
  };
}

void main() {
  group('UX-9 copy gate (whole lib/ user-facing code)', () {
    test('no em-dash in user-facing string literals of lib/', () {
      final files = _libDartFiles().toList();
      expect(
        files.length,
        greaterThan(100),
        reason: 'lib/ scan must cover the GUI sources, found ${files.length}',
      );
      final hits = <({String path, String line})>[];
      final placeholders = <({String path, String line})>[];
      for (final path in files) {
        for (final line in _userFacingLines(path)) {
          if (!line.contains(_placeholderGlyph)) continue;
          if (_onlyPlaceholderGlyphs(line)) {
            placeholders.add((path: path, line: line));
            continue;
          }
          hits.add((path: path, line: line));
        }
      }
      expect(
        hits,
        isEmpty,
        reason:
            'repo copy convention is hyphens, not em-dashes:\n'
            '${hits.map((h) => '${h.path}: ${h.line}').join('\n')}',
      );
      // Placeholder-only residuals are tolerated only in the two known
      // cross-domain files; a new placeholder elsewhere fails the gate.
      const allowedPlaceholderFiles = <String>{
        'lib/providers/providers.dart',
        'lib/services/websocket_service.dart',
      };
      for (final hit in placeholders) {
        expect(
          allowedPlaceholderFiles,
          contains(hit.path),
          reason:
              'new em-dash placeholder outside the known residual list: '
              '${hit.path}: ${hit.line}',
        );
      }
    });

    test('project prompt copy is lowercase', () {
      final lines = _codeLines('lib/dialogs/project_prompt_dialog.dart');
      final literals = <String>[];
      final re = RegExp(r"'([^']*)'");
      for (final line in lines) {
        for (final m in re.allMatches(line)) {
          literals.add(m.group(1)!);
        }
      }
      expect(literals, contains('no project bound'));
      expect(literals, contains('this session has no project bound.'));
      expect(literals, contains('use current directory for agent execution?'));
      expect(literals, contains('no'));
      expect(literals, contains('pick project'));
      expect(literals, contains('yes'));
      for (final literal in literals) {
        if (literal.isEmpty) continue;
        final first = literal[0];
        if (RegExp(r'[A-Za-z]').hasMatch(first)) {
          expect(
            first,
            first.toLowerCase(),
            reason: 'UI copy must start lowercase: "$literal"',
          );
        }
      }
    });

    test('renamed provider/overwatch strings use hyphens and lowercase', () {
      String read(String path) => File(path).readAsStringSync();
      final provider = read('lib/providers/chat_provider.dart');
      expect(
        provider,
        contains('waiting for provider quota - will resume automatically'),
      );
      expect(
        provider,
        contains(
          'not connected to daemon - check that meept-daemon is running',
        ),
      );
      expect(
        provider,
        contains(r'no progress for ${seconds}s - task may still be running'),
      );
      expect(provider, contains(r'failed to process message: $e'));
      expect(provider, isNot(contains('Failed to process message')));
      expect(provider, contains("'system notification'"));
      expect(
        read('lib/features/automations/automations_list.dart'),
        contains('no automations yet - create one via the scheduler'),
      );
      expect(
        read('lib/features/chat/chat_input.dart'),
        contains(
          'pending changes (\${pending.length}) - review in /tools/changes:',
        ),
      );
      expect(
        read('lib/features/overwatch/attention_pane.dart'),
        contains(' - showing data from '),
      );
      expect(
        read('lib/features/overwatch/attention_pane.dart'),
        contains('read-only item - the feed named no resolve rpc'),
      );
      expect(
        read('lib/features/overwatch/board_view.dart'),
        contains(' - showing data from '),
      );
      final mission = read('lib/features/overwatch/mission_panes.dart');
      expect(mission, contains(' - spent over cap'));
      expect(
        mission,
        contains('verdicts block not in payload - rows derived from step '),
      );
    });
  });

  group('UX-9 project prompt dialog renders lowercase copy', () {
    testWidgets('every visible string is lowercase', (tester) async {
      await tester.pumpWidget(
        const MaterialApp(
          home: ProjectPromptDialog(
            sessionID: 's1',
            defaultPath: '/tmp/project',
          ),
        ),
      );

      expect(find.text('no project bound'), findsOneWidget);
      expect(find.text('this session has no project bound.'), findsOneWidget);
      expect(
        find.text('use current directory for agent execution?'),
        findsOneWidget,
      );
      expect(find.text('no'), findsOneWidget);
      expect(find.text('pick project'), findsOneWidget);
      expect(find.text('yes'), findsOneWidget);
      expect(find.text('Pick Project'), findsNothing);
    });
  });

  group('UX-4 directory browser dialog hit targets', () {
    testWidgets('parent and refresh buttons are >= 44px', (tester) async {
      final container = ProviderContainer(
        overrides: [sdkClientProvider.overrideWithValue(_BrowseStubClient())],
      );
      addTearDown(container.dispose);
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: const MaterialApp(
            home: Scaffold(body: DirectoryBrowserDialog()),
          ),
        ),
      );
      await tester.pump();
      await tester.pump();

      for (final icon in [Icons.arrow_upward, Icons.refresh]) {
        final button = find.ancestor(
          of: find.byIcon(icon),
          matching: find.byType(IconButton),
        );
        expect(button, findsOneWidget, reason: 'icon $icon');
        final size = tester.getSize(button);
        expect(size.width, greaterThanOrEqualTo(44), reason: '$icon width');
        expect(size.height, greaterThanOrEqualTo(44), reason: '$icon height');
      }
    });
  });

  group('UX-4 change-card bulk buttons', () {
    testWidgets('approve all / review one by one are >= 44px tall', (
      tester,
    ) async {
      const card = ChangeCardModel(
        id: 'chg:s1:abc',
        question: 'approve 1 change in lib/?',
        why: '1 file · +1/-0 · oldest 1m',
        options: [
          ChangeOption(key: 'A', label: 'approve'),
          ChangeOption(key: 'B', label: 'reject'),
        ],
      );
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: SizedBox(
              width: 340,
              child: ChangeCardsPane(
                cards: const [card],
                onResolve: (_) {},
                onBulkResolve: (_) {},
              ),
            ),
          ),
        ),
      );

      for (final key in ['changes-bulk-approve', 'changes-bulk-review']) {
        final button = find.byKey(ValueKey(key));
        expect(button, findsOneWidget, reason: key);
        expect(
          tester.getSize(button).height,
          greaterThanOrEqualTo(44),
          reason: '$key must meet the 44px hit-target floor',
        );
        expect(
          find.descendant(of: button, matching: find.byType(InkWell)),
          findsOneWidget,
        );
      }
    });
  });

  group('UX-11 section placeholder create affordance', () {
    testWidgets('is a focusable button with a 44px hit target', (tester) async {
      final container = ProviderContainer();
      addTearDown(container.dispose);
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: const MaterialApp(
            home: Scaffold(body: SectionContent(section: GuiSection.chat)),
          ),
        ),
      );
      await tester.pump();

      final create = find.byKey(const ValueKey('section-no-session-create'));
      expect(create, findsOneWidget);
      expect(
        tester.getSize(create).height,
        greaterThanOrEqualTo(44),
        reason: 'UX-4 hit target',
      );
      final createNode = tester.getSemantics(create);
      expect(createNode.label, 'tap to create one');
      expect(createNode.flagsCollection.isButton, isTrue);
      expect(
        createNode.getSemanticsData().hasAction(SemanticsAction.tap),
        isTrue,
      );
      final focus = find.descendant(of: create, matching: find.byType(Focus));
      expect(
        focus,
        findsWidgets,
        reason: 'InkWell must expose a keyboard focus node',
      );
    });
  });

  group('UX-11 connection detail value copy', () {
    testWidgets('long-press copy is also a button reachable by Enter', (
      tester,
    ) async {
      String? copied;
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(SystemChannels.platform, (call) async {
            if (call.method == 'Clipboard.setData') {
              copied =
                  (call.arguments as Map<dynamic, dynamic>)['text'] as String?;
            }
            return null;
          });
      addTearDown(
        () => TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
            .setMockMethodCallHandler(SystemChannels.platform, null),
      );

      final container = ProviderContainer();
      addTearDown(container.dispose);
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: const MaterialApp(
            home: Scaffold(
              body: ConnectionDetailsDialog(
                details: ConnectionDetails(
                  host: 'localhost',
                  port: 8081,
                  tls: false,
                ),
              ),
            ),
          ),
        ),
      );
      await tester.pump();

      final handle = tester.ensureSemantics();
      final value = find.byKey(const ValueKey('connection-value-host'));
      expect(value, findsOneWidget);
      final valueNode = tester.getSemantics(value);
      expect(valueNode.label, 'copy host');
      expect(valueNode.flagsCollection.isButton, isTrue);
      handle.dispose();

      Focus.of(
        tester.element(
          find.descendant(of: value, matching: find.byType(Text)).first,
        ),
      ).requestFocus();
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pump();
      expect(copied, 'localhost');
    });
  });
}
