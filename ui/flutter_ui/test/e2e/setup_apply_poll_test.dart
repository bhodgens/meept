// E2E tier: setup section long-running apply polling (issue #582).
//
// When setupApply returns {run_id, status: running} without terminal results,
// the section must poll setupRun(runId) until a terminal snapshot arrives and
// then render its step results. This fake returns pending once and terminal
// on the second poll, and the test asserts the terminal result renders and
// setupRun was called at least twice.

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/settings/setup_section.dart';
import 'package:meept_ui/providers/providers.dart' show sdkClientProvider;

import '../support/hermetic_sdk_client.dart';

class _PollingSetupClient extends HermeticSdkClient {
  _PollingSetupClient() : super(host: 'localhost', port: 8081);

  int planCalls = 0;
  int applyCalls = 0;
  int setupRunCalls = 0;

  @override
  Future<Map<String, dynamic>> setupStatus() async => <String, dynamic>{
    'version': 1,
    'instance_id': 'inst-poll-1',
    'role': 'local',
    'exposure': 'loopback',
    'complete': false,
    'daemon_running': true,
    'checks': <Map<String, dynamic>>[],
  };

  @override
  Future<Map<String, dynamic>> setupCatalog() async => <String, dynamic>{
    'model_sources': <Map<String, dynamic>>[
      <String, dynamic>{
        'id': 'local-llama',
        'source': 'local-llama',
        'provider_id': 'local-gguf',
        'models': <Map<String, dynamic>>[
          <String, dynamic>{
            'id': 'local-gguf/lfm-8b-gguf',
            'name': 'lfm-8b-gguf',
            'recommended': true,
            'size': '4.6 gb',
            'size_bytes': 4939212390,
          },
        ],
      },
    ],
    'providers': <Map<String, dynamic>>[
      <String, dynamic>{'id': 'openai', 'auth': 'api_key'},
    ],
    'hosted': <String, dynamic>{
      'url': 'https://hosted.meept.dev',
      'available': false,
    },
  };

  @override
  Future<Map<String, dynamic>> setupPlan(Map<String, dynamic> options) async {
    planCalls++;
    return <String, dynamic>{
      'id': 'plan-poll-1',
      'options': options,
      'steps': <Map<String, dynamic>>[],
      'warnings': <String>[],
    };
  }

  @override
  Future<Map<String, dynamic>> setupApply(String planId) async {
    applyCalls++;
    // Async apply: the run id arrives before any step results.
    return <String, dynamic>{'run_id': 'r1', 'status': 'running'};
  }

  @override
  Future<Map<String, dynamic>> setupRun(String runId) async {
    setupRunCalls++;
    if (setupRunCalls == 1) {
      return <String, dynamic>{'run_id': runId, 'status': 'running'};
    }
    return <String, dynamic>{
      'run_id': runId,
      'ok': true,
      'results': <Map<String, dynamic>>[
        <String, dynamic>{
          'id': 'config-default-model',
          'status': 'done',
          'message': 'applied',
        },
      ],
      'verify': <String, dynamic>{'checks': <Map<String, dynamic>>[]},
    };
  }
}

Future<void> _pumpUntil(
  WidgetTester tester,
  bool Function() ready, {
  required String what,
  int attempts = 200,
}) async {
  for (var i = 0; i < attempts; i++) {
    await tester.pump(const Duration(milliseconds: 50));
    if (ready()) return;
  }
  fail('setup apply poll e2e: $what never rendered');
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  testWidgets('polls setupRun until terminal and renders the result', (
    tester,
  ) async {
    final client = _PollingSetupClient();
    tester.view.physicalSize = const Size(1400, 4000);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);

    await tester.pumpWidget(
      ProviderScope(
        overrides: [sdkClientProvider.overrideWith((_) => client)],
        child: MaterialApp(home: Scaffold(body: SetupSection())),
      ),
    );
    await tester.pump();

    await _pumpUntil(
      tester,
      () => find.textContaining('lfm-8b-gguf').evaluate().isNotEmpty,
      what: 'catalog load',
    );

    await tester.tap(find.byKey(const ValueKey('setup-preview-plan')));
    await tester.pump();
    await _pumpUntil(
      tester,
      () => find.textContaining('plan-poll-1').evaluate().isNotEmpty,
      what: 'plan preview',
    );
    expect(client.planCalls, 1);

    await tester.tap(find.byKey(const ValueKey('setup-apply-plan')));
    await tester.pump();

    await _pumpUntil(
      tester,
      () => find.textContaining('config-default-model').evaluate().isNotEmpty,
      what: 'terminal apply step result',
    );

    expect(client.applyCalls, 1);
    expect(
      client.setupRunCalls,
      greaterThanOrEqualTo(2),
      reason: 'setupRun must be polled until the run is terminal',
    );
    expect(find.textContaining('config-default-model'), findsWidgets);
    expect(find.textContaining('apply finished'), findsOneWidget);
  });
}
