// E2E tier: setup screen (settings section "setup") + setup SDK flow.
//
// Everything below pumps the REAL SetupSection / SettingsPage widgets against
// a fake SdkApiClient bound through the app's own Riverpod seam
// (sdkClientProvider). No daemon, no sockets, no real HTTP: the fake extends
// HermeticSdkClient and answers every setup endpoint from frozen C4 payload
// shapes (design section 3.5 / internal/setup/types.go).
//
// What each group pins:
//
//   status    an incomplete status renders the setup section from settings and
//             shows "incomplete";
//   catalog   at least one model source entry renders its model label and size;
//   creds     entering a key and submitting calls setupCredentialPut with the
//             key, and NO widget text / controller holds the key afterwards;
//   plan      a plan preview shows changed steps and "***" for secret changes;
//   verify    a verify result renders ok checks.
//
// RED until leaf 02 creates lib/features/settings/setup_section.dart and leaf
// 01 adds the setup* methods to SdkApiClient.

import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/settings/settings_page.dart';
import 'package:meept_ui/features/settings/settings_surface_state.dart';
import 'package:meept_ui/features/settings/setup_section.dart';
import 'package:meept_ui/providers/providers.dart' show sdkClientProvider;

import '../support/hermetic_sdk_client.dart';

// ---------------------------------------------------------------------------
// Frozen C4 / setup engine payload shapes (design 3.5, internal/setup)
// ---------------------------------------------------------------------------

Map<String, dynamic> _incompleteStatus() => <String, dynamic>{
  'version': 1,
  'instance_id': 'inst-e2e-1',
  'role': 'local',
  'exposure': 'loopback',
  'cloud': <String, dynamic>{'join': false},
  'complete': false,
  'daemon_running': true,
  'checks': <Map<String, dynamic>>[],
  'service': <String, dynamic>{
    'installed': false,
    'running': false,
    'scope': 'user',
    'detail': '',
  },
};

Map<String, dynamic> _completeStatus() => <String, dynamic>{
  ..._incompleteStatus(),
  'complete': true,
  'checks': <Map<String, dynamic>>[
    <String, dynamic>{
      'name': 'daemon',
      'ok': true,
      'warn': false,
      'detail': 'running',
    },
  ],
};

Map<String, dynamic> _catalogPayload() => <String, dynamic>{
  'model_sources': <Map<String, dynamic>>[
    <String, dynamic>{
      'id': 'local-llama',
      'source': 'local-llama',
      'provider_id': 'local-gguf',
      'api': 'openai',
      'base_url': 'http://127.0.0.1:8080/v1',
      'env_var': '',
      'no_auth': true,
      'models': <Map<String, dynamic>>[
        <String, dynamic>{
          'id': 'local-gguf/lfm-8b-gguf',
          'name': 'lfm-8b-gguf',
          'recommended': true,
          'local': true,
          'size': '5.2 gb',
          'size_bytes': 5200000000,
        },
      ],
    },
    <String, dynamic>{
      'id': 'local-mlx',
      'source': 'local-mlx',
      'provider_id': 'local-mlx',
      'api': 'openai',
      'base_url': 'http://127.0.0.1:8143/v1',
      'env_var': '',
      'no_auth': true,
      'models': <Map<String, dynamic>>[
        <String, dynamic>{
          'id': 'local-mlx/lfm-combined-sft',
          'name': 'lfm-combined-sft',
          'recommended': false,
          'local': true,
          'size': '4.5 gb',
          'size_bytes': 4500000000,
        },
      ],
    },
    <String, dynamic>{
      'id': 'manual',
      'source': 'manual',
      'provider_id': 'manual',
      'api': 'openai',
      'base_url': '',
      'env_var': '',
      'no_auth': true,
      'models': <Map<String, dynamic>>[],
    },
    <String, dynamic>{
      'id': 'cloud-openai',
      'source': 'cloud',
      'provider_id': 'openai',
      'api': 'openai',
      'base_url': 'https://api.openai.com/v1',
      'env_var': 'OPENAI_API_KEY',
      'no_auth': false,
      'models': <Map<String, dynamic>>[
        <String, dynamic>{
          'id': 'openai/gpt-image-1',
          'name': 'gpt-image-1',
          'recommended': false,
          'local': false,
          'size': '',
          'size_bytes': 0,
        },
      ],
    },
    <String, dynamic>{
      'id': 'cloud-xai',
      'source': 'cloud',
      'provider_id': 'xai',
      'api': 'openai',
      'base_url': 'https://api.x.ai/v1',
      'env_var': 'XAI_API_KEY',
      'no_auth': false,
      'models': <Map<String, dynamic>>[
        <String, dynamic>{
          'id': 'xai/grok-imagine-image-2.0',
          'name': 'grok-imagine-image-2.0',
          'recommended': false,
          'local': false,
          'size': '',
          'size_bytes': 0,
        },
      ],
    },
  ],
  // Mirrors setup.BuildCatalogResponse: every catalog provider in order
  // (deduped by provider id), including the none-auth local/manual ones.
  'providers': <Map<String, dynamic>>[
    <String, dynamic>{'id': 'local-gguf', 'auth': 'none', 'env_var': ''},
    <String, dynamic>{'id': 'local-mlx', 'auth': 'none', 'env_var': ''},
    <String, dynamic>{'id': 'manual', 'auth': 'none', 'env_var': ''},
    <String, dynamic>{
      'id': 'openai',
      'auth': 'api_key',
      'env_var': 'OPENAI_API_KEY',
    },
    <String, dynamic>{'id': 'xai', 'auth': 'api_key', 'env_var': 'XAI_API_KEY'},
  ],
  'hosted': <String, dynamic>{
    'url': 'https://hosted.meept.dev',
    'available': false,
  },
};

// A cloud plan as the engine would build it for model_source=cloud,
// provider_id=openai (the credential step carries a `***` secret change).
Map<String, dynamic> _planPayload() => <String, dynamic>{
  'id': 'plan-e2e-1',
  'options': <String, dynamic>{
    'role': 'local',
    'model_source': 'cloud',
    'model_id': 'openai/gpt-image-1',
    'provider_id': 'openai',
    'exposure': 'loopback',
    'service': <String, dynamic>{'install': false},
    'install_runtime': false,
    'pull_models': false,
    'cloud': <String, dynamic>{'join': false},
  },
  'steps': <Map<String, dynamic>>[
    <String, dynamic>{
      'id': 'config',
      'title': 'configure default model',
      'kind': 'config',
      'action': 'update',
      'changes': <Map<String, dynamic>>[
        <String, dynamic>{
          'path': 'models.json5:model',
          'old': 'old-value-aaa',
          'new': 'new-value-bbb',
          'secret': false,
        },
      ],
      'confirm': false,
      'local_only': false,
    },
    <String, dynamic>{
      'id': 'credential:openai',
      'title': 'store openai credential',
      'kind': 'credential',
      'action': 'create',
      'changes': <Map<String, dynamic>>[
        <String, dynamic>{
          'path': 'credentials.json:openai',
          'old': '',
          'new': '***',
          'secret': true,
        },
      ],
      'confirm': false,
      'local_only': false,
    },
  ],
  'warnings': <String>[],
  'created_at': '2026-12-30T00:00:00Z',
};

Map<String, dynamic> _verifyPayload() => <String, dynamic>{
  'checks': <Map<String, dynamic>>[
    <String, dynamic>{
      'name': 'daemon reachable',
      'ok': true,
      'warn': false,
      'detail': 'daemon responded',
    },
    <String, dynamic>{
      'name': 'model probe',
      'ok': true,
      'warn': false,
      'detail': 'one-token probe succeeded',
    },
  ],
  'model_probe': <String, dynamic>{
    'ok': true,
    'model': 'local-gguf/lfm-8b-gguf',
    'latency_ms': 42,
    'detail': 'answered',
  },
};

// ---------------------------------------------------------------------------
// Fake SDK client (hermetic: extends HermeticSdkClient, no network)
// ---------------------------------------------------------------------------

class _FakeSetupClient extends HermeticSdkClient {
  _FakeSetupClient({
    Map<String, dynamic>? status,
    Map<String, dynamic>? catalog,
    Map<String, dynamic>? plan,
    Map<String, dynamic>? verify,
    Map<String, dynamic>? devicesResponse,
    this.devicesGate,
  }) : _status = status ?? _incompleteStatus(),
       _catalog = catalog ?? _catalogPayload(),
       _plan = plan ?? _planPayload(),
       _verify = verify ?? _verifyPayload(),
       _devicesResponse =
           devicesResponse ??
           <String, dynamic>{
             'devices': <Map<String, dynamic>>[
               <String, dynamic>{'id': 'dev', 'name': 'dev-key'},
             ],
             'revocation_supported': false,
             'note':
                 'single-user install: the dev key backs the single device '
                 'entry and device revocation is unsupported',
           },
       super(host: 'localhost', port: 8081);

  final Map<String, dynamic> _status;
  final Map<String, dynamic> _catalog;
  final Map<String, dynamic> _plan;
  final Map<String, dynamic> _verify;
  final Map<String, dynamic> _devicesResponse;
  final Completer<Map<String, dynamic>>? devicesGate;

  /// When set, [setupStatus] throws it (R2-08 status-unavailable path).
  Object? statusError;

  int statusCalls = 0;
  int catalogCalls = 0;
  int verifyCalls = 0;
  int deviceCalls = 0;
  final List<Map<String, dynamic>> planOptions = <Map<String, dynamic>>[];
  final List<({String provider, String key})> credentialPuts =
      <({String provider, String key})>[];
  final List<String> appliedPlans = <String>[];

  @override
  Future<Map<String, dynamic>> setupStatus() async {
    statusCalls++;
    final err = statusError;
    if (err != null) throw err;
    return _status;
  }

  @override
  Future<Map<String, dynamic>> setupCatalog() async {
    catalogCalls++;
    return _catalog;
  }

  @override
  Future<Map<String, dynamic>> setupPlan(Map<String, dynamic> options) async {
    planOptions.add(Map<String, dynamic>.from(options));
    return _plan;
  }

  @override
  Future<Map<String, dynamic>> setupApply(String planId) async {
    appliedPlans.add(planId);
    return <String, dynamic>{
      'run_id': 'run-e2e-1',
      'ok': true,
      'results': <Map<String, dynamic>>[
        <String, dynamic>{
          'id': 'config-default-model',
          'status': 'done',
          'message': 'applied',
        },
      ],
      'verify': _verify,
    };
  }

  @override
  Future<Map<String, dynamic>> setupRun(String runId) async =>
      <String, dynamic>{
        'run_id': runId,
        'ok': true,
        'results': <Map<String, dynamic>>[],
      };

  @override
  Future<Map<String, dynamic>> setupVerify() async {
    verifyCalls++;
    return _verify;
  }

  @override
  Future<Map<String, dynamic>> setupCredentialGet(String provider) async =>
      <String, dynamic>{
        'provider': provider,
        'present': false,
        'last4': '',
        'source': 'none',
      };

  @override
  Future<Map<String, dynamic>> setupCredentialPut(
    String provider,
    String apiKey,
  ) async {
    credentialPuts.add((provider: provider, key: apiKey));
    return <String, dynamic>{
      'provider': provider,
      'present': true,
      'last4': apiKey.length >= 4
          ? apiKey.substring(apiKey.length - 4)
          : apiKey,
      'source': 'credential-store',
    };
  }

  @override
  Future<Map<String, dynamic>> setupCredentialDelete(String provider) async =>
      <String, dynamic>{
        'provider': provider,
        'present': false,
        'last4': '',
        'source': 'none',
      };

  @override
  Future<Map<String, dynamic>> setupPairCode() async => <String, dynamic>{
    'code': 'abcd1234',
    'expires_at': '2026-12-30T00:05:00Z',
    'tls_fingerprint': 'aa:bb:cc',
    'url': 'https://127.0.0.1:8081',
  };

  @override
  Future<Map<String, dynamic>> setupDevices() async {
    deviceCalls++;
    final gate = devicesGate;
    if (gate != null) return gate.future;
    return _devicesResponse;
  }

  @override
  Future<Map<String, dynamic>> setupRevokeDevice(String id) async =>
      <String, dynamic>{};
}

// ---------------------------------------------------------------------------
// Pumping / interaction helpers
// ---------------------------------------------------------------------------

/// Pump bounded frames (fake clock) until [ready] holds; fail with [what].
Future<void> _pumpUntil(
  WidgetTester tester,
  bool Function() ready, {
  required String what,
  int attempts = 160,
}) async {
  for (var i = 0; i < attempts; i++) {
    await tester.pump(const Duration(milliseconds: 25));
    if (ready()) return;
  }
  fail('setup screen e2e: $what never rendered');
}

void _useTallSurface(WidgetTester tester) {
  tester.view.physicalSize = const Size(1400, 4000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.resetPhysicalSize);
  addTearDown(tester.view.resetDevicePixelRatio);
}

Future<void> _pumpSetupSection(
  WidgetTester tester,
  _FakeSetupClient client,
) async {
  _useTallSurface(tester);
  await tester.pumpWidget(
    ProviderScope(
      overrides: [sdkClientProvider.overrideWith((_) => client)],
      child: const MaterialApp(home: Scaffold(body: SetupSection())),
    ),
  );
  await tester.pump();
}

Future<void> _pumpSettingsPage(
  WidgetTester tester,
  _FakeSetupClient client,
) async {
  _useTallSurface(tester);
  await tester.pumpWidget(
    ProviderScope(
      overrides: [sdkClientProvider.overrideWith((_) => client)],
      child: const MaterialApp(home: Scaffold(body: SettingsPage())),
    ),
  );
  await tester.pump();
}

/// Taps the first clickable ancestor of a Text containing one of [labels],
/// trying labels in priority order so a broad fallback never shadows a
/// specific button label.
Future<void> _tapAction(
  WidgetTester tester,
  List<String> labels,
  String what,
) async {
  for (final label in labels) {
    final textFinder = find.byWidgetPredicate((w) {
      if (w is! Text) return false;
      final text = (w.data ?? w.textSpan?.toPlainText() ?? '').toLowerCase();
      return text.contains(label);
    });
    if (textFinder.evaluate().isEmpty) continue;
    final button = find.ancestor(
      of: textFinder,
      matching: find.byWidgetPredicate(
        (w) =>
            w is ButtonStyleButton ||
            w is MaterialButton ||
            w is InkWell ||
            w is GestureDetector,
      ),
    );
    if (button.evaluate().isEmpty) continue;
    await tester.tap(button.first);
    await tester.pump();
    return;
  }
  fail('setup screen e2e: "$what" action not found (tried labels: $labels)');
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('setup section in settings', () {
    testWidgets('incomplete status renders the setup entry and "incomplete"', (
      tester,
    ) async {
      final client = _FakeSetupClient(status: _incompleteStatus());
      await _pumpSettingsPage(tester, client);

      final setupEntry = find.byKey(const ValueKey('settings-section-setup'));
      await _pumpUntil(
        tester,
        () =>
            setupEntry.evaluate().isNotEmpty ||
            find.text('setup').evaluate().isNotEmpty,
        what: 'settings section entry "setup"',
      );

      final entry = setupEntry.evaluate().isNotEmpty
          ? setupEntry
          : find.text('setup');
      await tester.tap(entry.first);
      await tester.pump();

      await _pumpUntil(
        tester,
        () => find.textContaining('incomplete').evaluate().isNotEmpty,
        what: 'incomplete setup status',
      );
      expect(find.textContaining('incomplete'), findsWidgets);
      expect(
        client.statusCalls,
        greaterThanOrEqualTo(1),
        reason: 'the setup section must read setupStatus()',
      );
    });

    testWidgets('complete status does not show "incomplete"', (tester) async {
      final client = _FakeSetupClient(status: _completeStatus());
      await _pumpSetupSection(tester, client);

      await _pumpUntil(
        tester,
        () => client.statusCalls >= 1,
        what: 'setupStatus call',
      );
      await tester.pump(const Duration(milliseconds: 50));

      expect(find.textContaining('incomplete'), findsNothing);
    });
  });

  group('setup catalog', () {
    testWidgets('lists a model source entry with its size', (tester) async {
      final client = _FakeSetupClient();
      await _pumpSetupSection(tester, client);

      await _pumpUntil(
        tester,
        () => find.textContaining('lfm-8b-gguf').evaluate().isNotEmpty,
        what: 'catalog model label',
      );
      expect(find.textContaining('lfm-8b-gguf'), findsWidgets);

      final sizeFinder = find.textContaining(
        RegExp(r'(4\.8\s*gib|5\.2\s*gb)', caseSensitive: false),
      );
      expect(
        sizeFinder,
        findsWidgets,
        reason: 'the model entry must render its size from the catalog',
      );
      expect(client.catalogCalls, greaterThanOrEqualTo(1));
    });
  });

  group('setup credential entry', () {
    testWidgets(
      'submit sends the key via setupCredentialPut and never renders it',
      (tester) async {
        const secretKey = 'sk-e2e-secret-key-0123456789';
        final client = _FakeSetupClient();
        await _pumpSetupSection(tester, client);

        await _pumpUntil(
          tester,
          () => find
              .byWidgetPredicate((w) => w is TextField && w.obscureText)
              .evaluate()
              .isNotEmpty,
          what: 'obscured api key field',
        );

        final keyField = find.byWidgetPredicate(
          (w) => w is TextField && w.obscureText,
        );
        await tester.enterText(keyField.first, secretKey);
        await tester.pump();

        await _tapAction(tester, const <String>[
          'save key',
          'save credential',
          'update credential',
          'save api key',
          'store key',
          'submit',
          'save',
        ], 'save credential');

        await _pumpUntil(
          tester,
          () => client.credentialPuts.isNotEmpty,
          what: 'setupCredentialPut call',
        );

        expect(client.credentialPuts, hasLength(1));
        final put = client.credentialPuts.single;
        expect(put.key, secretKey);
        expect(
          put.provider,
          'local-gguf',
          reason:
              'the default local-llama source derives provider_id local-gguf, '
              'never a decoupled provider',
        );

        // Give the widget pumps to clear its controller after the response.
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 50));

        // (a) The key is not visible anywhere in the rendered widget tree...
        expect(
          find.textContaining(secretKey),
          findsNothing,
          reason: 'the submitted key must never remain visible in the tree',
        );
        // ...and (b) no live editable controller still holds it.
        for (final editable in tester.widgetList<EditableText>(
          find.byType(EditableText),
        )) {
          expect(
            editable.controller.text.contains(secretKey),
            isFalse,
            reason: 'the credential controller must be cleared after submit',
          );
        }
        // No text widget renders the raw secret either.
        for (final text in tester.widgetList<Text>(find.byType(Text))) {
          final value = text.data ?? text.textSpan?.toPlainText() ?? '';
          expect(
            value.contains(secretKey),
            isFalse,
            reason: 'no Text widget may render the credential',
          );
        }
      },
    );
  });

  group('setup plan preview', () {
    testWidgets('shows changed steps and "***" for secret changes', (
      tester,
    ) async {
      final client = _FakeSetupClient();
      await _pumpSetupSection(tester, client);

      await _pumpUntil(
        tester,
        () => find.textContaining('lfm-8b-gguf').evaluate().isNotEmpty,
        what: 'catalog load before plan preview',
      );

      // Pick the cloud source so the posted options match the cloud plan
      // fixture the fake returns (provider_id must follow the source).
      await tester.tap(
        find.byKey(const ValueKey('setup-model-openai/gpt-image-1')),
      );
      await tester.pump();

      await _tapAction(tester, const <String>[
        'preview plan',
        'generate plan',
        'plan preview',
        'build plan',
        'preview',
      ], 'plan preview');

      await _pumpUntil(
        tester,
        () => find.textContaining('***').evaluate().isNotEmpty,
        what: 'plan preview with redacted secret',
      );

      expect(client.planOptions, isNotEmpty);
      final posted = client.planOptions.last;
      expect(posted['model_source'], 'cloud');
      expect(posted['model_id'], 'openai/gpt-image-1');
      expect(
        posted['provider_id'],
        'openai',
        reason: 'provider_id must be derived from the selected cloud source',
      );
      expect(posted['role'], 'local');
      expect(posted['cloud'], <String, dynamic>{'join': false});
      // Changed (non-secret) step value is rendered...
      expect(
        find.textContaining('new-value-bbb'),
        findsWidgets,
        reason: 'the plan preview must show the changed step value',
      );
      // ...and the secret change is redacted, never a real key.
      expect(find.textContaining('***'), findsWidgets);
    });

    testWidgets('local preview keeps the source provider local-gguf', (
      tester,
    ) async {
      final client = _FakeSetupClient();
      await _pumpSetupSection(tester, client);

      await _pumpUntil(
        tester,
        () => find.textContaining('lfm-8b-gguf').evaluate().isNotEmpty,
        what: 'catalog load before local plan preview',
      );
      await tester.tap(find.byKey(const ValueKey('setup-preview-plan')));
      await tester.pump();
      await _pumpUntil(
        tester,
        () => client.planOptions.isNotEmpty,
        what: 'setupPlan call for local source',
      );
      final posted = client.planOptions.last;
      expect(posted['model_source'], 'local-llama');
      expect(posted['model_id'], 'local-gguf/lfm-8b-gguf');
      expect(
        posted['provider_id'],
        'local-gguf',
        reason: 'local-llama must pair with local-gguf, not another provider',
      );
    });
  });

  group('setup options preserve status', () {
    testWidgets('status role/cloud are preserved in plan options', (
      tester,
    ) async {
      final status = <String, dynamic>{
        ..._completeStatus(),
        'role': 'client',
        'exposure': 'loopback',
        'cloud': <String, dynamic>{
          'join': true,
          'url': 'https://hosted.meept.dev',
        },
      };
      final client = _FakeSetupClient(status: status);
      await _pumpSetupSection(tester, client);

      await _pumpUntil(
        tester,
        () => find.textContaining('lfm-8b-gguf').evaluate().isNotEmpty,
        what: 'catalog load before options check',
      );
      await tester.tap(find.byKey(const ValueKey('setup-preview-plan')));
      await tester.pump();
      await _pumpUntil(
        tester,
        () => client.planOptions.isNotEmpty,
        what: 'setupPlan call preserving status',
      );
      final posted = client.planOptions.last;
      expect(posted['role'], 'client');
      expect(posted['exposure'], 'loopback');
      expect(posted['cloud'], <String, dynamic>{
        'join': true,
        'url': 'https://hosted.meept.dev',
      });
    });

    testWidgets('server + lan status keeps role server and exposure lan', (
      tester,
    ) async {
      final status = <String, dynamic>{
        ..._completeStatus(),
        'role': 'server',
        'exposure': 'lan',
        'cloud': <String, dynamic>{'join': false},
      };
      final client = _FakeSetupClient(status: status);
      await _pumpSetupSection(tester, client);

      await _pumpUntil(
        tester,
        () => find.textContaining('lfm-8b-gguf').evaluate().isNotEmpty,
        what: 'catalog load before server options check',
      );
      await tester.tap(find.byKey(const ValueKey('setup-preview-plan')));
      await tester.pump();
      await _pumpUntil(
        tester,
        () => client.planOptions.isNotEmpty,
        what: 'setupPlan call for server status',
      );
      final posted = client.planOptions.last;
      expect(posted['role'], 'server');
      expect(posted['exposure'], 'lan');
      expect(posted['cloud'], <String, dynamic>{'join': false});
    });
  });

  group('setup manual endpoint', () {
    testWidgets(
      'selecting manual shows endpoint url + model id and posts them to setupPlan',
      (tester) async {
        final client = _FakeSetupClient();
        await _pumpSetupSection(tester, client);

        await _pumpUntil(
          tester,
          () => find
              .byKey(const ValueKey('setup-source-manual'))
              .evaluate()
              .isNotEmpty,
          what: 'manual source entry in catalog',
        );
        // Inputs stay hidden until manual is the selected source.
        expect(
          find.byKey(const ValueKey('setup-manual-base-url')),
          findsNothing,
        );
        expect(
          find.byKey(const ValueKey('setup-manual-model-id')),
          findsNothing,
        );
        expect(
          find.byKey(const ValueKey('setup-manual-api-openai')),
          findsNothing,
        );
        expect(
          find.byKey(const ValueKey('setup-manual-api-anthropic')),
          findsNothing,
        );

        await tester.tap(find.byKey(const ValueKey('setup-source-manual')));
        await tester.pump();

        await _pumpUntil(
          tester,
          () =>
              find
                  .byKey(const ValueKey('setup-manual-base-url'))
                  .evaluate()
                  .isNotEmpty &&
              find
                  .byKey(const ValueKey('setup-manual-model-id'))
                  .evaluate()
                  .isNotEmpty,
          what: 'manual endpoint url + model id inputs',
        );
        expect(find.textContaining('endpoint url'), findsWidgets);
        expect(find.textContaining('model id'), findsWidgets);

        // Transport chooser: openai-compatible (default) or
        // anthropic-compatible.
        expect(
          find.byKey(const ValueKey('setup-manual-api-openai')),
          findsOneWidget,
        );
        expect(
          find.byKey(const ValueKey('setup-manual-api-anthropic')),
          findsOneWidget,
        );
        expect(find.text('openai-compatible'), findsOneWidget);
        expect(find.text('anthropic-compatible'), findsOneWidget);

        const baseUrl = 'http://192.168.1.50:8080/v1';
        const modelId = 'qwen2.5-coder';
        await tester.enterText(
          find.byKey(const ValueKey('setup-manual-base-url')),
          baseUrl,
        );
        await tester.enterText(
          find.byKey(const ValueKey('setup-manual-model-id')),
          modelId,
        );
        await tester.pump();

        // No credential is entered: the api key stays optional for manual.
        await tester.tap(find.byKey(const ValueKey('setup-preview-plan')));
        await tester.pump();
        await _pumpUntil(
          tester,
          () => client.planOptions.isNotEmpty,
          what: 'setupPlan call for manual source',
        );
        final posted = client.planOptions.last;
        expect(posted['model_source'], 'manual');
        expect(posted['provider_id'], 'manual');
        expect(posted['base_url'], baseUrl);
        expect(posted['model_id'], modelId);
        // The default transport is openai.
        expect(posted['api'], 'openai');
        expect(client.credentialPuts, isEmpty);

        // provider/model form is accepted verbatim too; selecting the
        // anthropic transport posts api: 'anthropic'.
        const prefixed = 'openai/gpt-4o-mini';
        await tester.enterText(
          find.byKey(const ValueKey('setup-manual-model-id')),
          prefixed,
        );
        await tester.tap(
          find.byKey(const ValueKey('setup-manual-api-anthropic')),
        );
        await tester.pump();
        await tester.tap(find.byKey(const ValueKey('setup-preview-plan')));
        await tester.pump();
        await _pumpUntil(
          tester,
          () => client.planOptions.length >= 2,
          what: 'second setupPlan call for manual source',
        );
        final second = client.planOptions.last;
        expect(second['model_source'], 'manual');
        expect(second['provider_id'], 'manual');
        expect(second['base_url'], baseUrl);
        expect(second['model_id'], prefixed);
        expect(second['api'], 'anthropic');
      },
    );
  });

  group('setup status unavailable (R2-08)', () {
    testWidgets('failed status load blocks preview/apply with error + retry', (
      tester,
    ) async {
      final client = _FakeSetupClient()
        ..statusError = StateError('status store offline');
      await _pumpSetupSection(tester, client);
      await _pumpUntil(
        tester,
        () => find
            .byKey(const ValueKey('setup-status-unavailable'))
            .evaluate()
            .isNotEmpty,
        what: 'setup-status-unavailable',
      );

      final preview = tester.widget<OutlinedButton>(
        find.byKey(const ValueKey('setup-preview-plan')),
      );
      expect(
        preview.onPressed,
        isNull,
        reason: 'preview must stay disabled without a status snapshot',
      );
      final apply = tester.widget<OutlinedButton>(
        find.byKey(const ValueKey('setup-apply-plan')),
      );
      expect(apply.onPressed, isNull);
      expect(find.textContaining('setup status unavailable'), findsWidgets);
      expect(client.planOptions, isEmpty);

      // Retry loads status+catalog and re-enables preview.
      client.statusError = null;
      await tester.tap(find.byKey(const ValueKey('setup-status-retry')));
      await tester.pump();
      await _pumpUntil(
        tester,
        () => find.textContaining('lfm-8b-gguf').evaluate().isNotEmpty,
        what: 'catalog after status retry',
      );
      expect(
        find.byKey(const ValueKey('setup-status-unavailable')),
        findsNothing,
      );
      final retryPreview = tester.widget<OutlinedButton>(
        find.byKey(const ValueKey('setup-preview-plan')),
      );
      expect(retryPreview.onPressed, isNotNull);
      expect(client.statusCalls, greaterThanOrEqualTo(2));
    });
  });

  group('setup pairing', () {
    testWidgets('loads devices on mount, honors revocation_supported', (
      tester,
    ) async {
      final gate = Completer<Map<String, dynamic>>();
      final client = _FakeSetupClient(devicesGate: gate);
      await _pumpSetupSection(tester, client);

      await _pumpUntil(
        tester,
        () => find
            .byKey(const ValueKey('setup-devices-loading'))
            .evaluate()
            .isNotEmpty,
        what: 'loading devices state before roster resolves',
      );
      expect(find.text('no paired devices'), findsNothing);

      gate.complete(<String, dynamic>{
        'devices': <Map<String, dynamic>>[
          <String, dynamic>{'id': 'dev', 'name': 'dev-key'},
        ],
        'revocation_supported': false,
        'note': 'single-user install: revocation unsupported',
      });
      await _pumpUntil(
        tester,
        () => find.text('dev-key').evaluate().isNotEmpty,
        what: 'device roster row',
      );
      expect(client.deviceCalls, 1);
      expect(find.text('no paired devices'), findsNothing);
      expect(find.text('revoke'), findsNothing);
      expect(find.byKey(const ValueKey('setup-devices-note')), findsOneWidget);
    });

    testWidgets('renders revoke only when revocation_supported is true', (
      tester,
    ) async {
      final client = _FakeSetupClient(
        devicesResponse: <String, dynamic>{
          'devices': <Map<String, dynamic>>[
            <String, dynamic>{'id': 'device-1', 'name': 'laptop'},
          ],
          'revocation_supported': true,
        },
      );
      await _pumpSetupSection(tester, client);

      await _pumpUntil(
        tester,
        () => find.text('laptop').evaluate().isNotEmpty,
        what: 'multi-user device row',
      );
      expect(
        find.byKey(const ValueKey('setup-revoke-device-1')),
        findsOneWidget,
      );
    });
  });

  group('setup verify', () {
    testWidgets('renders ok verify checks', (tester) async {
      final client = _FakeSetupClient();
      await _pumpSetupSection(tester, client);

      await _pumpUntil(
        tester,
        () => find.textContaining('lfm-8b-gguf').evaluate().isNotEmpty,
        what: 'catalog load before verify',
      );

      await _tapAction(tester, const <String>[
        'run verify',
        'verify setup',
        'verify now',
        'run checks',
        'verify',
      ], 'verify');

      await _pumpUntil(
        tester,
        () => find.textContaining('daemon reachable').evaluate().isNotEmpty,
        what: 'verify checks',
      );

      expect(client.verifyCalls, greaterThanOrEqualTo(1));
      expect(find.textContaining('daemon reachable'), findsOneWidget);
      expect(find.textContaining('model probe'), findsWidgets);
      expect(
        find.textContaining('ok'),
        findsWidgets,
        reason: 'an ok verify result must render its ok status',
      );
    });
  });

  group('first-run pending settings section', () {
    testWidgets(
      'pending initial section opens setup once, then lands on the default',
      (tester) async {
        _useTallSurface(tester);
        final client = _FakeSetupClient();
        final container = ProviderContainer(
          overrides: [sdkClientProvider.overrideWith((_) => client)],
        );
        addTearDown(container.dispose);
        container.read(initialSettingsSectionProvider.notifier).state = 'setup';

        await tester.pumpWidget(
          UncontrolledProviderScope(
            container: container,
            child: const MaterialApp(home: Scaffold(body: SettingsPage())),
          ),
        );
        await tester.pump();

        await _pumpUntil(
          tester,
          () => find
              .textContaining('pick the default model source')
              .evaluate()
              .isNotEmpty,
          what: 'setup section selected from pending first-run handoff',
        );
        await tester.pump(const Duration(milliseconds: 50));
        expect(
          container.read(initialSettingsSectionProvider),
          isNull,
          reason: 'the pending section handoff is one-shot',
        );

        // A later mount must land on the normal first section, not setup.
        await tester.pumpWidget(const SizedBox.shrink());
        await tester.pump();
        await tester.pumpWidget(
          UncontrolledProviderScope(
            container: container,
            child: const MaterialApp(
              home: Scaffold(
                body: SettingsPage(key: ValueKey('settings-second-mount')),
              ),
            ),
          ),
        );
        await tester.pump();
        await _pumpUntil(
          tester,
          () => find
              .byKey(const ValueKey('settings-section-setup'))
              .evaluate()
              .isNotEmpty,
          what: 'settings hub on second mount',
        );
        await tester.pump(const Duration(milliseconds: 50));
        expect(
          find.textContaining('pick the default model source'),
          findsNothing,
          reason: 'the setup section opens only on the first-run mount',
        );
      },
    );
  });
}
