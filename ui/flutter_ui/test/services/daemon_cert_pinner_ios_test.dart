// Unit tests for the C3 paired-fingerprint trust store (DaemonCertPinner).
//
// Contract pinned here:
//   - setPairedFingerprint(host, hex) / pairedFingerprint(host) /
//     verifyPaired(host, der): a non-loopback host is trusted ONLY when the
//     stored paired fingerprint matches the presented cert's sha256(DER);
//     unknown host / mismatch / no pin all fail closed.
//   - validateCert keeps the loopback desktop policy unchanged (on-disk pin,
//     fail closed without one) and accepts non-loopback only via the paired
//     fingerprint.
//   - On iOS the fingerprint is written to flutter_secure_storage (keychain
//     method channel) and NEVER to SharedPreferences; the pin survives a
//     memory reset by reloading from the keychain.
import 'dart:convert';
import 'dart:io';

import 'package:crypto/crypto.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/services/daemon_cert_pinner.dart';
import 'package:shared_preferences/shared_preferences.dart';

const MethodChannel _secureStorageChannel = MethodChannel(
  'plugins.it_nomads.com/flutter_secure_storage',
);

/// In-memory keychain backing the stubbed secure-storage channel (the
/// flutter_secure_storage plugin is a native channel with no implementation
/// inside the test process; the handler IS the channel boundary).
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
            _keychain.remove(call.arguments['key'] as String);
            return null;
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

class _FakeCert implements X509Certificate {
  _FakeCert(this.der);

  @override
  final Uint8List der;

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

Uint8List _fixtureCertDer() {
  final pem = File('test/features/pairing/fixtures/pairing_test_cert.pem')
      .readAsStringSync();
  final b64 = pem
      .split('\n')
      .where((line) => !line.startsWith('-----'))
      .join()
      .trim();
  return base64.decode(b64);
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  _installSecureStorageStub();

  late Uint8List fixtureDer;
  late Uint8List otherDer;
  late String fixtureFp;
  late _FakeCert fixtureCert;
  late _FakeCert otherCert;

  setUpAll(() {
    fixtureDer = _fixtureCertDer();
    fixtureFp = sha256.convert(fixtureDer).toString();
    fixtureCert = _FakeCert(fixtureDer);
    otherDer = Uint8List.fromList(utf8.encode('someone-elses-daemon-cert'));
    otherCert = _FakeCert(otherDer);
  });

  setUp(() {
    DaemonCertPinner.invalidate();
    // Seal the disk-pin probe so loadFingerprint never reads the real $HOME.
    DaemonCertPinner.setFingerprintForTesting(null);
    _keychain.clear();
  });

  tearDown(DaemonCertPinner.invalidate);

  group('C3 paired fingerprint store', () {
    test(
      'stored hex for 192.168.1.40: verifyPaired true for that DER, false for '
      'a different DER',
      () async {
        await DaemonCertPinner.setPairedFingerprint('192.168.1.40', fixtureFp);
        expect(
          await DaemonCertPinner.pairedFingerprint('192.168.1.40'),
          fixtureFp,
        );
        expect(
          DaemonCertPinner.verifyPaired('192.168.1.40', fixtureDer),
          isTrue,
        );
        expect(
          DaemonCertPinner.verifyPaired('192.168.1.40', otherDer),
          isFalse,
        );
      },
    );

    test('host normalization: case and whitespace do not matter', () async {
      await DaemonCertPinner.setPairedFingerprint(
        '  Board.LAN  ',
        fixtureFp.toUpperCase(),
      );
      expect(await DaemonCertPinner.pairedFingerprint('board.lan'), fixtureFp);
      expect(DaemonCertPinner.verifyPaired('BOARD.LAN', fixtureDer), isTrue);
    });

    test(
      'paired fingerprint is per host and fails closed when unknown',
      () async {
        await DaemonCertPinner.setPairedFingerprint('192.168.1.40', fixtureFp);
        expect(
          await DaemonCertPinner.pairedFingerprint('192.168.1.41'),
          isNull,
        );
        expect(
          DaemonCertPinner.verifyPaired('192.168.1.41', fixtureDer),
          isFalse,
          reason: 'an unpaired host must never inherit another host pin',
        );
        expect(
          DaemonCertPinner.verifyPaired('192.168.1.40', fixtureDer),
          isTrue,
        );
      },
    );

    test('verifyPaired fails closed without any stored fingerprint', () {
      expect(
        DaemonCertPinner.verifyPaired('192.168.1.40', fixtureDer),
        isFalse,
      );
      expect(DaemonCertPinner.pairedFingerprintSync('192.168.1.40'), isNull);
    });
  });

  group('C3 validateCert non-loopback policy', () {
    test('non-loopback host rejected without a pin, accepted only once the '
        'matching paired fingerprint is stored', () async {
      // Even with the desktop disk pin loaded (used for loopback), a
      // non-loopback host has no trust anchor until paired.
      DaemonCertPinner.setFingerprintForTesting(fixtureFp);
      expect(
        DaemonCertPinner.validateCert(fixtureCert, '192.168.1.40'),
        isFalse,
      );

      await DaemonCertPinner.setPairedFingerprint('192.168.1.40', fixtureFp);
      expect(
        DaemonCertPinner.validateCert(fixtureCert, '192.168.1.40'),
        isTrue,
      );
      expect(DaemonCertPinner.validateCert(otherCert, '192.168.1.40'), isFalse);
      expect(
        DaemonCertPinner.validateCert(fixtureCert, '192.168.1.41'),
        isFalse,
      );
    });

    test('loopback policy is unchanged: disk pin still required, paired '
        'fingerprints cannot substitute for it', () async {
      // A paired fingerprint for a loopback host must NOT bypass the
      // fail-closed disk-pin requirement.
      await DaemonCertPinner.setPairedFingerprint('127.0.0.1', fixtureFp);
      DaemonCertPinner.setFingerprintForTesting(null);
      expect(DaemonCertPinner.validateCert(fixtureCert, '127.0.0.1'), isFalse);

      DaemonCertPinner.setFingerprintForTesting(fixtureFp);
      expect(DaemonCertPinner.validateCert(fixtureCert, 'localhost'), isTrue);
      expect(DaemonCertPinner.validateCert(otherCert, 'localhost'), isFalse);
    });
  });

  group('C3 keychain storage for the fingerprint (iOS)', () {
    test('setPairedFingerprint writes flutter_secure_storage on iOS and never '
        'SharedPreferences', () async {
      SharedPreferences.setMockInitialValues(<String, Object>{});
      debugDefaultTargetPlatformOverride = TargetPlatform.iOS;
      try {
        await DaemonCertPinner.setPairedFingerprint('192.168.1.40', fixtureFp);
      } finally {
        debugDefaultTargetPlatformOverride = null;
      }

      expect(
        _keychain.keys.where((k) => k.contains('192.168.1.40')),
        hasLength(1),
        reason: 'the paired fingerprint must land in the keychain channel',
      );
      expect(_keychain.values, contains(fixtureFp));

      final prefs = await SharedPreferences.getInstance();
      expect(
        prefs.getKeys(),
        isEmpty,
        reason: 'no plaintext SharedPreferences fallback for a trust anchor',
      );
    });

    test('paired fingerprint survives a memory reset by reloading from the '
        'keychain', () async {
      await DaemonCertPinner.setPairedFingerprint('192.168.1.40', fixtureFp);
      expect(DaemonCertPinner.verifyPaired('192.168.1.40', fixtureDer), isTrue);

      // Cold start: in-memory cache gone, keychain intact.
      DaemonCertPinner.invalidate();
      DaemonCertPinner.setFingerprintForTesting(null);
      expect(DaemonCertPinner.pairedFingerprintSync('192.168.1.40'), isNull);

      expect(
        await DaemonCertPinner.pairedFingerprint('192.168.1.40'),
        fixtureFp,
      );
      expect(DaemonCertPinner.verifyPaired('192.168.1.40', fixtureDer), isTrue);
      expect(DaemonCertPinner.verifyPaired('192.168.1.40', otherDer), isFalse);
      expect(
        DaemonCertPinner.validateCert(fixtureCert, '192.168.1.40'),
        isTrue,
      );
    });
  });
}
