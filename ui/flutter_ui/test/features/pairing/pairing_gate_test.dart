// Widget tests for the first-run pairing gate (lib/features/pairing/).
//
// The pairing gate is an AUTH surface with zero prior coverage: it is the
// first thing a distribution build renders when it has no API key, it takes
// the daemon's one-time pairing code, and it stores the returned dev key.
// These tests pin the safe postures:
//
//   boots-leg     the un-paired default render (headline, explainer, code
//                 field, pair button) and the empty-code client-side gate;
//   happy path    enter code -> POST /api/v1/pair/exchange recorded on the
//                 REAL dart:io HTTP surface against a loopback stub ->
//                 onPaired fires (paired state);
//   failure path  the stub rejects -> the explicit inline error renders,
//                 no onPaired, and no key written to storage;
//   auth hygiene  in the error state no rendered Text anywhere in the tree
//                 leaks the submitted code or any key-like string.
//
// Stub pattern: a loopback HTTP stub daemon (pairing_harness.dart) speaks
// the pairing endpoint's wire shapes; the process-global HttpClient is a
// recording spy that forwards (the repo-wide hermetic guard in
// test/flutter_test_config.dart is swapped out for this file's isolate
// only). Storage runs on SharedPreferences.setMockInitialValues; the
// keychain MethodChannel is stubbed in-memory. The dev-key file read is
// redirected to a nonexistent probe path via an IOOverrides zone around
// every test body, so the desktop auto-pair cannot pick up the developer
// machine's real $HOME/.meept/dev_key.
import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/core/constants.dart';
import 'package:meept_ui/features/pairing/pairing_gate.dart';
import 'package:meept_ui/services/daemon_cert_pinner.dart';
import 'package:meept_ui/services/storage_service.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'pairing_harness.dart';

const MethodChannel _secureStorageChannel = MethodChannel(
  'plugins.it_nomads.com/flutter_secure_storage',
);

const String _secretCode = 'ABCD-1234-EF78';
const String _secretKey = 'devkey-9f8e7d6c5b4a';

/// In-memory keychain backing the stubbed secure-storage channel so the
/// happy path can prove the exchanged key was persisted.
///
/// WHY A STUB HERE (and why that is still a real-storage assertion): the
/// app's real keychain seam is the flutter_secure_storage METHOD CHANNEL —
/// a native iOS/macOS plugin that has no implementation inside the widget
/// test process, so a handler for `plugins.it_nomads.com/
/// flutter_secure_storage` is the only way those writes can be observed.
/// That stub IS the channel boundary. The OTHER half of the real seam —
/// the SharedPreferences write that StorageService.setApiKey performs on
/// every successful store — needs no stubbing at all: the mock-backed
/// SharedPreferences instance is the genuine plugin code path
/// (SharedPreferencesPlugin data store, mocked values), and the storage
/// tests below assert through it in addition to this map.
final Map<String, String> _keychain = <String, String>{};

void _installSecureStorageStub() {
  TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
      .setMockMethodCallHandler(_secureStorageChannel, (call) async {
        switch (call.method) {
          case 'read':
            return _keychain[call.arguments['key'] as String];
          case 'write':
            _keychain[call.arguments['key'] as String] =
                call.arguments['value'] as String;
            return null;
          case 'delete':
          case 'deleteAll':
            _keychain.clear();
            return null;
          case 'readAll':
            return Map<String, String>.of(_keychain);
          case 'containsKey':
            return _keychain.containsKey(call.arguments['key'] as String);
          default:
            return null;
        }
      });
}

/// Every finder for plain Text widgets in the pumped tree, flattened to
/// their strings (RichText spans are out of scope: the gate renders plain
/// Text/labels/hints/errorText, and the hygiene claim is about what the
/// user SEES — a span finder would be an extension, not a contradiction).
List<String> _allRenderedTexts(WidgetTester tester) {
  return tester
      .widgetList<Text>(find.byType(Text))
      .map((t) => t.data ?? '')
      .toList();
}

/// IOOverrides that makes the dev-key file read (`File('$home/.meept/dev_key')
/// .readAsString()` inside platform_helpers.dart's readFileNative) return
/// "file not found" IN THIS TEST ZONE, without touching the machine's real
/// `$HOME/.meept/dev_key`. dart:io's Platform.environment is immutable, so
/// IOOverrides.createFile is the available lever: every File the code under
/// test creates for the dev-key path resolves to a nonexistent temp path.
final class _NoDevKeyHomeOverrides extends IOOverrides {
  String? _devKeyPath;

  /// The path readFileNative would probe on THIS machine (resolved lazily
  /// from the real HOME once).
  bool isDevKeyPath(String path) {
    _devKeyPath ??=
        '${Platform.environment['HOME'] ?? Platform.environment['USERPROFILE'] ?? ''}/.meept/dev_key';
    return path == _devKeyPath;
  }

  @override
  File createFile(String path) {
    if (isDevKeyPath(path)) {
      // Redirect the read to an empty temp dir: exists() -> false, the
      // exact "no dev key on this machine" posture the gate must handle.
      return File(
        Directory.systemTemp.createTempSync('pairing_no_devkey_').path,
      );
    }
    return super.createFile(path);
  }
}

final _noDevKeyOverrides = _NoDevKeyHomeOverrides();

/// The IOOverrides.createFile lever used by every zone in this file: the
/// dev-key path resolves to a nonexistent probe file (exists() -> false →
/// readFileNative returns null → auto-pair declines), everything else is
/// untouched.
File _devKeyAwareCreateFile(String path) =>
    _noDevKeyOverrides.isDevKeyPath(path)
    ? _devKeyProbeFile()
    : _noDevKeyOverrides.createFile(path);

/// A nonexistent probe path the dev-key read resolves to (exists() -> false
/// → readFileNative returns null → auto-pair declines). The probe path is a
/// FIXED nonexistent location under the system temp dir — no timer-based
/// cleanup (a created Timer fails widget tests at teardown with "A Timer is
/// still pending" under fake_async), and nothing is ever written there.
File _devKeyProbeFile() {
  return File('${Directory.systemTemp.path}/pairing_test_no_such_dev_key');
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  installPairingHttpSpy();
  _installSecureStorageStub();

  setUpAll(() async {
    // The pairing client pins to the daemon cert fingerprint and fails closed
    // without one (SEC-2). Seed the pinner with the stub daemon's fixture
    // cert fingerprint so the real loopback TLS handshake is trusted.
    DaemonCertPinner.setFingerprintForTesting(pairingFixtureCertFingerprint());
    // Storage must be initialized BEFORE the gate mounts: _tryAutoPair
    // bails out on an uninitialized singleton (web/failed-storage
    // posture) and never reaches the dev-key file read.
    SharedPreferences.setMockInitialValues(<String, Object>{});
    await IOOverrides.runZoned(
      () => StorageService.instance.init(),
      createFile: _devKeyAwareCreateFile,
    );
  });

  tearDownAll(DaemonCertPinner.invalidate);

  tearDown(() async {
    _keychain.clear();
    PairingHttpClientSpy.clearRequests();
  });

  setUp(() async {
    // Isolate the SHARED singleton storage between tests: the happy path
    // writes the key through the real seam (prefs + keychain + cache), and
    // StorageService is a process-global singleton whose SharedPreferences
    // instance is cached by the plugin across tests in this isolate. Clear
    // all three layers so a failure-path test can never observe a key left
    // by an earlier test (and the storage-level hygiene pins below mean
    // what they say).
    _keychain.clear();
    await IOOverrides.runZoned(
      () => StorageService.instance.clearApiKey(),
      createFile: _devKeyAwareCreateFile,
    );
  });

  /// Run [body] inside the no-dev-key zone so the gate's desktop auto-pair
  /// branch sees an empty home: the gate must reach the CODE form even when
  /// the developer machine running the tests has a real
  /// `$HOME/.meept/dev_key`. The WHOLE body is wrapped (not just setUp)
  /// because the gate's post-frame callback fires while the tester pumps
  /// frames DURING the body — the zone must be active then. Platform
  /// channels (keychain stub) and loopback sockets stay fully functional
  /// inside IOOverrides zones (probed: exists() -> false through the
  /// override, timers/async gaps keep the zone active).
  Future<void> runWithoutDevKey(Future<void> Function() body) {
    return IOOverrides.runZoned(body, createFile: _devKeyAwareCreateFile);
  }

  /// Pumps frames and yields REAL time until [ready] holds, bounded. The
  /// gate's exchange and its dev-key auto-pair are real loopback/filesystem
  /// work, so the deterministic signal is an OBSERVABLE OUTCOME (the row
  /// rendered, the callback fired), never a fixed sleep: a fixed delay is a
  /// race under load and a fixed `pumpAndSettle` can stop one frame before
  /// the outcome is built.
  Future<void> waitForOutcome(
    WidgetTester tester,
    bool Function() ready, {
    Duration timeout = const Duration(seconds: 10),
  }) async {
    final deadline = DateTime.now().add(timeout);
    while (DateTime.now().isBefore(deadline)) {
      await tester.pump();
      if (ready()) return;
      await Future<void>.delayed(const Duration(milliseconds: 10));
    }
    fail('pairing: the expected outcome never rendered within $timeout');
  }

  Future<void> pumpGate(
    WidgetTester tester, {
    required VoidCallback onPaired,
    bool Function(String host)? confirmRequired,
  }) async {
    // The whole pump window runs inside tester.runAsync (e2e-tier
    // discipline, gui_chat_branch_chip_test.dart): the gate's post-frame
    // auto-pair read + any real loopback I/O must land in REAL time —
    // under the widget-test fake clock dio responses never arrive and their
    // timeout Timers stay pending and fail teardown.
    await tester.runAsync(() async {
      await tester.pumpWidget(
        ProviderScope(
          child: MaterialApp(
            home: PairingGate(
              onPaired: onPaired,
              confirmRequired: confirmRequired,
            ),
          ),
        ),
      );
      // Wait for the gate's own idle posture to be rendered (the code form)
      // instead of sleeping a fixed 100ms and hoping the post-frame
      // auto-pair read finished first.
      await waitForOutcome(
        tester,
        () => find
            .widgetWithText(TextFormField, 'pairing code')
            .evaluate()
            .isNotEmpty,
      );
      // Let the dev-key probe's real filesystem read drain so its
      // continuation cannot land inside the NEXT test's body.
      await Future<void>.delayed(const Duration(milliseconds: 20));
    });
    // Flush the widget-side continuations (post-frame callback rendering).
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 50));
  }

  /// Enter [code] into the pairing field and tap `pair`, holding the whole
  /// interaction inside one real-time runAsync window (see pumpGate), and
  /// wait for the WIDGET-SIDE outcome ([ready]) rather than for the request
  /// to reach the stub. Waiting on the wire alone leaves the response half
  /// delivered: the exchange still has to travel back and be rendered, and
  /// that is precisely the race that flaked under parallel load.
  Future<void> submitCode(
    WidgetTester tester,
    String code, {
    required bool Function() ready,
  }) async {
    await tester.runAsync(() async {
      await tester.enterText(
        find.widgetWithText(TextFormField, 'pairing code'),
        code,
      );
      // enterText schedules a frame; pump once so the controller state and
      // the button's enabled state are current before the tap.
      await tester.pump();
      await tester.tap(find.text('pair'));
      await waitForOutcome(tester, ready);
    });
  }

  group('PairingGate boots-leg', () {
    testWidgets(
      'un-paired user sees the safe default posture: headline, explainer, '
      'code field, and pair button; no paired state',
      (tester) => runWithoutDevKey(() async {
        var pairedCalled = false;
        await pumpGate(tester, onPaired: () => pairedCalled = true);

        // The four fixed elements of the gate's idle posture.
        expect(find.text('pair with daemon'), findsOneWidget);
        expect(
          find.textContaining('no api key yet'),
          findsOneWidget,
          reason: 'the explainer tells the user why they are here',
        );
        expect(find.text('pairing code'), findsOneWidget);
        expect(find.text('pair'), findsOneWidget);

        // Still gated: success was never signalled.
        expect(
          pairedCalled,
          isFalse,
          reason: 'an un-paired gate must not fire onPaired',
        );
        // The posture is the INPUT form, not a paired/spun state.
        expect(find.byType(CircularProgressIndicator), findsNothing);
      }),
    );

    testWidgets(
      'submitting an empty code is refused client-side: no client call, '
      'inline validator error, still gated',
      (tester) => runWithoutDevKey(() async {
        var pairedCalled = false;
        await pumpGate(tester, onPaired: () => pairedCalled = true);

        await tester.tap(find.text('pair'));
        await tester.pump(const Duration(milliseconds: 50));

        expect(
          find.text('enter the pairing code'),
          findsOneWidget,
          reason: 'the form validator names the problem inline',
        );
        expect(
          PairingHttpClientSpy.requestCount,
          0,
          reason: 'an empty code must not reach the daemon',
        );
        expect(pairedCalled, isFalse);
      }),
    );
  });

  group('PairingGate happy path', () {
    testWidgets(
      'enter code -> pair -> POST /api/v1/pair/exchange with the code -> '
      'key persisted -> onPaired fires (paired state)',
      (tester) => runWithoutDevKey(() async {
        final daemon =
            await tester.runAsync(PairingStubDaemon.start) ??
            (await PairingStubDaemon.start());
        addTearDown(daemon.dispose);
        daemon
          ..exchangeStatus = 200
          ..exchangeBody = <String, dynamic>{'api_key': _secretKey};

        // Point PairingService at the stub: exchange() reads host/port from
        // storage first (setApiHost/setApiPort) and appends /api/v1/...
        await tester.runAsync(() async {
          await StorageService.instance.setApiHost('127.0.0.1');
          await StorageService.instance.setApiPort(daemon.port);
        });
        addTearDown(() async {
          await StorageService.instance.setApiHost('localhost');
          await StorageService.instance.setApiPort(8081);
        });

        var pairedCalled = false;
        await pumpGate(tester, onPaired: () => pairedCalled = true);

        // The exchange is a real loopback round-trip held inside one
        // real-time window; then pump so the widget-side continuations
        // (setState -> onPaired) flush.
        await submitCode(tester, '  $_secretCode  ', ready: () => pairedCalled);
        await tester.pumpAndSettle();

        // 1. The expected client call was recorded — on the REAL dart:io
        //    HTTP surface (the spy) AND at the wire (the stub's own log).
        final spyCalls = PairingHttpClientSpy.requests;
        expect(spyCalls, isNotEmpty, reason: 'the exchange must hit HTTP');
        expect(spyCalls.where((c) => c['method'] == 'POST'), isNotEmpty);
        final wireCalls = daemon.requests;
        expect(wireCalls.length, 1);
        expect(wireCalls.single['method'], 'POST');
        expect(wireCalls.single['path'], '/api/v1/pair/exchange');
        expect(
          (wireCalls.single['body'] as Map)['code'],
          _secretCode,
          reason: 'the code is sent TRIMMED exactly as entered plus whitespace',
        );

        // 2. Paired state: the gate handed off to the app shell.
        expect(
          pairedCalled,
          isTrue,
          reason: 'successful exchange must fire onPaired',
        );

        // 3. The returned key was persisted through the REAL StorageService
        //    seam — BOTH backends the app writes (the keychain method-
        //    channel stub AND the mock-backed SharedPreferences instance,
        //    the genuine plugin path) plus the synchronous cache the app
        //    reads.
        expect(
          _keychain[AppConstants.apiKeyPref],
          _secretKey,
          reason:
              'the exchanged dev key must reach the keychain '
              '(${AppConstants.apiKeyPref}), not be dropped',
        );
        expect(StorageService.instance.getApiKey(), _secretKey);
        // The prefs half of the seam, read straight from the plugin data
        // store (not via StorageService's in-memory cache).
        final prefs = await SharedPreferences.getInstance();
        expect(
          prefs.getString(AppConstants.apiKeyPref),
          _secretKey,
          reason: 'setApiKey dual-writes prefs; that half must land too',
        );
      }),
    );
  });

  group('PairingGate failure path', () {
    testWidgets(
      'daemon rejects the code -> explicit inline error renders (not a '
      'silent blank), still gated, no key written',
      (tester) => runWithoutDevKey(() async {
        final daemon =
            await tester.runAsync(PairingStubDaemon.start) ??
            (await PairingStubDaemon.start());
        addTearDown(daemon.dispose);
        daemon
          ..exchangeStatus = 403
          ..exchangeBody = <String, dynamic>{
            'error': 'invalid_code',
            'message': 'invalid or expired pairing code',
          };

        await tester.runAsync(() async {
          await StorageService.instance.setApiHost('127.0.0.1');
          await StorageService.instance.setApiPort(daemon.port);
        });
        addTearDown(() async {
          await StorageService.instance.setApiHost('localhost');
          await StorageService.instance.setApiPort(8081);
        });

        var pairedCalled = false;
        await pumpGate(tester, onPaired: () => pairedCalled = true);

        await submitCode(
          tester,
          _secretCode,
          // The rendered daemon message IS the outcome: waiting for the
          // stub to log the request would return before the response was
          // decoded and painted.
          ready: () => find
              .text('invalid or expired pairing code')
              .evaluate()
              .isNotEmpty,
        );
        await tester.pumpAndSettle();

        // Explicit error surface: the daemon's lowercase message lands in
        // the field's errorText (rendered Text), not a silent blank.
        expect(
          find.text('invalid or expired pairing code'),
          findsOneWidget,
          reason: 'a rejection must render an explicit error message',
        );
        expect(
          find.text('pair with daemon'),
          findsOneWidget,
          reason: 'the gate stays up',
        );

        // Still gated, key NOT written — pinned at the STORAGE LAYER:
        // neither the keychain nor the SharedPreferences plugin store may
        // hold the key after a failed exchange (extends the render-level
        // hygiene pin in the auth-hygiene group below).
        expect(pairedCalled, isFalse);
        expect(_keychain[AppConstants.apiKeyPref], isNull);
        expect(_keychain, isEmpty, reason: 'nothing at all in the keychain');
        final prefsAfterFailure = await SharedPreferences.getInstance();
        expect(
          prefsAfterFailure.getString(AppConstants.apiKeyPref),
          isNull,
          reason: 'the prefs half of the seam must stay empty on failure',
        );
        expect(StorageService.instance.getApiKey(), isNull);

        // And the button is usable again (busy spinner cleared).
        expect(find.byType(CircularProgressIndicator), findsNothing);
        expect(
          tester.widget<FilledButton>(find.byType(FilledButton)).onPressed,
          isNotNull,
        );
      }),
    );
  });

  group('PairingGate auth hygiene', () {
    testWidgets(
      'in the error state no rendered Text leaks the pairing code or any '
      'key-like string',
      (tester) => runWithoutDevKey(() async {
        final daemon =
            await tester.runAsync(PairingStubDaemon.start) ??
            (await PairingStubDaemon.start());
        addTearDown(daemon.dispose);
        daemon
          ..exchangeStatus = 403
          ..exchangeBody = <String, dynamic>{
            'error': 'invalid_code',
            'message': 'invalid or expired pairing code',
          };

        await tester.runAsync(() async {
          await StorageService.instance.setApiHost('127.0.0.1');
          await StorageService.instance.setApiPort(daemon.port);
        });
        addTearDown(() async {
          await StorageService.instance.setApiHost('localhost');
          await StorageService.instance.setApiPort(8081);
        });

        var pairedCalled = false;
        await pumpGate(tester, onPaired: () => pairedCalled = true);

        await submitCode(
          tester,
          _secretCode,
          ready: () => find
              .text('invalid or expired pairing code')
              .evaluate()
              .isNotEmpty,
        );
        await tester.pumpAndSettle();

        // Sanity: the error state is actually rendered.
        expect(find.text('invalid or expired pairing code'), findsOneWidget);

        // The secret code must appear in NO rendered Text widget. It
        // legitimately lives INSIDE the editable field's controller (the
        // user typed it); the hygiene claim is that no TEXT renders it.
        for (final text in _allRenderedTexts(tester)) {
          expect(
            text.contains(_secretCode),
            isFalse,
            reason: 'rendered Text leaks the pairing code: "$text"',
          );
        }
        // No key-like string either (the exchange failed, so no key was
        // issued — assert nothing resembling one is rendered).
        for (final text in _allRenderedTexts(tester)) {
          expect(
            text.contains(_secretKey),
            isFalse,
            reason: 'rendered Text leaks a key-like string: "$text"',
          );
        }
        expect(pairedCalled, isFalse);
      }),
    );
  });

  group('PairingGate invalid/expired code rejection', () {
    /// Shared helper: script the stub to reject an expired code and submit
    /// the (well-shaped but stale) code once.
    Future<({PairingStubDaemon daemon, bool pairedCalled})> rejectExpiredCode(
      WidgetTester tester,
    ) async {
      final daemon =
          await tester.runAsync(PairingStubDaemon.start) ??
          (await PairingStubDaemon.start());
      addTearDown(daemon.dispose);
      daemon
        ..exchangeStatus = 410
        ..exchangeBody = <String, dynamic>{
          'error': 'code_expired',
          'message': 'pairing code expired — run the daemon for a fresh one',
        };

      await tester.runAsync(() async {
        await StorageService.instance.setApiHost('127.0.0.1');
        await StorageService.instance.setApiPort(daemon.port);
      });
      addTearDown(() async {
        await StorageService.instance.setApiHost('localhost');
        await StorageService.instance.setApiPort(8081);
      });

      var pairedCalled = false;
      await pumpGate(tester, onPaired: () => pairedCalled = true);
      await submitCode(
        tester,
        _secretCode,
        ready: () =>
            find.textContaining('pairing code expired').evaluate().isNotEmpty,
      );
      await tester.pumpAndSettle();
      return (daemon: daemon, pairedCalled: pairedCalled);
    }

    testWidgets(
      'an expired code (410 code_expired) is rejected client-side: the '
      'daemon message renders inline, the gate stays up, onPaired never '
      'fires, and the code is not auto-retried',
      (tester) => runWithoutDevKey(() async {
        final (:daemon, :pairedCalled) = await rejectExpiredCode(tester);

        // Sanity: the exchange actually hit the wire once.
        expect(daemon.requestCount, 1);
        expect(daemon.requests.single['path'], '/api/v1/pair/exchange');

        // The daemon's message (lowercased by PairingService) renders
        // explicitly — not a silent blank, not a generic error.
        expect(
          find.text('pairing code expired — run the daemon for a fresh one'),
          findsOneWidget,
          reason: 'an expired code must name the expiry, not fail silently',
        );
        expect(find.text('pair with daemon'), findsOneWidget);
        expect(pairedCalled, isFalse);

        // The single-shot code was NOT resent behind the user's back.
        expect(
          daemon.requestCount,
          1,
          reason: 'a consumed code must never be auto-retried',
        );
        // The field still holds the typed code so the user can replace it.
        expect(
          tester.widget<TextFormField>(
            find.widgetWithText(TextFormField, 'pairing code'),
          ),
          isNotNull,
        );
      }),
    );

    testWidgets(
      'a malformed success shape (200 without api_key) is refused: no key '
      'lands in storage and the explicit no-key error renders',
      (tester) => runWithoutDevKey(() async {
        final daemon =
            await tester.runAsync(PairingStubDaemon.start) ??
            (await PairingStubDaemon.start());
        addTearDown(daemon.dispose);
        daemon
          ..exchangeStatus = 200
          ..exchangeBody = <String, dynamic>{'unexpected': 'shape'};

        await tester.runAsync(() async {
          await StorageService.instance.setApiHost('127.0.0.1');
          await StorageService.instance.setApiPort(daemon.port);
        });
        addTearDown(() async {
          await StorageService.instance.setApiHost('localhost');
          await StorageService.instance.setApiPort(8081);
        });

        var pairedCalled = false;
        await pumpGate(tester, onPaired: () => pairedCalled = true);
        await submitCode(
          tester,
          _secretCode,
          ready: () => find
              .textContaining('daemon returned no key')
              .evaluate()
              .isNotEmpty,
        );
        await tester.pumpAndSettle();

        // PairingService's shape check names the problem explicitly.
        expect(
          find.textContaining('daemon returned no key'),
          findsOneWidget,
          reason: 'a 200 without a key must be refused, not stored',
        );
        expect(pairedCalled, isFalse);
        // Nothing touched the storage layer.
        expect(_keychain[AppConstants.apiKeyPref], isNull);
        final prefs = await SharedPreferences.getInstance();
        expect(prefs.getString(AppConstants.apiKeyPref), isNull);
        expect(StorageService.instance.getApiKey(), isNull);
      }),
    );
  });

  group('PairingGate runtime host/port fields (C3)', () {
    testWidgets(
      'host and port fields render prefilled from storage and the entered '
      'endpoint is persisted on a loopback pair (unchanged desktop flow: no '
      'confirm row)',
      (tester) => runWithoutDevKey(() async {
        final daemon =
            await tester.runAsync(PairingStubDaemon.start) ??
            (await PairingStubDaemon.start());
        addTearDown(daemon.dispose);
        daemon
          ..exchangeStatus = 200
          ..exchangeBody = <String, dynamic>{'api_key': _secretKey};

        await tester.runAsync(() async {
          await StorageService.instance.setApiHost('127.0.0.1');
          await StorageService.instance.setApiPort(daemon.port);
        });
        addTearDown(() async {
          await StorageService.instance.setApiHost('localhost');
          await StorageService.instance.setApiPort(8081);
        });

        var pairedCalled = false;
        await pumpGate(tester, onPaired: () => pairedCalled = true);

        expect(find.text('daemon host'), findsOneWidget);
        expect(find.text('daemon port'), findsOneWidget);
        expect(
          find.text('127.0.0.1'),
          findsOneWidget,
          reason: 'the host field is prefilled from storage',
        );
        expect(
          find.text('${daemon.port}'),
          findsOneWidget,
          reason: 'the port field is prefilled from storage',
        );

        await submitCode(tester, _secretCode, ready: () => pairedCalled);
        await tester.pumpAndSettle();

        expect(pairedCalled, isTrue);
        expect(
          find.text('confirm'),
          findsNothing,
          reason: 'loopback keeps the unchanged desktop flow (no confirm row)',
        );
        expect(StorageService.instance.getApiHost(), '127.0.0.1');
        expect(StorageService.instance.getApiPort(), daemon.port);
        expect(StorageService.instance.getApiKey(), _secretKey);
      }),
    );

    testWidgets(
      'an invalid port is refused client-side: inline validator error, no '
      'request sent',
      (tester) => runWithoutDevKey(() async {
        await pumpGate(tester, onPaired: () {});
        await tester.enterText(
          find.widgetWithText(TextFormField, 'daemon port'),
          'not-a-port',
        );
        await tester.enterText(
          find.widgetWithText(TextFormField, 'pairing code'),
          _secretCode,
        );
        await tester.pump();
        await tester.tap(find.text('pair'));
        await tester.pump(const Duration(milliseconds: 50));

        expect(find.text('enter a port between 1 and 65535'), findsOneWidget);
        expect(
          PairingHttpClientSpy.requestCount,
          0,
          reason: 'a bad port must never reach the daemon',
        );
      }),
    );
  });

  group('PairingGate remote fingerprint confirm (C3)', () {
    setUp(() {
      // Reset the paired cache between tests but keep the fixture disk pin
      // the suite seeded in setUpAll (the loopback exchange needs it).
      DaemonCertPinner.invalidate();
      DaemonCertPinner.setFingerprintForTesting(
        pairingFixtureCertFingerprint(),
      );
    });

    Future<PairingStubDaemon> startStub(WidgetTester tester) async {
      final daemon =
          await tester.runAsync(PairingStubDaemon.start) ??
          (await PairingStubDaemon.start());
      addTearDown(daemon.dispose);
      await tester.runAsync(() async {
        await StorageService.instance.setApiHost('127.0.0.1');
        await StorageService.instance.setApiPort(daemon.port);
      });
      addTearDown(() async {
        await StorageService.instance.setApiHost('localhost');
        await StorageService.instance.setApiPort(8081);
      });
      return daemon;
    }

    testWidgets(
      'remote exchange shows the observed cert fingerprint; nothing is stored '
      'or paired until the user confirms, then fingerprint + key land',
      (tester) => runWithoutDevKey(() async {
        final daemon = await startStub(tester);
        daemon
          ..exchangeStatus = 200
          ..exchangeBody = <String, dynamic>{'api_key': _secretKey};

        final fp = pairingFixtureCertFingerprint();
        var pairedCalled = false;
        await pumpGate(
          tester,
          onPaired: () => pairedCalled = true,
          confirmRequired: (_) => true,
        );

        await submitCode(
          tester,
          _secretCode,
          ready: () => find.text(fp).evaluate().isNotEmpty,
        );
        await tester.pump();

        // The observed fingerprint is shown for confirmation.
        expect(find.text('confirm daemon certificate'), findsOneWidget);
        expect(find.text(fp), findsOneWidget);
        expect(find.text('confirm'), findsOneWidget);
        expect(find.text('cancel'), findsOneWidget);

        // Not yet paired: nothing stored, no pin, onPaired not fired.
        expect(pairedCalled, isFalse);
        expect(DaemonCertPinner.pairedFingerprintSync('127.0.0.1'), isNull);
        expect(_keychain, isEmpty);
        expect(StorageService.instance.getApiKey(), isNull);

        await tester.runAsync(() async {
          await tester.tap(find.text('confirm'));
          await waitForOutcome(tester, () => pairedCalled);
        });
        await tester.pumpAndSettle();

        expect(pairedCalled, isTrue);
        expect(
          DaemonCertPinner.pairedFingerprintSync('127.0.0.1'),
          fp,
          reason: 'confirm pins the observed fingerprint for the host',
        );
        expect(
          _keychain.values,
          contains(fp),
          reason: 'the confirmed fingerprint is written to the keychain',
        );
        expect(_keychain[AppConstants.apiKeyPref], _secretKey);
        expect(StorageService.instance.getApiKey(), _secretKey);
        expect(StorageService.instance.getApiHost(), '127.0.0.1');
        expect(StorageService.instance.getApiPort(), daemon.port);
      }),
    );

    testWidgets(
      'cancel stores nothing: no fingerprint, no key, onPaired never fires, '
      'gate returns to the form',
      (tester) => runWithoutDevKey(() async {
        final daemon = await startStub(tester);
        daemon
          ..exchangeStatus = 200
          ..exchangeBody = <String, dynamic>{'api_key': _secretKey};

        final fp = pairingFixtureCertFingerprint();
        var pairedCalled = false;
        await pumpGate(
          tester,
          onPaired: () => pairedCalled = true,
          confirmRequired: (_) => true,
        );
        await submitCode(
          tester,
          _secretCode,
          ready: () => find.text(fp).evaluate().isNotEmpty,
        );
        await tester.pump();

        await tester.runAsync(() async {
          await tester.tap(find.text('cancel'));
          await waitForOutcome(
            tester,
            () => find
                .widgetWithText(TextFormField, 'pairing code')
                .evaluate()
                .isNotEmpty,
          );
        });
        await tester.pumpAndSettle();

        expect(pairedCalled, isFalse);
        expect(find.text('pair with daemon'), findsOneWidget);
        expect(
          find.text('fingerprint not confirmed - nothing was saved'),
          findsOneWidget,
        );
        expect(DaemonCertPinner.pairedFingerprintSync('127.0.0.1'), isNull);
        expect(_keychain, isEmpty);
        expect(StorageService.instance.getApiKey(), isNull);
      }),
    );

    testWidgets(
      'daemon-reported cert_sha256 that disagrees with the observed TLS cert '
      'fails the pairing before any confirm row',
      (tester) => runWithoutDevKey(() async {
        final daemon = await startStub(tester);
        final wrong = List<String>.filled(64, 'f').join();
        daemon
          ..exchangeStatus = 200
          ..exchangeBody = <String, dynamic>{
            'api_key': _secretKey,
            'cert_sha256': wrong,
          };

        var pairedCalled = false;
        await pumpGate(
          tester,
          onPaired: () => pairedCalled = true,
          confirmRequired: (_) => true,
        );
        await submitCode(
          tester,
          _secretCode,
          ready: () =>
              find.textContaining('fingerprint mismatch').evaluate().isNotEmpty,
        );
        await tester.pumpAndSettle();

        expect(find.textContaining('fingerprint mismatch'), findsOneWidget);
        expect(find.text('confirm'), findsNothing);
        expect(pairedCalled, isFalse);
        expect(DaemonCertPinner.pairedFingerprintSync('127.0.0.1'), isNull);
        expect(_keychain, isEmpty);
        expect(StorageService.instance.getApiKey(), isNull);
      }),
    );

    testWidgets(
      'a daemon-reported cert_sha256 matching the observed cert is accepted '
      'but still requires the confirm step',
      (tester) => runWithoutDevKey(() async {
        final daemon = await startStub(tester);
        final fp = pairingFixtureCertFingerprint();
        daemon
          ..exchangeStatus = 200
          ..exchangeBody = <String, dynamic>{
            'api_key': _secretKey,
            'cert_sha256': fp,
          };

        var pairedCalled = false;
        await pumpGate(
          tester,
          onPaired: () => pairedCalled = true,
          confirmRequired: (_) => true,
        );
        await submitCode(
          tester,
          _secretCode,
          ready: () => find.text(fp).evaluate().isNotEmpty,
        );
        await tester.pump();

        expect(find.text(fp), findsOneWidget);
        expect(pairedCalled, isFalse);
        expect(DaemonCertPinner.pairedFingerprintSync('127.0.0.1'), isNull);

        await tester.runAsync(() async {
          await tester.tap(find.text('confirm'));
          await waitForOutcome(tester, () => pairedCalled);
        });
        await tester.pumpAndSettle();

        expect(pairedCalled, isTrue);
        expect(DaemonCertPinner.pairedFingerprintSync('127.0.0.1'), fp);
        expect(StorageService.instance.getApiKey(), _secretKey);
      }),
    );
  });
}
