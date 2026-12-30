// Drift guard for the [SdkApiClient] test-double surface.
//
// WHY (the class of bug this closes)
// ----------------------------------
// A widget test hung for over four minutes because a test double written as
// `class _Fake extends SdkApiClient` implemented most of the SDK read surface
// but not the newest method: `listCollections()`, added by the collections
// lane and called from `loadSessions()`. The un-overridden method fell through
// to the REAL dio client against localhost; under a widget test's fake clock
// the dio timers and the retry backoff never fire, so the request never
// settles and the whole file hangs instead of failing.
//
// The structural fix is `test/support/hermetic_sdk_client.dart`: one shared
// base (`HermeticSdkClient`) that overrides EVERY public method of
// [SdkApiClient] with a hermetic empty/default answer, and that every fake in
// this tree extends. This file pins both halves of that contract:
//
//   1. SURFACE COVERAGE (shape (a), reflection-style, source-based): every
//      public method declared by [SdkApiClient] must be overridden by
//      [HermeticSdkClient] (minus the documented inherited members below).
//      Adding a method to the SDK without adding its override here fails,
//      naming the method.
//   2. NO RAW FAKES: no file under `test/` may declare a class that
//      `extends`/`implements` [SdkApiClient] directly - that is how a fake
//      silently inherits the network again.
//   3. RUNTIME PROBE (shape (b)): exercising the shared fake's read surface
//      through a counting dio adapter records zero requests, proving the
//      overrides answer locally rather than reaching the transport.
//
// WHY SOURCE-BASED AND NOT `dart:mirrors`
// ---------------------------------------
// `flutter test` compiles tests without VM mirrors support; importing
// `dart:mirrors` fails to load with "Dart library 'dart:mirrors' is not
// available on this platform" (verified on this tree). Source parsing of the
// two classes is the reflection substitute; the sanity floor below
// (`sdkMembers.length > 100`) keeps a parser break from passing vacuously.
//
// WHAT IS DELIBERATELY NOT OVERRIDDEN (see the base file header for the why)
//   * dio            - transport accessor, used by tests to install adapters
//   * buildBaseUrl   - plain getter over the super-constructor's baseUrl
//   * dispose        - closes the never-used dio; performs no I/O
//
// Members that carry no network behaviour as fields
// (`baseUrl`, `reconnectState`, `retryInterceptor`) are not method
// declarations and never appear in the parsed surface.

import 'dart:io';

import 'package:dio/dio.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/services/sdk_client.dart';

import '../support/hermetic_sdk_client.dart';

const String _sdkSourcePath = 'lib/services/sdk_client.dart';
const String _fakeBasePath = 'test/support/hermetic_sdk_client.dart';
const String _sdkClassName = 'SdkApiClient';
const String _fakeBaseClassName = 'HermeticSdkClient';

/// Members of [SdkApiClient] that every fake inherits on purpose.
const Set<String> _inheritedMembers = <String>{
  // Transport accessor; tests install counting/scripted adapters through it.
  'dio',
  // Plain getter over the super-constructor's `baseUrl`.
  'buildBaseUrl',
  // Closes the (never used) dio; no network traffic.
  'dispose',
};

/// Reads a file from the package root, failing with a useful message when the
/// test is not run from `ui/flutter_ui`.
String _readFromPackageRoot(String relativePath) {
  final file = File(relativePath);
  if (!file.existsSync()) {
    fail(
      'Cannot read $relativePath (cwd: ${Directory.current.path}). '
      'Run flutter test from ui/flutter_ui.',
    );
  }
  return file.readAsStringSync();
}

/// Public member names (methods and getters) declared directly in
/// [className]'s body.
///
/// Deliberately textual: flutter test has no `dart:mirrors`, and the two
/// classes this guard compares are hand-written and formatted by `dart
/// format`, which makes the two-space-indent body scan reliable.
Set<String> _declaredMembers(String source, String className) {
  final lines = source.split('\n');
  final header = RegExp('^class $className[^{]*\\{');
  final start = lines.indexWhere(header.hasMatch);
  if (start < 0) {
    fail('Class $className not found in the parsed source.');
  }
  final names = <String>{};
  for (var i = start + 1; i < lines.length; i++) {
    final line = lines[i];
    // A closing brace at column 0 ends the class body.
    if (line == '}') break;
    // Member declarations sit at exactly two spaces; anything deeper is a
    // nested statement or parameter continuation.
    if (!line.startsWith('  ') || line.startsWith('   ')) continue;
    final text = line.trim();
    if (text.isEmpty || text.startsWith('//') || text.startsWith('@')) {
      continue;
    }
    if (RegExp(
      r'^(static|final|late|const|var|return|factory|if|for|while|assert)\b',
    ).hasMatch(text)) {
      continue;
    }
    // Constructor of the class under inspection.
    if (text.startsWith(className)) continue;
    final getter = RegExp(
      r'^[\w<>?,.\s]+\s+get\s+([A-Za-z_]\w*)',
    ).firstMatch(text);
    if (getter != null) {
      names.add(getter.group(1)!);
      continue;
    }
    final method = RegExp(
      r'^[\w<>?,.\s]+?\s+([A-Za-z_]\w*)\s*(?:<[^>]*>)?\s*\(',
    ).firstMatch(text);
    if (method == null) continue;
    final name = method.group(1)!;
    if (name.startsWith('_')) continue;
    names.add(name);
  }
  return names;
}

/// Counting dio adapter: records every request the client attempts and fails
/// it, so a request can never be mistaken for a harmless no-op.
class _CountingAdapter implements HttpClientAdapter {
  final List<String> requests = <String>[];

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<List<int>>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    requests.add('${options.method} ${options.uri}');
    return ResponseBody.fromString('{}', 500);
  }

  @override
  void close({bool force = false}) {}
}

void main() {
  group('SdkApiClient fake surface contract', () {
    test('HermeticSdkClient overrides every public SdkApiClient method', () {
      final sdkSource = _readFromPackageRoot(_sdkSourcePath);
      final fakeSource = _readFromPackageRoot(_fakeBasePath);

      final sdkMembers = _declaredMembers(sdkSource, _sdkClassName);
      final fakeMembers = _declaredMembers(fakeSource, _fakeBaseClassName);

      // Parser sanity floor: a broken scan must not turn this test vacuous.
      // SdkApiClient carries well over a hundred public methods today; if the
      // parser stops matching, this fails instead of silently comparing two
      // empty sets.
      expect(
        sdkMembers.length,
        greaterThan(100),
        reason:
            'Source scan of $_sdkSourcePath found only '
            '${sdkMembers.length} public members - the parser or the file '
            'layout changed. Fix the guard before trusting it.',
      );
      expect(fakeMembers.length, greaterThan(100));

      final missing = sdkMembers
          .difference(fakeMembers)
          .difference(_inheritedMembers);
      expect(
        missing,
        isEmpty,
        reason:
            'SdkApiClient grew method(s) that $_fakeBaseClassName does not '
            'override: ${missing.toList()..sort()}. Every test fake extends '
            'the shared offline base, so an un-overridden method would fall '
            'through to the real dio client and hang the widget suite under '
            'its fake clock. Add the override to $_fakeBasePath (empty '
            'collection/map/string default, null for optional payloads) or '
            'justify the inheritance in _inheritedMembers.',
      );

      final phantom = fakeMembers.difference(sdkMembers);
      expect(
        phantom,
        isEmpty,
        reason:
            '$_fakeBaseClassName overrides member(s) that SdkApiClient does '
            'not declare: ${phantom.toList()..sort()}. Either the SDK method '
            'was renamed (update the base) or the override suppresses a '
            'compiler error the real class does not have.',
      );
    });

    test('no test double extends or implements SdkApiClient directly', () {
      final offenders = <String>[];
      // A class declaration whose header names SdkApiClient - any
      // combination of extends/implements/mixin application. Anchored on
      // `class` so prose, test names and string literals do not match.
      final pattern = RegExp(r'\bclass\s+[A-Za-z_]\w*[^{;]*\bSdkApiClient\b');
      final testRoot = Directory('test');
      if (!testRoot.existsSync()) {
        fail('No test/ directory from ${Directory.current.path}.');
      }
      for (final entity in testRoot.listSync(recursive: true)) {
        if (entity is! File || !entity.path.endsWith('.dart')) continue;
        if (entity.path == _fakeBasePath) continue;
        // Strip comment lines first: docs that QUOTE the anti-pattern (like
        // this file's own header) must not be mistaken for declarations.
        final code = entity
            .readAsStringSync()
            .split('\n')
            .where((line) => !line.trimLeft().startsWith('//'))
            .join('\n');
        if (pattern.hasMatch(code)) {
          offenders.add(entity.path);
        }
      }
      expect(
        offenders,
        isEmpty,
        reason:
            'These test files declare a double straight off SdkApiClient: '
            '${offenders.toList()..sort()}. Extend HermeticSdkClient from '
            '$_fakeBasePath instead - a raw subclass inherits the real '
            'dio-backed implementation for every method it does not override, '
            'which is how the shell-sessions widget test hung for minutes '
            'when listCollections() landed.',
      );
    });

    test(
      'the shared fake answers its read surface without any request',
      () async {
        final client = HermeticSdkClient(port: 1);
        addTearDown(client.dispose);
        final adapter = _CountingAdapter();
        client.dio.httpClientAdapter = adapter;

        // Read calls a widget under test can reach through
        // loadSessions() / loadTasks() / loadPlans() plus the neighbouring
        // panels the same fakes back. Every one of these must resolve locally.
        final probe = <String, Future<void> Function()>{
          'listSessions': () => client.listSessions(),
          'listCollections': () => client.listCollections(),
          'listUserThemes': () async {
            await client.listUserThemes();
          },
          'listTasks': () => client.listTasks(),
          'listPlans': () => client.listPlans(),
          'listPlansBySession': () => client.listPlansBySession('s'),
          'listProjects': () => client.listProjects(),
          'listAgents': () => client.listAgents(),
          'listEmployees': () => client.listEmployees(),
          'getSession': () => client.getSession('s'),
          'getMessages': () => client.getMessages('s'),
          'getDaemonStatus': () => client.getDaemonStatus(),
          'healthCheck': () => client.healthCheck(),
          'getDefaultModel': () => client.getDefaultModel(),
          'listPromptsRaw': () => client.listPromptsRaw(),
          'listCustomCommands': () => client.listCustomCommands(),
          'queryMemoryRaw': () => client.queryMemoryRaw(query: 'q'),
          'getRecentMemoriesRaw': () => client.getRecentMemoriesRaw(),
          'getReflectionProposalsRaw': () => client.getReflectionProposalsRaw(),
          'getSkillsRaw': () => client.getSkillsRaw(),
          'listBranches': () => client.listBranches('p'),
          'getProjectStatus': () => client.getProjectStatus('p'),
          'getLiveMetrics': () => client.getLiveMetrics(),
          'getQueueStats': () => client.getQueueStats(),
          'listJobs': () => client.listJobs(),
          'listSchedulerJobs': () => client.listSchedulerJobs(),
          'getActivity': () => client.getActivity(),
          'getActivityRecent': () => client.getActivityRecent(),
          'getActivityOverview': () => client.getActivityOverview(),
          'getIntakeStatus': () => client.getIntakeStatus(),
          'getAgentsRoster': () => client.getAgentsRoster(),
          'getChildTasks': () => client.getChildTasks(sessionId: 's'),
          'listChangesJournal': () => client.listChangesJournal(),
          'listPendingChanges': () => client.listPendingChanges('s'),
          'getTerminalHistoryRaw': () => client.getTerminalHistoryRaw(),
          'getClientConfig': () => client.getClientConfig(),
          'getMainConfig': () => client.getMainConfig(),
        };

        for (final entry in probe.entries) {
          await entry.value();
        }

        expect(
          adapter.requests,
          isEmpty,
          reason:
              'The offline fake sent ${adapter.requests.length} real request(s): '
              '${adapter.requests}. A fake must never touch the transport - '
              'under a widget test that request never completes and the suite '
              'hangs.',
        );

        // Shape check: empty-backend defaults, not nulls or throws.
        expect(await client.listCollections(), isEmpty);
        expect(await client.listSessions(), isEmpty);
        expect(await client.listTasks(), isEmpty);
        expect(await client.listPlans(), isEmpty);
        expect(await client.getDaemonStatus(), isEmpty);
        expect(await client.getClientConfig(), isEmpty);
        expect(await client.getUsageRollup(projectId: 'p'), isNull);
      },
    );
  });
}
